// Package service configures the current user's login startup entry.
package service

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Configure changes the next login startup without interrupting a running proxy.
func Configure(op, configFile, stateDir string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	args := []string{exe, "proxy", "start"}
	for _, flag := range []struct{ name, value string }{{"--config", configFile}, {"--state-dir", stateDir}} {
		if flag.value != "" {
			path, err := filepath.Abs(flag.value)
			if err != nil {
				return err
			}
			args = append(args, flag.name, path)
		}
	}
	for _, a := range args {
		if strings.ContainsAny(a, "\r\n\x00") {
			return fmt.Errorf("unsupported control character in startup argument")
		}
	}
	return configure(op, args)
}
