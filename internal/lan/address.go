// Package lan selects the LAN endpoint and publishes IPv4 host records over mDNS.
package lan

import (
	"fmt"
	"net"
	"net/netip"
	"strings"
)

type Endpoint struct {
	Interface net.Interface
	Address   netip.Addr
	Subnet    netip.Prefix
}

func Select(address string, multicast bool) (Endpoint, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return Endpoint{}, err
	}
	var candidates []Endpoint
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || (multicast && iface.Flags&net.FlagMulticast == 0) {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			return Endpoint{}, err
		}
		for _, addr := range addrs {
			prefix, err := netip.ParsePrefix(addr.String())
			if err != nil {
				continue
			}
			ip := prefix.Addr()
			if ip.Is4() && ip.IsPrivate() && (address == "" || address == ip.String()) {
				candidates = append(candidates, Endpoint{iface, ip, prefix.Masked()})
			}
		}
	}
	if len(candidates) == 1 {
		return candidates[0], nil
	}
	if len(candidates) == 0 {
		return Endpoint{}, fmt.Errorf("no eligible LAN interface for address %q; configure [lan].address with a private IPv4 address", address)
	}
	var ips []string
	for _, candidate := range candidates {
		ips = append(ips, candidate.Address.String())
	}
	return Endpoint{}, fmt.Errorf("multiple LAN addresses; choose one in [lan].address: %s", strings.Join(ips, ", "))
}
