//go:build !linux && !darwin

package discovery

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"runtime"
)

// listen reports that multicast DNS is not implemented for this platform.
func listen(context.Context, netip.Addr, int) (*net.UDPConn, error) {
	return nil, fmt.Errorf("%w on %s", errors.ErrUnsupported, runtime.GOOS)
}
