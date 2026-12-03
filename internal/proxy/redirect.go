package proxy

import (
	"net/http"
	"strings"

	"github.com/GZJ/gportless/internal/config"
	"github.com/GZJ/gportless/internal/registry"
)

// Redirect preserves the request path and query for published loopback hosts.
func Redirect(c config.Config, routes *registry.Store) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := strings.ToLower(strings.TrimSuffix(requestHost(r), "."))
		if host != "localhost" {
			name, err := c.Name(host)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			if _, ok := routes.Find(name, true); !ok {
				http.NotFound(w, r)
				return
			}
		}
		path := r.URL.EscapedPath()
		if path == "" {
			path = "/"
		}
		dest := c.URL(host) + path
		if r.URL.ForceQuery || r.URL.RawQuery != "" {
			dest += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, dest, http.StatusPermanentRedirect)
	})
}
