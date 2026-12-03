package cli

import (
	"context"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GZJ/gportless/client"
	"github.com/GZJ/gportless/internal/config"
	"github.com/gofrs/flock"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestReuseRejectsDifferentListenerBeforePinning(t *testing.T) {
	c := config.Config{}
	c.Proxy.Port, c.Proxy.Scheme = 1355, "http"
	api := &client.Client{Endpoint: client.Endpoint{Endpoint: "http://127.0.0.1:9900"}, HTTP: &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/v1/info" {
			t.Fatalf("unexpected request %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"port":443,"scheme":"https"}`))}, nil
	})}}
	if err := reuse(t.Context(), api, c, options{"--http-port": "1355", "--lan": "1"}, true); err == nil {
		t.Fatal("expected a listener conflict")
	}
}

func TestStopWaitsForInstanceUnlock(t *testing.T) {
	c := config.Config{State: t.TempDir()}
	lock := flock.New(filepath.Join(c.State, "instance.lock"))
	if err := lock.Lock(); err != nil {
		t.Fatal(err)
	}
	defer lock.Unlock()
	requested := make(chan struct{})
	api := &client.Client{Endpoint: client.Endpoint{Endpoint: "http://127.0.0.1:9900"}, HTTP: &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		close(requested)
		return &http.Response{StatusCode: 204, Body: http.NoBody}, nil
	})}}
	done := make(chan error, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	go func() { done <- stop(ctx, api, c, "") }()
	<-requested
	select {
	case err := <-done:
		t.Fatalf("stop returned while the daemon held its lock: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	if err := lock.Unlock(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestStartEnablesLANOnRunningProxy(t *testing.T) {
	var calls []string
	api := &client.Client{Endpoint: client.Endpoint{Endpoint: "http://127.0.0.1:9900"}, HTTP: &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		res := &http.Response{StatusCode: 204, Body: http.NoBody}
		switch r.URL.Path {
		case "/v1/info":
			res.StatusCode = 200
			res.Body = io.NopCloser(strings.NewReader(`{"scheme":"http","port":1355,"lan":false}`))
		case "/v1/proxy/lan":
			body, err := io.ReadAll(r.Body)
			if err != nil || string(body) != `{"enabled":true}` {
				t.Fatal(string(body), err)
			}
		}
		return res, nil
	})}}
	if err := reuse(t.Context(), api, config.Config{}, options{"--lan": "1"}, true); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(calls, ", "); got != "GET /v1/info, PUT /v1/proxy/lan, POST /internal/pin" {
		t.Fatal(got)
	}
}
