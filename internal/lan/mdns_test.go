package lan

import (
	"crypto/rand"
	"errors"
	"net"
	"net/netip"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/ipv4"
)

func TestProbeTiebreak(t *testing.T) {
	name := dnsmessage.MustNewName("api.local.")
	ours := netip.MustParseAddr("192.168.1.2")
	c := &claim{conflict: make(chan struct{})}
	p := Publisher{endpoint: Endpoint{Address: ours}, names: map[string]*claim{name.String(): c}}
	record := dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET, TTL: hostTTL}, Body: &dnsmessage.AResource{A: [4]byte{192, 168, 1, 1}}}
	p.conflicts([]dnsmessage.Resource{record}, true)
	if p.names[name.String()] == nil {
		t.Fatal("lost winning simultaneous probe")
	}
	p.conflicts([]dnsmessage.Resource{record}, false)
	select {
	case <-c.conflict:
	default:
		t.Fatal("existing name owner did not win")
	}
	if len(p.names) != 0 {
		t.Fatal("conflicted name retained")
	}
}

// Exercise actual multicast packets on a Linux loopback interface so the test
// neither advertises a route on a physical LAN nor depends on CI runner DNS.
func TestMulticastExchange(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses Linux loopback multicast")
	}
	iface, err := net.InterfaceByName("lo")
	if errors.Is(err, os.ErrPermission) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	ep := Endpoint{Interface: *iface, Address: netip.MustParseAddr("127.0.0.1"), Subnet: netip.MustParsePrefix("127.0.0.0/8")}
	p, err := Listen(ep)
	if errors.Is(err, os.ErrPermission) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- p.Serve() }()
	defer func() {
		p.Close()
		if err := <-done; !errors.Is(err, net.ErrClosed) {
			t.Error(err)
		}
	}()
	host := "gp-" + strings.ToLower(rand.Text()) + ".local"
	if err := p.Publish(host); err != nil {
		t.Fatal(err)
	}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	socket := ipv4.NewPacketConn(conn)
	if err = socket.SetMulticastInterface(iface); err != nil {
		t.Fatal(err)
	}
	if err = socket.SetMulticastLoopback(true); err != nil {
		t.Fatal(err)
	}
	name := dnsmessage.MustNewName(host + ".")
	q := dnsmessage.Message{Header: dnsmessage.Header{ID: 17}, Questions: []dnsmessage.Question{{Name: name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}}}
	packet, err := q.Pack()
	if err != nil {
		t.Fatal(err)
	}
	send := func() {
		t.Helper()
		if _, err := conn.WriteToUDPAddrPort(packet, group); err != nil {
			t.Fatal(err)
		}
	}
	send()
	var buf [1500]byte
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	n, from, err := conn.ReadFromUDPAddrPort(buf[:])
	if err != nil {
		t.Fatal(err)
	}
	var answer dnsmessage.Message
	if err := answer.Unpack(buf[:n]); err != nil {
		t.Fatal(err)
	}
	if from.Port() != 5353 || !answer.Response || !answer.Authoritative || answer.ID != q.ID || len(answer.Questions) != 1 || answer.Questions[0] != q.Questions[0] || len(answer.Answers) != 1 {
		t.Fatal(from, answer)
	}
	r := answer.Answers[0]
	a, ok := r.Body.(*dnsmessage.AResource)
	if !ok || a.A != ep.Address.As4() || r.Header.Name != name || r.Header.TTL != 10 || r.Header.Class != dnsmessage.ClassINET {
		t.Fatal(r)
	}
	p.Withdraw(host)
	send()
	conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	if _, _, err := conn.ReadFromUDPAddrPort(buf[:]); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("reply after withdrawal", err)
	}
}
