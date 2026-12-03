package cli

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"github.com/GZJ/gportless/internal/config"
	"github.com/GZJ/gportless/internal/tlslocal"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/GZJ/gportless/client"
)

func diagnose(ctx context.Context, c *client.Client, name, public string) error {
	var r client.Record
	if _, e := c.Do(ctx, "GET", "/v1/hosts/"+url.PathEscape(name)+"?match=1", "", "", nil, &r); e != nil {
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

func diagnoseIndex(ctx context.Context, api *client.Client, c config.Config) error {
	var info struct {
		Scheme, TLSMode string
		Port            int
	}
	if _, err := api.Do(ctx, "GET", "/v1/info", "", "", nil, &info); err != nil {
		return err
	}
	addr := net.JoinHostPort("127.0.0.1", fmt.Sprint(info.Port))
	dialer := &net.Dialer{Timeout: 4 * time.Second}
	if info.Scheme == "http" {
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err != nil {
			return err
		}
		defer conn.Close()
	} else {
		td := tls.Dialer{NetDialer: dialer, Config: &tls.Config{ServerName: "localhost", MinVersion: tls.VersionTLS12}}
		if info.TLSMode == "local_ca" {
			if err := tlslocal.Trust(c.PKI, []string{"status"}); err != nil {
				return err
			}
			roots := x509.NewCertPool()
			pem, err := os.ReadFile(filepath.Join(c.PKI, "ca.pem"))
			if err != nil {
				return err
			}
			if !roots.AppendCertsFromPEM(pem) {
				return fmt.Errorf("invalid local CA")
			}
			td.Config.RootCAs = roots
			conn, err := td.DialContext(ctx, "tcp", addr)
			if err != nil {
				return fmt.Errorf("localhost:%d failed verification with this user's development CA: %w", info.Port, err)
			}
			conn.Close()
			td.Config.RootCAs = nil
		}
		conn, err := td.DialContext(ctx, "tcp", addr)
		if err != nil {
			return fmt.Errorf("system TLS verification failed: %w", err)
		}
		conn.Close()
	}
	fmt.Printf("proxy reachable: %s://localhost:%d\n", info.Scheme, info.Port)
	return nil
}

func diagnoseProxy(ctx context.Context, c config.Config, asJSON bool) error {
	report := struct {
		OK          bool   `json:"ok"`
		ControlFile string `json:"controlFile"`
		URL         string `json:"url,omitempty"`
		Active      int    `json:"activeRoutes"`
		Pending     int    `json:"pendingRoutes"`
		Error       string `json:"error,omitempty"`
	}{ControlFile: c.Control}
	check := func() error {
		api, err := client.Open(c.Control)
		if err != nil {
			return err
		}
		if _, err = api.Do(ctx, "GET", "/v1/info", "", "", nil, &c.Proxy); err != nil {
			return err
		}
		if err = c.Proxy.ValidateListener(); err != nil {
			return err
		}
		report.URL = c.URL("localhost")
		records, err := api.List(ctx)
		if err != nil {
			return err
		}
		for _, r := range records {
			if r.Pending {
				report.Pending++
			} else {
				report.Active++
			}
		}
		d := &net.Dialer{Timeout: 4 * time.Second}
		addr := net.JoinHostPort("127.0.0.1", fmt.Sprint(c.Proxy.Port))
		var conn net.Conn
		if c.Proxy.Scheme == "https" {
			td := tls.Dialer{NetDialer: d, Config: &tls.Config{ServerName: "localhost", MinVersion: tls.VersionTLS12}}
			conn, err = td.DialContext(ctx, "tcp", addr)
		} else {
			conn, err = d.DialContext(ctx, "tcp", addr)
		}
		if err != nil {
			return err
		}
		return conn.Close()
	}
	err := check()
	report.OK = err == nil
	if err != nil {
		report.Error = err.Error()
	}
	if asJSON {
		return errors.Join(err, printJSON(report))
	}
	if err == nil {
		fmt.Printf("Proxy reachable at %s (%d active, %d pending)\n", report.URL, report.Active, report.Pending)
	}
	return err
}
