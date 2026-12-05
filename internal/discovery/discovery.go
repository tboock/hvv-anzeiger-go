// Package discovery announces the backend on the local network so that the
// Home Assistant integration finds it without manual configuration.
//
// It is a deliberately small multicast DNS responder (RFC 6762) for one
// DNS-SD service instance (RFC 6763) of type _hvv-anzeiger._tcp on one IPv4
// interface. Compared with a general-purpose responder it
//
//   - announces immediately, without probing for name conflicts,
//   - answers only IPv4 and publishes no negative (NSEC) records,
//   - sends unicast answers only to addresses on the subnet of the advertised
//     interface; other queriers are answered by multicast or, if they are
//     conventional DNS resolvers, not at all.
package discovery

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"sync"
	"time"
)

const (
	mdnsPort = 5353
	// mdnsHopLimit is the IP TTL of every mDNS packet (RFC 6762, section 11).
	mdnsHopLimit = 255
	// maxPacket is the largest mDNS message including IP and UDP headers
	// (RFC 6762, section 17). Larger datagrams are dropped.
	maxPacket = 9000

	// goodbyes is how often Close withdraws the records, because multicast
	// delivery is unreliable.
	goodbyes     = 3
	goodbyePause = 125 * time.Millisecond

	// Bounds of the random delay before a multicast answer that contains a
	// record other responders may also own (RFC 6762, section 6).
	minSharedDelay = 20 * time.Millisecond
	maxSharedDelay = 120 * time.Millisecond

	// receiveRetry is the pause after an unexpected receive error.
	receiveRetry = time.Second
)

// Options describes the web service to announce.
type Options struct {
	// Port is the TCP port of the web service.
	Port int
	// Scheme is "https" or "http".
	Scheme string
	// Hostname is the DNS name clients connect to, typically the name in the
	// TLS certificate. It may lie outside ".local"; clients then resolve it
	// through their regular DNS. If empty, the name of this machine under
	// ".local" is announced.
	Hostname string
	// Logger receives problems that occur after Advertise has returned.
	// If nil, they are discarded.
	Logger *slog.Logger
}

// An Advertiser keeps one service visible on the local network until it is
// closed. Its methods are safe for concurrent use.
type Advertiser struct {
	service *service
	conn    *net.UDPConn
	// group is where multicast messages go. A query from another port than
	// the group's is a legacy unicast query.
	group netip.AddrPort
	// link is the subnet whose hosts may receive unicast answers.
	link netip.Prefix
	log  *slog.Logger

	done    chan struct{}
	workers sync.WaitGroup

	mu     sync.Mutex
	closed bool
	// lastMulticast is when each record last went to the group.
	lastMulticast [numRecords]time.Time
}

// Advertise announces the web service on the network that carries multicast
// DNS and answers queries for it in the background.
//
// ctx only bounds the setup; cancelling it later does not stop the
// advertiser. The caller must call Close to withdraw the announcement and
// release the socket:
//
//	advertiser, err := discovery.Advertise(ctx, opts)
//	if err != nil {
//		return err
//	}
//	defer advertiser.Close()
//
// Errors from the operating system, such as a missing network route or a
// refused bind to UDP port 5353, are wrapped.
func Advertise(ctx context.Context, opts Options) (*Advertiser, error) {
	hostname, err := os.Hostname()
	if err != nil {
		return nil, err
	}
	return advertise(ctx, opts, hostname, mdnsHopLimit)
}

// advertise implements Advertise for a machine called hostname. Multicast
// packets leave the machine only if hopLimit is positive.
func advertise(ctx context.Context, opts Options, hostname string, hopLimit int) (*Advertiser, error) {
	addr, err := localAddr(ctx)
	if err != nil {
		return nil, fmt.Errorf("find the IPv4 route for multicast DNS: %w", err)
	}
	link, err := linkPrefix(addr)
	if err != nil {
		return nil, err
	}
	service, err := newService(hostname, opts, addr)
	if err != nil {
		return nil, err
	}
	conn, err := listen(ctx, addr, hopLimit)
	if err != nil {
		return nil, fmt.Errorf("open the multicast DNS socket on %v: %w", addr, err)
	}
	group := netip.AddrPortFrom(netip.AddrFrom4(groupAddr), mdnsPort)
	return start(conn, group, link, service, opts.Logger)
}

// groupAddr is the IPv4 multicast DNS group, 224.0.0.251.
var groupAddr = [4]byte{224, 0, 0, 251}

// start announces service through conn and serves queries until the returned
// Advertiser is closed. It takes ownership of conn.
func start(conn *net.UDPConn, group netip.AddrPort, link netip.Prefix, service *service, logger *slog.Logger) (*Advertiser, error) {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	a := &Advertiser{
		service: service,
		conn:    conn,
		group:   group,
		link:    link,
		log:     logger,
		done:    make(chan struct{}),
	}
	announcement, err := service.broadcast(false)
	if err != nil {
		conn.Close()
		return nil, err
	}
	// The first announcement proves that the network accepts multicast.
	if err := a.multicast(announcement, broadcastRecords); err != nil {
		conn.Close()
		return nil, fmt.Errorf("announce the service: %w", err)
	}
	a.workers.Add(2)
	go a.announce(announcement)
	go a.serve()
	return a, nil
}

// Close withdraws the announcement, stops answering queries and releases the
// socket. It blocks for about a quarter of a second while the goodbye
// messages go out. Calling Close again is a no-op.
func (a *Advertiser) Close() error {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return nil
	}
	// From here on multicast and unicast send nothing, so no late answer
	// can revive the records after the goodbye.
	a.closed = true
	a.mu.Unlock()
	close(a.done)

	err := a.goodbye()
	if closeErr := a.conn.Close(); err == nil {
		err = closeErr
	}
	a.workers.Wait()
	return err
}

func (a *Advertiser) goodbye() error {
	packet, err := a.service.broadcast(true)
	if err != nil {
		return err
	}
	for i := range goodbyes {
		if i > 0 {
			time.Sleep(goodbyePause)
		}
		if _, err := a.conn.WriteToUDPAddrPort(packet, a.group); err != nil {
			return fmt.Errorf("withdraw the service: %w", err)
		}
	}
	return nil
}

// announce repeats the announcement, because multicast delivery is
// unreliable (RFC 6762, section 8.3). start has sent it once already.
func (a *Advertiser) announce(announcement []byte) {
	defer a.workers.Done()
	for _, pause := range []time.Duration{time.Second, 2 * time.Second} {
		if !a.wait(pause) {
			return
		}
		if err := a.multicast(announcement, broadcastRecords); err != nil {
			a.log.Warn("mDNS announcement was not sent", "err", err)
		}
	}
}

// serve answers queries until the socket is closed.
func (a *Advertiser) serve() {
	defer a.workers.Done()
	buf := make([]byte, maxPacket+1)
	for {
		n, from, err := a.conn.ReadFromUDPAddrPort(buf)
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			a.log.Warn("mDNS receive failed", "err", err)
			if !a.wait(receiveRetry) {
				return
			}
			continue
		}
		if n > maxPacket {
			continue
		}
		from = netip.AddrPortFrom(from.Addr().Unmap(), from.Port())
		kind, ok := a.classify(from)
		if !ok {
			continue
		}
		r, ok := a.service.respond(buf[:n], kind, a.sinceMulticast(time.Now()))
		if !ok {
			continue
		}
		if r.unicast {
			err = a.unicast(r.packet, from)
		} else {
			if r.shared && !a.wait(minSharedDelay+rand.N(maxSharedDelay-minSharedDelay)) {
				return
			}
			err = a.multicast(r.packet, r.sent)
		}
		if err != nil {
			a.log.Warn("mDNS answer was not sent", "err", err)
		}
	}
}

// classify reports what kind of querier sent a packet from the given address.
// It reports false for a querier that must not be answered.
func (a *Advertiser) classify(from netip.AddrPort) (querier, bool) {
	onLink := a.link.Contains(from.Addr())
	legacy := from.Port() != a.group.Port()
	switch {
	case legacy && !onLink:
		// RFC 6762, section 11: a unicast answer must not leave the
		// local link.
		return 0, false
	case legacy:
		return legacyResolver, true
	case !onLink:
		return remote, true
	}
	return neighbor, true
}

// multicast sends packet, which carries the records in sent, to the group.
// After Close has begun it sends nothing.
func (a *Advertiser) multicast(packet []byte, sent recordSet) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return nil
	}
	if _, err := a.conn.WriteToUDPAddrPort(packet, a.group); err != nil {
		return err
	}
	now := time.Now()
	for i := range a.lastMulticast {
		if sent.has(i) {
			a.lastMulticast[i] = now
		}
	}
	return nil
}

// unicast sends packet to one querier. After Close has begun it sends
// nothing.
func (a *Advertiser) unicast(packet []byte, to netip.AddrPort) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return nil
	}
	_, err := a.conn.WriteToUDPAddrPort(packet, to)
	return err
}

// sinceMulticast returns how long ago each record last went to the group.
func (a *Advertiser) sinceMulticast(now time.Time) [numRecords]time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	var since [numRecords]time.Duration
	for i, last := range a.lastMulticast {
		since[i] = math.MaxInt64
		if !last.IsZero() {
			since[i] = now.Sub(last)
		}
	}
	return since
}

// wait pauses for d. It reports false if the advertiser was closed meanwhile.
func (a *Advertiser) wait(d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-a.done:
		return false
	case <-timer.C:
		return true
	}
}

// localAddr returns the IPv4 address this machine uses to reach the
// multicast DNS group. No packet is sent.
func localAddr(ctx context.Context) (netip.Addr, error) {
	var d net.Dialer
	group := netip.AddrPortFrom(netip.AddrFrom4(groupAddr), mdnsPort)
	conn, err := d.DialContext(ctx, "udp4", group.String())
	if err != nil {
		return netip.Addr{}, err
	}
	defer conn.Close()
	local, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok {
		return netip.Addr{}, fmt.Errorf("unexpected local address %v", conn.LocalAddr())
	}
	return local.AddrPort().Addr().Unmap(), nil
}

// linkPrefix returns the subnet of the interface that holds addr.
func linkPrefix(addr netip.Addr) (netip.Prefix, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return netip.Prefix{}, err
	}
	for _, candidate := range addrs {
		ipNet, ok := candidate.(*net.IPNet)
		if !ok {
			continue
		}
		ip, ok := netip.AddrFromSlice(ipNet.IP)
		if !ok || ip.Unmap() != addr {
			continue
		}
		ones, _ := ipNet.Mask.Size()
		return netip.PrefixFrom(addr, ones).Masked(), nil
	}
	return netip.Prefix{}, fmt.Errorf("no network interface holds %v", addr)
}
