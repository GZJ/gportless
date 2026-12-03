package registry

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/GZJ/gportless/internal/config"
	"github.com/GZJ/gportless/internal/lan"
	"github.com/GZJ/gportless/internal/protocol"
)

type testPublisher map[string]bool

func (p testPublisher) Publish(host string) error {
	if p[host] {
		return lan.ErrNameConflict
	}
	p[host] = true
	return nil
}
func (p testPublisher) Published(host string) bool { return p[host] }
func (p testPublisher) Withdraw(host string)       { delete(p, host) }

func TestLANRouteLifecycle(t *testing.T) {
	cfg, s := fixture(t)
	const key = "12345678901234567890123456789012"
	in := protocol.Route{Hostname: "web.localhost", Port: 8080, LAN: true}
	if _, _, err := s.Create(in, key, false); !errors.Is(err, Failure{409, "lan_disabled"}) {
		t.Fatal(err)
	}
	cfg.LAN = config.LAN{Enabled: true, Domain: "local"}
	s.cfg = cfg
	p := testPublisher{}
	if err := s.EnableLAN(p); err != nil {
		t.Fatal(err)
	}
	r, _, err := s.Create(in, key, true)
	if err != nil || r.LANURL != "https://web.local" || p.Published("web.local") {
		t.Fatal(r, p, err)
	}
	if _, ok := s.FindLAN("web.local"); ok {
		t.Fatal("pending route is accessible")
	}
	p["web.local"] = true
	if _, err := s.Change(r.ID, key, "", "activate", 0); !errors.Is(err, Failure{409, "lan_name_in_use"}) {
		t.Fatal(err)
	}
	delete(p, "web.local")
	if _, err := s.Change(r.ID, key, "", "activate", 0); err != nil {
		t.Fatal(err)
	}
	if got, ok := s.FindLAN("WEB.local."); !ok || got.ID != r.ID || !p["web.local"] {
		t.Fatal(got, ok, p)
	}
	p.Withdraw("web.local")
	if _, ok := s.FindLAN("web.local"); ok || s.List()[0].LANURL != "" {
		t.Fatal("lost name still advertised")
	}
	p["web.local"] = true
	past := time.Now().Add(-time.Second)
	entry := s.entries[r.ID]
	entry.Record.Expires = &past
	s.entries[r.ID] = entry
	s.Sweep()
	if len(p) != 0 || len(s.List()) != 0 {
		t.Fatal("expired lease still advertised")
	}
}

func TestPersistentLANPublication(t *testing.T) {
	cfg, s := fixture(t)
	cfg.LAN = config.LAN{Enabled: true, Domain: "local"}
	s.cfg = cfg
	p := testPublisher{}
	if err := s.EnableLAN(p); err != nil {
		t.Fatal(err)
	}
	in := protocol.Route{Hostname: "api.localhost", Port: 8080, LAN: true, Lifetime: "persistent"}
	const key = "12345678901234567890123456789012"
	r, _, err := s.Create(in, key, false)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ads := testPublisher{}
	if err := restored.EnableLAN(ads); err != nil || !ads["api.local"] {
		t.Fatal(ads, err)
	}
	cfg.LAN.Enabled = false
	private, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if local, ok := private.Find(r.ID, false); !ok || local.LANURL != "" {
		t.Fatal(local)
	}
	retry, created, err := private.Create(in, key, false)
	if err != nil || created || retry.ID != r.ID || retry.LANURL != "" {
		t.Fatalf("retry while sharing is disabled: %+v, %v", retry, err)
	}
	if _, ok := private.FindLAN("api.local"); ok {
		t.Fatal("LAN alias on private proxy")
	}
	if _, err := restored.Clear(); err != nil || len(ads) != 0 {
		t.Fatal(ads, err)
	}
	s.path = t.TempDir()
	in.Hostname = "other.localhost"
	if _, _, err := s.Create(in, key+"x", false); err == nil || p["other.local"] {
		t.Fatal("failed snapshot left a name claimed")
	}
}

type synchronizedPublisher struct {
	sync.Mutex
	testPublisher
}

func (p *synchronizedPublisher) Publish(host string) error {
	p.Lock()
	defer p.Unlock()
	return p.testPublisher.Publish(host)
}
func TestLANAliasConflictWithdrawsOnlyNewNames(t *testing.T) {
	cfg, s := fixture(t)
	cfg.LAN = config.LAN{Domain: "local"}
	s.cfg = cfg
	p := &synchronizedPublisher{testPublisher: testPublisher{"taken.local": true}}
	if err := s.EnableLAN(p); err != nil {
		t.Fatal(err)
	}
	in := protocol.Route{Hostname: "web.localhost", Port: 8080, LAN: true, Aliases: []string{"app.localhost", "taken.localhost"}}
	if _, _, err := s.Create(in, "12345678901234567890123456789012", false); !errors.Is(err, Failure{409, "lan_name_in_use"}) {
		t.Fatal(err)
	}
	if len(p.testPublisher) != 1 || !p.Published("taken.local") || len(s.List()) != 0 {
		t.Fatal(p.testPublisher)
	}
}
