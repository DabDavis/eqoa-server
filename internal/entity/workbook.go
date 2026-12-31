package entity

import (
	"fmt"
	"log"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/eqoa/server/internal/session"
)

// workbook.go — the mechanics EQOAEmu's spell workbook uses that the lines
// never did (spelljson.go reads them into a SpellDef; the user's "workbook
// wins", 2026-11-01). Each rule here acts on a spell read from the workbook's
// effects alone, so a spell read from its line is as it was.
//
//   - A resist: a harmful effect with a resist basis may be resisted by the
//     creature it lands on, wholly (effects of one workbook EffectID
//     together). No creature has resists of its own, so the chance is the one
//     the server's creatures already resist a proc by (proc.go): 5% against
//     a caster of its level, 3 more a level it is above the caster, at most
//     75%, less what resist debuffs of that kind on it take off (enchanter.go's
//     rule, by kind); a dummy never resists (dummy.go's measured hits), a
//     charm keeps its own roll (charm.go) and a hold or a slow the con's
//     (root.go). On a player (a templated creature's spell, classtemplate.go)
//     the player's resist of that kind takes its share (resist.go). Ours: the
//     workbook says only "Can resist up to a cap %".
//   - Ticks: the workbook's legend, "HoT and PoT tick twice on first effect
//     and every 6seconds after", is not followed (jibrish, 2026-12-08, Live
//     petition 5964: every tick lands once, the first at once only with no
//     heal over time on the bearer; hot.go). Until then a workbook heal's or
//     power's first tick landed twice. A damage over time's first tick lands
//     once, then one every 6 s (Heirloom petition 3353, Strangling Hold: "it
//     hits 3 times immediately then ticks a DoT"). A recast over one still
//     ticking keeps its next tick (refreshNPCDoT, cast.go).
//   - Dispel on cast: what lasts ends when its bearer begins a cast. Dispel
//     on contact: when its bearer is hit in melee or a harmful spell lands on
//     it (a player by a creature's hit; a creature by any hit or hostile act,
//     updateAggro). Either, the parts the workbook marks alone (the user,
//     2026-11-01: "yes only end the marked part"): the rest of the effect
//     stays and runs to its time (parts.go), one whose every lasting part is
//     marked ending whole. A run speed on a player ends at neither as such:
//     only at a harmful cast (petition 1067), and at its bearer's own hit in
//     place of a hit taken (petition 1109).
//   - Mitigation (and the invulnerables): that share of each melee hit on a
//     player is not taken, up to its most over the effect's time; the
//     workbook says it "has no effect on spells".
//   - Lull: a lulled creature notices no one (aggro.go) and comes to no one's
//     help (socialaggro.go) while it lasts; its landing angers nothing.
//   - Enduring breath: a player under water loses no breath while it lasts.
//   - Hide: unseen as invisibility is (invis.go), and ends as it says; its
//     slow ends with the hiding at its bearer's cast or attack too (parts.go).
//   - A cure takes harmful effects off its target by the words it removes
//     (cureMatches); the workbook's own "ID?" (it does not know which) and no
//     words take every harmful effect, as the potions' cure does.
//   - The lowest level that may receive it: a player below it is not
//     affected, the caster told (ours: "<name> is too low a level for that
//     spell.").
//   - A snare's slow by its percent where a line's halves the pace, and on a
//     player a slow of its own beside the buff that carries it (a self buff's
//     AC with a slow).
//   - Proc heals: a proc that heals heals its bearer, an offensive one at the
//     proc chance of its hits (proc.go), a defensive one at every hit on it.

// EffectRules are what a workbook effect does beside its numbers, kept with
// it over a logout (buffsave.go).
type EffectRules struct {
	// SpeedPct is the bearer's run speed this many percent slower when
	// negative (a workbook snare or a buff's own slow)
	SpeedPct        int  `json:",omitempty"`
	DispelOnCast    bool `json:",omitempty"`
	DispelOnContact bool `json:",omitempty"`
	// Stance marks a warrior's stance (SpellDef.Stance): another stance's
	// cure takes it off
	Stance bool `json:",omitempty"`
	// MitigatePct of each melee hit on the bearer is not taken, at most
	// MitigateLeft more (0: no limit; MitigateCapped says there is one)
	MitigatePct    int  `json:",omitempty"`
	MitigateLeft   int  `json:",omitempty"`
	MitigateCapped bool `json:",omitempty"`
	// MitigateRune: a rune's (SpellEffect.Rune), each hit stopped whole with 1
	// hit point through, the pool spent by the whole hit
	MitigateRune bool `json:",omitempty"`
	// MitigateAll: a creature's every hit on the bearer, its spells, procs,
	// damage over time and shields too, not its melee alone
	MitigateAll bool `json:",omitempty"`
	// MitigateIncoming: every hit on the bearer, a player's too, as it lands
	// (mitigateIncomingLocked); it is none of the mitigations above
	MitigateIncoming bool `json:",omitempty"`
	BlockDrink       bool `json:",omitempty"`
	Lull             bool `json:",omitempty"`
	Breath           bool `json:",omitempty"`
	Hide             bool `json:",omitempty"`
	// Resist is the resist its harm goes by and Harm whether it was a
	// harmful spell's (a cure's words go by them)
	Resist Stat `json:",omitempty"`
	// PetProcResist records the offensive proc's own element. A stored
	// StatNone explicitly bypasses elemental resistance. Older buffs omit it.
	PetProcResist *Stat `json:",omitempty"`
	Harm          bool  `json:",omitempty"`
	// NoCure: no cure takes it off, a spell's or a potion's (a template's
	// debuff: classtemplate.go)
	NoCure bool `json:",omitempty"`
	// (Twice, the workbook's first tick twice, is gone: jibrish 2026-12-08,
	// hot.go. A row kept with "Twice" reads as if it had none.)
	// a proc that heals its bearer (ProcHealDef: when hit), with its scale
	// on the bearer's stat at each proc and its chance (0: the proc's)
	ProcHeal         int  `json:",omitempty"`
	ProcHealDef      bool `json:",omitempty"`
	ProcHealScale    Stat `json:",omitempty"`
	ProcHealScalePct int  `json:",omitempty"`
	ProcHealChance   int  `json:",omitempty"`
	// ProcHealUndead: the proc heals only at a hit on, or by, an undead
	// creature (the workbook's "Enemy - Undead" proc; none heals so yet)
	ProcHealUndead bool `json:",omitempty"`
	// ProcHealGroup: the heal reaches the bearer's group within it too (0 the
	// bearer alone; board 1659)
	ProcHealGroup float32 `json:",omitempty"`
	// ProcDebuffedPct is its proc's percent more, the damage and the heal, at a
	// hit on a creature that carries a lasting harmful spell of the bearer's
	// (SpellEffect.DebuffedPct, proc.go)
	ProcDebuffedPct int `json:",omitempty"`
	// ProcTogether: its offensive procs (hits, heals, spell procs) fire on one
	// roll a hit, each resisted on its own (proc.go's procTogether)
	ProcTogether bool `json:",omitempty"`
	// ProcStacks: its offensive procs work beside the strongest proc buff on its
	// bearer, the one that alone works of the rest (procpick.go)
	ProcStacks bool `json:",omitempty"`
	// ProcOnce: its first defensive proc ends it (proconce.go)
	ProcOnce bool `json:",omitempty"`
	// Disguise: the factions do not attack the bearer on sight
	// (workbookmore.go)
	Disguise bool `json:",omitempty"`
	// ProcChance is its proc's chance a hit in percent, 0 by its bearer's INT
	// (proc.go); ProcRound the most its proc does in one of its bearer's
	// rounds, 0 no limit (procsOfRound). A form's (weaponproc.go).
	ProcChance int `json:",omitempty"`
	ProcRound  int `json:",omitempty"`
	// ProcChanceFrom and ProcChanceMost: its proc's chance by its bearer's DEX in place of ProcChance (dexChancePct)
	ProcChanceFrom int `json:",omitempty"`
	ProcChanceMost int `json:",omitempty"`
	// ProcFX is its proc's own look on what each proc hits (SpellEffect.ProcFX); 0 the
	// stand-in of its kind (proc.go)
	ProcFX uint32 `json:",omitempty"`
	// ProcFXAt is whom that look plays on; ProcHealFX and ProcHealFXAt are its proc heal's look
	// (proclook.go)
	ProcFXAt     procFXAt `json:",omitempty"`
	ProcHealFX   uint32   `json:",omitempty"`
	ProcHealFXAt procFXAt `json:",omitempty"`
	// MarkHeal: a mark on a creature, each weapon hit landed on it healing its
	// hitter this much (markheal.go: Mark of Faith)
	MarkHeal int `json:",omitempty"`
	// Grow is how many percent bigger (smaller, negative) it shows its bearer
	// (EffectSize: Player.Body)
	Grow int `json:",omitempty"`
	// Kept: it ends only at its time or its bearer's death: a strip, Mr.
	// Moogie's "Clear my buffs" and a cure leave it on, as they leave the towns'
	// Boon (Mr. Moogie's Duelist's Favor, metalmoogie.go); a GM's #clearbuffs
	// ends it
	Kept bool `json:",omitempty"`
	// Raiment: a Wisp in its own form shown in all it wears (EffectRaiment,
	// wispform.go); ended as an illusion is
	Raiment bool `json:",omitempty"`
	// SowPct is its run speed in percent of the movement buff's (hpcap.go: the
	// Tester Pro's 200), 0 the buff's own; HPCap the most its bearer's maximum
	// hit points may be (HPCapped says there is one); StatPin what each of its
	// bearer's seven stats is (StatPinned says it holds them)
	SowPct     int  `json:",omitempty"`
	HPCap      int  `json:",omitempty"`
	HPCapped   bool `json:",omitempty"`
	StatPin    int  `json:",omitempty"`
	StatPinned bool `json:",omitempty"`
	// FactionRace is a race illusion's race + 1 whose line said "Race Faction"
	// (racefaction.go): its bearer's standings shown as that race's; 0 none
	FactionRace int `json:",omitempty"`
	// XPPct is how many percent more each experience award to its bearer is
	// (EffectXPBonus), NoXP that its bearer earns none (EffectNoXP): xpforms.go
	XPPct int  `json:",omitempty"`
	NoXP  bool `json:",omitempty"`
}

// rulesOf is a cast's rules for what lasts of it.
func rulesOf(d *SpellDef) EffectRules {
	r := EffectRules{DispelOnCast: d.DispelOnCast, DispelOnContact: d.DispelOnContact, Harm: d.Harmful, Stance: d.Stance,
		ProcChance: d.ProcChance, ProcRound: d.ProcRound, ProcChanceFrom: d.ProcChanceFrom, ProcChanceMost: d.ProcChanceMost,
		ProcTogether: d.ProcTogether, ProcStacks: d.ProcStacks, ProcOnce: d.ProcOnce}
	for _, e := range d.Effects {
		if e.Resist != StatNone {
			r.Resist = e.Resist
			break
		}
	}
	r.FactionRace = raceFactionOf(d) // racefaction.go
	return r
}

// workbookLasting puts one of the workbook's own kinds on what lasts, a
// mitigation's cap by a stat the caster's (SpellEffect.MitigateStat), and
// reports whether it was one; anything else is lasting's.
func (ae *ActiveEffect) workbookLasting(e SpellEffect, d *SpellDef, caster *Player) bool {
	switch e.Kind {
	case EffectSnare:
		if e.Amount >= 0 || !d.Workbook {
			return false // a line's snare: lasting's, half the pace
		}
		ae.Rules.SpeedPct = min(ae.Rules.SpeedPct, e.Amount)
		ae.Snare = ae.Snare || d.Harmful
	case EffectMitigate:
		ae.Rules.MitigatePct = max(ae.Rules.MitigatePct, e.Amount)
		most := e.AmountMax
		if e.MitigateStatPct > 0 && caster != nil { // a cap by the caster's stat, as it lands
			if byStat := max(caster.StatNow(e.MitigateStat)*e.MitigateStatPct/100, 1); most <= 0 || byStat < most {
				most = byStat
			}
		}
		ae.Rules.MitigateLeft, ae.Rules.MitigateCapped = most, most > 0
		ae.Rules.MitigateRune = e.Rune && most > 0
		ae.Rules.MitigateAll = ae.Rules.MitigateAll || e.MitigateAll
		ae.Rules.MitigateIncoming = ae.Rules.MitigateIncoming || e.MitigateIncoming
		ae.Rules.BlockDrink = ae.Rules.BlockDrink || e.BlockDrink
	case EffectLull:
		ae.Rules.Lull = true
	case EffectBreath:
		ae.Rules.Breath = true
	case EffectHide:
		ae.Invis, ae.Rules.Hide = true, true
	case EffectDisguise:
		ae.Rules.Disguise = true
	case EffectRaiment:
		ae.Rules.Raiment = true
	case EffectMarkHeal:
		ae.Rules.MarkHeal = max(ae.Rules.MarkHeal, e.Amount) // markheal.go
	case EffectProcHeal:
		ae.Rules.ProcHeal, ae.Rules.ProcHealDef = e.Amount, e.Defense
		ae.Rules.ProcHealScale, ae.Rules.ProcHealScalePct, ae.Rules.ProcHealChance = e.Scale, e.ScalePct, e.Chance
		ae.Rules.ProcHealUndead = e.Undead
		ae.Rules.ProcHealGroup = e.ProcHealGroup
		ae.Rules.ProcHealFX, ae.Rules.ProcHealFXAt = e.ProcFX, e.ProcFXAt
		ae.Rules.ProcDebuffedPct = max(ae.Rules.ProcDebuffedPct, e.DebuffedPct)
	default:
		return false
	}
	return true
}

// snareFactor is what the creature's slows leave of its pace: a line's
// snare half, a workbook snare its percent less (the slowest one), 1 for
// none. A merc's or pet's buff that adds nothing slows nothing (slowPaused).
func (n *NPC) snareFactor(now time.Time) float32 {
	f := float32(1)
	for _, e := range n.Effects {
		if !now.Before(e.Until) || e.Rules.SpeedPct < 0 && slowPaused(n.Effects, e) {
			continue
		}
		switch {
		case e.Rules.SpeedPct < 0:
			f = min(f, float32(100+max(e.Rules.SpeedPct, -100))/100)
		case e.Snare:
			f = min(f, 0.5)
		}
	}
	return f
}

// slowFactor is what a player's own slows leave of its run speed (a buff's
// SpeedPct), 1 for none; a buff that adds nothing beside a stronger one
// slows nothing meanwhile (slowPaused).
func (p *Player) slowFactor() float32 {
	f := float32(1)
	for _, e := range p.Effects {
		if e.duelFoe == 0 && e.Rules.SpeedPct < 0 && !slowPaused(p.Effects, e) {
			f = min(f, float32(100+max(e.Rules.SpeedPct, -100))/100)
		}
	}
	return f
}

// lulledAt reports a lull on the creature.
func (n *NPC) lulledAt(now time.Time) bool {
	for _, e := range n.Effects {
		if e.Rules.Lull && now.Before(e.Until) {
			return true
		}
	}
	return false
}

// holdsBreath reports an enduring breath on the player.
func (p *Player) holdsBreath() bool {
	if seaRace(p.Race) {
		// the sea folk breathe water (the owner, 2026-11-12: "mermaids should
		// breathe underwater"): no breath lost, never drowned (seaspeed.go)
		return true
	}
	for _, e := range p.Effects {
		if e.Rules.Breath {
			return true
		}
	}
	return false
}

// lulls reports whether the spell lulls.
func (d *SpellDef) lulls() bool {
	for _, e := range d.Effects {
		if e.Kind == EffectLull {
			return true
		}
	}
	return false
}

// lullChaPct is a lull's share of its caster's CHA in seconds when its effect
// names none of CHA: charm's usual (charm.go, "Increase 25% based on CHA").
const lullChaPct = 25

// lullBonus is what a caster's CHA adds to a lull's time: the beta's stat
// sheet's (betaformula.webp, adopted by the owner 2026-11-11: "Spells that
// modify an NPCs behavior (Charm, Lull, Etc) will have a CHA mod on them that
// increases their duration"), as charmDuration's: its effect's CHA share
// (scale_pct of cha: Soothe's 10%) of the CHA in seconds, else lullChaPct's
// (Soothing Verse's DEX 15% is not CHA: 25% of the CHA, its DEX nothing); 0 for
// a spell that does not lull. Charm has its own (charmDuration); no other kind
// of ours changes a creature's behaviour by itself (a root and a snare hold it
// by the con's rolls, root.go; a hate or forget lasts nothing), so the sheet's
// "Etc" adds nothing more. Until then a lull lasted its line's time, its CHA
// and DEX shares read and unused.
func lullBonus(d *SpellDef, cha int) time.Duration {
	for _, e := range d.Effects {
		if e.Kind != EffectLull {
			continue
		}
		pct := lullChaPct
		if e.Scale == StatCha && e.ScalePct > 0 {
			pct = e.ScalePct
		}
		return time.Duration(pct*max(cha, 0)) * time.Second / 100
	}
	return 0
}

// resistOutcomeWords is the caster's line for a spell its target resisted
// whole (EverQuest's words: no recording of EQOA's exists).
const spellResisted = "Your target resisted the %s spell."

// spellResistedLeast is the caster's line when its target resisted a spell whose hit
// still lands at its least (leastHarm).
const spellResistedLeast = "Your target resisted the %s spell: it does the least it can."

// leastHarm is a damage effect (a hit or a tick on hit points) at the least it does: the
// figure of its range nearest nothing, no caster's stat or level added. A creature's
// resist never takes all of a spell's or a proc's damage (the user, 2026-11-07: "in eqoa
// mobs cant 100% negate a spell or attack with resists, it will hit for minimum damage
// that it can only"); what is no damage (a debuff, a lull, a hate) it still resists whole.
func leastHarm(e SpellEffect) (SpellEffect, bool) {
	if (e.Kind != EffectHP && e.Kind != EffectHPTick) || e.Amount >= 0 {
		return e, false
	}
	lo := e.Amount
	if e.AmountMax < 0 && e.AmountMax > lo {
		lo = e.AmountMax
	}
	e.Amount, e.AmountMax = lo, lo
	e.Scale, e.ScalePct, e.LevelPct = StatNone, 0, 0
	return e, true
}

// resistible reports whether an effect is one a creature's resist turns:
// harm with a resist basis, not a charm's (its own roll) nor a hold's or a
// slow's (the con's, root.go).
func resistible(e SpellEffect) bool {
	if e.Resist == StatNone || e.Self {
		return false
	}
	switch e.Kind {
	case EffectCharm, EffectRoot, EffectSnare:
		return false
	case EffectHP, EffectHPTick, EffectPower, EffectPowerTick, EffectStat:
		return e.Amount < 0
	case EffectHate, EffectLull, EffectForget:
		return true
	}
	return false // what is not harm (a buff's part) is never resisted
}

// npcResistKindPct is how many points the resist debuffs of a kind on a
// creature take off its chance to resist, in percent: npcResistOffPct's rule
// for arcane, for each kind (the strongest one's).
func npcResistKindPct(npc *NPC, st Stat, now time.Time) int {
	if st == StatAR {
		return npcResistOffPct(npc, now)
	}
	off := npcResistDebuff(npc, st, now)
	if off == 0 {
		return 0
	}
	return int(resistDebuffShare(off)*100 + 0.5)
}

// npcResistDebuff is how far a creature's resist of a kind is lowered now:
// the largest debuff of it on the creature (debuffs of a kind do not add), 0
// for none.
func npcResistDebuff(npc *NPC, st Stat, now time.Time) int {
	off := 0
	for _, e := range npc.Effects {
		if !now.Before(e.Until) {
			continue
		}
		var v int
		switch st {
		case StatFR:
			v = e.Mods.FR
		case StatCR:
			v = e.Mods.CR
		case StatLR:
			v = e.Mods.LR
		case StatPR:
			v = e.Mods.PR
		case StatDR:
			v = e.Mods.DR
		case StatPierce, StatRanged: // melee resists (workbookmore.go)
			v = e.Mods.Pierce
		case StatBlunt:
			v = e.Mods.Blunt
		case StatSlash:
			v = e.Mods.Slash
		}
		off = max(off, -v)
	}
	return off
}

// debuffScaled is a hit n (negative) of an effect that grows with its
// target's debuff (SpellEffect.DebuffStat), as hard as the debuff on npc
// makes it; any other effect's as it is.
func debuffScaled(e SpellEffect, npc *NPC, n int, now time.Time) int {
	if e.DebuffPct == 0 || e.DebuffStat == StatNone || npc == nil {
		return n
	}
	off := npcResistDebuff(npc, e.DebuffStat, now)
	if off <= 0 {
		return n
	}
	return int(math.Round(float64(n) * (1 + e.DebuffPct*float64(off)/100)))
}

// npcSpellResistPct is the chance, in percent, a creature resists a workbook
// effect of that resist from a caster of that level (the file's doc); none
// of the mind resist's (spelltext.go's StatMind).
func npcSpellResistPct(casterLevel int, npc *NPC, st Stat, now time.Time) int {
	if st == StatMind {
		return 0
	}
	return max(procResistPct(casterLevel, npc.Level)-npcResistKindPct(npc, st, now), 0)
}

// resistLocked rolls a workbook spell's resists as it lands on a creature:
// the cast with what the creature resisted taken out, and false when it
// resisted all of the spell's harm, of which the caster is told. A spell
// with nothing to resist, or a line's, is the cast as it is.
func (w *World) resistLocked(cs *castState, caster *Player, casterSess *session.Session, npc *NPC, now time.Time) (*castState, bool) {
	d := &cs.spell.Def
	if !d.Workbook || npc.Dummy != NotDummy {
		return cs, true
	}
	rolled := map[string]bool{} // an EffectID's roll: resisted or not
	harm, kept, least := 0, 0, 0
	var effects []SpellEffect
	for _, e := range d.Effects {
		if !resistible(e) {
			effects = append(effects, e)
			continue
		}
		harm++
		key := e.ID
		if key == "" {
			key = fmt.Sprintf("#%d", len(rolled))
		}
		resisted, ok := rolled[key]
		if !ok {
			resisted = procIntn(100) < npcSpellResistPct(caster.Level, npc, e.Resist, now)
			rolled[key] = resisted
		}
		if !resisted {
			effects = append(effects, e)
			kept++
		} else if l, ok := leastHarm(e); ok {
			effects = append(effects, l)
			least++
		}
	}
	if harm == 0 || kept == harm {
		return cs, true
	}
	log.Printf("Cast: %s resists %d of %s's %q's %d harmful effects (%d of them land at their least)", npc.Name, harm-kept, caster.Name, cs.spell.Name, harm, least)
	if kept == 0 && casterSess != nil && !cs.bearerProc {
		line := spellResisted
		if least > 0 {
			line = spellResistedLeast
		}
		w.sendColoredLocked(casterSess, fmt.Sprintf(line, cs.spell.Name), castRefusalRGB)
	}
	if len(effects) == 0 {
		return cs, false
	}
	c := *cs
	c.spell.Def.Effects = effects
	return &c, true
}

// workbookResist is the resist a templated creature's workbook spell's hit
// on a player goes by (classtemplate.go): its first hit's, a player's resist
// (FR to AR, or the mind resist: elementStat), else none.
func workbookResist(d *SpellDef) (Stat, bool) {
	if !d.Workbook {
		return StatNone, false
	}
	for _, e := range d.Effects {
		if e.Kind == EffectHP && e.Amount < 0 && elementStat(e.Resist) {
			return e.Resist, true
		}
	}
	return StatNone, true
}

// dispelOnCastLocked ends what lasts on a player that ends when it casts:
// the parts the workbook marks dispel_on_cast alone, when something else of
// the effect lasts (parts.go), else the whole effect. A run speed so marked
// (Spirit of the Wolf's, Spirit Circle's, a song's or a wolf form's) ends
// only at a harmful cast (harmful: the cast's), never at a buff or another
// beneficial spell (petition 1067: "SoW is being removed when casting buffs
// and beneficial spells"), as the boards' Spirit of the Wolf ends only at a
// hostile act (boardwolf.go); the rest of what a cast ends ends at any.
func (w *World) dispelOnCastLocked(p *Player, harmful bool) {
	match := partOnCast
	if !harmful {
		match = partOnBeneficialCast
	}
	for _, e := range append([]*ActiveEffect(nil), p.Effects...) {
		if e.Rules.DispelOnCast {
			w.endOnPlayerLocked(p, e, match, "a cast")
		}
	}
}

// contactPlayerLocked ends what lasts on a player that ends when it is hit
// or harmed: the parts the workbook marks dispel_on_contact alone, when
// something else of the effect lasts (parts.go), else the whole effect. A run
// speed so marked (Spirit of the Wolf's, Spirit Circle's, a song's or a wolf
// form's) stays, to end at its bearer's own hit (ownHitLocked; petition 1109:
// "Spirit of the wolf is dropped when hit, it should only drop when player
// hits mob").
func (w *World) contactPlayerLocked(p *Player) {
	w.foodHostileLocked(p, "a hit") // consumable.go: a hostile act ends food and drink
	for _, e := range append([]*ActiveEffect(nil), p.Effects...) {
		if e.Rules.DispelOnContact {
			w.endOnPlayerLocked(p, e, partOnPlayerHit, "a hit")
		}
	}
}

// ownHitLocked ends a run speed the workbook marks dispel_on_contact at its
// bearer's own hit on a creature, a swing or a throw (why says which), as
// contactPlayerLocked no longer does at a hit taken; a harmful cast ends it as
// a cast (dispelOnCastLocked). What else of the effect lasts stays.
func (w *World) ownHitLocked(p *Player, why string) {
	w.foodHostileLocked(p, why) // consumable.go: a hostile act ends food and drink
	for _, e := range append([]*ActiveEffect(nil), p.Effects...) {
		if e.Rules.DispelOnContact && e.Speed {
			w.endOnPlayerLocked(p, e, partOnOwnHit, why)
		}
	}
}

// untilContact is how long a harmful effect stays that the workbook gives no
// time but ends at contact (Enshrouding darkness: the user's "until hit"):
// a day, so a hit ends it, or its bearer's death, respawn or a restart.
const untilContact = 24 * time.Hour

// contactNPCLocked ends what lasts on a creature that ends when it is hit
// or harmed (a lull, a snare): the parts the workbook marks alone, when
// something else of the effect lasts (parts.go: a creature's slows, holds,
// body and invisibility are read from what is left), else the whole effect.
func contactNPCLocked(npc *NPC) {
	if len(npc.Effects) == 0 {
		return
	}
	left := npc.Effects[:0]
	for _, e := range npc.Effects {
		// its own tick is no contact for itself
		if e.Rules.DispelOnContact && !e.ticking && !endOnNPC(npc, e, partOnContact, "a hit") {
			continue
		}
		left = append(left, e)
	}
	for i := len(left); i < len(npc.Effects); i++ {
		npc.Effects[i] = nil
	}
	npc.Effects = left
}

// mitigateLocked is a melee hit of n on a player (a creature's, its duel or PvP
// foe's, or a foe's pet's: duel.go) less what its mitigations take off (the
// strongest one with any left), their most spent as they go; one whose most is
// spent breaks, off its bearer (the owner, 2026-11-13, of Stoneskin's "75% of
// each melee hit stopped, breaks after 7500 stopped": until then a spent one
// stayed on, doing nothing, until its time ran out). Must be called with the
// lock held.
func (w *World) mitigateLocked(p *Player, n int, now time.Time) int {
	n, _ = w.mitigateSnapLocked(p, n, now)
	return n
}

// mitSnap is the mitigation a hit met, as it stood before the hit spent any
// of it: its share and, for a capped one, what it had left. Its take is
// mitigateLocked's arithmetic on a figure with nothing spent, broken or
// logged (the shadow log's preview: dmgshadow.go).
type mitSnap struct {
	on     bool // a mitigation was there
	pct    int
	capped bool
	left   int
	rune   bool // a rune's: each hit stopped whole, 1 through
}

// take is n less what the mitigation would take off it.
func (m mitSnap) take(n int) int {
	if !m.on || n <= 0 {
		return n
	}
	if m.rune && m.capped && m.left > 0 {
		return 1 // the whole hit stopped, the breaking one too; 1 through (board 1350)
	}
	off := n * m.pct / 100
	if m.capped {
		off = min(off, m.left)
	}
	return n - off
}

// bestMitigation is the mitigation a melee hit on p meets now (the strongest
// one with any left), nil for none; it changes nothing.
func bestMitigation(p *Player, now time.Time) *ActiveEffect {
	return bestMitigationOf(p, now, mitMelee)
}

// mitKind is which mitigations a hit meets.
type mitKind int

const (
	mitMelee    mitKind = iota // every one but the incoming (a melee hit)
	mitAll                     // those of a creature's every hit (MitigateAll), for a hit other than melee
	mitIncoming                // the incoming alone (MitigateIncoming), as any hit lands
)

// bestMitigationOf is bestMitigation among the mitigations of the kind.
func bestMitigationOf(p *Player, now time.Time, kind mitKind) *ActiveEffect {
	return bestMitigationIn(p.Effects, now, kind)
}

// bestMitigationIn is bestMitigationOf among any bearer's effects (a player's,
// a pet's or a mercenary's).
func bestMitigationIn(effects []*ActiveEffect, now time.Time, kind mitKind) *ActiveEffect {
	var best *ActiveEffect
	for _, e := range effects {
		if e.Rules.MitigateIncoming != (kind == mitIncoming) || kind == mitAll && !e.Rules.MitigateAll {
			continue
		}
		if e.Rules.MitigatePct <= 0 || !now.Before(e.Until) || e.Rules.MitigateCapped && e.Rules.MitigateLeft <= 0 {
			continue
		}
		if best == nil || e.Rules.MitigatePct > best.Rules.MitigatePct {
			best = e
		}
	}
	return best
}

// mitigateSnapLocked is mitigateLocked, also giving the mitigation as it was
// before the hit (mitSnap).
func (w *World) mitigateSnapLocked(p *Player, n int, now time.Time) (int, mitSnap) {
	return w.mitigateOfLocked(p, n, now, mitMelee)
}

// mitigateAllLocked is a creature's hit of n on a player other than its melee
// (a spell, a proc, a damage over time, a shield's answer) less what its
// mitigations of every hit (MitigateAll: Forest's Might, Heirloom petition
// 2716) take off, as mitigateLocked takes a melee hit's. Must be called with
// the lock held.
func (w *World) mitigateAllLocked(p *Player, n int, now time.Time) int {
	n, _ = w.mitigateOfLocked(p, n, now, mitAll)
	return n
}

// mitigateIncomingLocked is a hit of n about to land on a player less its
// incoming mitigation's share (MitigateIncoming: the Sage's Stoneskin, jibrish
// 2026-11-28: its share of all damage up to its most, after a duel's share;
// its most stopped, it breaks). Each path that lands a hit calls it once, last:
// after its least hit (melee_min), its
// resist, shares, formula and other mitigations. Not hits, so not here: a
// spell's own price, the world's harm (a hazard, lava, drowning, the sun) and
// hit points set. Nor is the fixed harm nothing cuts: a death touch, a ward's
// answer, unreached, a swarm's share, a kick zone, the Leftovers' burst. Must
// be called with the lock held.
func (w *World) mitigateIncomingLocked(p *Player, n int, now time.Time) int {
	n, _ = w.mitigateOfLocked(p, n, now, mitIncoming)
	return n
}

// mitigateOfLocked is mitigateSnapLocked with the mitigations of the kind
// (bestMitigationOf).
func (w *World) mitigateOfLocked(p *Player, n int, now time.Time, kind mitKind) (int, mitSnap) {
	best := bestMitigationOf(p, now, kind)
	if best == nil {
		return n, mitSnap{}
	}
	snap := mitSnap{on: true, pct: best.Rules.MitigatePct, capped: best.Rules.MitigateCapped, left: best.Rules.MitigateLeft,
		rune: best.Rules.MitigateRune}
	if n <= 0 {
		return n, snap
	}
	off := n - snap.take(n)
	if best.Rules.MitigateCapped {
		spent := off
		if snap.rune {
			spent = n // a rune's pool pays the whole hit, not the 1 through
		}
		best.Rules.MitigateLeft = max(0, best.Rules.MitigateLeft-spent)
	}
	if off > 0 {
		log.Printf("Combat: %s's %q takes %d off a hit of %d", p.Name, best.Name, off, n)
	}
	if best.Rules.MitigateCapped && best.Rules.MitigateLeft <= 0 {
		log.Printf("Combat: %s's %q breaks: its most stopped", p.Name, best.Name)
		w.removeEffectLocked(p, best.SpellID)
	}
	return n - off, snap
}

// mitigatePetMeleeLocked is a creature's melee hit of n on a pet or a
// mercenary less what its own mitigations take off, as mitigateLocked does a
// player's (Heirloom petition 4068: Eldrich Rune landed on a pet, and every
// hit on it went through whole). A capped pool is spent as a player's is, and
// the effect taken off when its most is stopped. Must be called with the lock
// held.
func (w *World) mitigatePetMeleeLocked(pet *NPC, n int, now time.Time) int {
	best := bestMitigationIn(pet.Effects, now, mitMelee)
	if best == nil || n <= 0 {
		return n
	}
	snap := mitSnap{on: true, pct: best.Rules.MitigatePct, capped: best.Rules.MitigateCapped, left: best.Rules.MitigateLeft,
		rune: best.Rules.MitigateRune}
	off := n - snap.take(n)
	if best.Rules.MitigateCapped {
		spent := off
		if snap.rune {
			spent = n // a rune's pool pays the whole hit, not the 1 through
		}
		best.Rules.MitigateLeft = max(0, best.Rules.MitigateLeft-spent)
	}
	if off > 0 {
		log.Printf("Combat: the pet %q's %q takes %d off a hit of %d", pet.Name, best.Name, off, n)
	}
	if best.Rules.MitigateCapped && best.Rules.MitigateLeft <= 0 {
		log.Printf("Combat: the pet %q's %q breaks: its most stopped", pet.Name, best.Name)
		w.dropNPCEffect(pet, best.SpellID)
	}
	return n - off
}

// noLowestLevelUpTo is the highest spell level with no lowest level to receive it
// (petition 1130: "All level 50 or below buffs should work on all
// players below level 50, including level 1"). The workbook's lowest levels hold for
// the spells above it. A resurrection has none at any level ("Resurrect spells should
// work on all levels, including level 60 res on level 1").
const noLowestLevelUpTo = 50

// tooLowLocked reports a player below the spell's lowest level to receive it,
// telling its caster. Must be called with the lock held.
func (w *World) tooLowLocked(caster *Player, casterSess *session.Session, t *Player, s *CastSpell) bool {
	if t == caster || !belowLowestLevel(s, t.Level) {
		return false
	}
	log.Printf("Cast: %s's %q does not take on %s: level %d, its lowest %d", caster.Name, s.Name, t.Name, t.Level, s.Def.MinLevel)
	if casterSess != nil {
		w.sendColoredLocked(casterSess, fmt.Sprintf(tooLowWords, t.Name), castRefusalRGB)
	}
	return true
}

// belowLowestLevel reports a player of the level below the spell's lowest to
// receive it, where it has one (noLowestLevelUpTo).
func belowLowestLevel(s *CastSpell, level int) bool {
	d := &s.Def
	return d.MinLevel > 0 && level < d.MinLevel && s.Level > noLowestLevelUpTo && d.Resurrects() <= 0
}

// tooLowWords tells a caster its target is below a spell's lowest level
// (ours: no recording has it).
const tooLowWords = "%s is too low a level for that spell."

// cureLocked takes off a player the effects a cure's words remove
// (cureMatches), its own spell's left on. Must be called with the lock held.
func (w *World) cureLocked(cs *castState, t *Player) int {
	n := 0
	for _, ae := range append([]*ActiveEffect(nil), t.Effects...) {
		if most := cs.spell.Def.CureMax; most > 0 && n >= most {
			break // a cure of so many (CureMax)
		}
		if ae.SpellID == cs.spell.SpellID || ae.Rules.NoCure {
			continue
		}
		for _, words := range cs.spell.Def.Removes {
			if cureMatches(ae, words) {
				log.Printf("Cast: %s's %q cures %q off %s", w.entityNameLocked(cs.caster), cs.spell.Name, ae.Name, t.Name)
				w.removeEffectLocked(t, ae.SpellID)
				n++
				break
			}
		}
	}
	return n
}

// cancelSpellLocked takes every effect of the spell named name (any case) off
// t, as a cure takes one off (removeEffectLocked: the effects channel, its
// mods, charbuffs), and reports how many; none on, nothing (board 875: Take a
// Shield Break's "Cancel Sacred Shield"). Must be called with the lock held.
func (w *World) cancelSpellLocked(cs *castState, t *Player, name string) int {
	n := 0
	for _, ae := range append([]*ActiveEffect(nil), t.Effects...) {
		if ae.SpellID == cs.spell.SpellID || !strings.EqualFold(strings.TrimSpace(ae.Name), name) {
			continue
		}
		log.Printf("Cast: %s's %q cancels %q on %s", w.entityNameLocked(cs.caster), cs.spell.Name, ae.Name, t.Name)
		w.removeEffectLocked(t, ae.SpellID)
		n++
	}
	return n
}

// harmfulEffect reports an effect that harms its bearer: a harmful spell's,
// a damage tick, a hold or a slow, a stat taken.
func harmfulEffect(ae *ActiveEffect) bool {
	return ae.Rules.Harm || ae.duelFoe != 0 || ae.HPTick < 0 || ae.PowerTick < 0 || ae.Root || ae.Snare || ae.Mods.harmful()
}

// cureMatches reports whether a cure's words take the effect off: poison
// (PR, or a poison's or venom's name), disease (DR, a disease's or a
// plague's), curse (AR), slow or snare (a slow), speed (a speed buff, the
// workbook's "removing lesser speed boosts"), mask (an illusion: the rogues'
// masks), DoT (a harmful effect whose tick hurts), else an effect named by
// them; no words or the workbook's "ID?" any harmful one.
func cureMatches(ae *ActiveEffect, words string) bool {
	w := strings.ToLower(strings.TrimSpace(words))
	name := strings.ToLower(ae.Name)
	has := func(s ...string) bool {
		for _, x := range s {
			if strings.Contains(w, x) {
				return true
			}
		}
		return false
	}
	named := func(s ...string) bool {
		for _, x := range s {
			if strings.Contains(name, x) {
				return true
			}
		}
		return false
	}
	switch {
	case w == "" || w == "id?" || w == "all" || has("harmful", "everything"):
		return harmfulEffect(ae)
	case has("poison", "venom"):
		return harmfulEffect(ae) && (ae.Rules.Resist == StatPR || named("poison", "venom"))
	case has("disease", "plague") && !strings.Contains(name, w):
		return harmfulEffect(ae) && (ae.Rules.Resist == StatDR || named("disease", "plague"))
	case has("curse"):
		return harmfulEffect(ae) && (ae.Rules.Resist == StatAR || named("curse"))
	case has("slow", "snare"):
		return ae.Snare || ae.Rules.SpeedPct < 0
	case has("speed"):
		return ae.Speed && ae.Rules.SowPct <= 100 // a lesser one: a speed past the buff's stays (hpcap.go)
	case has("mask", "illusion"):
		return ae.Form != 0
	case w == "mitigation":
		// a barrier: an effect that mitigates melee hits (the paladin's
		// Clay to Talimus's Barriers; their hold is part of the effect)
		return ae.Rules.MitigatePct > 0
	case w == "stance":
		// a stance's cure: the bearer's other stances (its own spell is
		// never cured by itself: cureLocked)
		return ae.Rules.Stance
	case reDoTWord.MatchString(w) || has("damage over time"):
		// a damage over time (Envaric Salve's "PoE DoT?": the user,
		// 2026-11-01, "damage over time"): a harmful effect whose tick hurts
		return harmfulEffect(ae) && ae.HPTick < 0
	}
	return w != "" && strings.Contains(name, w)
}

// reDoTWord is a cure's "DoT" as a word of its own ("antidote" holds one).
var reDoTWord = regexp.MustCompile(`\bdots?\b`)

// procHealsLocked heals a player by the proc heals of effects (its own): its
// offensive ones (defense false) after one of its melee hits at the proc
// chance (effects the proc buffs that work at that hit: procpick.go), its
// defensive ones (true) after a hit on it at theirs; npc is the creature
// hit or hitting (one for the undead alone heals only by an undead one).
// Must be called with the lock held.
func (w *World) procHealsLocked(p *Player, effects []*ActiveEffect, npc *NPC, defense bool, now time.Time) {
	var foe EntityID
	if npc != nil {
		foe = npc.ServerID
	}
	w.procHealsAtLocked(p, effects, npc, foe, defense, now)
}

// procHealsAtLocked is procHealsLocked with foe the other side of the hit, whom
// a heal's look may play on (proclook.go): npc, or a duel's foe with npc nil.
func (w *World) procHealsAtLocked(p *Player, effects []*ActiveEffect, npc *NPC, foe EntityID, defense bool, now time.Time) {
	for _, ae := range append([]*ActiveEffect(nil), effects...) { // a once-only one leaves effects as it fires (proconce.go)
		r := ae.Rules
		if r.ProcHeal <= 0 || r.ProcHealDef != defense || !now.Before(ae.Until) {
			continue
		}
		// its heal comes with its hit, one proc (procTapLocked), where the hit
		// can fire: an undead-only hit's heal rolls by itself at any other
		// creature (board 1659: Crusader's Aura healed nothing but on undead)
		if !defense && ae.Proc > 0 && (!ae.ProcUndead || (npc != nil && w.undeadLocked(npc))) {
			continue
		}
		if r.ProcHealUndead && (npc == nil || !w.undeadLocked(npc)) {
			continue
		}
		if !defense && r.ProcTogether {
			if !ae.procTogether(p.StatNow, procIntn) {
				continue // a together effect's heal fires with its other parts (proc.go)
			}
		} else {
			chance := r.ProcHealChance
			if chance <= 0 {
				chance = procChancePct(p.StatNow(StatInt))
			}
			if procIntn(100) >= chance {
				continue
			}
		}
		n := r.ProcHeal
		if r.ProcHealScale != StatNone && r.ProcHealScalePct != 0 {
			n += p.StatNow(r.ProcHealScale) * r.ProcHealScalePct / 100
		}
		w.playerProcLookLocked(p, foe, r.ProcHealFX, r.ProcHealFXAt.onSelf(true))
		w.procHealGroupLocked(p, w.findSessionByEntityIDLocked(p.ServerID), ae, n)
		if defense {
			w.procUsedLocked(p, ae, now) // a once-only proc is spent (proconce.go)
		}
	}
}

// procHealGroupLocked is a proc's heal of n on its bearer p and, where its
// effect reaches the group (ProcHealGroup), on each other living player of
// p's group in p's world within it (players alone: no pets or mercs).
func (w *World) procHealGroupLocked(p *Player, sess *session.Session, ae *ActiveEffect, n int) {
	w.procHealLocked(p, sess, p, n)
	reach := ae.Rules.ProcHealGroup
	if reach <= 0 {
		log.Printf("Proc: %s's %q heals it for %d", p.Name, ae.Name, n)
		return
	}
	healed := 0
	for _, m := range w.spellGroupLocked(p) {
		if m == p || m.IsDead() || m.World != p.World || outOfRange(p, m.X, m.Y, m.Z, reach) {
			continue
		}
		w.procHealLocked(p, sess, m, n)
		healed++
	}
	log.Printf("Proc: %s's %q heals it and %d of its group for %d", p.Name, ae.Name, healed, n)
}
