// Package upstream connects to loopback backends and verifies their TLS identity.
package upstream

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/GZJ/gportless/internal/protocol"
)

type Transport struct{ v4, v6 *http.Transport }
type ipv6Key struct{}

func New(caFile string) (*Transport, error) {
	var roots *x509.CertPool
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, err
		}
		roots, err = x509.SystemCertPool()
		if err != nil {
			return nil, err
		}
		if !roots.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("invalid upstream CA file %s", caFile)
		}
	}
	makeTransport := func(ip string) *http.Transport {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.Proxy = nil
		tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}
		d := net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			_, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			return d.DialContext(ctx, network, net.JoinHostPort(ip, port))
		}
		return tr
	}
	return &Transport{makeTransport("127.0.0.1"), makeTransport("::1")}, nil
}

func (t *Transport) RoundTrip(r *http.Request) (*http.Response, error) {
	if v6, _ := r.Context().Value(ipv6Key{}).(bool); v6 {
		return t.v6.RoundTrip(r)
	}
	return t.v4.RoundTrip(r)
}
func (t *Transport) CloseIdleConnections() { t.v4.CloseIdleConnections(); t.v6.CloseIdleConnections() }

// Direct preserves the public HTTP Host. The transport pools TLS connections
// by certificate identity, backend port and loopback address family.
func Direct(r *http.Request, target protocol.Target) *http.Request {
	r.URL.Scheme = "http"
	if target.Scheme == "https" {
		r.URL.Scheme = "https"
	}
	host := target.Host
	if target.ServerName != "" {
		host = target.ServerName
	}
	r.URL.Host = net.JoinHostPort(host, strconv.Itoa(target.Port))
	if target.Host == "::1" {
		return r.WithContext(context.WithValue(r.Context(), ipv6Key{}, true))
	}
	return r
}
