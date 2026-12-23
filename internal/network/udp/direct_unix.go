//go:build unix

package udp

// The game socket's sends without Go's one-writer lock (poll.FD.writeLock).
// That lock puts every send on a socket one after another, so the sessions'
// packets, built on all cores (tickparallel.go), still went out one at a
// time. The kernel takes concurrent sends on a UDP socket.

import (
	"net"
	"net/netip"
	"syscall"
)

type direct struct {
	rc   syscall.RawConn
	ipv6 bool // an IPv6 socket: an IPv4 address goes to it mapped
}

// directOf is c's direct sender, nil when it has none.
func directOf(c *net.UDPConn) *direct {
	rc, err := c.SyscallConn()
	if err != nil {
		return nil
	}
	var sa syscall.Sockaddr
	var serr error
	if err := rc.Control(func(fd uintptr) { sa, serr = syscall.Getsockname(int(fd)) }); err != nil || serr != nil {
		return nil
	}
	switch sa.(type) {
	case *syscall.SockaddrInet4:
		return &direct{rc: rc}
	case *syscall.SockaddrInet6:
		return &direct{rc: rc, ipv6: true}
	}
	return nil
}

// write sends b to to and reports whether it went. When it did not, the
// ordinary write is to send it: that one waits out a full send buffer and
// says what is wrong. A nil direct sends nothing.
func (d *direct) write(b []byte, to netip.AddrPort) bool {
	if d == nil {
		return false
	}
	var sa syscall.Sockaddr
	switch a := to.Addr(); {
	case d.ipv6 && a.IsValid() && a.Zone() == "":
		sa = &syscall.SockaddrInet6{Port: int(to.Port()), Addr: a.As16()}
	case !d.ipv6 && (a.Is4() || a.Is4In6()):
		sa = &syscall.SockaddrInet4{Port: int(to.Port()), Addr: a.Unmap().As4()}
	default:
		return false
	}
	var serr error
	err := d.rc.Control(func(fd uintptr) { serr = syscall.Sendto(int(fd), b, syscall.MSG_DONTWAIT, sa) })
	return err == nil && serr == nil
}
