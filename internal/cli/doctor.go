package cli

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/url"
	"time"

	"github.com/GZJ/gportless/client"
)

func diagnose(ctx context.Context, c *client.Client, name, public string) error {
	var r client.Record
	if _, e := c.Do(ctx, "GET", "/v1/hosts/"+url.PathEscape(name), "", "", nil, &r); e != nil {
		return e
	}
	u, e := url.Parse(public)
	if e != nil {
		return e
	}
	p := u.Port()
	if p == "" {
		if u.Scheme == "https" {
			p = "443"
		} else {
			p = "80"
		}
	}
	addr := net.JoinHostPort(name, p)
	d := net.Dialer{Timeout: 4 * time.Second}
	var conn net.Conn
	if u.Scheme == "https" {
		td := tls.Dialer{NetDialer: &d, Config: &tls.Config{ServerName: name, MinVersion: tls.VersionTLS12}}
		conn, e = td.DialContext(ctx, "tcp", addr)
	} else {
		conn, e = d.DialContext(ctx, "tcp", addr)
	}
	if e != nil {
		return e
	}
	defer conn.Close()
	fmt.Println("proxy reachable:", public)
	up, e := d.DialContext(ctx, "tcp", net.JoinHostPort(r.Upstream.Host, fmt.Sprint(r.Upstream.Port)))
	if e != nil {
		return e
	}
	up.Close()
	fmt.Println("upstream reachable:", r.Upstream)
	return nil
}
