package lan

import (
	"errors"
	"log"
	"net"
	"net/netip"
	"strings"

	"golang.org/x/net/dns/dnsmessage"
)

func (p *Publisher) Serve() error {
	var packet [9000]byte
	for {
		n, from, err := p.conn.ReadFromUDPAddrPort(packet[:])
		if err != nil {
			return err
		}
		if !p.endpoint.Subnet.Contains(from.Addr()) {
			continue
		}
		var msg dnsmessage.Message
		if msg.Unpack(packet[:n]) != nil || msg.OpCode != 0 || msg.RCode != dnsmessage.RCodeSuccess {
			continue
		}
		p.mu.Lock()
		p.receive(&msg, from)
		p.mu.Unlock()
	}
}

func (p *Publisher) receive(msg *dnsmessage.Message, from netip.AddrPort) {
	if from.Port() == group.Port() {
		if msg.Response {
			p.conflicts(msg.Answers, false)
			p.conflicts(msg.Authorities, false)
			p.conflicts(msg.Additionals, false)
		} else {
			p.conflicts(msg.Authorities, true)
		}
	}
	if msg.Response {
		return
	}
	for _, q := range msg.Questions {
		c := p.names[strings.ToLower(q.Name.String())]
		class := q.Class &^ unique
		if c == nil || !c.active || (class != dnsmessage.ClassINET && class != dnsmessage.ClassANY) || (q.Type != dnsmessage.TypeA && q.Type != dnsmessage.TypeALL) {
			continue
		}
		record := c.record
		record.Header.Class |= unique
		answer := response(record)
		dest := group
		if from.Port() != group.Port() {
			// Legacy DNS clients expect their ID and question back (section 6.7).
			answer.ID = msg.ID
			answer.Questions = []dnsmessage.Question{q}
			answer.Answers[0].Header.Class = dnsmessage.ClassINET
			answer.Answers[0].Header.TTL = 10
			dest = from
		} else if q.Class&unique != 0 {
			dest = from
		} else if knownAnswer(msg.Answers, record) {
			continue
		}
		_ = p.send(answer, dest)
	}
}

func knownAnswer(answers []dnsmessage.Resource, record dnsmessage.Resource) bool {
	ip := record.Body.(*dnsmessage.AResource).A
	for _, r := range answers {
		a, ok := r.Body.(*dnsmessage.AResource)
		if ok && a.A == ip && r.Header.Class&^unique == dnsmessage.ClassINET && strings.EqualFold(r.Header.Name.String(), record.Header.Name.String()) && r.Header.TTL >= hostTTL/2 {
			return true
		}
	}
	return false
}

func (p *Publisher) conflicts(records []dnsmessage.Resource, probe bool) {
	for _, r := range records {
		key := strings.ToLower(r.Header.Name.String())
		c := p.names[key]
		a, ok := r.Body.(*dnsmessage.AResource)
		if c == nil || !ok || r.Header.Class&^unique != dnsmessage.ClassINET || r.Header.TTL == 0 {
			continue
		}
		other := netip.AddrFrom4(a.A)
		if other == p.endpoint.Address {
			continue
		}
		if !c.active {
			if !probe || p.endpoint.Address.Less(other) {
				p.withdraw(key)
			}
			continue
		}
		if probe {
			// The ordinary question handler answers probes for active names.
			continue
		}
		// Re-probe on a conflicting answer (RFC 6762 section 9). Replacing
		// the claim also invalidates any delayed announcement for the old one.
		next := &claim{record: c.record, conflict: make(chan struct{})}
		p.names[key] = next
		go func() {
			if err := p.probe(key, next); err != nil && !errors.Is(err, net.ErrClosed) {
				log.Printf("stopped advertising %s: %v", key, err)
			}
		}()
	}
}
