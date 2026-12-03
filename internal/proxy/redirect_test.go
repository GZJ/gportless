package proxy

import (
	"github.com/GZJ/gportless/internal/config"
	"github.com/GZJ/gportless/internal/registry"
	"net/http/httptest"
	"testing"
)

func TestRedirect(t *testing.T) {
	var c config.Config
	c.State = t.TempDir()
	c.Proxy.Scheme = "https"
	c.Proxy.Port = 14443
	c.Proxy.Suffixes = []string{"localhost"}
	s, e := registry.Open(c)
	if e != nil {
		t.Fatal(e)
	}
	h := Redirect(c, s)
	for _, host := range []string{"localhost", "absent.localhost", "outside.example"} {
		r := httptest.NewRequest("POST", "http://"+host+"/a%2Fb?q=x", nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if host == "localhost" {
			if w.Code != 308 || w.Header().Get("Location") != "https://localhost:14443/a%2Fb?q=x" {
				t.Fatal(w.Code, w.Header())
			}
		} else if w.Code != 404 {
			t.Fatal(w.Code)
		}
	}
}
