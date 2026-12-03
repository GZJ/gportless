// Package client accesses a local gportless management endpoint.
package client

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/GZJ/gportless/internal/protocol"
)

type Endpoint = protocol.Endpoint
type Route = protocol.Route
type Target = protocol.Target
type Record = protocol.Record

// Client sends authenticated requests to one daemon instance.
type Client struct {
	discovery string
	Endpoint
	HTTP *http.Client
}

// Open reads the endpoint and bearer token from a daemon discovery file.
func Open(path string) (*Client, error) {
	b, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	c := &Client{
		discovery: path,
		HTTP: &http.Client{
			Timeout:       5 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	if e = json.Unmarshal(b, &c.Endpoint); e != nil {
		return nil, e
	}
	u, e := url.Parse(c.Endpoint.Endpoint)
	if e != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" ||
		u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery ||
		c.Token == "" || c.Version != "v1" {
		return nil, fmt.Errorf("invalid local control endpoint")
	}
	return c, nil
}

// Key returns a random registration key for the HTTP API.
func Key() string {
	var b [32]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Do sends a request to a control API path and returns the response ETag.
func (c *Client) Do(ctx context.Context, method, path, key, tag string, body, out any) (string, error) {
	if !strings.HasPrefix(path, "/") {
		return "", fmt.Errorf("control request requires an absolute path")
	}
	var data []byte
	var e error
	if body != nil {
		data, e = json.Marshal(body)
		if e != nil {
			return "", e
		}
	}
	req, e := http.NewRequestWithContext(ctx, method, c.Endpoint.Endpoint+path, bytes.NewReader(data))
	if e != nil {
		return "", e
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Registration-Key", key)
	req.Header.Set("If-Match", tag)
	req.Header.Set("Content-Type", "application/json")
	res, e := c.HTTP.Do(req)
	if e != nil {
		return "", e
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		var detail struct{ Code, Message string }
		if json.Unmarshal(b, &detail) != nil || detail.Code == "" {
			detail.Code = res.Status
		}
		apiErr := &APIError{Status: res.StatusCode, Code: detail.Code}
		if detail.Message != "" {
			return "", fmt.Errorf("%w: %s", apiErr, detail.Message)
		}
		return "", apiErr
	}
	if out != nil {
		e = json.NewDecoder(res.Body).Decode(out)
	} else {
		_, e = io.Copy(io.Discard, res.Body)
	}
	return res.Header.Get("ETag"), e
}

// SetLAN enables or disables LAN sharing for this daemon instance.
func (c *Client) SetLAN(ctx context.Context, enabled bool) error {
	_, err := c.Do(ctx, http.MethodPut, "/v1/proxy/lan", "", "", map[string]bool{"enabled": enabled}, nil)
	return err
}

// Lease holds the original registration response and manages its active generation.
type Lease struct {
	Record
	mu                         sync.Mutex
	activeID                   string
	recoveryToken, recoveryKey string
	spec                       Route
	closed                     bool
	c                          *Client
	key                        string
}

// Register publishes a service that is already listening.
func (c *Client) Register(ctx context.Context, r Route) (*Lease, error) {
	return c.register(ctx, r, "/v1/routes")
}

// Reserve claims a route for a managed application before it is ready.
func (c *Client) Reserve(ctx context.Context, r Route) (*Lease, error) {
	return c.register(ctx, r, "/internal/reserve")
}

// Activate enables forwarding for a reserved route.
func (l *Lease) Activate(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, e := l.c.Do(ctx, "POST", "/internal/routes/"+l.activeID+"/activate", l.key, "", nil, nil)
	return e
}

func (c *Client) register(ctx context.Context, r Route, path string) (*Lease, error) {
	l := &Lease{c: c, key: Key(), spec: r}
	_, e := c.Do(ctx, "POST", path, l.key, "", r, &l.Record)
	// A dropped response may follow a committed write. Reuse the creation key
	// so that the daemon returns the original record on a retry.
	var apiErr *APIError
	if e != nil && ctx.Err() == nil && !errors.As(e, &apiErr) {
		_, e = c.Do(ctx, "POST", path, l.key, "", r, &l.Record)
	}
	if e != nil {
		return nil, e
	}
	l.activeID = l.ID
	return l, nil
}

// Persistent records retain their ID and key across daemon restarts.
func (l *Lease) ownerClient() (*Client, error) {
	if l.Lifetime != "persistent" || l.c.discovery == "" {
		return l.c, nil
	}
	c, err := Open(l.c.discovery)
	if err != nil {
		return nil, err
	}
	c.HTTP = l.c.HTTP
	return c, nil
}

// Close releases the registration. Closing a missing route succeeds.
func (l *Lease) Close(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	c, e := l.ownerClient()
	if e != nil {
		return e
	}
	_, e = c.Do(ctx, "DELETE", "/v1/routes/"+l.activeID, l.key, "", nil, nil)
	var apiErr *APIError
	if errors.As(e, &apiErr) && apiErr.Status == 404 {
		return nil
	}
	return e
}

func (l *Lease) renew(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return context.Canceled
	}
	_, err := l.c.Do(ctx, "POST", "/v1/routes/"+l.activeID+"/renew", l.key, "", nil, nil)
	if err == nil || l.c.discovery == "" {
		return err
	}
	fresh, e := Open(l.c.discovery)
	if e != nil || fresh.Token == l.c.Token {
		return err
	}
	// Preserve one creation key for retries against this daemon generation.
	// The old instance has a distinct control credential.
	if l.recoveryToken != fresh.Token {
		l.recoveryToken = fresh.Token
		l.recoveryKey = Key()
	}
	fresh.HTTP = l.c.HTTP
	var next Record
	_, e = fresh.Do(ctx, "POST", "/v1/routes", l.recoveryKey, "", l.spec, &next)
	if e != nil {
		return e
	}
	l.c = fresh
	l.key = l.recoveryKey
	l.activeID = next.ID
	return nil
}

// KeepAlive renews the lease until the context ends or renewal fails.
func (l *Lease) KeepAlive(ctx context.Context) error {
	if l.TTL <= 0 {
		return fmt.Errorf("persistent route has no lease")
	}
	ttl := time.Duration(l.TTL) * time.Second
	interval := ttl / 3
	until := time.Now().Add(ttl)
	timer := time.NewTimer(interval)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			err := l.renew(ctx)
			if err == nil {
				until = time.Now().Add(ttl)
				timer.Reset(interval)
				continue
			}
			var apiErr *APIError
			if errors.Is(err, context.Canceled) || errors.As(err, &apiErr) && apiErr.Status < 500 || !time.Now().Before(until) {
				return err
			}
			timer.Reset(time.Second)
		}
	}
}

// Lookup finds the current route for a full hostname.
func (c *Client) Lookup(ctx context.Context, host string) (Record, error) {
	var r Record
	_, e := c.Do(ctx, "GET", "/v1/hosts/"+url.PathEscape(host), "", "", nil, &r)
	return r, e
}

// List returns all active registrations sorted by hostname.
func (c *Client) List(ctx context.Context) ([]Record, error) {
	var records []Record
	_, e := c.Do(ctx, "GET", "/v1/routes", "", "", nil, &records)
	return records, e
}

// UpdatePort redirects the route to a new backend port.
func (l *Lease) UpdatePort(ctx context.Context, port int) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	path := "/v1/routes/" + l.activeID
	c, e := l.ownerClient()
	if e != nil {
		return e
	}
	tag, e := c.Do(ctx, "GET", path, "", "", nil, nil)
	if e != nil {
		return e
	}
	_, e = c.Do(ctx, "PATCH", path, l.key, tag, map[string]int{"port": port}, nil)
	if e == nil {
		l.spec.Port = port
	}
	return e
}
