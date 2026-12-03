package browser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestWaitHTTPUsesPublicHostAndWaitsThroughStartup(t *testing.T) {
	var requests atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "web.localhost:1355" || r.URL.Path != "/" {
			t.Errorf("unexpected probe: %s %s", r.Host, r.URL)
		}
		if requests.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		http.Redirect(w, r, "/login", http.StatusFound)
	}))
	defer s.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := waitHTTP(ctx, strings.TrimPrefix(s.URL, "http://"), "web.localhost:1355"); err != nil || requests.Load() != 2 {
		t.Fatalf("waitHTTP: %v, requests: %d", err, requests.Load())
	}
}
