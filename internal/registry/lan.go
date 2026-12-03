package registry

import (
	"errors"
	"fmt"
	"log"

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
	records := s.List()
	results := make(chan error, len(records))
	var count int
	for _, r := range records {
		if r.LAN && !r.Pending {
			count++
			host, _ := s.cfg.LAN.Hostname(r.Hostname)
			go func() { results <- p.Publish(host) }()
		}
	}
	var first error
	for range count {
		if err := <-results; errors.Is(err, lan.ErrNameConflict) {
			log.Printf("restored route is available locally only: %v", err)
		} else if err != nil && first == nil {
			first = err
		}
	}
	return first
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
	r, ok := s.Find(name, true)
	return r, ok && r.LANURL != "" && !r.Pending
}

// Mutations are serialized by writer. Readers can continue forwarding while
// the publisher checks for conflicting names on the network.
func (s *Store) publish(r protocol.Record) error {
	if !r.LAN || r.Pending || s.publisher == nil {
		return nil
	}
	host, _ := s.cfg.LAN.Hostname(r.Hostname)
	s.mu.Unlock()
	defer s.mu.Lock()
	if err := s.publisher.Publish(host); err != nil {
		if errors.Is(err, lan.ErrNameConflict) {
			return Failure{409, "lan_name_in_use"}
		}
		return fmt.Errorf("publish %s: %w", host, err)
	}
	return nil
}

func (s *Store) withdraw(r protocol.Record) {
	if s.publisher != nil && r.LAN && !r.Pending {
		host, _ := s.cfg.LAN.Hostname(r.Hostname)
		s.publisher.Withdraw(host)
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
