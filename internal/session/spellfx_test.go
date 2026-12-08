package session

import (
	"net"
	"testing"
	"time"
)

func spellFXSession() *Session {
	return NewManager().CreateSession(&net.UDPAddr{IP: net.IPv4(198, 51, 100, 64), Port: 6064}, 64, 64, 1, 2, true)
}

// The answer is the visuals the client plays at once: the game's 24 or fewer
// (0 among them) is none past the game's, past 96 is 96.
func TestSetSpellFX(t *testing.T) {
	s := spellFXSession()
	if s.SpellFX() != 0 {
		t.Fatalf("a client that never answered: %d", s.SpellFX())
	}
	for _, c := range []struct{ in, want int }{{64, 64}, {24, 0}, {0, 0}, {10, 0}, {25, 25}, {96, 96}, {200, 96}, {32, 32}} {
		s.SetSpellFX(c.in)
		if got := s.SpellFX(); got != c.want {
			t.Errorf("answered %d: %d, want %d", c.in, got, c.want)
		}
	}
}

// A client at n has room for n - 24 extra visuals a second, refilled as the
// second passes; at the game's 24 (or never answered) it has none. The
// control: a fresh answer fills the room again.
func TestTakeExtraFX(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	take := func(s *Session, at time.Time, n int) int {
		got := 0
		for range n {
			if s.TakeExtraFX(at) {
				got++
			}
		}
		return got
	}
	s := spellFXSession()
	if s.TakeExtraFX(t0) {
		t.Fatal("a client that never answered took one")
	}
	s.SetSpellFX(24)
	if s.TakeExtraFX(t0) {
		t.Fatal("a client at the game's 24 took one")
	}
	s.SetSpellFX(64)
	if got := take(s, t0, 100); got != 40 {
		t.Fatalf("64: %d at once, want its room of 40", got)
	}
	if got := take(s, t0.Add(500*time.Millisecond), 100); got != 20 {
		t.Fatalf("half a second on: %d, want 20", got)
	}
	if got := take(s, t0.Add(10*time.Second), 100); got != 40 {
		t.Fatalf("ten seconds on: %d, want the room's 40 (it never holds more)", got)
	}
	// a clock that steps back takes nothing and gives nothing back
	if got := take(s, t0, 5); got != 0 {
		t.Fatalf("an earlier time: %d", got)
	}
	s.SetSpellFX(96)
	if got := take(s, t0.Add(10*time.Second), 100); got != 72 {
		t.Fatalf("96, answered afresh: %d, want 72", got)
	}
	s.SetSpellFX(0)
	if got := take(s, t0.Add(20*time.Second), 5); got != 0 {
		t.Fatalf("turned down to the game's: %d", got)
	}
}
