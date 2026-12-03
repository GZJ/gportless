package control

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"

	"github.com/GZJ/gportless/internal/config"
	"github.com/GZJ/gportless/internal/protocol"
	"github.com/GZJ/gportless/internal/registry"
)

func JSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func Error(w http.ResponseWriter, e error) {
	var f registry.Failure
	if !errors.As(e, &f) {
		f = registry.Failure{Status: 500, Code: "internal_error"}
		fmt.Fprintln(os.Stderr, e)
	}
	JSON(w, f.Status, map[string]string{"code": f.Code})
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		Error(w, registry.Failure{Status: 400, Code: "invalid_json"})
		return false
	}
	return true
}

func Routes(mux *http.ServeMux, cfg config.Config, store *registry.Store) {
	mux.HandleFunc("GET /v1/url", func(w http.ResponseWriter, r *http.Request) {
		n, e := cfg.Name(r.URL.Query().Get("hostname"))
		if e != nil {
			Error(w, registry.Failure{Status: 400, Code: "invalid_hostname"})
			return
		}
		if r.URL.Query().Get("running") == "1" {
			route, ok := store.Match(n)
			if !ok || route.Pending {
				Error(w, registry.Failure{Status: 404, Code: "route_not_active"})
				return
			}
			JSON(w, 200, map[string]any{"publicUrl": cfg.URL(n), "running": true})
			return
		}
		JSON(w, 200, map[string]string{"publicUrl": cfg.URL(n)})
	})
	mux.HandleFunc("GET /v1/routes", func(w http.ResponseWriter, r *http.Request) { JSON(w, 200, store.List()) })
	mux.HandleFunc("POST /internal/clear-routes", func(w http.ResponseWriter, r *http.Request) {
		n, err := store.Clear()
		if err != nil {
			Error(w, err)
			return
		}
		JSON(w, http.StatusOK, map[string]int{"removed": n})
	})
	lookup := func(byName bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			v := r.PathValue("id")
			if byName {
				v, _ = cfg.Name(v)
			}
			var route protocol.Record
			var ok bool
			if byName && r.URL.Query().Get("match") == "1" {
				route, ok = store.Match(v)
			} else {
				route, ok = store.Find(v, byName)
			}
			if !ok {
				Error(w, registry.Failure{Status: 404, Code: "route_not_found"})
				return
			}
			w.Header().Set("ETag", registry.Tag(route))
			JSON(w, 200, route)
		}
	}
	mux.HandleFunc("GET /v1/routes/{id}", lookup(false))
	mux.HandleFunc("GET /v1/hosts/{id}", lookup(true))
	create := func(w http.ResponseWriter, r *http.Request) {
		var in protocol.Route
		if !decode(w, r, &in) {
			return
		}
		v, newRoute, e := store.Create(in, r.Header.Get("Registration-Key"), r.URL.Path == "/internal/reserve")
		if e != nil {
			Error(w, e)
			return
		}
		status := 200
		if newRoute {
			status = 201
		}
		w.Header().Set("ETag", registry.Tag(v))
		w.Header().Set("Location", "/v1/routes/"+v.ID)
		JSON(w, status, v)
	}
	mux.HandleFunc("POST /v1/routes", create)
	mux.HandleFunc("POST /internal/reserve", create)
	for pattern, action := range map[string]string{"POST /internal/routes/{id}/activate": "activate", "POST /v1/routes/{id}/renew": "renew", "PATCH /v1/routes/{id}": "patch", "DELETE /v1/routes/{id}": "delete", "DELETE /v1/admin/routes/{id}": "revoke"} {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			var in struct{ Port int }
			if action == "patch" && !decode(w, r, &in) {
				return
			}
			v, e := store.Change(r.PathValue("id"), r.Header.Get("Registration-Key"), r.Header.Get("If-Match"), action, in.Port)
			if e != nil {
				Error(w, e)
				return
			}
			if action == "delete" || action == "revoke" {
				w.WriteHeader(204)
				return
			}
			w.Header().Set("ETag", registry.Tag(v))
			JSON(w, 200, v)
		})
	}
}
