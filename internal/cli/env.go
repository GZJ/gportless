package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/GZJ/gportless/client"
	"github.com/GZJ/gportless/internal/config"
	"github.com/GZJ/gportless/internal/project"
)

func exportURLs(ctx context.Context, control string, args []string, asJSON bool, out io.Writer) error {
	type binding struct{ key, host string }
	keys := make(map[string]bool, len(args))
	bindings := make([]binding, 0, len(args))
	for _, arg := range args {
		key, name, ok := strings.Cut(arg, "=")
		if !ok || !project.ValidEnvName(key) || name == "" {
			return fmt.Errorf("expected KEY=NAME, got %q", arg)
		}
		if keys[strings.ToUpper(key)] {
			return fmt.Errorf("duplicate environment variable %q", key)
		}
		keys[strings.ToUpper(key)] = true
		bindings = append(bindings, binding{key, hostname(name)})
	}
	api, err := client.Open(control)
	if err != nil {
		return fmt.Errorf("proxy unavailable: %w", err)
	}
	var cfg config.Config
	if _, err := api.Do(ctx, "GET", "/v1/info", "", "", nil, &cfg.Proxy); err != nil {
		return err
	}
	if err := cfg.Proxy.ValidateListener(); err != nil {
		return err
	}
	values := make(map[string]string, len(bindings))
	var shell strings.Builder
	for _, b := range bindings {
		n, err := cfg.Name(b.host)
		if err != nil {
			return fmt.Errorf("%s: %w", b.host, err)
		}
		values[b.key] = cfg.URL(n)
		fmt.Fprintf(&shell, "export %s='%s'\n", b.key, values[b.key])
	}
	if asJSON {
		return json.NewEncoder(out).Encode(values)
	}
	_, err = io.WriteString(out, shell.String())
	return err
}
