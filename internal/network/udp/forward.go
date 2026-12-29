package udp

// forward.go — the old machine's end of a move that keeps the players in the
// world (claude-notes/keep-move-20261221.md; the owner, 2026-12-21: "is there
// a way to move without disconnecting").
//
// The move is a restart that keeps the sessions (keep.go) whose next image is
// on another machine. With keep.move beside the database, the process SIGUSR2
// execs into does not load the world: it holds the game's socket and beats the
// written sessions, while the database and the snapshot are copied to the new
// machine and the server there loads. That server, loaded, claims the sessions
// (ClaimSessions): from then on this process only passes datagrams and TCP
// connections between the players, who go on talking to the old address, and
// the new machine (link.go).
//
// With no claim in time, or told to give up, it execs into the game server
// again without keep.move: an ordinary keep restart, everyone back here. The
// grant is given once and never after giving up, so the two machines never
// both hold the sessions.

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eqoa/server/internal/session"
)

// MoveConfig is keep.move beside the database.
type MoveConfig struct {
	To     string        `json:"to"`     // the new machine's game socket, over the private network
	Listen string        `json:"listen"` // where it claims the sessions, on that network
	Token  string        `json:"token"`
	Wait   string        `json:"wait"` // how long for a claim ("40s")
	TCP    []ForwardPort `json:"tcp"`
}

// ForwardPort is a TCP port passed on. Proxy heads each connection with a
// PROXY line naming the player's address (tcp/proxyline.go).
type ForwardPort struct {
	Listen string `json:"listen"`
	To     string `json:"to"`
	Proxy  bool   `json:"proxy"`
}

// ReadMoveConfig is the move at path; nil with no file.
func ReadMoveConfig(path string) (*MoveConfig, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var c MoveConfig
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if _, err := newLink(c.To, c.Token); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if _, err := time.ParseDuration(c.Wait); err != nil {
		return nil, fmt.Errorf("%s: wait: %w", path, err)
	}
	return &c, nil
}

// claimRequest and claimReply are one JSON line each way on the claim port.
type claimRequest struct {
	Token   string    `json:"token"`
	Op      string    `json:"op"` // "claim" or "abort"
	Written time.Time `json:"written"`
}

type claimReply struct {
	Granted bool   `json:"granted"`
	Beats   int    `json:"beats"`
	Why     string `json:"why,omitempty"`
}

// errNotClaimed is Forward's end with the sessions still this machine's.
var errNotClaimed = errors.New("the sessions were not claimed")

// NotClaimed reports whether err leaves the sessions to this machine.
func NotClaimed(err error) bool { return errors.Is(err, errNotClaimed) }

// Forward holds the snapshot's sessions on conn until the new machine claims
// them, then passes traffic on until the process ends. It returns only with
// the sessions unclaimed: the beats sent so far, for the image that takes them
// back, and why (NotClaimed).
//
// taken runs before the grant is given and must make it lasting (a forwarder
// started again only forwards); its error leaves the sessions here.
//
// conn is a LinkedConn on a machine the server had itself been moved to: the
// players an older machine passes on are still reached through that one.
func Forward(conn gameConn, snap *Snapshot, beats int, cfg *MoveConfig, taken func() error) (int, error) {
	k, err := newLink(cfg.To, cfg.Token)
	if err != nil {
		return beats, fmt.Errorf("%w: %v", errNotClaimed, err)
	}
	wait, err := time.ParseDuration(cfg.Wait)
	if err != nil {
		return beats, fmt.Errorf("%w: %v", errNotClaimed, err)
	}
	// every port open before the wait: one that cannot be is found while the
	// sessions can still go back
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return beats, fmt.Errorf("%w: %v", errNotClaimed, err)
	}
	defer ln.Close()
	ports, err := listenPorts(cfg.TCP)
	if err != nil {
		return beats, fmt.Errorf("%w: %v", errNotClaimed, err)
	}

	snap.Beaten(beats)
	copies := snapshotSessions(snap)
	for _, s := range copies {
		if data := beatPacket(s); data != nil {
			conn.WriteToUDP(data, s.RemoteAddr())
		}
	}
	beats++
	// No input is read before the claim: it is in no snapshot, so it is not
	// acknowledged here and waits in the socket.
	beat := startKeepBeat(conn, copies)
	log.Printf("Forward: holding %d sessions for %s, up to %v from the snapshot", len(snap.Sessions), cfg.To, wait)

	left := time.Until(snap.Written.Add(wait))
	granted, why := awaitClaim(ln, cfg.Token, snap.Written, left, func() (int, error) {
		if err := taken(); err != nil {
			return 0, err
		}
		beats += beat.Stop()
		return beats, nil
	})
	if !granted {
		beats += beat.Stop()
		closePorts(ports)
		return beats, fmt.Errorf("%w: %s", errNotClaimed, why)
	}
	log.Printf("Forward: claimed %v after the snapshot; passing traffic on to %s", time.Since(snap.Written).Round(time.Millisecond), cfg.To)
	for i, p := range ports {
		go forwardTCP(p, cfg.TCP[i], conn)
	}
	if c := rawConn(conn); c != nil {
		c.SetReadBuffer(ReadBufferSize)
	}
	// the grant again to a claimer whose reply was lost, for as long as it asks
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			answerClaim(c, cfg.Token, snap.Written, func(string) claimReply { return claimReply{Granted: true, Beats: beats} })
		}
	}()
	forwardUDP(conn, k)
	return beats, errors.New("the game socket closed")
}

// ForwardOnly passes traffic on for a move already made: what the old
// machine's server is after a crash or a reboot. It returns only an error.
func ForwardOnly(conn gameConn, cfg *MoveConfig) error {
	k, err := newLink(cfg.To, cfg.Token)
	if err != nil {
		return err
	}
	ports, err := listenPorts(cfg.TCP)
	if err != nil {
		return err
	}
	for i, p := range ports {
		go forwardTCP(p, cfg.TCP[i], conn)
	}
	log.Printf("Forward: this server has moved: passing its traffic on to %s", cfg.To)
	forwardUDP(conn, k)
	return errors.New("the game socket closed")
}

// listenPorts opens every port, or none.
func listenPorts(tcp []ForwardPort) ([]net.Listener, error) {
	var ports []net.Listener
	for _, p := range tcp {
		ln, err := net.Listen("tcp", p.Listen)
		if err != nil {
			closePorts(ports)
			return nil, err
		}
		ports = append(ports, ln)
	}
	return ports, nil
}

func closePorts(ports []net.Listener) {
	for _, p := range ports {
		p.Close()
	}
}

// awaitClaim answers the claim port until the sessions are claimed, given up,
// or left runs out. grant is called once, as they are claimed.
func awaitClaim(ln net.Listener, token string, written time.Time, left time.Duration, grant func() (int, error)) (bool, string) {
	deadline := time.Now().Add(left)
	for {
		ln.(*net.TCPListener).SetDeadline(deadline)
		c, err := ln.Accept()
		if err != nil {
			return false, "no claim in time"
		}
		granted, aborted := false, false
		answerClaim(c, token, written, func(op string) claimReply {
			if op == "abort" {
				aborted = true
				return claimReply{Why: "given up"}
			}
			n, err := grant()
			if err != nil {
				aborted = true
				return claimReply{Why: err.Error()}
			}
			granted = true
			return claimReply{Granted: true, Beats: n}
		})
		if granted {
			return true, ""
		}
		if aborted {
			return false, "given up"
		}
	}
}

// answerClaim reads one request off c and answers it; reply runs only for one
// with the token and this snapshot.
func answerClaim(c net.Conn, token string, written time.Time, reply func(op string) claimReply) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	var req claimRequest
	if json.NewDecoder(io.LimitReader(c, 4096)).Decode(&req) != nil {
		return
	}
	var r claimReply
	switch {
	case req.Token != token:
		r.Why = "wrong token"
	case req.Op != "claim" && req.Op != "abort":
		r.Why = "unknown request"
	case req.Op == "claim" && !req.Written.Equal(written):
		r.Why = "another snapshot"
	default:
		r = reply(req.Op)
	}
	json.NewEncoder(c).Encode(r)
}

// askForwarder sends one request to a forwarder's claim port.
func askForwarder(addr string, req claimRequest) (claimReply, error) {
	var r claimReply
	c, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		return r, err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	if err := json.NewEncoder(c).Encode(req); err != nil {
		return r, err
	}
	return r, json.NewDecoder(bufio.NewReader(c)).Decode(&r)
}

// ClaimSessions takes snap's sessions from the old machine's forwarder and
// numbers them past its beats. An error leaves them the old machine's: this
// process must not serve them.
func ClaimSessions(cfg *LinkConfig, snap *Snapshot) error {
	if err := cfg.AwaitPair(snap.Written.Add(pairWait)); err != nil {
		return err
	}
	var last error
	for i := 0; i < 5; i++ {
		r, err := askForwarder(cfg.Claim, claimRequest{Token: cfg.Token, Op: "claim", Written: snap.Written})
		if err == nil {
			if !r.Granted {
				return fmt.Errorf("refused: %s", r.Why)
			}
			snap.Beaten(r.Beats)
			return nil
		}
		last = err // asked again: a grant whose reply was lost is given again
		time.Sleep(300 * time.Millisecond)
	}
	return last
}

// forwardUDP passes datagrams both ways until the socket closes.
func forwardUDP(conn gameConn, k link) {
	conn.SetReadDeadline(time.Time{})
	buf := make([]byte, MaxReceiveSize+linkHeader)
	out := make([]byte, 0, MaxReceiveSize+2*linkHeader)
	peer := net.UDPAddrFromAddrPort(k.peer)
	var in, back atomic.Uint64
	go func() {
		for range time.Tick(10 * time.Minute) {
			log.Printf("Forward: %d datagrams from players and %d to them so far", in.Load(), back.Load())
		}
	}()
	for {
		n, addr, err := conn.ReadFromUDP(buf)
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			continue
		}
		from := addr.AddrPort()
		if plainAddr(from) == k.peer {
			if player, data, ok := k.open(buf[:n], from); ok {
				back.Add(1)
				conn.WriteToUDP(data, net.UDPAddrFromAddrPort(player))
			}
			continue
		}
		if f, ok := k.frame(out[:0], buf[:n], from); ok {
			in.Add(1)
			conn.WriteToUDP(f, peer)
		}
	}
}

// forwardTCP passes ln's connections on to p.To. One an older machine's
// forwarder passed on to here (conn's link) has its player's PROXY line already.
func forwardTCP(ln net.Listener, p ForwardPort, conn gameConn) {
	for {
		c, err := ln.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		go func() {
			defer c.Close()
			to, err := net.DialTimeout("tcp", p.To, 10*time.Second)
			if err != nil {
				log.Printf("Forward: %s: %v", p.To, err)
				return
			}
			defer to.Close()
			if a := c.RemoteAddr().(*net.TCPAddr).AddrPort().Addr(); p.Proxy && !carries(conn, a) {
				from := plainAddr(c.RemoteAddr().(*net.TCPAddr).AddrPort())
				at := plainAddr(c.LocalAddr().(*net.TCPAddr).AddrPort())
				if !from.Addr().Is4() || !at.Addr().Is4() {
					return
				}
				fmt.Fprintf(to, "PROXY TCP4 %s %s %d %d\r\n", from.Addr(), at.Addr(), from.Port(), at.Port())
			}
			var wg sync.WaitGroup
			wg.Add(2)
			pass := func(dst, src net.Conn) {
				defer wg.Done()
				io.Copy(dst, src)
				if t, ok := dst.(*net.TCPConn); ok {
					t.CloseWrite()
				}
			}
			go pass(to, c)
			go pass(c, to)
			wg.Wait()
		}()
	}
}

// snapshotSessions are sessions made from snap alone, in a manager of their
// own, to beat before the real ones exist.
func snapshotSessions(snap *Snapshot) []*session.Session {
	m := session.NewManager()
	var copies []*session.Session
	for _, ks := range snap.Sessions {
		s, err := m.Resume(ks.Session)
		if err != nil {
			continue // ResumeKept says why
		}
		copies = append(copies, s)
	}
	return copies
}
