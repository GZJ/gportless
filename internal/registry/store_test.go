package registry

import (
	"crypto/rand"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GZJ/gportless/internal/config"
	"github.com/GZJ/gportless/internal/protocol"
)

func fixture(t *testing.T) (config.Config, *Store) {
	t.Helper()
	var c config.Config
	c.State = t.TempDir()
	c.Proxy.Port = 443
	c.Proxy.Scheme = "https"
	c.Proxy.Suffixes = []string{"localhost"}
	s, e := Open(c)
	if e != nil {
		t.Fatal(e)
	}
	return c, s
}

func TestPersistentRetryAndReplacement(t *testing.T) {
	cfg, s := fixture(t)
	key := strings.Repeat("a", 64)
	in := protocol.Route{Hostname: "API.demo.localhost", Port: 8080, Lifetime: "persistent"}
	r, _, e := s.Create(in, key, false)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Change(r.ID, key, Tag(r), "patch", 8081); e != nil {
		t.Fatal(e)
	}
	s, e = Open(cfg)
	if e != nil {
		t.Fatal(e)
	}
	again, fresh, e := s.Create(in, key, false)
	if e != nil || fresh || again.ID != r.ID || again.Upstream.Port != 8081 {
		t.Fatal(again, fresh, e)
	}
	if _, e = s.Change(r.ID, key, "", "delete", 0); e != nil {
		t.Fatal(e)
	}
	if _, _, e = s.Create(in, key, false); e == nil {
		t.Fatal("replayed removed key")
	}
	next, _, e := s.Create(in, strings.Repeat("b", 64), false)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Change(r.ID, key, "", "delete", 0); e == nil {
		t.Fatal("stale deletion")
	}
	if _, ok := s.Find(next.ID, false); !ok {
		t.Fatal("replacement missing")
	}
}

func TestConcurrentClaimAndExpiry(t *testing.T) {
	_, s := fixture(t)
	var count atomic.Int32
	var wg sync.WaitGroup
	for range 64 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, e := s.Create(protocol.Route{Hostname: "test.localhost", Port: 8080}, rand.Text()+rand.Text(), false)
			if e == nil {
				count.Add(1)
			}
		}()
	}
	wg.Wait()
	if count.Load() != 1 {
		t.Fatal(count.Load())
	}
	for id, v := range s.entries {
		past := time.Now().Add(-time.Second)
		v.Record.Expires = &past
		s.entries[id] = v
	}
	if len(s.List()) != 0 {
		t.Fatal("expired route visible")
	}
}

func TestPendingPortIsReservedUntilActivation(t *testing.T) {
	_, s := fixture(t)
	pending := protocol.Route{Hostname: "app.localhost", Port: 8080}
	alias := protocol.Route{Hostname: "alias.localhost", Port: 8080}
	key := strings.Repeat("p", 64)
	aliasKey := strings.Repeat("a", 64)
	app, _, err := s.Create(pending, key, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Create(alias, aliasKey, false); err == nil {
		t.Fatal("registered a reserved port")
	}
	alias.Port = 8081
	other, _, err := s.Create(alias, aliasKey, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Change(other.ID, aliasKey, Tag(other), "patch", 8080); err == nil {
		t.Fatal("updated route to a reserved port")
	}
	if _, err := s.Change(app.ID, key, "", "activate", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Change(other.ID, aliasKey, Tag(other), "patch", 8080); err != nil {
		t.Fatal(err)
	}
	again, created, err := s.Create(pending, key, true)
	if err != nil || created || again.ID != app.ID {
		t.Fatalf("reserve retry after activation: %+v, %v", again, err)
	}
}

func TestFailedSnapshotLeavesCommittedRoute(t *testing.T) {
	_, s := fixture(t)
	key := strings.Repeat("p", 64)
	r, _, err := s.Create(protocol.Route{Hostname: "app.localhost", Port: 8080, Lifetime: "persistent"}, key, false)
	if err != nil {
		t.Fatal(err)
	}
	s.path = t.TempDir() // A regular file cannot replace an existing directory.
	if _, err := s.Change(r.ID, key, Tag(r), "patch", 8081); err == nil {
		t.Fatal("expected snapshot failure")
	}
	if got, ok := s.Find(r.ID, false); !ok || !reflect.DeepEqual(got, r) {
		t.Fatalf("changed route after failed write: %+v", got)
	}
}

func TestClearRegistrations(t *testing.T) {
	cfg, store := fixture(t)
	for i, lifetime := range []string{"persistent", "lease"} {
		name := []string{"api.localhost", "web.localhost"}[i]
		_, _, err := store.Create(protocol.Route{Hostname: name, Port: 8080 + i, Lifetime: lifetime}, strings.Repeat(name, 8), false)
		if err != nil {
			t.Fatal(err)
		}
	}
	if count, err := store.Clear(); count != 2 || err != nil {
		t.Fatal(count, err)
	}
	if count, err := store.Clear(); count != 0 || err != nil {
		t.Fatal(count, err)
	}
	if _, _, err := store.Create(protocol.Route{Hostname: "api.localhost", Port: 8080, Lifetime: "persistent"}, strings.Repeat("api.localhost", 8), false); err == nil {
		t.Fatal("retired registration key accepted")
	}
	restored, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(restored.List()) != 0 {
		t.Fatal("cleared routes survived restart")
	}
}
