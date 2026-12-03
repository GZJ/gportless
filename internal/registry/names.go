package registry

import (
	"slices"
	"strings"
	"time"

	"github.com/GZJ/gportless/internal/protocol"
)

func (s *Store) aliases(primary string, raw []string) ([]string, error) {
	names := make([]string, 0, len(raw))
	for _, alias := range raw {
		n, err := s.cfg.Name(alias)
		if err != nil || n == primary {
			return nil, Failure{400, "invalid_alias"}
		}
		names = append(names, n)
	}
	slices.Sort(names)
	for i := 1; i < len(names); i++ {
		if names[i] == names[i-1] {
			return nil, Failure{400, "duplicate_alias"}
		}
	}
	if len(names) == 0 {
		return nil, nil
	}
	return names, nil
}

func (s *Store) index(r protocol.Record, add bool) {
	for _, n := range r.Names() {
		if add {
			s.hosts[n] = r.ID
		} else {
			delete(s.hosts, n)
		}
	}
}

// Match applies exact names first, then a single wildcard label. Administrative
// operations use Find so an implicit wildcard match cannot revoke its parent.
func (s *Store) Match(host string) (protocol.Record, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.match(host)
}
func (s *Store) match(host string) (protocol.Record, bool) {
	n, err := s.cfg.Name(host)
	if err != nil {
		return protocol.Record{}, false
	}
	now := time.Now()
	if e, ok := s.entries[s.hosts[n]]; ok && validAt(e.Record, now) {
		return s.visible(e.Record), true
	}
	_, parent, _ := strings.Cut(n, ".")
	e, ok := s.entries[s.hosts[parent]]
	if ok && e.Record.Wildcard && validAt(e.Record, now) {
		return s.visible(e.Record), true
	}
	return protocol.Record{}, false
}
