package proxy

import (
	"bytes"
	_ "embed"
	"github.com/GZJ/gportless/internal/state"
	"github.com/gofrs/flock"
	"html/template"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"github.com/GZJ/gportless/internal/protocol"
	"github.com/GZJ/gportless/internal/registry"
)

//go:embed index.html
var indexHTML string

func loadIndex(dir string) (*template.Template, error) {
	path := filepath.Join(dir, "index.html")
	src, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
		// Instances with different state directories can share this template.
		lock := flock.New(path + ".lock")
		if err := lock.Lock(); err != nil {
			return nil, err
		}
		defer lock.Unlock()
		src, err = os.ReadFile(path)
		if os.IsNotExist(err) {
			src = []byte(indexHTML)
			err = state.Write(path, src)
		}
	}
	if err != nil {
		return nil, err
	}
	return template.New(path).Funcs(template.FuncMap{
		"address": func(target protocol.Target) string {
			return net.JoinHostPort(target.Host, strconv.Itoa(target.Port))
		},
	}).Parse(string(src))
}

func serveIndex(w http.ResponseWriter, r *http.Request, routes *registry.Store, page *template.Template) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
	if r.Method == http.MethodGet {
		var buf bytes.Buffer
		if err := page.Execute(&buf, routes.List()); err != nil {
			http.Error(w, "cannot render service list", http.StatusInternalServerError)
			return
		}
		_, _ = buf.WriteTo(w)
	}
}
