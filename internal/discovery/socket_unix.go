//go:build linux || darwin

package discovery

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strconv"
	"syscall"
)

// listen opens the UDP socket for multicast DNS on the interface that holds
// local. Multicast packets are sent with the IP TTL hopLimit.
//
// The port is shared with the system's own responder (Avahi,
// systemd-resolved, mDNSResponder), so the socket has to allow address reuse
// before it is bound.
func listen(ctx context.Context, local netip.Addr, hopLimit int) (*net.UDPConn, error) {
	lc := net.ListenConfig{Control: shareAddress}
	pc, err := lc.ListenPacket(ctx, "udp4", ":"+strconv.Itoa(mdnsPort))
	if err != nil {
		return nil, err
	}
	conn, ok := pc.(*net.UDPConn)
	if !ok {
		pc.Close()
		return nil, fmt.Errorf("unexpected connection type %T", pc)
	}
	if err := joinGroup(conn, local, hopLimit); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

// shareAddress lets several sockets bind the same UDP port.
func shareAddress(_, _ string, c syscall.RawConn) error {
	var optErr error
	err := c.Control(func(fd uintptr) {
		optErr = setInt(fd, syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1)
		if optErr == nil {
			optErr = setInt(fd, syscall.SOL_SOCKET, soReusePort, 1)
		}
	})
	if err != nil {
		return err
	}
	return optErr
}

// joinGroup subscribes conn to the multicast DNS group on the interface that
// holds local and routes outgoing multicast packets through it.
func joinGroup(conn *net.UDPConn, local netip.Addr, hopLimit int) error {
	raw, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	var optErr error
	err = raw.Control(func(fd uintptr) {
		membership := &syscall.IPMreq{Multiaddr: groupAddr, Interface: local.As4()}
		optErr = os.NewSyscallError("setsockopt",
			syscall.SetsockoptIPMreq(int(fd), syscall.IPPROTO_IP, syscall.IP_ADD_MEMBERSHIP, membership))
		if optErr != nil {
			return
		}
		optErr = os.NewSyscallError("setsockopt",
			syscall.SetsockoptInet4Addr(int(fd), syscall.IPPROTO_IP, syscall.IP_MULTICAST_IF, local.As4()))
		if optErr != nil {
			return
		}
		for _, opt := range []struct{ name, value int }{
			{syscall.IP_MULTICAST_TTL, hopLimit},
			// Responders on the same machine must hear each other.
			{syscall.IP_MULTICAST_LOOP, 1},
			{syscall.IP_TTL, mdnsHopLimit},
		} {
			if optErr = setInt(fd, syscall.IPPROTO_IP, opt.name, opt.value); optErr != nil {
				return
			}
		}
	})
	if err != nil {
		return err
	}
	return optErr
}

func setInt(fd uintptr, level, name, value int) error {
	return os.NewSyscallError("setsockopt", syscall.SetsockoptInt(int(fd), level, name, value))
}
