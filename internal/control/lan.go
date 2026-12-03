package control

import (
	"net/http"

	"github.com/GZJ/gportless/internal/registry"
)

// LAN changes the running proxy through its authenticated control listener.
func LAN(mux *http.ServeMux, set func(bool) error) {
	mux.HandleFunc("PUT /v1/proxy/lan", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Enabled *bool `json:"enabled"`
		}
		if !decode(w, r, &in) {
			return
		}
		if in.Enabled == nil {
			Error(w, registry.Failure{Status: http.StatusBadRequest, Code: "enabled_required"})
			return
		}
		if err := set(*in.Enabled); err != nil {
			JSON(w, http.StatusServiceUnavailable, map[string]string{"code": "lan_unavailable", "message": err.Error()})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
