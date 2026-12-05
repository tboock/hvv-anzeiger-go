//go:build linux && (mips || mipsle || mips64 || mips64le)

package discovery

// soReusePort is SO_REUSEPORT, which has its own value on MIPS.
const soReusePort = 0x200
