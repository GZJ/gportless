//go:build !windows

package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoginDefinitions(t *testing.T) {
	args := []string{"/a b/gportless", "--config", "x%$\"&"}
	if s := definition("linux", args); !strings.Contains(s, `"x%%$$\"&"`) || !strings.Contains(s, "--foreground") {
		t.Fatal(s)
	}
	if s := definition("darwin", args); !strings.Contains(s, "&amp;") || !strings.Contains(s, "<string>/a b/gportless</string>") {
		t.Fatal(s)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "gportless.service")
	link := filepath.Join(dir, "default.target.wants", "gportless.service")
	for _, op := range []string{"install", "install", "uninstall", "uninstall"} {
		if err := manageFiles(op, path, link, []byte("unit")); err != nil {
			t.Fatal(err)
		}
		if op == "install" {
			if b, err := os.ReadFile(link); err != nil || string(b) != "unit" {
				t.Fatal(err, string(b))
			}
		}
	}
}
