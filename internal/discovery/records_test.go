package discovery

import (
	"fmt"
	"math"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"golang.org/x/net/dns/dnsmessage"
)

const (
	testInstance = "HVV-Anzeiger-server._hvv-anzeiger._tcp.local."
	testTarget   = "server.local."
)

// record is a readable form of a resource record.
type record struct {
	Name  string
	Type  dnsmessage.Type
	Flush bool
	TTL   uint32
	Data  string
}

// message is a readable form of a DNS message.
type message struct {
	ID          uint16
	Response    bool
	Questions   []string
	Answers     []record
	Additionals []record
}

// The records of the service that newTestService builds, as they appear in
// multicast responses.
var (
	wantPointer     = record{Name: serviceType, Type: dnsmessage.TypePTR, TTL: 4500, Data: testInstance}
	wantEnumeration = record{Name: enumerationName, Type: dnsmessage.TypePTR, TTL: 4500, Data: serviceType}
	wantService     = record{Name: testInstance, Type: dnsmessage.TypeSRV, Flush: true, TTL: 120, Data: "0 0 8080 " + testTarget}
	wantText        = record{Name: testInstance, Type: dnsmessage.TypeTXT, Flush: true, TTL: 4500, Data: "api=/api/smart-home|scheme=https|version=1"}
	wantAddress     = record{Name: testTarget, Type: dnsmessage.TypeA, Flush: true, TTL: 120, Data: "192.0.2.12"}
)

func newTestService(t *testing.T) *service {
	t.Helper()
	s, err := newService("server", Options{Port: 8080, Scheme: "https"}, netip.MustParseAddr("192.0.2.12"))
	if err != nil {
		t.Fatalf("newService for the test fixture: %v", err)
	}
	return s
}

func ask(name string, typ dnsmessage.Type) dnsmessage.Question {
	return dnsmessage.Question{Name: dnsmessage.MustNewName(name), Type: typ, Class: dnsmessage.ClassINET}
}

// askUnicast is ask with the unicast-response bit set.
func askUnicast(name string, typ dnsmessage.Type) dnsmessage.Question {
	q := ask(name, typ)
	q.Class |= topBit
	return q
}

func packQuery(t *testing.T, id uint16, questions []dnsmessage.Question, known []dnsmessage.Resource) []byte {
	t.Helper()
	m := dnsmessage.Message{Header: dnsmessage.Header{ID: id}, Questions: questions, Answers: known}
	packet, err := m.Pack()
	if err != nil {
		t.Fatalf("packing the test query: %v", err)
	}
	return packet
}

// decode parses a packet with an independent pass over the wire format.
func decode(packet []byte) (message, error) {
	var m dnsmessage.Message
	if err := m.Unpack(packet); err != nil {
		return message{}, err
	}
	out := message{ID: m.ID, Response: m.Response}
	for _, q := range m.Questions {
		out.Questions = append(out.Questions, fmt.Sprintf("%s %v", q.Name, q.Type))
	}
	for _, r := range m.Answers {
		out.Answers = append(out.Answers, readable(r))
	}
	for _, r := range m.Additionals {
		out.Additionals = append(out.Additionals, readable(r))
	}
	return out, nil
}

func readable(r dnsmessage.Resource) record {
	out := record{
		Name:  r.Header.Name.String(),
		Type:  r.Header.Type,
		Flush: r.Header.Class&topBit != 0,
		TTL:   r.Header.TTL,
	}
	switch body := r.Body.(type) {
	case *dnsmessage.PTRResource:
		out.Data = body.PTR.String()
	case *dnsmessage.SRVResource:
		out.Data = fmt.Sprintf("%d %d %d %s", body.Priority, body.Weight, body.Port, body.Target)
	case *dnsmessage.TXTResource:
		out.Data = strings.Join(body.TXT, "|")
	case *dnsmessage.AResource:
		out.Data = netip.AddrFrom4(body.A).String()
	default:
		out.Data = fmt.Sprintf("%#v", body)
	}
	return out
}

// neverSent is the multicast history of a freshly started responder.
func neverSent() [numRecords]time.Duration {
	return sentAgo(math.MaxInt64)
}

// sentAgo is the history after all records went to the group d ago.
func sentAgo(d time.Duration) [numRecords]time.Duration {
	var since [numRecords]time.Duration
	for i := range since {
		since[i] = d
	}
	return since
}

func TestNewServiceNames(t *testing.T) {
	tests := []struct {
		name         string
		hostname     string
		configured   string
		wantInstance string
		wantTarget   string
	}{
		{
			name:         "short host name",
			hostname:     "server",
			wantInstance: "HVV-Anzeiger-server._hvv-anzeiger._tcp.local.",
			wantTarget:   "server.local.",
		},
		{
			name:         "host name with trailing dot",
			hostname:     "server.",
			wantInstance: "HVV-Anzeiger-server._hvv-anzeiger._tcp.local.",
			wantTarget:   "server.local.",
		},
		{
			name:         "host name that already ends in .local",
			hostname:     "m1.local",
			wantInstance: "HVV-Anzeiger-m1._hvv-anzeiger._tcp.local.",
			wantTarget:   "m1.local.",
		},
		{
			name:         "upper-case .LOCAL suffix with trailing dot",
			hostname:     "M1.LOCAL.",
			wantInstance: "HVV-Anzeiger-M1._hvv-anzeiger._tcp.local.",
			wantTarget:   "M1.local.",
		},
		{
			name:         "fully qualified host name",
			hostname:     "srv.example.org",
			wantInstance: "HVV-Anzeiger-srv.example.org._hvv-anzeiger._tcp.local.",
			wantTarget:   "srv.example.org.local.",
		},
		{
			name:         "configured name outside .local",
			hostname:     "server",
			configured:   "hvv.example.net",
			wantInstance: "HVV-Anzeiger-server._hvv-anzeiger._tcp.local.",
			wantTarget:   "hvv.example.net.",
		},
		{
			name:         "configured name with trailing dots",
			hostname:     "server",
			configured:   "hvv.example.net..",
			wantInstance: "HVV-Anzeiger-server._hvv-anzeiger._tcp.local.",
			wantTarget:   "hvv.example.net.",
		},
		{
			name:         "configured .local name",
			hostname:     "server",
			configured:   "hvv-anzeiger.local",
			wantInstance: "HVV-Anzeiger-server._hvv-anzeiger._tcp.local.",
			wantTarget:   "hvv-anzeiger.local.",
		},
		{
			name:         "configured name of dots only falls back to the host",
			hostname:     "server",
			configured:   ".",
			wantInstance: "HVV-Anzeiger-server._hvv-anzeiger._tcp.local.",
			wantTarget:   "server.local.",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			opts := Options{Port: 8080, Scheme: "https", Hostname: test.configured}
			s, err := newService(test.hostname, opts, netip.MustParseAddr("192.0.2.12"))
			if err != nil {
				t.Fatalf("newService(%q, %+v) = %v, want no error", test.hostname, opts, err)
			}
			if got := s.name(serviceRecord).String(); got != test.wantInstance {
				t.Errorf("instance name = %q, want %q", got, test.wantInstance)
			}
			if got := s.name(addressRecord).String(); got != test.wantTarget {
				t.Errorf("target name = %q, want %q", got, test.wantTarget)
			}
			srv, ok := s.records[serviceRecord].Body.(*dnsmessage.SRVResource)
			if !ok {
				t.Fatalf("service record body is %T, want *dnsmessage.SRVResource", s.records[serviceRecord].Body)
			}
			if got := srv.Target.String(); got != test.wantTarget {
				t.Errorf("SRV target = %q, want %q", got, test.wantTarget)
			}
		})
	}
}

func TestNewServiceRejectsInvalidInput(t *testing.T) {
	valid := Options{Port: 8080, Scheme: "https"}
	ipv4 := netip.MustParseAddr("192.0.2.12")
	tests := []struct {
		name     string
		hostname string
		opts     Options
		addr     netip.Addr
	}{
		{name: "port zero", hostname: "server", opts: Options{Port: 0, Scheme: "https"}, addr: ipv4},
		{name: "port above range", hostname: "server", opts: Options{Port: 65536, Scheme: "https"}, addr: ipv4},
		{name: "unknown scheme", hostname: "server", opts: Options{Port: 8080, Scheme: "ftp"}, addr: ipv4},
		{name: "empty scheme", hostname: "server", opts: Options{Port: 8080}, addr: ipv4},
		{name: "IPv6 address", hostname: "server", opts: valid, addr: netip.MustParseAddr("2001:db8::1")},
		{name: "invalid address", hostname: "server", opts: valid},
		{name: "empty host name", hostname: "", opts: valid, addr: ipv4},
		{name: "host name of dots", hostname: "..", opts: valid, addr: ipv4},
		{name: "host name that is only the suffix", hostname: ".local", opts: valid, addr: ipv4},
		{name: "host label over 63 bytes", hostname: strings.Repeat("a", 64), opts: valid, addr: ipv4},
		{name: "instance name over 255 bytes", hostname: strings.Repeat("a.", 120) + "a", opts: valid, addr: ipv4},
		{
			name:     "configured name with empty label",
			hostname: "server",
			opts:     Options{Port: 8080, Scheme: "https", Hostname: "hvv..example.net"},
			addr:     ipv4,
		},
		{
			name:     "configured name over 255 bytes",
			hostname: "server",
			opts:     Options{Port: 8080, Scheme: "https", Hostname: strings.Repeat("a.", 130) + "net"},
			addr:     ipv4,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			s, err := newService(test.hostname, test.opts, test.addr)
			if err == nil {
				t.Errorf("newService(%q, %+v, %v) = %+v, want an error", test.hostname, test.opts, test.addr, s)
			}
		})
	}
}

func TestBroadcast(t *testing.T) {
	withTTL := func(r record, ttl uint32) record {
		r.TTL = ttl
		return r
	}
	tests := []struct {
		name    string
		goodbye bool
		want    message
	}{
		{
			name: "announcement",
			want: message{
				Response: true,
				Answers:  []record{wantPointer, wantService, wantText, wantAddress},
			},
		},
		{
			name:    "goodbye",
			goodbye: true,
			want: message{
				Response: true,
				Answers: []record{
					withTTL(wantPointer, 0),
					withTTL(wantService, 0),
					withTTL(wantText, 0),
					withTTL(wantAddress, 0),
				},
			},
		},
	}
	s := newTestService(t)
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			packet, err := s.broadcast(test.goodbye)
			if err != nil {
				t.Fatalf("broadcast(%t) = %v, want no error", test.goodbye, err)
			}
			got, err := decode(packet)
			if err != nil {
				t.Fatalf("broadcast(%t) is not a DNS message: %v", test.goodbye, err)
			}
			if diff := cmp.Diff(test.want, got); diff != "" {
				t.Errorf("broadcast(%t) mismatch (-want +got):\n%s", test.goodbye, diff)
			}
		})
	}
}

func TestRespondAnswersQuestions(t *testing.T) {
	anyClass := ask(serviceType, dnsmessage.TypePTR)
	anyClass.Class = dnsmessage.ClassANY
	tests := []struct {
		name            string
		questions       []dnsmessage.Question
		wantAnswers     []record
		wantAdditionals []record
		wantSent        recordSet
		wantShared      bool
	}{
		{
			name:            "browse for the service type",
			questions:       []dnsmessage.Question{ask(serviceType, dnsmessage.TypePTR)},
			wantAnswers:     []record{wantPointer},
			wantAdditionals: []record{wantService, wantText, wantAddress},
			wantSent:        setOf(pointerRecord, serviceRecord, textRecord, addressRecord),
			wantShared:      true,
		},
		{
			name:            "browse with different letter case",
			questions:       []dnsmessage.Question{ask("_HVV-Anzeiger._TCP.Local.", dnsmessage.TypePTR)},
			wantAnswers:     []record{wantPointer},
			wantAdditionals: []record{wantService, wantText, wantAddress},
			wantSent:        setOf(pointerRecord, serviceRecord, textRecord, addressRecord),
			wantShared:      true,
		},
		{
			name:            "browse with class ANY",
			questions:       []dnsmessage.Question{anyClass},
			wantAnswers:     []record{wantPointer},
			wantAdditionals: []record{wantService, wantText, wantAddress},
			wantSent:        setOf(pointerRecord, serviceRecord, textRecord, addressRecord),
			wantShared:      true,
		},
		{
			name:            "any record of the service type",
			questions:       []dnsmessage.Question{ask(serviceType, dnsmessage.TypeALL)},
			wantAnswers:     []record{wantPointer},
			wantAdditionals: []record{wantService, wantText, wantAddress},
			wantSent:        setOf(pointerRecord, serviceRecord, textRecord, addressRecord),
			wantShared:      true,
		},
		{
			name:        "service type enumeration",
			questions:   []dnsmessage.Question{ask(enumerationName, dnsmessage.TypePTR)},
			wantAnswers: []record{wantEnumeration},
			wantSent:    setOf(enumerationRecord),
			wantShared:  true,
		},
		{
			name:            "SRV of the instance",
			questions:       []dnsmessage.Question{ask(testInstance, dnsmessage.TypeSRV)},
			wantAnswers:     []record{wantService},
			wantAdditionals: []record{wantAddress},
			wantSent:        setOf(serviceRecord, addressRecord),
		},
		{
			name:        "TXT of the instance",
			questions:   []dnsmessage.Question{ask(testInstance, dnsmessage.TypeTXT)},
			wantAnswers: []record{wantText},
			wantSent:    setOf(textRecord),
		},
		{
			name:            "any record of the instance",
			questions:       []dnsmessage.Question{ask(testInstance, dnsmessage.TypeALL)},
			wantAnswers:     []record{wantService, wantText},
			wantAdditionals: []record{wantAddress},
			wantSent:        setOf(serviceRecord, textRecord, addressRecord),
		},
		{
			name:        "address of the target",
			questions:   []dnsmessage.Question{ask(testTarget, dnsmessage.TypeA)},
			wantAnswers: []record{wantAddress},
			wantSent:    setOf(addressRecord),
		},
		{
			name:        "any record of the target",
			questions:   []dnsmessage.Question{ask("SERVER.local.", dnsmessage.TypeALL)},
			wantAnswers: []record{wantAddress},
			wantSent:    setOf(addressRecord),
		},
		{
			name: "everything a resolver needs in one message",
			questions: []dnsmessage.Question{
				ask(serviceType, dnsmessage.TypePTR),
				ask(testInstance, dnsmessage.TypeSRV),
				ask(testInstance, dnsmessage.TypeTXT),
				ask(testTarget, dnsmessage.TypeA),
				ask(testTarget, dnsmessage.TypeAAAA),
			},
			wantAnswers: []record{wantPointer, wantService, wantText, wantAddress},
			wantSent:    setOf(pointerRecord, serviceRecord, textRecord, addressRecord),
			wantShared:  true,
		},
		{
			name: "unrelated question next to a matching one",
			questions: []dnsmessage.Question{
				ask("_ipp._tcp.local.", dnsmessage.TypePTR),
				ask(testInstance, dnsmessage.TypeTXT),
			},
			wantAnswers: []record{wantText},
			wantSent:    setOf(textRecord),
		},
	}
	s := newTestService(t)
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := s.respond(packQuery(t, 7, test.questions, nil), neighbor, neverSent())
			if !ok {
				t.Fatalf("respond(%v) gave no answer", test.questions)
			}
			if got.unicast {
				t.Errorf("respond(%v) is unicast, want multicast", test.questions)
			}
			if got.sent != test.wantSent {
				t.Errorf("respond(%v).sent = %05b, want %05b", test.questions, got.sent, test.wantSent)
			}
			if got.shared != test.wantShared {
				t.Errorf("respond(%v).shared = %t, want %t", test.questions, got.shared, test.wantShared)
			}
			msg, err := decode(got.packet)
			if err != nil {
				t.Fatalf("respond(%v) is not a DNS message: %v", test.questions, err)
			}
			// Multicast responses carry no question and ID zero.
			want := message{Response: true, Answers: test.wantAnswers, Additionals: test.wantAdditionals}
			if diff := cmp.Diff(want, msg); diff != "" {
				t.Errorf("respond(%v) mismatch (-want +got):\n%s", test.questions, diff)
			}
		})
	}
}

func TestRespondAnswersAddressOfConfiguredName(t *testing.T) {
	// Home Assistant accepts a discovered service only with an address, and
	// its resolver asks the group for the address of whatever name the SRV
	// record points to.
	opts := Options{Port: 8080, Scheme: "http", Hostname: "hvv.example.net"}
	s, err := newService("server", opts, netip.MustParseAddr("192.0.2.12"))
	if err != nil {
		t.Fatalf("newService(server, %+v) = %v", opts, err)
	}
	questions := []dnsmessage.Question{ask("hvv.example.net.", dnsmessage.TypeA)}

	got, ok := s.respond(packQuery(t, 0, questions, nil), neighbor, neverSent())
	if !ok {
		t.Fatalf("respond(%v) gave no answer", questions)
	}
	msg, err := decode(got.packet)
	if err != nil {
		t.Fatalf("respond(%v) is not a DNS message: %v", questions, err)
	}
	want := message{Response: true, Answers: []record{
		{Name: "hvv.example.net.", Type: dnsmessage.TypeA, Flush: true, TTL: 120, Data: "192.0.2.12"},
	}}
	if diff := cmp.Diff(want, msg); diff != "" {
		t.Errorf("respond(%v) mismatch (-want +got):\n%s", questions, diff)
	}
	if _, ok := s.respond(packQuery(t, 0, []dnsmessage.Question{ask("server.local.", dnsmessage.TypeA)}, nil), neighbor, neverSent()); ok {
		t.Errorf("reply answered for server.local., which is not the announced target")
	}
}

func TestRespondIgnoresMessages(t *testing.T) {
	query := func(q ...dnsmessage.Question) dnsmessage.Message {
		return dnsmessage.Message{Questions: q}
	}
	chaos := ask(serviceType, dnsmessage.TypePTR)
	chaos.Class = dnsmessage.ClassCHAOS
	response := query(ask(serviceType, dnsmessage.TypePTR))
	response.Response = true
	update := query(ask(serviceType, dnsmessage.TypePTR))
	update.OpCode = 5

	tests := []struct {
		name string
		msg  dnsmessage.Message
	}{
		{name: "no question", msg: query()},
		{name: "other service type", msg: query(ask("_ipp._tcp.local.", dnsmessage.TypePTR))},
		{name: "other instance", msg: query(ask("HVV-Anzeiger-other._hvv-anzeiger._tcp.local.", dnsmessage.TypeSRV))},
		{name: "other host", msg: query(ask("other.local.", dnsmessage.TypeA))},
		{name: "IPv6 address of the target", msg: query(ask(testTarget, dnsmessage.TypeAAAA))},
		{name: "address of the instance name", msg: query(ask(testInstance, dnsmessage.TypeA))},
		{name: "SRV of the service type", msg: query(ask(serviceType, dnsmessage.TypeSRV))},
		{name: "TXT of the enumeration name", msg: query(ask(enumerationName, dnsmessage.TypeTXT))},
		{name: "PTR of the target", msg: query(ask(testTarget, dnsmessage.TypePTR))},
		{name: "class CHAOS", msg: query(chaos)},
		{name: "a response", msg: response},
		{name: "not a standard query", msg: update},
	}
	s := newTestService(t)
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			packet, err := test.msg.Pack()
			if err != nil {
				t.Fatalf("packing the test message: %v", err)
			}
			for _, from := range []querier{neighbor, remote, legacyResolver} {
				if got, ok := s.respond(packet, from, neverSent()); ok {
					t.Errorf("respond(from=%d) = %+v, want no answer", from, got)
				}
			}
		})
	}
}

func TestRespondIgnoresMalformedPackets(t *testing.T) {
	s := newTestService(t)
	browse := packQuery(t, 1, []dnsmessage.Question{ask(serviceType, dnsmessage.TypePTR)}, nil)
	textQuestion := []dnsmessage.Question{ask(testInstance, dnsmessage.TypeTXT)}
	// A known answer starts where the message without it ends.
	answerStart := len(packQuery(t, 1, textQuestion, nil))
	withKnown := packQuery(t, 1, textQuestion, []dnsmessage.Resource{s.records[pointerRecord]})
	foreignKnown := packQuery(t, 1, textQuestion, []dnsmessage.Resource{{
		Header: header(dnsmessage.MustNewName("printer.local."), dnsmessage.TypeA, 120),
		Body:   &dnsmessage.AResource{A: [4]byte{192, 0, 2, 99}},
	}})
	// An A record of our target whose data is three bytes long.
	shortAddress := packQuery(t, 1, textQuestion, []dnsmessage.Resource{s.records[addressRecord]})
	shortAddress = shortAddress[:len(shortAddress)-1]
	shortAddress[len(shortAddress)-4] = 3

	tests := []struct {
		name   string
		packet []byte
	}{
		{name: "empty", packet: nil},
		{name: "shorter than a header", packet: browse[:11]},
		{name: "header announces a question that is missing", packet: browse[:12]},
		{name: "question cut inside the name", packet: browse[:20]},
		{name: "question cut before type and class", packet: browse[:len(browse)-3]},
		{name: "known answer cut inside its header", packet: withKnown[:answerStart+5]},
		{name: "known answer cut inside its data", packet: withKnown[:len(withKnown)-1]},
		{name: "foreign known answer cut inside its data", packet: foreignKnown[:len(foreignKnown)-2]},
		{name: "known address with a wrong length", packet: shortAddress},
		{name: "name with a forward compression pointer", packet: []byte{
			0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0,
			0xc0, 0x20, 0, 12, 0, 1,
		}},
		{name: "garbage", packet: []byte("GET / HTTP/1.1\r\nHost: example\r\n\r\n")},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for _, from := range []querier{neighbor, remote, legacyResolver} {
				if got, ok := s.respond(test.packet, from, neverSent()); ok {
					t.Errorf("respond(%x, from=%d) = %+v, want no answer", test.packet, from, got)
				}
			}
		})
	}
}

func TestRespondSuppressesKnownAnswers(t *testing.T) {
	s := newTestService(t)
	known := func(i int, ttl uint32) dnsmessage.Resource {
		r := s.records[i]
		r.Header.TTL = ttl
		return r
	}
	otherPointer := dnsmessage.Resource{
		Header: header(dnsmessage.MustNewName(serviceType), dnsmessage.TypePTR, 4500),
		Body:   &dnsmessage.PTRResource{PTR: dnsmessage.MustNewName("HVV-Anzeiger-other._hvv-anzeiger._tcp.local.")},
	}
	otherPort := known(serviceRecord, 120)
	otherPort.Body = &dnsmessage.SRVResource{Port: 9090, Target: dnsmessage.MustNewName(testTarget)}
	otherText := known(textRecord, 4500)
	otherText.Body = &dnsmessage.TXTResource{TXT: []string{"api=/api/smart-home", "scheme=http", "version=1"}}
	otherAddress := known(addressRecord, 120)
	otherAddress.Body = &dnsmessage.AResource{A: [4]byte{192, 0, 2, 99}}
	flushed := known(addressRecord, 120)
	flushed.Header.Class |= topBit
	chaos := known(addressRecord, 120)
	chaos.Header.Class = dnsmessage.ClassCHAOS
	upperCase := dnsmessage.Resource{
		Header: header(dnsmessage.MustNewName("_HVV-ANZEIGER._tcp.local."), dnsmessage.TypePTR, 4500),
		Body:   &dnsmessage.PTRResource{PTR: dnsmessage.MustNewName(strings.ToUpper(testInstance))},
	}
	exotic := dnsmessage.Resource{
		Header: header(dnsmessage.MustNewName(testInstance), dnsmessage.TypeAAAA, 120),
		Body:   &dnsmessage.AAAAResource{},
	}

	tests := []struct {
		name            string
		questions       []dnsmessage.Question
		known           []dnsmessage.Resource
		wantAnswers     []record // nil means no reply at all
		wantAdditionals []record
	}{
		{
			name:      "pointer known for its full lifetime",
			questions: []dnsmessage.Question{ask(serviceType, dnsmessage.TypePTR)},
			known:     []dnsmessage.Resource{known(pointerRecord, 4500)},
		},
		{
			name:      "pointer known for exactly half its lifetime",
			questions: []dnsmessage.Question{ask(serviceType, dnsmessage.TypePTR)},
			known:     []dnsmessage.Resource{known(pointerRecord, 2250)},
		},
		{
			name:      "pointer known in different letter case",
			questions: []dnsmessage.Question{ask(serviceType, dnsmessage.TypePTR)},
			known:     []dnsmessage.Resource{upperCase},
		},
		{
			name:            "pointer known for less than half its lifetime",
			questions:       []dnsmessage.Question{ask(serviceType, dnsmessage.TypePTR)},
			known:           []dnsmessage.Resource{known(pointerRecord, 2249)},
			wantAnswers:     []record{wantPointer},
			wantAdditionals: []record{wantService, wantText, wantAddress},
		},
		{
			name:            "pointer to another instance is known",
			questions:       []dnsmessage.Question{ask(serviceType, dnsmessage.TypePTR)},
			known:           []dnsmessage.Resource{otherPointer},
			wantAnswers:     []record{wantPointer},
			wantAdditionals: []record{wantService, wantText, wantAddress},
		},
		{
			name:            "additional records the querier holds are left out",
			questions:       []dnsmessage.Question{ask(serviceType, dnsmessage.TypePTR)},
			known:           []dnsmessage.Resource{known(serviceRecord, 120), known(textRecord, 4500)},
			wantAnswers:     []record{wantPointer},
			wantAdditionals: []record{wantAddress},
		},
		{
			name:        "service record known, text still answered",
			questions:   []dnsmessage.Question{ask(testInstance, dnsmessage.TypeALL)},
			known:       []dnsmessage.Resource{known(serviceRecord, 60), known(addressRecord, 60)},
			wantAnswers: []record{wantText},
		},
		{
			name:            "service record with another port is known",
			questions:       []dnsmessage.Question{ask(testInstance, dnsmessage.TypeSRV)},
			known:           []dnsmessage.Resource{otherPort},
			wantAnswers:     []record{wantService},
			wantAdditionals: []record{wantAddress},
		},
		{
			name:        "text record with other content is known",
			questions:   []dnsmessage.Question{ask(testInstance, dnsmessage.TypeTXT)},
			known:       []dnsmessage.Resource{otherText},
			wantAnswers: []record{wantText},
		},
		{
			name:      "address known with the cache-flush bit",
			questions: []dnsmessage.Question{ask(testTarget, dnsmessage.TypeA)},
			known:     []dnsmessage.Resource{flushed},
		},
		{
			name:        "another address is known",
			questions:   []dnsmessage.Question{ask(testTarget, dnsmessage.TypeA)},
			known:       []dnsmessage.Resource{otherAddress},
			wantAnswers: []record{wantAddress},
		},
		{
			name:        "address known in another class",
			questions:   []dnsmessage.Question{ask(testTarget, dnsmessage.TypeA)},
			known:       []dnsmessage.Resource{chaos},
			wantAnswers: []record{wantAddress},
		},
		{
			name:        "unrelated known answers are skipped",
			questions:   []dnsmessage.Question{ask(testInstance, dnsmessage.TypeTXT)},
			known:       []dnsmessage.Resource{exotic, otherPointer},
			wantAnswers: []record{wantText},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := s.respond(packQuery(t, 0, test.questions, test.known), neighbor, neverSent())
			if test.wantAnswers == nil {
				if ok {
					t.Errorf("reply = %+v, want no answer", got)
				}
				return
			}
			if !ok {
				t.Fatalf("reply gave no answer, want %v", test.wantAnswers)
			}
			msg, err := decode(got.packet)
			if err != nil {
				t.Fatalf("reply is not a DNS message: %v", err)
			}
			want := message{Response: true, Answers: test.wantAnswers, Additionals: test.wantAdditionals}
			if diff := cmp.Diff(want, msg); diff != "" {
				t.Errorf("reply mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestRespondHonorsUnicastResponseBit(t *testing.T) {
	// The service and address records live 120 s, so a quarter is 30 s.
	staleAddress := sentAgo(time.Second)
	staleAddress[addressRecord] = 30 * time.Second

	tests := []struct {
		name        string
		from        querier // neighbor unless stated
		questions   []dnsmessage.Question
		since       [numRecords]time.Duration
		wantUnicast bool
	}{
		{
			name:        "all records were multicast recently",
			questions:   []dnsmessage.Question{askUnicast(serviceType, dnsmessage.TypePTR)},
			since:       sentAgo(29 * time.Second),
			wantUnicast: true,
		},
		{
			name:        "recently multicast within the rate limit interval",
			questions:   []dnsmessage.Question{askUnicast(serviceType, dnsmessage.TypePTR)},
			since:       sentAgo(0),
			wantUnicast: true,
		},
		{
			name:      "records were never multicast",
			questions: []dnsmessage.Question{askUnicast(serviceType, dnsmessage.TypePTR)},
			since:     neverSent(),
		},
		{
			name:      "an additional record is a quarter lifetime old",
			questions: []dnsmessage.Question{askUnicast(serviceType, dnsmessage.TypePTR)},
			since:     staleAddress,
		},
		{
			name:        "a stale record that is not part of the answer",
			questions:   []dnsmessage.Question{askUnicast(testInstance, dnsmessage.TypeTXT)},
			since:       staleAddress,
			wantUnicast: true,
		},
		{
			name: "one question accepts multicast",
			questions: []dnsmessage.Question{
				askUnicast(testInstance, dnsmessage.TypeSRV),
				ask(testInstance, dnsmessage.TypeTXT),
			},
			since: sentAgo(29 * time.Second),
		},
		{
			name: "unanswered question does not decide",
			questions: []dnsmessage.Question{
				askUnicast(testInstance, dnsmessage.TypeSRV),
				ask("_ipp._tcp.local.", dnsmessage.TypePTR),
			},
			since:       sentAgo(29 * time.Second),
			wantUnicast: true,
		},
		{
			name:      "querier outside the subnet gets multicast",
			from:      remote,
			questions: []dnsmessage.Question{askUnicast(serviceType, dnsmessage.TypePTR)},
			since:     sentAgo(29 * time.Second),
		},
	}
	s := newTestService(t)
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := s.respond(packQuery(t, 99, test.questions, nil), test.from, test.since)
			if !ok {
				t.Fatalf("respond(%v) gave no answer", test.questions)
			}
			if got.unicast != test.wantUnicast {
				t.Errorf("respond(%v).unicast = %t, want %t", test.questions, got.unicast, test.wantUnicast)
			}
			if got.unicast && (got.sent != 0 || got.shared) {
				t.Errorf("unicast reply has multicast bookkeeping: sent=%05b shared=%t", got.sent, got.shared)
			}
			msg, err := decode(got.packet)
			if err != nil {
				t.Fatalf("respond(%v) is not a DNS message: %v", test.questions, err)
			}
			// An mDNS response keeps full lifetimes and cache-flush
			// bits whichever way it travels.
			if msg.ID != 0 || len(msg.Questions) != 0 {
				t.Errorf("respond(%v) has ID %d and questions %v, want neither", test.questions, msg.ID, msg.Questions)
			}
			for _, r := range append(msg.Answers, msg.Additionals...) {
				if r.Type != dnsmessage.TypePTR && !r.Flush {
					t.Errorf("record %+v lacks the cache-flush bit", r)
				}
				if r.TTL != 120 && r.TTL != 4500 {
					t.Errorf("record %+v has a shortened lifetime", r)
				}
			}
		})
	}
}

func TestRespondToLegacyResolver(t *testing.T) {
	legacy := func(r record) record {
		r.TTL = 10
		r.Flush = false
		return r
	}
	tests := []struct {
		name      string
		questions []dnsmessage.Question
		since     [numRecords]time.Duration
		want      message
	}{
		{
			name:      "browse",
			questions: []dnsmessage.Question{ask(serviceType, dnsmessage.TypePTR)},
			since:     neverSent(),
			want: message{
				ID:          4711,
				Response:    true,
				Questions:   []string{serviceType + " TypePTR"},
				Answers:     []record{legacy(wantPointer)},
				Additionals: []record{legacy(wantService), legacy(wantText), legacy(wantAddress)},
			},
		},
		{
			name:      "answered although the records were multicast just now",
			questions: []dnsmessage.Question{ask(testTarget, dnsmessage.TypeA)},
			since:     sentAgo(0),
			want: message{
				ID:        4711,
				Response:  true,
				Questions: []string{testTarget + " TypeA"},
				Answers:   []record{legacy(wantAddress)},
			},
		},
		{
			name: "all questions are repeated",
			questions: []dnsmessage.Question{
				ask(testTarget, dnsmessage.TypeA),
				ask(testTarget, dnsmessage.TypeAAAA),
			},
			since: neverSent(),
			want: message{
				ID:        4711,
				Response:  true,
				Questions: []string{testTarget + " TypeA", testTarget + " TypeAAAA"},
				Answers:   []record{legacy(wantAddress)},
			},
		},
	}
	s := newTestService(t)
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := s.respond(packQuery(t, 4711, test.questions, nil), legacyResolver, test.since)
			if !ok {
				t.Fatalf("respond(%v) gave no answer", test.questions)
			}
			if !got.unicast || got.sent != 0 || got.shared {
				t.Errorf("respond(%v) = unicast %t, sent %05b, shared %t; want a plain unicast reply",
					test.questions, got.unicast, got.sent, got.shared)
			}
			msg, err := decode(got.packet)
			if err != nil {
				t.Fatalf("respond(%v) is not a DNS message: %v", test.questions, err)
			}
			if diff := cmp.Diff(test.want, msg); diff != "" {
				t.Errorf("respond(%v) mismatch (-want +got):\n%s", test.questions, diff)
			}
		})
	}
}

func TestRespondIgnoresLegacyQueryWithManyQuestions(t *testing.T) {
	s := newTestService(t)
	var questions []dnsmessage.Question
	for range maxLegacyQuestions + 1 {
		questions = append(questions, ask(testTarget, dnsmessage.TypeA))
	}
	packet := packQuery(t, 1, questions, nil)

	if got, ok := s.respond(packet, legacyResolver, neverSent()); ok {
		t.Errorf("reply to a legacy query with %d questions = %+v, want no answer", len(questions), got)
	}
	if _, ok := s.respond(packet, neighbor, neverSent()); !ok {
		t.Errorf("reply to an mDNS query with %d questions gave no answer", len(questions))
	}
}

func TestRespondLimitsMulticastRate(t *testing.T) {
	onlyAddressRecent := neverSent()
	onlyAddressRecent[addressRecord] = 999 * time.Millisecond
	onlyPointerRecent := neverSent()
	onlyPointerRecent[pointerRecord] = 0

	tests := []struct {
		name            string
		from            querier // neighbor unless stated
		questions       []dnsmessage.Question
		since           [numRecords]time.Duration
		wantAnswers     []record // nil means no reply at all
		wantAdditionals []record
		wantSent        recordSet
	}{
		{
			name:      "answer was multicast less than a second ago",
			questions: []dnsmessage.Question{ask(serviceType, dnsmessage.TypePTR)},
			since:     onlyPointerRecent,
		},
		{
			name:            "answer was multicast a second ago",
			questions:       []dnsmessage.Question{ask(serviceType, dnsmessage.TypePTR)},
			since:           sentAgo(time.Second),
			wantAnswers:     []record{wantPointer},
			wantAdditionals: []record{wantService, wantText, wantAddress},
			wantSent:        setOf(pointerRecord, serviceRecord, textRecord, addressRecord),
		},
		{
			name:            "recent additional record is left out",
			questions:       []dnsmessage.Question{ask(serviceType, dnsmessage.TypePTR)},
			since:           onlyAddressRecent,
			wantAnswers:     []record{wantPointer},
			wantAdditionals: []record{wantService, wantText},
			wantSent:        setOf(pointerRecord, serviceRecord, textRecord),
		},
		{
			name:        "recent answer is left out, the other is sent",
			questions:   []dnsmessage.Question{ask(testInstance, dnsmessage.TypeALL)},
			since:       onlyAddressRecent,
			wantAnswers: []record{wantService, wantText},
			wantSent:    setOf(serviceRecord, textRecord),
		},
		{
			name:      "querier outside the subnet cannot bypass the limit with a unicast request",
			from:      remote,
			questions: []dnsmessage.Question{askUnicast(testTarget, dnsmessage.TypeA)},
			since:     onlyAddressRecent,
		},
		{
			name:      "unicast request falls back to multicast and is rate limited",
			questions: []dnsmessage.Question{askUnicast(testTarget, dnsmessage.TypeA), ask(testTarget, dnsmessage.TypeA)},
			since:     onlyAddressRecent,
		},
	}
	s := newTestService(t)
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := s.respond(packQuery(t, 0, test.questions, nil), test.from, test.since)
			if test.wantAnswers == nil {
				if ok {
					t.Errorf("respond(%v) = %+v, want no answer", test.questions, got)
				}
				return
			}
			if !ok {
				t.Fatalf("respond(%v) gave no answer", test.questions)
			}
			if got.unicast {
				t.Errorf("respond(%v) is unicast, want multicast", test.questions)
			}
			if got.sent != test.wantSent {
				t.Errorf("respond(%v).sent = %05b, want %05b", test.questions, got.sent, test.wantSent)
			}
			msg, err := decode(got.packet)
			if err != nil {
				t.Fatalf("respond(%v) is not a DNS message: %v", test.questions, err)
			}
			want := message{Response: true, Answers: test.wantAnswers, Additionals: test.wantAdditionals}
			if diff := cmp.Diff(want, msg); diff != "" {
				t.Errorf("respond(%v) mismatch (-want +got):\n%s", test.questions, diff)
			}
		})
	}
}

func FuzzRespond(f *testing.F) {
	s, err := newService("server", Options{Port: 8080, Scheme: "https"}, netip.MustParseAddr("192.0.2.12"))
	if err != nil {
		f.Fatalf("newService for the fuzz fixture: %v", err)
	}
	seeds := []dnsmessage.Message{
		{Questions: []dnsmessage.Question{ask(serviceType, dnsmessage.TypePTR)}},
		{Questions: []dnsmessage.Question{askUnicast(testInstance, dnsmessage.TypeALL)}},
		{
			Questions: []dnsmessage.Question{ask(serviceType, dnsmessage.TypePTR), ask(testTarget, dnsmessage.TypeA)},
			Answers:   []dnsmessage.Resource{s.records[pointerRecord], s.records[serviceRecord], s.records[textRecord]},
		},
	}
	for _, seed := range seeds {
		packet, err := seed.Pack()
		if err != nil {
			f.Fatalf("packing a fuzz seed: %v", err)
		}
		f.Add(packet, uint8(neighbor), int64(0))
		f.Add(packet, uint8(remote), int64(time.Hour))
		f.Add(packet, uint8(legacyResolver), int64(time.Minute))
	}
	f.Fuzz(func(t *testing.T, packet []byte, kind uint8, since int64) {
		from := querier(kind % 3)
		got, ok := s.respond(packet, from, sentAgo(time.Duration(since)))
		if !ok {
			return
		}
		msg, err := decode(got.packet)
		if err != nil {
			t.Fatalf("respond(%x, from=%d) is not a DNS message: %v", packet, from, err)
		}
		if !msg.Response || len(msg.Answers) == 0 {
			t.Errorf("respond(%x, from=%d) = %+v, want a response with answers", packet, from, msg)
		}
		switch from {
		case legacyResolver:
			if !got.unicast || len(msg.Questions) == 0 {
				t.Errorf("respond(%x) to a legacy resolver = unicast %t, questions %v; want a unicast reply that repeats the question",
					packet, got.unicast, msg.Questions)
			}
		default:
			if msg.ID != 0 || len(msg.Questions) != 0 {
				t.Errorf("respond(%x, from=%d) has ID %d and questions %v, want neither", packet, from, msg.ID, msg.Questions)
			}
		}
		if from == remote && got.unicast {
			t.Errorf("respond(%x) answers a remote querier by unicast", packet)
		}
	})
}
