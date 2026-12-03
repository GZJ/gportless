package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiscoveryStopsAtRepositoryBoundary(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "repo")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "gportless.toml"), []byte("[apps.web]\ncommand = ['app']"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir, "web"); err == nil || !strings.Contains(err.Error(), "no gportless.toml") {
		t.Fatal(err)
	}
}

func TestInvalidProfiles(t *testing.T) {
	for _, body := range []string{
		"unknown = 1", "command = []", "cwd = 'absent'", "url_env = ['HOST']",
		"port_env = ['X']\nurl_env = ['x']", "env = { 'bad-name' = 'x' }",
	} {
		dir := t.TempDir()
		contents := "[apps.web]\n"
		if !strings.HasPrefix(body, "command") {
			contents += "command = ['app']\n"
		}
		if err := os.WriteFile(filepath.Join(dir, "gportless.toml"), []byte(contents+body), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(dir, "web"); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
}
