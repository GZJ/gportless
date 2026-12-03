package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/GZJ/gportless/client"
	"github.com/GZJ/gportless/internal/config"
	"github.com/GZJ/gportless/internal/daemon"
	"github.com/GZJ/gportless/internal/runner"
	"github.com/GZJ/gportless/internal/tlslocal"
)

func hostname(name string) string {
	if !strings.Contains(name, ".") {
		return name + ".localhost"
	}
	return name
}

func port(s string) (int, error) {
	n, e := strconv.Atoi(s)
	if e != nil || n < 1 || n > 65535 {
		return 0, fmt.Errorf("invalid port %q", s)
	}
	return n, nil
}

func printJSON(v any) error { return json.NewEncoder(os.Stdout).Encode(v) }
func Run(ctx context.Context, args []string) error {
	if len(args) > 0 && args[0] == "_supervise" {
		return runner.Supervise(ctx, args[1:])
	}
	if len(args) == 1 && (args[0] == "version" || args[0] == "--version") {
		return printVersion(os.Stdout)
	}
	if len(args) == 0 || args[0] == "--help" || args[0] == "help" {
		fmt.Println(usage)
		return nil
	}
	w, o, child, e := parse(args)
	if e != nil {
		return e
	}
	if err := checkUserInvocation(w, os.Geteuid(), os.Getenv("SUDO_USER")); err != nil {
		return err
	}
	c, e := config.Load(o["--config"], o["--state-dir"])
	if e != nil {
		return e
	}
	if o["--lan"] != "" {
		c.LAN.Enabled = true
	}
	for _, scheme := range []string{"http", "https"} {
		if v := o["--"+scheme+"-port"]; v != "" {
			c.Proxy.Port, e = port(v)
			if e != nil {
				return e
			}
			c.Proxy.Scheme = scheme
		}
	}
	switch w[0] {
	case "_daemon":
		err := daemon.Serve(ctx, c, len(w) > 1)
		if err != nil && !errors.Is(err, daemon.ErrAlreadyRunning) {
			fmt.Fprintln(os.Stdout, err)
		}
		return err
	case "trust":
		return tlslocal.Trust(c.PKI, w[1:])
	case "proxy":
		if w[1] == "start" {
			if o["--foreground"] != "" {
				return daemon.Serve(ctx, c, true)
			}
			_, e := ensure(ctx, c, o, true)
			return e
		}
	case "run", "alias", "register":
		return attach(ctx, c, o, w, child)
	}
	api, e := client.Open(c.Control)
	if e != nil {
		return fmt.Errorf("proxy unavailable: %w", e)
	}
	path := ""
	switch w[0] {
	case "proxy":
		switch w[1] {
		case "status":
			path = "/v1/info"
		case "stop":
			return stop(ctx, api, c, o["--force"])
		}
	case "routes":
		path = "/v1/routes"
		if len(w) == 2 {
			path = "/v1/hosts/" + url.PathEscape(hostname(w[1]))
		}
	case "url", "doctor":
		if w[0] == "doctor" && strings.EqualFold(strings.TrimSuffix(w[1], "."), "localhost") {
			return diagnoseIndex(ctx, api, c)
		}
		var result struct{ PublicURL string }
		_, e = api.Do(ctx, "GET", "/v1/url?hostname="+url.QueryEscape(hostname(w[1])), "", "", nil, &result)
		if e != nil {
			return e
		}
		if w[0] == "doctor" {
			return diagnose(ctx, api, hostname(w[1]), result.PublicURL)
		}
		fmt.Println(result.PublicURL)
		return nil
	case "unregister":
		if o["--all"] != "" {
			var result struct{ Removed int }
			if _, err := api.Do(ctx, "POST", "/internal/clear-routes", "", "", nil, &result); err != nil {
				return err
			}
			_, err := fmt.Printf("Registrations removed: %d\n", result.Removed)
			return err
		}
		tag, e := api.Do(ctx, "GET", "/v1/routes/"+url.PathEscape(w[1]), "", "", nil, nil)
		if e != nil {
			return e
		}
		_, e = api.Do(ctx, "DELETE", "/v1/admin/routes/"+url.PathEscape(w[1]), "", tag, nil, nil)
		return e
	}
	if path == "" {
		return fmt.Errorf("unsupported invocation %q", w)
	}
	var out json.RawMessage
	_, e = api.Do(ctx, "GET", path, "", "", nil, &out)
	if e != nil {
		return e
	}
	return printJSON(out)
}

func attach(ctx context.Context, c config.Config, o options, w, child []string) error {
	run := w[0] == "run"
	r := client.Route{Hostname: hostname(w[1]), LAN: o["--lan"] != ""}
	var e error
	if run {
		if raw := o["--app-port"]; raw != "" {
			r.Port, e = port(raw)
		}
	} else {
		r.Port, e = port(w[2])
	}
	if e != nil {
		return e
	}
	if w[0] == "alias" || o["--persistent"] != "" {
		r.Lifetime = "persistent"
	}
	if v := o["--ttl"]; v != "" {
		d, e := time.ParseDuration(v)
		if e != nil || d%time.Second != 0 || d < 15*time.Second || d > 600*time.Second {
			return fmt.Errorf("invalid TTL")
		}
		r.TTL = int(d / time.Second)
	}
	api, e := ensure(ctx, c, o, false)
	if e != nil {
		return e
	}
	var lease *client.Lease
	if run {
		probe, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(r.Port)))
		if err != nil {
			return err
		}
		r.Port = probe.Addr().(*net.TCPAddr).Port
		lease, e = api.Reserve(ctx, r)
		probe.Close()
	} else {
		lease, e = api.Register(ctx, r)
	}
	if e != nil {
		return e
	}
	if lease.Lifetime != "persistent" {
		defer func() {
			end, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			lease.Close(end)
		}()
	}
	if o["--json"] != "" {
		e = printJSON(lease.Record)
	} else {
		_, e = fmt.Println(lease.URL, lease.ID)
		if e == nil && lease.LANURL != "" {
			_, e = fmt.Println(lease.LANURL)
		}
	}
	if e != nil || lease.Lifetime == "persistent" {
		return e
	}
	if !run {
		return lease.KeepAlive(ctx)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	alive := make(chan error, 1)
	go func() {
		addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(r.Port))
		readyCtx, done := context.WithTimeout(ctx, time.Duration(lease.TTL)*time.Second*2/3)
		err := waitReady(readyCtx, addr)
		done()
		if err == nil {
			err = lease.Activate(ctx)
		}
		if err == nil {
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
		"HOST=127.0.0.1", "PORT="+strconv.Itoa(r.Port),
		"GPORTLESS_URL="+lease.URL, "PORTLESS_URL="+lease.URL,
	)
	if lease.LANURL != "" {
		env = append(env, "GPORTLESS_LAN_URL="+lease.LANURL)
	}
	e = runner.Run(ctx, child, env)
	cancel()
	if heartbeat := <-alive; heartbeat != nil && !errors.Is(heartbeat, context.Canceled) {
		return heartbeat
	}
	return e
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

// Keep explicit cleanup available for instances installed under sudo by older versions.
func checkUserInvocation(words []string, uid int, sudoUser string) error {
	if uid != 0 || sudoUser == "" || sudoUser == "root" {
		return nil
	}
	switch words[0] {
	case "trust":
		if len(words) > 1 {
			return nil
		}
	case "proxy":
		if words[1] != "start" {
			return nil
		}
	case "run", "alias", "register", "_daemon":
	default:
		return nil
	}
	return fmt.Errorf("run gportless as %s without sudo to use your own certificates and routes", sudoUser)
}
