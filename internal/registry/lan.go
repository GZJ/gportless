package registry

import (
	"errors"
	"fmt"
	"log"
	"slices"
	"sync"

	"github.com/GZJ/gportless/internal/lan"
	"github.com/GZJ/gportless/internal/protocol"
)

// Publisher claims a DNS name until its corresponding route is removed.
// Unicast DNS uses the same routing rules without a publisher.
type Publisher interface {
	Publish(host string) error
	Published(host string) bool
	Withdraw(host string)
}

// EnableLAN restores advertisements before making shared routes visible. The
// writer lock keeps the snapshot stable while loopback requests keep flowing.
// The caller owns the publisher and closes it if activation fails.
func (s *Store) EnableLAN(p Publisher) error {
	s.writer.Lock()
	defer s.writer.Unlock()
	if p != nil {
		if err := s.restoreAdvertisements(p); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.publisher = p
	s.lanEnabled = true
	s.expire()
	return nil
}

func (s *Store) restoreAdvertisements(p Publisher) error {
	var names []string
	for _, r := range s.List() {
		if r.LAN && !r.Pending {
			names = append(names, s.lanNames(r)...)
		}
	}
	for i, err := range probeNames(p, names) {
		if errors.Is(err, lan.ErrNameConflict) {
			log.Printf("restored name %s is available locally only: %v", names[i], err)
		} else if err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) DisableLAN() {
	s.writer.Lock()
	defer s.writer.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lanEnabled = false
	s.publisher = nil
}

// LAN URLs reflect the current listener and mDNS claims. Registrations retain
// their sharing preference across listener changes.
func (s *Store) visible(r protocol.Record) protocol.Record {
	r.Aliases = slices.Clone(r.Aliases)
	if r.LAN && s.lanEnabled {
		host, ok := s.cfg.LAN.Hostname(r.Hostname)
		if ok && (r.Pending || s.publisher == nil || s.publisher.Published(host)) {
			r.LANURL = s.cfg.URL(host)
		}
	}
	return r
}

func (s *Store) FindLAN(host string) (protocol.Record, bool) {
	name, ok := s.cfg.LAN.LocalName(host)
	if !ok {
		return protocol.Record{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.match(name)
	if !ok || !s.lanEnabled || !r.LAN || r.Pending {
		return protocol.Record{}, false
	}
	canonical, _ := s.cfg.LAN.Hostname(name)
	if s.publisher != nil && !s.publisher.Published(canonical) {
		return protocol.Record{}, false
	}
	r.LANURL = s.cfg.URL(canonical)
	return r, true
}

// Mutations are serialized by writer. Readers can continue forwarding while
// the publisher checks for conflicting names on the network.
func (s *Store) publish(r protocol.Record) error {
	if !r.LAN || r.Pending || s.publisher == nil {
		return nil
	}
	hosts := s.lanNames(r)
	s.mu.Unlock()
	defer s.mu.Lock()
	results := probeNames(s.publisher, hosts)
	for i, err := range results {
		if err == nil {
			continue
		}
		for j, result := range results {
			if result == nil {
				s.publisher.Withdraw(hosts[j])
			}
		}
		if errors.Is(err, lan.ErrNameConflict) {
			return Failure{409, "lan_name_in_use"}
		}
		return fmt.Errorf("publish %s: %w", hosts[i], err)
	}
	return nil
}

func (s *Store) withdraw(r protocol.Record) {
	if s.publisher != nil && r.LAN && !r.Pending {
		for _, host := range s.lanNames(r) {
			s.publisher.Withdraw(host)
		}
	}
}

// Sweep withdraws expired advertisements even when a resident proxy is idle.
func (s *Store) Sweep() {
	s.writer.Lock()
	defer s.writer.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
}

func (s *Store) lanNames(r protocol.Record) []string {
	var hosts []string
	for _, n := range r.Names() {
		if h, ok := s.cfg.LAN.Hostname(n); ok {
			hosts = append(hosts, h)
		}
	}
	return hosts
}

func probeNames(p Publisher, names []string) []error {
	errs := make([]error, len(names))
	var probes sync.WaitGroup
	for i, n := range names {
		probes.Go(func() { errs[i] = p.Publish(n) })
	}
	probes.Wait()
	return errs
}
