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
