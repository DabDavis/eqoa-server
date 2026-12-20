package entity

import (
	"fmt"
	"sync/atomic"
)

// npcMeleeACShelf is world.npc_melee_ac_shelf_pct (work #3468, Garrak's ask,
// Jibrish's yes, 2026-12-20, for Classic Live): the percent an ordinary
// creature's melee on a player divides its AC slope (meleeRoll.ACSlope, what
// a point of the player's AC takes off the roll's top) by, so that at 180 a
// player needs 1.8 times the AC to bring a creature's every hit down to its
// floor. 100 (or unset, 0 here) is the roll as it was. Nothing else of the
// roll moves: its floor, top, width, the AGI slope, the archetype's offset,
// the DEF and OFF mods (which pick the level the roll is of first), a
// training dummy's, a boosted creature's (softFloor), a pet's or a merc's
// (pet.go, mercfight.go), a player's melee, and the balance's multipliers
// after it. Each server's own: an admin changes it while the server runs
// (the GM panel's update_settings).
var npcMeleeACShelf atomic.Int32

// NPCMeleeACShelfPctMin and Max bound world.npc_melee_ac_shelf_pct.
const (
	NPCMeleeACShelfPctMin = 100
	NPCMeleeACShelfPctMax = 400
)

// CheckNPCMeleeACShelfPct is whether pct is a shelf the setting takes.
func CheckNPCMeleeACShelfPct(pct int) error {
	if pct < NPCMeleeACShelfPctMin || pct > NPCMeleeACShelfPctMax {
		return fmt.Errorf("npc_melee_ac_shelf_pct is %d to %d (100: as before)", NPCMeleeACShelfPctMin, NPCMeleeACShelfPctMax)
	}
	return nil
}

// NPCMeleeACShelfPct is the shelf in force (100 unless set).
func NPCMeleeACShelfPct() int {
	if v := int(npcMeleeACShelf.Load()); v > 0 {
		return v
	}
	return 100
}

// SetNPCMeleeACShelfPct puts the shelf in force at once, for the next hit
// and the next stats window; an out-of-range one is refused and changes
// nothing.
func SetNPCMeleeACShelfPct(pct int) error {
	if err := CheckNPCMeleeACShelfPct(pct); err != nil {
		return err
	}
	npcMeleeACShelf.Store(int32(pct))
	return nil
}

// NPCMeleeACShelfPct is the world's shelf (the setting is the process's: one
// world a server).
func (w *World) NPCMeleeACShelfPct() int { return NPCMeleeACShelfPct() }

// SetNPCMeleeACShelfPct is SetNPCMeleeACShelfPct.
func (w *World) SetNPCMeleeACShelfPct(pct int) error { return SetNPCMeleeACShelfPct(pct) }

// shelvedFor is the roll with the shelf on its AC slope, for an ordinary
// creature: never a training dummy's or a boosted creature's (softFloor).
func (r meleeRoll) shelvedFor(npc *NPC) meleeRoll {
	pct := NPCMeleeACShelfPct()
	if pct == 100 || npc.Dummy != NotDummy || npc.softFloor() {
		return r
	}
	r.ACSlope = r.ACSlope * 100 / float64(pct)
	return r
}

// npcMeleeRollOn is a creature's melee roll on a player, the one its hits
// land by (npcMeleeOn) and the stats windows show (statfigures.go,
// statsreport.go): npcMeleeRollFor's, with the shelf. A merc's is
// npcMeleeRollFor's alone (mercHitOn).
func npcMeleeRollOn(npc *NPC, p *Player) meleeRoll {
	return npcMeleeRollFor(npc, p).shelvedFor(npc)
}
