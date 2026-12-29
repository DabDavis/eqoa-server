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
	// Also are the forwarders of machines this server was on before that one:
	// moved twice, it still takes the players the first passes on.
	Also []LinkPeer `json:"also,omitempty"`
	// Ready and With are two servers moving together (one reads the other's
	// database): this one makes the file Ready once its world is loaded and
	// claims nothing before the other's, With, is there too.
	Ready string `json:"ready,omitempty"`
	With  string `json:"with,omitempty"`
}

// LinkPeer is one forwarder more, its game socket and its own token.
type LinkPeer struct {
	Peer  string `json:"peer"`
	Token string `json:"token"`
}

// links are c's forwarders, the one that held the sessions first.
func (c *LinkConfig) links() ([]link, error) {
	var ks []link
	for _, p := range append([]LinkPeer{{c.Peer, c.Token}}, c.Also...) {
		k, err := newLink(p.Peer, p.Token)
		if err != nil {
			return nil, fmt.Errorf("peer %q: %w", p.Peer, err)
		}
		ks = append(ks, k)
	}
	return ks, nil
}

// Peers are the machines whose word for a player's address is taken.
func (c *LinkConfig) Peers() []netip.Addr {
	ks, _ := c.links() // read whole by ReadLinkConfig
	var as []netip.Addr
	for _, k := range ks {
		as = append(as, k.peer.Addr())
	}
	return as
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
	if _, err := c.links(); err != nil {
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

// LinkedConn is a game socket that also serves the players of its links.
type LinkedConn struct {
	*net.UDPConn
	links []link

	mu  sync.RWMutex
	via map[netip.AddrPort]int // players last heard through a link: which of links

	direct *direct // direct_unix.go
}

// straight is no link: a player at this machine's own address.
const straight = -1

// NewLinkedConn serves c's own players and cfg's links.
func NewLinkedConn(c *net.UDPConn, cfg *LinkConfig) (*LinkedConn, error) {
	ks, err := cfg.links()
	if err != nil {
		return nil, err
	}
	return &LinkedConn{UDPConn: c, links: ks, via: map[netip.AddrPort]int{}, direct: directOf(c)}, nil
}

// ReadFromUDP is the next datagram and the player it is from, however it came.
func (c *LinkedConn) ReadFromUDP(b []byte) (int, *net.UDPAddr, error) {
	var buf [MaxReceiveSize + linkHeader]byte
	n, from, err := c.UDPConn.ReadFromUDPAddrPort(buf[:])
	if err != nil {
		return 0, nil, err
	}
	data, player, by := buf[:n], plainAddr(from), straight
	for i, k := range c.links {
		if p, inner, ok := k.open(data, from); ok {
			data, player, by = inner, p, i
			break
		}
	}
	c.heard(player, by)
	return copy(b, data), net.UDPAddrFromAddrPort(player), nil
}

// heard notes the way player's last datagram came: a link, or straight.
func (c *LinkedConn) heard(player netip.AddrPort, by int) {
	if c.way(player) == by {
		return
	}
	c.mu.Lock()
	if by == straight {
		delete(c.via, player)
	} else {
		c.via[player] = by
	}
	c.mu.Unlock()
}

// way is the link player was last heard through, or straight.
func (c *LinkedConn) way(player netip.AddrPort) int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if i, ok := c.via[player]; ok {
		return i
	}
	return straight
}

// WriteToUDP sends b to a player by the way it was last heard.
func (c *LinkedConn) WriteToUDP(b []byte, addr *net.UDPAddr) (int, error) {
	player := plainAddr(addr.AddrPort())
	by := c.way(player)
	if by == straight {
		if c.direct.write(b, addr.AddrPort()) {
			return len(b), nil
		}
		return c.UDPConn.WriteToUDP(b, addr)
	}
	k := c.links[by]
	f, _ := k.frame(make([]byte, 0, linkHeader+len(b)), b, player)
	if c.direct.write(f, k.peer) {
		return len(b), nil
	}
	if _, err := c.UDPConn.WriteToUDPAddrPort(f, k.peer); err != nil {
		return 0, err
	}
	return len(b), nil
}

// Linked marks addrs as heard through a link: a moved or restarted server
// sends to its players before they are heard again. by names each one's
// forwarder; without one, or with one no link here has, it is the first.
func (c *LinkedConn) Linked(addrs, by []string) {
	for n, s := range addrs {
		a, err := netip.ParseAddrPort(s)
		if err != nil {
			continue
		}
		way := 0
		for i, k := range c.links {
			if n < len(by) && by[n] == k.peer.String() {
				way = i
			}
		}
		c.heard(plainAddr(a), way)
	}
}

// linkedOf is those of the snapshot's sessions c serves through a link, and
// each one's forwarder.
func linkedOf(c gameConn, sessions []KeptSession) (addrs, by []string) {
	lc, ok := c.(*LinkedConn)
	if !ok {
		return nil, nil
	}
	for _, s := range sessions {
		if a, err := netip.ParseAddrPort(s.Session.Addr); err == nil {
			if i := lc.way(plainAddr(a)); i != straight {
				addrs = append(addrs, s.Session.Addr)
				by = append(by, lc.links[i].peer.String())
			}
		}
	}
	return addrs, by
}

// carries reports whether a is one of c's forwarders: what comes from it over
// TCP already names its player (forwardTCP).
func carries(c gameConn, a netip.Addr) bool {
	lc, ok := c.(*LinkedConn)
	if !ok {
		return false
	}
	for _, k := range lc.links {
		if k.peer.Addr() == a.Unmap() {
			return true
		}
	}
	return false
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
