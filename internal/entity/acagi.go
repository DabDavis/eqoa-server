package entity

import (
	"fmt"
	"sync/atomic"
)

// The AC shelf and the AGI effectiveness of creatures' melee on players
// (work #3469, Garrak's "Evolved V3", Jibrish's yes 2026-12-20 for Classic
// Live alone; Heirloom keeps 100/100):
//
//   - world.npc_ac_shelf_pct divides an ordinary creature's AC slope
//     (meleeRoll.ACSlope, what a point of the player's AC takes off the
//     roll's top, after the DEF mods picked the level the roll is of) by the
//     percent, so at 140 a player needs 1.4 times the AC for the same hit.
//     Never a training dummy's, nor a boosted creature's (softFloor, whose
//     soft floor keeps its AC).
//   - world.npc_agi_effectiveness_pct is the percent of its archetype's AGI
//     slope (agiSlope) a point of the player's AGI takes off that top: 60 at
//     Live (a tank's 0.305 is 0.183). Ordinary and boosted creatures alike,
//     never a training dummy.
//
// 100 (or unset, 0 here) is the roll as it was, to the bit. Nothing else of
// the roll moves: its floor, top, width, the archetype's offset, the DEF and
// OFF mods, a pet's or a merc's (pet.go, mercfight.go), a player's melee,
// and the class template's and the balance's multipliers after it. Each
// server's own: an admin changes them while the server runs (the GM panel's
// update_settings).
var (
	npcACShelf atomic.Int32
	npcAgiEff  atomic.Int32
)

// The settings' bounds.
const (
	NPCACShelfPctMin = 100
	NPCACShelfPctMax = 400
	NPCAgiEffPctMin  = 10
	NPCAgiEffPctMax  = 200
)

// CheckNPCACShelfPct is whether pct is a shelf world.npc_ac_shelf_pct takes.
func CheckNPCACShelfPct(pct int) error {
	if pct < NPCACShelfPctMin || pct > NPCACShelfPctMax {
		return fmt.Errorf("npc_ac_shelf_pct is %d to %d (100: as before)", NPCACShelfPctMin, NPCACShelfPctMax)
	}
	return nil
}

// CheckNPCAgiEffPct is whether pct is one world.npc_agi_effectiveness_pct
// takes.
func CheckNPCAgiEffPct(pct int) error {
	if pct < NPCAgiEffPctMin || pct > NPCAgiEffPctMax {
		return fmt.Errorf("npc_agi_effectiveness_pct is %d to %d (100: as before)", NPCAgiEffPctMin, NPCAgiEffPctMax)
	}
	return nil
}

// NPCACShelfPct is the shelf in force (100 unless set).
func NPCACShelfPct() int {
	if v := int(npcACShelf.Load()); v > 0 {
		return v
	}
	return 100
}

// NPCAgiEffPct is the AGI effectiveness in force (100 unless set).
func NPCAgiEffPct() int {
	if v := int(npcAgiEff.Load()); v > 0 {
		return v
	}
	return 100
}

// SetNPCACShelfPct puts the shelf in force at once, for the next hit and
// the next stats window; one out of range is refused and changes nothing.
func SetNPCACShelfPct(pct int) error {
	if err := CheckNPCACShelfPct(pct); err != nil {
		return err
	}
	npcACShelf.Store(int32(pct))
	return nil
}

// SetNPCAgiEffPct is SetNPCACShelfPct's, for the AGI effectiveness.
func SetNPCAgiEffPct(pct int) error {
	if err := CheckNPCAgiEffPct(pct); err != nil {
		return err
	}
	npcAgiEff.Store(int32(pct))
	return nil
}

// agiSlopeOf is what a point of AGI takes off the roll's top on a player of
// the archetype: agiSlope's, at the roll's AGI effectiveness (AgiPct; 0 is
// whole, agiSlope's own figure).
func (r meleeRoll) agiSlopeOf(a archetype) float64 {
	if r.AgiPct == 0 || r.AgiPct == 100 {
		return agiSlope[a]
	}
	return agiSlope[a] * float64(r.AgiPct) / 100
}

// tunedFor is the roll with the settings on it, for a creature on a
// player: the AC shelf on an ordinary creature's AC slope, the AGI
// effectiveness and the hits' variance (meleevary.go) on an ordinary or
// boosted creature's; a training dummy's as it is.
func (r meleeRoll) tunedFor(npc *NPC) meleeRoll {
	if npc.Dummy != NotDummy {
		return r
	}
	if pct := NPCACShelfPct(); pct != 100 && !npc.softFloor() {
		r.ACSlope = r.ACSlope * 100 / float64(pct)
	}
	if pct := NPCAgiEffPct(); pct != 100 {
		r.AgiPct = pct
	}
	r.VaryPct = NPCMeleeVariancePct()
	if npc.k1000Melee() {
		r.ACSlope = 0 // the AC comes off the whole hit, once (k1000.go)
	}
	return r
}

// npcMeleeRollOn is a creature's melee roll on a player, the one its hits
// land by (npcMeleeOn) and the stats windows show (statfigures.go,
// statsreport.go): npcMeleeRollFor's, with the settings. A merc's is
// npcMeleeRollFor's alone (mercHitOn).
func npcMeleeRollOn(npc *NPC, p *Player) meleeRoll {
	return npcMeleeRollFor(npc, p).tunedFor(npc)
}
