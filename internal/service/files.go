//go:build !windows

package service

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/GZJ/gportless/internal/state"
)

func definition(platform string, args []string, env map[string]string) string {
	keys := slices.Sorted(maps.Keys(env))
	args = append(append([]string(nil), args...), "--foreground")
	var b strings.Builder
	if platform == "darwin" {
		b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>Label</key><string>com.github.gzj.gportless</string><key>RunAtLoad</key><true/><key>ProgramArguments</key><array>`)
		for _, arg := range args {
			b.WriteString("<string>")
			xml.EscapeText(&b, []byte(arg))
			b.WriteString("</string>")
		}
		b.WriteString("</array>")
		if len(keys) > 0 {
			b.WriteString("<key>EnvironmentVariables</key><dict>")
			for _, key := range keys {
				b.WriteString("<key>" + key + "</key><string>")
				xml.EscapeText(&b, []byte(env[key]))
				b.WriteString("</string>")
			}
			b.WriteString("</dict>")
		}
		b.WriteString("</dict></plist>\n")
	} else {
		b.WriteString("[Unit]\nDescription=gportless local development proxy\n[Service]\nType=simple\nExecStart=")
		for i, arg := range args {
			if i > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(strconv.Quote(strings.NewReplacer("%", "%%", "$", "$$").Replace(arg)))
		}
		for _, key := range keys {
			b.WriteString("\nEnvironment=" + strconv.Quote(key+"="+strings.ReplaceAll(env[key], "%", "%%")))
		}
		b.WriteString("\n[Install]\nWantedBy=default.target\n")
	}
	return b.String()
}

func configure(op string, args []string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	var path, link string
	switch runtime.GOOS {
	case "linux":
		base := os.Getenv("XDG_CONFIG_HOME")
		if !filepath.IsAbs(base) {
			base = filepath.Join(home, ".config")
		}
		dir := filepath.Join(base, "systemd", "user")
		path = filepath.Join(dir, "gportless.service")
		link = filepath.Join(dir, "default.target.wants", "gportless.service")
	case "darwin":
		path = filepath.Join(home, "Library", "LaunchAgents", "com.github.gzj.gportless.plist")
	default:
		return fmt.Errorf("unsupported login platform %s", runtime.GOOS)
	}
	env := map[string]string{}
	for _, key := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME"} {
		if value := os.Getenv(key); filepath.IsAbs(value) {
			if strings.ContainsAny(value, "\r\n") {
				return fmt.Errorf("unsupported newline in %s", key)
			}
			env[key] = value
		}
	}
	return manageFiles(op, path, link, []byte(definition(runtime.GOOS, args, env)))
}

func manageFiles(op, path, link string, data []byte) error {
	existing, err := os.ReadFile(path)
	exists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	target := "../" + filepath.Base(path)
	enabled := exists
	if link != "" {
		dest, err := os.Readlink(link)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err == nil && dest != target && dest != path {
			return fmt.Errorf("unexpected startup link %s", link)
		}
		enabled = exists && err == nil
	}
	switch op {
	case "status":
		fmt.Printf("Login startup enabled: %t\n", enabled)
	case "install":
		if !bytes.Equal(existing, data) {
			if err := state.Write(path, data); err != nil {
				return err
			}
		}
		if link != "" && !enabled {
			if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
				return err
			}
			if _, err := os.Readlink(link); errors.Is(err, os.ErrNotExist) {
				return os.Symlink(target, link)
			}
		}
	case "uninstall":
		for _, p := range []string{link, path} {
			if p != "" {
				if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
			}
		}
	}
	return nil
}
