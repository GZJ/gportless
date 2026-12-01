package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/GZJ/gportless/client"
	"github.com/GZJ/gportless/internal/config"
	"github.com/GZJ/gportless/internal/protocol"
	"github.com/GZJ/gportless/internal/proxy"
	"github.com/GZJ/gportless/internal/registry"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func settings(t *testing.T) config.Config {
	var c config.Config
	c.State = t.TempDir()
	c.File = c.State + "/config.toml"
	c.Control = c.State + "/control.json"
	c.Proxy.Port = 1355
	c.Proxy.Scheme = "http"
	c.Proxy.Suffixes = []string{"localhost"}
	return c
}

func TestControlAndProxy(t *testing.T) {
	c := settings(t)
	store, e := registry.Open(c)
	if e != nil {
		t.Fatal(e)
	}
	s := server{cfg: c, routes: store, addr: "127.0.0.1:9999", ep: protocol.Endpoint{Token: "test"}}
	ctl := s.control()
	post := func(path, body string, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "http://"+s.addr+path, strings.NewReader(body))
		if auth {
			r.Header.Set("Authorization", "Bearer test")
		}
		r.Header.Set("Registration-Key", strings.Repeat("x", 64))
		w := httptest.NewRecorder()
		ctl.ServeHTTP(w, r)
		return w
	}
	if w := post("/v1/routes", "{}", false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	w := post("/internal/reserve", `{"hostname":"web.localhost","port":5328}`, true)
	if w.Code != 201 {
		t.Fatal(w.Body.String())
	}
	var r protocol.Record
	if e = json.Unmarshal(w.Body.Bytes(), &r); e != nil {
		t.Fatal(e)
	}
	business, e := proxy.Handler(c, store, roundTrip(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "127.0.0.1:5328" || req.Host != "web.localhost:1355" || req.URL.RequestURI() != "/x?a=b" {
			t.Fatal(req.URL, req.Host)
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("from backend"))}, nil
	}))
	if e != nil {
		t.Fatal(e)
	}
	get := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		business.ServeHTTP(w, httptest.NewRequest("GET", "http://web.localhost:1355/x?a=b", nil))
		return w
	}
	if w = get(); w.Code != 503 {
		t.Fatal(w.Code)
	}
	if w = post("/internal/routes/"+r.ID+"/activate", "", true); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if w = get(); w.Code != 200 || w.Body.String() != "from backend" {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestStatusPollingDoesNotKeepOnDemandProxyAlive(t *testing.T) {
	lastChange := time.Now().Add(-time.Minute)
	s := server{addr: "127.0.0.1:9999", ep: protocol.Endpoint{Token: "test"}, last: lastChange}
	req := httptest.NewRequest("GET", "http://"+s.addr+"/v1/info", nil)
	req.Header.Set("Authorization", "Bearer test")
	w := httptest.NewRecorder()
	s.control().ServeHTTP(w, req)
	if w.Code != http.StatusOK || s.last != lastChange {
		t.Fatalf("status %d, idle time changed: %v", w.Code, s.last != lastChange)
	}
}

func TestLoopback(t *testing.T) {
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if errors.Is(e, syscall.EPERM) {
		t.Skip("loopback restricted by environment")
	}
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	up := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "upstream") })}
	go up.Serve(l)
	defer up.Close()
	c := settings(t)
	unused, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	c.Proxy.Port = unused.Addr().(*net.TCPAddr).Port
	unused.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	exited := make(chan error, 1)
	go func() { exited <- Serve(ctx, c, true) }()
	for {
		if _, e = os.Stat(c.Control); e == nil {
			break
		}
		select {
		case e := <-exited:
			t.Fatal(e)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	api, e := client.Open(c.Control)
	if e != nil {
		t.Fatal(e)
	}
	lease, e := api.Register(ctx, client.Route{Hostname: "demo.localhost", Port: l.Addr().(*net.TCPAddr).Port})
	if e != nil {
		t.Fatal(e)
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://127.0.0.1:"+strconv.Itoa(c.Proxy.Port), nil)
	req.Host = "demo.localhost"
	resp, e := http.DefaultClient.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if string(b) != "upstream" {
		t.Fatal(string(b))
	}
	if e = lease.Close(ctx); e != nil {
		t.Fatal(e)
	}
	cancel()
	if e = <-exited; e != nil {
		t.Fatal(e)
	}
}
