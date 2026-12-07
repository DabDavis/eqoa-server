package entity

import (
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/session"
)

// rezWall is a ground with a wall along x = 103 between Gnolie (x 100) and anyone east of it: no line of sight
// crosses it.
type rezWall struct{}

func (rezWall) Floor(world uint8, x, y, z float32) (float32, bool) { return 10, true }
func (rezWall) Sees(world uint8, x0, y0, z0, x1, y1, z1 float32) bool {
	return (x0 < 103) == (x1 < 103)
}

// A rez's offer says what its Yes does, and nothing happens before it (jibrish 2026-12-07, board jib #1264 item
// 68; Live petition 5849): Bran dies behind a wall from Gnolie, so the offer is the way back to the death spot,
// the share coming off at the Yes and he stands where he died; with no wall (the control) the same rez offers
// Gnolie's side, and the Yes stands him there. A self rez offers to stay put.
func TestARezOffersWhatItsYesDoes(t *testing.T) {
	for _, walled := range []bool{true, false} {
		r := newRezRig(t)
		if walled {
			r.w.SetGround(rezWall{})
		}
		var offered []string
		r.w.OnRezOffer(func(s *session.Session, caster string) { offered = append(offered, caster) })
		r.b.X = 120 // well east, the wall between them
		r.die(r.b, r.sb, 0)
		drain(r.sb)
		if !r.cast(r.sa, revive(), rezB, 2*time.Second) {
			t.Fatalf("walled %v: not begun", walled)
		}
		if r.b.Debt != 6137969 {
			t.Fatalf("walled %v: the cast took %d off", walled, 6137969-r.b.Debt)
		}
		wantLabel, wantLine, wantX := "Gnolie (back to your death spot)", "Gnolie's Revive: accept rez back to your death spot? It takes 1227594 off your experience debt.", float32(120)
		if !walled {
			wantLabel, wantLine, wantX = "Gnolie (at their side, less debt)", "Gnolie's Revive: accept rez at Gnolie's side with reduced debt? It takes 1227594 off your experience debt.", 100
		}
		if len(offered) != 1 || offered[0] != wantLabel {
			t.Fatalf("walled %v: the prompt %q, want %q", walled, offered, wantLabel)
		}
		if lines := linesOf(drain(r.sb)); !hasLine(lines, wantLine) {
			t.Fatalf("walled %v: told %q, want %q", walled, lines, wantLine)
		}
		_, x, _, _, ok := r.w.TakeRezReturn(r.sb, true, r.at(10*time.Second))
		if !ok || x != wantX || r.b.Debt != 6137969-1227594 || r.b.respawnPending() {
			t.Fatalf("walled %v: the Yes: %v x %v, debt %d, dead %v", walled, ok, x, r.b.Debt, r.b.respawnPending())
		}
	}
}

// A paladin's self rez offers to stay where it stands: the share at the Yes, no move.
func TestASelfRezOffersToStay(t *testing.T) {
	r := newRezRig(t)
	var offered []string
	r.w.OnRezOffer(func(s *session.Session, caster string) { offered = append(offered, caster) })
	r.die(r.b, r.sb, 0)
	r.respawn(15 * time.Second)
	r.b.Class = 2
	if !r.cast(r.sb, faithsRevival(), rezB, 20*time.Second) {
		t.Fatal("not begun")
	}
	if len(offered) != 1 || !strings.HasSuffix(offered[0], "(stay here, less debt)") || r.b.Debt != 6137969 {
		t.Fatalf("the offer %q, debt %d", offered, r.b.Debt)
	}
	if _, _, _, _, moved := r.w.TakeRezReturn(r.sb, true, r.at(30*time.Second)); moved || r.b.Debt >= 6137969 {
		t.Fatalf("the Yes: moved %v, debt %d", moved, r.b.Debt)
	}
}
