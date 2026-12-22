//go:build unix

package udp

import (
	"errors"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/config"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

const testToken = "00112233445566778899aabbccddeeff"

func loopUDP(t *testing.T) *net.UDPConn {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func freeTCP(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

// oldServer is a server with one player, written down as a keep restart writes it.
func oldServer(t *testing.T) (*net.UDPConn, *net.UDPConn, string) {
	t.Helper()
	l, _, client := keepListener(t)
	if err := l.Pause(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "keep-sessions.json")
	if err := l.Snapshot(time.Now()).Write(file); err != nil {
		t.Fatal(err)
	}
	return rawConn(l.conn), client, file
}

func recv(t *testing.T, c *net.UDPConn) []byte {
	t.Helper()
	b := make([]byte, 2048)
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	n, _, err := c.ReadFromUDP(b)
	if err != nil {
		t.Fatal(err)
	}
	return b[:n]
}

// A player's session goes to the other machine: beaten through the hold, a
// datagram sent during it delivered after, the packet numbers going on past the
// beats, both ways through the old address; and a restart of the moved server
// still reaches the player before it is heard.
func TestAPlayerMovesToAnotherMachineAndHearsOnlyTheOldAddress(t *testing.T) {
	old, client, file := oldServer(t)
	snap, err := PeekSnapshot(file, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	fresh := loopUDP(t)
	move := &MoveConfig{To: fresh.LocalAddr().String(), Listen: freeTCP(t), Token: testToken, Wait: "20s"}
	taken := 0
	go Forward(old, snap, 3, move, func() error { taken++; return nil })

	first, _, ok := serverReport(recv(t, client), 0x2EC7D061)
	if !ok {
		t.Fatal("no beat in the hold")
	}
	client.WriteToUDP([]byte("in the hold"), old.LocalAddr().(*net.UDPAddr))

	link := &LinkConfig{Peer: old.LocalAddr().String(), Claim: move.Listen, Token: testToken}
	here, err := ReadMovedSnapshot(file, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	before := here.Sessions[0].Session.Conn.TxPacket
	if err := ClaimSessions(link, here); err != nil {
		t.Fatal(err)
	}
	if got := here.Sessions[0].Session.Conn.TxPacket - before; got < 4 {
		t.Fatalf("the packet numbers moved %d past the snapshot, 3 inherited beats and one of its own went", got)
	}
	// a claimer that lost the reply asks again and hears the same
	again, _ := askForwarder(link.Claim, claimRequest{Token: testToken, Op: "claim", Written: here.Written})
	if !again.Granted || taken != 1 {
		t.Fatalf("asked again: %+v, taken %d times", again, taken)
	}

	lc, err := NewLinkedConn(fresh, link)
	if err != nil {
		t.Fatal(err)
	}
	lc.Linked([]string{here.Sessions[0].Session.Addr})
	sm := session.NewManager()
	l := NewListener(config.DefaultConfig(), sm, nil, entity.NewWorld())
	l.Adopt(lc)
	if n, _ := l.ResumeKept(here, time.Now()); n != 1 {
		t.Fatalf("%d sessions resumed", n)
	}
	b := make([]byte, 2048)
	lc.SetReadDeadline(time.Now().Add(5 * time.Second))
	n, from, err := lc.ReadFromUDP(b)
	if err != nil || string(b[:n]) != "in the hold" || from.String() != client.LocalAddr().String() {
		t.Fatalf("%q from %v, %v", b[:n], from, err)
	}
	var moved *session.Session
	sm.ForEach(func(s *session.Session) bool { moved = s; return false })
	l.SendTo(beatPacket(moved), moved.RemoteAddr())
	for {
		c := make([]byte, 2048)
		client.SetReadDeadline(time.Now().Add(5 * time.Second))
		n, from, err := client.ReadFromUDP(c)
		if err != nil {
			t.Fatal(err)
		}
		if from.String() != old.LocalAddr().String() {
			t.Fatalf("the player hears %v, not the old address", from)
		}
		num, _, ok := serverReport(c[:n], 0x2EC7D061)
		if ok && num >= before+4 {
			break
		}
		if !ok || num < first {
			t.Fatalf("packet %d after %d", num, first)
		}
	}
	if got := linkedOf(lc, here.Sessions); len(got) != 1 {
		t.Fatalf("a restart of the moved server would know %v as linked", got)
	}

	// a player straight to the new address is answered straight
	direct := loopUDP(t)
	direct.WriteToUDP([]byte("direct"), fresh.LocalAddr().(*net.UDPAddr))
	n, from, err = lc.ReadFromUDP(b)
	if err != nil || string(b[:n]) != "direct" {
		t.Fatalf("%q, %v", b[:n], err)
	}
	lc.WriteToUDP([]byte("back"), from)
	if string(recv(t, direct)) != "back" {
		t.Fatal("the direct player was not answered")
	}
}

// Whatever stops the claim, the sessions stay with the old machine, their file
// still there and their beats counted.
func TestAnUnclaimedMoveLeavesTheSessionsHere(t *testing.T) {
	for _, c := range []struct {
		name, wait, op string
		taken          error
	}{
		{"nobody claims", "300ms", "", nil},
		{"told to give up", "20s", "abort", nil},
		{"the claim cannot be written down", "20s", "claim", errors.New("disk full")},
	} {
		t.Run(c.name, func(t *testing.T) {
			old, _, file := oldServer(t)
			snap, err := PeekSnapshot(file, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			move := &MoveConfig{To: "127.0.0.1:9", Listen: freeTCP(t), Token: testToken, Wait: c.wait}
			done := make(chan error, 1)
			beats := 0
			go func() {
				var err error
				beats, err = Forward(old, snap, 2, move, func() error { return c.taken })
				done <- err
			}()
			if c.op != "" {
				var r claimReply
				for i := 0; i < 50; i++ {
					if r, err = askForwarder(move.Listen, claimRequest{Token: testToken, Op: c.op, Written: snap.Written}); err == nil {
						break
					}
					time.Sleep(20 * time.Millisecond)
				}
				if err != nil || r.Granted {
					t.Fatalf("%+v, %v", r, err)
				}
			}
			select {
			case err = <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("still holding")
			}
			if !NotClaimed(err) || beats < 3 {
				t.Fatalf("%v after %d beats", err, beats)
			}
			if _, err := askForwarder(move.Listen, claimRequest{Token: testToken, Op: "claim", Written: snap.Written}); err == nil {
				t.Fatal("still answering claims after taking the sessions back")
			}
			if s, err := ReadSnapshot(file, time.Now()); err != nil || len(s.Sessions) != 1 {
				t.Fatalf("the snapshot for the next image: %v", err)
			}
		})
	}
}

// A claim with another token or of another snapshot is refused, and the
// rightful one after it granted.
func TestOnlyThisMovesClaimIsGranted(t *testing.T) {
	old, _, file := oldServer(t)
	snap, _ := PeekSnapshot(file, time.Now())
	move := &MoveConfig{To: "127.0.0.1:9", Listen: freeTCP(t), Token: testToken, Wait: "20s"}
	go Forward(old, snap, 0, move, func() error { return nil })
	time.Sleep(100 * time.Millisecond)
	for _, r := range []claimRequest{
		{Token: strings.Repeat("0", 32), Op: "claim", Written: snap.Written},
		{Token: strings.Repeat("0", 32), Op: "abort"},
		{Token: testToken, Op: "claim", Written: snap.Written.Add(-time.Minute)},
	} {
		if got, err := askForwarder(move.Listen, r); err != nil || got.Granted {
			t.Fatalf("%+v: %+v, %v", r, got, err)
		}
	}
	if err := ClaimSessions(&LinkConfig{Claim: move.Listen, Token: testToken}, snap); err != nil {
		t.Fatal(err)
	}
}

// A frame counts only from the peer with the token: a player's datagram that
// looks like one is the player's.
func TestAForgedFrameIsAnOrdinaryDatagram(t *testing.T) {
	srv, peer, player := loopUDP(t), loopUDP(t), loopUDP(t)
	lc, err := NewLinkedConn(srv, &LinkConfig{Peer: peer.LocalAddr().String(), Token: testToken})
	if err != nil {
		t.Fatal(err)
	}
	k, _ := newLink(peer.LocalAddr().String(), testToken)
	f, _ := k.frame(nil, []byte("x"), srv.LocalAddr().(*net.UDPAddr).AddrPort())
	player.WriteToUDP(f, srv.LocalAddr().(*net.UDPAddr))
	b := make([]byte, 2048)
	lc.SetReadDeadline(time.Now().Add(5 * time.Second))
	n, from, err := lc.ReadFromUDP(b)
	if err != nil || n != len(f) || from.String() != player.LocalAddr().String() {
		t.Fatalf("%d bytes from %v, %v", n, from, err)
	}
}

// A login at the old address is passed on whole, headed by the player's address.
func TestATCPPortIsPassedOn(t *testing.T) {
	to, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer to.Close()
	ports, err := listenPorts([]ForwardPort{{Listen: "127.0.0.1:0"}})
	if err != nil {
		t.Fatal(err)
	}
	defer closePorts(ports)
	go forwardTCP(ports[0], ForwardPort{To: to.Addr().String(), Proxy: true})
	c, err := net.Dial("tcp", ports[0].Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.Write([]byte("login"))
	c.(*net.TCPConn).CloseWrite()
	s, err := to.Accept()
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(s)
	s.Write([]byte("reply"))
	s.Close()
	if !strings.HasPrefix(string(got), "PROXY TCP4 127.0.0.1 127.0.0.1 ") || !strings.HasSuffix(string(got), "\r\nlogin") {
		t.Fatalf("%q", got)
	}
	if r, _ := io.ReadAll(c); string(r) != "reply" {
		t.Fatalf("%q", r)
	}
}

// Two servers moving together: neither claims before both are ready.
func TestClaimWaitsForThePair(t *testing.T) {
	d := t.TempDir()
	a := &LinkConfig{Ready: d + "/a", With: d + "/b"}
	b := &LinkConfig{Ready: d + "/b", With: d + "/a"}
	if err := a.AwaitPair(time.Now().Add(60 * time.Millisecond)); err == nil {
		t.Fatal("claimed without the other")
	}
	done := make(chan error, 1)
	go func() { done <- a.AwaitPair(time.Now().Add(5 * time.Second)) }()
	select {
	case err := <-done:
		t.Fatalf("did not wait: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if err := b.AwaitPair(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := (&LinkConfig{}).AwaitPair(time.Time{}); err != nil {
		t.Fatalf("a move alone waits for nothing: %v", err)
	}
}
