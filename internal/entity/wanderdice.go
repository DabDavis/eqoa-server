package entity

import (
	"math/rand"
	"time"
)

// wanderDice is a creature's own random source for its wander (roam.go): the
// lengths and ways of its legs and its rests. Drawn on one source for all the
// creatures, a pick depended on every pick before it, so the picks could only
// be made one creature after another; with its own dice a creature walks the
// same whatever order, and on whichever of the tick's workers, the turns are
// taken (roamSplitLocked). It is SplitMix64: eight bytes a creature, against
// the 5 KB of a rand.Rand's. 0 is dice not thrown yet (World.diceLocked).
type wanderDice uint64

// diceStep is SplitMix64's: by it the state goes round every uint64 once.
const diceStep uint64 = 0x9e3779b97f4a7c15

func mix64(z uint64) uint64 {
	z = (z ^ z>>30) * 0xbf58476d1ce4e5b9
	z = (z ^ z>>27) * 0x94d049bb133111eb
	return z ^ z>>31
}

func (d *wanderDice) next() uint64 {
	*d += wanderDice(diceStep)
	return mix64(uint64(*d))
}

// Float64 is evenly between 0 and 1, never 1.
func (d *wanderDice) Float64() float64 { return float64(d.next()>>11) / (1 << 53) }

// duration is a time evenly between lo and hi, either of them too.
func (d *wanderDice) duration(lo, hi time.Duration) time.Duration {
	return lo + time.Duration(d.next()%uint64(hi-lo+1))
}

// wanderSeedLocked is what every creature's dice are first thrown from: drawn
// once from the wander's own source (roamRand, which tests seed). Must be
// called with the lock held.
func (w *World) wanderSeedLocked() uint64 {
	if w.wanderSeed == 0 {
		w.wanderSeed = w.roamRand().Uint64() | 1
	}
	return w.wanderSeed
}

// diceLocked is npc's dice, thrown the first time from the world's seed and its
// id. A worker's once the seed is drawn (roamSplitLocked): it writes npc alone.
// Must be called with the lock held.
func (w *World) diceLocked(npc *NPC) *wanderDice {
	if npc.dice == 0 {
		npc.dice = wanderDice(mix64(w.wanderSeedLocked() + uint64(npc.ServerID)*diceStep))
	}
	return &npc.dice
}

// roamRand is the random source the creatures' dice are thrown from, and that
// of the mercs at ease (mercidle.go; tests seed it).
func (w *World) roamRand() *rand.Rand {
	if w.roamRnd == nil {
		w.roamRnd = rand.New(rand.NewSource(time.Now().UnixNano()))
	}
	return w.roamRnd
}
