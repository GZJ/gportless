package daemon

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/GZJ/gportless/internal/config"
	"github.com/GZJ/gportless/internal/control"
	"github.com/GZJ/gportless/internal/lan"
	"github.com/GZJ/gportless/internal/protocol"
	"github.com/GZJ/gportless/internal/registry"
	"github.com/GZJ/gportless/internal/state"
	"github.com/GZJ/gportless/internal/upstream"

	"github.com/gofrs/flock"
)

var ErrAlreadyRunning = errors.New("instance already running")

type server struct {
	cfg                config.Config
	lan                *lanSession
	listenLAN          func() (*lanSession, error)
	routes             *registry.Store
	ep                 protocol.Endpoint
	addr               string
	cancel             context.CancelFunc
	mu                 sync.Mutex
	resident, stopping bool
	last               time.Time
}

func (s *server) control() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/info", func(w http.ResponseWriter, r *http.Request) {
		info := map[string]any{
			"redirectHttpPort": s.cfg.Proxy.RedirectHTTPPort, "apiVersion": "v1", "scheme": s.cfg.Proxy.Scheme, "port": s.cfg.Proxy.Port,
			"tlsMode": s.cfg.TLS.Mode, "resident": s.resident, "controlFile": s.cfg.Control,
			"allowedHosts": s.cfg.Proxy.Hosts, "allowedSuffixes": s.cfg.Proxy.Suffixes,
			"lan": s.lan != nil,
		}
		if s.lan != nil {
			info["lanAddress"] = s.lan.Addr().(*net.TCPAddr).IP.String()
			info["lanDomain"] = s.cfg.LAN.Domain
		}
		control.JSON(w, http.StatusOK, info)
	})
	control.LAN(mux, s.setLAN)
	control.Routes(mux, s.cfg, s.routes)
	mux.HandleFunc("POST /internal/pin", func(w http.ResponseWriter, r *http.Request) { s.resident = true; w.WriteHeader(204) })
	mux.HandleFunc("POST /internal/stop", func(w http.ResponseWriter, r *http.Request) {
		for _, v := range s.routes.List() {
			if v.Lifetime == "lease" && r.URL.Query().Get("force") != "1" {
				control.Error(w, registry.Failure{Status: 409, Code: "active_leases"})
				return
			}
		}
		s.stopping = true
		w.WriteHeader(204)
		s.cancel()
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != s.addr || r.Header.Get("Origin") != "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+s.ep.Token)) != 1 {
			control.Error(w, registry.Failure{Status: 401, Code: "unauthorized"})
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.stopping {
			http.Error(w, "stopping", http.StatusServiceUnavailable)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			s.last = time.Now()
		}
		mux.ServeHTTP(w, r)
	})
}

func Serve(parent context.Context, c config.Config, resident bool) error {
	if e := os.MkdirAll(c.State, 0700); e != nil {
		return e
	}
	lock := flock.New(filepath.Join(c.State, "instance.lock"))
	ok, e := lock.TryLock()
	if e != nil {
		return e
	}
	if !ok {
		return ErrAlreadyRunning
	}
	defer lock.Unlock()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	ctl, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return e
	}
	defer ctl.Close()
	routes, e := registry.Open(c)
	if e != nil {
		return e
	}
	routes.ControlPort = ctl.Addr().(*net.TCPAddr).Port
	for _, route := range routes.List() {
		if route.Upstream.Port == routes.ControlPort {
			return fmt.Errorf("management listener conflicts with stored route; restart to select another port")
		}
	}
	s := &server{cfg: c, routes: routes, addr: ctl.Addr().String(), resident: resident, last: time.Now(), cancel: cancel}
	s.ep = protocol.Endpoint{Endpoint: "http://" + s.addr, Token: rand.Text(), Version: "v1"}
	transport, err := upstream.New(c.Upstream.CAFile)
	if err != nil {
		return err
	}
	defer transport.CloseIdleConnections()
	localTLS, lanTLS, err := listenerTLS(c, routes)
	if err != nil {
		return err
	}
	listeners, err := openLoopback(c, routes, transport, localTLS)
	if err != nil {
		return err
	}
	for _, l := range listeners {
		defer l.Close()
		defer l.server.Close()
	}
	s.listenLAN = func() (*lanSession, error) {
		ep, err := lan.Select(c.LAN.Address, c.LAN.Domain == "local")
		if err != nil {
			return nil, err
		}
		return openLAN(c, routes, transport, lanTLS, ep)
	}
	if c.LAN.Enabled {
		s.mu.Lock()
		err = s.setLAN(true)
		s.mu.Unlock()
		if err != nil {
			return err
		}
	}
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.stopping = true
		s.setLAN(false)
	}()
	errs := make(chan error, len(listeners)+1)
	for _, l := range listeners {
		go func() { errs <- l.serve() }()
	}
	admin := &http.Server{Handler: s.control(), ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second}
	go func() { errs <- admin.Serve(ctl) }()
	defer admin.Close()
	b, _ := json.Marshal(s.ep)
	if e = state.Write(c.Control, b); e != nil {
		return e
	}
	defer os.Remove(c.Control)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			shutdown, done := context.WithTimeout(context.Background(), 2*time.Second)
			defer done()
			return admin.Shutdown(shutdown)
		case e := <-errs:
			return e
		case <-tick.C:
			routes.Sweep()
			s.mu.Lock()
			if !s.resident && len(routes.List()) > 0 {
				s.last = time.Now()
			}
			idle := !s.resident && time.Since(s.last) > 5*time.Second
			if idle {
				s.stopping = true
			}
			s.mu.Unlock()
			if idle {
				return nil
			}
		}
	}
}
