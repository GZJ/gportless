package daemon

import (
	"context"
	"crypto/tls"
	"fmt"
	"log"
	"net"
	"net/http"

	"github.com/GZJ/gportless/internal/config"
	"github.com/GZJ/gportless/internal/lan"
	"github.com/GZJ/gportless/internal/proxy"
	"github.com/GZJ/gportless/internal/registry"
)

// A LAN session owns only the sockets and requests for one activation.
type lanSession struct {
	proxyListener
	cancel    context.CancelFunc
	publisher *lan.Publisher
}

func openLAN(c config.Config, routes *registry.Store, transport http.RoundTripper, tc *tls.Config, ep lan.Endpoint) (*lanSession, error) {
	l, err := listenProxy(c, ep.Address.String(), proxy.LANHandler(routes, transport, ep.Subnet), tc)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	l.server.BaseContext = func(net.Listener) context.Context { return ctx }
	session := &lanSession{proxyListener: l, cancel: cancel}
	if c.LAN.Domain == "local" {
		session.publisher, err = lan.Listen(ep)
		if err != nil {
			session.close()
			return nil, fmt.Errorf("start mDNS: %w", err)
		}
	}
	return session, nil
}

func (l *lanSession) close() {
	l.cancel() // Also interrupts upgraded connections handled by ReverseProxy.
	l.server.Close()
	l.Listener.Close()
	if l.publisher != nil {
		l.publisher.Close()
	}
}

// setLAN is serialized with control operations and shutdown by server.mu.
func (s *server) setLAN(enabled bool) error {
	if enabled == (s.lan != nil) {
		return nil
	}
	if !enabled {
		s.routes.DisableLAN()
		s.lan.close()
		s.lan = nil
		return nil
	}
	session, err := s.listenLAN()
	if err != nil {
		return err
	}
	var publisher registry.Publisher
	if session.publisher != nil {
		publisher = session.publisher
		go s.serveLAN(session, session.publisher.Serve)
	}
	if err := s.routes.EnableLAN(publisher); err != nil {
		session.close()
		return err
	}
	s.lan = session
	go s.serveLAN(session, session.serve)
	return nil
}

func (s *server) serveLAN(session *lanSession, serve func() error) {
	err := serve()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lan == session {
		log.Printf("LAN listener stopped: %v", err)
		s.setLAN(false)
	}
}
