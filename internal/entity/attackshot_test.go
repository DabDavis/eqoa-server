package entity

import (
	"testing"
	"time"
)

// shotFight is a fight with the player dist off the creature, its press at t0 and
// its button down until up (0: held throughout), ticked every 50 ms to end.
// It gives back the hits that landed.
func shotFight(t *testing.T, swing Swing, dist float32, up, end time.Duration) (*fight, int) {
	t.Helper()
	f := newFight(t)
	f.p.X, f.p.Y, f.p.Z = f.npc.X+dist, f.npc.Y, f.npc.Z
	f.p.AutoAttack = true
	if !f.w.EngageAttack(f.sess, f.npcID, swing, f.t0) {
		t.Fatal("not engaged")
	}
	return f, shotTicks(t, f, 0, up, end)
}

func shotTicks(t *testing.T, f *fight, from, up, end time.Duration) int {
	t.Helper()
	before := len(f.damage(t))
	for d := from; d <= end; d += 50 * time.Millisecond {
		if up > 0 && d >= up {
			f.p.AutoAttack = false
		}
		f.tick(d)
	}
	return len(f.damage(t)) - before
}

var (
	testShot  = Swing{Kind: swingRange1, Delay: 3500 * time.Millisecond, Reach: 30}
	testPunch = Swing{Kind: 0, Delay: 3 * time.Second, Reach: meleeReach}
)

// A ranged press lands its one shot however short the press; a melee tap still
// starts nothing, and no tap goes on shooting.
func TestATappedShotLandsOnce(t *testing.T) {
	for _, up := range []time.Duration{50 * time.Millisecond, 100 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond} {
		if _, n := shotFight(t, testShot, 20, up, 12*time.Second); n != 1 {
			t.Errorf("a shot's press let go at %v landed %d hits, want 1", up, n)
		}
	}
	if _, n := shotFight(t, testShot, 20, 0, 8*time.Second); n != 3 { // 0.5, 4 and 7.5 s
		t.Errorf("a held shot landed %d hits in 8 s, want 3", n)
	}
	if _, n := shotFight(t, testPunch, 2, 100*time.Millisecond, 8*time.Second); n != 0 {
		t.Errorf("a melee tap landed %d hits, want 0", n)
	}
}

// A player tapping every 0.5 s with CLIENT, which sends a 0x000F only with its
// swing timer run out (ToggleAutoAttack), lands a shot a swing's delay, as holding
// does. A client that sends one at every press shoots no faster.
func TestTappingShootsNoFaster(t *testing.T) {
	const span = 21 * time.Second
	run := func(every bool) int {
		f := newFight(t)
		f.p.X, f.p.Y, f.p.Z = f.npc.X+20, f.npc.Y, f.npc.Z
		due := time.Duration(0) // the client's own timer
		for d := time.Duration(0); d <= span; d += 50 * time.Millisecond {
			f.p.AutoAttack = d%(500*time.Millisecond) == 0
			if f.p.AutoAttack && (every || d >= due) {
				f.w.EngageAttack(f.sess, f.npcID, testShot, f.t0.Add(d))
				due = d + testShot.Delay
			}
			f.tick(d)
		}
		return len(f.damage(t))
	}
	_, held := shotFight(t, testShot, 20, 0, span)
	if n := run(false); n != 6 || n != held {
		t.Errorf("tapping landed %d hits in %v, holding %d; want 6 each", n, span, held)
	}
	if n := run(true); n > held {
		t.Errorf("a 0x000F at every press landed %d hits in %v, more than holding's %d", n, span, held)
	}
}

// The client's own out of reach (0x00D8) calls a tapped shot off for good.
func TestATappedShotTheClientCalledOff(t *testing.T) {
	f := newFight(t)
	f.p.X, f.p.Y, f.p.Z = f.npc.X+20, f.npc.Y, f.npc.Z
	if !f.w.EngageAttack(f.sess, f.npcID, testShot, f.t0) {
		t.Fatal("not engaged")
	}
	f.w.SwingOutOfReach(f.sess, f.t0.Add(50*time.Millisecond))
	if n := shotTicks(t, f, 100*time.Millisecond, 0, 8*time.Second); n != 0 {
		t.Errorf("%d hits after the client called it off, want 0", n)
	}
}

// A shot only the server finds out of reach is told; one the client found so is
// not (it says its own).
func TestAShotTheServerFindsTooFarIsTold(t *testing.T) {
	f := newFight(t)
	f.p.X, f.p.Y, f.p.Z = f.npc.X+30.5, f.npc.Y, f.npc.Z
	f.p.AutoAttack = true
	if !f.w.EngageAttack(f.sess, f.npcID, testShot, f.t0) {
		t.Fatal("not engaged")
	}
	before := len(f.sess.Queue().PeekPending())
	if n := shotTicks(t, f, 0, 0, time.Second); n != 0 {
		t.Fatalf("%d hits from out of reach", n)
	}
	if got := len(f.sess.Queue().PeekPending()) - before; got != 1 {
		t.Errorf("the server's miss told the player %d lines, want 1", got)
	}
	g := newFight(t)
	g.p.X, g.p.Y, g.p.Z = g.npc.X+30.5, g.npc.Y, g.npc.Z
	if !g.w.EngageAttack(g.sess, g.npcID, testShot, g.t0) {
		t.Fatal("not engaged")
	}
	before = len(g.sess.Queue().PeekPending())
	g.w.SwingOutOfReach(g.sess, g.t0.Add(50*time.Millisecond))
	if got := len(g.sess.Queue().PeekPending()) - before; got != 0 {
		t.Errorf("the client's miss told the player %d lines, want 0", got)
	}
}
