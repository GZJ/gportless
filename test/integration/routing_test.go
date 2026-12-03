package integration

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func testRoutingOptions(t *testing.T, bin string) {
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dir)
	t.Setenv("LOCALAPPDATA", dir)
	backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, r.Host) }))
	defer backend.Close()
	if err := os.WriteFile(filepath.Join(dir, "backend.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: backend.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfg, []byte("[upstream]\nca_file='backend.pem'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cli := func(args ...string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		return exec.CommandContext(ctx, bin, append([]string{"--config", cfg, "--state-dir", dir}, args...)...).CombinedOutput()
	}
	call := func(args ...string) []byte {
		t.Helper()
		b, err := cli(args...)
		if err != nil {
			t.Fatalf("%v: %s: %v", args, b, err)
		}
		return b
	}
	var listeners []net.Listener
	var ports []string
	for range 2 {
		l, e := net.Listen("tcp4", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		listeners = append(listeners, l)
		ports = append(ports, strconv.Itoa(l.Addr().(*net.TCPAddr).Port))
	}
	for _, l := range listeners {
		l.Close()
	}
	call("proxy", "start", "--https-port", ports[0], "--redirect-http-port", ports[1])
	defer cli("proxy", "stop", "--force")
	appPort := strconv.Itoa(backend.Listener.Addr().(*net.TCPAddr).Port)
	call("register", "web", appPort, "--persistent", "--alias", "admin", "--alias", "dashboard", "--wildcard", "--upstream-https", "--upstream-name", "example.com")
	const host = "tenant.admin.localhost"
	want := "https://" + host + ":" + ports[0]
	if b := call("url", host, "--running"); string(bytes.TrimSpace(b)) != want {
		t.Fatal(string(b))
	}
	var r struct {
		Hostname string
		Aliases  []string
	}
	if e := json.Unmarshal(call("routes", host), &r); e != nil || r.Hostname != "web.localhost" || len(r.Aliases) != 2 {
		t.Fatal(r, e)
	}
	var trust struct{ PEM string }
	if err := json.Unmarshal(call("trust", "status"), &trust); err != nil {
		t.Fatal(err)
	}
	cert, err := os.ReadFile(trust.PEM)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(cert) {
		t.Fatal("missing listener CA")
	}
	probe := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: host}}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer probe.CloseIdleConnections()
	for i, scheme := range []string{"https", "http"} {
		req, _ := http.NewRequest("GET", scheme+"://127.0.0.1:"+ports[i]+"/a%2Fb?q=1", nil)
		req.Host = host + ":" + ports[i]
		res, err := probe.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 && (res.StatusCode != 200 || string(body) != req.Host) || i == 1 && (res.StatusCode != 308 || res.Header.Get("Location") != want+"/a%2Fb?q=1") {
			t.Fatalf("unexpected %s response: %s, %q, %s", scheme, res.Status, body, res.Header.Get("Location"))
		}
	}
	file := filepath.Join(dir, "hosts")
	original := []byte("127.0.0.1 localhost\n")
	if err := os.WriteFile(file, original, 0600); err != nil {
		t.Fatal(err)
	}
	call("hosts", "sync", "--file", file)
	b, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(b), "127.0.0.1 admin.localhost") || strings.Contains(string(b), "*") {
		t.Fatal(string(b), err)
	}
	if b, err := cli("unregister", "--name", host); err == nil {
		t.Fatal("removed wildcard parent", string(b))
	}
	call("unregister", "--name", "admin")
	call("hosts", "sync", "--file", file)
	b, err = os.ReadFile(file)
	if err != nil || !bytes.Equal(b, original) {
		t.Fatal(string(b), err)
	}
}
