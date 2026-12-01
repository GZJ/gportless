package tlslocal

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

func invoke(name string, args ...string) error {
	return runCommand(os.Stdin, name, args...)
}

func runCommand(stdin io.Reader, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	cmd.Stdin = stdin
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func Trust(dir string, args []string) error {
	op := "install"
	if len(args) > 1 {
		return fmt.Errorf("trust [status|remove]")
	}
	if len(args) == 1 {
		op = args[0]
		if op != "remove" && op != "status" {
			return fmt.Errorf("trust [status|remove]")
		}
	}
	if op == "install" {
		if _, e := Load(dir); e != nil {
			return e
		}
	}
	path := filepath.Join(dir, "ca.pem")
	raw, e := os.ReadFile(path)
	if os.IsNotExist(e) && op == "status" {
		return json.NewEncoder(os.Stdout).Encode(map[string]any{"initialized": false})
	}
	if e != nil {
		return e
	}
	block, trailing := pem.Decode(raw)
	if block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(trailing)) > 0 {
		return fmt.Errorf("invalid CA")
	}
	cert, e := x509.ParseCertificate(block.Bytes)
	if e != nil {
		return e
	}
	fp := fmt.Sprintf("%x", sha256.Sum256(cert.Raw))
	if op == "status" {
		_, e = cert.Verify(x509.VerifyOptions{KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}})
		return json.NewEncoder(os.Stdout).Encode(map[string]any{"initialized": true, "pem": path, "sha256": fp, "expiresAt": cert.NotAfter, "systemTrusted": e == nil, "browserStores": nssStatus(fp, cert.Raw)})
	}
	if err := changeTrust(op, path, fp, cert); err != nil {
		return err
	}
	if op == "remove" {
		return nil
	}
	if _, err := cert.Verify(x509.VerifyOptions{KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}}); err != nil {
		return fmt.Errorf("CA %s failed system trust verification: %w", fp, err)
	}
	fmt.Fprintf(os.Stderr, "System trust verified: %s\n", fp)
	for db, status := range nssStatus(fp, cert.Raw) {
		if status != "trusted" {
			return fmt.Errorf("Chrome NSS trust verification failed for %s: %s", db, status)
		}
		fmt.Fprintln(os.Stderr, "Chrome NSS trust verified:", db)
	}
	return nil
}

func changeTrust(op, path, fp string, cert *x509.Certificate) error {
	switch runtime.GOOS {
	case "windows":
		if op == "remove" {
			return invoke("certutil.exe", "-user", "-delstore", "Root", fmt.Sprintf("%x", sha1.Sum(cert.Raw)))
		}
		return invoke("certutil.exe", "-user", "-addstore", "Root", path)
	case "darwin":
		home, e := os.UserHomeDir()
		if e != nil {
			return e
		}
		if op == "remove" {
			return invoke("security", "remove-trusted-cert", path)
		}
		return invoke("security", "add-trusted-cert", "-r", "trustRoot", "-k", filepath.Join(home, "Library", "Keychains", "login.keychain-db"), path)
	case "linux":
		return linuxTrust(op, path, fp, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}))
	}
	return fmt.Errorf("unsupported platform")
}

// The updater runs with elevated privileges. Resolve it in system directories
// even when an interactive user's PATH omits sbin.
func linuxTrustStore() (update, anchors string) {
	for _, store := range []struct{ tool, anchors string }{
		{"update-ca-certificates", "/usr/local/share/ca-certificates"},
		{"update-ca-trust", "/etc/pki/ca-trust/source/anchors"},
	} {
		for _, dir := range []string{"/usr/sbin", "/usr/bin", "/sbin", "/bin"} {
			path := filepath.Join(dir, store.tool)
			if _, err := exec.LookPath(path); err == nil {
				return path, store.anchors
			}
		}
	}
	return "", ""
}

func linuxTrust(op, path, fp string, raw []byte) error {
	update, base := linuxTrustStore()
	if update == "" {
		return fmt.Errorf("could not find update-ca-certificates or update-ca-trust in system directories; CA: %s", path)
	}
	dst := filepath.Join(base, "gportless-"+fp+".crt")
	if op == "install" {
		if e := runPrivileged(bytes.NewReader(raw), "install", "-m", "0644", "--", "/dev/stdin", dst); e != nil {
			return e
		}
	} else {
		old, e := os.ReadFile(dst)
		if e != nil && !os.IsNotExist(e) {
			return e
		}
		if e == nil {
			if !bytes.Equal(old, raw) {
				return fmt.Errorf("installed CA differs")
			}
			if e = runPrivileged(os.Stdin, "rm", "--", dst); e != nil {
				return e
			}
		}
	}
	if e := runPrivileged(os.Stdin, update); e != nil {
		return e
	}
	home, e := os.UserHomeDir()
	if e != nil {
		return e
	}
	for _, sub := range []string{".pki/nssdb", ".local/share/pki/nssdb"} {
		db := filepath.Join(home, sub)
		if _, e := os.Stat(filepath.Join(db, "cert9.db")); os.IsNotExist(e) {
			continue
		}
		args := []string{"-d", "sql:" + db, "-n", "gportless-" + fp}
		if op == "install" {
			args = append(args, "-A", "-t", "C,,", "-i", path)
		} else {
			args = append(args, "-D")
		}
		if e := invoke("certutil", args...); e != nil {
			return e
		}
	}
	return nil
}

// Pass the verified PEM bytes on stdin so the privileged installer never
// has to reopen a path supplied by the unprivileged process.
func runPrivileged(stdin io.Reader, name string, args ...string) error {
	if os.Geteuid() == 0 {
		return runCommand(stdin, name, args...)
	}
	return runCommand(stdin, "sudo", append([]string{name}, args...)...)
}

func nssStatus(fp string, der []byte) map[string]string {
	result := map[string]string{}
	if runtime.GOOS != "linux" {
		return result
	}
	home, e := os.UserHomeDir()
	if e != nil {
		return result
	}
	for _, sub := range []string{".pki/nssdb", ".local/share/pki/nssdb"} {
		db := filepath.Join(home, sub)
		if _, e := os.Stat(filepath.Join(db, "cert9.db")); os.IsNotExist(e) {
			continue
		}
		tool, e := exec.LookPath("certutil")
		if e != nil {
			result[db] = "certutil unavailable"
			continue
		}
		args := []string{"-d", "sql:" + db, "-n", "gportless-" + fp}
		out, e := exec.Command(tool, append(args, "-L", "-a")...).Output()
		p, _ := pem.Decode(out)
		if e != nil || p == nil || !bytes.Equal(p.Bytes, der) {
			result[db] = "missing"
			continue
		}
		if e = exec.Command(tool, append(args, "-V", "-u", "L")...).Run(); e != nil {
			result[db] = "untrusted"
			continue
		}
		result[db] = "trusted"
	}
	return result
}
