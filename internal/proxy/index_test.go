package proxy

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/GZJ/gportless/internal/config"
	"github.com/GZJ/gportless/internal/protocol"
	"github.com/GZJ/gportless/internal/registry"
)

func TestLocalhostIndex(t *testing.T) {
	var c config.Config
	c.State = t.TempDir()
	c.File = filepath.Join(c.State, "config.toml")
	c.Proxy.Scheme, c.Proxy.Port = "http", 1355
	c.Proxy.Suffixes = []string{"localhost"}
	store, err := registry.Open(c)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := Handler(c, store, nil)
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, url string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(method, url, nil))
		return w
	}
	const index = "http://localhost:1355/"
	if w := request("GET", index); w.Code != 200 || !strings.Contains(w.Body.String(), "No services registered.") {
		t.Fatal(w)
	}
	key := strings.Repeat("a", 64)
	row, _, err := store.Create(protocol.Route{Hostname: "api.localhost", Port: 8080}, key, false)
	if err != nil {
		t.Fatal(err)
	}
	w := request("GET", index)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `href="http://api.localhost:1355"`) || !strings.Contains(w.Body.String(), "127.0.0.1:8080") || strings.Contains(w.Body.String(), row.ID) {
		t.Fatal(w)
	}
	if w := request("HEAD", index); w.Code != 200 || w.Body.Len() != 0 {
		t.Fatal(w)
	}
	if w := request("POST", index); w.Code != 405 {
		t.Fatal(w)
	}
	for _, url := range []string{index + "missing", "http://unknown.localhost:1355/"} {
		if w := request("GET", url); w.Code != 404 || strings.Contains(w.Body.String(), "api.localhost") {
			t.Fatal(w)
		}
	}
}

func TestInstallAndReloadIndex(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "config")
	if _, err := loadIndex(dir); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "index.html")
	if data, err := os.ReadFile(path); err != nil || string(data) != indexHTML {
		t.Fatal("missing default template", err)
	}
	if err := os.WriteFile(path, []byte("local page"), 0600); err != nil {
		t.Fatal(err)
	}
	page, err := loadIndex(dir)
	if err != nil {
		t.Fatal(err)
	}
	var rendered strings.Builder
	if err := page.Execute(&rendered, nil); err != nil || rendered.String() != "local page" {
		t.Fatal(rendered.String(), err)
	}
}
