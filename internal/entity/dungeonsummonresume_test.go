package entity

import (
	"testing"
	"time"
)

// Heirloom 2026-12-03: GM Error's Necromancer opened a Heroic Guk (Test) instance from the board and summoned GM
// Jibrish in; a relay blip dropped both, and at login Jibrish was put out ("saved in a dungeon with no instance open
// for it") while the instance's owner resumed in it. A summon into an instance makes the summoned character one of
// it at login, a GM included and a Guk test instance included.
func TestDungeonSummonedGMResumesInInstance(t *testing.T) {
	r := lockRig(t, 3, 10*time.Minute)
	a, gm, other := r.ps[0], r.ps[1], r.ps[2]
	if _, ok := r.w.DungeonEnter(r.ss[0], "guk", r.now); !ok {
		t.Fatal("open")
	}
	r.land()
	in := r.w.dungeons.insts[a.Instance]
	gm.GM, other.GM = true, true
	if why, ok := r.w.JoinInstanceOf(gm.ServerID, a.ServerID, true); !ok || gm.Instance != in.id {
		t.Fatalf("GM summon: %v %q", ok, why)
	}
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	if got := r.w.dungeonLoginInstLocked(gm.CharServerID, 0, r.w.dungeons.defs[in.def].World, a.X, a.Z); got != in {
		t.Fatal("summoned GM not resumed in the instance at login")
	}
	if got := r.w.dungeonLoginInstLocked(other.CharServerID, 0, r.w.dungeons.defs[in.def].World, a.X, a.Z); got != nil {
		t.Fatal("a GM never summoned resumed in the instance")
	}
}
