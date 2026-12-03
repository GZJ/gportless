package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/GZJ/gportless/client"
	"github.com/GZJ/gportless/internal/config"
	"github.com/GZJ/gportless/internal/daemon"
	"github.com/GZJ/gportless/internal/project"
	"github.com/GZJ/gportless/internal/runner"
	"github.com/GZJ/gportless/internal/service"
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
	if w[0] == "service" && w[1] != "install" {
		return service.Configure(w[1], "", "")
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
	if raw := o["--redirect-http-port"]; raw != "" {
		c.Proxy.RedirectHTTPPort, e = port(raw)
		if e != nil {
			return e
		}
	}
	if e = c.Proxy.ValidateListener(); e != nil {
		return e
	}
	switch w[0] {
	case "_daemon":
		err := daemon.Serve(ctx, c, len(w) > 1)
		if err != nil && !errors.Is(err, daemon.ErrAlreadyRunning) {
			fmt.Fprintln(os.Stdout, err)
		}
		return err
	case "hosts":
		return syncHosts(ctx, c, w[1], o)
	case "service":
		stateDir := o["--state-dir"]
		if stateDir == "" {
			stateDir = os.Getenv("GPORTLESS_STATE_DIR")
		}
		return service.Configure(w[1], o["--config"], stateDir)
	case "doctor":
		if len(w) == 1 {
			return diagnoseProxy(ctx, c, o["--json"] != "")
		}
	case "trust":
		if len(w) > 1 && w[1] == "device" {
			if c.TLS.Mode != "local_ca" {
				return errors.New("trust device needs local_ca TLS mode")
			}
			return tlslocal.Device(ctx, c.PKI, c.LAN.Address, os.Stdout)
		}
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
	case "env":
		return exportURLs(ctx, c.Control, w[1:], o["--json"] != "", os.Stdout)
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
			path = "/v1/hosts/" + url.PathEscape(hostname(w[1])) + "?match=1"
		}
	case "url", "doctor":
		if w[0] == "doctor" && strings.EqualFold(strings.TrimSuffix(w[1], "."), "localhost") {
			return diagnoseIndex(ctx, api, c)
		}
		var result struct {
			PublicURL string
			Running   bool
		}
		path := "/v1/url?hostname=" + url.QueryEscape(hostname(w[1]))
		if o["--running"] != "" {
			path += "&running=1"
		}
		_, e = api.Do(ctx, "GET", path, "", "", nil, &result)
		if e == nil && o["--running"] != "" && !result.Running {
			return errors.New("restart the proxy with the current binary to query active URLs")
		}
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
		var r client.Record
		path := ""
		if name := o["--name"]; name != "" {
			path = "/v1/hosts/" + url.PathEscape(hostname(name))
		} else {
			path = "/v1/routes/" + url.PathEscape(w[1])
		}
		tag, e := api.Do(ctx, "GET", path, "", "", nil, &r)
		if e != nil {
			return e
		}
		_, e = api.Do(ctx, "DELETE", "/v1/admin/routes/"+url.PathEscape(r.ID), "", tag, nil, nil)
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
	app := project.App{Name: w[1], Command: child}
	var e error
	if run && child == nil {
		app, e = project.Load(".", w[1])
		if e != nil {
			return e
		}
	}
	r := client.Route{Hostname: hostname(app.Name), LAN: o["--lan"] != ""}
	r.Wildcard = o["--wildcard"] != ""
	if raw := o["--alias"]; raw != "" {
		for _, name := range strings.Split(raw, ",") {
			r.Aliases = append(r.Aliases, hostname(name))
		}
	}
	if o["--upstream-https"] != "" {
		r.Scheme = "https"
		r.ServerName = o["--upstream-name"]
	}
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
	policy, e := portPolicy(c.Ports, o)
	if e != nil {
		return e
	}
	api, e := ensure(ctx, c, o, false)
	if e != nil {
		return e
	}
	var lease *client.Lease
	if run {
		lease, e = reservePort(ctx, api, r, policy)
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
	return runApp(ctx, app, lease, o["--open"] != "", c.Upstream.CAFile)
}

// Keep explicit cleanup available for instances installed under sudo by older versions.
func checkUserInvocation(words []string, uid int, sudoUser string) error {
	if uid != 0 || sudoUser == "" || sudoUser == "root" {
		return nil
	}
	switch words[0] {
	case "trust":
		if len(words) > 1 && words[1] != "device" {
			return nil
		}
	case "proxy":
		if words[1] != "start" {
			return nil
		}
	case "service", "run", "alias", "register", "_daemon":
	default:
		return nil
	}
	return fmt.Errorf("run gportless as %s without sudo to use your own certificates and routes", sudoUser)
}
