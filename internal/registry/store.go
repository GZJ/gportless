// Package registry owns all mutations of the route table.
package registry

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/GZJ/gportless/internal/config"
	"github.com/GZJ/gportless/internal/protocol"
	"github.com/GZJ/gportless/internal/state"
)

type Entry struct {
	Record   protocol.Record
	Digest   string
	Original protocol.Route
	reserved bool
}
type Store struct {
	lanEnabled  bool
	publisher   Publisher
	mu          sync.RWMutex
	writer      sync.Mutex
	hosts       map[string]string
	entries     map[string]Entry
	revoked     map[string]time.Time
	cfg         config.Config
	path        string
	ControlPort int
}
type Failure struct {
	Status int
	Code   string
}

func (e Failure) Error() string { return e.Code }
func Open(c config.Config) (*Store, error) {
	s := &Store{hosts: make(map[string]string), entries: map[string]Entry{}, revoked: map[string]time.Time{}, cfg: c, path: filepath.Join(c.State, "routes.json")}
	data, e := os.ReadFile(s.path)
	if os.IsNotExist(e) {
		return s, nil
	}
	if e != nil {
		return nil, e
	}
	var snap snapshot
	if e = json.Unmarshal(data, &snap); e != nil {
		return nil, e
	}
	if snap.Version != 1 {
		return nil, fmt.Errorf("unsupported routes.json version")
	}
	for _, v := range snap.Entries {
		r := v.Record
		n, e := c.Name(r.Hostname)
		keyDigest, err := hex.DecodeString(v.Digest)
		if e != nil || n != r.Hostname || r.ID == "" || r.Lifetime != "persistent" ||
			!s.validTarget(r.Upstream) || r.Revision < 1 || r.TTL != 0 || r.Expires != nil || r.Pending ||
			err != nil || len(keyDigest) != sha256.Size || v.Original.Hostname != n || v.Original.Lifetime != "persistent" {
			return nil, fmt.Errorf("invalid stored route %s", r.ID)
		}
		aliases, aliasErr := s.aliases(n, r.Aliases)
		if aliasErr != nil || !slices.Equal(aliases, r.Aliases) || !slices.Equal(aliases, v.Original.Aliases) || r.Wildcard != v.Original.Wildcard {
			return nil, fmt.Errorf("invalid stored aliases for %s", r.ID)
		}
		for _, name := range r.Names() {
			if s.hosts[name] != "" {
				return nil, fmt.Errorf("duplicate stored name %s", name)
			}
		}
		if s.entries[r.ID].Record.ID != "" {
			return nil, fmt.Errorf("duplicate stored route %s", n)
		}
		if _, valid := c.LAN.Hostname(n); r.LAN != v.Original.LAN || r.LAN && !valid {
			return nil, fmt.Errorf("invalid stored LAN route %s", r.ID)
		}
		r.LANURL = "" // Derived from the current listener when read.
		r.URL = c.URL(n)
		v.Record = r
		s.entries[r.ID] = v
		s.index(r, true)
	}
	return s, nil
}

type snapshot struct {
	Version int
	Entries []Entry
}

func (s *Store) validTarget(t protocol.Target) bool {
	if t.Scheme != "" && t.Scheme != "https" {
		return false
	}
	if t.ServerName != "" {
		if t.Scheme != "https" {
			return false
		}
		if _, err := config.NormalizeName(t.ServerName); err != nil {
			return false
		}
	}
	return (t.Host == "127.0.0.1" || t.Host == "::1") && t.Port > 0 && t.Port <= 65535 && t.Port != s.cfg.Proxy.Port && t.Port != s.ControlPort && t.Port != s.cfg.Proxy.RedirectHTTPPort
}

func (s *Store) save(id string, v *Entry) error {
	snap := snapshot{Version: 1}
	for k, r := range s.entries {
		if k != id && r.Record.Lifetime == "persistent" {
			snap.Entries = append(snap.Entries, r)
		}
	}
	if v != nil {
		snap.Entries = append(snap.Entries, *v)
	}
	sort.Slice(snap.Entries, func(i, j int) bool { return snap.Entries[i].Record.Hostname < snap.Entries[j].Record.Hostname })
	return s.writeSnapshot(snap)
}

func (s *Store) writeSnapshot(snap snapshot) error {
	b, e := json.MarshalIndent(snap, "", "  ")
	if e != nil {
		return e
	}
	// The writer lock remains held while readers continue using the committed map.
	s.mu.Unlock()
	defer s.mu.Lock()
	return state.Write(s.path, b)
}

// Clear revokes the current registrations and commits persistent removals together.
func (s *Store) Clear() (int, error) {
	s.writer.Lock()
	defer s.writer.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
	for _, entry := range s.entries {
		if entry.Record.Lifetime == "persistent" {
			if err := s.writeSnapshot(snapshot{Version: 1}); err != nil {
				return 0, err
			}
			break
		}
	}
	count := len(s.entries)
	until := time.Now().Add(time.Minute)
	for _, entry := range s.entries {
		s.withdraw(entry.Record)
		s.revoked[entry.Digest] = until
	}
	clear(s.entries)
	clear(s.hosts)
	return count, nil
}

func (s *Store) expire() {
	now := time.Now()
	for id, v := range s.entries {
		if t := v.Record.Expires; t != nil && !t.After(now) {
			s.withdraw(v.Record)
			delete(s.entries, id)
			s.index(v.Record, false)
			s.revoked[v.Digest] = now.Add(time.Minute)
		}
	}
	for key, end := range s.revoked {
		if now.After(end) {
			delete(s.revoked, key)
		}
	}
}

func (s *Store) List() []protocol.Record {
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := time.Now()
	out := make([]protocol.Record, 0, len(s.entries))
	for _, entry := range s.entries {
		if validAt(entry.Record, now) {
			out = append(out, s.visible(entry.Record))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Hostname < out[j].Hostname })
	return out
}

func validAt(r protocol.Record, now time.Time) bool { return r.Expires == nil || r.Expires.After(now) }
func (s *Store) Find(value string, byName bool) (protocol.Record, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if byName {
		value = s.hosts[value]
	}
	entry, ok := s.entries[value]
	return s.visible(entry.Record), ok && validAt(entry.Record, time.Now())
}

func digest(k string) string      { return fmt.Sprintf("%x", sha256.Sum256([]byte(k))) }
func deadline(ttl int) *time.Time { t := time.Now().Add(time.Duration(ttl) * time.Second); return &t }
func (s *Store) Create(in protocol.Route, key string, pending bool) (r protocol.Record, created bool, err error) {
	s.writer.Lock()
	defer s.writer.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
	n, e := s.cfg.Name(in.Hostname)
	if e != nil || len(key) < 32 {
		return r, false, Failure{400, "invalid_registration"}
	}
	if in.LAN {
		if _, ok := s.cfg.LAN.Hostname(n); !ok {
			return r, false, Failure{400, "invalid_lan_hostname"}
		}
	}
	in.Hostname = n
	in.Aliases, e = s.aliases(n, in.Aliases)
	if e != nil {
		return r, false, e
	}
	if in.Host == "" {
		in.Host = "127.0.0.1"
	}
	if in.Lifetime == "" {
		in.Lifetime = "lease"
	}
	if in.Lifetime == "lease" && in.TTL == 0 {
		in.TTL = 60
	}
	if in.Scheme == "http" {
		in.Scheme = ""
	}
	target := protocol.Target{Host: in.Host, Port: in.Port, Scheme: in.Scheme, ServerName: in.ServerName}
	if pending && in.Lifetime != "lease" || !s.validTarget(target) || !(in.Lifetime == "persistent" && in.TTL == 0 || in.Lifetime == "lease" && in.TTL >= 15 && in.TTL <= 600) {
		return r, false, Failure{400, "invalid_route"}
	}
	d := digest(key)
	if _, ok := s.revoked[d]; ok {
		return r, false, Failure{410, "registration_revoked"}
	}
	if id, ok := s.hosts[n]; ok {
		v := s.entries[id]
		if v.Digest == d && reflect.DeepEqual(v.Original, in) && v.reserved == pending {
			return s.visible(v.Record), false, nil
		}
		return r, false, Failure{409, "hostname_in_use"}
	}
	for _, alias := range in.Aliases {
		if s.hosts[alias] != "" {
			return r, false, Failure{409, "hostname_in_use"}
		}
	}
	if in.LAN && !s.lanEnabled {
		return r, false, Failure{409, "lan_disabled"}
	}
	for _, v := range s.entries {
		if v.Record.Upstream.Host == target.Host && v.Record.Upstream.Port == target.Port && (pending || v.Record.Pending) {
			return r, false, Failure{409, "port_in_use"}
		}
		if v.Digest == d {
			return r, false, Failure{409, "hostname_in_use"}
		}
	}
	r = protocol.Record{Aliases: in.Aliases, Wildcard: in.Wildcard, LAN: in.LAN, Pending: pending, ID: "r_" + rand.Text(), Hostname: n, URL: s.cfg.URL(n), Lifetime: in.Lifetime, TTL: in.TTL, Revision: 1, Project: in.Project, Upstream: target}
	if err = s.publish(r); err != nil {
		return protocol.Record{}, false, err
	}
	if r.TTL > 0 {
		r.Expires = deadline(r.TTL)
	}
	v := Entry{Record: r, Digest: d, Original: in, reserved: pending}
	if r.Lifetime == "persistent" {
		if err = s.save(r.ID, &v); err != nil {
			s.withdraw(r)
			return r, false, err
		}
	}
	s.entries[r.ID] = v
	s.index(r, true)
	return s.visible(r), true, nil
}

func Tag(r protocol.Record) string { return fmt.Sprintf("\"%s-%d\"", r.ID, r.Revision) }
func (s *Store) Change(id, key, tag, action string, port int) (protocol.Record, error) {
	s.writer.Lock()
	defer s.writer.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
	v, ok := s.entries[id]
	r := v.Record
	if !ok {
		return r, Failure{404, "route_not_found"}
	}
	if action != "revoke" && v.Digest != digest(key) {
		return r, Failure{403, "wrong_registration_key"}
	}
	if action == "revoke" || action == "patch" {
		if tag == "" {
			return r, Failure{428, "revision_required"}
		}
		if tag != Tag(r) {
			return r, Failure{412, "revision_mismatch"}
		}
	}
	switch action {
	case "revoke", "delete":
		if r.Lifetime == "persistent" {
			if e := s.save(id, nil); e != nil {
				return r, e
			}
		}
		s.withdraw(r)
		delete(s.entries, id)
		s.index(v.Record, false)
		s.revoked[v.Digest] = time.Now().Add(time.Minute)
		return r, nil
	case "activate":
		if !r.Pending {
			return s.visible(r), nil
		}
		r.Pending = false
		if err := s.publish(r); err != nil {
			return v.Record, err
		}
	case "renew":
		if r.TTL == 0 {
			return r, Failure{http.StatusConflict, "persistent_route"}
		}
		r.Expires = deadline(r.TTL)
	case "patch":
		r.Upstream.Port = port
		if !s.validTarget(r.Upstream) {
			return r, Failure{400, "invalid_port"}
		}
		for otherID, other := range s.entries {
			if otherID != id && other.Record.Upstream.Host == r.Upstream.Host && other.Record.Upstream.Port == r.Upstream.Port && (r.Pending || other.Record.Pending) {
				return r, Failure{409, "port_in_use"}
			}
		}
	default:
		return r, fmt.Errorf("invalid operation")
	}
	r.Revision++
	v.Record = r
	if r.Lifetime == "persistent" {
		if e := s.save(id, &v); e != nil {
			return r, e
		}
	}
	s.entries[id] = v
	return s.visible(r), nil
}
