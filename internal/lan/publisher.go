package lan

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/netip"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/ipv4"
)

var group = netip.MustParseAddrPort("224.0.0.251:5353")

var ErrNameConflict = errors.New("LAN hostname in use")

const (
	unique  = dnsmessage.Class(1 << 15) // QU in a question, cache-flush in a response.
	hostTTL = 120
)

type claim struct {
	record   dnsmessage.Resource
	active   bool
	conflict chan struct{}
}

// Publisher owns one link and one multicast socket. It only claims host A
// records for published routes; there is no wildcard DNS or service browser.
type Publisher struct {
	conn     *net.UDPConn
	endpoint Endpoint
	mu       sync.Mutex
	names    map[string]*claim
	done     chan struct{}
}

func Listen(endpoint Endpoint) (*Publisher, error) {
	conn, err := net.ListenMulticastUDP("udp4", &endpoint.Interface, net.UDPAddrFromAddrPort(group))
	if err != nil {
		return nil, err
	}
	packet := ipv4.NewPacketConn(conn)
	if err = packet.SetMulticastInterface(&endpoint.Interface); err == nil {
		err = packet.SetMulticastTTL(255)
	}
	if err == nil {
		err = packet.SetTTL(255)
	}
	if err == nil {
		err = packet.SetMulticastLoopback(true)
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	return &Publisher{conn: conn, endpoint: endpoint, names: make(map[string]*claim), done: make(chan struct{})}, nil
}

func (p *Publisher) send(msg dnsmessage.Message, to netip.AddrPort) error {
	data, err := msg.Pack()
	if err != nil {
		return err
	}
	_, err = p.conn.WriteToUDPAddrPort(data, to)
	return err
}

func response(records ...dnsmessage.Resource) dnsmessage.Message {
	return dnsmessage.Message{Header: dnsmessage.Header{Response: true, Authoritative: true}, Answers: records}
}

// Publish probes the exact name before claiming it (RFC 6762 section 8).
// A collision fails registration rather than silently changing the route URL.
func (p *Publisher) Publish(host string) error {
	name, err := dnsmessage.NewName(host + ".")
	if err != nil {
		return err
	}
	c := &claim{record: dnsmessage.Resource{
		Header: dnsmessage.ResourceHeader{Name: name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET, TTL: hostTTL},
		Body:   &dnsmessage.AResource{A: p.endpoint.Address.As4()},
	}, conflict: make(chan struct{})}
	key := name.String()
	p.mu.Lock()
	if _, exists := p.names[key]; exists {
		p.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrNameConflict, host)
	}
	p.names[key] = c
	p.mu.Unlock()

	return p.probe(key, c)
}

func (p *Publisher) probe(key string, c *claim) error {
	var err error
	name := c.record.Header.Name
	probe := dnsmessage.Message{
		Questions:   []dnsmessage.Question{{Name: name, Type: dnsmessage.TypeALL, Class: dnsmessage.ClassINET}},
		Authorities: []dnsmessage.Resource{c.record},
	}
	delay := time.Duration(rand.IntN(251)) * time.Millisecond
	for i := 0; i <= 3; i++ {
		select {
		case <-c.conflict:
			err = fmt.Errorf("%w: %s", ErrNameConflict, key)
		case <-p.done:
			err = net.ErrClosed
		case <-time.After(delay):
		}
		if err != nil || i == 3 {
			break
		}
		err = p.send(probe, group)
		if err != nil {
			break
		}
		delay = 250 * time.Millisecond
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if err == nil && p.names[key] != c {
		err = fmt.Errorf("%w: %s", ErrNameConflict, key)
	}
	if err == nil {
		err = p.announce(c.record)
	}
	if err != nil {
		if p.names[key] == c {
			delete(p.names, key)
		}
		return err
	}
	c.active = true
	time.AfterFunc(time.Second, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.names[key] == c {
			_ = p.announce(c.record)
		}
	})
	return nil
}

func (p *Publisher) announce(record dnsmessage.Resource) error {
	record.Header.Class |= unique
	return p.send(response(record), group)
}

func (p *Publisher) Published(host string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	c := p.names[host+"."]
	return c != nil && c.active
}

func (p *Publisher) withdraw(key string) {
	c := p.names[key]
	if c == nil {
		return
	}
	delete(p.names, key)
	if c.active {
		record := c.record
		record.Header.TTL = 0
		_ = p.announce(record)
	} else {
		close(c.conflict)
	}
}

func (p *Publisher) Withdraw(host string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.withdraw(host + ".")
}

func (p *Publisher) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	close(p.done)
	for key := range p.names {
		p.withdraw(key)
	}
	p.conn.Close()
}
