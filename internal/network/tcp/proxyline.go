package tcp

// proxyline.go — a player who signs in at the address this server moved from
// (udp/forward.go) arrives as the old machine's connection, headed by a PROXY
// line (the PROXY protocol, version 1) naming the player's own address: the
// login ticket is matched to the game's address, and failed logins are counted
// by it. Only the old machine's address is believed.

import (
	"fmt"
	"net"
	"net/netip"
	"strings"
	"time"
)

// ForwardPeer is the old machine's address on the private network; the zero
// value (no move) leaves every listener as it is. Set before the listeners start.
var ForwardPeer netip.Addr

// withForwarded is ln, its connections from ForwardPeer given their player's address.
func withForwarded(ln net.Listener) net.Listener {
	if !ForwardPeer.IsValid() {
		return ln
	}
	return &proxyListener{ln, ForwardPeer.Unmap()}
}

type proxyListener struct {
	net.Listener
	peer netip.Addr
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
		if !ok || a.AddrPort().Addr().Unmap() != l.peer {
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
