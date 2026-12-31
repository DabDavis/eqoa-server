package entity

import (
	"slices"

	"github.com/eqoa/server/internal/database"
)

// genericcrit.go — the crit and rampage of the creatures with no template of their own (the user,
// 2026-12-02, on a camp of level 28-31 warriors and shadow knights that never crit: "every not
// caster type mob ... should crit", and "once mobs are level 50 or 51 and up, the melee versions
// should rampage aka aoe crit, as a second cooldown crit").
//
// The era's sources: SOE's creatures "pulled from a generic list of abilities based upon the class
// and level of the npc", a basilisk's being "the generic warrior crit and rampage abilities" (an SOE
// post of November 2004, quoted on Allakhazam); Prima's 2003 bestiary gives every creature of a
// fighting kind "Critical Hits" (the warrior kind "Rampage (AE Melee) at high levels" beside them)
// and its casters spells alone. Until this, a creature crit only by a template (the roamer's, given
// by name), so a camp no one had given one never did.
//
// A creature with no template (npctemplate names none for its row or its name) that is no were
// (werecrit.go) fights by the roamer's crit and rampage (database.RoamerTemplateName) when the
// world's generic crits are on (SetGenericCrits: world.creature_crits) and its own class (npcclass)
// is a fighting one: a warrior, ranger, paladin, shadow knight, monk, bard or rogue (0-6), never a
// caster. Never an NPC with the NPC bit (0x80: no one attacks it), a pet or a dummy
// (templateForLocked). Of the roamer's row it takes its special (its name, figure, visual and
// clock, and special_from: the roamer's 10; critlevel.go softens it below 20) and its rampage
// (database.RoamerRampage: from 50, a warrior's or a monk's, on those in front of it), nothing
// else: its class, hit points, melee and casts stay its own. A GM's edit of the roamer row counts
// for these too; with no roamer row, none of them fights by it.

// genericTemplateName names a copy of the roamer's for a creature of no template.
const genericTemplateName = "generic"

// genericLastFighter is the last fighting class (Rogue): classes 0-6 fight, 7-14 cast.
const genericLastFighter = 6

// SetGenericCrits turns the generic crit of the creatures with no template on or off (the file's
// doc: off in a world NewWorld makes, on in the server unless world.creature_crits is false) and
// gives every NPC its template again.
func (w *World) SetGenericCrits(on bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.genericCrits == on {
		return
	}
	w.genericCrits = on
	for _, npc := range w.NPCs {
		w.applyTemplateLocked(npc)
	}
}

// ownClass is the NPC's own class, a template's aside.
func (n *NPC) ownClass() int {
	if n.tmpl != nil {
		return n.tbase.class
	}
	return n.Class
}

// genericTemplateLocked is the template a creature of none fights by (the file's doc), nil for
// none. Must be called with the lock held.
func (w *World) genericTemplateLocked(npc *NPC) *ClassTemplate {
	if !w.genericCrits || npc.NPCType&0x80 != 0 {
		return nil
	}
	if c := npc.ownClass(); c < 0 || c > genericLastFighter {
		return nil
	}
	r := w.templates.byName[database.RoamerTemplateName]
	if r == nil {
		return nil
	}
	if d := w.templates.generic[r]; d != nil {
		return d
	}
	d := genericTemplateOf(r)
	if w.templates.generic == nil {
		w.templates.generic = map[*ClassTemplate]*ClassTemplate{}
	}
	w.templates.generic[r] = d
	return d
}

// genericTemplateOf is the copy of the roamer's template r a creature of none fights by: r's special
// and its rampage, at the creature's own class, hit points and melee.
func genericTemplateOf(r *ClassTemplate) *ClassTemplate {
	d := &ClassTemplate{ClassTemplate: database.ClassTemplate{Name: genericTemplateName, Class: -1, HPPct: 100,
		TakenPct: 100, MeleePct: 100, Special: r.Special, SpecialChance: r.SpecialChance,
		SpecialDamage: r.SpecialDamage, SpecialFixed: r.SpecialFixed, SpecialFX: r.SpecialFX,
		SpecialEvery: r.SpecialEvery, SpecialFirst: r.SpecialFirst, SpecialJitter: r.SpecialJitter, SpecialAway: r.SpecialAway,
		SpecialFrom: r.SpecialFrom}, generic: true}
	if r.areaRampage != nil {
		a := *r.areaRampage
		a.Classes = slices.Clone(a.Classes)
		d.areaRampage = &a
		d.Abilities = []database.TemplateAbility{a} // its row as sameTemplateContent compares it
	}
	return d
}
