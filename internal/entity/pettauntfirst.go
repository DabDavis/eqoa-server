package entity

import (
	"time"

	"github.com/eqoa/server/internal/database"
)

// A magician's earth pet taunts before it casts (petition 7327 on the third
// server: "it slows the pet down and often leads to being smacked by an enemy
// before it takes the aggro"; the owner, 2026-12-26). It cast its kit's spells
// from range while it ran in (petFarTurnLocked) with its taunt, made in its
// melee reach, still waiting. Now a taunt that is due goes first: the pet runs
// in without stopping to cast and taunts before anything else there. No number
// changes, only what it casts when.

// petTauntRunIn is how long from setting off at a foe an earth pet holds its
// spells to run in and taunt: a foe it has not reached by then it casts at
// from where it stands.
const petTauntRunIn = 8 * time.Second

// petTauntFirstLocked is the index of the taunt an earth pet makes on t before
// anything else: one of its kit's that is due, unless a grouped tank keeps the
// foe (pettaunttank.go); -1 none. Must be called with the lock held.
func (w *World) petTauntFirstLocked(ps *petState, f *templateFight, t *NPC, now time.Time) int {
	if !ps.tauntsFirst || t == nil || t.Dead || w.petSparesTankLocked(ps, t) {
		return -1
	}
	for i, a := range ps.petAbilities() {
		if a.Kind == database.AbilityTaunt && !a.Chain && ps.npc.Level >= a.From && !now.Before(f.next[i]) {
			return i
		}
	}
	return -1
}

// petRunsToTauntLocked is whether an earth pet closing on t holds its spells
// until it can taunt it. Must be called with the lock held.
func (w *World) petRunsToTauntLocked(ps *petState, f *templateFight, t *NPC, now time.Time) bool {
	if !ps.tauntsFirst {
		return false
	}
	if ps.runAt != t.ServerID {
		ps.runAt, ps.runSince = t.ServerID, now
	}
	return now.Sub(ps.runSince) < petTauntRunIn && w.petTauntFirstLocked(ps, f, t, now) >= 0
}
