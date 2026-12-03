package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/GZJ/gportless/client"
	"github.com/GZJ/gportless/internal/browser"
	"github.com/GZJ/gportless/internal/project"
	"github.com/GZJ/gportless/internal/runner"
)

func runApp(ctx context.Context, app project.App, lease *client.Lease, open bool, caFile string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	port := strconv.Itoa(lease.Upstream.Port)
	addr := net.JoinHostPort(lease.Upstream.Host, port)
	alive := make(chan error, 1)
	go func() {
		readyCtx, done := context.WithTimeout(ctx, time.Duration(lease.TTL)*time.Second*2/3)
		err := waitReady(readyCtx, addr)
		done()
		if err == nil {
			err = lease.Activate(ctx)
		}
		if err == nil {
			if open {
				go func() {
					if err := browser.OpenWhenReady(ctx, lease.Upstream, lease.URL, caFile); err != nil && ctx.Err() == nil {
						fmt.Fprintf(os.Stderr, "Open %s in your browser: %v\n", lease.URL, err)
					}
				}()
			}
			err = lease.KeepAlive(ctx)
		}
		alive <- err
		cancel()
	}()
	env := slices.DeleteFunc(os.Environ(), func(item string) bool {
		key, _, _ := strings.Cut(item, "=")
		return strings.EqualFold(key, "GPORTLESS_LAN_URL")
	})
	env = append(env,
		"HOST=127.0.0.1", "PORT="+port,
		"GPORTLESS_URL="+lease.URL, "PORTLESS_URL="+lease.URL,
	)
	if lease.LANURL != "" {
		env = append(env, "GPORTLESS_LAN_URL="+lease.LANURL)
	}
	env = append(env, app.Environment(port, lease.URL)...)
	err := runner.Run(ctx, app.Command, env, app.Cwd)
	cancel()
	if heartbeat := <-alive; heartbeat != nil && !errors.Is(heartbeat, context.Canceled) {
		return heartbeat
	}
	return err
}

func waitReady(ctx context.Context, addr string) error {
	d := net.Dialer{Timeout: 200 * time.Millisecond}
	for {
		conn, e := d.DialContext(ctx, "tcp", addr)
		if e == nil {
			conn.Close()
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}
