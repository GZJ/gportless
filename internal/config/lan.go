package config

import (
	"fmt"
	"net/netip"
	"strings"
)

// LAN configures the extra listener. Each route separately opts in to sharing.
type LAN struct {
	Enabled bool
	Address string
	Domain  string
}

func (l *LAN) validate() error {
	domain, err := NormalizeName(l.Domain)
	if err != nil || domain == "localhost" || strings.HasSuffix(domain, ".localhost") || strings.HasSuffix(domain, ".local") {
		return fmt.Errorf("invalid LAN domain %q (use local for mDNS)", l.Domain)
	}
	l.Domain = domain
	if l.Address != "" {
		ip, err := netip.ParseAddr(l.Address)
		if err != nil || !ip.Is4() || !ip.IsPrivate() {
			return fmt.Errorf("LAN address must be a private IPv4 address")
		}
	}
	return nil
}

// Preserve every service label, including project or worktree namespaces.
func (l LAN) Hostname(local string) (string, bool) {
	return replaceSuffix(local, "localhost", l.Domain)
}

func (l LAN) LocalName(host string) (string, bool) {
	return replaceSuffix(host, l.Domain, "localhost")
}

func replaceSuffix(host, from, to string) (string, bool) {
	name, err := NormalizeName(host)
	prefix, ok := strings.CutSuffix(name, "."+from)
	if err != nil || !ok {
		return "", false
	}
	alias := prefix + "." + to
	return alias, len(alias) <= 253
}
