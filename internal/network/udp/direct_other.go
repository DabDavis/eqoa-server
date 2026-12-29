//go:build !unix

package udp

import (
	"net"
	"net/netip"
)

// direct is direct_unix.go's: elsewhere every send is the ordinary write.
type direct struct{}

func directOf(*net.UDPConn) *direct { return nil }

func (*direct) write([]byte, netip.AddrPort) bool { return false }

// roomOf is direct_unix.go's: elsewhere the size is not asked.
func roomOf(*net.UDPConn) (in, out int, ok bool) { return 0, 0, false }
