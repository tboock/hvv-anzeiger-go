package discovery

import (
	"errors"
	"net"
	"net/netip"
	"os"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"golang.org/x/net/dns/dnsmessage"
)

// replyTimeout is how long tests wait for a packet that must arrive.
const replyTimeout = 5 * time.Second

// silence is how long tests wait before they conclude that nothing was sent.
// It exceeds the longest delay the advertiser adds on its own.
const silence = maxSharedDelay + 200*time.Millisecond

var loopback = netip.MustParsePrefix("127.0.0.0/8")

// listenLoopback opens a UDP socket on the loopback interface that is closed
// when the test ends.
func listenLoopback(t *testing.T) *net.UDPConn {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("opening a loopback UDP socket: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

// startOnLoopback runs an Advertiser for the test fixture service whose
// multicast group is replaced by the returned loopback socket. Queries sent
// from that socket therefore count as multicast DNS queries, queries from any
// other socket as legacy queries. The initial announcement is consumed.
func startOnLoopback(t *testing.T, link netip.Prefix) (*Advertiser, *net.UDPConn) {
	t.Helper()
	group := listenLoopback(t)
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("opening the advertiser's UDP socket: %v", err)
	}
	a, err := start(conn, addrPort(group), link, newTestService(t), nil)
	if err != nil {
		t.Fatalf("start on loopback: %v", err)
	}
	t.Cleanup(func() { a.Close() })
	if _, err := receive(group, replyTimeout); err != nil {
		t.Fatalf("waiting for the initial announcement: %v", err)
	}
	return a, group
}

func addrPort(conn *net.UDPConn) netip.AddrPort {
	return conn.LocalAddr().(*net.UDPAddr).AddrPort()
}

// receiveAnswer is receive, but skips the announcements that an Advertiser
// repeats on its own schedule.
func receiveAnswer(conn *net.UDPConn, timeout time.Duration) (message, error) {
	announcement := message{Response: true, Answers: []record{wantPointer, wantService, wantText, wantAddress}}
	deadline := time.Now().Add(timeout)
	for {
		got, err := receive(conn, time.Until(deadline))
		if err != nil || !cmp.Equal(got, announcement) {
			return got, err
		}
	}
}

// receive reads one DNS message from conn.
func receive(conn *net.UDPConn, timeout time.Duration) (message, error) {
	if err := conn.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		return message{}, err
	}
	buf := make([]byte, maxPacket)
	n, err := conn.Read(buf)
	if err != nil {
		return message{}, err
	}
	return decode(buf[:n])
}

func send(t *testing.T, from *net.UDPConn, to *Advertiser, packet []byte) {
	t.Helper()
	if _, err := from.WriteToUDPAddrPort(packet, addrPort(to.conn)); err != nil {
		t.Fatalf("sending a test packet to the advertiser: %v", err)
	}
}

func TestStartAnnouncesTheService(t *testing.T) {
	t.Parallel()
	group := listenLoopback(t)
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("opening the advertiser's UDP socket: %v", err)
	}
	a, err := start(conn, addrPort(group), loopback, newTestService(t), nil)
	if err != nil {
		t.Fatalf("start = %v, want no error", err)
	}
	t.Cleanup(func() { a.Close() })

	want := message{Response: true, Answers: []record{wantPointer, wantService, wantText, wantAddress}}
	// The announcement goes out at once and again one second later.
	for _, nth := range []string{"first", "second"} {
		got, err := receive(group, replyTimeout)
		if err != nil {
			t.Fatalf("receiving the %s announcement: %v", nth, err)
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("%s announcement mismatch (-want +got):\n%s", nth, diff)
		}
	}
}

func TestStartFailsWhenAnnouncementCannotBeSent(t *testing.T) {
	t.Parallel()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("opening a UDP socket: %v", err)
	}
	conn.Close()

	a, err := start(conn, netip.MustParseAddrPort("127.0.0.1:5353"), loopback, newTestService(t), nil)
	if !errors.Is(err, net.ErrClosed) {
		t.Errorf("start on a closed socket = %v, %v; want an error wrapping net.ErrClosed", a, err)
	}
}

func TestAdvertiserAnswersLegacyQueryToSender(t *testing.T) {
	t.Parallel()
	a, group := startOnLoopback(t, loopback)
	resolver := listenLoopback(t)

	// Packets that must be ignored do not disturb the query that follows.
	send(t, resolver, a, []byte("not DNS"))
	send(t, resolver, a, make([]byte, maxPacket+1))
	send(t, resolver, a, packQuery(t, 815, []dnsmessage.Question{ask(testInstance, dnsmessage.TypeSRV)}, nil))

	got, err := receive(resolver, replyTimeout)
	if err != nil {
		t.Fatalf("receiving the answer: %v", err)
	}
	want := message{
		ID:        815,
		Response:  true,
		Questions: []string{testInstance + " TypeSRV"},
		Answers: []record{
			{Name: testInstance, Type: dnsmessage.TypeSRV, TTL: 10, Data: "0 0 8080 " + testTarget},
		},
		Additionals: []record{
			{Name: testTarget, Type: dnsmessage.TypeA, TTL: 10, Data: "192.0.2.12"},
		},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("answer to a legacy query mismatch (-want +got):\n%s", diff)
	}
	if msg, err := receiveAnswer(group, silence); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("group received %+v, %v; want nothing for a legacy query", msg, err)
	}
}

func TestAdvertiserAnswersGroupQueries(t *testing.T) {
	t.Parallel()
	a, group := startOnLoopback(t, loopback)
	enumerate := packQuery(t, 0, []dnsmessage.Question{ask(enumerationName, dnsmessage.TypePTR)}, nil)

	// The enumeration record is not part of the announcement, so the group
	// has not seen it yet and the answer is multicast.
	send(t, group, a, enumerate)
	got, err := receiveAnswer(group, replyTimeout)
	if err != nil {
		t.Fatalf("receiving the multicast answer: %v", err)
	}
	want := message{Response: true, Answers: []record{wantEnumeration}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("multicast answer mismatch (-want +got):\n%s", diff)
	}

	// The same record is not multicast again within a second.
	send(t, group, a, enumerate)
	if msg, err := receiveAnswer(group, silence); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("group received %+v, %v; want no repeated multicast answer", msg, err)
	}

	// A querier that asks for a unicast response gets one while the
	// multicast copy is fresh. Here the querier is the group socket.
	send(t, group, a, packQuery(t, 0, []dnsmessage.Question{askUnicast(testInstance, dnsmessage.TypeTXT)}, nil))
	got, err = receiveAnswer(group, replyTimeout)
	if err != nil {
		t.Fatalf("receiving the unicast answer: %v", err)
	}
	want = message{Response: true, Answers: []record{wantText}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("unicast answer mismatch (-want +got):\n%s", diff)
	}
}

func TestAdvertiserNeverSendsUnicastToOtherNetworks(t *testing.T) {
	t.Parallel()
	// The advertised interface is on 192.0.2.0/24; loopback is elsewhere.
	a, group := startOnLoopback(t, netip.MustParsePrefix("192.0.2.0/24"))
	resolver := listenLoopback(t)

	// A conventional resolver could only be answered by unicast.
	send(t, resolver, a, packQuery(t, 1, []dnsmessage.Question{ask(testTarget, dnsmessage.TypeA)}, nil))
	if msg, err := receive(resolver, silence); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("resolver received %+v, %v; want no answer to an off-link legacy query", msg, err)
	}

	// A multicast DNS querier asks for a unicast answer to a record that
	// was announced a moment ago. On the subnet it would get one; from
	// elsewhere it has to wait for the next multicast.
	send(t, group, a, packQuery(t, 0, []dnsmessage.Question{askUnicast(testInstance, dnsmessage.TypeTXT)}, nil))
	if msg, err := receiveAnswer(group, silence); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("group received %+v, %v; want no unicast answer to an off-link querier", msg, err)
	}

	// A record the group has not seen yet is multicast for it.
	send(t, group, a, packQuery(t, 0, []dnsmessage.Question{askUnicast(enumerationName, dnsmessage.TypePTR)}, nil))
	got, err := receiveAnswer(group, replyTimeout)
	if err != nil {
		t.Fatalf("receiving the multicast answer for an off-link querier: %v", err)
	}
	want := message{Response: true, Answers: []record{wantEnumeration}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("multicast answer mismatch (-want +got):\n%s", diff)
	}
}

func TestCloseWithdrawsTheService(t *testing.T) {
	t.Parallel()
	a, group := startOnLoopback(t, loopback)
	resolver := listenLoopback(t)

	if err := a.Close(); err != nil {
		t.Fatalf("Close() = %v, want nil", err)
	}

	want := message{Response: true, Answers: []record{
		{Name: serviceType, Type: dnsmessage.TypePTR, Data: testInstance},
		{Name: testInstance, Type: dnsmessage.TypeSRV, Flush: true, Data: "0 0 8080 " + testTarget},
		{Name: testInstance, Type: dnsmessage.TypeTXT, Flush: true, Data: "api=/api/smart-home|scheme=https|version=1"},
		{Name: testTarget, Type: dnsmessage.TypeA, Flush: true, Data: "192.0.2.12"},
	}}
	for i := range goodbyes {
		got, err := receive(group, replyTimeout)
		if err != nil {
			t.Fatalf("receiving goodbye %d of %d: %v", i+1, goodbyes, err)
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("goodbye %d mismatch (-want +got):\n%s", i+1, diff)
		}
	}
	if err := a.Close(); err != nil {
		t.Errorf("second Close() = %v, want nil", err)
	}
	// The socket is released, and nothing can revive the records.
	if _, err := a.conn.WriteToUDPAddrPort(nil, addrPort(group)); !errors.Is(err, net.ErrClosed) {
		t.Errorf("writing to the advertiser's socket after Close = %v, want net.ErrClosed", err)
	}
	if err := a.multicast([]byte("late"), broadcastRecords); err != nil {
		t.Errorf("multicast after Close = %v, want nil without sending", err)
	}
	if err := a.unicast([]byte("late"), addrPort(resolver)); err != nil {
		t.Errorf("unicast after Close = %v, want nil without sending", err)
	}
	if msg, err := receive(group, silence); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("group received %+v, %v after the goodbyes; want nothing", msg, err)
	}
}

func TestLinkPrefixOfLoopback(t *testing.T) {
	addr := netip.MustParseAddr("127.0.0.1")
	got, err := linkPrefix(addr)
	if err != nil {
		t.Fatalf("linkPrefix(%v) = %v, want no error", addr, err)
	}
	if want := netip.MustParsePrefix("127.0.0.0/8"); got != want {
		t.Errorf("linkPrefix(%v) = %v, want %v", addr, got, want)
	}

	unassigned := netip.MustParseAddr("192.0.2.254")
	if got, err := linkPrefix(unassigned); err == nil {
		t.Errorf("linkPrefix(%v) = %v, want an error for an address no interface holds", unassigned, got)
	}
}

func TestSameData(t *testing.T) {
	name := dnsmessage.MustNewName
	tests := []struct {
		name string
		got  dnsmessage.ResourceBody
		own  dnsmessage.ResourceBody
		want bool
	}{
		{
			name: "pointers that differ in letter case",
			got:  &dnsmessage.PTRResource{PTR: name("A.Local.")},
			own:  &dnsmessage.PTRResource{PTR: name("a.local.")},
			want: true,
		},
		{
			name: "pointers of equal length",
			got:  &dnsmessage.PTRResource{PTR: name("b.local.")},
			own:  &dnsmessage.PTRResource{PTR: name("a.local.")},
		},
		{
			name: "service with another priority",
			got:  &dnsmessage.SRVResource{Priority: 1, Port: 80, Target: name("a.local.")},
			own:  &dnsmessage.SRVResource{Port: 80, Target: name("a.local.")},
		},
		{
			name: "service with another weight",
			got:  &dnsmessage.SRVResource{Weight: 1, Port: 80, Target: name("a.local.")},
			own:  &dnsmessage.SRVResource{Port: 80, Target: name("a.local.")},
		},
		{
			name: "service with another target",
			got:  &dnsmessage.SRVResource{Port: 80, Target: name("b.local.")},
			own:  &dnsmessage.SRVResource{Port: 80, Target: name("a.local.")},
		},
		{
			name: "equal services",
			got:  &dnsmessage.SRVResource{Port: 80, Target: name("a.local.")},
			own:  &dnsmessage.SRVResource{Port: 80, Target: name("a.local.")},
			want: true,
		},
		{
			name: "text with fewer strings",
			got:  &dnsmessage.TXTResource{TXT: []string{"a=1"}},
			own:  &dnsmessage.TXTResource{TXT: []string{"a=1", "b=2"}},
		},
		{
			name: "body of another type",
			got:  &dnsmessage.AResource{A: [4]byte{192, 0, 2, 1}},
			own:  &dnsmessage.PTRResource{PTR: name("a.local.")},
		},
		{
			name: "type this responder never publishes",
			got:  &dnsmessage.AAAAResource{},
			own:  &dnsmessage.AAAAResource{},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := sameData(test.got, test.own); got != test.want {
				t.Errorf("sameData(%#v, %#v) = %t, want %t", test.got, test.own, got, test.want)
			}
		})
	}
}
