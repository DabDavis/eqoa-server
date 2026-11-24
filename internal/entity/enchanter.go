package entity

import (
	"fmt"
	"log"
	"math"
	"strings"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
)

// enchanter.go — the enchanter's lines that the rest of the spell code read
// but did not act on, made to work (the user, 2026-10-26: "the enchanter
// fixes, but in our own way"). The sources are public and this server's
// own: EQOA-Data's spell lists (the lines, as spelleffect holds them) and
// its masteries list (Information/databases/cms/enchanter.json: Anarchic
// Reign "Group melee-proc buff", Paralytic Enchantment "AR Debuff", Emphathy
// "Group/AoE PoT buff", Power Burst "Targetable 10k power refill"). What no
// source gives is ours, and said so where it is set.
//
//   - The proc lines go by their names (procFamily): the Chaotic procs (Flux,
//     Mark, Glyph, Rune), the Anarchic ones (the same four, for the group) and
//     the Animator's runes (Stormlord's Rune, Rune of Animation) are weapon
//     procs whatever their record's description says. The lists word every
//     one as a hit with a duration ("Group, Decrease Hitpoints by 64, 5min"),
//     and only the dump records of Chaotic Flux, Mark and Glyph have a
//     description naming a proc (ParseSpell's test), so Chaotic Rune's
//     imported record hit for 256 as a nuke and the Anarchic line put an
//     empty icon on the group. The Chaotic nukes (Feedback, Shock) last
//     nothing and stay nukes. A proc line's scale ("; Increase 10% based on
//     DEX", Stormlord's Rune's) is its caster's, taken at its landing as
//     every line's scale is (lasting).
//   - A group proc reaches the members' pets too (groupProcPetsLocked): the
//     masteries list's "group melee-proc buff", and pets swing.
//   - The clarity line (clarityFamily: Breeze, Intuition, Clarity, Lucidity,
//     Tranquility, Empathy and the group's Empathic ...) is one at a time on a
//     player in each of its two slots (claritySlot), the most power a tick
//     winning, as heals over time are (hot.go): a weaker one does nothing (one
//     that outlasts the stronger waits for it to end: buffwait.go), a
//     stronger or equal one replaces the other and keeps its tick (no tick at
//     once). The slots are the single target's ranks and the Empathy CM's
//     forms (Empathy, Empathic ...): the players' Ability Stacking Guide's
//     third exception (2026-11-22), "By purchasing the Empathy CM line, they
//     can use that buff in their group ability slot and still use the single
//     target ability that was upgraded", so one of each stays on. Until then
//     the line was one slot, and Empathy took Clarity off. (A workbook spell's
//     PoT is a stat and goes by its stack type, buffline.go: the single ranks'
//     1 and the Empathy forms' 3 give the same two slots.) Mana Flow, the
//     Power Flow, Tide, Wave and Flood bursts and the bards' songs are not of
//     the line and add to it.
//     Empathy can also coexist with the best of the Empathic group ranks.
//   - An arcane resist debuff on a creature (the Paralytic line, "Decrease
//     Resist Arcane by 25, 15min") lowers the chance it resists what this
//     server rolls an arcane resist for: a proc (proc.go) and a charm
//     (charm.go). By resist.go's debuff line (resistDebuffShare: 75% at 315), N AR
//     off takes that share of a hundred off the creature's chance in percent
//     (25 AR: 6 points). The strongest one counts: the five Paralytic ranks
//     are one line, and cast one over another they do not add up (ours, as
//     the clarity line). Nothing else a player casts at a creature is
//     resisted on this server yet.

// procFamilies are the names (lower case, a prefix) of the lines that are
// weapon procs (see the file's comment).
var procFamilies = []string{
	"chaotic flux", "chaotic mark", "chaotic glyph", "chaotic rune",
	"anarchic ", "stormlord's ", "rune of ",
}

// procFamily reports whether a spell of this name is a weapon proc.
func procFamily(name string) bool {
	n := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(name), "+")))
	for _, f := range procFamilies {
		if strings.HasPrefix(n, f) {
			return true
		}
	}
	return false
}

// readEnchanterProc makes a proc of a proc family's line (a hit that lasts),
// when its description did not already.
func (d *SpellDef) readEnchanterProc(name string) {
	if d.hasProc() || d.Duration <= 0 || !procFamily(name) {
		return
	}
	*d = d.asProc()
}

// hasProc reports whether the spell is a weapon proc.
func (d *SpellDef) hasProc() bool {
	for _, e := range d.Effects {
		if e.Kind == EffectProc {
			return true
		}
	}
	return false
}

// procBonus is what a proc's scale adds from its caster (0 for a line
// without one: the Chaotic lines carry no mod).
func procBonus(e SpellEffect, caster *Player) int {
	if caster == nil {
		return 0
	}
	// the workbook's level scaling, as spellAmount has it (petition 1155,
	// a player: Shroud of Hate, 1 and the level's whole share, answered for 1)
	bonus := levelShare(e, caster.Level) // cast.go
	if e.Scale != StatNone && e.ScalePct != 0 {
		bonus += caster.StatNow(e.Scale) * e.ScalePct / 100
	}
	return bonus
}

// groupProcPetsLocked adds to a group spell's targets each member's pet in
// its range and world (the caster's own among them). Must be called with the
// lock held.
func (w *World) groupProcPetsLocked(caster *Player, ids []EntityID, r float32) []EntityID {
	for _, id := range append([]EntityID(nil), ids...) {
		m := w.Players[id]
		if m == nil {
			continue
		}
		pet := w.petOfLocked(m)
		if pet == nil || pet.Dead || pet.World != caster.World || outOfRange(caster, pet.X, pet.Y, pet.Z, r) {
			continue
		}
		ids = append(ids, pet.ServerID)
	}
	return ids
}

// clarityFamily reports whether a spell of this name is of the clarity line.
func clarityFamily(name string) bool {
	n := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(name), "+")))
	switch n {
	case "breeze", "intuition", "clarity", "lucidity", "tranquility", "empathy":
		return true
	}
	return strings.HasPrefix(n, "empathic ")
}

// claritySlot is the slot of the clarity line a spell of this name takes (the
// file's doc): "group" for the Empathy CM's forms, "single" for the rest.
func claritySlot(name string) string {
	n := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(name), "+")))
	if n == "empathy" || strings.HasPrefix(n, "empathic ") {
		return "group"
	}
	return "single"
}

// empathyStacksWith reports the exception for Empathy and the group ranks
// Empathic Breeze, Intuition, Clarity, Lucidity, and Tranquility.
func empathyStacksWith(a, b int) bool {
	const empathy = 700779
	if b == empathy {
		a, b = b, a
	}
	if a != empathy {
		return false
	}
	switch b {
	case 700861, 700886, 700958, 701023, 701134:
		return true
	}
	return false
}

// clarityWeaker is what the caster is told when its clarity does not take
// (ours).
const clarityWeaker = "%s already has a stronger power over time."

// placeClarityLocked sets a clarity line's effect by the rules above and
// reports whether it goes on at all. The one it replaces comes off here.
// Must be called with the lock held.
func (w *World) placeClarityLocked(caster *Player, casterSess *session.Session, t *Player, ae *ActiveEffect, now time.Time) bool {
	if ae.PowerTick <= 0 || !clarityFamily(ae.Name) {
		return true
	}
	var old *ActiveEffect
	for _, e := range t.Effects {
		if clarityRivals(e, ae) && now.Before(e.Until) && (old == nil || e.PowerTick > old.PowerTick) {
			old = e // the strongest: a weaker one may wait under it (buffwait.go)
		}
	}
	if old == nil {
		return true
	}
	if ae.PowerTick < old.PowerTick && ae.HPTick == 0 && ae.outlasts(old) { // on, and waiting (buffwait.go)
		log.Printf("Cast: %s's %q waits on %s under %q", caster.Name, ae.Name, t.Name, old.Name)
		if casterSess != nil {
			w.sendColoredLocked(casterSess, fmt.Sprintf(lineWaits, ae.Name, old.Name), lineWaitsRGB)
		}
		return true
	}
	if ae.PowerTick < old.PowerTick {
		log.Printf("Cast: %s's %q on %s does nothing: %q gives more", caster.Name, ae.Name, t.Name, old.Name)
		if casterSess != nil {
			w.sendColoredLocked(casterSess, fmt.Sprintf(clarityWeaker, t.Name), castRefusalRGB)
		}
		return false
	}
	// no tick at once: the next is the old one's, or the next regular tick
	// when the old one's is due (as placeHoTLocked)
	next := old.NextTick
	if !next.After(now) {
		next = w.nextRegularTick(now, now)
	}
	ae.NextTick = next
	for _, e := range append([]*ActiveEffect(nil), t.Effects...) {
		if clarityRivals(e, ae) && (e.PowerTick == ae.PowerTick || !e.outlasts(ae)) {
			w.removeEffectLocked(t, e.SpellID) // a weaker one with longer left stays, waiting (buffwait.go)
		}
	}
	return true
}

// npcResistOffPct is how many points the arcane resist debuffs on a creature
// take off its chance to resist, in percent (see the file's comment): the
// strongest one's.
func npcResistOffPct(npc *NPC, now time.Time) int {
	off := npcArcaneOff(npc, now)
	if off == 0 {
		return 0
	}
	return int(math.Round(resistDebuffShare(off) * 100))
}

// npcArcaneOff is how far a creature's arcane resist is lowered now: the
// strongest debuff of it on the creature (debuffs of a kind do not add), 0 for
// none.
func npcArcaneOff(npc *NPC, now time.Time) int {
	if npc == nil {
		return 0
	}
	off := 0
	for _, e := range npc.Effects {
		if now.Before(e.Until) {
			off = max(off, -e.Mods.AR)
		}
	}
	return off
}

// arcaneDebuffPer is how many points of a creature's arcane debuff make one
// percent more arcane damage on it (arcaneDebuffed; ours: Paralytic
// Punishment's 125 and a tenth of 300 INT is 10% more).
const arcaneDebuffPer = 15

// creatureResists is a hit n (negative) or a tick of a spell of that resist on a
// creature strong in that resist, its template's resist_kind (petition 1178,
// a GM, of the lava centipede: "very resistant to FR. Not immune, but very strong
// to it"): it does not take resist_pct percent of it (or the kind's own, "LR:75":
// templateResistPct), less what a debuff of that kind on it takes off
// (npcResistKindPct), and at least 1 lands (none at 100 under the elemental model: elemental.go). Then its template's taken_resist percent
// of the resist (petition 1944: the Plane of Disease's raid bosses' "LR:115"), at
// least 1 again. Any other as it is. Its chance to resist a spell whole is another
// matter: that goes by the levels.
func creatureResists(resist Stat, npc *NPC, n int, now time.Time) int {
	if npc == nil || n >= 0 || resist == StatNone {
		return n
	}
	if resist == StatCR && npc.coldImmune {
		return 0
	}
	if npc.Owner != 0 {
		taken, _ := npc.petElementalHit(resist, -n, now, 1)
		n = -taken
	} else {
		n = creatureHitAtResist(n, npc.effectiveResistPct(resist, now))
	}
	if n == 0 || npc.tmpl == nil {
		return n
	}
	if pct := templateTakenPct(npc.tmpl.TakenResist, resist); pct != 100 {
		n = min(int(math.Round(float64(n)*float64(pct)/100)), -1)
	}
	return n
}

// creatureResistPct is how strong a creature is in that resist now, in percent
// (effectiveResistPct), as creatureResists takes it; 0 for none.
func creatureResistPct(resist Stat, npc *NPC, now time.Time) int {
	if npc == nil || resist == StatNone {
		return 0
	}
	return npc.effectiveResistPct(resist, now)
}

// effectiveResistPct is the monster percentage for one element, including
// the strongest active resistance debuff. Pet sheets supply their six bases.
func (npc *NPC) effectiveResistPct(resist Stat, now time.Time) int {
	if !elementStat(resist) {
		return 0
	}
	pct := 0
	var t *ClassTemplate
	switch {
	case npc.Charm != nil:
		if t = npc.Charm.resists; t == nil {
			t = npc.tmpl
		}
	case npc.sheet != nil:
		pct = npc.sheet.resist(resist)
	case npc.petResists != nil:
		t = npc.petResists
	default:
		t = npc.tmpl
	}
	if t != nil {
		pct = templateResistPct(t.ResistKind, t.ResistPct, resist)
	}
	if npc.Owner != 0 {
		for _, effect := range npc.Effects {
			if now.Before(effect.Until) {
				pct += max(0, effect.Mods.get(resist))
			}
		}
	}
	return max(0, min(pct, npcResistMax)-npcResistKindPct(npc, resist, now))
}

// creatureHitAtResist takes a signed HP change and the effective mob resistance.
func creatureHitAtResist(n, pct int) int {
	if pct <= 0 || n >= 0 {
		return n
	}
	if !legacyResists() {
		return -npcElementalDamage(-n, pct, 1)
	}
	return min(int(math.Round(float64(n)*float64(100-pct)/100)), -1)
}

// templateTakenPct is the percent of a resist's damage a template of that taken_resist takes
// (database.TakenResistPct: "LR:115"); 100 for a resist it does not name.
func templateTakenPct(kinds string, resist Stat) int {
	if kinds == "" {
		return 100
	}
	for _, k := range strings.Split(kinds, ",") {
		if kind, pct, ok := database.TakenResistPct(k); ok && shieldResistStat(kind) == resist {
			return pct
		}
	}
	return 100
}

// resistKindHas is whether a template's resist_kind names that resist: one, or several
// with commas (the guide's Rallos Zek: every nuke but arcane does "close to nothing"),
// each with its own percent or not ("LR:75").
func resistKindHas(kinds string, resist Stat) bool {
	for _, k := range strings.Split(kinds, ",") {
		if kind, _, ok := database.ResistKindPct(k); ok && shieldResistStat(kind) == resist {
			return true
		}
	}
	return false
}

// templateResistPct is the percent of a resist's damage a template of that resist_kind and
// resist_pct does not take: the kind's own percent when it gives one ("LR:75"), else
// resist_pct for a kind it names, else none.
func templateResistPct(kinds string, pct int, resist Stat) int {
	for _, k := range strings.Split(kinds, ",") {
		kind, own, ok := database.ResistKindPct(k)
		if !ok || shieldResistStat(kind) != resist {
			continue
		}
		if own > 0 {
			return own
		}
		return max(pct, 0)
	}
	return 0
}

// arcaneDebuffed is a hit n (negative) or a tick of a spell of that resist on a
// creature, as hard as its arcane debuff makes it (petition 1176: "It
// should have a noticeable impact on resists for AR, and even increase AR
// damage a bit from the resist debuff"): arcane's alone, the debuff's other
// half being the resist it takes off (npcResistOffPct). Any other as it is.
func arcaneDebuffed(resist Stat, npc *NPC, n int, now time.Time) int {
	if resist != StatAR || n >= 0 {
		return n
	}
	pct := npcArcaneOff(npc, now) / arcaneDebuffPer
	if pct <= 0 {
		return n
	}
	return int(math.Round(float64(n) * (1 + float64(pct)/100)))
}
