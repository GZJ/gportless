package daemon

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/GZJ/gportless/client"
	"github.com/GZJ/gportless/internal/protocol"
	"github.com/GZJ/gportless/internal/proxy"
	"github.com/GZJ/gportless/internal/registry"
	"github.com/GZJ/gportless/internal/tlslocal"
)

// A pipe listener exercises the HTTP and TLS stacks even in environments that
// prohibit binding local TCP ports. TestLoopback separately covers OS sockets.
type pipeListener struct {
	connections chan net.Conn
	done        chan struct{}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case conn := <-l.connections:
		return conn, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	select {
	case <-l.done:
	default:
		close(l.done)
	}
	return nil
}

func (l *pipeListener) Addr() net.Addr { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 9999} }
func (l *pipeListener) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	a, b := net.Pipe()
	select {
	case l.connections <- b:
		return a, nil
	case <-ctx.Done():
		a.Close()
		b.Close()
		return nil, ctx.Err()
	}
}

func servePipe(t *testing.T, h http.Handler, cfg *tls.Config) *http.Transport {
	t.Helper()
	l := &pipeListener{make(chan net.Conn), make(chan struct{})}
	var listener net.Listener = l
	if cfg != nil {
		listener = tls.NewListener(l, cfg)
	}
	srv := &http.Server{Handler: h}
	go srv.Serve(listener)
	tr := &http.Transport{DialContext: l.dial}
	t.Cleanup(func() { tr.CloseIdleConnections(); srv.Close() })
	return tr
}

func TestSDKToHTTPSBackend(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c := settings(t)
	c.Proxy.Scheme = "https"
	store, e := registry.Open(c)
	if e != nil {
		t.Fatal(e)
	}
	s := server{cfg: c, routes: store, addr: "127.0.0.1:9999", ep: protocol.Endpoint{Token: "abc", Endpoint: "http://127.0.0.1:9999"}}
	sdk := client.Client{Endpoint: s.ep, HTTP: &http.Client{Transport: servePipe(t, s.control(), nil)}}
	caDir := t.TempDir()
	ca, e := tlslocal.Load(caDir)
	if e != nil {
		t.Fatal(e)
	}
	name := "admin.demo.localhost"
	backend := servePipe(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, r.Host, " ", r.URL.RequestURI()) }), nil)
	handler, e := proxy.Handler(c, store, backend)
	if e != nil {
		t.Fatal(e)
	}
	transport := servePipe(t, handler, &tls.Config{GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
		if _, ok := store.Find(hello.ServerName, true); !ok {
			return nil, fmt.Errorf("unknown route")
		}
		return ca.Leaf(hello.ServerName)
	}})
	roots := x509.NewCertPool()
	pem, e := os.ReadFile(filepath.Join(caDir, "ca.pem"))
	if e != nil || !roots.AppendCertsFromPEM(pem) {
		t.Fatal("CA PEM", e)
	}
	transport.TLSClientConfig = &tls.Config{RootCAs: roots}
	lease, e := sdk.Register(ctx, client.Route{Hostname: name, Port: 8080})
	if e != nil {
		t.Fatal(e)
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", lease.URL+"/demo?a=1", nil)
	res, e := (&http.Client{Transport: transport}).Do(req)
	if e != nil {
		t.Fatal(e)
	}
	body, e := io.ReadAll(res.Body)
	res.Body.Close()
	if e != nil || string(body) != name+":1355 /demo?a=1" {
		t.Fatal(string(body), e)
	}
	if e = lease.UpdatePort(ctx, 8081); e != nil {
		t.Fatal(e)
	}
	r, e := sdk.Lookup(ctx, name)
	if e != nil || r.Upstream.Port != 8081 {
		t.Fatal(r, e)
	}
	if e = lease.Close(ctx); e != nil {
		t.Fatal(e)
	}
	if rows, e := sdk.List(ctx); e != nil || len(rows) != 0 {
		t.Fatal(rows, e)
	}
}
