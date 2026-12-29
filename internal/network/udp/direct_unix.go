//go:build unix

package udp

// The game socket's sends without Go's one-writer lock (poll.FD.writeLock).
// That lock puts every send on a socket one after another, so the sessions'
// packets, built on all cores (tickparallel.go), still went out one at a
// time. The kernel takes concurrent sends on a UDP socket.

import (
	"net"
	"net/netip"
	"sync"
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
	s := directSends.Get().(*directSend)
	defer s.done()
	switch a := to.Addr(); {
	case d.ipv6 && a.IsValid() && a.Zone() == "":
		s.v6 = syscall.SockaddrInet6{Port: int(to.Port()), Addr: a.As16()}
		s.to = &s.v6
	case !d.ipv6 && (a.Is4() || a.Is4In6()):
		s.v4 = syscall.SockaddrInet4{Port: int(to.Port()), Addr: a.Unmap().As4()}
		s.to = &s.v4
	default:
		return false
	}
	s.b = b
	err := d.rc.Control(s.send)
	return err == nil && s.err == nil
}

// directSend is one send's address and answer, kept for the next: every packet
// made its own (2026-12-27: 23 GB in three hours).
type directSend struct {
	b    []byte
	v4   syscall.SockaddrInet4
	v6   syscall.SockaddrInet6
	to   syscall.Sockaddr // one of the two
	err  error
	send func(fd uintptr) // sendTo, bound once
}

var directSends = sync.Pool{New: func() any {
	s := &directSend{}
	s.send = s.sendTo
	return s
}}

func (s *directSend) sendTo(fd uintptr) {
	s.err = syscall.Sendto(int(fd), s.b, syscall.MSG_DONTWAIT, s.to)
}

// done gives s back, holding on to nothing of the send's.
func (s *directSend) done() {
	s.b, s.to, s.err = nil, nil, nil
	directSends.Put(s)
}

// roomOf is what the system set aside for c, in and out (Linux says twice what
// it was asked for: its own bookkeeping counts in it).
func roomOf(c *net.UDPConn) (in, out int, ok bool) {
	rc, err := c.SyscallConn()
	if err != nil {
		return 0, 0, false
	}
	var ein, eout error
	err = rc.Control(func(fd uintptr) {
		in, ein = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF)
		out, eout = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_SNDBUF)
	})
	return in, out, err == nil && ein == nil && eout == nil
}
