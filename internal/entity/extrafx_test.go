package entity

import (
	"net"
	"testing"
	"time"

	"github.com/eqoa/server/internal/session"
)

// An extra visual (a trigger's PC-only visual step) goes to each session that
// sees its player and plays more than the game's 24 at once, from the player
// onto itself as each knows it, and never to one that never answered (a PS2)
// or plays 24; each viewer's room past the game's (n - 24 a second) bounds
// how many it is sent. The control: an ordinary visual reaches all three.
func TestPlayExtraVisualOn(t *testing.T) {
	const fx uint32 = 0x1DAEB5B6
	c := newCaster(t)
	c.sess.SetSpellFX(64) // the caster's own client: a PC at the default
	watcher := func(ip byte, id uint32) *session.Session {
		s := c.w.SessionManager.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, ip), Port: 7000 + int(ip)}, id, id, 1, 2, true)
		s.SetCharacterInWorld(true)
		vs := GetOrCreateVisibility(s)
		vs.ChannelEntity[0] = c.p.ServerID
		vs.ChannelObjectID[0] = 0x2000 + uint32(ip)
		return s
	}
	ps2 := watcher(20, 20)  // never answered
	at24 := watcher(21, 21) // a PC at the game's 24
	pc := watcher(22, 22)   // a PC at 26: two a second past the game's
	at24.SetSpellFX(24)
	pc.SetSpellFX(26)
	sent := func(s *session.Session) []b1 {
		var out [][]byte
		for _, m := range s.Queue().GetPending() {
			out = append(out, append([]byte(nil), m.Data()...))
		}
		return castsIn(out)
	}
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

	n, ok := c.w.PlayExtraVisualOn(c.sess, fx, 1500*time.Millisecond, now)
	if !ok || n != 2 {
		t.Fatalf("played %v on %d sessions, want the caster's and the PC watcher's", ok, n)
	}
	if got := sent(c.sess); len(got) != 1 || got[0].caster != c.me || got[0].target != c.me || got[0].fx != fx || got[0].ms != 1500 {
		t.Fatalf("the caster was sent %+v", got)
	}
	if got := sent(pc); len(got) != 1 || got[0].caster != 0x2016 || got[0].target != 0x2016 || got[0].fx != fx {
		t.Fatalf("the PC watcher was sent %+v", got)
	}
	if got := sent(ps2); len(got) != 0 {
		t.Fatalf("the PS2 was sent %+v", got)
	}
	if got := sent(at24); len(got) != 0 {
		t.Fatalf("the client at 24 was sent %+v", got)
	}

	// the PC watcher at 26 has room for two a second: the second goes, the third waits
	c.w.PlayExtraVisualOn(c.sess, fx, 0, now)
	c.w.PlayExtraVisualOn(c.sess, fx, 0, now)
	if got := sent(pc); len(got) != 1 {
		t.Fatalf("two more at once: the PC watcher was sent %d, want its room's one", len(got))
	}
	if got := sent(c.sess); len(got) != 2 {
		t.Fatalf("two more at once: the caster at 64 was sent %d", len(got))
	}
	c.w.PlayExtraVisualOn(c.sess, fx, 0, now.Add(500*time.Millisecond))
	if got := sent(pc); len(got) != 1 {
		t.Fatalf("half a second on: the PC watcher was sent %d, want one", len(got))
	}
	if got := sent(c.sess); len(got) != 1 {
		t.Fatalf("half a second on: the caster was sent %d, want one", len(got))
	}

	// the control: an ordinary visual reaches every one that sees the player
	if !c.w.PlayVisualOn(c.sess, fx, 0) {
		t.Fatal("PlayVisualOn refused")
	}
	for i, s := range []*session.Session{c.sess, ps2, at24, pc} {
		if got := sent(s); len(got) != 1 {
			t.Errorf("an ordinary visual: session %d was sent %d", i, len(got))
		}
	}

	// a session with no player in the world plays nothing
	gone := c.w.SessionManager.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 30), Port: 7030}, 30, 30, 1, 2, true)
	if n, ok := c.w.PlayExtraVisualOn(gone, fx, 0, now); ok || n != 0 {
		t.Fatalf("no player: %d %v", n, ok)
	}
}
