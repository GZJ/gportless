// Package hosts maintains a delimited section of the local hosts file.
package hosts

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/GZJ/gportless/internal/config"
	"github.com/gofrs/flock"
)

const begin = "# BEGIN gportless"
const end = "# END gportless"

func Path() string {
	if runtime.GOOS == "windows" {
		return filepath.Join(os.Getenv("SystemRoot"), "System32", "drivers", "etc", "hosts")
	}
	return "/etc/hosts"
}

func render(raw []byte, names []string) ([]byte, error) {
	bom := []byte{0xef, 0xbb, 0xbf}
	data := bytes.TrimPrefix(raw, bom)
	var keep bytes.Buffer
	managed, found := false, false
	want := make(map[string]bool, len(names))
	for _, name := range names {
		n, err := config.NormalizeName(name)
		if err != nil || !strings.Contains(n, ".") {
			return nil, fmt.Errorf("invalid hosts name %q", name)
		}
		want[n] = true
	}
	covered := map[string]bool{}
	for line := range bytes.SplitAfterSeq(data, []byte("\n")) {
		switch strings.TrimSpace(string(line)) {
		case begin:
			if found {
				return nil, fmt.Errorf("duplicate gportless marker")
			}
			managed, found = true, true
			continue
		case end:
			if !managed {
				return nil, fmt.Errorf("unexpected gportless end marker")
			}
			managed = false
			continue
		}
		if managed {
			continue
		}
		keep.Write(line)
		before, _, _ := strings.Cut(string(line), "#")
		fields := strings.Fields(before)
		if len(fields) < 2 {
			continue
		}
		for _, f := range fields[1:] {
			n := strings.ToLower(strings.TrimSuffix(f, "."))
			if want[n] {
				if fields[0] != "127.0.0.1" && fields[0] != "::1" {
					return nil, fmt.Errorf("%s already maps to %s outside the managed block", n, fields[0])
				}
				covered[n] = true
			}
		}
	}
	if managed {
		return nil, fmt.Errorf("missing gportless end marker")
	}
	var entries []string
	for n := range want {
		if !covered[n] {
			entries = append(entries, n)
		}
	}
	slices.Sort(entries)
	var out bytes.Buffer
	if bytes.HasPrefix(raw, bom) {
		out.Write(bom)
	}
	if len(entries) > 0 {
		nl := "\n"
		if bytes.Contains(data, []byte("\r\n")) || len(data) == 0 && runtime.GOOS == "windows" {
			nl = "\r\n"
		}
		out.WriteString(begin + nl)
		for _, n := range entries {
			out.WriteString("127.0.0.1 " + n + nl)
		}
		out.WriteString(end + nl)
	}
	out.Write(keep.Bytes())
	return out.Bytes(), nil
}

func Sync(path string, names []string, dry bool) (bool, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return false, err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return false, err
	}
	if !dry {
		lock := flock.New(filepath.Join(filepath.Dir(path), ".gportless-hosts.lock"))
		if err := lock.Lock(); err != nil {
			return false, err
		}
		defer lock.Unlock()
	}
	old, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	next, err := render(old, names)
	if err != nil {
		return false, err
	}
	if bytes.Equal(old, next) {
		return false, nil
	}
	if dry {
		return true, nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".gportless-hosts-*")
	if err != nil {
		return false, err
	}
	tmp.Close()
	defer os.Remove(tmp.Name())
	if err := prepare(path, tmp.Name()); err != nil {
		return false, err
	}
	f, err := os.OpenFile(tmp.Name(), os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return false, err
	}
	if _, err = f.Write(next); err == nil {
		err = f.Sync()
	}
	closed := f.Close()
	if err != nil {
		return false, err
	}
	if closed != nil {
		return false, closed
	}
	current, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	if !bytes.Equal(current, old) {
		return false, fmt.Errorf("hosts file changed during sync; retry")
	}
	if err := replace(tmp.Name(), path); err != nil {
		return false, err
	}
	return true, nil
}
