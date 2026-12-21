package entity

import "math"

// An NPC's melee hit on a player, as the reference server's lands: measured
// 2026-10-21/22 on Muniel's Tea Garden's training dummies, 2,660 hits on
// four characters of three archetypes, their AC moved by taking armour off
// and their AGI by forms, songs and a talisman, one at a time
// (claude-notes/defence-sandstorm-20261022.md):
//
//	hit = max(floor, a whole number from top-width to top, each as likely)
//	top = the NPC's top - AC*its AC slope - AGI*the archetype's AGI slope
//	      + the archetype's offset
//
// AC and AGI are the stat channel's (worn and from spells: StatNow). The
// AC slope is the NPC's (0.1256 against the Lv45 dummy, 0.1137 against the
// Lv55); the AGI slope and the offset are the defender's archetype's, the
// same against every NPC. DEX counts for nothing (Anthem of Triumph's +126
// changed no hit), nor does the NPC's own AGI (Symphonic Blades' -35 on the
// dummy changed none), and a form (the lion and rat forms) is only the
// stats it gives. The hits a round lands are always all of them: AGI
// dodges none.

// archetype is what a class defends as, by its hit-point factor
// (hpFactor): tank 24, melee 16, priest 13, caster 10.
type archetype uint8

const (
	archTank archetype = iota
	archMelee
	archPriest
	archCaster
)

func archetypeOf(class int) archetype {
	switch gameHPFactor(LikeClass(class)) { // a class of classdefs is its like class's

	case 24:
		return archTank
	case 16:
		return archMelee
	case 13:
		return archPriest
	}
	return archCaster
}

// agiSlope is what a point of AGI takes off the top, by archetype: a shadow
// knight's talisman (+23) and Shriek of Horror (+45), a bard's rat forms
// (+45 to +120) and a necromancer's lion forms (+35 to +75). A priest's was
// not measured (no priest of a dummy's levels): between the melee's and the
// caster's.
var agiSlope = [...]float64{archTank: 0.305, archMelee: 0.227, archPriest: 0.18, archCaster: 0.133}

// archOffset is what an archetype takes above a tank of the same AC and
// AGI. A priest's is between the melee's and the caster's, unmeasured.
var archOffset = [...]float64{archTank: 0, archMelee: 15.1, archPriest: 23.4, archCaster: 31.7}

// meleeRoll is an NPC's melee: the least a hit is, the top on a tank of no
// AC and no AGI, how far below the top a hit reaches, and what a point of
// AC takes off the top.
type meleeRoll struct {
	Floor   int
	Top     float64
	Width   int
	ACSlope float64
	// Level is the creature's level the roll is of (creatureRoll's; 0 for a
	// dummy's measured roll and any other: its archetype offset whole).
	Level int
	// AgiPct is the percent of its archetype's AGI slope a point of the
	// player's AGI takes off the top (acagi.go); 0 is all of it.
	AgiPct int
	// VaryPct is how far each hit's roll goes either way, in percent, after
	// the player's AC and AGI and before the floor (meleevary.go); 0 is none.
	VaryPct int
}

// hitOn is one hit of the roll on the player, intn the random source
// (rand.Intn): never less than one.
func (r meleeRoll) hitOn(p *Player, intn func(int) int) int {
	hit := r.varied(r.topOn(p)-r.Width+intn(r.Width+1), intn)
	return max(int(math.Round(hit)), r.Floor, 1)
}

// topOn is the roll's top on the player: its top less what the player's AC
// and AGI take off, plus its archetype's offset, rounded.
func (r meleeRoll) topOn(p *Player) int {
	a := archetypeOf(p.Class)
	return int(math.Round(r.Top - r.ACSlope*float64(p.StatNow(StatAC)) -
		r.agiSlopeOf(a)*float64(p.StatNow(StatAgi)) + archOffset[a]*r.offsetShare(p.Level)))
}

// offsetShare is the share of its archetype's offset a roll adds on a player
// of the level: all of it but from a creature that cons green to the player,
// whose share is its top's growth (level^1.52, creatureRoll) from its level
// to the player's. The offsets were measured on Lv45 and Lv55 dummies and do
// not grow with the creature's level, so whole they were most of a far
// lower creature's hit (2026-11-18, a GM, level 60 enchanter: a level 2
// bat and a hatchling hit him for 13-22, a top of 1.6 plus the caster's
// 31.7, where a tank took 1). Even, blue and red fights keep it whole (the
// balance's fits were made on them).
func (r meleeRoll) offsetShare(playerLevel int) float64 {
	if r.Level <= 0 || playerLevel <= r.Level || ConColor(playerLevel, r.Level) != ConGreen {
		return 1
	}
	return math.Pow(float64(r.Level)/float64(playerLevel), 1.52)
}

// softFloorLeast is the share of its floor a boosted creature's hit falls
// toward as a player's defence piles up past where its roll lands under the
// floor (softHit).
const softFloorLeast = 0.5

// softHit is one hit of the roll on the player as a creature whose class
// template boosts its melee lands it (NPC.softFloor), unrounded (petition
// 1289, a GM, 2026-11-08, of Bertoxxulous, Cazic-Thule and the other raid
// bosses: "Going from 2k to 3k ac made 0 change, exact minimum hits
// everytime. Damage always needs to hit within a window with a little
// randomness, and the scaling from 2k to 3k should work with diminishing
// returns"). Until then such a tank's every roll fell under the floor, and
// every hit was the floor times the template's melee_pct (1380% for
// Bertoxxulous). Now a roll under the floor is not the floor: it lands
// between the floor and softFloorLeast of it, the farther under the lower,
//
//	least + (floor - least) * width / (width + floor - roll)
//
// so each hit keeps its own figure, and AC past that point still takes off,
// ever less (at AC 2000 and AGI 400 a level 66 creature's hits are 73-93% of
// its floor, at AC 3000 68-80%). A roll at the floor or above is hitOn's.
func (r meleeRoll) softHit(p *Player, intn func(int) int) float64 {
	roll := r.varied(r.topOn(p)-r.Width+intn(r.Width+1), intn)
	f, w := float64(r.Floor), float64(max(r.Width, 1))
	if roll >= f {
		return roll
	}
	least := f * softFloorLeast
	return least + (f-least)*w/(w+f-roll)
}

// softRangeOn is the least and the most softHit lands on the player,
// rounded (#stats).
func (r meleeRoll) softRangeOn(p *Player) (lo, hi int) {
	low := func(int) int { return 0 }
	high := func(n int) int { return n - 1 }
	return max(int(math.Round(r.softHit(p, low))), 1), max(int(math.Round(r.softHit(p, high))), 1)
}

// softFloor says whether the NPC's melee on a player lands softHit's way: a
// creature whose class template boosts its melee (melee_pct above 100: the
// raid and dungeon bosses and theirs, whose floor times the boost was every
// hit on a well armoured tank), never a training dummy, whose floors are
// the reference server's, measured. Every other creature keeps the reference server's floor.
func (n *NPC) softFloor() bool {
	return n.Dummy == NotDummy && n.tmpl != nil && n.tmpl.MeleePct > 100
}

// npcMeleeOn is one melee hit of the NPC on the player as its class template
// makes it (meleeOut), before the balance's: the reference server's roll, or softHit's
// for a boosted creature, boosted before it is rounded so that a hit keeps
// its own figure.
func npcMeleeOn(npc *NPC, p *Player, intn func(int) int) int {
	return npcMeleeOf(npcMeleeRollOn(npc, p), npc, p, intn) // with the AC shelf and the AGI effectiveness (acagi.go)
}

// npcMeleeOf is npcMeleeOn of the roll r, the NPC's on the player.
func npcMeleeOf(r meleeRoll, npc *NPC, p *Player, intn func(int) int) int {
	if !npc.softFloor() {
		return npc.meleeOut(r.hitOn(p, intn))
	}
	return npc.stoodOut(max(1, int(math.Round(r.softHit(p, intn)*float64(npc.tmpl.MeleePct)/100)))) // laststand.go
}

// creatureRoll is the roll of a creature of the level: the floor half the
// level (the beach's Lv34 Desert Crab 17, Lv35 Gharial 18); the top, width
// and AC slope on the line through the two dummies measured whole, Lv45 and
// Lv55 (the top as level^1.52, the width level^0.81, the slope falling
// 0.00119 a level). A creature's roll above its floor was seen only twice
// (a crab's 19 and 45 on an enchanter, which the line allows), so the
// creatures' line is the dummies' until creatures are measured.
func creatureRoll(level int) meleeRoll {
	l := float64(max(level, 1))
	return meleeRoll{
		Floor:   (level + 1) / 2,
		Top:     182.6 * math.Pow(l/45, 1.52),
		Width:   int(math.Round(138 * math.Pow(l/45, 0.81))),
		ACSlope: min(max(0.1256-0.00119*(l-45), 0.08), 0.2),
		Level:   level,
	}
}

// dummyRolls is each dummy's roll by its level, measured. The Lv45 and Lv55
// Training Dummies are whole (the joint fit); the Lv50 and the Regular
// Dummies' tops and widths are fitted with the archetype terms held (12, 13
// and 5 hits above their floors); the Lv20-35 Training Dummies hit their
// floors on every character measured, the lowest-defended an enchanter of
// 167 AC (one 18 from the Lv35), so their tops are the Lv35's (62) scaled
// down as creatures' are, under the most those floors allow. A width or a
// slope of 0 is the creature line's at the level; a dummy level not here
// (the Lv60 Training Dummy, the Lv70 Boss Dummy) rolls as a creature of it.
var dummyRolls = map[DummyKind]map[int]meleeRoll{
	TrainingDummy: {
		20: {Floor: 8, Top: 26.4},
		25: {Floor: 10, Top: 37.2},
		30: {Floor: 12, Top: 49},
		35: {Floor: 14, Top: 62},
		45: {Floor: 24, Top: 182.6, Width: 138, ACSlope: 0.1256},
		50: {Floor: 21, Top: 134.1, Width: 119},
		55: {Floor: 30, Top: 247.8, Width: 162, ACSlope: 0.1137},
	},
	RegularDummy: {
		55: {Floor: 30, Top: 224.1, Width: 137, ACSlope: 0.1137},
		60: {Floor: 33, Top: 269},
	},
}

// npcMeleeRoll is the NPC's roll: a dummy's measured one, else a
// creature's of its level, with what its effects add to its STR and DEX
// (creatureMods, pet.go).
func npcMeleeRoll(npc *NPC) meleeRoll {
	c := creatureRoll(npc.Level)
	r, ok := dummyRolls[npc.Dummy][npc.Level]
	if !ok {
		if npc.Dummy == NotDummy {
			if l := npc.attackLevel(); l != npc.Level { // its effects' OFF mods (workbookmore.go)
				c = creatureRoll(l)
				c.Level = npc.Level // its con is its own level's (offsetShare)
			}
		}
		return c.withMods(npc.creatureMods())
	}
	if r.Width == 0 {
		r.Width = c.Width
	}
	if r.ACSlope == 0 {
		r.ACSlope = c.ACSlope
	}
	return r.withMods(npc.creatureMods())
}

// withMods is the roll with what an NPC's effects add to its STR and DEX, as
// a pet's effects move its own (petMeleeHit): STR raises the top and the
// floor by a tank's lines (offence.go), DEX the bottom by petDexShare of the
// width a point.
func (r meleeRoll) withMods(m StatMods) meleeRoll {
	if m.Str == 0 && m.Dex == 0 {
		return r
	}
	r.Top += offHighSTR * float64(m.Str)
	r.Floor += int(math.Floor(offFloorSTR * float64(m.Str)))
	r.Width = max(r.Width-int(math.Round(petDexShare*float64(m.Dex)*float64(r.Width))), 0)
	return r
}
