package udp

// link.go — a game server reached through another machine's old address
// (claude-notes/keep-move-20261221.md): the machine a server moved from goes
// on holding the socket its players talk to (forward.go) and passes each
// datagram over a private network to the server's new machine, in a frame
// naming the player's address. A LinkedConn is the new machine's game socket:
// it reads those frames as datagrams from the player and sends what goes to a
// player last heard through the link back the same way. Players who come
// straight to the new address are untouched.

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"sync"
	"time"
)

// gameConn is the game's socket: a *net.UDPConn, or a LinkedConn.
type gameConn interface {
	ReadFromUDP(b []byte) (int, *net.UDPAddr, error)
	WriteToUDP(b []byte, addr *net.UDPAddr) (int, error)
	SetReadDeadline(t time.Time) error
	LocalAddr() net.Addr
	Close() error
}

// GameConn is gameConn for the callers that hand a socket over.
type GameConn = gameConn

const (
	linkTokenSize = 16
	// linkHeader is a frame's head: the token, then the player's IPv4
	// address and port.
	linkHeader = linkTokenSize + 6
)

// LinkConfig is keep.link beside the database: where the old machine's
// forwarder sends from, where it grants the sessions, and the shared token.
type LinkConfig struct {
	Peer  string `json:"peer"`  // the forwarder's game socket, as this machine sees it
	Claim string `json:"claim"` // its claim port
	Token string `json:"token"` // 32 hex digits
	// Ready and With are two servers moving together (one reads the other's
	// database): this one makes the file Ready once its world is loaded and
	// claims nothing before the other's, With, is there too.
	Ready string `json:"ready,omitempty"`
	With  string `json:"with,omitempty"`
}

// pairWait is how long after the snapshot a loaded server waits for the one
// moving with it: longer than a forwarder holds the sessions.
const pairWait = 50 * time.Second

// AwaitPair says this server is ready to claim and waits until the one moving
// with it is, or errs at the deadline. Nothing to wait for with no With.
func (c *LinkConfig) AwaitPair(deadline time.Time) error {
	if c.Ready != "" {
		if err := os.WriteFile(c.Ready, nil, 0o600); err != nil {
			return err
		}
	}
	if c.With == "" {
		return nil
	}
	for {
		if _, err := os.Stat(c.With); err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the server moving with this one is not ready: no %s", c.With)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// ReadLinkConfig is the link at path; nil with no file.
func ReadLinkConfig(path string) (*LinkConfig, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var c LinkConfig
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if _, err := netip.ParseAddrPort(c.Peer); err != nil {
		return nil, fmt.Errorf("%s: peer: %w", path, err)
	}
	if _, err := parseLinkToken(c.Token); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &c, nil
}

func parseLinkToken(s string) (t [linkTokenSize]byte, err error) {
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != linkTokenSize {
		return t, fmt.Errorf("a link's token is %d hex digits", 2*linkTokenSize)
	}
	copy(t[:], b)
	return t, nil
}

// link is one end's framing: whose frames count, and their token.
type link struct {
	peer  netip.AddrPort
	token [linkTokenSize]byte
}

func newLink(peer, token string) (link, error) {
	p, err := netip.ParseAddrPort(peer)
	if err != nil {
		return link{}, err
	}
	t, err := parseLinkToken(token)
	return link{peer: plainAddr(p), token: t}, err
}

func plainAddr(a netip.AddrPort) netip.AddrPort {
	return netip.AddrPortFrom(a.Addr().Unmap(), a.Port())
}

// frame appends data for (or from) player to b; false for an address that is
// not IPv4, which the old machine never served.
func (k link) frame(b, data []byte, player netip.AddrPort) ([]byte, bool) {
	player = plainAddr(player)
	if !player.Addr().Is4() {
		return b, false
	}
	b = append(b, k.token[:]...)
	ip := player.Addr().As4()
	b = append(b, ip[:]...)
	b = binary.BigEndian.AppendUint16(b, player.Port())
	return append(b, data...), true
}

// open is the player and the datagram in a frame; false for what is not a
// frame of this link.
func (k link) open(b []byte, from netip.AddrPort) (netip.AddrPort, []byte, bool) {
	if plainAddr(from) != k.peer || len(b) < linkHeader || [linkTokenSize]byte(b[:linkTokenSize]) != k.token {
		return netip.AddrPort{}, nil, false
	}
	ip := netip.AddrFrom4([4]byte(b[linkTokenSize : linkTokenSize+4]))
	return netip.AddrPortFrom(ip, binary.BigEndian.Uint16(b[linkTokenSize+4:])), b[linkHeader:], true
}

// LinkedConn is a game socket that also serves the players of a link.
type LinkedConn struct {
	*net.UDPConn
	link link

	mu  sync.RWMutex
	via map[netip.AddrPort]struct{} // players last heard through the link

	direct *direct // direct_unix.go
}

// NewLinkedConn serves c's own players and cfg's link.
func NewLinkedConn(c *net.UDPConn, cfg *LinkConfig) (*LinkedConn, error) {
	k, err := newLink(cfg.Peer, cfg.Token)
	if err != nil {
		return nil, err
	}
	return &LinkedConn{UDPConn: c, link: k, via: map[netip.AddrPort]struct{}{}, direct: directOf(c)}, nil
}

// ReadFromUDP is the next datagram and the player it is from, however it came.
func (c *LinkedConn) ReadFromUDP(b []byte) (int, *net.UDPAddr, error) {
	var buf [MaxReceiveSize + linkHeader]byte
	n, from, err := c.UDPConn.ReadFromUDPAddrPort(buf[:])
	if err != nil {
		return 0, nil, err
	}
	data := buf[:n]
	player, inner, linked := c.link.open(data, from)
	if linked {
		data = inner
	} else {
		player = plainAddr(from)
	}
	c.heard(player, linked)
	return copy(b, data), net.UDPAddrFromAddrPort(player), nil
}

// heard notes the way player's last datagram came.
func (c *LinkedConn) heard(player netip.AddrPort, linked bool) {
	c.mu.RLock()
	_, was := c.via[player]
	c.mu.RUnlock()
	if was == linked {
		return
	}
	c.mu.Lock()
	if linked {
		c.via[player] = struct{}{}
	} else {
		delete(c.via, player)
	}
	c.mu.Unlock()
}

// WriteToUDP sends b to a player by the way it was last heard.
func (c *LinkedConn) WriteToUDP(b []byte, addr *net.UDPAddr) (int, error) {
	player := plainAddr(addr.AddrPort())
	c.mu.RLock()
	_, linked := c.via[player]
	c.mu.RUnlock()
	if !linked {
		if c.direct.write(b, addr.AddrPort()) {
			return len(b), nil
		}
		return c.UDPConn.WriteToUDP(b, addr)
	}
	f, _ := c.link.frame(make([]byte, 0, linkHeader+len(b)), b, player)
	if c.direct.write(f, c.link.peer) {
		return len(b), nil
	}
	if _, err := c.UDPConn.WriteToUDPAddrPort(f, c.link.peer); err != nil {
		return 0, err
	}
	return len(b), nil
}

// Linked marks addrs as heard through the link: a moved or restarted server
// sends to its players before they are heard again.
func (c *LinkedConn) Linked(addrs []string) {
	for _, s := range addrs {
		if a, err := netip.ParseAddrPort(s); err == nil {
			c.heard(plainAddr(a), true)
		}
	}
}

// linkedOf is those of the snapshot's sessions c serves through a link.
func linkedOf(c gameConn, sessions []KeptSession) []string {
	lc, ok := c.(*LinkedConn)
	if !ok {
		return nil
	}
	lc.mu.RLock()
	defer lc.mu.RUnlock()
	var out []string
	for _, s := range sessions {
		if a, err := netip.ParseAddrPort(s.Session.Addr); err == nil {
			if _, ok := lc.via[plainAddr(a)]; ok {
				out = append(out, s.Session.Addr)
			}
		}
	}
	return out
}

// rawConn is the kernel's socket under c, nil for none.
func rawConn(c gameConn) *net.UDPConn {
	switch c := c.(type) {
	case *net.UDPConn:
		return c
	case *LinkedConn:
		return c.UDPConn
	}
	return nil
}
