// Package project loads application launch settings from a repository's gportless.toml.
package project

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"
)

type App struct {
	Name    string
	Cwd     string
	Command []string
	Env     map[string]string
	PortEnv []string `toml:"port_env"`
	URLEnv  []string `toml:"url_env"`
}

// Load searches from dir up to and including the nearest Git root.
func Load(dir, profile string) (App, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return App{}, err
	}
	for {
		path := filepath.Join(dir, "gportless.toml")
		var file struct{ Apps map[string]App }
		md, err := toml.DecodeFile(path, &file)
		if err == nil {
			if fields := md.Undecoded(); len(fields) != 0 {
				return App{}, fmt.Errorf("%s: unknown fields: %v", path, fields)
			}
			app, ok := file.Apps[profile]
			if !ok {
				return App{}, fmt.Errorf("%s: no app %q", path, profile)
			}
			if app.Name == "" {
				app.Name = profile
			}
			if !filepath.IsAbs(app.Cwd) {
				app.Cwd = filepath.Join(dir, app.Cwd)
			}
			if err := app.validate(); err != nil {
				return App{}, fmt.Errorf("%s: app %q: %w", path, profile, err)
			}
			return app, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return App{}, fmt.Errorf("%s: %w", path, err)
		}
		parent := filepath.Dir(dir)
		_, err = os.Lstat(filepath.Join(dir, ".git"))
		if err == nil || dir == parent {
			return App{}, fmt.Errorf("no gportless.toml found for app %q; use run NAME -- COMMAND for an inline command", profile)
		}
		if !errors.Is(err, os.ErrNotExist) {
			return App{}, err
		}
		dir = parent
	}
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func ValidEnvName(name string) bool { return envName.MatchString(name) }

func (a App) validate() error {
	if len(a.Command) == 0 || strings.TrimSpace(a.Command[0]) == "" {
		return errors.New("command must start with an executable")
	}
	for _, arg := range a.Command {
		if strings.ContainsRune(arg, 0) {
			return errors.New("command contains a NUL byte")
		}
	}
	st, err := os.Stat(a.Cwd)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("%s is not a directory", a.Cwd)
	}
	used := map[string]bool{"HOST": true, "PORT": true, "GPORTLESS_URL": true, "PORTLESS_URL": true, "GPORTLESS_LAN_URL": true}
	check := func(key string) error {
		if !ValidEnvName(key) {
			return fmt.Errorf("invalid environment variable %q", key)
		}
		k := strings.ToUpper(key)
		if used[k] {
			return fmt.Errorf("duplicate or reserved environment variable %q", key)
		}
		used[k] = true
		return nil
	}
	for k, v := range a.Env {
		if err := check(k); err != nil {
			return err
		}
		if strings.ContainsRune(v, 0) {
			return fmt.Errorf("%s contains a NUL byte", k)
		}
	}
	for _, names := range [][]string{a.PortEnv, a.URLEnv} {
		for _, k := range names {
			if err := check(k); err != nil {
				return err
			}
		}
	}
	return nil
}

// Environment returns overrides for the child, preserving inherited project defaults.
func (a App) Environment(port, publicURL string) []string {
	var env []string
	addDefault := func(k, v string) {
		if _, ok := os.LookupEnv(k); !ok {
			env = append(env, k+"="+v)
		}
	}
	for k, v := range a.Env {
		addDefault(k, v)
	}
	for _, k := range a.URLEnv {
		addDefault(k, publicURL)
	}
	for _, k := range a.PortEnv {
		env = append(env, k+"="+port)
	}
	return env
}
