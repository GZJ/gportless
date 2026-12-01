package daemon

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/GZJ/gportless/internal/config"
	"github.com/GZJ/gportless/internal/control"
	"github.com/GZJ/gportless/internal/protocol"
	"github.com/GZJ/gportless/internal/proxy"
	"github.com/GZJ/gportless/internal/registry"
	"github.com/GZJ/gportless/internal/state"
	"github.com/GZJ/gportless/internal/tlslocal"
	"github.com/gofrs/flock"
)

var ErrAlreadyRunning = errors.New("instance already running")

type server struct {
	cfg                config.Config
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
		control.JSON(w, 200, map[string]any{"apiVersion": "v1", "scheme": s.cfg.Proxy.Scheme, "tlsMode": s.cfg.TLS.Mode, "port": s.cfg.Proxy.Port, "resident": s.resident, "controlFile": s.cfg.Control, "allowedHosts": s.cfg.Proxy.Hosts, "allowedSuffixes": s.cfg.Proxy.Suffixes})
	})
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
	var tlsCfg *tls.Config
	if c.Proxy.Scheme == "https" {
		tlsCfg = &tls.Config{MinVersion: tls.VersionTLS12}
		switch c.TLS.Mode {
		case "local_ca":
			a, e := tlslocal.Load(c.PKI)
			if e != nil {
				return e
			}
			tlsCfg.GetCertificate = func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
				if strings.EqualFold(strings.TrimSuffix(hello.ServerName, "."), "localhost") {
					return a.Leaf("localhost")
				}
				name, e := c.Name(hello.ServerName)
				if e != nil {
					return nil, e
				}
				if _, ok := routes.Find(name, true); !ok {
					return nil, fmt.Errorf("unknown SNI")
				}
				return a.Leaf(name)
			}
		case "custom":
			p, e := tls.LoadX509KeyPair(c.TLS.Cert, c.TLS.Key)
			if e != nil {
				return e
			}
			tlsCfg.Certificates = []tls.Certificate{p}
		default:
			return fmt.Errorf("unknown TLS mode")
		}
	}
	listeners := []net.Listener{}
	for _, ip := range []string{"127.0.0.1", "::1"} {
		l, e := net.Listen("tcp", net.JoinHostPort(ip, strconv.Itoa(c.Proxy.Port)))
		if e != nil {
			if ip == "::1" && (errors.Is(e, syscall.EADDRNOTAVAIL) || errors.Is(e, syscall.EAFNOSUPPORT)) {
				continue
			}
			if errors.Is(e, os.ErrPermission) {
				return fmt.Errorf("%w; choose an available high port with --%s-port", e, c.Proxy.Scheme)
			}
			return e
		}
		listeners = append(listeners, l)
		defer l.Close()
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	defer transport.CloseIdleConnections()
	handler, err := proxy.Handler(c, routes, transport)
	if err != nil {
		return fmt.Errorf("load service index: %w", err)
	}
	business := &http.Server{Handler: handler, TLSConfig: tlsCfg, ReadHeaderTimeout: 10 * time.Second}
	admin := &http.Server{Handler: s.control(), ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second}
	errs := make(chan error, 3)
	for _, l := range listeners {
		go func() {
			if tlsCfg != nil {
				errs <- business.ServeTLS(l, "", "")
			} else {
				errs <- business.Serve(l)
			}
		}()
	}
	go func() { errs <- admin.Serve(ctl) }()
	defer business.Close()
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
