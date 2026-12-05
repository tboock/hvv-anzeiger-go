//go:build !(mips || mipsle || mips64 || mips64le)

package discovery

// soReusePort is SO_REUSEPORT. Package syscall does not define it for every
// Linux architecture.
const soReusePort = 0xf
