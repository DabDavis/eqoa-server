package entity

import (
	"log"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/eqoa/server/internal/session"
)

// area.go — area spells: a spell that lands on everything within a radius of
// its target or of its caster, up to a cap (a GM's review, F3 pass 19). Until
// now the wizard's storms and maelstroms, the magician's storms, the warrior's
// shouts and the cleric's Undead line landed on their one target.
//
// Which spells, read from their lines as EQOA-Data's lists word them and
// spelleffect keeps them (ReadSpellArea), and where a line says nothing, by
// name:
//
//   - "Target, Decrease Hitpoints by 210 aoe Decrease Hitpoints by 90": the
//     target takes the first figure, everything round it the one after the
//     area word (the storms and maelstroms, the Undead line), also worded
//     "Aoe by 8", "AOE by Decrease Hitpoints by 16", "aoe 390" and "AE 856".
//     A scale the line gives one share and not the other is the spell's, so
//     both take it (the maelstroms' DEX after the area's figure, the furies'
//     before it); a share with its own keeps it ("Decrease HP by 160 ;
//     Increase 30% based on WIS, AOE Decrease HP by 88 ; Increase 15% based
//     on WIS": until now the target's 30% was read as the rest's 15%).
//   - a bare "AOE" ("Target, Increase Hate by 100 ; Increase 10% based on
//     STR, AOE", the shouts): the whole spell on everything in the area.
//   - a group's radius ("Group, buff Hp by 63 Modified 25% based on CHA,
//     Radius 15", "15rad", Group Valor's "30rad"): the cleric's group heals,
//     "a healing wave that washes over the caster's group" (Wave of Health's
//     own description), and by name the ranks whose lines give none (Tide and
//     Wave of Health and of Glory). A radius on a line of one target is not an
//     area (Valor's "30rad", beside Group Valor's).
//   - "PB AE", "point blank", "around the caster", "around the target": no
//     list has them; a GM's words.
//   - Lightning Maelstrom, whose line names no area: every other maelstrom is
//     a storm's figures with a DEX scale (Fire Storm's and Fire Maelstrom's 82
//     and 36 ... Pillar of Flame's and Fiery Maelstrom's 764 and 326), and the
//     wizard's spell of its 846 is Lightning Column, "846 aoe 360", so its
//     others take 360 (ours, by that pattern).
//
// Where the area lies: round its caster for a group's spell, a Self line, the
// PB words and a taunt (a shout, by its name, or a line of hate alone:
// EQOA-Data's masteries list calls Hero Shout, whose ranks turn the warrior's
// taunts into the shouts, an "AoE taunt"); round its target otherwise.
//
// Who is in it is chosen as the cast begins, as its target is, for the cast's
// 0x00B1 names them; each takes its share at the landing if it is still
// there, alive, with nothing between it and the caster or the centre (sight.go:
// a rock, a tree's trunk, a wall and a floor all stop an area spell) and, a
// creature, one anyone may attack (cast.go tests no range at the landing for the
// target either). A group's spell needs its caster's sight alone, no centre's
// (the owner, 2026-11-18: no heal without a line of sight):
//
//   - a harmful spell's are creatures: never a player, nor a pet or a charmed
//     creature, nor an NPC with the NPC bit (0x80: no one may attack it), nor
//     one across the water's edge from the caster (water.go), nor for a spell
//     for undead alone anything living (undead.go). Each is the caster's hit
//     on it, as a single target's is: its own roll, its hate, its call to the
//     helpers of its faction (socialaggro.go), its kill;
//   - a group's are the caster's group alive in its world and their pets, the
//     caster its own target;
//   - any other spell that helps (no list has one: a GM's row) lands on every
//     player and player's pet in it;
//   - whatever helps passes over its caster's foes (areaFoeLocked): its duel
//     opponent, a flagged PvP foe, and their pets.
//
// The nearest come first, the cast's own target counting, up to the cap.
//
// What players see: the cast's one 0x00B1, as before, now naming its others in
// the count and the ids CLIENT's CastingCombat reads; it hands them to the
// visual as its secondary targets (VISpellEffectSystem::Play), each playing
// the effect's Area event list (VISpellEventDriver). A 0x00B1 names seven at
// most: CLIENT copies them into int actors[8] and ends the list with -1. Each
// hit's figure is its own 0x00DB, as a single target's.
//
// Ours, not measured (no capture holds an area spell, and no list gives an
// area's radius but the group heals'): the radii, the cap, choosing the others
// as the cast begins, Lightning Maelstrom's 360 and the group heals by name.
// Rampage, which EQOA-Data's masteries list calls a "High-damage AoE taunt", is
// left a spell of one target: its line says nothing of an area, and its
// record's recast is 3 s. A GM sets any spell's centre, radius and cap (table
// spellarea, the GM panel's "Spell areas": AreaRule).
//
// A cone (the owner, 2026-11-11: "lets make cleave hit up to 3 in a frontal
// cone"; no line words one, only a GM's row, centre 3): its apex the caster,
// aimed at its own target (a melee strike swings at what it strikes; with no
// target, or one standing on the caster, the caster's facing), reaching
// ConeRadius past the caster (melee reach, attack.go's 4.5 centre to centre,
// and a little for where the positions lag) plus each creature's own reach
// allowance (reach.go: +3 large, +5 huge), within its half-angle (ConeHalfAngle
// on either side, the angle taken on the ground: x and z). Its own target is hit
// wherever it stands, as any area spell's is; its others are the foes in the
// cone by the same rules as any harmful area's (the creatures one may attack,
// a flagged caster's PvP foes, nothing hidden by a wall from the caster), the
// nearest the caster first, up to its cap with its own target counted. Ours:
// the radius and the angle (no list words a cone).

// The radii and the cap: ours.
const (
	// AreaRadius is how far round its target an area spell reaches, and a
	// group's or a heal's round its caster when its line gives none: the
	// cleric's group heals' "Radius 15", the one radius the lists give.
	AreaRadius float32 = 15
	// ShoutRadius is how far round its caster a harmful spell reaches: the
	// fight round the caster and those beside it, not the next camp (a
	// shout's hate starts a fight with all it reaches).
	ShoutRadius float32 = 10
	// AreaMaxTargets is the most an area spell lands on, its own target among
	// them, where no GM's row caps it. It was the target and the seven others
	// a 0x00B1 can name (8); the owner, 2026-11-27 (Heirloom petition 3398,
	// "aes arent hitting every mob during ae xping"): "make it no limit if
	// within range". Every creature in its radius is hit; the ones past the
	// seven a 0x00B1 names take the spell unnamed (areaShown): each hit's own
	// 0x00DB shows its figure, the visual plays on the target and the seven.
	// A GM's row's cap (spellarea.maxtargets: a cleave's cone of 3) still holds.
	AreaMaxTargets = math.MaxInt32
	// areaShown is the most others a 0x00B1 names: CLIENT's CastingCombat
	// copies them into int actors[8] and ends the list with -1, so an eighth
	// would write past it.
	areaShown = 7
	// areaRadiusMost and areaMaxMost bound a GM's row.
	areaRadiusMost float32 = 100
	areaMaxMost            = 64
	// ConeRadius is how far past its caster a cone reaches when its row gives
	// no radius: melee reach (meleeReach, 4.5 centre to centre) and 1.5 for
	// where the positions lag; a creature's own reach allowance on top.
	ConeRadius float32 = 6
	// ConeHalfAngle is a cone's half-angle in degrees when its row gives none:
	// a 120-degree arc in front of its caster.
	ConeHalfAngle float32 = 60
	// coneReachMost is the most a creature's reach allowance adds (reach.go's
	// huge, +5), for the spatial query.
	coneReachMost float32 = 5
)

// AreaCentre is where an area spell's area lies.
type AreaCentre int

const (
	AreaNone     AreaCentre = iota // a spell of one target
	AreaOnTarget                   // round its target ("Target AE")
	AreaOnCaster                   // round its caster ("PB AE", a taunt, a group's)
	AreaCone                       // a cone in front of its caster, aimed at its target (a GM's row: Cleave)
)

// SpellArea is an area spell's area: its line's reading (ReadSpellArea) and a
// GM's row over it (With).
type SpellArea struct {
	Centre AreaCentre
	Radius float32 // its line's or its row's; 0: its kind's (radiusFor)
	Max    int     // its row's cap; 0: AreaMaxTargets
	Cone   float32 // a cone's half-angle in degrees; 0: ConeHalfAngle
	// Effects is what its others take; nil: the spell's own
	Effects []SpellEffect
	// GroupOfTarget makes a helping area's others its target's group alone,
	// not every friend in it (the effects JSON's "target_group": Ahrianna's
	// Generous Gift, "transfers power from caster to target, also provides
	// target's group with small power insta as well", TeamJosh's level 60
	// list; the owner, 2026-12-05)
	GroupOfTarget bool
	// Why is what made it one, for the log
	Why string
}

// AreaRule is a GM's row of table spellarea: Centre AreaRuleLine as the
// spell's line reads, AreaRuleTarget round its target, AreaRuleCaster round
// its caster, AreaRuleCone a cone in front of its caster, AreaRuleNone not an
// area spell; Radius and Max 0 as its line or its kind has them; Cone a cone's
// half-angle in degrees (0: ConeHalfAngle).
type AreaRule struct {
	Centre int
	Radius float32
	Max    int
	Cone   float32
}

// The centres a spellarea row names.
const (
	AreaRuleNone   = -1
	AreaRuleLine   = 0
	AreaRuleTarget = 1
	AreaRuleCaster = 2
	AreaRuleCone   = 3
)

// With is the area as a GM's row has it.
func (a SpellArea) With(r AreaRule) SpellArea {
	switch r.Centre {
	case AreaRuleNone:
		return SpellArea{}
	case AreaRuleTarget:
		a.Centre = AreaOnTarget
	case AreaRuleCaster:
		a.Centre = AreaOnCaster
	case AreaRuleCone:
		a.Centre = AreaCone
		if r.Cone > 0 {
			a.Cone = min(r.Cone, 180)
		}
	}
	if a.Centre == AreaNone {
		return a
	}
	if r.Radius > 0 {
		a.Radius = min(r.Radius, areaRadiusMost)
	}
	if r.Max > 0 {
		a.Max = min(r.Max, areaMaxMost)
	}
	a.Why = strings.TrimSpace(a.Why + " (a GM's row)")
	return a
}

// radiusFor is how far the area reaches: its own radius, else its kind's.
func (a SpellArea) radiusFor(harmful bool) float32 {
	switch {
	case a.Radius > 0:
		return a.Radius
	case a.Centre == AreaCone:
		return ConeRadius
	case harmful && a.Centre == AreaOnCaster:
		return ShoutRadius
	}
	return AreaRadius
}

// most is the most it lands on, its own target among them.
func (a SpellArea) most() int {
	if a.Max > 0 {
		return a.Max
	}
	return AreaMaxTargets
}

// mostOfGroup is the most a group's area lands on when n of its group and their
// pets are in it: a GM's row's cap, else all of them. AreaMaxTargets never held a
// group of four and its pets back, and a raid group's others past the seven a
// 0x00B1 names (areaSeenLocked) take the spell unnamed.
func (a SpellArea) mostOfGroup(n int) int {
	if a.Max > 0 {
		return a.Max
	}
	return n
}

var (
	// reAreaWord is the area word, where the target's share ends: "aoe",
	// "ae" (Thunderous Fury's "AE 856"), a GM's "PB AE"; not "group/aoe" or
	// "(aoe)" in an epic's notes
	reAreaWord = regexp.MustCompile(`(^|[\s,;])(?:pb\s*)?(?:aoe|ae)($|[\s,;])`)
	// reTypeNote is a note on an area's kind after its figure: "Decrease
	// Hitpoints by 90 - Lightning Based AoE"
	reTypeNote = regexp.MustCompile(`\s+-\s+[a-z]+ based aoe\b`)
	// reHasScale is a scale in a share's words
	reHasScale = regexp.MustCompile(`\d+\s*%\s*(?:based on|mod by|modified by|by)\s+[a-z]`)
	// reRadius is a radius in a line: "Radius 15", "15rad", "30rad"
	reRadius = regexp.MustCompile(`\bradius\s*(\d+(?:\.\d+)?)\b|\b(\d+(?:\.\d+)?)\s*rad(?:ius)?\b`)
	// reOnCaster and reOnTarget are a GM's words for where the area lies
	reOnCaster = regexp.MustCompile(`\bpb\s*(?:aoe|ae)\b|\bpoint[- ]blank\b|\baround (?:the )?(?:caster|you|self)\b`)
	reOnTarget = regexp.MustCompile(`\btarget\s+(?:aoe|ae)\b|\baround (?:the )?(?:target|it)\b`)
	// reShout is a shout: its caster's own voice
	reShout = regexp.MustCompile(`\bshouts?\b`)
	// reAreaFigure is an area's figure alone: "by 8", "856", "by 50 to 60"
	reAreaFigure = regexp.MustCompile(`^(?:by\s+)?(\d+)(?:\s+to\s+(\d+))?$`)
)

// areaNames are the area spells whose lines say nothing of it, by name (the
// file's doc): a group's, round its caster, or a harmful one round its
// target, and what its others take in an area's words ("": the spell's own).
var areaNames = map[string]struct {
	group bool
	words string
}{
	"lightning maelstrom": {words: "decrease hitpoints by 360"},
	"tide of health":      {group: true},
	"tide of glory":       {group: true},
	"wave of health":      {group: true},
	"wave of glory":       {group: true},
}

// ReadSpellArea is a spell's area as its line (or where the line says
// nothing, its name) gives it, the file's doc; AreaNone for a spell of one
// target. d is the line read (ParseSpellNamed).
func ReadSpellArea(name, line string, d SpellDef) SpellArea {
	if d.Area != nil {
		return *d.Area // the workbook's (spelljson.go)
	}
	if strings.TrimSpace(line) == "" {
		line = DefaultSpellLine(name)
	}
	// nothing to spread (an epic's notes), or a pet, a charm, an illusion
	if len(d.Effects) == 0 || d.Summons() || d.Charms() || d.FormKind != FormNone {
		return SpellArea{}
	}
	text := reTypeNote.ReplaceAllString(strings.ToLower(strings.TrimSpace(line)), "")
	n := strings.ToLower(strings.TrimSpace(name))
	named, byName := areaNames[n]
	words, worded := areaWords(text)
	if d.Target == TargetGroup {
		switch m := reRadius.FindStringSubmatch(text); {
		case m != nil:
			return SpellArea{Centre: AreaOnCaster, Radius: radiusOf(m), Why: "a group's " + strings.TrimSpace(m[0])}
		case worded:
			return SpellArea{Centre: AreaOnCaster, Effects: areaShare(words, d), Why: "a group's area"}
		case byName && named.group:
			return SpellArea{Centre: AreaOnCaster, Why: "a group heal, by its name"}
		}
		return SpellArea{}
	}
	switch {
	case worded || reOnCaster.MatchString(text) || reOnTarget.MatchString(text):
		return SpellArea{Centre: areaCentre(n, text, d), Effects: areaShare(words, d), Why: "its line"}
	case byName && !named.group && d.Harmful:
		return SpellArea{Centre: AreaOnTarget, Effects: areaShare(named.words, d), Why: "its name"}
	}
	return SpellArea{}
}

// radiusOf is a reRadius match's figure.
func radiusOf(m []string) float32 {
	s := m[1]
	if s == "" {
		s = m[2]
	}
	r, _ := strconv.ParseFloat(s, 32)
	return float32(r)
}

// areaCentre is where a spell's area lies (the file's doc).
func areaCentre(name, text string, d SpellDef) AreaCentre {
	switch {
	case reOnCaster.MatchString(text):
		return AreaOnCaster
	case reOnTarget.MatchString(text):
		return AreaOnTarget
	case d.Target == TargetSelf || reShout.MatchString(name) || hateAlone(d):
		return AreaOnCaster
	}
	return AreaOnTarget
}

// hateAlone reports a line of hate alone: a taunt.
func hateAlone(d SpellDef) bool {
	for _, e := range d.Effects {
		if e.Kind != EffectHate {
			return false
		}
	}
	return len(d.Effects) > 0
}

// areaWords is what a line says after its area word, to the end of that
// clause ("decrease hitpoints by 36 ; increase 30% based on dex", "by 8",
// "856"; "" for a bare AOE), and whether it has an area word. text is lower
// case.
func areaWords(text string) (string, bool) {
	loc := reAreaWord.FindStringSubmatchIndex(text)
	if loc == nil {
		return "", false
	}
	rest := text[loc[4]:]
	if i := strings.IndexByte(rest, ','); i >= 0 {
		rest = rest[:i]
	}
	return strings.Trim(rest, " ;."), true
}

// targetsShare is a line as its target's share reads (ParseSpellText), its
// area's words taken out: "target, decrease hitpoints by 210 aoe decrease
// hitpoints by 90 ; increase 30% based on dex" is "target, decrease hitpoints
// by 210 ; increase 30% based on dex". A scale after the area's figure is the
// spell's, the target's too, unless the target's share has its own (the
// file's doc). text is lower case.
func targetsShare(text string) string {
	text = reTypeNote.ReplaceAllString(text, "")
	loc := reAreaWord.FindStringSubmatchIndex(text)
	if loc == nil {
		return text
	}
	before := strings.TrimRight(text[:loc[3]], " ,;")
	clause, after := text[loc[4]:], ""
	if i := strings.IndexByte(clause, ','); i >= 0 {
		clause, after = clause[:i], clause[i:]
	}
	own := before
	if i := strings.LastIndexByte(own, ','); i >= 0 {
		own = own[i+1:]
	}
	if i := strings.IndexByte(clause, ';'); i >= 0 && !reHasScale.MatchString(own) {
		before += " " + strings.TrimSpace(clause[i:])
	}
	return before + after
}

// areaShare is what an area's others take, from its words (areaWords): nil
// for the spell's own; a figure alone ("by 8", "AE 856") is the target's hit
// at that figure. A scale its words leave out is the target's hit's (the
// file's doc).
func areaShare(words string, d SpellDef) []SpellEffect {
	words = strings.TrimSpace(words)
	if words == "" {
		return nil
	}
	// the target's hit: its first effect with a figure that is not its
	// caster's own
	hit := -1
	for i, e := range d.Effects {
		if !e.Self && e.Amount != 0 {
			hit = i
			break
		}
	}
	if m := reAreaFigure.FindStringSubmatch(words); m != nil {
		if hit < 0 {
			return nil
		}
		e := d.Effects[hit]
		lo := atoi(m[1])
		hi := max(atoi(m[2]), lo)
		if e.Amount < 0 {
			e.Amount, e.AmountMax = -hi, -lo
		} else {
			e.Amount, e.AmountMax = lo, hi
		}
		return []SpellEffect{e}
	}
	// "by Decrease Hitpoints by 16" (Minor Energy Storm)
	share := ParseSpellText("target, " + strings.TrimPrefix(words, "by ")).Effects
	if len(share) == 0 {
		return nil
	}
	if hit >= 0 && d.Effects[hit].Scale != StatNone {
		for i := range share {
			if share[i].Scale == StatNone && share[i].Kind == d.Effects[hit].Kind {
				share[i].Scale, share[i].ScalePct = d.Effects[hit].Scale, d.Effects[hit].ScalePct
			}
		}
	}
	return share
}

// areaCone is a cone area as it stands: its apex, the unit direction it is
// aimed along on the ground, the cosine of its half-angle and its radius.
type areaCone struct {
	x, y, z    float32
	dx, dz     float32
	cosHalf, r float32
}

// coneOf is a's cone with its apex at (x, y, z) and aimed at (tx, tz), or along
// facing (CLIENT's heading: x along sin, z along cos) when there is nothing to
// aim at (aim false, or the aim on the apex); nil for an area not a cone.
func (a *SpellArea) coneOf(x, y, z, facing float32, aim bool, tx, tz float32) *areaCone {
	if a.Centre != AreaCone {
		return nil
	}
	c := &areaCone{x: x, y: y, z: z, r: a.radiusFor(true)}
	half := a.Cone
	if half <= 0 {
		half = ConeHalfAngle
	}
	c.cosHalf = float32(math.Cos(float64(min(half, 180)) * math.Pi / 180))
	dx, dz := tx-x, tz-z
	if l := float32(math.Hypot(float64(dx), float64(dz))); aim && l > 0.01 {
		c.dx, c.dz = dx/l, dz/l
	} else {
		s, co := math.Sincos(float64(facing))
		c.dx, c.dz = float32(s), float32(co)
	}
	return c
}

// holds reports (x, y, z) in the cone, extra (a creature's reach allowance)
// past its radius, and how far it stands from the apex. One on the apex is in
// it.
func (c *areaCone) holds(x, y, z, extra float32) (bool, float32) {
	d := dist3(x, y, z, c.x, c.y, c.z)
	if d > c.r+extra {
		return false, d
	}
	ox, oz := x-c.x, z-c.z
	l := float32(math.Hypot(float64(ox), float64(oz)))
	if l < 0.01 {
		return true, d
	}
	return (ox*c.dx+oz*c.dz)/l >= c.cosHalf-1e-6, d
}

// inArea reports (x, y, z) in an area: in its cone (extra past its radius), or
// for an area not a cone within r of (cx, cy, cz); and how far it stands from
// the centre (a cone's apex).
func inArea(cone *areaCone, cx, cy, cz, r, x, y, z, extra float32) (bool, float32) {
	if cone != nil {
		return cone.holds(x, y, z, extra)
	}
	d := dist3(x, y, z, cx, cy, cz)
	return d <= r, d
}

// queryRadius is how far round its centre an area's spatial query looks: a
// cone's radius and the largest reach allowance, else r.
func queryRadius(cone *areaCone, r float32) float32 {
	if cone != nil {
		return cone.r + coneReachMost
	}
	return r
}

// playerConeLocked is a player's cast's cone (areaCone), aimed at its own
// first target; nil for an area not a cone. Must be called with the lock held.
func (w *World) playerConeLocked(p *Player, cs *castState) *areaCone {
	if cs.spell.Area.Centre != AreaCone {
		return nil
	}
	var tx, tz float32
	aim := false
	if len(cs.targets) > 0 {
		if t := w.Players[cs.targets[0]]; t != nil && t != p {
			tx, tz, aim = t.X, t.Z, true
		} else if npc := w.NPCs[cs.targets[0]]; npc != nil {
			tx, tz, aim = npc.X, npc.Z, true
		}
	}
	return cs.spell.Area.coneOf(p.X, p.Y, p.Z, p.Facing, aim, tx, tz)
}

// areaNear is one of an area's others and how far it stands from its centre.
type areaNear struct {
	id   EntityID
	dist float32
}

// areaStartLocked chooses an area spell's others as its cast begins
// (cs.others, the nearest first, the cast's own targets counting to the cap),
// for its 0x00B1 names them. A group's are its members and their pets within
// its radius of the caster, the caster its own target; a harmful spell lands
// on no player but a flagged caster's foes (pvp.go), so one cast round its
// caster with no target (a shout with no target word) has none of its own.
// Must be called with the lock held.
func (w *World) areaStartLocked(p *Player, cs *castState, now time.Time) {
	a := &cs.spell.Area
	if a.Centre == AreaNone || w.SpatialIndex == nil {
		return
	}
	if isAreaTaunt(&cs.spell) {
		*a = a.asTaunt() // round its caster, every creature in it (the doc below)
	}
	d := &cs.spell.Def
	r := a.radiusFor(d.Harmful)
	var near []areaNear
	centre := "caster"
	most := a.most()
	// a group's by its record's scope or its line's word
	if pct := d.Resurrects(); pct > 0 && (cs.spell.Scope == 2 || d.Target == TargetGroup) {
		if w.rezNamesAnotherLocked(cs.targets, p) { // resurrect.go: that one's alone
			return
		}
		near = w.rezGroupNearLocked(p, pct, r, now)
		most = a.mostOfGroup(len(near) + 1)
		if len(near) > 0 && (!rezDue(p, pct, now) || p.RezReturn.waiting(now)) {
			cs.targets = nil // its caster has nothing to recover, or an offer waiting: the group's alone
		} else {
			cs.targets = []EntityID{p.ServerID}
		}
	} else if (cs.spell.Scope == 2 || d.Target == TargetGroup) && !d.Harmful {
		cs.targets = []EntityID{p.ServerID}
		near = w.groupNearLocked(p, r, songNeedsNoSight(p, &cs.spell))
		most = a.mostOfGroup(len(near) + 1)
	} else {
		if d.Harmful {
			var own []EntityID
			for _, id := range cs.targets {
				t := w.Players[id]
				// a creature, a flagged foe (pvp.go), or the duel opponent the cast
				// was aimed at (duelSpellTargetLocked): its target's share is the
				// fight's (duelLandLocked). Until 2026-11-22 the duel opponent was
				// dropped here, so an area spell at it (the Zaoran Plateau fingers,
				// a target-based area) landed on nothing in a duel (petition 2647)
				if t == nil || (pvpAreaAtTarget && p.pvpFoe(t)) || (cs.spell.duel && w.duelFoeLocked(p, id)) {
					own = append(own, id)
				}
			}
			cs.targets = own
		}
		cx, cy, cz := w.areaCentreLocked(p, cs)
		if a.Centre == AreaOnTarget && len(cs.targets) > 0 {
			centre = "target"
		}
		if a.Centre == AreaCone {
			centre = "caster, a cone in front of it,"
		}
		if d.Harmful {
			near = w.areaCreaturesLocked(p, cs, cx, cy, cz, r, now)
			near = append(near, w.areaFoesLocked(p, cs, cx, cy, cz, r)...) // pvp.go: a flagged caster's foes
		} else if a.GroupOfTarget {
			near = w.targetGroupNearLocked(p, cs, cx, cy, cz, r)
		} else {
			near = w.areaFriendsLocked(p, cs, cx, cy, cz, r)
		}
	}
	sort.SliceStable(near, func(i, j int) bool { return near[i].dist < near[j].dist })
	found := len(near)
	if room := max(most-len(cs.targets), 0); len(near) > room {
		near = near[:room]
	}
	cs.others = make([]EntityID, 0, len(near))
	for _, n := range near {
		cs.others = append(cs.others, n.id)
	}
	log.Printf("Cast: %s's %q is an area spell (%s) round its %s within %.0f: %d more of %d found, %d at most in all",
		p.Name, cs.spell.Name, a.Why, centre, r, len(cs.others), found, most)
}

// An AoE taunt (the warrior's shouts: Taunting, Provoking, Baiting, Inciting
// and Goading Shout) takes every creature within ShoutRadius (10) of its
// caster (the owner, 2026-11-17: "aoe taunt for wars should area of effect
// taunt all mobs within 10m"). Until then a spellarea row the EQOAEmu import
// made from the workbook's sheet scope ("AoERadius 10 (Target)", centre 1)
// laid the shouts round their target: on Heirloom on 2026-11-17 a player's shouts
// centred up to 17.6 off him, took creatures 22.6 off him and spared one 6.2
// beside him (out of sight of the target, which the area also needed), and
// the cap of AreaMaxTargets left the rest of a crowd untaunted. Now an area
// taunt lies round its caster whatever a row's centre (its radius and cap are
// still a GM's to set), needs sight of the caster alone, as every area round
// its caster does (sight.go), and with no row's cap takes every creature in it
// (areaMaxMost, the most a row may give): each takes its share as a taunt
// (taunt.go: the top of its hate), its own target its full taunt.

// isAreaTaunt reports an area spell whose every effect is positive hate: a
// taunt round its caster (areaCentre's hateAlone), a cone not among them.
func isAreaTaunt(s *CastSpell) bool {
	a := &s.Area
	if !s.Def.Harmful || a.Centre == AreaNone || a.Centre == AreaCone || !hateAlone(s.Def) {
		return false
	}
	for _, e := range s.Def.Effects {
		if e.Amount <= 0 {
			return false
		}
	}
	for _, e := range a.Effects {
		if e.Kind != EffectHate || e.Amount <= 0 {
			return false
		}
	}
	return true
}

// asTaunt is an area taunt's area (isAreaTaunt): round its caster, a row's
// radius (else ShoutRadius, radiusFor) and a row's cap, else every creature
// in it.
func (a SpellArea) asTaunt() SpellArea {
	a.Centre = AreaOnCaster
	if a.Max <= 0 {
		a.Max = areaMaxMost
	}
	return a
}

// areaCentreLocked is where a cast's area lies now: on its first target for an
// area round its target, else on its caster. Must be called with the lock held.
func (w *World) areaCentreLocked(caster *Player, cs *castState) (x, y, z float32) {
	if cs.from != nil {
		return cs.from.X, cs.from.Y, cs.from.Z // a totem's pulse (totem.go)
	}
	if cs.spell.Area.Centre == AreaOnTarget && len(cs.targets) > 0 {
		if t := w.Players[cs.targets[0]]; t != nil {
			return t.X, t.Y, t.Z
		}
		if npc := w.NPCs[cs.targets[0]]; npc != nil {
			return npc.X, npc.Y, npc.Z
		}
	}
	return caster.X, caster.Y, caster.Z
}

// areaPlaceLocked is where a cast's area stands now (sight.go). Must be called
// with the lock held.
func (w *World) areaPlaceLocked(caster *Player, cs *castState) areaPlace {
	x, y, z := w.areaCentreLocked(caster, cs)
	if cs.from != nil { // a totem's pulse: its sight is the totem's (totem.go)
		return areaPlace{world: cs.from.World, caster: [3]float32{x, y, z}, centre: [3]float32{x, y, z}}
	}
	return areaPlace{world: caster.World, caster: [3]float32{caster.X, caster.Y, caster.Z}, centre: [3]float32{x, y, z},
		onOther: cs.spell.Area.Centre == AreaOnTarget && len(cs.targets) > 0}
}

// areaOfGroup reports a helping spell of a group's, whose others are the
// caster's group in its radius and in its caster's sight, no centre's line
// asked (sight.go).
func (cs *castState) areaOfGroup() bool {
	return !cs.spell.Def.Harmful && (cs.spell.Scope == 2 || cs.spell.Def.Target == TargetGroup)
}

// areaOwnSparedLocked reports a harmful area sparing its own target, a creature,
// with something between it and the caster as it lands (sight.go). Must be
// called with the lock held.
func (w *World) areaOwnSparedLocked(caster *Player, cs *castState, npc *NPC) bool {
	a := &cs.spell.Area
	// only an area round its caster: one round its target needed sight of it to
	// begin (cast.go), and lands on it though its caster has since run behind
	// cover (the owner, 2026-11-13: "they are allowed to hit their target though
	// they may no longer have line of sight")
	return a.Centre == AreaOnCaster && cs.spell.Def.Harmful && npc.World == caster.World &&
		!w.seesCreatureLocked(caster, npc) // as it was looked at to begin (cast.go)
}

// shoutTakesOthersLocked reports a harmful area round its caster (a shout, a
// whirl) with someone in it as it begins besides its own target, own, a creature
// its caster cannot see: a cast at that one goes off for the rest. An area that
// lies elsewhere, and a spell of none, does not. Must be called with the lock
// held.
func (w *World) shoutTakesOthersLocked(p *Player, spell *CastSpell, own EntityID) bool {
	cs := &castState{spell: *spell, targets: []EntityID{own}}
	a := &cs.spell.Area
	if isAreaTaunt(spell) {
		*a = a.asTaunt() // as areaStartLocked lays it
	}
	if a.Centre != AreaOnCaster || w.SpatialIndex == nil {
		return false
	}
	r := a.radiusFor(true)
	return len(w.areaCreaturesLocked(p, cs, p.X, p.Y, p.Z, r, time.Now())) > 0 ||
		len(w.areaFoesLocked(p, cs, p.X, p.Y, p.Z, r)) > 0
}

// areaCreaturesLocked is the creatures a harmful area's others may be (the
// file's doc) within r of (cx, cy, cz) that it reaches (sight.go), the cast's
// own targets left out. Must be called with the lock held.
func (w *World) areaCreaturesLocked(p *Player, cs *castState, cx, cy, cz, r float32, now time.Time) []areaNear {
	undead := cs.spell.Def.undeadOnly()
	place := w.areaPlaceLocked(p, cs)
	cone := w.playerConeLocked(p, cs)
	var out []areaNear
	var seen areaLog
	defer func() { seen.write("begins", p.Name, cs.spell.Name, place) }()
	for _, id := range w.SpatialIndex.QueryRadius(cx, cz, queryRadius(cone, r)) {
		npc := w.NPCs[id]
		if npc == nil || areaHas(cs.targets, id) || npc.Dead || npc.Owner != 0 || npc.NPCType&0x80 != 0 ||
			!w.npcSharesLocked(npc, p) || npc.hiddenAt(now) || challengeBars(npc, p.ServerID) || w.metalSparesLocked(npc, p.ServerID) ||
			moogieSpares(npc, p.ServerID, now) || w.areaSparesLocked(npc) { // Mr. Moogie, but by one who consented (moogie.go); nor npcnoarea's (noarea.go)
			continue
		}
		if w.apartLocked(p, npc) || undead && !w.undeadLocked(npc) { // water.go, undead.go
			continue
		}
		if len(npc.Threats) == 0 && areaDebuffAlone(cs.spell.Def) {
			// an area debuff (no hit, no hate: a shadow knight's screams) lands
			// on what already fights and pulls no one else (a player's petition,
			// 2026-11-20: "Sk debuffs cause enemies to tether (group up and
			// respond even if not being debuffed), even white faced ones like
			// pirates in odus. Shouldn't happen.")
			continue
		}
		if len(npc.Threats) == 0 && w.raidBossLocked(npc) {
			// an area never pulls a raid boss not yet fighting: only its own
			// target does (the owner, 2026-11-13: "mr moogie attacked some
			// players", pulled by a Goading Shout on the Metal Moogie beside him)
			continue
		}
		if in, dd := inArea(cone, cx, cy, cz, r, npc.X, npc.Y, npc.Z, npcReachExtra(npc)); in {
			reached := w.reachesLocked(place, npc.X, npc.Y, npc.Z)
			seen.note(reached, npc.Name, npc.X, npc.Y, npc.Z)
			if reached {
				out = append(out, areaNear{id, dd})
			}
		}
	}
	return out
}

// areaDebuffAlone is whether a harmful area spell only debuffs: none of its
// effects on its targets takes hit points now or over time, or adds hate.
func areaDebuffAlone(d SpellDef) bool {
	if !d.Harmful {
		return false
	}
	for _, e := range d.Effects {
		if e.Self {
			continue
		}
		switch e.Kind {
		case EffectHP, EffectHPTick:
			if e.Amount < 0 {
				return false
			}
		case EffectHate, EffectProc, EffectShield:
			return false
		}
	}
	return true
}

// targetGroupNearLocked is a helping area's others when the area is its
// target's group (SpellArea.GroupOfTarget): the other players of the group its
// first target is in, alive, within r of (cx, cy, cz) and reached by the area
// (sight.go). A target in no group, or not a player, has none. Must be called
// with the lock held.
func (w *World) targetGroupNearLocked(p *Player, cs *castState, cx, cy, cz, r float32) []areaNear {
	if len(cs.targets) == 0 {
		return nil
	}
	t := w.Players[cs.targets[0]]
	if t == nil {
		return nil
	}
	place := w.areaPlaceLocked(p, cs)
	var out []areaNear
	for _, m := range w.spellGroupLocked(t) { // in a raid its group of four (raidgroupspells.go)
		if areaHas(cs.targets, m.ServerID) || m.IsDead() || !SamePlace(m, p) || w.areaFoeLocked(p, m.ServerID) {
			continue
		}
		if dd := dist3(m.X, m.Y, m.Z, cx, cy, cz); dd <= r && w.reachesLocked(place, m.X, m.Y, m.Z) {
			out = append(out, areaNear{m.ServerID, dd})
		}
	}
	return out
}

// areaFriendsLocked is the players and players' pets a helping area's others
// may be within r of (cx, cy, cz) that it reaches (sight.go), the cast's own
// targets left out. Must be called with the lock held.
func (w *World) areaFriendsLocked(p *Player, cs *castState, cx, cy, cz, r float32) []areaNear {
	place := w.areaPlaceLocked(p, cs)
	var out []areaNear
	for _, id := range w.SpatialIndex.QueryRadius(cx, cz, r) {
		if areaHas(cs.targets, id) || w.areaFoeLocked(p, id) {
			continue
		}
		if t := w.Players[id]; t != nil {
			if !t.IsDead() && SamePlace(t, p) {
				if dd := dist3(t.X, t.Y, t.Z, cx, cy, cz); dd <= r && w.reachesLocked(place, t.X, t.Y, t.Z) {
					out = append(out, areaNear{id, dd})
				}
			}
			continue
		}
		if pet := w.NPCs[id]; pet != nil && pet.Owner != 0 && w.Players[pet.Owner] != nil && !pet.Dead && w.npcSharesLocked(pet, p) {
			if dd := dist3(pet.X, pet.Y, pet.Z, cx, cy, cz); dd <= r && w.reachesLocked(place, pet.X, pet.Y, pet.Z) {
				out = append(out, areaNear{id, dd})
			}
		}
	}
	return out
}

// groupNearLocked is a group's area beside its caster: each member alive in
// its world within r of it and in its sight (sight.go), each member's pet (its
// own too) and the group's mercs. unseen takes those out of its sight too (a
// bard's song: songNeedsNoSight). Must be
// called with the lock held.
func (w *World) groupNearLocked(p *Player, r float32, unseen bool) []areaNear {
	members := w.spellGroupLocked(p) // in a raid its group of four (raidgroupspells.go)
	if len(members) == 0 {
		members = []*Player{p}
	}
	var out []areaNear
	add := func(id EntityID, world uint8, x, y, z float32) {
		if w.areaFoeLocked(p, id) {
			return // a group member it duels, or that one's pet
		}
		// in its caster's sight too (sight.go: the owner, 2026-11-18, "healing
		// shouldnt fire if there is no Line of sight")
		if dd := dist3(x, y, z, p.X, p.Y, p.Z); world == p.World && dd <= r && w.instanceOfLocked(id) == p.instanceKey() &&
			(unseen || w.inSightLocked(world, p.X, p.Y, p.Z, x, y, z)) {
			out = append(out, areaNear{id, dd})
		}
	}
	for _, m := range members {
		if m != p && !m.IsDead() {
			add(m.ServerID, m.World, m.X, m.Y, m.Z)
		}
		if pet := w.petOfLocked(m); pet != nil {
			add(pet.ServerID, pet.World, pet.X, pet.Y, pet.Z)
		}
	}
	// the group's mercs, members as its players are (mercgroup.go; a player's
	// petition 1909: until 2026-11-13 a group spell with a radius, a bard's
	// power songs, a group heal, reached its players and pets and no merc)
	for _, id := range w.groupMercsLocked(p, nil, r) {
		if m := w.NPCs[id]; m != nil {
			add(m.ServerID, m.World, m.X, m.Y, m.Z)
		}
	}
	return out
}

// areaFoeLocked reports id, a player or a player's pet, one a helping area
// spell of p's passes over: p's duel opponent (duelFoeLocked), a flagged foe
// (pvpFoe), or a pet either owns, in the fight or not. Until 2026-12-08 a
// helping area took every friend in it: on Heirloom a paladin's self buff with a
// GM's row round its caster landed on his duel opponent, whose heals from it
// then outlasted him. Must be called with the lock held.
func (w *World) areaFoeLocked(p *Player, id EntityID) bool {
	if p == nil || id == p.ServerID {
		return false
	}
	if npc := w.NPCs[id]; npc != nil && npc.Owner != 0 && w.Players[id] == nil {
		if npc.Owner == p.ServerID {
			return false
		}
		id = npc.Owner
	}
	if w.duelFoeLocked(p, id) {
		return true
	}
	return p.pvpFoe(w.Players[id])
}

func areaHas(ids []EntityID, id EntityID) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

// landOthersLocked lands an area spell on its others, each its share, after
// its own targets (cast.go's landLocked). Each must still be there to take it:
// alive, reached by the area as it lands (sight.go), and a creature one anyone
// may still attack (not charmed since). Must be called with the lock held.
func (w *World) landOthersLocked(cs *castState, caster *Player, casterSess *session.Session, now time.Time) {
	if len(cs.others) == 0 || caster.IsDead() {
		return
	}
	share := cs
	if e := cs.spell.Area.Effects; e != nil {
		c := *cs
		c.heals = healsTarget(cs.spell.Def.Effects)
		c.spell.Def.Effects = e
		share = &c
	}
	harmful := cs.spell.Def.Harmful
	group := cs.areaOfGroup()
	place := w.areaPlaceLocked(caster, cs)
	var seen areaLog
	if !group {
		defer func() { seen.write("lands", caster.Name, cs.spell.Name, place) }()
	}
	spared := func(name string, world uint8, x, y, z float32) bool {
		if group {
			// a group's: its caster's line alone, looked at as it began
			// (sight.go, petition 2494): one gone behind something since is
			// still reached
			return false
		}
		reached := w.reachesLocked(place, x, y, z)
		seen.note(reached, name, x, y, z)
		return !reached
	}
	for _, id := range cs.others {
		if !harmful && w.areaFoeLocked(caster, id) {
			continue // a foe since the cast began: a duel begun, a flag raised
		}
		if t := w.Players[id]; t != nil {
			if spared(t.Name, t.World, t.X, t.Y, t.Z) {
				continue
			}
			if harmful {
				// a flagged foe in the splash (pvp.go's areaFoesLocked): the PvP fight's, at its
				// share, while they are foes still
				if caster.pvpFoe(t) {
					c := *share
					c.spell.duel = true
					w.duelLandLocked(&c, caster, casterSess, t, now)
				}
				continue
			}
			w.rezLandLocked(share, caster, casterSess, t, now) // resurrect.go: on the dead too
			if !harmful && !t.IsDead() {
				w.landOnPlayerLocked(share, caster, casterSess, t, now)
			}
			continue
		}
		npc := w.NPCs[id]
		if npc == nil || npc.Dead || spared(npc.Name, npc.World, npc.X, npc.Y, npc.Z) {
			continue
		}
		switch {
		case npc.Owner != 0:
			if songPassesPet(cs, caster, npc) {
				continue // bardsong.go
			}
			if !harmful {
				w.landOnPetLocked(share, caster, casterSess, npc, now) // pet.go
			} else if w.pvpFoePetLocked(caster, npc) != nil {
				// a flagged foe's pet in the splash (pvp.go's areaFoesLocked), as its owner
				c := *share
				c.spell.duel = true
				w.duelLandPetLocked(&c, caster, npc, now)
			}
		case harmful && npc.NPCType&0x80 == 0:
			w.landOnNPCLocked(share, caster, casterSess, npc, now)
		}
	}
}

// areaSeenLocked is an area's others as session s knows them, for its 0x00B1:
// those it sees, the nearest first, areaShown at most. Must be called with the
// lock held.
func (w *World) areaSeenLocked(s *session.Session, others []EntityID) []uint32 {
	var out []uint32
	for _, id := range others {
		if len(out) == areaShown {
			break
		}
		if o := w.objectIDSeenByLocked(s, id); o != 0 {
			out = append(out, o)
		}
	}
	return out
}
