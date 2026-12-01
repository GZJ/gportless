package client

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestRegisterRetriesLostResponseWithSameKey(t *testing.T) {
	var first string
	var calls int
	api := Client{Endpoint: Endpoint{Endpoint: "http://127.0.0.1:8080"}, HTTP: &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			key := req.Header.Get("Registration-Key")
			if calls == 1 {
				first = key
				return nil, errors.New("lost response")
			}
			if key == "" || key != first {
				t.Fatal("registration key changed on retry")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"id":"route"}`))}, nil
		}),
	}}
	lease, err := api.Register(context.Background(), Route{Hostname: "api.localhost", Port: 8080})
	if err != nil || calls != 2 || lease.ID != "route" {
		t.Fatal(lease, calls, err)
	}
}

func TestDoRequiresAnAbsolutePath(t *testing.T) {
	var api Client
	if _, err := api.Do(context.Background(), http.MethodGet, "missing/slash", "", "", nil, nil); err == nil {
		t.Fatal("invalid request path accepted")
	}
}

func TestPersistentOwnerAfterRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "control.json")
	if err := os.WriteFile(path, []byte(`{"endpoint":"http://127.0.0.1:8001","token":"new","apiVersion":"v1"}`), 0600); err != nil {
		t.Fatal(err)
	}
	calls := 0
	api := &Client{discovery: path, Endpoint: Endpoint{Endpoint: "http://127.0.0.1:8000", Token: "old"}, HTTP: &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			if req.URL.Port() != "8001" || req.Header.Get("Authorization") != "Bearer new" {
				t.Fatalf("stale discovery for %s", req.Method)
			}
			return &http.Response{StatusCode: 200, Body: http.NoBody, Header: http.Header{"Etag": {"v1"}}}, nil
		}),
	}}
	lease := Lease{Record: Record{Lifetime: "persistent"}, c: api, activeID: "r_old", key: "owner"}
	if err := lease.UpdatePort(context.Background(), 8081); err != nil {
		t.Fatal(err)
	}
	if err := lease.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatal(calls)
	}
}
