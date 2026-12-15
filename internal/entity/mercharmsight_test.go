package entity

import (
	"testing"
	"time"
)

// Heirloom petition 4677: a merc begins nothing harmful at a creature out of
// its sight (a pillar between), as a player's harmful spell is refused before
// it begins (cast.go). The control: the pillar gone, its nuke is begun.
func TestAMercBeginsNothingHarmfulAtACreatureOutOfSight(t *testing.T) {
	r := newMercRig(t)
	blaze := bookSpell(700768, "Blaze", 1, 0, 0, 50, "Target, Decrease Hitpoints by 50")
	if _, why, _ := r.w.HireMercAt(r.sess, 1, r.kit(13, 0, 0, blaze), MercAssist, r.at(0)); why != "" {
		t.Fatal(why)
	}
	crab := r.creature("Crab", 28, 10)
	crab.HP, crab.MaxHP = 900000, 900000
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	ms := r.w.mercsOfLocked(r.p)[0]
	m := ms.npc
	m.X, m.Y, m.Z = crab.X-12, crab.Y, crab.Z
	groundLocked(r.w, sightGround{pillarAt(crab.X-6, crab.Z)})
	now := r.at(time.Minute)
	ms.target, ms.ready, ms.reactTo = crab.ServerID, map[int]time.Time{}, 0
	if r.w.mercCastTurnLocked(ms, crab, now) {
		t.Error("the merc began a cast at the crab behind the pillar")
	}
	groundLocked(r.w, sightGround{})
	ms.ready, ms.reactTo = map[int]time.Time{}, 0
	if !r.w.mercCastTurnLocked(ms, crab, now.Add(time.Minute)) {
		t.Error("the merc began no cast at the crab in sight (the control)")
	}
}
