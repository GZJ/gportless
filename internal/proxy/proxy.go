package proxy

import (
	"net"
	"net/http"
	"net/http/httputil"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/GZJ/gportless/internal/config"
	"github.com/GZJ/gportless/internal/registry"
)

func Handler(c config.Config, routes *registry.Store, transport http.RoundTripper) (http.Handler, error) {
	page, err := loadIndex(filepath.Dir(c.File))
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := r.Host
		if name, _, e := net.SplitHostPort(h); e == nil {
			h = name
		}
		if strings.EqualFold(strings.TrimSuffix(h, "."), "localhost") {
			serveIndex(w, r, routes, page)
			return
		}
		name, _ := c.Name(h)
		v, ok := routes.Find(name, true)
		if !ok {
			http.NotFound(w, r)
			return
		}
		if v.Pending {
			http.Error(w, "application starting", http.StatusServiceUnavailable)
			return
		}
		p := httputil.ReverseProxy{Transport: transport, Rewrite: func(req *httputil.ProxyRequest) {
			req.Out.URL.Scheme = "http"
			req.Out.URL.Host = net.JoinHostPort(v.Upstream.Host, strconv.Itoa(v.Upstream.Port))
			req.Out.Host = req.In.Host
			req.SetXForwarded()
		}}
		p.ServeHTTP(w, r)
	}), nil
}
