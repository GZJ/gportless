package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/GZJ/gportless/client"
	"github.com/GZJ/gportless/internal/config"
	"github.com/GZJ/gportless/internal/runner"
	"github.com/gofrs/flock"
)

func reuse(ctx context.Context, api *client.Client, c config.Config, o options, resident bool) error {
	portRequested := o["--http-port"] != "" || o["--https-port"] != ""
	wantLAN := o["--lan"] != "" || resident && c.LAN.Enabled
	if portRequested || wantLAN || o["--redirect-http-port"] != "" {
		var info struct {
			RedirectHTTPPort int
			LAN              bool
			Scheme           string
			Port             int
		}
		if _, err := api.Do(ctx, "GET", "/v1/info", "", "", nil, &info); err != nil {
			return err
		}
		if portRequested && (info.Port != c.Proxy.Port || info.Scheme != c.Proxy.Scheme) {
			return fmt.Errorf("running proxy uses %s on port %d", info.Scheme, info.Port)
		}
		if o["--redirect-http-port"] != "" && info.RedirectHTTPPort != c.Proxy.RedirectHTTPPort {
			return fmt.Errorf("restart the proxy to change the HTTP redirect listener")
		}
		if wantLAN && !info.LAN {
			if !resident {
				return fmt.Errorf("running proxy is local-only; enable sharing with gportless proxy start --lan")
			}
			if err := api.SetLAN(ctx, true); err != nil {
				var apiErr *client.APIError
				if errors.As(err, &apiErr) && (apiErr.Status == http.StatusNotFound || apiErr.Status == http.StatusMethodNotAllowed) {
					return fmt.Errorf("the running proxy needs an upgrade; restart it once with the new gportless binary: %w", err)
				}
				return err
			}
		}
	}
	if resident {
		_, err := api.Do(ctx, "POST", "/internal/pin", "", "", nil, nil)
		return err
	}
	return nil
}

func probe(ctx context.Context, c config.Config) (*client.Client, error) {
	api, err := client.Open(c.Control)
	if err == nil {
		_, err = api.Do(ctx, "GET", "/v1/info", "", "", nil, nil)
	}
	return api, err
}

func ensure(ctx context.Context, c config.Config, o options, resident bool) (*client.Client, error) {
	api, e := probe(ctx, c)
	if e == nil {
		return api, reuse(ctx, api, c, o, resident)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	bin, e := os.Executable()
	if e != nil {
		return nil, e
	}
	args := []string{"_daemon"}
	if resident {
		args = append(args, "resident")
	}
	for _, k := range []string{"--redirect-http-port", "--state-dir", "--config", "--http-port", "--https-port"} {
		if o[k] != "" {
			args = append(args, k, o[k])
		}
	}
	if e = os.MkdirAll(c.State, 0700); e != nil {
		return nil, e
	}
	path := filepath.Join(c.State, "daemon.log")
	log, e := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		return nil, e
	}
	defer log.Close()
	if o["--lan"] != "" {
		args = append(args, "--lan")
	}
	cmd := exec.Command(bin, args...)
	runner.Detach(cmd)
	cmd.Stderr = log
	var startup bytes.Buffer
	cmd.Stdout = &startup
	if e = cmd.Start(); e != nil {
		return nil, e
	}
	// A long-lived foreground registration can outlive a losing concurrent daemon start.
	failed := make(chan string, 1)
	go func() {
		cmd.Wait()
		if msg := strings.TrimSpace(startup.String()); msg != "" {
			failed <- msg
		}
	}()
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case msg := <-failed:
			return nil, fmt.Errorf("proxy did not start: %s", msg)
		case <-time.After(50 * time.Millisecond):
		}
		if api, e = probe(ctx, c); e == nil {
			return api, reuse(ctx, api, c, o, resident)
		}
	}
	return nil, fmt.Errorf("proxy did not start; see %s: %w", path, e)
}

// Wait for shutdown to release the instance lock before a caller restarts the proxy.
func stop(ctx context.Context, api *client.Client, c config.Config, force string) error {
	if _, err := api.Do(ctx, "POST", "/internal/stop?force="+force, "", "", nil, nil); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	lock := flock.New(filepath.Join(c.State, "instance.lock"))
	for {
		ok, err := lock.TryLock()
		if err != nil {
			return err
		}
		if ok {
			return lock.Unlock()
		}
		// A simultaneous start may have already taken the released lock.
		if current, err := client.Open(c.Control); err == nil && current.Token != api.Token {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("waiting for proxy shutdown: %w", ctx.Err())
		case <-time.After(25 * time.Millisecond):
		}
	}
}
