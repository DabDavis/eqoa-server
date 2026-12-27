package entity

import (
	"fmt"
	"log"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/eqoa/server/internal/session"
)

// buffline.go — only the best of a buff line counts on a player (the user,
// 2026-10-29: "Buff stacking: only the best of a line counts").
//
// Until then a buff took off only an earlier cast of the same spell
// (addEffectLocked), so every rank of a line stacked: a level 60 warrior
// with Call to Action, Arms, Combat, Battle, War and Victory and Bellow,
// Roar, Howl, Warcry and Battlecry on had 7,778 hit points for its 3,749
// (claude-notes/balance-20261029.md), and its self AC line (Tough, Iron,
// Steel, Mithril and Immortal Skin, Guard, Immortal Guard) gave the sum of
// seven.
//
// A spell's line (BuffLine) is what it does to its bearer while it lasts and
// to whom it is cast: the kind of each lasting effect, a stat's with the stat
// and which way it moves it (Reckless Force's +STR -AGI is not Furious
// Defense's +AGI -STR), and whether a player or a pet bears it (scope 3),
// as the balance's simulator grouped them (balancesim.go): the ranks of a
// line are the same spell made stronger, and a spell's single, self and
// group forms one line (Courage and Group Courage, the warrior's Iron Skin
// and Iron Will). With every scope a line of its own, a cleric or shaman of
// 45-60 wore both forms and won a red three up every time with 70% of its
// hit points left (claude-notes/balance-20261029.md). Its rank is the
// spell's level. A beneficial spell landing on a player:
//
//   - with an effect of its line of a higher rank on, does not take: the
//     caster is told in red (a spent cast, as the clarity line's weaker one,
//     enchanter.go); but one of stats alone that outlasts it goes on and waits
//     for it to end (buffwait.go, the owner 2026-12-15);
//   - else takes off every effect of its line of its rank or below (a
//     recast of the same spell included, as before; but a weaker one of stats
//     alone that outlasts it stays, waiting) and goes on.
//
// A spell's share on its own caster (lifetap.go: Pillar of Might's AC, cast
// at a creature) is held to its line the same way, untold.
//
// What has rules of its own keeps them: a heal over time (hot.go: the
// strongest tick), the clarity line (enchanter.go), illusions (illusion.go),
// potions and food (potion.go, consumable.go): a line is only read off the
// stat changes, shields, procs, speed, invisibility and power ceilings, so a
// spell that only ticks has none. A pet keeps only the best of a line too
// (pet.go's putOnPetLocked, since 2026-10-30: its AC, AGI, STR and DEX count
// in its fights), untold when it is its own cast; a creature counts only the best
// of a line too (pet.go's bestOfLine; a debuff's line: DebuffLine). An effect kept over a logout keeps its line (buffsave.go); one kept
// before 2026-10-29 has none and stacks until it ends. `balancesim -lines`
// prints every class's lines off a database.

// A spell read from EQOAEmu's workbook (spelljson.go) goes by the workbook's
// rule instead, read from its formula (2026-11-01: every StackType of its
// Spells sheet is one formula of the spell's scope, 1 single target, 2 self,
// 3 group and the areas, 4 the illusions, so a stack type is the class of
// whom it lands on) and its legend ("Used to overwrite lesser buffs of the
// same stack type and statistic effect"; an effect's Level "May be used to
// override lower level buffs that have the same stack type"): its line is its
// stack type, its bearer and its stats, and two such lines are one when their
// stack types and bearers are and they share a stat (sameLine); its rank is
// the workbook's level. So a self buff and a group buff of one stat both
// count, where a line's forms are one line. The rule is the same: a lower
// rank under a higher is refused, a higher takes the lower off, whole (the
// shared stat's spell is one effect). A workbook spell with no stack type has
// no line: nothing it stacks with is refused or taken off (a recast of the
// same spell still replaces itself, addEffectLocked).

// Nested lines (the user, 2026-11-08: "cleric resist buff and the pr/dr buff
// should stack", then "the stronger pr/dr over rides the weaker resist buff,
// but keeps the rest of the resist buffs from the resist buff"): two workbook
// stack lines of one stack type and bearer, not the same stats, the one's all
// within the other's (the cleric's PR/DR line, Endure Ailment to Consume
// Affliction, within its all-resist line, Elemental Ward to Mega's Clutch
// Ward; their group forms the same), are not one line. Both stay on, and each
// stat they share counts the stronger of the two once (sumEffectMods), the
// rest of each as it is. One that would add nothing (no stat of it stronger
// than the other's) is refused, as a lower rank is; one that gives all the
// other did, as strongly or more, takes it off, as a higher rank does. Two
// lines that share a stat but neither holds the other (+STR +DEX against +STR
// +AGI) are one line, as before; so are the same stats (a line's ranks).

// Two procs (petition 1359, 2026-11-11): nested lines that both carry a
// proc (Graal's Final Strike's "stack2 player proc" within Stormblade's
// "stack2 player +INT proc") hold one proc slot between them, so they go as
// one line by rank: the higher rank (the workbook's level) wins, and of two
// of one rank the bigger proc. Until then only their stats were weighed:
// Graal's has none, so Stormblade (49) took Graal's (60) off and Graal's was
// refused under Stormblade, its rank and its bigger proc never looked at.

// A form's buff (petition 1529, 2026-11-11): a workbook spell of the sheet's
// "Alter Appearance" type that is not itself read as an illusion (Scorpion's
// Pestilence, the scorpion form's +DEX +INT +PoT; Form of the Master) has no
// line, as every form has none. Until then Pestilence, of the self stack type
// and sharing +PoT, took the wizard's epic power path buff (Aktrana's
// Cerebral Fortress, 20 minutes) off well before its recast came back.

// BuffLine is a spell's line, "" for one that has none: no lasting part but
// ticks, an illusion, a pet's summoning or a charm. (A spell that lands on a
// player is one cast on a friend or a self spell: Reckless Force's line reads
// as harmful, "Decrease AGI by 10", and is a buff.)
func BuffLine(s *CastSpell) string {
	return spellLinesOf(s).buff // made once while the spell is unchanged (linecache.go)
}

// buffLineOf is BuffLine made from the spell's figures.
func buffLineOf(s *CastSpell) string {
	if isDrunkUncleProtection(s.SpellID, s.Name) {
		return "" // recasting the same effect refreshes it by spell ID
	}
	d := &s.Def
	if s.RecastGroup != "" && !d.Summons() && !d.Charms() {
		bearer := "player"
		if s.Scope == 3 {
			bearer = "pet"
		}
		return recastGroupLine(s.RecastGroup, bearer) // a recast group's spells are one line (recastgroup.go)
	}
	if d.FormKind != FormNone || d.AltersLook || d.Summons() || d.Charms() {
		return "" // a form's buff (AltersLook) is a form's: no line (petition 1529)
	}
	keys := lineKeys(d)
	if len(keys) == 0 {
		return ""
	}
	bearer := "player"
	if s.Scope == 3 {
		bearer = "pet"
	}
	if d.Workbook {
		if d.Stack <= 0 {
			return "" // no stack type: no line (the file's doc)
		}
		line := fmt.Sprintf("%s%d %s %s", stackLinePrefix, d.Stack, bearer, strings.Join(keys, " "))
		if d.AlsoStack > 0 && d.AlsoStack != d.Stack {
			line += fmt.Sprintf(" %s%d", plainStackTag, d.AlsoStack) // one with that type's lines too (lineFamily)
		}
		return line
	}
	return bearer + " " + strings.Join(keys, " ")
}

// lineKeys is the sorted keys of a spell's line (BuffLine): each lasting
// effect's kind, a stat's with its sign and stat, "@self" for a self share.
func lineKeys(d *SpellDef) []string {
	seen := map[string]bool{}
	var keys []string
	for _, e := range d.Effects {
		var k string
		switch e.Kind {
		case EffectStat:
			sign := "+"
			if e.Amount < 0 {
				sign = "-"
			}
			k = sign + statLineNames[min(max(int(e.Stat), 0), len(statLineNames)-1)]
		case EffectShield, EffectDefProc, EffectProc, EffectSpeed, EffectInvis, EffectPowerCap, EffectHPCap, EffectStatPin:
			k = buffKindNames[e.Kind]
			if e.Kind == EffectSpeed && e.SowPct != 0 {
				k += fmt.Sprint(e.SowPct) // a speed of its own (hpcap.go): not the movement buff's line
			}
		default:
			continue
		}
		if e.Self {
			k += "@self"
		}
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

// A creature counts only the best rank of each class's debuff (2026-11-18).
// A workbook debuff has no stack type, so BuffLine gives it no line, and a
// creature counted every one of them (bestOfLine): every rank of a class's
// STR, DEX, AC, AGI, resist or maximum hit points debuff added up on it, and
// a raid's lower ranks on top of its best took off several times what one
// caster's best does. Since then such a debuff lands on a creature with a
// line of its caster's class and its stats (DebuffLine): of two of one line
// only the higher rank counts, of two of one rank the stronger (bestOfLine).
// Two classes' debuffs of the same stats, or one class's of different stats,
// are lines apart and both count. A line decides only which effects' stat
// changes count: every effect's ticks, root, snare and hate go on.

//
// By archetype (2026-11-19, the live game's notes of 2006-04: "Detrimental
// abilities and damage over time stack by archetype"; "a shadowknight and a
// shaman should both be able to stack detrimental effects on an NPC of the
// same stat at the same time"): the bearer field is the caster's archetype,
// not its class, so a necromancer's and an enchanter's debuff of one stat set
// are one line (the stronger counting) and a shadow knight's and a shaman's
// two. The four groups are debuffArchetype's, not defence.go's archetypeOf.

// debuffLinePrefix begins a creature debuff's line; the caster's archetype
// follows it in the bearer's field, so no two archetypes' lines are one
// (lineFamily).
const debuffLinePrefix = "debuff"

// debuffArchetype is the word of a class's archetype in a creature debuff's
// line: tank (warrior, paladin, shadow knight), melee (bard, monk, ranger,
// rogue), caster (alchemist, enchanter, magician, necromancer, wizard), priest
// (cleric, druid, shaman). A class outside the fifteen keeps a line of its own.
func debuffArchetype(class int) string {
	switch LikeClass(class) { // a class of classdefs: its like class's

	case 0, 2, 3:
		return "tank"
	case 1, 4, 5, 6:
		return "melee"
	case 10, 11, 12, 13, 14:
		return "caster"
	case 7, 8, 9:
		return "priest"
	}
	return fmt.Sprintf("class%d", class)
}

// DebuffLine is the line of a spell landing on a creature that BuffLine gives
// none (the doc above): "debuff<archetype> " and its line's keys, "" when
// BuffLine gives it a line or it changes no stat. class is the caster's (a
// merc's own), its archetype the line's.
func DebuffLine(s *CastSpell, class int) string {
	d := &s.Def
	if BuffLine(s) != "" || d.FormKind != FormNone || d.AltersLook || d.Summons() || d.Charms() {
		return ""
	}
	keys := lineKeys(d)
	stat := false
	for _, e := range d.Effects {
		stat = stat || e.Kind == EffectStat
	}
	if !stat || len(keys) == 0 {
		return ""
	}
	return debuffLinePrefix + debuffArchetype(class) + " " + strings.Join(keys, " ")
}

// creatureLine is the line of an effect of the spell landing on a creature:
// BuffLine, else DebuffLine of the caster's class.
func creatureLine(s *CastSpell, class int) string {
	if l := BuffLine(s); l != "" {
		return l
	}
	return DebuffLine(s, class)
}

// stackLinePrefix begins a workbook stack type's line.
const stackLinePrefix = "stack"

// Lines across the two kinds (the owner, 2026-11-12, of three mercs' buffs on
// a GM: "buffs are stacking on a GM from mercs that normally
// shouldn't"). A spell made from EQOA-Data's words (no workbook stack type)
// has a plain line, and a plain line was only ever one with the same plain
// line: so the cleric's Blessing (+CHA, self) stacked with Minor Blessing, the
// workbook's +CHA self buff; its wards, each rank an element more (Disease
// Ward +DR, Poison Ward +DR +PR, Flame, Ice, Lightning Ward +CR +DR +FR +LR
// +PR), every one on at once; and Lightning Ward's +PR +DR counted in full on
// top of Consume Affliction's, where the user's rule of 2026-11-08 (nested
// lines, above) counts a shared resist the stronger once. Since then:
//
//   - a beneficial effect's line (EffectLine) carries, for a plain line, the
//     workbook stack type its scope would have ("^s2" self, "^s1" a single
//     target, "^s3" a group: the workbook's StackType is its scope's class,
//     the doc above). Two plain lines still ignore it (a plain line's single,
//     self and group forms are one line, as before); a plain line and a
//     workbook line are of one family when the plain line's stack type is
//     the workbook line's and their bearer one (lineFamily);
//   - a plain line and a workbook line of one family with the same stats are
//     one line (Blessing and Minor Blessing); two lines of one family, the
//     one's stats all within the other's, are nested whatever their kinds
//     (Ice Ward within Lightning Ward; Lightning Ward and Consume Affliction),
//     with the nested lines' rule: the one that adds nothing is refused, the
//     one that gives all the other did takes it off, else both stay and each
//     shared stat counts its stronger once (sumEffectMods);
//   - a pet (a merc) keeps its effects by the same rule as a player
//     (lineVerdict, lineDrops: putOnPetLocked).
//
// An effect kept from before (its plain line untagged) is of no workbook
// family until it ends; BuffLine itself (the balance simulator's key) is
// unchanged.
//
// A drink's resists are a self buff's (petition 7423, an alchemist's Tonic of
// +45 AR, which waited for the cleric's Disease Ward to end). SOE's update
// notes: "Draughts now stack correctly as a self buff", "Wonderous Vaccine now
// stacks correctly as a self buff" (2006-03-09), and a targeted buff "will now
// stack properly with SELF and GROUP buffs" (2006-03-10). A tonic and the
// Vaccine are read from words, as the cleric's wards of DR, PR, FR, CR and LR
// are, so the two were one kind of plain line, whose single, self and group
// forms are one; beside the workbook's own wards (Elemental Ward) the same
// tonic counted. Its line is the workbook's self stack type's now: a ward cast
// on its drinker counts beside it, another tonic or a self buff of the same
// resists does not.

// EffectLine is the line a beneficial effect of the spell is kept under:
// BuffLine, a plain line tagged with its scope's workbook stack type (the doc
// above).
func EffectLine(s *CastSpell) string {
	return spellLinesOf(s).effect // made once while the spell is unchanged (linecache.go)
}

// effectLineOf is EffectLine made from the spell's figures, l its BuffLine.
func effectLineOf(s *CastSpell, l string) string {
	if l == "" || strings.HasPrefix(l, stackLinePrefix) || strings.HasPrefix(l, recastLinePrefix) {
		return l
	}
	if _, potion := potionOfEffect(s.SpellID); potion && s.Scope == 0 && readLine(l).lp.resist {
		return fmt.Sprintf("%s%d %s", stackLinePrefix, scopeStack(0), l) // a drink's resists (the doc above)
	}
	if st := scopeStack(s.Scope); st > 0 {
		return fmt.Sprintf("%s %s%d", l, plainStackTag, st)
	}
	return l
}

// plainStackTag marks a plain line's workbook stack type (EffectLine).
const plainStackTag = "^s"

// scopeStack is the workbook stack type of a scope (the doc above): 2 self,
// 1 a single target, 3 a group; 0 for any other (a pet's).
func scopeStack(scope int) int {
	switch scope {
	case 0:
		return 2
	case 1:
		return 1
	case 2:
		return 3
	}
	return 0
}

// lineParts is a line read: its workbook stack type (0 for a plain line), its
// bearer, its stats' keys (sorted, as BuffLine writes them) and, for a plain
// line, the stack type its scope would have (0 unknown).
type lineParts struct {
	stack  int
	bearer string
	keys   []string
	as     int
	// resist is resistLine(keys), nonResist keys without their resists
	// (categoryKeys' strip): categoryParts' (parseLine's, set as it reads)
	resist    bool
	nonResist []string
}

// parseLineText is parseLine read from the text (parseLine keeps what it
// reads: linecache.go).
func parseLineText(line string) (lp lineParts, ok bool) {
	f := strings.Fields(buffFamilyLine(line))
	if len(f) < 2 {
		return lp, false
	}
	if strings.HasPrefix(f[0], stackLinePrefix) {
		if len(f) < 3 {
			return lp, false
		}
		n, err := strconv.Atoi(strings.TrimPrefix(f[0], stackLinePrefix))
		if err != nil || n <= 0 {
			return lp, false
		}
		lp.stack, lp.bearer = n, f[1]
		for _, k := range f[2:] {
			if strings.HasPrefix(k, plainStackTag) { // SpellDef.AlsoStack
				lp.as, _ = strconv.Atoi(strings.TrimPrefix(k, plainStackTag))
				continue
			}
			lp.keys = append(lp.keys, k)
		}
		lp.categorize()
		return lp, len(lp.keys) > 0
	}
	lp.bearer = f[0]
	for _, k := range f[1:] {
		if strings.HasPrefix(k, plainStackTag) {
			lp.as, _ = strconv.Atoi(strings.TrimPrefix(k, plainStackTag))
			continue
		}
		lp.keys = append(lp.keys, k)
	}
	lp.categorize()
	return lp, len(lp.keys) > 0
}

// Resolve the old line names when reading them. A keep restart restores the
// original line text, so old and new effects must use the same comparisons.
// Match the entire signature to leave self buffs, shields with a resist,
// all-resist wards, pet-only lines and unrelated stat combinations alone.
func buffFamilyLine(line string) string {
	switch line {
	case "stack1 player +CR +FR", "stack3 player +CR +FR":
		// Both scopes of Druid Elements (including Nature's Cloak) use
		// Group Endure Elements' ID for their line. The Cleric ward path
		// spans stacks 1 and 3, and must add to it (April 28, 2006).
		return "stack700872 player +CR +FR"
	case "stack700719 player +AGI +INT":
		// Inspiration upgrades the Alchemist Thought line.
		return "stack700833 player +AGI +INT"
	case "stack900127 player +DEX +WIS":
		// Concentration upgrades the Alchemist Intent line.
		return "stack700065 player +DEX +WIS"
	}
	return line
}

// categorize sets lp's resist and nonResist from its keys.
func (lp *lineParts) categorize() {
	lp.resist = resistLine(lp.keys)
	lp.nonResist = make([]string, 0, len(lp.keys))
	for _, k := range lp.keys {
		if !isResistKey(k) {
			lp.nonResist = append(lp.nonResist, k)
		}
	}
}

// lineFamily reports two read lines of one family (the doc above): one
// bearer, and the same workbook stack type (or one line's second type, as),
// or both plain, or a plain line whose scope's stack type is the workbook
// line's.
func lineFamily(a, b *lineParts) bool {
	if a.bearer != b.bearer {
		return false
	}
	switch {
	case a.stack > 0 && b.stack > 0:
		return a.stack == b.stack || a.as == b.stack || b.as == a.stack
	case a.stack == 0 && b.stack == 0:
		return true
	case a.stack == 0:
		return a.as == b.stack
	default:
		return b.as == a.stack
	}
}

// sameLine reports whether two effects' lines are one (the file's doc): two
// workbook stack lines of one stack type and bearer that share a stat; two
// plain lines, or a plain and a workbook line of one family, of the same
// stats.
func sameLine(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return a == b || sameRead(readLine(a), readLine(b))
}

// sameRead is sameLine of two lines as read, not of one text.
func sameRead(a, b *parsedLine) bool {
	if !a.ok || !b.ok || !lineFamily(&a.lp, &b.lp) {
		return false
	}
	ka, kb := categoryParts(&a.lp, &b.lp)
	if a.lp.stack > 0 && b.lp.stack > 0 {
		for _, k := range ka {
			if slices.Contains(kb, k) {
				return true
			}
		}
		return false
	}
	return slices.Equal(ka, kb)
}

// nestedLines reports two lines nested (the docs above): lines of one family,
// not of the same stats, the one's all among the other's.
func nestedLines(a, b string) bool { return nestedRead(readLine(a), readLine(b)) }

// nestedRead is nestedLines of two lines as read.
func nestedRead(a, b *parsedLine) bool {
	if !a.ok || !b.ok || !lineFamily(&a.lp, &b.lp) {
		return false
	}
	ka, kb := categoryParts(&a.lp, &b.lp)
	if len(ka) == 0 || len(kb) == 0 || slices.Equal(ka, kb) {
		return false
	}
	return keysWithin(ka, kb) || keysWithin(kb, ka)
}

// A resist buff and a buff of another kind are not one line (the owner, 2026-11-17: "druid's damage shields like
// 1000 needles isnt stacking with bruce buffers mega ward. mega ward is resist buff, 1000 needles is damage shield
// not same category"). A line's stats were all it was weighed by, and a workbook line of one stack type that shares
// any stat with another is one line (sameLine): the druid's Shield of 1000 Needles ("stack1 player +AR shield", its
// +50 AR a side gift of the damage shield) shared +AR with every cleric all-resist ward of stack type 1 (Elemental
// Ward to Mega's Clutch Ward, Ward of Blessings) and the enchanter's Endure Arcane, so the stronger AR refused the
// other and the later took the earlier off whole: never both. The paladin's group Defenders (Ardent, Fervent,
// Zealous: +AC +PR +DR, "Buff AC,PR,DR") took the cleric's group resist buffs off the same way (Mega's Mighty
// Carapace's FR, CR, LR and AR gone with its PR and DR).
//
// Since then a resist buff (a line of resists alone: FR CR PR DR LR AR) and a line of any other kind (a stat that
// is not a resist, a damage shield, a proc, speed) are weighed by what they share apart from the resists: a resist
// on the other kind's buff is its side gift, not its category. So a damage shield replaces a damage shield
// ("shield" is shared), a resist ward a resist ward (the 2026-11-14 tool's SOE note, "+65 AR/PR/DR doesn't stack
// w/ other resists buffs", and the cleric's nested PR/DR line within its all-resist line: both are resist lines),
// and a line of another kind with a resist in it still goes by its other stats (the monk's stances, Steel Stance
// under Diamond Stance's +AC +AGI). Across the two kinds each resist counts in full.

// resistKeys are the line keys of the resists.
var resistKeys = []string{"+FR", "+CR", "+PR", "+DR", "+LR", "+AR", "-FR", "-CR", "-PR", "-DR", "-LR", "-AR"}

// isResistKey reports a line key of a resist ("+AR", "+AR@self").
func isResistKey(k string) bool {
	return slices.Contains(resistKeys, strings.TrimSuffix(k, "@self"))
}

// resistLine reports a line of resists alone (the doc above).
func resistLine(keys []string) bool {
	for _, k := range keys {
		if !isResistKey(k) {
			return false
		}
	}
	return len(keys) > 0
}

// categoryKeys is two lines' keys as they are weighed against each other (the doc above): as they are when both
// are resist lines or neither is, else the other kind's without its resists.
func categoryKeys(a, b []string) ([]string, []string) {
	ra, rb := resistLine(a), resistLine(b)
	if ra == rb {
		return a, b
	}
	strip := func(keys []string) []string {
		out := make([]string, 0, len(keys))
		for _, k := range keys {
			if !isResistKey(k) {
				out = append(out, k)
			}
		}
		return out
	}
	if ra {
		return a, strip(b)
	}
	return strip(a), b
}

// categoryParts is categoryKeys of two read lines, from what parseLine kept
// of each (lineParts' resist and nonResist: the same test and the same strip,
// made once a line, not once a pair weighed: linecache.go).
func categoryParts(a, b *lineParts) ([]string, []string) {
	if a.resist == b.resist {
		return a.keys, b.keys
	}
	if a.resist {
		return a.keys, b.nonResist
	}
	return a.nonResist, b.keys
}

// keysWithin reports every key of a among b's.
func keysWithin(a, b []string) bool {
	for _, k := range a {
		if !slices.Contains(b, k) {
			return false
		}
	}
	return true
}

// procRivals reports nested lines that both carry a proc (the doc above:
// they go as one line by rank).
func procRivals(a, b *ActiveEffect) bool {
	ra, rb := readLine(a.Line), readLine(b.Line)
	return nestedRead(ra, rb) && procRead(ra, rb)
}

// procRead reports two lines as read that both carry a proc.
func procRead(a, b *parsedLine) bool { return hasProcKey(a.lp.keys) && hasProcKey(b.lp.keys) }

// hasProcKey reports a line's keys holding an offensive proc.
func hasProcKey(keys []string) bool {
	return slices.Contains(keys, "proc") || slices.Contains(keys, "proc@self")
}

// procOutranks reports a proc rival above b: of a higher rank, or of one rank
// with the bigger proc.
func procOutranks(a, b *ActiveEffect) bool {
	if a.Rank != b.Rank {
		return a.Rank > b.Rank
	}
	return a.Proc+a.ProcMax > b.Proc+b.ProcMax
}

// covers reports whether a gives every stat b raises, as much or more: b would
// add nothing to a.
func covers(a, b StatMods) bool {
	for st := Stat(1); int(st) < len(statLineNames)-1; st++ {
		if st != StatRanged && b.get(st) > 0 && a.get(st) < b.get(st) {
			return false
		}
	}
	return true
}

// A buff's gifts that are not stats (ticket 1984: "bards 54
// sow+invis is not overwriting 35 sow"): its invisibility and its run speed.
// Selo's Song of Travel (54: invis, speed) nests Selo's Accelerando's line
// (35: speed) and neither raises a stat, so covers alone found the 35 on the
// target covering the 54 and refused it; Lila's Refrain (46) the same. A buff
// covers another only when it also gives the other's invisibility and as
// much speed (speedPct).

// speedPct is the run speed a buff gives, in percent of the movement buff's:
// 0 for none, at least 100 (its SowPct, a speed of its own: hpcap.go).
func speedPct(speed bool, sowPct int) int {
	if !speed {
		return 0
	}
	return max(100, sowPct)
}

// effectCovers is covers for two effects on a bearer: a's stats, its
// invisibility and its speed give all b's would (the doc above).
func effectCovers(a, b *ActiveEffect) bool {
	return covers(a.Mods, b.Mods) && (a.Invis || !b.Invis) &&
		speedPct(a.Speed, a.Rules.SowPct) >= speedPct(b.Speed, b.Rules.SowPct)
}

// spellCovers is effectCovers for two spells by their figures (staticMods):
// a merc's choice of buffs (merccast.go).
func spellCovers(a, b *CastSpell) bool {
	gifts := func(s *CastSpell) (invis bool, speed int) {
		for _, e := range s.Def.Effects {
			switch e.Kind {
			case EffectInvis:
				invis = true
			case EffectSpeed:
				speed = max(speed, speedPct(true, e.SowPct))
			}
		}
		return
	}
	ia, sa := gifts(a)
	ib, sb := gifts(b)
	return covers(staticMods(a), staticMods(b)) && (ia || !ib) && sa >= sb
}

// Radiance's group power (jibrish, 2026-11-29: "Yes, match live"; after Heirloom petitions 3666 and 3667). The three
// Zaoran Plateau heals have a stack type of their own (radianceStack), so a song never keeps Radiance's heal off and
// neither takes the other off. But its 100 PoT is Vibrance's, which "doesn't stack with other ticks" (QuestMasters
// id632, 2007-10-07), and is a group buff's: of it and a group PoT buff of the workbook's stack type 3 (the bard's
// Power Dance to Celedonicus', the enchanter's Empathic line), a bearer counts the larger once (the Ability Stacking
// Guide's second example: "The best ability will stay and the other one will not affect the group"). Both stay on, so
// when the larger ends the other counts again. The healer's own 150 (its share, Influence's) adds to the song: there
// Radiance's 100 is under the 150, as before (petition 2886). The bard's Harmony line (stack type 171), the single
// target and self PoT buffs, and the heals themselves are as they were.

// radianceStack is the stack type of Divinity, Radiance and Ascended Divinity: Radiance (900491) is the one with PoT.
const radianceStack = 900491

// groupStack is the workbook's stack type of a group's buffs (the file's doc).
const groupStack = 3

// radianceSongPoT reports r Radiance's landing (not its healer's share) and g a group PoT buff whose PoT count as one:
// not on a healer with its own share on.
func radianceSongPoT(r, g *ActiveEffect, effects []*ActiveEffect) bool {
	pr, okr := parseLine(r.Line)
	pg, okg := parseLine(g.Line)
	if !okr || !okg || pr.stack != radianceStack || r.SpellID < 0 || pr.bearer != pg.bearer ||
		pg.stack != groupStack && (pg.stack != 0 || pg.as != groupStack) {
		return false
	}
	for _, e := range effects {
		if e.SpellID == -r.SpellID {
			return false
		}
	}
	return true
}

// The bard's Harmony line and a group PoT buff (jibrish, 2026-12-07, board jib #1244 item 10, option A of #1145; Live
// petition 5853, Spoony: "Power Dance should step on Concerto and Concerto resumes when power dance expires"): of a PoT
// of the Harmony line (stack type 171: Concerto, Harmony) and one of a group buff of the workbook's stack type 3 (Power
// Dance's), a bearer counts the larger once, as Radiance's and a group's (radianceSongPoT). Both stay on, so when the
// larger ends the other counts again. Their other stats (the CHA they give) add as before.

// harmonyStack is the workbook's stack type of the bard's Harmony line.
const harmonyStack = 171

// harmonySongPoT reports h a Harmony line's PoT and g a group PoT buff's, on one bearer, whose PoT count as one.
func harmonySongPoT(h, g *ActiveEffect) bool {
	ph, okh := parseLine(h.Line)
	pg, okg := parseLine(g.Line)
	return okh && okg && ph.bearer == pg.bearer && (ph.stack == harmonyStack || ph.stack == 0 && ph.as == harmonyStack) &&
		(pg.stack == groupStack || pg.stack == 0 && pg.as == groupStack)
}

// The Cleric HP/AC line uses the group AC slot even for its targeted
// ranks. Keep both buffs and their timers so Defender's resists and the
// Cleric HP survive, whichever side supplies the greater AC.
func clericPaladinAC(a, b *ActiveEffect) bool {
	switch b.SpellID {
	case 700142, 700245, 700425, 700831: // Disciple's Chant and the three Defenders
		x, okX := parseLine(a.Line)
		y, okY := parseLine(b.Line)
		return okX && okY && x.stack == 700189 && y.stack == groupStack && x.bearer == y.bearer
	}
	return false
}

func shareStat(st Stat, a, b *ActiveEffect, effects []*ActiveEffect) bool {
	// A pre-change save may contain both versions with equal strength and
	// rank. Neither waits under the other, but they still give one bonus.
	if a.Line != b.Line && buffFamilyLine(a.Line) == buffFamilyLine(b.Line) {
		return true
	}
	if nestedLines(a.Line, b.Line) {
		return true
	}
	switch st {
	case StatAC:
		return clericPaladinAC(a, b) || clericPaladinAC(b, a)
	case StatPoT:
		return radianceSongPoT(a, b, effects) || radianceSongPoT(b, a, effects) ||
			harmonySongPoT(a, b) || harmonySongPoT(b, a)
	}
	return false
}

// sumEffectMods is what a bearer's effects add to its stats: each one's, but a
// stat nested lines share (nestedLines, linked one to another) counts its
// largest once, and so does the PoT of Radiance and a group's (radianceSongPoT), and of the
// Harmony line and a group's (harmonySongPoT); one that waits under a stronger of its line adds nothing (buffWaits).
func sumEffectMods(effects []*ActiveEffect) StatMods {
	effects = withoutWaiting(effects) // a weaker one waiting under a stronger adds nothing (buffwait.go)
	var m StatMods
	for _, e := range effects {
		m.sum(e.Mods)
	}
	if len(effects) < 2 {
		return m // no stat two effects share
	}
	var keysRoom [16][]string // a bearer's effects, mostly, without a new slice
	keys := keysRoom[:0]
	if len(effects) <= len(keysRoom) {
		keys = keysRoom[:len(effects)]
	} else {
		keys = make([][]string, len(effects))
	}
	any := false
	for i, e := range effects {
		if lp, ok := parseLine(e.Line); ok {
			keys[i] = lp.keys
			any = true
		}
	}
	if !any {
		return m
	}
	var onRoom, groupRoom [16]int
	for st := Stat(1); int(st) < len(statLineNames)-1; st++ {
		if st == StatRanged {
			continue
		}
		on := onRoom[:0] // the effects raising st, by their line
		for i, e := range effects {
			if e.Mods.get(st) > 0 && slices.Contains(keys[i], statPlusKeys[st]) {
				on = append(on, i)
			}
		}
		if len(on) < 2 {
			continue
		}
		// the nested ones linked: each group's st its largest once
		group := groupRoom[:0]
		if len(on) > len(groupRoom) {
			group = make([]int, 0, len(on))
		}
		for i := range on {
			group = append(group, i)
		}
		var root func(int) int
		root = func(i int) int {
			for group[i] != i {
				i = group[i]
			}
			return i
		}
		for i := range on {
			for j := i + 1; j < len(on); j++ {
				x, y := effects[on[i]], effects[on[j]]
				if shareStat(st, x, y, effects) {
					group[root(j)] = root(i)
				}
			}
		}
		// by each group's root (an index of on): its sum, its largest, its
		// count; the groups' order is no matter, their changes added up
		var totalRoom, topRoom, countRoom [16]int
		total, top, count := totalRoom[:], topRoom[:], countRoom[:]
		if len(on) > len(totalRoom) {
			total, top, count = make([]int, len(on)), make([]int, len(on)), make([]int, len(on))
		}
		for i, at := range on {
			r, v := root(i), effects[at].Mods.get(st)
			total[r] += v
			top[r] = max(top[r], v)
			count[r]++
		}
		for r := range on {
			if count[r] > 1 {
				m.add(st, top[r]-total[r])
			}
		}
	}
	return m
}

// lineRank is a spell's rank on its line: the workbook's level for a spell
// of a stack type, else its record's.
func lineRank(s *CastSpell) int {
	if s.Def.Workbook && s.Def.Stack > 0 && s.Def.StackLevel > 0 {
		return s.Def.StackLevel
	}
	return s.Level
}

// statLineNames are the stats as a line names them, by Stat.
var statLineNames = []string{"none", "STR", "STA", "AGI", "DEX", "WIS", "INT", "CHA", "AC", "maxHP", "maxPower",
	"FR", "CR", "PR", "DR", "LR", "AR", "damage", "HoT", "PoT", "pierce", "blunt", "slash", "ranged", "hpfactor", "offmod",
	"defmod", "?"}

var buffKindNames = map[EffectKind]string{EffectShield: "shield", EffectDefProc: "defproc", EffectProc: "proc",
	EffectSpeed: "speed", EffectInvis: "invis", EffectPowerCap: "powercap", EffectHPCap: "hpcap", EffectStatPin: "statpin"}

const (
	lineStrongerSelf = "You already have %s, which is stronger."
	lineStronger     = "%s already has %s, which is stronger."
	lineWaits        = "%s will take effect when %s ends."
)

var lineWaitsRGB = [3]byte{255, 255, 255}

// lineTakesLocked marks a beneficial effect landing on a player with its
// spell's line and rank and reports whether it takes (the file's doc): not
// when an effect of its line that outranks it is on (lineOutranks: the
// stronger, then the higher rank), of which the caster is told; but a weaker
// invisibility takes over a stronger one near its end (invisGivesWay). Must be
// called with the lock held.
func (w *World) lineTakesLocked(caster *Player, casterSess *session.Session, t *Player, spell *CastSpell, ae *ActiveEffect, now time.Time) bool {
	ae.Line, ae.Rank, ae.Exclusive = EffectLine(spell), lineRank(spell), spell.Def.Exclusive
	e := lineVerdictBut(t.Effects, ae, func(e *ActiveEffect) bool { return invisGivesWay(e, ae, now) })
	if e == nil {
		return true
	}
	if mayGoUnder(t.Effects, ae) { // it outlasts the stronger: on, and waiting for it to end (buffwait.go)
		log.Printf("Cast: %s's %q (rank %d) waits on %s under %q (rank %d), line %s",
			caster.Name, spell.Name, ae.Rank, t.Name, e.Name, e.Rank, ae.Line)
		if casterSess != nil {
			w.sendColoredLocked(casterSess, fmt.Sprintf(lineWaits, spell.Name, e.Name), lineWaitsRGB)
		}
		return true
	}
	log.Printf("Cast: %s's %q (rank %d) does not take on %s: %q (rank %d) is on, line %s",
		caster.Name, spell.Name, ae.Rank, t.Name, e.Name, e.Rank, ae.Line)
	if casterSess != nil {
		text := fmt.Sprintf(lineStronger, t.Name, e.Name)
		if t == caster {
			text = fmt.Sprintf(lineStrongerSelf, e.Name)
		}
		w.sendColoredLocked(casterSess, text, castRefusalRGB)
	}
	return false
}

// lineVerdict is the effect of effects that keeps ae off (the file's doc), nil
// when ae takes: a proc rival above it, a nested line that covers it, or one
// of its line that outranks it (lineOutranks: the stronger, then the higher
// rank). ae's Line, Rank and Mods are set.
func lineVerdict(effects []*ActiveEffect, ae *ActiveEffect) *ActiveEffect {
	return lineVerdictBut(effects, ae, nil)
}

// lineVerdictBut is lineVerdict with the effects gives says give way to ae
// left out (nil: none).
func lineVerdictBut(effects []*ActiveEffect, ae *ActiveEffect, gives func(*ActiveEffect) bool) *ActiveEffect {
	for _, e := range effects {
		if exclusiveRivals(e, ae) && e.Rank > ae.Rank && (gives == nil || !gives(e)) {
			return e // one of its set is on, of a higher level (exclusive.go)
		}
	}
	if ae.Line == "" {
		return nil
	}
	line := readLine(ae.Line)
	for _, e := range effects {
		if lineKeepsOff(e, ae, readLine(e.Line), line) && (gives == nil || !gives(e)) {
			return e
		}
	}
	return nil
}

// lineKeepsOff reports e keeping ae off by their lines alone (lineVerdict), ae
// of a line and both lines as read.
func lineKeepsOff(e, ae *ActiveEffect, eLine, line *parsedLine) bool {
	switch {
	case oneSpell(e.SpellID, ae.SpellID) || empathyStacksWith(e.SpellID, ae.SpellID):
		return false
	case nestedRead(eLine, line):
		if procRead(eLine, line) {
			return procOutranks(e, ae) // the higher rank, or the bigger proc (petition 1359)
		}
		return effectCovers(e, ae) // else both on, each shared stat its stronger once (the doc above)
	}
	return (e.Line == ae.Line || sameRead(eLine, line)) && lineOutranksRead(e, ae, eLine, line)
}

// invisGiveWayLeft is how little time a stronger invisibility has left when a
// weaker one of its line may take its place (invisGivesWay; ours).
const invisGiveWayLeft = 30 * time.Second

// invisGivesWay reports e, an invisibility of ae's line that outranks it,
// giving way to ae, a weaker invisibility (jib board #1557, jibrish
// 2026-12-10: "a weaker invisibility may replace a stronger one near its
// end"): e has invisGiveWayLeft or less left and ae would last past it. Until
// then the weaker was refused however little time the stronger had, so its
// bearer could not keep invisible past the stronger's end. ae takes e off as a
// higher rank would (lineDrops).
func invisGivesWay(e, ae *ActiveEffect, now time.Time) bool {
	return e.Invis && ae.Invis && sameLine(e.Line, ae.Line) && !e.Until.IsZero() &&
		e.Until.Sub(now) <= invisGiveWayLeft && ae.Until.After(e.Until)
}

// The stronger of a line wins (the owner, 2026-11-14: "check the lines across
// every class"; the user's rule of 2026-10-29 is "only the best of a line
// counts"). Until then a line's rank alone said which of two was the better,
// and on the production server's spells a higher rank is not always the stronger: the
// bard's Harmony (55, +30 PoT) refused Power Vibe (49, +134), Rhapsody (44,
// +20) Power Dance (20, +51); the wizard's Aktrana's Tower of Will (60, +1100
// power and PoT) Towering Mind (49, +1325); the shaman's Accuracy (24, +30
// AGI and DEX) Deftness (16, +50); and of two of one rank the later took the
// other off, so an Ascended epic (Ascended Warcry, 715 hit points) went under
// its plain form (Warcry, 650) cast after it. Since then two effects of one
// line are weighed by what they give of the stats they share, as cast
// (lineStrength: their sum); the rank decides only between two as strong
// (lines of no shared stat, a shield's, a proc's, a speed's, among them).

// lineStrength is what a gives of the stats its line shares with b's line:
// the sum of a's amounts of each stat both raise ("+STR" in both lines).
func lineStrength(a, b *ActiveEffect) int {
	n, _ := lineStrengths(a, b, readLine(a.Line), readLine(b.Line))
	return n
}

// lineStrengths is lineStrength of a against b and of b against a, their lines
// as read.
func lineStrengths(a, b *ActiveEffect, aLine, bLine *parsedLine) (ofA, ofB int) {
	if !aLine.ok || !bLine.ok {
		return 0, 0
	}
	ka, kb := categoryParts(&aLine.lp, &bLine.lp)
	for st := Stat(1); int(st) < len(statLineNames)-1; st++ {
		if hasStatKeyOf(ka, st) && hasStatKeyOf(kb, st) {
			ofA += max(a.Mods.get(st), 0)
			ofB += max(b.Mods.get(st), 0)
		}
	}
	return ofA, ofB
}

// hasStatKey reports a line's keys raising the stat of key k ("+AC"), on its
// bearer or as a self share ("+AC@self": the taunts' AC on their caster, one
// line since the Ability Stacking Guide's sixth exception, 2026-11-22, and
// weighed by it as any line: until then a share's AC counted as no shared
// stat, so of two taunts of one level the later took the stronger's off).
func hasStatKey(keys []string, k string) bool {
	return slices.Contains(keys, k) || slices.Contains(keys, k+"@self")
}

// hasStatKeyOf is hasStatKey of the stat's key ("+" and its line name), its
// two keys made once (statPlusKeys): lineStrength asks it of every stat of
// every pair of lines weighed.
func hasStatKeyOf(keys []string, st Stat) bool {
	return slices.Contains(keys, statPlusKeys[st]) || slices.Contains(keys, statPlusSelfKeys[st])
}

// statPlusKeys and statPlusSelfKeys are each stat's raise as a line names it,
// on its bearer ("+STR") and as a self share ("+STR@self"), by Stat.
var statPlusKeys, statPlusSelfKeys = func() (plus, self []string) {
	for _, n := range statLineNames {
		plus = append(plus, "+"+n)
		self = append(self, "+"+n+"@self")
	}
	return plus, self
}()

// lineOutranks reports a, of b's line, keeping b off (the doc above): a gives
// more of the stats they share, or as much and is of a higher rank.
func lineOutranks(a, b *ActiveEffect) bool {
	return lineOutranksRead(a, b, readLine(a.Line), readLine(b.Line))
}

// lineOutranksRead is lineOutranks, their lines as read.
func lineOutranksRead(a, b *ActiveEffect, aLine, bLine *parsedLine) bool {
	if sa, sb := lineStrengths(a, b, aLine, bLine); sa != sb {
		return sa > sb
	}
	return a.Rank > b.Rank
}

// lineDrops is the spell ids of effects ae takes off as it goes on
// (lineVerdict let it on): its line's, a proc rival, a nested line it covers.
func lineDrops(effects []*ActiveEffect, ae *ActiveEffect) []int {
	var drop []int
	for _, e := range effects {
		if exclusiveRivals(e, ae) {
			drop = append(drop, e.SpellID) // one of a set at a time (exclusive.go)
		}
	}
	if ae.Line == "" {
		return drop
	}
	for _, e := range effects {
		if oneSpell(e.SpellID, ae.SpellID) || empathyStacksWith(e.SpellID, ae.SpellID) || exclusiveRivals(e, ae) {
			continue
		}
		if procRivals(e, ae) {
			drop = append(drop, e.SpellID) // one proc slot: lineTakesLocked let ae on (petition 1359)
			continue
		}
		if (sameLine(e.Line, ae.Line) && lineOutranks(ae, e) || nestedLines(e.Line, ae.Line)) && waitsUnder(e, ae) {
			continue // weaker, with longer left: it stays, waiting (buffwait.go)
		}
		if sameLine(e.Line, ae.Line) && lineOutranks(e, ae) && waitsUnder(ae, e) {
			continue // stronger: ae is the one that waits
		}
		if nestedLines(e.Line, ae.Line) {
			if effectCovers(ae, e) {
				drop = append(drop, e.SpellID) // it gives all the other did, as strongly or more
			}
			continue
		}
		if sameLine(e.Line, ae.Line) {
			drop = append(drop, e.SpellID)
		}
	}
	return drop
}

// shareTakesLocked is lineTakesLocked for a spell's share on its own
// caster (lifetap.go: a taunt's AC, Pillar of Might's): it does not take
// under a higher rank of its line, and nobody is told (the spell's part on
// its target landed). Must be called with the lock held.
func (w *World) shareTakesLocked(caster *Player, ae *ActiveEffect) bool {
	if ae.Line == "" {
		return true
	}
	for _, e := range caster.Effects {
		if oneSpell(e.SpellID, ae.SpellID) {
			continue
		}
		refused := false
		switch {
		case procRivals(e, ae):
			refused = procOutranks(e, ae) // petition 1359
		case nestedLines(e.Line, ae.Line):
			refused = effectCovers(e, ae)
		default:
			refused = sameLine(e.Line, ae.Line) && lineOutranks(e, ae)
		}
		if refused {
			log.Printf("Cast: %s's share of %q (rank %d) does not take: %q (rank %d) is on", caster.Name, ae.Name, ae.Rank, e.Name, e.Rank)
			return false
		}
	}
	return true
}

// dropLineLocked takes off the player's effects of ae's line (its rank or
// below: lineTakesLocked let it on) before ae goes on. Must be called with
// the lock held.
func (w *World) dropLineLocked(t *Player, ae *ActiveEffect) {
	for _, id := range lineDrops(t.Effects, ae) {
		w.takeEffectOffLocked(t, id, true)
	}
}

// oneSpell reports whether two effects are one spell's: the same id, or a
// spell's landing and its share on its own caster (-id, lifetap.go
// shareOnLocked). A spell's parts never rule each other off by their line
// (Heirloom petition 2886: Radiance's 100 PoT, landing on its healer in its
// area, took the healer's own share of it off, so the healer had 100 where the
// spell gives it 150).
func oneSpell(a, b int) bool {
	return a == b || a == -b
}
