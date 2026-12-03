package tlslocal

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/GZJ/gportless/internal/lan"
)

func publicCA(dir string) (*x509.Certificate, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "ca.pem"))
	if err != nil {
		return nil, err
	}
	block, rest := pem.Decode(raw)
	if block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, fmt.Errorf("invalid public CA certificate")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, err
	}
	if !cert.IsCA || cert.CheckSignatureFrom(cert) != nil {
		return nil, fmt.Errorf("invalid development CA")
	}
	return cert, nil
}

// Device serves only the public root, on a temporary listener on the chosen subnet.
func Device(ctx context.Context, dir, address string, out io.Writer) error {
	cert, err := publicCA(dir)
	if err != nil {
		return fmt.Errorf("read development CA (start the HTTPS proxy first): %w", err)
	}
	ep, err := lan.Select(address, false)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp4", net.JoinHostPort(ep.Address.String(), "0"))
	if err != nil {
		return err
	}
	defer ln.Close()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	path := "/" + rand.Text() + "/gportless-ca.cer"
	done := make(chan struct{})
	srv := &http.Server{Handler: deviceDownload(path, cert.Raw, ep.Subnet, done), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second}
	defer srv.Close()
	if _, err = fmt.Fprintf(out, "Download on your device: http://%s%s\nVerify SHA-256 before trusting: %x\nLink expires in five minutes or after one download.\n", ln.Addr(), path, sha256.Sum256(cert.Raw)); err != nil {
		return err
	}
	stopped := make(chan error, 1)
	go func() { stopped <- srv.Serve(ln) }()
	select {
	case err := <-stopped:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-done:
		end, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(end)
	}
}

func deviceDownload(path string, der []byte, subnet netip.Prefix, done chan struct{}) http.Handler {
	var used atomic.Bool
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil || !subnet.Contains(peer.Addr().Unmap()) || r.URL.Path != path || r.Method != "GET" {
			http.NotFound(w, r)
			return
		}
		if !used.CompareAndSwap(false, true) {
			http.Error(w, "link used", http.StatusGone)
			return
		}
		w.Header().Set("Content-Type", "application/pkix-cert")
		w.Header().Set("Content-Disposition", `attachment; filename="gportless-ca.cer"`)
		w.Header().Set("Cache-Control", "no-store")
		if _, err := w.Write(der); err != nil {
			used.Store(false)
			return
		}
		close(done)
	})
}
