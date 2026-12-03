package daemon

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/GZJ/gportless/internal/config"
	"github.com/GZJ/gportless/internal/proxy"
	"github.com/GZJ/gportless/internal/registry"
	"github.com/GZJ/gportless/internal/tlslocal"
)

// Both listeners use the same certificate source. Only the loopback listener
// accepts the service index and private hostnames.
func listenerTLS(c config.Config, routes *registry.Store) (local, shared *tls.Config, err error) {
	if c.Proxy.Scheme != "https" {
		return nil, nil, nil
	}
	local = &tls.Config{MinVersion: tls.VersionTLS12}
	shared = local.Clone()
	var cert func(string) (*tls.Certificate, error)
	switch c.TLS.Mode {
	case "local_ca":
		ca, err := tlslocal.Load(c.PKI)
		if err != nil {
			return nil, nil, err
		}
		cert = ca.Leaf
		local.GetCertificate = func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			name := strings.ToLower(strings.TrimSuffix(hello.ServerName, "."))
			if name != "localhost" {
				if _, ok := routes.Find(name, true); !ok {
					return nil, fmt.Errorf("unknown SNI")
				}
			}
			return ca.Leaf(name)
		}
	case "custom":
		pair, err := tls.LoadX509KeyPair(c.TLS.Cert, c.TLS.Key)
		if err != nil {
			return nil, nil, err
		}
		local.Certificates = []tls.Certificate{pair}
		cert = func(string) (*tls.Certificate, error) { return &pair, nil }
	default:
		return nil, nil, fmt.Errorf("unknown TLS mode %q", c.TLS.Mode)
	}
	shared.GetCertificate = func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
		name := strings.ToLower(strings.TrimSuffix(hello.ServerName, "."))
		if _, ok := routes.FindLAN(name); !ok {
			return nil, fmt.Errorf("unknown LAN SNI")
		}
		return cert(name)
	}
	return local, shared, nil
}

type proxyListener struct {
	net.Listener
	server *http.Server
}

func (l proxyListener) serve() error {
	if l.server.TLSConfig != nil {
		return l.server.ServeTLS(l.Listener, "", "")
	}
	return l.server.Serve(l.Listener)
}

func listenProxy(c config.Config, ip string, h http.Handler, tc *tls.Config) (proxyListener, error) {
	l, err := net.Listen("tcp", net.JoinHostPort(ip, strconv.Itoa(c.Proxy.Port)))
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			err = fmt.Errorf("%w; choose an available high port with --%s-port", err, c.Proxy.Scheme)
		}
		return proxyListener{}, err
	}
	return proxyListener{l, &http.Server{Handler: h, TLSConfig: tc.Clone(), ReadHeaderTimeout: 10 * time.Second}}, nil
}

func openLoopback(c config.Config, routes *registry.Store, transport http.RoundTripper, tc *tls.Config) ([]proxyListener, error) {
	handler, err := proxy.Handler(c, routes, transport)
	if err != nil {
		return nil, fmt.Errorf("load service index: %w", err)
	}
	opened, err := listenLoopback(c, handler, tc)
	if err != nil {
		return nil, err
	}
	if c.Proxy.RedirectHTTPPort != 0 {
		redirect := proxy.Redirect(c, routes)
		c.Proxy.Scheme, c.Proxy.Port = "http", c.Proxy.RedirectHTTPPort
		extra, err := listenLoopback(c, redirect, nil)
		if err != nil {
			for _, l := range opened {
				l.Close()
			}
			return nil, fmt.Errorf("open HTTP redirect listener: %w", err)
		}
		opened = append(opened, extra...)
	}
	return opened, nil
}
func listenLoopback(c config.Config, handler http.Handler, tc *tls.Config) ([]proxyListener, error) {
	var opened []proxyListener
	for _, ip := range []string{"127.0.0.1", "::1"} {
		l, err := listenProxy(c, ip, handler, tc)
		if err != nil {
			if ip == "::1" && (errors.Is(err, syscall.EADDRNOTAVAIL) || errors.Is(err, syscall.EAFNOSUPPORT)) {
				continue
			}
			for _, l := range opened {
				l.Close()
			}
			return nil, err
		}
		opened = append(opened, l)
	}
	return opened, nil
}
