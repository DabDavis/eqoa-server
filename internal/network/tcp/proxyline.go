package tcp

// proxyline.go — a player who signs in at the address this server moved from
// (udp/forward.go) arrives as the old machine's connection, headed by a PROXY
// line (the PROXY protocol, version 1) naming the player's own address: the
// login ticket is matched to the game's address, and failed logins are counted
// by it. Only the old machines' addresses are believed.

import (
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"
)

// ForwardPeers are the old machines' addresses on the private networks; none
// (no move) leaves every listener as it is. Set before the listeners start.
var ForwardPeers []netip.Addr

// withForwarded is ln, its connections from ForwardPeers given their player's address.
func withForwarded(ln net.Listener) net.Listener {
	if len(ForwardPeers) == 0 {
		return ln
	}
	return &proxyListener{ln, ForwardPeers}
}

type proxyListener struct {
	net.Listener
	peers []netip.Addr
}

type proxiedConn struct {
	net.Conn
	player net.Addr
}

func (c *proxiedConn) RemoteAddr() net.Addr { return c.player }

func (l *proxyListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		a, ok := c.RemoteAddr().(*net.TCPAddr)
		if !ok || !slices.Contains(l.peers, a.AddrPort().Addr().Unmap()) {
			return c, nil
		}
		player, err := readProxyLine(c)
		if err != nil {
			c.Close()
			continue
		}
		return &proxiedConn{c, player}, nil
	}
}

// readProxyLine reads c's first line a byte at a time (what follows is the
// player's) and is the address it names.
func readProxyLine(c net.Conn) (net.Addr, error) {
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	defer c.SetReadDeadline(time.Time{})
	var line []byte
	var b [1]byte
	for len(line) < 107 { // the protocol's longest line
		if _, err := c.Read(b[:]); err != nil {
			return nil, err
		}
		line = append(line, b[0])
		if b[0] == '\n' {
			break
		}
	}
	f := strings.Fields(string(line))
	if len(f) != 6 || f[0] != "PROXY" || f[1] != "TCP4" {
		return nil, fmt.Errorf("no PROXY line")
	}
	p, err := netip.ParseAddrPort(f[2] + ":" + f[4])
	if err != nil {
		return nil, err
	}
	return net.TCPAddrFromAddrPort(p), nil
}
