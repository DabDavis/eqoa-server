package entity

import (
	"math"
	"time"
)

// A player's melee hit on an NPC, as the reference server's lands: measured 2026-10-22
// on Muniel's Tea Garden's training dummies and a beach Gharial, 1,595
// swings by three characters of three archetypes, the weapon, its
// condition, STR, DEX and the target moved one at a time
// (claude-notes/offence-sandstorm-20261022.md):
//
//	D     = the weapon's DMG x what its condition is worth (x1.215 two-handed)
//	high  = 0.8973*D + 0.196*STR + the archetype's offset - its share of the target's defence
//	low   = its share of (0.1657 + 0.001135*DEX)*D + its offset - the same defence, at most high
//	floor = 0.104*DMG*what its condition is worth (x1.05 two-handed) + 0.02*STR, whole
//	hit   = max(floor, a whole number from low to high, each as likely)
//
// STR raises the top, DEX the bottom (a narrower roll: the bottom rose 70
// for 129 DEX, the top 10). What a condition is worth is durability.go's
// ItemWorth (from 2026-12-07; until then a curve fitted on Sandstorm's swings,
// under which a broken weapon rolled a fifth). The target's defence grows with its level,
// a training dummy's as measured. A caster's roll sits 96 below a tank's
// and loses 1.39 times as much to a higher target; a melee class's, 13
// above and, measured, 2.04 times (one bard, his rapiers 1.6% of their hit
// points): played, the tank's (below).
// What a priest does was not measured: between the melee's and the
// caster's. Every attacker measured was level 49-51.

// offenceArch is an archetype's place on the tank's lines: the high and low
// ends' offsets (against a level 20 training dummy), the low end's share of
// the roll, and how many times the tank's the target's defence takes.
type offenceArch struct {
	High, Low, LowShare, Defence float64
}

var offenceArchs = [...]offenceArch{
	archTank: {High: 18.95, Low: 16.46, LowShare: 1.002, Defence: 1.02},
	// a melee class's, its own top over the tank's line but the tank's bottom and
	// the tank's share of the target's defence (the owner, 2026-11-20, petition
	// 2478): the bard's fit (32.28, -90.0, 2.495, 2.041; one bard, his rapiers at
	// 1.6%) took 2.04 times the tank's defence off a level 60 creature, and its
	// bottom came out above its top for any weapon in repair, so every hit of a
	// level 60 monk, rogue, ranger or bard was one number under a warrior's
	archMelee:  {High: 32.28, Low: 16.46, LowShare: 1.002, Defence: 1.02},
	archPriest: {High: -22.5, Low: -97.4, LowShare: 2.07, Defence: 1.71},
	archCaster: {High: -77.35, Low: -104.7, LowShare: 1.636, Defence: 1.385},
}

// measuredArchs are the archetypes as measured, the melee's the bard's fit
// still: a workbook pet's melee rolls by them (petstats.go sheetMeleeHit; its
// figures were set on them, petition 1447's Efreeti Lord quad of 600 a hit)
// and a player's arrow (playerRangedRoll, set on them 2026-11-11: 2,000 a
// Range4 shot). The owner's change to a melee class's line (2478) is the
// players' melee alone.
var measuredArchs = [...]offenceArch{
	archTank:   offenceArchs[archTank],
	archMelee:  {High: 32.28, Low: -90.0, LowShare: 2.495, Defence: 2.041},
	archPriest: offenceArchs[archPriest],
	archCaster: offenceArchs[archCaster],
}

// The lines themselves, the tank's (fitted on its weapons in repair: an
// axe, a blade and a staff, at four dummies).
var (
	offHighD    = 0.8973   // the top's share of D
	offHighSTR  = 0.196    // the top's per point of STR
	offLowD     = 0.1657   // the bottom's share of D at no DEX...
	offLowDEX   = 0.001135 // ...and a point of DEX's
	offTwoHand  = 1.215    // a two-hander's D
	offFloorD   = 0.104    // the floor's share of DMG
	offFloorSTR = 0.02     // the floor's per point of STR
	offFloorTwo = 1.05     // a two-hander's floor
)

// targetDefence is what an NPC takes off a tank's roll beyond a level 20
// training dummy: the measured dummies' own, else a creature's line in its
// level (through the Lv20, Lv30 and Lv45 dummies; the Lv35 Gharial on it).
func targetDefence(npc *NPC) float64 {
	if npc.Dummy == TrainingDummy {
		switch npc.Level {
		case 20:
			return 0
		case 30:
			return 32.65
		case 45:
			return 105.85
		case 55:
			return 245.85 // the Lv55 is tougher than its level
		}
	}
	return targetDefenceAt(npc, npc.Level)
}

// targetDefenceAt is targetDefence for a creature counted as of that level
// (an OFF mod's, workbookmore.go); a dummy keeps its measured defence.
func targetDefenceAt(npc *NPC, level int) float64 {
	if npc.Dummy == TrainingDummy {
		switch npc.Level {
		case 20, 30, 45, 55:
			return targetDefence(npc)
		}
	}
	l := float64(level)
	return 3.26*(l-20) + 0.0652*(l-20)*(l-30)
}

// A monk's bare hands (the user, 2026-11-01: "fix the monks' bare hands"):
// a monk with no weapon in its hands and none in the ranged slot
// (Gear.BareHands) rolls on a hand-to-hand DMG by its level, a one-hander's
// in repair, where a bare hand rolled a weapon's DMG of 0 (its STR alone). Its
// punches want bare hands (the workbook's required equipment None,
// workbookmore.go), so until then a monk fought with a weapon or with
// nothing. Ours: no record of the live game's hand-to-hand damage exists,
// and the reference server's unarmed characters do not swing at all. It is the line of
// the server's own items: the median DMG of the one-handed weapons a monk may
// wear (wear 12 and 14, attack types 1-6, a class mask with the monk's bit or
// none, no GM's test item) at each levelreq 1-60 (the production server's of
// 2026-11-01: 283 weapons over 58 levels) lies on 10.64 a level less 4
// (least absolute deviations; each ten levels' median residual within 3 of
// it; least squares on the medians 10.34 L + 5.6, on every weapon 10.95 L -
// 6.1): 7 at level 1, 49 at 5, 102 at 10, 209 at 20, 315 at 30, 422 at 40,
// 528 at 50, 634 at 60. The levels' own medians at 58-60 run above it (640,
// 690, 700: the epics).
//
// Then a tenth less (petition 1455, a monk, 2026-11-10: "Monks
// barefist damage should be reduced by 10% to match live. Bare hand damage is
// doing 450 dmg a hit vs 430 a hit with force of mind"): handToHandShare of the
// line, 6 at level 1, 44 at 5, 92 at 10, 188 at 20, 284 at 30, 379 at 40, 475
// at 50, 571 at 60.
var (
	handToHandPerLevel = 10.64
	handToHandAt0      = -4.0
	handToHandShare    = 0.9
)

// The monk's class id, and the ranger's (balancekit.go).
const (
	classMonk   = 4
	classRanger = 1
)

// handToHandDMG is a monk's bare hands' DMG at a level.
func handToHandDMG(level int) int {
	return max(int(math.Round(handToHandShare*(handToHandPerLevel*float64(level)+handToHandAt0))), 1)
}

// offHandHit selects one hand for damage, damage type, weapon procs and wear.
// GetSwing already accounts for class, level, shields and held items. Attack4
// alternates even with a free fist. Shorter rounds alternate only when armed
// in both hands. Hit 0 means the primary weapon outside an attack.
func (p *Player) offHandHit(hit int) bool {
	g := &p.Gear
	return hit > 0 && hit%2 == 0 && !g.WeaponTwoHanded && g.WeaponSlot != 18 &&
		(g.OffArmed || p.Swing.Kind == 5) // Attack4
}

// meleeWeapon is the primary weapon shown by #stats, independent of which
// hand swung last. A lone weapon in slot 15 leaves the primary fist free.
func (p *Player) meleeWeapon() (dmg int, cond float64, twoHanded bool) {
	g := &p.Gear
	if g.BareHands || (g.OffArmed && g.WeaponSlot == 0) {
		return p.bareFist()
	}
	return g.WeaponDamage, g.WeaponCond, g.WeaponTwoHanded
}

func (p *Player) meleeWeaponAt(hit int) (dmg int, cond float64, twoHanded bool) {
	if !p.offHandHit(hit) {
		return p.meleeWeapon()
	}
	if p.Gear.OffArmed {
		return p.Gear.OffDamage, p.Gear.OffCond, false
	}
	return p.bareFist()
}

// A free hand follows the same rules as fighting completely unarmed.
func (p *Player) bareFist() (dmg int, cond float64, twoHanded bool) {
	if p.Class == classMonk {
		return handToHandDMG(p.Level), 1, false
	}
	return 0, 1, false
}

// playerMeleeRoll is the primary roll for the stat window and #stats.
func playerMeleeRoll(p *Player, npc *NPC) (floor, low, high int) {
	return playerRollBy(p, npc, 0, p.StatNow(StatStr), p.StatNow(StatDex), &offenceArchs)
}

func playerSwingRoll(p *Player, npc *NPC) (floor, low, high int) {
	return playerRollBy(p, npc, p.RoundHits, p.StatNow(StatStr), p.StatNow(StatDex), &offenceArchs)
}

// playerRangedRoll is the player's roll on the NPC for one arrow of a ranged
// swing (attack.go's playerShotHit): the melee roll's lines, the same
// coefficients, with DEX where the melee's top has STR (the floor's too) and
// WIS where its bottom has DEX. The beta's stat sheet (betaformula.webp,
// adopted by the owner 2026-11-11): "For ranged attacks Dexterity factors in
// to the maximum damage potential", "Wisdom factors in to how much of your
// maximum damage potential you hit for each shot/throw in ranged combat". Until
// then a shot rolled the melee's, STR and DEX. Ours: no record of the live
// game's ranged roll exists.
func playerRangedRoll(p *Player, npc *NPC) (floor, low, high int) {
	return playerRollBy(p, npc, 0, p.StatNow(StatDex), p.StatNow(StatWis), &measuredArchs)
}

// playerRollBy is a roll of the player's on the NPC with top the stat that
// raises its top and floor (STR in melee), bottom the one that raises its
// bottom (DEX in melee).
func playerRollBy(p *Player, npc *NPC, hit, top, bottom int, archs *[4]offenceArch) (floor, low, high int) {
	if outgoingV2On(p, npc) {
		return outgoingRollBy(p, npc, hit, top, bottom, archs)
	}
	// the weapon's DMG at its condition's worth (durability.go), to the roll
	// and the floor alike; until 2026-12-07 a curve fitted on Sandstorm's swings
	dmg, cond, two := p.meleeWeaponAt(hit)
	d := float64(dmg) * ItemWorth(cond)
	fl := d
	if two {
		d *= offTwoHand
		fl *= offFloorTwo
	}
	a := archs[archetypeOf(p.Class)]
	str, dex := float64(top), float64(bottom)
	def := a.Defence * npc.meleeDefenceAt(p.meleeOffMod()) // OFF and DEF mods' levels (workbookmore.go)
	def += npc.creatureDefence(p.Level)                    // its effects' AC and AGI (pet.go)
	high = int(math.Round(offHighD*d + offHighSTR*str + a.High - def))
	low = min(int(math.Round(a.LowShare*(offLowD+offLowDEX*dex)*d+a.Low-def)), high)
	floor = int(math.Floor(offFloorD*fl + offFloorSTR*str))
	return max(floor, 1), low, high
}

// playerMeleeHit is one of the player's hits on the NPC, intn the random
// source (rand.Intn), with what the player's effects add to every hit
// (Frenzy's "Increase Damage per Hit by 500": vampire.go).
func playerMeleeHit(p *Player, npc *NPC, intn func(int) int) int {
	return playerHitOf(p, npc, intn, playerSwingRoll)
}

// playerRangedHit is playerMeleeHit on the ranged roll: one arrow's, before
// rangedShare (attack.go).
func playerRangedHit(p *Player, npc *NPC, intn func(int) int) int {
	return playerHitOf(p, npc, intn, playerRangedRoll)
}

// playerHitOf is one hit of the player's on the NPC on that roll.
func playerHitOf(p *Player, npc *NPC, intn func(int) int, roll func(*Player, *NPC) (int, int, int)) int {
	floor, low, high := roll(p, npc)
	hit := low + intn(high-low+1)
	// as its class template takes it (classtemplate.go), and the creature's
	// melee resist debuff of the kind of the hand's weapon that made it
	// (workbookmore.go handType: the off hand's every second hit)
	n := meleeDebuffed(p, p.RoundHits, npc, max(hit, floor)+max(p.Mods.Melee, 0), time.Now())
	if outgoingV2On(p, npc) {
		n = outgoingOffDealt(p, n, intn) // before the creature's own rules: a hit it takes as 1 stays 1
	}
	return npc.meleeTaken(npc.kindTakenOf(meleeKindOf(p.handType(p.RoundHits)), n))
}
