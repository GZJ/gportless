package registry

import (
	"github.com/GZJ/gportless/internal/protocol"
	"strings"
	"testing"
)

func TestSharedNamesAndWildcardLifecycle(t *testing.T) {
	cfg, s := fixture(t)
	key := strings.Repeat("a", 32)
	in := protocol.Route{Hostname: "app.localhost", Aliases: []string{"API.localhost"}, Wildcard: true, Lifetime: "persistent", Port: 8443}
	r, _, err := s.Create(in, key, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Create(in, key, false); err != nil {
		t.Fatal(err)
	}
	s, err = Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"app.localhost", "api.localhost", "tenant.app.localhost", "one.api.localhost"} {
		if m, ok := s.Match(n); !ok || m.ID != r.ID {
			t.Fatal(n, m, ok)
		}
	}
	if _, ok := s.Match("a.b.api.localhost"); ok {
		t.Fatal("matched two labels")
	}
	if _, _, err := s.Create(protocol.Route{Hostname: "other.localhost", Aliases: []string{"api.localhost"}, Port: 8444}, key+"b", false); err == nil {
		t.Fatal("alias conflict accepted")
	}
	specific, _, err := s.Create(protocol.Route{Hostname: "tenant.app.localhost", Port: 8445}, key+"c", false)
	if err != nil {
		t.Fatal(err)
	}
	if m, _ := s.Match(specific.Hostname); m.ID != specific.ID {
		t.Fatal(m)
	}
	if _, err = s.Change(r.ID, key, Tag(r), "revoke", 0); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Match("api.localhost"); ok {
		t.Fatal("orphan alias")
	}
	if _, ok := s.Match(specific.Hostname); !ok {
		t.Fatal("exact route removed")
	}
}
