package upstream

import (
	"encoding/pem"
	"github.com/GZJ/gportless/internal/protocol"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestVerifyIdentityOnLoopback(t *testing.T) {
	backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "public.localhost" {
			t.Error(r.Host)
		}
	}))
	defer backend.Close()
	path := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: backend.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		ca, name string
		ok       bool
	}{{path, "example.com", true}, {path, "wrong.example", false}, {"", "example.com", false}} {
		tr, err := New(tc.ca)
		if err != nil {
			t.Fatal(err)
		}
		req, _ := http.NewRequest("GET", "http://public.localhost/", nil)
		target := protocol.Target{Scheme: "https", Host: "127.0.0.1", ServerName: tc.name, Port: backend.Listener.Addr().(*net.TCPAddr).Port}
		resp, err := tr.RoundTrip(Direct(req, target))
		if resp != nil {
			resp.Body.Close()
		}
		tr.CloseIdleConnections()
		if (err == nil) != tc.ok {
			t.Fatalf("%s %t: %v", tc.name, tc.ok, err)
		}
	}
}
