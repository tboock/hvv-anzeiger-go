//go:build linux || darwin

package discovery

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"golang.org/x/net/dns/dnsmessage"
)

// TestAdvertiseOverMulticast runs the real socket path: UDP port 5353 shared
// with the system's responder, group membership and multicast loopback. All
// packets are sent with an IP TTL of zero and therefore never leave this
// machine.
func TestAdvertiseOverMulticast(t *testing.T) {
	ctx := t.Context()
	local, err := localAddr(ctx)
	if err != nil {
		t.Skipf("no IPv4 route to the multicast DNS group: %v", err)
	}
	if err := probeMulticast(local); err != nil {
		t.Skipf("multicast datagrams do not loop back on this machine: %v", err)
	}
	hostname := fmt.Sprintf("hvv-test-%d", os.Getpid())
	opts := Options{Port: 18080, Scheme: "https"}
	a, err := advertise(ctx, opts, hostname, 0)
	if errors.Is(err, syscall.EADDRINUSE) || errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) {
		t.Skipf("UDP port %d cannot be shared on this machine: %v", mdnsPort, err)
	}
	if err != nil {
		t.Fatalf("advertise(%+v, %q) = %v, want no error", opts, hostname, err)
	}
	t.Cleanup(func() { a.Close() })

	// A socket on another port is a legacy resolver and gets a unicast
	// answer, which no other program on this machine can intercept.
	resolver, err := hostLocalSocket(local)
	if err != nil {
		t.Fatalf("opening the resolver socket: %v", err)
	}
	t.Cleanup(func() { resolver.Close() })
	query := packQuery(t, 4242, []dnsmessage.Question{ask(serviceType, dnsmessage.TypePTR)}, nil)
	group := netip.AddrPortFrom(netip.AddrFrom4(groupAddr), mdnsPort)
	if _, err := resolver.WriteToUDPAddrPort(query, group); err != nil {
		t.Fatalf("sending the query to %v: %v", group, err)
	}

	instance := "HVV-Anzeiger-" + hostname + "." + serviceType
	target := hostname + ".local."
	want := message{
		ID:        4242,
		Response:  true,
		Questions: []string{serviceType + " TypePTR"},
		Answers: []record{
			{Name: serviceType, Type: dnsmessage.TypePTR, TTL: 10, Data: instance},
		},
		Additionals: []record{
			{Name: instance, Type: dnsmessage.TypeSRV, TTL: 10, Data: "0 0 18080 " + target},
			{Name: instance, Type: dnsmessage.TypeTXT, TTL: 10, Data: "api=/api/smart-home|scheme=https|version=1"},
			{Name: target, Type: dnsmessage.TypeA, TTL: 10, Data: local.String()},
		},
	}
	deadline := time.Now().Add(replyTimeout)
	for {
		got, err := receive(resolver, time.Until(deadline))
		if err != nil {
			t.Fatalf("receiving the answer for %s: %v", instance, err)
		}
		// Another backend on this machine may answer the same question.
		if len(got.Answers) == 1 && got.Answers[0].Data != instance {
			continue
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("answer mismatch (-want +got):\n%s", diff)
		}
		break
	}

	if err := a.Close(); err != nil {
		t.Errorf("Close() = %v, want nil", err)
	}
}

// probeMulticast reports whether a datagram sent to the multicast DNS group
// with an IP TTL of zero reaches a listener on this machine.
func probeMulticast(local netip.Addr) error {
	ifi, err := interfaceOf(local)
	if err != nil {
		return err
	}
	listener, err := net.ListenMulticastUDP("udp4", ifi, &net.UDPAddr{IP: net.IP(groupAddr[:])})
	if err != nil {
		return err
	}
	defer listener.Close()
	sender, err := hostLocalSocket(local)
	if err != nil {
		return err
	}
	defer sender.Close()
	to := netip.AddrPortFrom(netip.AddrFrom4(groupAddr), addrPort(listener).Port())
	if _, err := sender.WriteToUDPAddrPort([]byte("probe"), to); err != nil {
		return err
	}
	if err := listener.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		return err
	}
	_, err = listener.Read(make([]byte, 16))
	return err
}

// hostLocalSocket opens a UDP socket whose multicast datagrams leave through
// the interface that holds local but are only delivered on this machine.
func hostLocalSocket(local netip.Addr) (*net.UDPConn, error) {
	conn, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(local, 0)))
	if err != nil {
		return nil, err
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		conn.Close()
		return nil, err
	}
	var optErr error
	err = raw.Control(func(fd uintptr) {
		optErr = syscall.SetsockoptInet4Addr(int(fd), syscall.IPPROTO_IP, syscall.IP_MULTICAST_IF, local.As4())
		if optErr == nil {
			optErr = setInt(fd, syscall.IPPROTO_IP, syscall.IP_MULTICAST_TTL, 0)
		}
	})
	if err = errors.Join(err, optErr); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

func interfaceOf(addr netip.Addr) (*net.Interface, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	for _, ifi := range interfaces {
		addrs, err := ifi.Addrs()
		if err != nil {
			return nil, err
		}
		for _, candidate := range addrs {
			ipNet, ok := candidate.(*net.IPNet)
			if !ok {
				continue
			}
			if ip, ok := netip.AddrFromSlice(ipNet.IP); ok && ip.Unmap() == addr {
				return &ifi, nil
			}
		}
	}
	return nil, fmt.Errorf("no network interface holds %v", addr)
}
