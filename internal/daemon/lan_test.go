package daemon

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GZJ/gportless/client"
	"github.com/GZJ/gportless/internal/config"
	"github.com/GZJ/gportless/internal/lan"
	"github.com/GZJ/gportless/internal/protocol"
	"github.com/GZJ/gportless/internal/proxy"
	"github.com/GZJ/gportless/internal/registry"
)

func TestLANListeners(t *testing.T) {
	c := settings(t)
	c.LAN = config.LAN{Domain: "lan"}
	c.Proxy.Scheme, c.Proxy.Port = "https", 0 // Let the OS choose ports for the isolated listeners.
	c.TLS.Mode, c.PKI = "local_ca", t.TempDir()
	store, err := registry.Open(c)
	if err != nil {
		t.Fatal(err)
	}
	s := server{cfg: c, routes: store, addr: "127.0.0.1:9999", ep: protocol.Endpoint{Token: "test", Endpoint: "http://127.0.0.1:9999"}}
	sdk := client.Client{Endpoint: s.ep, HTTP: &http.Client{Transport: servePipe(t, s.control(), nil)}}
	ep := lan.Endpoint{Address: netip.MustParseAddr("127.0.0.1"), Subnet: netip.MustParsePrefix("127.0.0.0/8")}
	upstream := roundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(r.URL.Host + " " + r.Header.Get("X-Forwarded-Host") + " " + r.Header.Get("X-Forwarded-Proto")))}, nil
	})
	h := proxy.LANHandler(store, upstream, ep.Subnet)
	for _, host := range []string{"localhost", "api.localhost", "private.lan", "127.0.0.1"} {
		req := httptest.NewRequest("GET", "http://"+host+"/v1/routes", nil)
		req.RemoteAddr = "127.0.0.1:2000"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 404 {
			t.Fatalf("%s: %d", host, w.Code)
		}
	}
	req := httptest.NewRequest("GET", "http://api.lan/", nil)
	req.RemoteAddr = "192.0.2.2:3000"
	req.Header.Set("X-Forwarded-For", "127.0.0.1")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("off-subnet request: %d", w.Code)
	}

	localTLS, lanTLS, err := listenerTLS(c, store)
	if err != nil {
		t.Fatal(err)
	}
	listeners, err := openLoopback(c, store, upstream, localTLS)
	if errors.Is(err, os.ErrPermission) {
		t.Skipf("loopback unavailable: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range listeners {
		go l.serve()
		t.Cleanup(func() { l.server.Close(); l.Close() })
	}
	roots := x509.NewCertPool()
	pem, err := os.ReadFile(filepath.Join(c.PKI, "ca.pem"))
	if err != nil || !roots.AppendCertsFromPEM(pem) {
		t.Fatal("CA PEM", err)
	}
	get := func(l proxyListener, sni, host string, want int, body string) {
		t.Helper()
		tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: sni}}
		defer tr.CloseIdleConnections()
		req, err := http.NewRequest("GET", "https://"+l.Addr().String()+"/", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		res, err := (&http.Client{Transport: tr, Timeout: 3 * time.Second}).Do(req)
		if want == 0 {
			if err == nil {
				res.Body.Close()
				t.Fatalf("unexpected TLS success for %q", sni)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != want || !strings.Contains(string(data), body) {
			t.Fatalf("%s: %d %s (%v)", host, res.StatusCode, data, err)
		}
	}
	local := listeners[0]
	private, err := sdk.Register(t.Context(), client.Route{Hostname: "private.localhost", Port: 8081})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := tls.Dial("tcp", local.Addr().String(), &tls.Config{RootCAs: roots, ServerName: "private.localhost"})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	reader := bufio.NewReader(conn)
	checkLocalConnection := func() {
		t.Helper()
		conn.SetDeadline(time.Now().Add(3 * time.Second))
		if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: private.localhost\r\n\r\n"); err != nil {
			t.Fatal(err)
		}
		res, err := http.ReadResponse(reader, nil)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.StatusCode != 200 || string(data) != "127.0.0.1:8081 private.localhost https" {
			t.Fatal(res.StatusCode, string(data), err)
		}
	}
	checkLocalConnection()
	attempts := 0
	s.listenLAN = func() (*lanSession, error) {
		cfg := c
		attempts++
		if attempts == 1 {
			cfg.Proxy.Port = local.Addr().(*net.TCPAddr).Port // Occupied on the test interface.
		}
		return openLAN(cfg, store, upstream, lanTLS, ep)
	}
	current := func() proxyListener {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.lan == nil {
			t.Fatal("missing LAN session")
		}
		return s.lan.proxyListener
	}
	checkStatus := func(enabled bool) {
		t.Helper()
		var info struct {
			LAN        bool
			LANAddress string
		}
		_, err := sdk.Do(t.Context(), "GET", "/v1/info", "", "", nil, &info)
		if err != nil || info.LAN != enabled || (info.LANAddress == "127.0.0.1") != enabled {
			t.Fatal(info, err)
		}
	}
	var apiErr *client.APIError
	if err := sdk.SetLAN(t.Context(), true); !errors.As(err, &apiErr) || apiErr.Code != "lan_unavailable" {
		t.Fatalf("expected a recoverable bind failure, got %v", err)
	}
	checkStatus(false)
	checkLocalConnection()
	setLAN := func(enabled bool) {
		t.Helper()
		if err := sdk.SetLAN(t.Context(), enabled); err != nil {
			t.Fatal(err)
		}
		checkStatus(enabled)
	}
	t.Cleanup(func() { s.mu.Lock(); defer s.mu.Unlock(); s.setLAN(false) })
	setLAN(true)
	shared := current()
	setLAN(true)
	if current().Listener != shared.Listener {
		t.Fatal("duplicate enable replaced the listener")
	}
	checkLocalConnection()
	lease, err := sdk.Register(t.Context(), client.Route{Hostname: "api.localhost", Port: 8080, LAN: true})
	if err != nil || lease.LANURL != "https://api.lan:0" {
		t.Fatal(lease, err)
	}
	get(local, "localhost", "localhost", 200, "Registered services")
	get(shared, "api.lan", "api.lan", 200, "127.0.0.1:8080 api.lan https")
	get(shared, "api.lan", "localhost", 404, "")
	get(shared, "localhost", "localhost", 0, "")
	get(shared, "private.lan", "private.lan", 0, "")
	_, err = sdk.Register(t.Context(), client.Route{Hostname: "web.localhost", Port: 8082, LAN: true})
	if err != nil {
		t.Fatal(err)
	}
	get(shared, "api.lan", "web.lan", 421, "")
	setLAN(false)
	setLAN(false)
	checkLocalConnection()
	if tcp, err := net.DialTimeout("tcp", shared.Addr().String(), time.Second); err == nil {
		tcp.Close()
		t.Fatal("disabled LAN socket still accepts connections")
	}
	if got, err := sdk.Lookup(t.Context(), lease.Hostname); err != nil || got.ID != lease.ID || got.LANURL != "" {
		t.Fatal(got, err)
	}
	setLAN(true)
	shared = current()
	get(shared, "api.lan", "api.lan", 200, "127.0.0.1:8080 api.lan https")
	if got, err := sdk.Lookup(t.Context(), private.Hostname); err != nil || got.ID != private.ID || got.Revision != private.Revision || !got.Expires.Equal(*private.Expires) || got.LANURL != "" {
		t.Fatal("private lease changed", got, err)
	}
	if err := lease.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	get(shared, "api.lan", "api.lan", 0, "")
}

func TestLANControlValidation(t *testing.T) {
	s := server{addr: "127.0.0.1:9999", ep: protocol.Endpoint{Token: "test"}}
	h := s.control()
	for _, tc := range []struct {
		body, token string
		want        int
	}{
		{`{"enabled":true}`, "", 401},
		{`{}`, "test", 400},
		{`{"enabled":null}`, "test", 400},
		{`{"enabled":"true"}`, "test", 400},
		{`{"enabled":true,"extra":true}`, "test", 400},
		{`{"enabled":false}`, "test", 204},
	} {
		req := httptest.NewRequest("PUT", "http://"+s.addr+"/v1/proxy/lan", strings.NewReader(tc.body))
		req.Header.Set("Authorization", "Bearer "+tc.token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Errorf("%s: want %d, got %d", tc.body, tc.want, w.Code)
		}
	}
}
