package entity

import (
	"fmt"
	"math"
	"sync/atomic"

	"github.com/eqoa/server/internal/incomingmitigation"
)

// What the player's AC and level take off a creature's melee
// (world.npc_melee_mitigation), by name, so that a server goes from one to
// the other and back while it runs:
//
//   - "builtin" (or unset): the roll's own AC slope (defence.go, with the AC
//     shelf: acagi.go) and the con's share (balancecon), as before.
//   - "k1000": Garrak's K1000 (internal/incomingmitigation), tested on
//     Evolved. The roll is made with no AC, the operator's formula
//     (dmgformula.go) is told an AC of 0, and a con's share below even is
//     left out; then the hit is multiplied once by the stronger of the
//     armour's and the level's share. So AC and a level's advantage are each
//     counted once. A creature above the player keeps its con's share.
//
// The rest of the hit is as it was: the roll and its floor, AGI and its
// effectiveness, OFF and DEF mods, the template's share, the level's and the
// class's, the mitigations, a least hit (melee_min), the hit's variance. The
// AC shelf counts for nothing under k1000: there is no slope to divide.
//
// Never a training dummy's, a siege's, a pet's or a template's fixed melee,
// nor a hit on a pet or a merc. A raid boss of the curated list
// (raidBossCombat) takes the armour's share alone.
var npcMeleeK1000 atomic.Bool

// The names world.npc_melee_mitigation takes.
const (
	NPCMeleeMitigationBuiltin = "builtin"
	NPCMeleeMitigationK1000   = "k1000"
)

// CheckNPCMeleeMitigation is whether name is one world.npc_melee_mitigation
// takes.
func CheckNPCMeleeMitigation(name string) error {
	if name != NPCMeleeMitigationBuiltin && name != NPCMeleeMitigationK1000 {
		return fmt.Errorf("npc_melee_mitigation is %q (as before) or %q", NPCMeleeMitigationBuiltin, NPCMeleeMitigationK1000)
	}
	return nil
}

// NPCMeleeMitigation is the one in force ("builtin" unless set).
func NPCMeleeMitigation() string {
	if npcMeleeK1000.Load() {
		return NPCMeleeMitigationK1000
	}
	return NPCMeleeMitigationBuiltin
}

// SetNPCMeleeMitigation puts it in force with no world running (a start); a
// name it does not know is refused and changes nothing. With a world, use the
// World's.
func SetNPCMeleeMitigation(name string) error {
	if err := CheckNPCMeleeMitigation(name); err != nil {
		return err
	}
	npcMeleeK1000.Store(name == NPCMeleeMitigationK1000)
	return nil
}

// SetNPCMeleeMitigation puts it in force between two hits: a hit reads it more
// than once, and one switched halfway would have the AC of neither.
func (w *World) SetNPCMeleeMitigation(name string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return SetNPCMeleeMitigation(name)
}

// k1000Melee is whether the NPC's melee on a player goes by K1000 now.
func (n *NPC) k1000Melee() bool {
	return npcMeleeK1000.Load() && balanced(n) && n.Owner == 0 && n.meleeFixed() == 0
}

// k1000Share is the share of the NPC's hit the player's AC and level let
// through, 1 when the hit does not go by K1000. The levels are the figures'
// own (an add's its creature's, as its con's is), never moved by OFF or DEF
// mods; boss is the NPC itself, whose place on the curated list counts.
func k1000Share(src, boss *NPC, p *Player) float64 {
	if !src.k1000Melee() {
		return 1
	}
	return incomingmitigation.Multiplier(p.StatNow(StatAC), p.Level, src.Level, !boss.raidBossCombat())
}

// k1000Out is n of damage at the share, at least 1 for an n above 0.
func k1000Out(n int, share float64) int {
	if share == 1 || n <= 0 {
		return n
	}
	return max(1, int(math.Round(float64(n)*share)))
}

// scale takes a shadow record's figures before the mitigation, the built-in's
// and the formula's alike, at the share, so both compare as they would land.
func (rec *shadowRec) scale(share float64) {
	if rec == nil {
		return
	}
	rec.builtin, rec.builtinPre = k1000Out(rec.builtin, share), k1000Out(rec.builtinPre, share)
	rec.formula, rec.preview = k1000Out(rec.formula, share), k1000Out(rec.preview, share)
}
