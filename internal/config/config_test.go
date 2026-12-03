package config

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestDefaultConfigAndExplicitInstance(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	if runtime.GOOS == "windows" {
		t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	}
	dir := filepath.Join(home, ".config", "gportless")
	if e := os.MkdirAll(dir, 0700); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "config.toml")
	if e := os.WriteFile(path, []byte("[proxy]\nscheme='https'\nport=14443\nallowed_hosts=['API.EXAMPLE.TEST.']\n"), 0600); e != nil {
		t.Fatal(e)
	}
	state := t.TempDir()
	c, e := Load("", state)
	if e != nil {
		t.Fatal(e)
	}
	if c.File != path || c.Control != filepath.Join(state, "control.json") || c.URL("api.example.test") != "https://api.example.test:14443" {
		t.Fatal(c)
	}
	if _, e = c.Name("API.EXAMPLE.TEST."); e != nil {
		t.Fatal(e)
	}
	if _, e = c.Name("badlocalhost"); e == nil {
		t.Fatal("invalid suffix accepted")
	}
}

func TestLANConfiguration(t *testing.T) {
	file := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(file, []byte("[lan]\nenabled=true\naddress='192.168.1.20'\ndomain='LAN.'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(file, t.TempDir())
	if err != nil || !cfg.LAN.Enabled || cfg.LAN.Domain != "lan" || cfg.LAN.Address != "192.168.1.20" {
		t.Fatal(cfg.LAN, err)
	}
	if host, ok := cfg.LAN.Hostname("api.localhost"); !ok || host != "api.lan" {
		t.Fatal(host, ok)
	}
	if host, ok := cfg.LAN.Hostname("site.demo.localhost"); !ok || host != "site.demo.lan" {
		t.Fatal(host, ok)
	}
	for _, host := range []string{"localhost", "foo..localhost", "foo.example.com"} {
		if _, ok := cfg.LAN.Hostname(host); ok {
			t.Fatal(host)
		}
	}
	for _, addr := range []string{"127.0.0.1", "::1", "0.0.0.0", "8.8.8.8", "invalid"} {
		l := LAN{Domain: "local", Address: addr}
		if err := l.validate(); err == nil {
			t.Fatal(addr)
		}
	}
}
