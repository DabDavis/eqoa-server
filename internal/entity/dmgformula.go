package entity

// The operator's damage formulas (combat.formula_file; docs/damage-formulas.md).
//
// The owner, 2026-11-13: "we have a damage formula we want to implement but
// want to keep it secret for now. without it being on the github also. we can
// add support for custom formula that is read of the VPS in a file". So the
// server carries only the support: a file the operator keeps on the box names
// formulas, one for each damage path (player_melee, npc_spell, ...: the
// <source>_<kind> table below, or <source> alone for every kind of that
// source), and where one is given its result replaces the built-in figure of
// that path's hit. It is read with the formula package's language (no I/O, no
// loops, bounded), compiled once, swapped in atomically.
//
// Every formula is given the built-in result as base (the figure that would
// have landed, every share of the balance taken), so a formula may adjust it
// or ignore it, and the inputs of the hit (levels, stats, weapon, spell,
// flags, a random number). A result that is NaN, infinite or negative falls
// back to base for that hit, logged at most once a minute per formula; a file
// that does not parse is refused whole (the formulas loaded before stay). The
// formulas' text is never logged, sent, audited or shown: a load logs their
// names, an error the line and column.
//
// What a formula does not replace: the steps that come after the figure on
// purpose (a creature held at 1 hit point by its boss moment takes nothing:
// deathhold.go; a training dummy takes nothing and fights back), and damage
// that is no combat hit (hazards, drowning, a boss moment's scripted blast, a
// guard's or a charmed creature's hit on another creature, a creature's hit on
// a pet or a mercenary).

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"math"
	"math/rand"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eqoa/server/internal/formula"
)

// dmgSource is who dealt a hit, the first half of a formula's name.
type dmgSource int

const (
	srcPlayer dmgSource = iota // a player's on a creature
	srcPvP                     // a player's (or its pet's) on a player: a duel or two flagged players
	srcNPC                     // a creature's on a player
	srcPet                     // a player's pet's on a creature
	srcMerc                    // a player's mercenary's on a creature
	nDmgSources
)

var dmgSourceNames = [nDmgSources]string{"player", "pvp", "npc", "pet", "merc"}

// dmgKind is what made the hit, the second half of a formula's name; its
// values are the damage number tags' (numbertags.go), which the formulas see
// as kind.
type dmgKind int

const (
	dkMelee   dmgKind = 1
	dkSpell   dmgKind = 2
	dkDoT     dmgKind = 3
	dkShield  dmgKind = 4
	dkProc    dmgKind = 5
	dkSpecial dmgKind = 6 // a creature template's special or kick
	nDmgKinds         = 7
)

var dmgKindNames = [nDmgKinds]string{"", "melee", "spell", "dot", "shield", "proc", "special"}

// dmgKindOf is a damage number's tag as a formula kind (a pet's or a merc's
// bit off; an untagged figure is melee).
func dmgKindOf(k numberKind) dmgKind {
	switch d := dmgKind(k &^ (numberByPet | numberByMerc)); d {
	case dkMelee, dkSpell, dkDoT, dkShield, dkProc:
		return d
	}
	return dkMelee
}

// dmgPathName is a formula's name: "<source>_<kind>".
func dmgPathName(s dmgSource, k dmgKind) string { return dmgSourceNames[s] + "_" + dmgKindNames[k] }

// dmgPathExists is whether the server has that path (npc_special is the
// creatures' alone).
func dmgPathExists(s dmgSource, k dmgKind) bool {
	return k >= dkMelee && k < nDmgKinds && (k != dkSpecial || s == srcNPC)
}

// DamageFormulaNames is every name a formula file may define: each path's,
// then each source's (for every kind of that source a path of its own does
// not cover).
func DamageFormulaNames() []string {
	var out []string
	for s := dmgSource(0); s < nDmgSources; s++ {
		for k := dkMelee; k < nDmgKinds; k++ {
			if dmgPathExists(s, k) {
				out = append(out, dmgPathName(s, k))
			}
		}
	}
	for s := dmgSource(0); s < nDmgSources; s++ {
		out = append(out, dmgSourceNames[s])
	}
	return out
}

func knownDamageFormula(name string) bool {
	for _, n := range DamageFormulaNames() {
		if n == name {
			return true
		}
	}
	return false
}

// dmgVars are the inputs a formula may read, in the order of their slots;
// each is read off the hit only when a loaded formula reads it.
// docs/damage-formulas.md describes each; a test holds the two equal.
var dmgVars = []struct {
	name string
	get  func(in *dmgIn) formula.Value
}{
	{"base", func(in *dmgIn) formula.Value { return num(in.base) }},
	{"base_pre", func(in *dmgIn) formula.Value {
		if in.stage.on {
			return num(in.stage.pre)
		}
		return num(in.base)
	}},
	{"raw", func(in *dmgIn) formula.Value { return num(in.raw) }},
	{"kind", func(in *dmgIn) formula.Value { return num(int(in.kind)) }},
	{"mode", func(in *dmgIn) formula.Value { return formula.String(in.attackMode()) }},
	{"pvp", func(in *dmgIn) formula.Value { return flag(in.src == srcPvP) }},
	{"duel", func(in *dmgIn) formula.Value { return flag(in.duel) }},
	{"ranged", func(in *dmgIn) formula.Value { return flag(in.ranged) }},
	{"by_pet", func(in *dmgIn) formula.Value { return flag(in.byPet) }},
	{"spell_id", func(in *dmgIn) formula.Value {
		if in.spell != nil {
			return num(in.spell.SpellID)
		}
		return num(in.spellID)
	}},
	{"spell_level", func(in *dmgIn) formula.Value {
		if in.spell != nil {
			return num(in.spell.Level)
		}
		return num(in.spellLevel)
	}},
	{"resist", func(in *dmgIn) formula.Value { return num(int(in.resist)) }},
	{"con", func(in *dmgIn) formula.Value { return num(sideLevel(in.dp, in.dn) - sideLevel(in.ap, in.an)) }},
	{"world", func(in *dmgIn) formula.Value { w, _ := in.place(); return num(w) }},
	{"instance", func(in *dmgIn) formula.Value { _, i := in.place(); return num(i) }},

	{"a_kind", func(in *dmgIn) formula.Value { return formula.String(in.attackerKind()) }},
	{"a_name", func(in *dmgIn) formula.Value { return formula.String(sideName(in.ap, in.an, in.src == srcMerc)) }},
	{"a_family", func(in *dmgIn) formula.Value { return formula.String(sideFamily(in.ap, in.an)) }},
	{"a_melee_pct", func(in *dmgIn) formula.Value { return num(sideMeleePct(in.ap, in.an)) }},
	{"a_race", func(in *dmgIn) formula.Value { return formula.String(sideRace(in.ap, in.an, in.src == srcMerc)) }},
	{"a_class", func(in *dmgIn) formula.Value { return num(sideClass(in.ap, in.an)) }},
	{"a_class_name", func(in *dmgIn) formula.Value { return formula.String(ClassName(sideClass(in.ap, in.an))) }},
	{"a_level", func(in *dmgIn) formula.Value { return num(sideLevel(in.ap, in.an)) }},
	{"a_offmod", func(in *dmgIn) formula.Value { off, _ := sideMods(in.ap, in.an); return num(off) }},
	{"a_defmod", func(in *dmgIn) formula.Value { _, def := sideMods(in.ap, in.an); return num(def) }},
	{"a_eff_level", func(in *dmgIn) formula.Value {
		off, _ := sideMods(in.ap, in.an)
		return num(sideLevel(in.ap, in.an) + off)
	}},
	{"a_effect_offmod", func(in *dmgIn) formula.Value { off, _ := sideEffectMods(in.ap, in.an); return num(off) }},
	{"a_effect_defmod", func(in *dmgIn) formula.Value { _, def := sideEffectMods(in.ap, in.an); return num(def) }},
	{"a_cm_offmod", func(in *dmgIn) formula.Value { off, _ := sideOwnMods(in.ap, in.an); return num(off) }},
	{"a_cm_defmod", func(in *dmgIn) formula.Value { _, def := sideOwnMods(in.ap, in.an); return num(def) }},
	{"a_cm_off_ranks", func(in *dmgIn) formula.Value { off, _ := sideCMRanks(in.ap); return num(off) }},
	{"a_cm_def_ranks", func(in *dmgIn) formula.Value { _, def := sideCMRanks(in.ap); return num(def) }},
	{"a_npc_row", func(in *dmgIn) formula.Value { return num(sideRow(in.an)) }},
	{"a_hp", func(in *dmgIn) formula.Value { return num(sideHP(in.ap, in.an)) }},
	{"a_maxhp", func(in *dmgIn) formula.Value { return num(sideMaxHP(in.ap, in.an)) }},
	{"a_power", func(in *dmgIn) formula.Value { return num(sidePower(in.ap, in.an)) }},
	{"a_maxpower", func(in *dmgIn) formula.Value { return num(sideMaxPower(in.ap, in.an)) }},
	{"a_str", attStat(StatStr)}, {"a_sta", attStat(StatSta)}, {"a_agi", attStat(StatAgi)}, {"a_dex", attStat(StatDex)},
	{"a_wis", attStat(StatWis)}, {"a_int", attStat(StatInt)}, {"a_cha", attStat(StatCha)}, {"a_ac", attStat(StatAC)},

	{"weapon_dmg", func(in *dmgIn) formula.Value {
		if in.ap == nil {
			return num(petWeapon(in.an))
		}
		dmg, _, _ := in.ap.meleeWeaponAt(in.weaponHit())
		return num(dmg)
	}},
	{"weapon_cond", func(in *dmgIn) formula.Value {
		if in.ap == nil {
			return num(min(petWeapon(in.an), 1)) // a pet's weapon never wears
		}
		_, cond, _ := in.ap.meleeWeaponAt(in.weaponHit())
		return formula.Number(cond)
	}},
	{"weapon_delay", func(in *dmgIn) formula.Value {
		if in.ap == nil {
			return num(0)
		}
		return formula.Number(in.ap.Swing.Delay.Seconds())
	}},
	{"two_handed", func(in *dmgIn) formula.Value {
		if in.ap == nil {
			return num(0)
		}
		_, _, two := in.ap.meleeWeaponAt(in.weaponHit())
		return flag(two)
	}},
	{"weapon_type", func(in *dmgIn) formula.Value { t, _ := in.weaponTypeOf(); return num(t) }},
	{"weapon_mismatch", func(in *dmgIn) formula.Value { _, m := in.weaponTypeOf(); return flag(m) }},
	{"weapon_kind", func(in *dmgIn) formula.Value { return formula.String(meleeKindName(in.weaponKind())) }},
	{"d_kind_resist", func(in *dmgIn) formula.Value { return num(sideKindResist(in.dp, in.dn, in.weaponKind())) }},
	{"d_kind_debuff_pct", func(in *dmgIn) formula.Value {
		k := in.weaponKind()
		if in.dp != nil || in.dn == nil || k == StatNone {
			return num(0)
		}
		t, _ := in.weaponTypeOf()
		return num(npcMeleeDebuffPct(in.dn, k, byte(max(t, 0)), time.Now()))
	}},
	{"d_kind_taken_pct", func(in *dmgIn) formula.Value {
		k := in.weaponKind()
		if in.dp != nil || in.dn == nil || k == StatNone || in.dn.tmpl == nil || in.dn.tmpl.kindTaken == nil {
			return num(100)
		}
		if pct, ok := in.dn.tmpl.kindTaken[k]; ok {
			return num(pct)
		}
		return num(100)
	}},
	{"ranged_weapon_dmg", func(in *dmgIn) formula.Value {
		if in.ap == nil {
			return num(0)
		}
		return num(in.ap.Gear.RangedDamage)
	}},
	{"ranged_weapon_type", func(in *dmgIn) formula.Value {
		if in.ap == nil {
			return num(0)
		}
		return num(in.ap.Gear.RangedType)
	}},
	{"projectiles", func(in *dmgIn) formula.Value { return num(in.shotArrows()) }},
	{"arrow", func(in *dmgIn) formula.Value { return num(in.arrow) }},

	{"d_kind", func(in *dmgIn) formula.Value { return formula.String(in.defenderKind()) }},
	{"d_name", func(in *dmgIn) formula.Value { return formula.String(sideName(in.dp, in.dn, false)) }},
	{"d_family", func(in *dmgIn) formula.Value { return formula.String(sideFamily(in.dp, in.dn)) }},
	{"d_race", func(in *dmgIn) formula.Value { return formula.String(sideRace(in.dp, in.dn, false)) }},
	{"d_class", func(in *dmgIn) formula.Value { return num(sideClass(in.dp, in.dn)) }},
	{"d_class_name", func(in *dmgIn) formula.Value { return formula.String(ClassName(sideClass(in.dp, in.dn))) }},
	{"d_level", func(in *dmgIn) formula.Value { return num(sideLevel(in.dp, in.dn)) }},
	{"d_offmod", func(in *dmgIn) formula.Value { off, _ := sideMods(in.dp, in.dn); return num(off) }},
	{"d_defmod", func(in *dmgIn) formula.Value { _, def := sideMods(in.dp, in.dn); return num(def) }},
	{"d_eff_level", func(in *dmgIn) formula.Value {
		_, def := sideMods(in.dp, in.dn)
		return num(sideLevel(in.dp, in.dn) + def)
	}},
	{"d_effect_offmod", func(in *dmgIn) formula.Value { off, _ := sideEffectMods(in.dp, in.dn); return num(off) }},
	{"d_effect_defmod", func(in *dmgIn) formula.Value { _, def := sideEffectMods(in.dp, in.dn); return num(def) }},
	{"d_cm_offmod", func(in *dmgIn) formula.Value { off, _ := sideOwnMods(in.dp, in.dn); return num(off) }},
	{"d_cm_defmod", func(in *dmgIn) formula.Value { _, def := sideOwnMods(in.dp, in.dn); return num(def) }},
	{"d_cm_off_ranks", func(in *dmgIn) formula.Value { off, _ := sideCMRanks(in.dp); return num(off) }},
	{"d_cm_def_ranks", func(in *dmgIn) formula.Value { _, def := sideCMRanks(in.dp); return num(def) }},
	{"d_npc_row", func(in *dmgIn) formula.Value { return num(sideRow(in.dn)) }},
	{"d_hp", func(in *dmgIn) formula.Value { return num(sideHP(in.dp, in.dn)) }},
	{"d_maxhp", func(in *dmgIn) formula.Value { return num(sideMaxHP(in.dp, in.dn)) }},
	{"d_power", func(in *dmgIn) formula.Value { return num(sidePower(in.dp, in.dn)) }},
	{"d_maxpower", func(in *dmgIn) formula.Value { return num(sideMaxPower(in.dp, in.dn)) }},
	{"d_defence", func(in *dmgIn) formula.Value {
		if in.dp == nil && in.dn != nil {
			return formula.Number(targetDefence(in.dn))
		}
		return num(0)
	}},
	{"d_dummy", func(in *dmgIn) formula.Value {
		if in.dp == nil && in.dn != nil {
			return num(int(in.dn.Dummy))
		}
		return num(0)
	}},
	{"d_str", defStat(StatStr)}, {"d_sta", defStat(StatSta)}, {"d_agi", defStat(StatAgi)}, {"d_dex", defStat(StatDex)},
	{"d_wis", defStat(StatWis)}, {"d_int", defStat(StatInt)}, {"d_cha", defStat(StatCha)}, {"d_ac", defAC},
	{"d_fr", defStat(StatFR)}, {"d_cr", defStat(StatCR)}, {"d_pr", defStat(StatPR)}, {"d_dr", defStat(StatDR)},
	{"d_lr", defStat(StatLR)}, {"d_ar", defStat(StatAR)},

	{"owner_level", func(in *dmgIn) formula.Value {
		if in.owner == nil {
			return num(0)
		}
		return num(in.owner.Level)
	}},
	{"owner_class", func(in *dmgIn) formula.Value {
		if in.owner == nil {
			return num(-1)
		}
		return num(in.owner.Class)
	}},
	{"owner_class_name", func(in *dmgIn) formula.Value {
		if in.owner == nil {
			return formula.String("")
		}
		return formula.String(ClassName(in.owner.Class))
	}},
}

func num(n int) formula.Value { return formula.Number(float64(n)) }

func flag(b bool) formula.Value {
	if b {
		return formula.Number(1)
	}
	return formula.Number(0)
}

// The kinds a side may be.
const (
	kindPlayer   = "player"
	kindCreature = "creature"
	kindPet      = "pet"
	kindMerc     = "merc"
)

func (in *dmgIn) attackerKind() string {
	switch {
	case in.src == srcMerc:
		return kindMerc
	case in.src == srcPet || in.byPet:
		return kindPet
	case in.ap != nil:
		return kindPlayer
	}
	return kindCreature
}

func (in *dmgIn) defenderKind() string {
	switch {
	case in.dp != nil:
		return kindPlayer
	case in.dn != nil && in.dn.Owner != 0:
		return kindPet
	}
	return kindCreature
}

func sideName(p *Player, n *NPC, preferNPC bool) string {
	if n != nil && (p == nil || preferNPC) {
		return n.Name
	}
	if p != nil {
		return p.Name
	}
	return ""
}

// sideFamily is a creature's family key: the class template it fights by
// (classtemplate.go), "" for none and for a player.
func sideFamily(p *Player, n *NPC) string {
	if p == nil && n != nil {
		return n.TemplateName()
	}
	return ""
}

// sideMeleePct is a creature's class template's melee_pct, the percent the
// built-in multiplies its melee hits by (classtemplate.go meleeOut); 100 for a
// creature of no template, a player and a merc. A charmed creature keeps its own
// template's: owner_level tells it from a wild one.
func sideMeleePct(p *Player, n *NPC) int {
	if p != nil || n == nil || n.tmpl == nil {
		return 100
	}
	return n.tmpl.MeleePct
}

// sideRace is a player's race's name (RaceName), a creature's race as its
// row has it (npcs.race).
func sideRace(p *Player, n *NPC, preferNPC bool) string {
	if n != nil && (p == nil || preferNPC) {
		return n.Race
	}
	if p != nil {
		return RaceName(p.Race)
	}
	return ""
}

func sideClass(p *Player, n *NPC) int {
	switch {
	case p != nil:
		return p.Class
	case n != nil:
		return n.Class
	}
	return -1
}

func sideLevel(p *Player, n *NPC) int {
	switch {
	case p != nil:
		return p.Level
	case n != nil:
		return n.Level
	}
	return 0
}

// sideMods is a side's OFF and DEF mods (workbookmore.go): a player's from
// its effects, a creature's its own.
func sideMods(p *Player, n *NPC) (off, def int) {
	switch {
	case p != nil:
		return p.Mods.OffMod, p.Mods.DefMod
	case n != nil:
		return n.OffMod, n.DefMod
	}
	return 0, 0
}

// sideEffectMods is a side's OFF and DEF mods from its effects alone: a
// player's (sideMods' too), a creature's what its effects add (its OffMod and
// DefMod, sideMods', are its level's estimate: world.go NPCOffMod).
func sideEffectMods(p *Player, n *NPC) (off, def int) {
	switch {
	case p != nil:
		return p.Mods.OffMod, p.Mods.DefMod
	case n != nil:
		m := n.effectMods()
		return m.OffMod, m.DefMod
	}
	return 0, 0
}

// sideCMMods is the OFF and DEF MOD a player's bought masteries give
// (CMEffects' OFF MOD and DEF MOD rows: cmbuy.go), 0 for a creature.
func sideCMMods(p *Player) (off, def int) {
	if p == nil {
		return 0, 0
	}
	return p.CMEffects[cmSlotOff], p.CMEffects[cmSlotDef]
}

// sideRow is a creature's npcs row (row: its own, or a copy's row; 0 for a
// copy of none), 0 for no creature.
func sideRow(n *NPC) int {
	if n == nil {
		return 0
	}
	return int(n.row())
}

// place is the hit's world and instance: the defender's (a player's before a
// creature's), else the attacker's.
func (in *dmgIn) place() (world, instance int) {
	switch {
	case in.dp != nil:
		return int(in.dp.World), int(in.dp.Instance)
	case in.dn != nil:
		return int(in.dn.World), int(in.dn.Instance)
	case in.ap != nil:
		return int(in.ap.World), int(in.ap.Instance)
	case in.an != nil:
		return int(in.an.World), int(in.an.Instance)
	}
	return 0, 0
}

// isRangedAttackType is whether an attack type is a ranged weapon's (7 a
// bow, 9 a crossbow, 10 thrown: workbookmore.go equipCodes).
func isRangedAttackType(t int) bool { return t == 7 || t == 9 || t == 10 }

// Only a melee swing uses the round's hand. An unrelated spell or shot
// must not inherit the last swing's secondary weapon or fist.
func (in *dmgIn) weaponHit() int {
	if in.ap != nil && in.kind == dkMelee && !in.ranged {
		return in.ap.RoundHits
	}
	return 0
}

// weaponTypeOf is the attack type of the weapon the hit's branch used: a
// bow's shot the ranged slot's item's (its hand's weapon's when the slot's
// item has none); any other hit the hand's whose hit it is, as the built-in
// routes it (handType: the off hand's every second hit of a round, a ranged
// weapon's when it is the one that swings). A melee hit whose weapon is a
// ranged one's is unknown (-1), with mismatch set. 0 for no player attacker.
func (in *dmgIn) weaponTypeOf() (t int, mismatch bool) {
	p := in.ap
	if p == nil {
		return 0, false
	}
	if in.ranged {
		if p.Gear.RangedType != 0 {
			return p.Gear.RangedType, false
		}
		return int(p.handType(in.weaponHit())), false
	}
	t = int(p.handType(in.weaponHit()))
	if in.kind == dkMelee && isRangedAttackType(t) {
		return -1, true
	}
	return t, false
}

// weaponKind is the typed melee resist weapon_type routes to: a type's
// (meleeKindOf: 1-2 slash, 5-7, 9, 10 pierce, the rest blunt; a bow's shot
// pierce), a player's bare hands blunt; StatNone for an unknown type and for
// no player attacker.
func (in *dmgIn) weaponKind() Stat {
	t, _ := in.weaponTypeOf()
	if in.ap == nil || t < 0 {
		return StatNone
	}
	if in.ranged {
		return StatPierce
	}
	return meleeKindOf(byte(t))
}

func meleeKindName(k Stat) string {
	switch k {
	case StatSlash:
		return "slash"
	case StatPierce:
		return "pierce"
	case StatBlunt:
		return "blunt"
	}
	return ""
}

// sideKindResist is a side's typed melee resist of the kind (its effects'
// Slash, Pierce or Blunt: a debuff's negative), 0 for none.
func sideKindResist(p *Player, n *NPC, k Stat) int {
	var m StatMods
	switch {
	case p != nil:
		m = p.Mods
	case n != nil:
		m = n.effectMods()
	default:
		return 0
	}
	switch k {
	case StatSlash:
		return m.Slash
	case StatPierce:
		return m.Pierce
	case StatBlunt:
		return m.Blunt
	}
	return 0
}

// attackMode is the hit's kind of attack: "ranged" for a bow's shot, else
// its kind's name (melee, spell, dot, shield, proc, special).
func (in *dmgIn) attackMode() string {
	if in.ranged {
		return "ranged"
	}
	return dmgKindNames[in.kind]
}

// shotArrows is the shot's arrows: the caller's count, or the attacker's
// swing's (shotArrows) for a shot run once; 0 for no shot.
func (in *dmgIn) shotArrows() int {
	switch {
	case in.arrows > 0:
		return in.arrows
	case in.ranged && in.ap != nil:
		return shotArrows(in.ap)
	}
	return 0
}

// sideCMRanks is how many of a player's bought mastery ranks give OFF MOD and
// DEF MOD (Player.CMOffRanks, CMDefRanks), 0 for a creature.
func sideCMRanks(p *Player) (off, def int) {
	if p == nil {
		return 0, 0
	}
	return p.CMOffRanks, p.CMDefRanks
}

func sideHP(p *Player, n *NPC) int {
	switch {
	case p != nil:
		return p.HP
	case n != nil:
		return n.HP
	}
	return 0
}

func sideMaxHP(p *Player, n *NPC) int {
	switch {
	case p != nil:
		return p.MaxHPNow()
	case n != nil:
		return n.MaxHP
	}
	return 0
}

func sidePower(p *Player, n *NPC) int {
	switch {
	case p != nil:
		return p.Power
	case n != nil:
		return n.Power
	}
	return 0
}

func sideMaxPower(p *Player, n *NPC) int {
	switch {
	case p != nil:
		return p.MaxPowerNow()
	case n != nil:
		return n.MaxPower
	}
	return 0
}

// sideStat is a stat as the client sees it (StatNow) for a player; for a
// creature, which has no stats of its own, what its effects add.
func sideStat(p *Player, n *NPC, s Stat) int {
	switch {
	case p != nil:
		return p.StatNow(s)
	case n != nil && n.sheet != nil && petSheetStat(s):
		return n.petStat(s) // a petstats pet's own, with what its effects add (petstats.go)
	case n != nil:
		m := n.effectMods()
		switch s {
		case StatStr:
			return m.Str
		case StatSta:
			return m.Sta
		case StatAgi:
			return m.Agi
		case StatDex:
			return m.Dex
		case StatWis:
			return m.Wis
		case StatInt:
			return m.Int
		case StatCha:
			return m.Cha
		case StatAC:
			return m.AC
		case StatFR:
			return m.FR
		case StatCR:
			return m.CR
		case StatPR:
			return m.PR
		case StatDR:
			return m.DR
		case StatLR:
			return m.LR
		case StatAR:
			return m.AR
		}
	}
	return 0
}

func attStat(s Stat) func(in *dmgIn) formula.Value {
	return func(in *dmgIn) formula.Value { return num(sideStat(in.ap, in.an, s)) }
}

func defStat(s Stat) func(in *dmgIn) formula.Value {
	return func(in *dmgIn) formula.Value { return num(in.defenderStat(s)) }
}

// defAC is the defender's AC, 0 on a hit whose AC is taken off after the
// formula (dmgIn.noAC).
func defAC(in *dmgIn) formula.Value {
	if in.noAC {
		return num(0)
	}
	return num(in.defenderStat(StatAC))
}

// dmgVarIndex is an input's slot by its name.
var dmgVarIndex = func() map[string]int {
	m := make(map[string]int, len(dmgVars))
	for i, v := range dmgVars {
		m[v.name] = i
	}
	return m
}()

// dmgVarsYield are the inputs added after formula files were in use
// (2026-11-15): a step an older file names as one of them takes the name
// over (formula.Compiler.Yield), so the file loads and gives what it did.
var dmgVarsYield = map[string]bool{
	"base_pre": true, "world": true, "instance": true,
	"a_effect_offmod": true, "a_effect_defmod": true, "a_cm_offmod": true, "a_cm_defmod": true, "a_npc_row": true,
	"d_effect_offmod": true, "d_effect_defmod": true, "d_cm_offmod": true, "d_cm_defmod": true, "d_npc_row": true,
	"weapon_type": true, "ranged_weapon_dmg": true, "ranged_weapon_type": true, "projectiles": true,
	"weapon_mismatch": true, "weapon_kind": true, "d_kind_resist": true, "d_kind_debuff_pct": true, "d_kind_taken_pct": true,
	"arrow": true, "a_cm_off_ranks": true, "a_cm_def_ranks": true, "d_cm_off_ranks": true, "d_cm_def_ranks": true,
	"a_melee_pct": true, // added 2027-01-01
}

// DamageFormulaVars is every input's name, in order (the docs' test).
func DamageFormulaVars() []string {
	out := make([]string, len(dmgVars))
	for i, v := range dmgVars {
		out[i] = v.name
	}
	return out
}

// formulaRand is the formulas' draws: the server's own random source; a
// test's to fix (a formula.Forced replays a vector).
var formulaRand formula.Rand = formula.RandSource{Float64: rand.Float64, NormFloat64: rand.NormFloat64}

// maxFormulaDamage bounds a formula's result (a finite but absurd figure is
// held here rather than overflowing an int downstream).
const maxFormulaDamage = 1_000_000_000

// dmgIn is one hit's inputs. ap/an are the attacker as a player or an NPC
// (a merc both: its body's stats and its NPC; a pet its NPC), dp/dn the
// defender's; owner a pet's or a merc's.
type dmgIn struct {
	src                 dmgSource
	kind                dmgKind
	base                int
	ap                  *Player
	an                  *NPC
	dp                  *Player
	dn                  *NPC
	owner               *Player
	raw                 int // the path's figure before the balance's shares (the caller's; base when the path has none)
	spell               *CastSpell
	spellID, spellLevel int
	resist              Stat
	ranged, duel, byPet bool
	mitigated           int // what a mitigation took off base before (the shadow log's alone)
	stage               dmgStage
	noAC                bool // d_ac is 0: the AC comes off after the formula (k1000.go)
	// arrow is this run's arrow of a bow's shot (1, 2), arrows the shot's
	// count; 0 for a shot run once on the whole and for no shot
	arrow, arrows int
}

// balanceSpellID is the spell whose damage this is, for the balance's class
// share (balance.go spellDealtLocked): the cast's, else a tick's; 0 for none.
func (fi *dmgIn) balanceSpellID() int {
	if fi.spell != nil {
		return fi.spell.SpellID
	}
	return fi.spellID
}

// dmgStage is what a path does to the built-in figure after its balance's
// shares: a creature's melee on a player (systems.go npcAttackPlayer) takes
// the player's mitigation off (workbook.go), a PvP hit (duel.go
// duelHurtAtLocked) a melee hit's mitigation and adds a flag carrier's
// wounds (ctfflag.go). on: the path has the stage; pre the built-in figure
// before it; mit the mitigation as it stood before the hit spent any; ctfPct
// the wounds' share. formulaBefore: the formula stands before the stage (a
// creature's melee: its figure goes through the mitigation, live, once), else
// after it (PvP: its figure lands as it is).
type dmgStage struct {
	on            bool
	formulaBefore bool
	pre           int
	mit           mitSnap
	ctfPct        int
}

// preview is a formula's figure n as it would land: through the stage's
// steps for a formula that stands before them, from the state captured
// before the hit (nothing is spent, broken, logged or drawn); n for one that
// stands after them.
func (s *dmgStage) preview(n int) int {
	if !s.on || !s.formulaBefore {
		return n
	}
	return ctfWounded(s.mit.take(n), s.ctfPct)
}

// steps names the stage's steps for the shadow log ("" for none).
func (s *dmgStage) steps() string {
	switch {
	case !s.on:
		return ""
	case s.mit.on && s.ctfPct > 0:
		return "mitigation+ctf"
	case s.mit.on:
		return "mitigation"
	case s.ctfPct > 0:
		return "ctf"
	}
	return "none"
}

// dmgEntry is one loaded formula.
type dmgEntry struct {
	name string
	prog *formula.Program

	failMu     sync.Mutex
	failLogged time.Time
	failQuiet  int
}

// dmgFormulaSet is one load of the file: a formula for each path, a path
// with none of its own taking its source's.
type dmgFormulaSet struct {
	paths  [nDmgSources][nDmgKinds]*dmgEntry
	names  []string
	tables int
	// hash is the file's SHA-256, its first 16 hex digits; version what the
	// file says it is (version:, "" none): both recorded in each shadow line
	hash, version string
	// ranged is what a bow's shot of a player's on a creature takes of the
	// formulas (options: ranged:)
	ranged rangedMode
	// pets is options: pets: formula (petformula.go)
	pets bool
}

// rangedMode is the file's options: ranged: word.
type rangedMode int

const (
	rangedWholeSwing rangedMode = iota // swing (the default, and a file that says nothing): once on the whole shot, as before 2026-11-15
	rangedPerArrow                     // arrow: once for each arrow of the shot (player_melee alone)
	rangedBuiltin                      // builtin: a shot keeps the built-in figure; no formula runs on it, nothing is shadowed
)

var rangedModeWords = map[string]rangedMode{"swing": rangedWholeSwing, "arrow": rangedPerArrow, "builtin": rangedBuiltin}

// dmgFileOption is the options a formula file may give, and their words.
func dmgFileOption(name, value string) bool {
	switch name {
	case "ranged":
		_, ok := rangedModeWords[value]
		return ok
	case "pets":
		return value == petsBuiltin || value == petsFormula
	}
	return false
}

// dmgFormulaState is the World's: the set in use (nil: the built-in
// everywhere), and the file it came from.
type dmgFormulaState struct {
	set atomic.Pointer[dmgFormulaSet]

	mu      sync.Mutex // the file's fields; a load at a time
	path    string
	modTime time.Time
	size    int64
	missing bool // the last look found no file (logged once)

	mode   atomic.Int32 // a FormulaMode (dmgshadow.go): what a loaded formula does
	shadow atomic.Pointer[dmgShadow]
}

// dmgRun is a run's scratch (the hit, its slots: the inputs, then the
// steps; the env), reused so that a hit allocates nothing.
type dmgRun struct {
	in  dmgIn
	v   []formula.Value
	env formula.Env
}

var dmgScratch = sync.Pool{New: func() any {
	return &dmgRun{v: make([]formula.Value, len(dmgVars)+formula.MaxSteps)}
}}

// formulaDamage is a hit's damage: base, the built-in figure, unless the
// operator's file has a formula for its path and the formula mode is live
// (dmgshadow.go), whose result it is then (base again when that run fails).
// In shadow mode the formula is run and its figure recorded beside base in
// the private shadow log, and base lands. Cheap when no formula is loaded:
// one atomic load.
func (w *World) formulaDamage(base int, in dmgIn) int {
	x, rec := w.formulaBegin(base, &in)
	w.formulaFinish(rec, x, mitSnap{})
	if in.src == srcNPC && in.dp != nil && in.kind != dkMelee {
		// a creature's hit other than its melee (which meets every mitigation:
		// npcMeleeOnPlayerLocked) meets its mitigations of every hit (workbook.go
		// mitigateAllLocked: Forest's Might, Heirloom petition 2716)
		now := time.Now()
		x = w.mitigateAllLocked(in.dp, x, now)
		x = w.mitigateIncomingLocked(in.dp, x, now) // last (a PvP hit's: duel.go)
	}
	return x
}

// formulaBegin is formulaDamage's first half, for a path whose formula
// stands before a stage of its own (dmgStage.formulaBefore: a creature's melee
// on a player, before the mitigation): the figure to go on with (live: the
// formula's; else base) and, in shadow, the record, which formulaFinish
// completes with what landed once the stage has run (nil when there is
// none). A bow's shot under the file's ranged: builtin is left alone.
func (w *World) formulaBegin(base int, in *dmgIn) (int, *shadowRec) {
	return w.formulaBeginOn(w.formulaSnap(), base, in)
}

// dmgSnap is the formula set and the mode as one hit reads them, once: a
// reload or a switch while the hit is resolved (between a shot's arrows)
// does not reach it.
type dmgSnap struct {
	set  *dmgFormulaSet
	mode FormulaMode
}

// formulaSnap is the set and the mode now.
func (w *World) formulaSnap() dmgSnap {
	return dmgSnap{set: w.dmgf.set.Load(), mode: FormulaMode(w.dmgf.mode.Load())}
}

// live is whether a formula of the snapshot sets the path's figure.
func (sn dmgSnap) live(src dmgSource, kind dmgKind) bool {
	return sn.set != nil && sn.mode == FormulaLive && sn.set.paths[src][kind] != nil
}

// ranged is what the snapshot's file makes of a bow's shot.
func (sn dmgSnap) ranged() rangedMode {
	if sn.set == nil {
		return rangedWholeSwing
	}
	return sn.set.ranged
}

// formulaBeginOn is formulaBegin on a snapshot taken before.
func (w *World) formulaBeginOn(sn dmgSnap, base int, in *dmgIn) (int, *shadowRec) {
	set := sn.set
	if set == nil {
		return base, nil
	}
	e := set.paths[in.src][in.kind]
	if e == nil {
		return base, nil
	}
	if in.ranged && set.ranged == rangedBuiltin {
		// the file leaves bow shots on the built-in figure: no run; in shadow
		// a line saying so, so that every shot is counted (a fallback)
		if sn.mode == FormulaShadow {
			return base, w.shadowRun(set, e, base, in, FallbackRangedBuiltin)
		}
		return base, nil
	}
	switch sn.mode {
	case FormulaLive:
		return e.apply(base, in), nil
	case FormulaShadow:
		return base, w.shadowRun(set, e, base, in, "")
	}
	return base, nil
}

// apply runs the formula on the hit.
func (e *dmgEntry) apply(base int, hit *dmgIn) int {
	r := dmgScratch.Get().(*dmgRun)
	defer dmgScratch.Put(r)
	x, err := e.runOn(r, base, hit, formulaRand)
	if err != nil {
		e.failed(err)
		return base
	}
	return x
}

// runOn runs the formula on the hit in r's scratch with the draws rnd: the
// figure rounded and held at maxFormulaDamage, or the run's error. r keeps
// the inputs the formula read and its steps' values.
func (e *dmgEntry) runOn(r *dmgRun, base int, hit *dmgIn, rnd formula.Rand) (int, error) {
	r.in = *hit
	r.in.base = base
	for _, i := range e.prog.Uses() {
		r.v[i] = dmgVars[i].get(&r.in)
	}
	r.env = formula.Env{V: r.v, Rand: rnd}
	x, err := e.prog.Run(&r.env)
	if err != nil {
		return base, err
	}
	return int(math.Round(math.Min(x, maxFormulaDamage))), nil
}

// failed logs a formula's failed run, at most once a minute (with how many
// it kept quiet), naming the formula and the part and kind of the mistake,
// never its text or a value.
func (e *dmgEntry) failed(err error) {
	e.failMu.Lock()
	defer e.failMu.Unlock()
	now := time.Now()
	if !e.failLogged.IsZero() && now.Sub(e.failLogged) < time.Minute {
		e.failQuiet++
		return
	}
	log.Printf("Damage formula %s: %v; the built-in figure used (%d more since the last line)", e.name, err, e.failQuiet)
	e.failLogged, e.failQuiet = now, 0
}

// SetDamageFormulaFile names the formula file (combat.formula_file; "" for
// none) and loads it. A file that is missing or does not parse leaves the
// built-in figures (logged); the server starts either way.
func (w *World) SetDamageFormulaFile(path string) {
	w.dmgf.mu.Lock()
	w.dmgf.path = strings.TrimSpace(path)
	w.dmgf.modTime, w.dmgf.size, w.dmgf.missing = time.Time{}, 0, false
	w.dmgf.mu.Unlock()
	if w.dmgf.path == "" {
		w.dmgf.set.Store(nil)
		return
	}
	if _, err := w.ReloadDamageFormulas(); err != nil {
		log.Printf("Damage formulas: %v; the built-in figures are used", err)
	}
}

// ReloadDamageFormulas reads the formula file again (the GM panel's
// reload_formulas, and the watcher at a change). It returns the names of
// the formulas now in use. A file that does not parse is refused whole and
// the formulas in use stay; a file that is gone leaves the built-in figures.
// Neither the error nor the log carries a formula's text.
func (w *World) ReloadDamageFormulas() ([]string, error) {
	w.dmgf.mu.Lock()
	defer w.dmgf.mu.Unlock()
	return w.loadDamageFormulasLocked()
}

// errNoFormulaFile is a reload with no combat.formula_file set.
var errNoFormulaFile = errors.New("no combat.formula_file is set")

func (w *World) loadDamageFormulasLocked() ([]string, error) {
	st := &w.dmgf
	if st.path == "" {
		return nil, errNoFormulaFile
	}
	fi, err := os.Stat(st.path)
	if err != nil {
		st.modTime, st.size = time.Time{}, 0
		if st.set.Swap(nil) != nil || !st.missing {
			log.Printf("Damage formulas: the file cannot be read (%v); the built-in figures are used", errors.Unwrap(err))
		}
		st.missing = true
		return nil, fmt.Errorf("the formula file cannot be read: %v", errors.Unwrap(err))
	}
	st.missing = false
	st.modTime, st.size = fi.ModTime(), fi.Size()
	if fi.Size() > formula.MaxFileSize {
		log.Printf("Damage formulas: the file is larger than %d bytes, refused; the formulas in use stay", formula.MaxFileSize)
		return nil, fmt.Errorf("the formula file is larger than %d bytes", formula.MaxFileSize)
	}
	data, err := os.ReadFile(st.path)
	if err != nil {
		return nil, fmt.Errorf("the formula file cannot be read: %v", errors.Unwrap(err))
	}
	set, errs := compileDamageFormulas(data)
	if len(errs) > 0 {
		for _, e := range errs {
			log.Printf("Damage formulas: %v", e)
		}
		log.Printf("Damage formulas: the file has %d mistake(s), refused; the formulas in use stay", len(errs))
		return nil, fmt.Errorf("the formula file has %d mistake(s), refused (the first: %v); the formulas in use stay", len(errs), errs[0])
	}
	st.set.Store(set)
	log.Printf("Damage formulas loaded: %d (%s), %d table(s), file %s%s", len(set.names), strings.Join(set.names, ", "), set.tables,
		set.hash, map[bool]string{true: ", version " + set.version}[set.version != ""])
	return set.names, nil
}

// compileDamageFormulas compiles a file's text into a set.
func compileDamageFormulas(data []byte) (*dmgFormulaSet, []error) {
	progs, tables, meta, errs := formula.ParseFileMeta(data, knownDamageFormula, dmgVarIndex, dmgVarsYield, dmgFileOption)
	if len(errs) > 0 {
		return nil, errs
	}
	sum := sha256.Sum256(data)
	set := &dmgFormulaSet{names: formula.Names(progs), tables: tables, hash: hex.EncodeToString(sum[:8]), version: meta.Version,
		ranged: rangedModeWords[meta.Options["ranged"]], pets: meta.Options["pets"] == petsFormula}
	byName := map[string]*dmgEntry{}
	for name, p := range progs {
		if p.Slots() > len(dmgVars)+formula.MaxSteps {
			return nil, []error{fmt.Errorf("%s: more slots than a run has", name)}
		}
		byName[name] = &dmgEntry{name: name, prog: p}
	}
	for s := dmgSource(0); s < nDmgSources; s++ {
		for k := dkMelee; k < nDmgKinds; k++ {
			if !dmgPathExists(s, k) {
				continue
			}
			if e := byName[dmgPathName(s, k)]; e != nil {
				set.paths[s][k] = e
			} else {
				set.paths[s][k] = byName[dmgSourceNames[s]] // nil when neither
			}
		}
	}
	set.coverPets()
	return set, nil
}

// damageFormulaChanged is whether the file's modification time or size is
// not what the last load saw (or it came or went).
func (w *World) damageFormulaChanged() bool {
	st := &w.dmgf
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.path == "" {
		return false
	}
	fi, err := os.Stat(st.path)
	if err != nil {
		return !st.missing
	}
	return st.missing || !fi.ModTime().Equal(st.modTime) || fi.Size() != st.size
}

// DamageFormulaWatchEvery is how often the watcher looks at the file.
const DamageFormulaWatchEvery = time.Second

// WatchDamageFormulas reloads the formula file when it changes (its
// modification time or size), looking every DamageFormulaWatchEvery until
// stop closes. A stat a second, off the tick: the tick never touches the
// file.
func (w *World) WatchDamageFormulas(stop <-chan struct{}) {
	t := time.NewTicker(DamageFormulaWatchEvery)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			if w.damageFormulaChanged() {
				if _, err := w.ReloadDamageFormulas(); err != nil && !errors.Is(err, errNoFormulaFile) {
					log.Printf("Damage formulas: reload at a change: %v", err)
				}
			}
		}
	}
}

// DamageFormulaStatus is what the GM panel may show: the names in use, never
// a formula's text.
func (w *World) DamageFormulaStatus() (configured bool, names []string) {
	w.dmgf.mu.Lock()
	configured = w.dmgf.path != ""
	w.dmgf.mu.Unlock()
	if set := w.dmgf.set.Load(); set != nil {
		names = append(names, set.names...)
	}
	return configured, names
}
