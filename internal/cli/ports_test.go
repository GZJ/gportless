package cli

import (
	"encoding/json"
	"github.com/GZJ/gportless/client"
	"github.com/GZJ/gportless/internal/config"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestStablePortFallback(t *testing.T) {
	var reject int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in client.Route
		json.NewDecoder(r.Body).Decode(&in)
		if in.Port == reject {
			w.WriteHeader(409)
			w.Write([]byte(`{"code":"port_in_use"}`))
			return
		}
		json.NewEncoder(w).Encode(client.Record{Upstream: client.Target{Port: in.Port}})
	}))
	defer srv.Close()
	api := &client.Client{Endpoint: client.Endpoint{Endpoint: srv.URL}, HTTP: srv.Client()}
	policy := config.Ports{Strategy: "stable", Min: 38500, Max: 38550}
	get := func() int {
		l, err := reservePort(t.Context(), api, client.Route{Hostname: "web.localhost"}, policy)
		if err != nil {
			t.Fatal(err)
		}
		return l.Upstream.Port
	}
	first := get()
	if get() != first {
		t.Fatal("unstable port")
	}
	reject = first
	if next := get(); next == first || next < policy.Min || next > policy.Max {
		t.Fatal(next)
	}
}
