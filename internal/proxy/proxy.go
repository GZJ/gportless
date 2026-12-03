package proxy

import (
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/GZJ/gportless/internal/config"
	"github.com/GZJ/gportless/internal/protocol"
	"github.com/GZJ/gportless/internal/registry"
)

func requestHost(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.Host); err == nil {
		return host
	}
	return r.Host
}

func Handler(c config.Config, routes *registry.Store, transport http.RoundTripper) (http.Handler, error) {
	page, err := loadIndex(filepath.Dir(c.File))
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := requestHost(r)
		if strings.EqualFold(strings.TrimSuffix(host, "."), "localhost") {
			serveIndex(w, r, routes, page)
			return
		}
		name, _ := c.Name(host)
		v, ok := routes.Find(name, true)
		if !ok {
			http.NotFound(w, r)
			return
		}
		if v.Pending {
			http.Error(w, "application starting", http.StatusServiceUnavailable)
			return
		}
		forward(w, r, v.Upstream, transport)
	}), nil
}

// LANHandler is installed only on the selected interface. It never falls back
// to the loopback router, even if a client supplies a local Host header.
func LANHandler(routes *registry.Store, transport http.RoundTripper, subnet netip.Prefix) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil || !subnet.Contains(peer.Addr().Unmap()) {
			http.Error(w, "outside LAN subnet", http.StatusForbidden)
			return
		}
		host := requestHost(r)
		v, ok := routes.FindLAN(host)
		if !ok {
			http.NotFound(w, r)
			return
		}
		if r.TLS != nil && !strings.EqualFold(strings.TrimSuffix(host, "."), strings.TrimSuffix(r.TLS.ServerName, ".")) {
			http.Error(w, "TLS name and Host differ", http.StatusMisdirectedRequest)
			return
		}
		forward(w, r, v.Upstream, transport)
	})
}

func forward(w http.ResponseWriter, r *http.Request, target protocol.Target, transport http.RoundTripper) {
	p := httputil.ReverseProxy{Transport: transport, Rewrite: func(req *httputil.ProxyRequest) {
		req.Out.URL.Scheme = "http"
		req.Out.URL.Host = net.JoinHostPort(target.Host, strconv.Itoa(target.Port))
		req.Out.Host = req.In.Host
		req.SetXForwarded()
	}}
	p.ServeHTTP(w, r)
}
