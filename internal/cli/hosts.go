package cli

import (
	"context"
	"fmt"
	"github.com/GZJ/gportless/client"
	"github.com/GZJ/gportless/internal/config"
	"github.com/GZJ/gportless/internal/hosts"
)

func syncHosts(ctx context.Context, c config.Config, op string, o options) error {
	var names []string
	if op == "sync" {
		api, err := client.Open(c.Control)
		if err != nil {
			return fmt.Errorf("proxy unavailable: %w", err)
		}
		routes, err := api.List(ctx)
		if err != nil {
			return err
		}
		for _, r := range routes {
			if !r.Pending {
				names = append(names, r.Names()...)
			}
		}
	}
	path := o["--file"]
	if path == "" {
		path = hosts.Path()
	}
	dry := o["--dry-run"] != ""
	changed, err := hosts.Sync(path, names, dry)
	if err != nil {
		return err
	}
	switch {
	case !changed:
		fmt.Println("Hosts file is up to date:", path)
	case dry:
		fmt.Println("Hosts file would change:", path)
	default:
		fmt.Println("Updated hosts file:", path)
	}
	return nil
}
