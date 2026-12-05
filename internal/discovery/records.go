package discovery

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

const (
	// serviceType is the DNS-SD type the Home Assistant integration browses.
	serviceType = "_hvv-anzeiger._tcp.local."
	// enumerationName is queried by clients that list all service types.
	enumerationName = "_services._dns-sd._udp.local."
	instancePrefix  = "HVV-Anzeiger-"

	// hostTTL applies to records that change with the host: SRV and A.
	hostTTL = 120
	// otherTTL applies to PTR and TXT records.
	otherTTL = 4500
	// legacyTTL caps record lifetimes in answers to resolvers that do not
	// implement mDNS caching (RFC 6762, section 6.7).
	legacyTTL = 10
	// noTTLLimit leaves record lifetimes unchanged.
	noTTLLimit = ^uint32(0)

	// topBit is the highest bit of the class field. In a resource record it
	// tells receivers to flush other records of the same name and type, in
	// a question it asks for a unicast response (RFC 6762, sections 10.2
	// and 5.4).
	topBit dnsmessage.Class = 1 << 15

	// maxLegacyQuestions bounds the questions echoed to a one-shot
	// resolver. Such resolvers ask one question per message.
	maxLegacyQuestions = 4

	// multicastInterval is the minimum time between two multicast
	// transmissions of the same record (RFC 6762, section 6).
	multicastInterval = time.Second
)

// Indexes into service.records.
const (
	pointerRecord     = iota // service type -> instance, shared
	enumerationRecord        // type enumeration -> service type, shared
	serviceRecord            // SRV of the instance
	textRecord               // TXT of the instance
	addressRecord            // A of the SRV target
	numRecords
)

// recordSet is a set of record indexes.
type recordSet uint8

const (
	// sharedRecords may also be announced by other responders.
	sharedRecords = recordSet(1<<pointerRecord | 1<<enumerationRecord)
	// broadcastRecords are announced unsolicited and withdrawn on shutdown.
	// The type enumeration is left out because other backends on the link
	// share it.
	broadcastRecords = recordSet(1<<pointerRecord | 1<<serviceRecord | 1<<textRecord | 1<<addressRecord)
)

func setOf(indexes ...int) recordSet {
	var s recordSet
	for _, i := range indexes {
		s |= 1 << i
	}
	return s
}

func (s recordSet) has(i int) bool { return s&(1<<i) != 0 }

// service is the immutable set of DNS records that describes one backend.
type service struct {
	// records hold class IN without the cache-flush bit and full TTLs.
	records [numRecords]dnsmessage.Resource
}

// newService builds the records for the web service described by opts on a
// machine named hostname that is reachable at addr.
func newService(hostname string, opts Options, addr netip.Addr) (*service, error) {
	if opts.Port < 1 || opts.Port > 65535 {
		return nil, fmt.Errorf("port %d is outside 1-65535", opts.Port)
	}
	if opts.Scheme != "http" && opts.Scheme != "https" {
		return nil, fmt.Errorf("scheme %q is neither http nor https", opts.Scheme)
	}
	if !addr.Is4() {
		return nil, fmt.Errorf("address %v is not IPv4", addr)
	}
	host := hostLabel(hostname)
	if host == "" {
		return nil, errors.New("host name is empty")
	}
	targetText := host + ".local."
	if configured := strings.TrimRight(opts.Hostname, "."); configured != "" {
		targetText = configured + "."
	}
	instanceText := instancePrefix + host + "." + serviceType

	instance, err := dnsmessage.NewName(instanceText)
	if err != nil {
		return nil, fmt.Errorf("instance name %q is too long for DNS", instanceText)
	}
	target, err := dnsmessage.NewName(targetText)
	if err != nil {
		return nil, fmt.Errorf("target name %q is too long for DNS", targetText)
	}
	// The constant names are known to be valid.
	browse := dnsmessage.MustNewName(serviceType)
	enumeration := dnsmessage.MustNewName(enumerationName)

	s := &service{records: [numRecords]dnsmessage.Resource{
		pointerRecord: {
			Header: header(browse, dnsmessage.TypePTR, otherTTL),
			Body:   &dnsmessage.PTRResource{PTR: instance},
		},
		enumerationRecord: {
			Header: header(enumeration, dnsmessage.TypePTR, otherTTL),
			Body:   &dnsmessage.PTRResource{PTR: browse},
		},
		serviceRecord: {
			Header: header(instance, dnsmessage.TypeSRV, hostTTL),
			Body:   &dnsmessage.SRVResource{Port: uint16(opts.Port), Target: target},
		},
		textRecord: {
			Header: header(instance, dnsmessage.TypeTXT, otherTTL),
			Body: &dnsmessage.TXTResource{TXT: []string{
				"api=/api/smart-home",
				"scheme=" + opts.Scheme,
				"version=1",
			}},
		},
		addressRecord: {
			Header: header(target, dnsmessage.TypeA, hostTTL),
			Body:   &dnsmessage.AResource{A: addr.As4()},
		},
	}}
	// Packing validates what NewName does not: empty and overlong labels.
	if _, err := s.broadcast(false); err != nil {
		return nil, fmt.Errorf("names %q and %q are not valid in DNS: %v", instanceText, targetText, err)
	}
	return s, nil
}

// hostLabel returns the operating system's host name without trailing dots
// and without a ".local" suffix, which some systems include.
func hostLabel(hostname string) string {
	host := strings.TrimRight(hostname, ".")
	const suffix = ".local"
	if len(host) > len(suffix) && strings.EqualFold(host[len(host)-len(suffix):], suffix) {
		host = host[:len(host)-len(suffix)]
	}
	return strings.TrimRight(host, ".")
}

func header(name dnsmessage.Name, typ dnsmessage.Type, ttl uint32) dnsmessage.ResourceHeader {
	return dnsmessage.ResourceHeader{Name: name, Type: typ, Class: dnsmessage.ClassINET, TTL: ttl}
}

// name returns the owner name of record i.
func (s *service) name(i int) dnsmessage.Name { return s.records[i].Header.Name }

// broadcast returns the unsolicited message that introduces the service to
// the link or, if goodbye is set, withdraws it by announcing a TTL of zero
// (RFC 6762, sections 8.3 and 10.1).
func (s *service) broadcast(goodbye bool) ([]byte, error) {
	maxTTL := noTTLLimit
	if goodbye {
		maxTTL = 0
	}
	return pack(responseHeader(0), nil, s.resources(broadcastRecords, maxTTL, true), nil)
}

// querier says where a query came from, which decides how it may be answered.
type querier int

const (
	// neighbor is a multicast DNS querier on the advertised subnet.
	neighbor querier = iota
	// remote is a multicast DNS querier with an address outside the
	// advertised subnet, for example behind an mDNS reflector between
	// VLANs. It is only ever answered by multicast.
	remote
	// legacyResolver is a resolver on the advertised subnet that sent its
	// query from a port other than 5353 and expects a conventional unicast
	// DNS response (RFC 6762, section 6.7).
	legacyResolver
)

// reply is the answer to one received message.
type reply struct {
	packet []byte
	// unicast sends the packet to the querier instead of the group.
	unicast bool
	// sent are the records a multicast reply carries.
	sent recordSet
	// shared asks for the random delay that keeps responders with the same
	// shared record from answering simultaneously (RFC 6762, section 6).
	shared bool
}

// respond decides how to answer the message in query, which came from the
// given kind of querier.
//
// sinceMulticast holds, for every record, the time since it was last sent to
// the group. The result is false if the message needs no answer, which
// includes all malformed messages.
func (s *service) respond(query []byte, from querier, sinceMulticast [numRecords]time.Duration) (reply, bool) {
	var p dnsmessage.Parser
	h, err := p.Start(query)
	if err != nil || h.Response || h.OpCode != 0 {
		return reply{}, false
	}
	var (
		echo                 []dnsmessage.Question
		answers, additionals recordSet
		legacy               = from == legacyResolver
		unicastWanted        = from == neighbor
	)
	for {
		q, err := p.Question()
		if errors.Is(err, dnsmessage.ErrSectionDone) {
			break
		}
		if err != nil {
			return reply{}, false
		}
		if legacy {
			if len(echo) == maxLegacyQuestions {
				return reply{}, false
			}
			echo = append(echo, q)
		}
		ans, add := s.answersTo(q)
		if ans == 0 {
			continue
		}
		answers |= ans
		additionals |= add
		if q.Class&topBit == 0 {
			unicastWanted = false
		}
	}
	known, ok := s.knownAnswers(&p)
	if !ok {
		return reply{}, false
	}
	answers &^= known
	additionals &^= known | answers
	if answers == 0 {
		return reply{}, false
	}

	switch {
	case legacy:
		// RFC 6762, section 6.7: repeat ID and question, keep lifetimes
		// short and never set the cache-flush bit.
		packet, ok := s.packResponse(h.ID, echo, answers, additionals, legacyTTL, false)
		return reply{packet: packet, unicast: true}, ok
	case unicastWanted && s.multicastRecently(answers|additionals, sinceMulticast):
		// RFC 6762, section 5.4: a unicast response suffices only while
		// other hosts still hold a recently multicast copy.
		packet, ok := s.packResponse(0, nil, answers, additionals, noTTLLimit, true)
		return reply{packet: packet, unicast: true}, ok
	}

	var tooRecent recordSet
	for i, since := range sinceMulticast {
		if since < multicastInterval {
			tooRecent |= 1 << i
		}
	}
	answers &^= tooRecent
	additionals &^= tooRecent
	if answers == 0 {
		return reply{}, false
	}
	packet, ok := s.packResponse(0, nil, answers, additionals, noTTLLimit, true)
	return reply{
		packet: packet,
		sent:   answers | additionals,
		shared: answers&sharedRecords != 0,
	}, ok
}

// packResponse packs a response message. It reports false if packing fails,
// which cannot happen for names that newService accepted and questions that
// were parsed from a message.
func (s *service) packResponse(id uint16, questions []dnsmessage.Question, answers, additionals recordSet, maxTTL uint32, flush bool) ([]byte, bool) {
	packet, err := pack(responseHeader(id), questions,
		s.resources(answers, maxTTL, flush), s.resources(additionals, maxTTL, flush))
	return packet, err == nil
}

// answersTo returns the records that answer q and the records the querier
// will need to use those answers.
func (s *service) answersTo(q dnsmessage.Question) (answers, additionals recordSet) {
	if class := q.Class &^ topBit; class != dnsmessage.ClassINET && class != dnsmessage.ClassANY {
		return 0, 0
	}
	wants := func(t dnsmessage.Type) bool { return q.Type == t || q.Type == dnsmessage.TypeALL }
	switch {
	case equalName(q.Name, s.name(pointerRecord)):
		if wants(dnsmessage.TypePTR) {
			return setOf(pointerRecord), setOf(serviceRecord, textRecord, addressRecord)
		}
	case equalName(q.Name, s.name(enumerationRecord)):
		if wants(dnsmessage.TypePTR) {
			return setOf(enumerationRecord), 0
		}
	case equalName(q.Name, s.name(serviceRecord)):
		if wants(dnsmessage.TypeSRV) {
			answers |= setOf(serviceRecord)
			additionals |= setOf(addressRecord)
		}
		if wants(dnsmessage.TypeTXT) {
			answers |= setOf(textRecord)
		}
	case equalName(q.Name, s.name(addressRecord)):
		if wants(dnsmessage.TypeA) {
			return setOf(addressRecord), 0
		}
	}
	return answers, additionals
}

// knownAnswers reads the answer section of a query and returns the records
// the querier already holds for at least half of their lifetime (RFC 6762,
// section 7.1). It reports false if the section is malformed.
func (s *service) knownAnswers(p *dnsmessage.Parser) (recordSet, bool) {
	var known recordSet
	for {
		h, err := p.AnswerHeader()
		if errors.Is(err, dnsmessage.ErrSectionDone) {
			return known, true
		}
		if err != nil {
			return 0, false
		}
		i, ok := s.find(h)
		if !ok {
			if err := p.SkipAnswer(); err != nil {
				return 0, false
			}
			continue
		}
		var body dnsmessage.ResourceBody
		switch h.Type {
		case dnsmessage.TypePTR:
			r, perr := p.PTRResource()
			body, err = &r, perr
		case dnsmessage.TypeSRV:
			r, perr := p.SRVResource()
			body, err = &r, perr
		case dnsmessage.TypeTXT:
			r, perr := p.TXTResource()
			body, err = &r, perr
		case dnsmessage.TypeA:
			r, perr := p.AResource()
			body, err = &r, perr
		}
		if err != nil {
			return 0, false
		}
		if h.TTL >= s.records[i].Header.TTL/2 && sameData(body, s.records[i].Body) {
			known |= 1 << i
		}
	}
}

// find returns the index of the record with the name, type and class of h.
func (s *service) find(h dnsmessage.ResourceHeader) (int, bool) {
	if h.Class&^topBit != dnsmessage.ClassINET {
		return 0, false
	}
	for i := range s.records {
		own := s.records[i].Header
		if own.Type == h.Type && equalName(own.Name, h.Name) {
			return i, true
		}
	}
	return 0, false
}

// resources returns copies of the records in set, in index order, with
// lifetimes of at most maxTTL seconds. If flush is set, records that only this
// responder owns carry the cache-flush bit.
func (s *service) resources(set recordSet, maxTTL uint32, flush bool) []dnsmessage.Resource {
	var out []dnsmessage.Resource
	for i, r := range s.records {
		if !set.has(i) {
			continue
		}
		r.Header.TTL = min(r.Header.TTL, maxTTL)
		if flush && !sharedRecords.has(i) {
			r.Header.Class |= topBit
		}
		out = append(out, r)
	}
	return out
}

// multicastRecently reports whether every record in set went to the group
// within the last quarter of its lifetime.
func (s *service) multicastRecently(set recordSet, sinceMulticast [numRecords]time.Duration) bool {
	for i, since := range sinceMulticast {
		quarter := time.Duration(s.records[i].Header.TTL) * time.Second / 4
		if set.has(i) && since >= quarter {
			return false
		}
	}
	return true
}

func responseHeader(id uint16) dnsmessage.Header {
	return dnsmessage.Header{ID: id, Response: true, Authoritative: true}
}

func pack(h dnsmessage.Header, questions []dnsmessage.Question, answers, additionals []dnsmessage.Resource) ([]byte, error) {
	m := dnsmessage.Message{Header: h, Questions: questions, Answers: answers, Additionals: additionals}
	return m.Pack()
}

// sameData reports whether a received record body equals one of our own.
func sameData(got, own dnsmessage.ResourceBody) bool {
	switch own := own.(type) {
	case *dnsmessage.PTRResource:
		g, ok := got.(*dnsmessage.PTRResource)
		return ok && equalName(g.PTR, own.PTR)
	case *dnsmessage.SRVResource:
		g, ok := got.(*dnsmessage.SRVResource)
		return ok && g.Priority == own.Priority && g.Weight == own.Weight &&
			g.Port == own.Port && equalName(g.Target, own.Target)
	case *dnsmessage.TXTResource:
		g, ok := got.(*dnsmessage.TXTResource)
		return ok && slices.Equal(g.TXT, own.TXT)
	case *dnsmessage.AResource:
		g, ok := got.(*dnsmessage.AResource)
		return ok && g.A == own.A
	}
	return false
}

// equalName compares two domain names the way DNS does: ASCII letters match
// regardless of case.
func equalName(a, b dnsmessage.Name) bool {
	if a.Length != b.Length {
		return false
	}
	for i := range int(a.Length) {
		if lower(a.Data[i]) != lower(b.Data[i]) {
			return false
		}
	}
	return true
}

func lower(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}
