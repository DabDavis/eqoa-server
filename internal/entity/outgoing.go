package entity

import (
	"fmt"
	"math"
	"sync/atomic"
)

// The second roll of players' melee and bow hits on creatures
// (combat.outgoing_v2, off unless a server sets it; Jibrish, 2026-12-21, for
// Vanilla Live alone). Its figures are the owner's choice, no measurement:
// offence.go's lines with the coefficients below, every end rounded up, and
//
//   - a mastery's OFF MOD still counts the foe that many levels lower; an
//     effect's no longer does, but an effect that lowers OFF still counts it
//     higher, as before;
//   - each point of OFF, masteries' and effects' together, adds
//     outgoingOffMin to outgoingOffMax percent to the hit: one even roll over
//     the whole range, never below 0.
//
// The foe's own OFF and DEF mods (Expose), AC, AGI and template count as they
// did. Duels, PvP, pets and mercs keep the first roll, and so does everything
// with the switch off, to the number. An npc's hits are not touched.
const (
	outgoingHighD       = 0.90         // the top's share of D
	outgoingHighSTR     = 0.35         // the top's per point of STR
	outgoingLowDEX      = 0.001295     // the bottom's share of D a point of DEX
	outgoingTwoHand     = 1.20         // a two-hander's D
	outgoingFloorTwo    = 1.10         // a two-hander's floor
	outgoingHighSTRMult = 0.005 / 50.0 // the whole top's, a point of STR

	outgoingOffMin = 150 // hundredths of a percent a point of OFF
	outgoingOffMax = 225
)

var outgoingV2 atomic.Bool

// SetOutgoingV2 turns the second roll on or off, with no world running (a
// start).
func SetOutgoingV2(on bool) { outgoingV2.Store(on) }

// OutgoingV2 is whether the second roll is on.
func OutgoingV2() bool { return outgoingV2.Load() }

// outgoingV2On is whether p's hit on npc is the second roll's: a player's on
// a creature, not a merc's and not a duelist's.
func outgoingV2On(p *Player, npc *NPC) bool {
	return outgoingV2.Load() && !p.mercBody && !npc.duelist
}

// offLevelsOn is the levels p's hit counts npc lower by.
func (p *Player) offLevelsOn(npc *NPC) int {
	if !outgoingV2On(p, npc) {
		return p.meleeOffMod()
	}
	return p.CMEffects[cmSlotOff] + min(p.Mods.OffMod, 0)
}

// outgoingRollBy is playerRollBy's second roll.
func outgoingRollBy(p *Player, npc *NPC, hit, top, bottom int, archs *[4]offenceArch) (floor, low, high int) {
	dmg, cond, two := p.meleeWeaponAt(hit)
	d := float64(dmg) * ItemWorth(cond)
	fl := d
	if two {
		d *= outgoingTwoHand
		fl *= outgoingFloorTwo
	}
	a := archs[archetypeOf(p.Class)]
	str, dex := float64(top), float64(bottom)
	def := a.Defence*npc.meleeDefenceAt(p.offLevelsOn(npc)) + npc.creatureDefence(p.Level)
	high = int(math.Ceil((outgoingHighD*d + outgoingHighSTR*str + a.High - def) * (1 + max(0, str)*outgoingHighSTRMult)))
	low = min(int(math.Ceil(a.LowShare*(offLowD+outgoingLowDEX*dex)*d+a.Low-def)), high)
	floor = int(math.Ceil(offFloorD*fl + offFloorSTR*str))
	return max(floor, 1), low, high
}

// outgoingOffRange is what p's OFF adds to a hit, least and most, in
// hundredths of a percent.
func outgoingOffRange(p *Player) (lo, hi int) {
	off := max(0, p.meleeOffMod())
	return off * outgoingOffMin, off * outgoingOffMax
}

// outgoingOffDealt is a hit with what p's OFF adds.
func outgoingOffDealt(p *Player, hit int, intn func(int) int) int {
	lo, hi := outgoingOffRange(p)
	if hi > lo {
		lo += intn(hi - lo + 1)
	}
	return outgoingRaised(hit, lo)
}

// outgoingRaised is hit raised by that many hundredths of a percent, rounded
// up.
func outgoingRaised(hit, by int) int {
	if hit <= 0 || by <= 0 {
		return hit
	}
	return int((int64(hit)*int64(10000+by) + 9999) / 10000)
}

// outgoingShown is a roll as a stat window and #stats show it: with the least
// and the most p's OFF adds. It rolls nothing.
func outgoingShown(p *Player, npc *NPC, floor, low, high int) (int, int, int) {
	if !outgoingV2On(p, npc) {
		return floor, low, high
	}
	lo, hi := outgoingOffRange(p)
	return outgoingRaised(floor, lo), outgoingRaised(max(low, floor), lo), outgoingRaised(max(high, floor), hi)
}

// outgoingWords is #stats' line of the second roll, "" with it off.
func outgoingWords(p *Player) string {
	if !OutgoingV2() || p.mercBody {
		return ""
	}
	lo, hi := outgoingOffRange(p)
	return fmt.Sprintf("outgoing_v2: its OFF adds %.2f-%.2f%% to a hit on a creature and counts it %d levels lower (masteries' OFF, and effects that lower OFF)",
		float64(lo)/100, float64(hi)/100, p.offLevelsOn(&NPC{}))
}
