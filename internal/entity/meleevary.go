package entity

import (
	"fmt"
	"sync/atomic"
)

// The variance of creatures' melee on players (Jibrish, 2026-12-20: hit
// numbers that differ without the damage over time moving, and a floor still
// reached): world.npc_melee_variance_pct, how far each hit's roll goes
// either way, evenly, so 5 is 95% to 105% of it.
//
// It stands after the player's AC and AGI and before the floor. Before the
// AC, which is subtracted, 5% of the whole roll would be far more of what is
// left of it; after the floor, a floored hit would leave its floor. So a roll
// well over the floor keeps its average, one at or far under it lands the
// floor as before, and one right at it gains at most a quarter of the
// percent on average (the draws under the floor are the floor). A boosted
// creature's roll under its floor goes on into its soft floor (softHit).
//
// Where the operator's npc_melee formula is live (dmgformula.go) its figure
// takes the roll's place, and the roll's variance with it. There the roll is
// made with none and the hit varies once at the end: after the formula and
// K1000 (k1000.go), before the mitigations and a template's least hit. The
// built-in floor is no part of such a hit, so none is kept.
//
// Ordinary and boosted creatures alike; never a training dummy, a template's
// fixed melee (melee_fixed), or a pet's or a merc's hits or those on them.
// The template's, the balance's and the mitigations' shares come after it.
// 0 (or unset) draws nothing, so the rolls are what they were. Each server's
// own: an admin changes it while the server runs (the GM panel's
// update_settings).
var npcMeleeVary atomic.Int32

// NPCMeleeVariancePctMax is the most world.npc_melee_variance_pct takes.
const NPCMeleeVariancePctMax = 25

// varySteps is the draws either side of none a hit's variance has.
const varySteps = 1000

// CheckNPCMeleeVariancePct is whether pct is one
// world.npc_melee_variance_pct takes.
func CheckNPCMeleeVariancePct(pct int) error {
	if pct < 0 || pct > NPCMeleeVariancePctMax {
		return fmt.Errorf("npc_melee_variance_pct is 0 to %d (0: none, as before)", NPCMeleeVariancePctMax)
	}
	return nil
}

// NPCMeleeVariancePct is the variance in force (0 unless set).
func NPCMeleeVariancePct() int { return int(npcMeleeVary.Load()) }

// SetNPCMeleeVariancePct puts the variance in force at once, for the next
// hit; one out of range is refused and changes nothing.
func SetNPCMeleeVariancePct(pct int) error {
	if err := CheckNPCMeleeVariancePct(pct); err != nil {
		return err
	}
	npcMeleeVary.Store(int32(pct))
	return nil
}

// varied is a hit's roll, the player's AC and AGI off it, at the roll's
// variance (VaryPct), unrounded: with none, or a roll of nothing, the roll
// itself and no draw.
func (r meleeRoll) varied(roll int, intn func(int) int) float64 {
	if r.VaryPct <= 0 || roll <= 0 {
		return float64(roll)
	}
	return float64(roll) * variance(r.VaryPct, roll, intn)
}

// variance is what one hit of n is multiplied by at pct either way, evenly: 1
// and no draw for a pct or a hit of nothing.
func variance(pct, n int, intn func(int) int) float64 {
	if pct <= 0 || n <= 0 {
		return 1
	}
	off := float64(intn(2*varySteps+1)-varySteps) / varySteps // -1 to 1
	return 1 + off*float64(pct)/100
}
