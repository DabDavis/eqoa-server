package entity

import (
	"fmt"
	"log"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
)

// Buying class masteries (F3 pass 17, the user: "we can implement buying
// class masteries ... in our own way", and the general ones "buyable too").
//
// The window is CLIENT's (decomp viwndclassmastery*.cpp, viclientpart4ec58.cpp):
// the list (0x1402 sub-op 8, a VICMSkill a rank: its key, owned and known
// flags, id, parent key, category, cost, name), one rank opened (sub-op 9, a
// VICMNode: the same, the level, the points spent and the base stats it
// needs, its text, the stats it modifies, the abilities it adds and those it
// removes or needs, the masteries it needs), a purchase (sub-op 5: the points
// left and spent, the run speed, the 29 stats the masteries add, the seven
// m_bonus of the stat caps, the known flags again) and a removal (sub-op 6). It
// shows a rank "known" when its requirements are met (else "???", "Locked"),
// in five categories: CLIENT's words 1653-1656 and 511, General, Racial,
// Archetype, Class and Master Class.
//
// What each rank costs, needs and gives is table cmcatalog (GM-editable;
// tools/seed_masteries.py writes EQOA-Data's lists into it). A character's
// ranks are charcms, its points charmastery. What is ours, as no record of
// the live game's rules exists: the base stats a requirement is checked
// against (the trainer's base, before items and spells, plus the masteries'
// own), and one Master Class at a time held by refusing a second until the
// first is removed (the live client's word 1840, OneMasterClass). A removal gives nothing back, as a GM has the live game's
// (F3 20261026-043542: "permanent unless you delete them, which lowers your
// total cm's as you do that have to be re-earned"): the rank's points are
// gone, so under the 1500 the character may hold they are earned again (the
// next point costing what that point did); a GM's #cmreset gives them back.

// CMSlots is how many stats the window's 29 rows name (STR..CHA, their
// caps, HP and power maxima, HoT, PoT, AC, OFF and DEF MOD, HP FACTOR, the
// six resists, MOVEMENT RATE): the order of CLIENT's inspect window and of
// the dump's and the purchase's 29 stats.
const CMSlots = 29

// The window's slots this server acts on.
const (
	cmSlotCap      = 7 // STR MAX: the seven caps are 7-13
	cmSlotHP       = 14
	cmSlotPower    = 15
	cmSlotHoT      = 16
	cmSlotPoT      = 17
	cmSlotAC       = 18
	cmSlotOff      = 19
	cmSlotDef      = 20
	cmSlotHPFactor = 21
	cmSlotFR       = 22
	cmSlotLR       = 23
	cmSlotCR       = 24
	cmSlotAR       = 25
	cmSlotPR       = 26
	cmSlotDR       = 27
	cmSlotMoveRate = 28
)

// CMCategoryMaster is the Master Class category, of which a character holds
// one (CLIENT's word 1807: "You can possess only one "Master Class" at a time.").
const CMCategoryMaster = 4

// OneMasterClass is the refusal of a second Master Class: SOE's live CLIENT's
// word 1840 (eqoa-live-1500), which that client says in red itself before it
// sends a buy (VIWndClassMasteryInspect::OnKeyDown 0x01338708: any Master
// Class skill owned); the disc's client only warns (word 1807 in the
// purchase prompt) and sends it, so the server says it.
const OneMasterClass = "You cannot possess more than one Master Class at a time."

// cmStatSlots maps a stat name, as EQOA-Data's lists write them and
// cmcatalog keeps them, to its slot.
var cmStatSlots = map[string]int{
	"str": 0, "sta": 1, "agi": 2, "dex": 3, "wis": 4, "int": 5, "cha": 6,
	"strmax": 7, "stamax": 8, "agimax": 9, "dexmax": 10, "wismax": 11, "intmax": 12, "chamax": 13,
	"hp": cmSlotHP, "maxhp": cmSlotHP, "hpmax": cmSlotHP,
	"pow": cmSlotPower, "pwrmax": cmSlotPower, "power": cmSlotPower, "maxpower": cmSlotPower,
	"hot": cmSlotHoT, "pot": cmSlotPoT, "ac": cmSlotAC,
	"offmod": cmSlotOff, "defmod": cmSlotDef, "hpfactor": cmSlotHPFactor,
	"fr": cmSlotFR, "lr": cmSlotLR, "cr": cmSlotCR, "ar": cmSlotAR, "pr": cmSlotPR, "dr": cmSlotDR,
	"movrate": cmSlotMoveRate, "moverate": cmSlotMoveRate,
}

// cmSlotNames is each slot's name in a GM's line.
var cmSlotNames = [CMSlots]string{"STR", "STA", "AGI", "DEX", "WIS", "INT", "CHA",
	"STR cap", "STA cap", "AGI cap", "DEX cap", "WIS cap", "INT cap", "CHA cap",
	"max HP", "max power", "HoT", "PoT", "AC", "OFF MOD", "DEF MOD", "HP factor",
	"fire", "lightning", "cold", "arcane", "poison", "disease", "movement"}

// statNames are the seven stats' names, STR..CHA.
var statNames = [7]string{"STR", "STA", "AGI", "DEX", "WIS", "INT", "CHA"}

// CMAbility is an ability a rank adds, removes or needs: its name and level
// as written, and the spell it was found as (0 when none).
type CMAbility struct {
	Name    string
	Level   int
	SpellID int
	// Alts are other spells that stand for it where a rank needs it
	// (require_spells "a|b": the book holding any one meets it), so two
	// lines that each trade the same spell away can both be owned: Icy and
	// Static Destruction each replace Explode, Detonate, Annihilate, Nova
	// and Supernova and each give the Fiery one, which the other then
	// accepts (petition 1583, 2026-11-11: "Wizard lightning Nova CM
	// line is missing"). In remove_spells, whichever of them the book holds
	// is taken out, and given back at the rank's removal (handlers'
	// takeAbilitiesIDs, cmtaken.go): an Ascended spell standing for its base
	// (Warlock's Wiggling Fingers, Heirloom petition 3826)
	Alts []int
}

// heldIn is whether the book holds the ability or one of its Alts.
func (a CMAbility) heldIn(book map[int]bool) bool {
	if book[a.SpellID] {
		return true
	}
	for _, id := range a.Alts {
		if book[id] {
			return true
		}
	}
	return false
}

// ids is the ability's spell and its Alts (those above 0).
func (a CMAbility) ids() []int {
	var out []int
	for _, id := range append([]int{a.SpellID}, a.Alts...) {
		if id > 0 {
			out = append(out, id)
		}
	}
	return out
}

// only is the ability with only the spells of it that keep takes: the first
// its SpellID, the rest its Alts; false when none. An "a|b|c" entry is a line
// in any of its forms, and each form is judged alone (CMRemovalBook): until
// jib's board #875 (2026-12-02) a whole entry stood or fell by its first id,
// so Warlock's Wiggling Fingers bought on a Sorcerer's Fingers gave back
// nothing at its removal (the upgrade kept had replaced the plain Fingers,
// the entry's first id), and a reset gave back both forms.
func (a CMAbility) only(keep func(id int) bool) (CMAbility, bool) {
	out := CMAbility{Name: a.Name, Level: a.Level}
	for _, id := range a.ids() {
		if !keep(id) {
			continue
		}
		if out.SpellID == 0 {
			out.SpellID = id
		} else {
			out.Alts = append(out.Alts, id)
		}
	}
	return out, out.SpellID > 0
}

// CMRank is one rank of cmcatalog, read.
type CMRank struct {
	ID, Category, Classes, Races int
	Mastery                      string
	Rank                         int
	Name                         string
	Parent, Cost, Level, Spent   int
	MinStats                     [7]int
	// ClassMinStats are the base stats it needs of the classes of a mask in
	// place of MinStats (minstats "INT:100;WIS:100@909": a group after a ";"
	// with "@" and a mask of the classes column's bits, a later group over an
	// earlier one; petition 2480, the Focus line: WIS for tanks and healers,
	// INT for the others)
	ClassMinStats []CMClassStats
	Requires      []CMAbility
	// RequireRanks are other masteries' ranks owned first (require_ranks);
	// one the catalog lacks is not checked
	RequireRanks []int
	// RequireQuests are the quests finished first (require_quests, their
	// ids): the stat-boost quests open the stat-boost lines, a trial a rank
	// (the user, 2026-10-29: "gate the stat boost masteries behind the
	// quests"; EQOA-Data's guide: "Bulging Muscles 1 ... is now available
	// for purchase"). Every id of every group, for what asks whether a rank
	// needs a quest at all.
	RequireQuests []int
	// QuestGroups is require_quests as the quests' own requires reads them
	// (database.ParseRequires): every group met, a group by any one of its
	// quests ("101346|101353|101360": a werebeast's rank, any were's form;
	// the user, 2026-11-01: "lets add weres and werehunters back"), each id
	// apart a group of its own as before
	QuestGroups [][]int
	Effects     [CMSlots]int
	// NoWereIllusion keeps its owner in its own body under a were form
	// (effects "NoWereIllusion:1", no slot of the window's: wereownbody.go)
	NoWereIllusion bool
	// GracefulKick plays its owner's Graceful Strike as a kick (effects
	// "GracefulKick:1", no slot of the window's: gracefulkick.go)
	GracefulKick bool
	// BreathPct makes its owner's breath last longer under water: each 6 s
	// step of it taken BreathPct% later (effects "Breath:N", no slot of the
	// window's: the Hold Breath line, the owner 2026-11-11)
	BreathPct int
	// Totem is the Totemcaller's totem masteries, in percent (effects
	// "TotemLife:N", "TotemPotency:N", "TotemRecast:N", "TotemReach:N", no
	// slot of the window's: totem.go's totemLife ... totemReach)
	Totem [totemMasteries]int
	// PetLook is the body its owner's pets take (a model DictID; effects
	// "PetLook:N", no slot of the window's: cmpetlook.go): of the pets its
	// Requires' spells summon (any of them, a require_spells "a|b|c"'s
	// alternatives too), every pet of its owner's where it requires none;
	// 0 none. Only the look: the pet's numbers and abilities are its spell's
	// (the owner, 2026-11-16: a player's construct as Jarek's Creation)
	PetLook uint32
	// PetArt is the art its owner's pets wear to a client that draws it
	// (effects "PetArt:N", a zone prop's DictID: cmpetlook.go), of the pets
	// PetLook's rule picks; a PS2 sees their body as it is (their spell's, or
	// a PetLook rank's). 0 none
	PetArt uint32
	// OnlyFor is the one character (its CharServerID) the rank is offered to
	// (effects "OnlyFor:N": "cm only for him", the owner 2026-11-16); 0
	// every character of its classes and races
	OnlyFor       uint32
	Adds, Removes []CMAbility
	Description   string
	Enabled       bool
}

// BookChange is what buying the rank does to the spell book: the abilities
// it gives and those it takes out (a removal does the reverse). An ability
// the rank both adds and removes as one spell is in neither: EQOA-Data's
// lists write a rank that improves a spell in place so (Quick Blade 1 adds
// and removes Dancing Blades, Hydromancy 1 Water Elementalkin), the live
// game swapping in an improved record of the same name, and this server has
// the one record, which the book keeps (a GM's review, F3 pass 19). Until
// then a purchase gave such a spell and then took it out, so Hydromancy 1
// cost a magician the Water Elementalkin that Hydromancy 2 needs.
func (r *CMRank) BookChange() (gives, takes []CMAbility) {
	added := map[int]bool{}
	for _, a := range r.Adds {
		if a.SpellID > 0 {
			added[a.SpellID] = true
		}
	}
	both := map[int]bool{}
	for _, a := range r.Removes {
		if a.SpellID > 0 && added[a.SpellID] {
			both[a.SpellID] = true
		}
	}
	for _, a := range r.Adds {
		if !both[a.SpellID] {
			gives = append(gives, a)
		}
	}
	for _, a := range r.Removes {
		if !both[a.SpellID] {
			takes = append(takes, a)
		}
	}
	return gives, takes
}

// takesGiftOf is whether r's purchase takes out, in any form of an entry
// (CMAbility.Alts), a spell o's gives: r was bought on o's spell, as Warlock's
// Wiggling Fingers on a Sorcerer's Fingers. Removed before r, o would leave r
// holding a spell no rank gives, to hand back at r's own removal (jib's board
// #875, 2026-12-02): RemoveCM refuses it, and a template takes r off and buys
// it again (planRespecLocked).
func (r *CMRank) takesGiftOf(o *CMRank) bool {
	if r == nil || o == nil || r == o {
		return false
	}
	gives, _ := o.BookChange()
	given := map[int]bool{}
	for _, a := range gives {
		if a.SpellID > 0 {
			given[a.SpellID] = true
		}
	}
	_, takes := r.BookChange()
	for _, a := range takes {
		for _, id := range a.ids() {
			if given[id] {
				return true
			}
		}
	}
	return false
}

// CMClassStats is a minstats group for the classes of a mask.
type CMClassStats struct {
	Classes int
	Stats   [7]int
	// Any: one of the group's stats at its figure is enough, its stats written
	// with "|" between them ("WIS:100|INT:100@909"; the owner, 2026-11-28,
	// Heirloom petition 3561: the Focus line opens for the tanks and healers by
	// 100 WIS or 100 INT); Order is their slots as written
	Any   bool
	Order []int
}

// classGroup is the last of the rank's class groups that holds the class, nil
// for none.
func (r *CMRank) classGroup(class int) *CMClassStats {
	var out *CMClassStats
	for i := range r.ClassMinStats {
		if g := &r.ClassMinStats[i]; classInMask(g.Classes, class) {
			out = g
		}
	}
	return out
}

// MinStatsFor is the base stats the rank needs of a character of the class:
// the last of its class groups that holds the class, else MinStats. Of a
// group of either stats (Any) every one is given: minStatsShown is one's.
func (r *CMRank) MinStatsFor(class int) [7]int {
	if g := r.classGroup(class); g != nil {
		return g.Stats
	}
	return r.MinStats
}

// minStatsShown is what the rank is shown to need of the player (the window's
// requirements): MinStatsFor, and of a group of either stats only one, the
// first the player has (its base and masteries, as cmBlockLocked counts),
// else the first written.
func (r *CMRank) minStatsShown(p *Player) [7]int {
	g := r.classGroup(p.Class)
	if g == nil || !g.Any || len(g.Order) == 0 {
		return r.MinStatsFor(p.Class)
	}
	pick := g.Order[0]
	have := cmBaseStats(p)
	for _, i := range g.Order {
		if have[i] >= g.Stats[i] {
			pick = i
			break
		}
	}
	var out [7]int
	out[pick] = g.Stats[pick]
	return out
}

// cmBaseStats is the stats a rank's minstats are held to: the base and the
// masteries' (no gear, no spells).
func cmBaseStats(p *Player) [7]int {
	base := [7]int{p.BaseStr, p.BaseSta, p.BaseAgi, p.BaseDex, p.BaseWis, p.BaseInt, p.BaseCha}
	for i := range base {
		base[i] += p.CMEffects[i]
	}
	return base
}

// parseMinStats reads minstats: "STR:100,STA:150" for every class, then any
// groups after a ";" ending "@mask" for the classes of the mask (the classes
// column's bits); a group without a mask adds to the first. A masked group
// whose stats have "|" between them needs one of them (CMClassStats.Any).
func parseMinStats(s string) (all [7]int, groups []CMClassStats) {
	for _, part := range strings.Split(s, ";") {
		stats, mask, masked := strings.Cut(part, "@")
		anyOf := masked && strings.Contains(stats, "|")
		var v [7]int
		var order []int
		for _, f := range strings.FieldsFunc(stats, func(c rune) bool { return c == ',' || c == '|' }) {
			for k, n := range parseStatList(f) {
				if slot, ok := cmStatSlots[k]; ok && slot < 7 {
					v[slot] += n
					order = append(order, slot)
				}
			}
		}
		if !masked {
			for j := range v {
				if v[j] > 0 {
					all[j] = v[j]
				}
			}
			continue
		}
		m, err := strconv.Atoi(strings.TrimSpace(mask))
		if err != nil || m <= 0 {
			continue
		}
		g := CMClassStats{Classes: m, Stats: v}
		if anyOf {
			g.Any, g.Order = true, order
		}
		groups = append(groups, g)
	}
	return all, groups
}

// cmCatalog is the ranks by id.
type cmCatalog struct {
	byID  map[int]*CMRank
	order []*CMRank
	adds  map[int]bool // the spells a rank adds (masterySpellLocked)
	// master is the spells a master class's rank adds (CMCategoryMaster: its
	// tag and its abilities; masterClassSpellLocked)
	master map[int]bool
	// racial is the spells a racial rank adds (racialpet.go)
	racial map[int]bool
}

// note keeps a rank, and the spells it adds.
func (c *cmCatalog) note(r *CMRank) {
	c.byID[r.ID] = r
	c.order = append(c.order, r)
	if c.adds == nil {
		c.adds = map[int]bool{}
	}
	for _, a := range r.Adds {
		if a.SpellID != 0 {
			c.adds[a.SpellID] = true
			if r.Category == CMCategoryMaster {
				if c.master == nil {
					c.master = map[int]bool{}
				}
				c.master[a.SpellID] = true
			}
			if r.racialRank() {
				if c.racial == nil {
					c.racial = map[int]bool{}
				}
				c.racial[a.SpellID] = true
			}
		}
	}
}

// masterySpellLocked is whether a mastery rank adds the spell (a scream's
// mastery form, which shares its group's part: lifetap.go). Must be called
// with the lock held.
func (w *World) masterySpellLocked(id int) bool {
	return w.cms != nil && w.cms.adds[id]
}

// ParseCMRank reads a cmcatalog row; what it cannot read it leaves out.
func ParseCMRank(r database.CMRankRow) *CMRank {
	c := &CMRank{ID: r.ID, Category: r.Category, Classes: r.Classes, Races: r.Races, Mastery: r.Mastery,
		Rank: r.Rank, Name: r.Name, Parent: r.Parent, Cost: r.Cost, Level: r.Level, Spent: r.Spent,
		Description: r.Description, Enabled: r.Enabled}
	c.MinStats, c.ClassMinStats = parseMinStats(r.MinStats)
	for k, v := range parseStatList(r.Effects) {
		if s, ok := cmStatSlots[k]; ok {
			c.Effects[s] += v
		}
		if k == cmNoWereIllusion && v > 0 {
			c.NoWereIllusion = true
		}
		if k == cmGracefulKick && v > 0 {
			c.GracefulKick = true
		}
		if k == "breath" && v > 0 {
			c.BreathPct += v
		}
		if i, ok := totemMasteryKeys[k]; ok && v > 0 {
			c.Totem[i] += v
		}
		if k == cmPetLook && v > 0 && v <= 0xFFFFFFFF {
			c.PetLook = uint32(v)
		}
		if k == cmPetArt && v > 0 && v <= 0xFFFFFFFF {
			c.PetArt = uint32(v)
		}
		if k == cmOnlyFor && v > 0 && v <= 0xFFFFFFFF {
			c.OnlyFor = uint32(v)
		}
	}
	c.Requires = parseAbilities(r.Requires, r.RequireSpells)
	c.RequireRanks = database.SpellIDs(r.RequireRanks) // a list of ids, as the spells' are
	c.QuestGroups = database.ParseRequires(r.RequireQuests)
	for _, g := range c.QuestGroups {
		c.RequireQuests = append(c.RequireQuests, g...)
	}
	c.Adds = parseAbilities(r.Adds, r.AddSpells)
	c.Removes = parseAbilities(r.Removes, r.RemoveSpells)
	return c
}

// parseStatList reads "STR:100, HP Factor:1" into lower-case keys without
// spaces.
func parseStatList(s string) map[string]int {
	out := map[string]int{}
	for _, f := range strings.Split(s, ",") {
		k, v, ok := strings.Cut(f, ":")
		if !ok {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			continue
		}
		key := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(k), " ", ""))
		out[key] += n
	}
	return out
}

// parseAbilities reads "Name@level; Name@level" and, beside it, the spell ids
// they were found as ("12,34", in the same order; missing ones 0), each id
// with the ids that stand in for it after a "|" ("12|56,34": Alts).
func parseAbilities(names, ids string) []CMAbility {
	var out []CMAbility
	for _, f := range strings.Split(names, ";") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		a := CMAbility{Name: f}
		if n, l, ok := strings.Cut(f, "@"); ok {
			a.Name = strings.TrimSpace(n)
			a.Level, _ = strconv.Atoi(strings.TrimSpace(l))
		}
		out = append(out, a)
	}
	idList := strings.Split(ids, ",")
	for i := range out {
		if i >= len(idList) {
			continue
		}
		alts := strings.Split(idList[i], "|") // "a|b": a, or b standing in for it (CMAbility.Alts)
		out[i].SpellID, _ = strconv.Atoi(strings.TrimSpace(alts[0]))
		for _, f := range alts[1:] {
			if id, err := strconv.Atoi(strings.TrimSpace(f)); err == nil && id > 0 {
				out[i].Alts = append(out[i].Alts, id)
			}
		}
	}
	return out
}

// LoadCMCatalog reads cmcatalog into the World (at the start, and when a GM
// edits it): how many ranks there are.
func (w *World) LoadCMCatalog(db *database.SQLiteDB) (int, error) {
	rows, err := db.CMCatalog()
	if err != nil {
		return 0, fmt.Errorf("cmcatalog: %w", err)
	}
	cat := &cmCatalog{byID: make(map[int]*CMRank, len(rows))}
	for _, r := range rows {
		cat.note(ParseCMRank(r))
	}
	w.mu.Lock()
	w.cms = cat
	for _, p := range w.Players {
		trainer := p.TrainerCap()
		p.refreshCMLocked(cat)
		p.RecalcStats(false)
		p.StatsDirty = true
		// where its trainer stops a base (mastery.go), as a purchase tells it
		if t := p.TrainerCap(); t != trainer && w.SessionManager != nil {
			if sess := w.findSessionByEntityIDLocked(p.ServerID); sess != nil {
				SendStatCap(sess, t)
			}
		}
	}
	w.mu.Unlock()
	return len(rows), nil
}

// SetCMCatalog is LoadCMCatalog with the rows given (tests).
func (w *World) SetCMCatalog(rows []database.CMRankRow) {
	cat := &cmCatalog{byID: make(map[int]*CMRank, len(rows))}
	for _, r := range rows {
		cat.note(ParseCMRank(r))
	}
	w.mu.Lock()
	w.cms = cat
	w.mu.Unlock()
}

// CMSummary says what the catalog holds, for the log at the start.
func (w *World) CMSummary() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.cms == nil || len(w.cms.order) == 0 {
		return "masteries: none in cmcatalog (none can be bought; tools/seed_masteries.py fills it)"
	}
	var n [5]int
	quests := 0
	for _, r := range w.cms.order {
		if r.Enabled && r.Category >= 0 && r.Category < 5 {
			n[r.Category]++
			if len(r.RequireQuests) > 0 {
				quests++
			}
		}
	}
	return fmt.Sprintf("masteries: %d ranks to buy (general %d, racial %d, archetype %d, class %d, master class %d; %d need a quest finished)",
		n[0]+n[1]+n[2]+n[3]+n[4], n[0], n[1], n[2], n[3], n[4], quests)
}

// offered is whether the rank is listed for the player: enabled, and for its
// class and race.
func (r *CMRank) offered(p *Player) bool {
	if r.OnlyFor != 0 {
		// one character's alone (OnlyFor), and of its classes and races
		return p != nil && p.CharServerID == r.OnlyFor && r.classRaceOffered(p.Class, p.Race)
	}
	return r.classRaceOffered(p.Class, p.Race)
}

// OfferedTo is whether the rank is listed for a character of the class and
// race: enabled, and for both (the Spell Archivist's, handlers/archivistmastery.go).
func (r *CMRank) OfferedTo(class, race int) bool {
	return r.OnlyFor == 0 && database.HeroicMasteryBoss(r.ID) == "" && r.classRaceOffered(class, race)
}

// OfferedToClass is OfferedTo whatever the race (the map's quest filters, which
// are made by class: handlers/questmarksfilter.go).
func (r *CMRank) OfferedToClass(class int) bool {
	return r.Enabled && r.OnlyFor == 0 && database.HeroicMasteryBoss(r.ID) == "" && classInMask(r.Classes, class)
}

// classRaceOffered is OfferedTo whoever the rank is for: enabled, and for the
// class and race. A rank for one character alone (OnlyFor) is OfferedTo no
// class and race, so no list made by class and race (the Spell Archivist's,
// the mercs') shows it; offered shows it to its one character.
func (r *CMRank) classRaceOffered(class, race int) bool {
	return r.Enabled && classInMask(r.Classes, class) && raceInMask(r.Races, race)
}

// refreshCMLocked sums the player's ranks' effects again.
func (p *Player) refreshCMLocked(cat *cmCatalog) {
	var s [CMSlots]int
	ownBody, kick := false, false
	breath, offRanks, defRanks := 0, 0, 0
	var totem [totemMasteries]int
	if cat != nil && p.Relive == nil { // a Relive's masteries sleep (marks.go)
		for id := range p.CMs {
			if r := cat.byID[id]; r != nil {
				for i, v := range r.Effects {
					s[i] += v
				}
				if r.Effects[cmSlotOff] != 0 {
					offRanks++
				}
				if r.Effects[cmSlotDef] != 0 {
					defRanks++
				}
				ownBody = ownBody || r.NoWereIllusion
				kick = kick || r.GracefulKick
				breath += r.BreathPct
				for i, v := range r.Totem {
					totem[i] += v
				}
			}
		}
	}
	p.CMBreathPct = breath
	p.CMTotem = totem
	p.CMEffects = s
	p.CMOffRanks, p.CMDefRanks = offRanks, defRanks
	p.MoveRateBonus = s[cmSlotMoveRate]
	p.WereOwnBody = ownBody
	p.GracefulKick = kick
}

// RestoreCMs puts the ranks a character bought on its session's player at
// the login (before its gear, whose RecalcStats counts them).
func (w *World) RestoreCMs(sess *session.Session, owned []database.OwnedCM) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return
	}
	p.CMs = make(map[int]int, len(owned))
	for _, o := range owned {
		p.CMs[o.ID] = o.Cost
	}
	p.refreshCMLocked(w.cms)
	p.RecalcStats(false)
}

// masterClassLocked is the Master Class the player holds, by its mastery's
// name ("Spellbinder"; a row with none by the rank's own), "" for none. Of
// two (a GM's doing: a second cannot be bought) the lowest rank id's.
func (w *World) masterClassLocked(p *Player) string {
	if w.cms == nil {
		return ""
	}
	best, name := 0, ""
	for id := range p.CMs {
		r := w.cms.byID[id]
		if r == nil || r.Category != CMCategoryMaster || (best != 0 && id > best) {
			continue
		}
		best, name = id, r.Mastery
		if name == "" {
			name = r.Name
		}
	}
	return name
}

// TargetInfoLines are the two lines 0x0010 carries about a player: its
// title, which CLIENT's info window shows in place of its class
// (VIWndGame::DrawTargetInfo), its Master Class (F3 20261026-135950: a
// Spellbinder is shown as one, not as an Enchanter), and its guild, shown
// under its name. A client told a race of racedefs passes as another (race.go)
// shows the other's word on its race line, so the title says the real one, "Hill
// Giant Titan", to any viewer but one whose client asked for race labels
// (racelabels.go): its race line says it, and the title stays "Titan". Under the
// guild come the player's combat record's lines, "PvP 12-3" and "Duels 5-2", once
// it has any (combatrecord.go, withRecord). A class of classdefs puts its name
// first, "Kerran Totemcaller Titan" (class.go), on every client.
func (w *World) TargetInfoLines(viewer, p *Player) (title, guild string) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	title = w.masterClassLocked(p)
	if IsCustomClass(p.Class) {
		// a class of classdefs passes as its wire class, whose word CLIENT
		// shows when the title is empty: the title says the real one on
		// every client, "Totemcaller" (class.go)
		title = strings.TrimSpace(ClassName(p.Class) + " " + title)
	}
	if HasRaceLabel(p.Race) && (viewer == nil || !viewer.RaceLabels) {
		title = strings.TrimSpace(RaceName(p.Race) + " " + title)
	}
	return title, withRecord(p.GuildName, p.record.Lines())
}

// CMEntry is one rank as the window lists it.
type CMEntry struct {
	ID, Parent, Category, Cost int
	Owned, Known               bool
	Name                       string
}

// CMNode is one rank opened.
type CMNode struct {
	CMEntry
	Level, Spent int
	MinStats     [7]int
	Rank         int
	Title, Text  string
	Mods         []CMMod
	Abilities    []CMEntryLine // adds (Add true) and removes or needs
	Masteries    []string      // what it still needs, said
}

// CMMod is a stat a rank modifies: its slot and by how much.
type CMMod struct {
	Slot, Value int
}

// CMEntryLine is an ability line of an opened rank.
type CMEntryLine struct {
	Text string
	Add  bool
}

// CMState is what the dump's mastery block and a purchase's reply carry
// besides the points: the run speed, the 29 stats the masteries add (the
// seven caps they raise among them, slots 7-13, which no window reads) and
// the seven m_bonus CLIENT adds to m_p44 for a stat's cap: TrainerBonuses,
// each stat's cap less the highest (mastery.go), not the raises themselves.
type CMState struct {
	Speed   float32
	Stats   [CMSlots]int
	Bonuses [7]int
}

func (p *Player) cmStateLocked() CMState {
	return CMState{Speed: p.SpeedNow(), Stats: p.CMEffects, Bonuses: p.TrainerBonuses()}
}

// CMStateOf is the session's player's CMState (the MemoryDump's).
func (w *World) CMStateOf(sess *session.Session) (CMState, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return CMState{}, false
	}
	return p.cmStateLocked(), true
}

// CMStateOfPlayer is p's CMState (the MemoryDump writer holds the player).
func CMStateOfPlayer(p *Player) CMState { return p.cmStateLocked() }

// CMKnows is what a rank's prerequisites look at that the World does not
// keep, each by id: the spells in the character's book, the quests it has
// finished, and the names of the quests in the game (the mastery window's
// handler reads them, the book off the database and the quests off the quest
// engine, before it asks the World).
type CMKnows struct {
	Book, Quests  map[int]bool
	QuestNames    map[int]string
	HeroicUnlocks map[string]bool
}

func (r *CMRank) unlockedBy(k CMKnows) bool {
	boss := database.HeroicMasteryBoss(r.ID)
	return boss == "" || k.HeroicUnlocks[boss]
}

// cmBlockLocked is why the player cannot buy the rank now, "" when it can
// (the points aside): what makes it "known" in the window.
func (w *World) cmBlockLocked(p *Player, r *CMRank, k CMKnows) string {
	if _, ok := p.CMs[r.ID]; ok {
		return "You already have that mastery."
	}
	if r.Category == CMCategoryMaster {
		// before anything else it needs, as the live client checks it
		// first: another Master Class held (its own abilities are its)
		for id := range p.CMs {
			if o := w.cms.byID[id]; o != nil && o.Category == CMCategoryMaster && o.Mastery != r.Mastery {
				return OneMasterClass
			}
		}
	}
	if r.Parent != 0 {
		if _, ok := p.CMs[r.Parent]; !ok {
			name := "the rank before it"
			if pr := w.cms.byID[r.Parent]; pr != nil {
				name = pr.Name
			}
			return fmt.Sprintf("You must have %s first.", name)
		}
	}
	for _, id := range r.RequireRanks {
		if o := w.cms.byID[id]; o != nil {
			if _, ok := p.CMs[id]; !ok {
				return fmt.Sprintf("You must have %s first.", o.Name)
			}
		}
	}
	if p.Level < r.Level {
		return fmt.Sprintf("You must be level %d to buy %s.", r.Level, r.Name)
	}
	if names := r.unmetQuests(k); len(names) == 1 {
		return fmt.Sprintf("You must finish %s to buy %s.", names[0], r.Name)
	} else if len(names) > 1 {
		return fmt.Sprintf("You must finish one of %s to buy %s.", strings.Join(names, ", "), r.Name)
	}
	if p.Mastery.Spent < r.Spent {
		return fmt.Sprintf("You must have spent %d mastery points to buy %s.", r.Spent, r.Name)
	}
	have := cmBaseStats(p)
	if g := r.classGroup(p.Class); g != nil && g.Any && len(g.Order) > 0 {
		// one of them is enough (CMClassStats.Any)
		met := false
		var words []string
		for _, i := range g.Order {
			met = met || have[i] >= g.Stats[i]
			words = append(words, fmt.Sprintf("%s %d", statNames[i], g.Stats[i]))
		}
		if !met {
			return fmt.Sprintf("You need %s to buy %s.", strings.Join(words, " or "), r.Name)
		}
	} else {
		for i, need := range r.MinStatsFor(p.Class) {
			if need > 0 && have[i] < need {
				return fmt.Sprintf("Your %s must be at least %d to buy %s.", statNames[i], need, r.Name)
			}
		}
	}
	for _, a := range r.Requires {
		if a.SpellID > 0 && !a.heldIn(k.Book) { // a name never found is not checked
			return fmt.Sprintf("You must know %s to buy %s.", a.Name, r.Name)
		}
	}
	return ""
}

// unmetQuests is the first of the rank's quest groups the character has not
// met, by the names of its quests in the game; nil when every group is met.
// A quest not in the game (a draft, or none) bars no one, as a trip a draft
// unlocks does not (questtrips.go): no one can finish it, and a GM taking a
// quest out locks no rank for good. So a group is met by any one of its
// quests in the game finished, and bars no one when none of them is in it.
func (r *CMRank) unmetQuests(k CMKnows) []string {
	for _, g := range r.QuestGroups {
		var names []string
		met := false
		for _, id := range g {
			name, in := k.QuestNames[id]
			if !in {
				continue
			}
			if k.Quests[id] {
				met = true
				break
			}
			names = append(names, name)
		}
		if !met && len(names) > 0 {
			return names
		}
	}
	return nil
}

// CMList is the window's list for the session's player: every rank its
// class and race are offered, and every rank it owns whether or not they are
// (a GM's race change keeps the old race's master class: Heirloom petition
// 3023, an Erudite made a Gnoll who kept Scholar; its ranks still count,
// refreshCMLocked, and are listed so the window shows them), owned and known
// flags its own.
func (w *World) CMList(sess *session.Session, k CMKnows) []CMEntry {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || w.cms == nil {
		return nil
	}
	var out []CMEntry
	for _, r := range w.cms.order {
		_, owned := p.CMs[r.ID]
		if (!r.offered(p) || !r.unlockedBy(k)) && !owned {
			continue
		}
		out = append(out, CMEntry{ID: r.ID, Parent: r.Parent, Category: r.Category, Cost: r.Cost,
			Owned: owned, Known: !owned && w.cmBlockLocked(p, r, k) == "", Name: r.Name})
	}
	w.cmListParentsLocked(out)
	return out
}

// CMOpenedBy is the names of the ranks a quest just finished opens for the
// session's player, in the catalog's order: those offered to it and not owned
// that need the quest (RequireQuests) and now have every quest they need in
// the game finished (k's), whatever else they still need.
func (w *World) CMOpenedBy(sess *session.Session, questID int, k CMKnows) []string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || w.cms == nil {
		return nil
	}
	var out []string
	for _, r := range w.cms.order {
		if !r.offered(p) || !r.unlockedBy(k) || !slices.Contains(r.RequireQuests, questID) {
			continue
		}
		if _, owned := p.CMs[r.ID]; owned {
			continue
		}
		if r.unmetQuests(k) == nil {
			out = append(out, r.Name)
		}
	}
	return out
}

// cmListParentsLocked sets the parent key each master class's ability is
// listed with. A purchase checks the catalog's parent (cmBlockLocked); the
// window reads the listed one only to sort a category into chains (decomp
// viwndclassmastery.cpp, SelectCategory and Chain: a skill whose parent is
// no listed skill's key, then one at a time the first whose parent is the
// last one's key; Owned shows each chain's LAST skill, Available each
// chain's FIRST, "???" and "Locked" unless known). The keys come with the
// list, at the window's opening (Recv08), and stay through a purchase
// (Recv05 brings the flags alone). A master class's abilities need only the
// class, its first rank (tools/seed_masteries.py; F3 20261026-222613), and
// are listed:
//   - the class owned: with no parent (0), so Owned shows the class and every
//     ability bought, and Available every one to buy; one improving another
//     (its parent another ability, Immortal Guard Guard's) keeps it, shown in
//     its place once owned;
//   - the class buyable now: as the catalog has them, so once it is bought in
//     this window every ability is a chain of its own (each ability past the
//     first a "???" of its own until then);
//   - else: one after another in rank order, the first under the class, so a
//     locked master class is one "???", as when its ranks were a chain.
//
// A purchase or a removal that changes these keys is answered with the whole
// list again before its reply (handlers' listAgain): a class locked at the
// opening and made buyable in the window would otherwise keep its chain, its
// second ability under its first.
func (w *World) cmListParentsLocked(out []CMEntry) {
	at := make(map[int]int, len(out))
	for i, e := range out {
		at[e.ID] = i
	}
	abilities := map[int][]int{} // a master class's first rank: its abilities listed
	for i, e := range out {
		if e.Category != CMCategoryMaster || e.Parent == 0 {
			continue
		}
		if tag := w.cmMasterClassOf(e.ID); tag != 0 {
			if _, ok := at[tag]; ok {
				abilities[tag] = append(abilities[tag], i)
			}
		}
	}
	for tag, idx := range abilities {
		switch class := out[at[tag]]; {
		case class.Owned:
			for _, i := range idx {
				if out[i].Parent == tag {
					out[i].Parent = 0
				}
			}
		case class.Known:
		default:
			sort.SliceStable(idx, func(a, b int) bool {
				ra, rb := w.cms.byID[out[idx[a]].ID], w.cms.byID[out[idx[b]].ID]
				return ra.Rank < rb.Rank || ra.Rank == rb.Rank && ra.ID < rb.ID
			})
			prev := tag
			for _, i := range idx {
				out[i].Parent, prev = prev, out[i].ID
			}
		}
	}
}

// cmMasterClassOf is the first rank of the master class a rank is of: its
// parents followed to one with none, every one a Master Class rank; 0 when
// not, or past a loop a GM's rows could make.
func (w *World) cmMasterClassOf(id int) int {
	for range 16 {
		r := w.cms.byID[id]
		if r == nil || r.Category != CMCategoryMaster {
			return 0
		}
		if r.Parent == 0 {
			return id
		}
		id = r.Parent
	}
	return 0
}

// CMNodeOf is one rank opened for the session's player; false when it is
// not offered to it.
func (w *World) CMNodeOf(sess *session.Session, id int, k CMKnows) (CMNode, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || w.cms == nil {
		return CMNode{}, false
	}
	r := w.cms.byID[id]
	if r == nil || !r.offered(p) {
		return CMNode{}, false
	}
	_, owned := p.CMs[r.ID]
	if !owned && !r.unlockedBy(k) {
		return CMNode{}, false
	}
	block := w.cmBlockLocked(p, r, k)
	n := CMNode{CMEntry: CMEntry{ID: r.ID, Parent: r.Parent, Category: r.Category, Cost: r.Cost,
		Owned: owned, Known: !owned && block == "", Name: r.Name},
		Level: r.Level, Spent: r.Spent, MinStats: r.minStatsShown(p), Rank: r.Rank, Title: r.Name}
	n.Text = r.Description
	if n.Text == "" {
		n.Text = r.Mastery
	}
	n.Text += fmt.Sprintf(" Cost: %d.", r.Cost)
	if !owned && block != "" {
		n.Text += " " + block
	}
	for i, v := range r.Effects {
		if v != 0 {
			n.Mods = append(n.Mods, CMMod{Slot: i, Value: v})
		}
	}
	for _, a := range r.Adds {
		n.Abilities = append(n.Abilities, CMEntryLine{Text: a.Name, Add: true})
	}
	seen := map[string]bool{}
	for _, a := range r.Removes {
		seen[strings.ToLower(a.Name)] = true
		n.Abilities = append(n.Abilities, CMEntryLine{Text: a.Name})
	}
	// a spell it needs is said on the Required Masteries page, "Needs: <spell>": an
	// ability line not added reads as one it takes out (jibrish 2026-12-07, board
	// jib #1251 item 35; Live petition 5812: Glimmering Reality's Illusions read as
	// removed); one it takes out too is said once, as taken out
	var needs []string
	for _, a := range r.Requires {
		if !seen[strings.ToLower(a.Name)] {
			needs = append(needs, cmNeedsPrefix+a.Name)
		}
	}
	// the masteries it needs, each said, a held one marked (cmHeldMark): until
	// 2026-11-21 a held one was left out, so a rank whose other bars stood
	// showed none of what it needs (Live petition 5398, Innoruuk: "I didn't see
	// it as a requirement when clicking it's proper \"???\" in class mastery
	// window": Death Knight's Tainted Blood 3 and Parasitic Bond 3)
	// (the rank before it, its own line's, only while it lacks it)
	if r.Parent != 0 {
		if _, ok := p.CMs[r.Parent]; !ok {
			if pr := w.cms.byID[r.Parent]; pr != nil {
				n.Masteries = append(n.Masteries, pr.Name)
			}
		}
	}
	for _, id := range r.RequireRanks {
		if o := w.cms.byID[id]; o != nil {
			if _, ok := p.CMs[id]; ok {
				n.Masteries = append(n.Masteries, o.Name+cmHeldMark)
			} else {
				n.Masteries = append(n.Masteries, o.Name)
			}
		}
	}
	n.Masteries = append(n.Masteries, needs...)
	if !owned {
		n.Masteries = append(n.Masteries, w.cmUnshownBlocksLocked(p, r, k)...)
	}
	return n, true
}

// cmNeedsPrefix starts a spell a rank needs on its Required Masteries page (CMNodeOf).
const cmNeedsPrefix = "Needs: "

// cmHeldMark follows a required mastery the character holds on the
// Requirements window's Required Masteries page (CMNodeOf).
const cmHeldMark = " (held)"

// cmUnshownBlocksLocked is what bars the rank that CLIENT's Requirements
// window has no page for, said as lines of its Required Masteries page (the
// one list of free text it shows). A rank not known is listed "???" and
// opens that window, not the inspector, so the description's refusal is
// never read; its pages show the level, the masteries, the abilities and
// the minimum stats and points spent. A player (Hill Giant shadow knight, 2026-11-16)
// held Titan and saw Slayer, Death Knight and Soldier "???" with every
// requirement those pages showed met: the one Master Class rule (its own
// class's other ranks are not barred, cmBlockLocked) and the quests a rank
// needs are said here.
func (w *World) cmUnshownBlocksLocked(p *Player, r *CMRank, k CMKnows) []string {
	var out []string
	if r.Category == CMCategoryMaster {
		held := ""
		for id := range p.CMs {
			if o := w.cms.byID[id]; o != nil && o.Category == CMCategoryMaster && o.Mastery != r.Mastery {
				if held = o.Mastery; held == "" {
					held = o.Name
				}
				if o.Parent == 0 {
					break // the class itself, not one of its abilities
				}
			}
		}
		if held != "" {
			out = append(out, "Only one Master Class: you hold "+held)
		}
	}
	switch names := r.unmetQuests(k); len(names) {
	case 0:
	case 1:
		out = append(out, "Quest: "+names[0])
	default:
		out = append(out, "One of these quests:")
		for _, name := range names {
			out = append(out, "  "+name)
		}
	}
	return out
}

// CMResult is what a purchase or a removal did: the refusal when it did
// nothing, else the rank, the points now, the stats for the reply, and the
// ranks it took away (a removal).
type CMResult struct {
	Refusal string
	Rank    *CMRank
	Paid    int
	Mastery Mastery
	State   CMState
	Removed []int
	// GiveBack and TakeOut are a removal's change to the book: what the rank
	// replaced, back in, and what it gave, out; but not a spell a rank the
	// player keeps gave (it stays) or replaced (it stays out), so with Icy and
	// Static Destruction both owned, removing one keeps the Fiery spells the
	// other gives and does not hand back the Nova the other replaced
	// (cmRemovalBookLocked)
	GiveBack, TakeOut []CMAbility
}

// BuyCM buys a rank for the session's player: its points and ranks changed
// and its stats again; the caller keeps it and grants the abilities.
func (w *World) BuyCM(sess *session.Session, id int, k CMKnows) CMResult {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return CMResult{Refusal: "You are not in the world."}
	}
	if w.cms == nil {
		return CMResult{Refusal: "No mastery can be bought here."}
	}
	r := w.cms.byID[id]
	if r == nil || !r.offered(p) || !r.unlockedBy(k) {
		return CMResult{Refusal: "That mastery is not offered to you."}
	}
	if why := w.cmBlockLocked(p, r, k); why != "" {
		return CMResult{Refusal: why, Rank: r}
	}
	if p.Mastery.Points < r.Cost {
		return CMResult{Refusal: fmt.Sprintf("You need %d mastery points to buy %s: you have %d.", r.Cost, r.Name, p.Mastery.Points), Rank: r}
	}
	if p.CMs == nil {
		p.CMs = map[int]int{}
	}
	p.Mastery.Points -= r.Cost
	p.Mastery.Spent += r.Cost
	p.CMs[r.ID] = r.Cost
	w.cmChangedLocked(p)
	log.Printf("Mastery: %s bought %s (%d) for %d: %s", p.Name, r.Name, r.ID, r.Cost, masteryLine(p.Mastery))
	return CMResult{Rank: r, Paid: r.Cost, Mastery: p.Mastery, State: p.cmStateLocked()}
}

// RemoveCM removes a rank the session's player has, giving nothing back
// (the file's doc): its points leave the spent ones, so the character holds
// that many fewer and earns them again. Not one another of its ranks
// follows, nor one a rank it keeps needs the points spent of, nor one whose
// spell a rank it keeps was bought on (takesGiftOf). Paid is what the rank
// cost.
func (w *World) RemoveCM(sess *session.Session, id int) CMResult {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return CMResult{Refusal: "You are not in the world."}
	}
	r, name, paid, refusal := w.cmRemovalLocked(p, id)
	if refusal != "" {
		return CMResult{Refusal: refusal, Rank: r}
	}
	delete(p.CMs, id)
	p.Mastery.Spent = max(0, p.Mastery.Spent-paid)
	w.cmChangedLocked(p)
	log.Printf("Mastery: %s removed %s (%d), its %d points gone: %s", p.Name, name, id, paid, masteryLine(p.Mastery))
	res := CMResult{Rank: r, Paid: paid, Mastery: p.Mastery, State: p.cmStateLocked(), Removed: []int{id}}
	if r != nil {
		res.GiveBack, res.TakeOut = w.cmRemovalBookLocked(p, r)
	}
	return res
}

// CMRemoval is RemoveCM's answer without the removal: its refusal, or the
// rank and what it cost (Paid), nothing changed. The window's removal asks
// first with it (handlers' classmastery.go: the points are not refunded).
func (w *World) CMRemoval(sess *session.Session, id int) CMResult {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return CMResult{Refusal: "You are not in the world."}
	}
	r, _, paid, refusal := w.cmRemovalLocked(p, id)
	if refusal != "" {
		return CMResult{Refusal: refusal, Rank: r}
	}
	return CMResult{Rank: r, Paid: paid, Mastery: p.Mastery}
}

// cmRemovalLocked is whether p may remove its rank id (RemoveCM's rules): the
// rank (nil when the catalog lacks it), its name, what it cost, and the
// refusal, "" for none. Must be called with the lock held.
func (w *World) cmRemovalLocked(p *Player, id int) (r *CMRank, name string, paid int, refusal string) {
	paid, ok := p.CMs[id]
	if !ok {
		return nil, "", 0, "You do not have that mastery."
	}
	if w.cms != nil {
		r = w.cms.byID[id]
	}
	name = fmt.Sprintf("mastery %d", id)
	if r != nil {
		name = r.Name
	}
	// a later rank of it first, and a rank of another mastery that needs it
	for oid := range p.CMs {
		if o := w.cmRank(oid); o != nil && (o.Parent == id || slices.Contains(o.RequireRanks, id)) {
			return r, name, paid, fmt.Sprintf("Remove %s before %s.", o.Name, name)
		}
	}
	// and one bought on a spell it gives (takesGiftOf): Warlock's Wiggling
	// Fingers before a Sorcerer's Fingers it took
	for oid := range p.CMs {
		if o := w.cmRank(oid); o != nil && oid != id && o.takesGiftOf(r) {
			return r, name, paid, fmt.Sprintf("Remove %s before %s.", o.Name, name)
		}
	}
	spent := p.Mastery.Spent - paid
	for oid, opaid := range p.CMs {
		if oid == id {
			continue
		}
		if o := w.cmRank(oid); o != nil && o.Spent > 0 && spent-opaid < o.Spent {
			return r, name, paid, fmt.Sprintf("%s needs %d mastery points spent: remove it before %s.", o.Name, o.Spent, name)
		}
	}
	return r, name, paid, ""
}

// cmRemovalBookLocked is the book's change at the removal of r, the player's
// ranks without it already (CMResult.GiveBack and TakeOut). Must be called
// with the lock held.
func (w *World) cmRemovalBookLocked(p *Player, r *CMRank) (giveBack, takeOut []CMAbility) {
	var kept []*CMRank
	for oid := range p.CMs {
		if o := w.cmRank(oid); o != nil {
			kept = append(kept, o)
		}
	}
	takeOut, giveBack = CMRemovalBook([]*CMRank{r}, kept)
	return giveBack, takeOut
}

// CMRemovalBook is the book's change at the removal of several ranks at once
// (a reset, a template's), the ranks kept still held: out, every spell a
// removed rank gives but one a kept rank gives (it stays); back in, every
// spell a removed rank replaced but one another removed rank gives (a
// replacement of a line, itself replaced: out) and one a kept rank replaced
// (it stays out). Whatever order the ranks are in. Until 2026-11-13 a reset
// undid each rank in turn by id, so in a line whose ranks replace the one
// before (Hydromancy 2 the first rank's pet; the necromancer's pet looks,
// petition 1994) the first rank's spell went back in after the second's
// was taken out: a book with the line's spells side by side.
//
// A replaced entry with stand-ins ("a|b|c": CMAbility.Alts) is judged form by
// form, and goes back with the forms that may (CMAbility.only); a kept rank's
// entry stays out in every form. The caller gives back the form the removed
// rank took (handlers' heldBack). So Warlock's Wiggling Fingers, bought on
// three Sorcerer's Fingers and removed with the Sorcerer's upgrades kept,
// gives back the Sorcerer's Fingers it took (the plain Fingers the upgrades
// replaced stay out), and a reset of the upgrades and Wiggling gives back the
// plain Fingers alone (the Sorcerer's ones go with their upgrades): jib's
// board #875.
func CMRemovalBook(removed, kept []*CMRank) (takeOut, giveBack []CMAbility) {
	keptGives, keptTakes, removedGives := map[int]bool{}, map[int]bool{}, map[int]bool{}
	for _, o := range kept {
		g, t := o.BookChange()
		for _, a := range g {
			keptGives[a.SpellID] = true
		}
		for _, a := range t {
			for _, id := range a.ids() {
				keptTakes[id] = true
			}
		}
	}
	for _, r := range removed {
		g, _ := r.BookChange()
		for _, a := range g {
			removedGives[a.SpellID] = true
		}
	}
	outSeen, backSeen := map[int]bool{}, map[int]bool{}
	for _, r := range removed {
		g, t := r.BookChange()
		for _, a := range g {
			if a.SpellID > 0 && (keptGives[a.SpellID] || outSeen[a.SpellID]) {
				continue
			}
			outSeen[a.SpellID] = a.SpellID > 0
			takeOut = append(takeOut, a)
		}
		for _, a := range t {
			if a.SpellID <= 0 {
				giveBack = append(giveBack, a)
				continue
			}
			back, ok := a.only(func(id int) bool { return !keptTakes[id] && !removedGives[id] && !backSeen[id] })
			if !ok {
				continue
			}
			for _, id := range back.ids() {
				backSeen[id] = true
			}
			giveBack = append(giveBack, back)
		}
	}
	return takeOut, giveBack
}

// CMAddBook is the book's change at the purchase of several ranks at once (a
// template's): in, every spell an added rank gives but one another added
// rank replaces (a line's step bought past); out, every spell an added rank
// replaces. Whatever order the ranks are in (CMRemovalBook's doc). A
// replaced entry with stand-ins replaces every form of it ("a|b|c":
// CMAbility.Alts), so a Sorcerer's Fingers bought with Warlock's Wiggling
// Fingers, which takes it, is never given (jib's board #875).
func CMAddBook(added []*CMRank) (give, take []CMAbility) {
	takes := map[int]bool{}
	for _, r := range added {
		_, t := r.BookChange()
		for _, a := range t {
			for _, id := range a.ids() {
				takes[id] = true
			}
		}
	}
	giveSeen, takeSeen := map[int]bool{}, map[int]bool{}
	for _, r := range added {
		g, t := r.BookChange()
		for _, a := range g {
			if a.SpellID > 0 && (takes[a.SpellID] || giveSeen[a.SpellID]) {
				continue
			}
			giveSeen[a.SpellID] = a.SpellID > 0
			give = append(give, a)
		}
		for _, a := range t {
			if a.SpellID <= 0 {
				take = append(take, a)
				continue
			}
			out, ok := a.only(func(id int) bool { return !takeSeen[id] })
			if !ok {
				continue
			}
			for _, id := range out.ids() {
				takeSeen[id] = true
			}
			take = append(take, out)
		}
	}
	return give, take
}

// CMAddTaken is, for each of several ranks bought at once (CMAddBook), the
// spells its purchase took (cmtaken; handlers' noteTaken), took being every
// spell the book gave up. An entry that holds a spell another rank of them
// gives (a Sorcerer's Fingers bought with Warlock's Wiggling Fingers) took
// that spell, never given; any other took the forms of it the book gave up.
// One rank bought alone took what the book gave up of its entries, as ever.
func CMAddTaken(added []*CMRank, took []int) map[int][]int {
	gone := map[int]bool{}
	for _, id := range took {
		gone[id] = true
	}
	givers := map[int][]*CMRank{} // spell -> the ranks of them giving it
	for _, r := range added {
		g, _ := r.BookChange()
		for _, a := range g {
			if a.SpellID > 0 {
				givers[a.SpellID] = append(givers[a.SpellID], r)
			}
		}
	}
	out := map[int][]int{}
	for _, r := range added {
		_, t := r.BookChange()
		for _, a := range t {
			if a.SpellID <= 0 { // no spell found for it: never taken (takeAbilitiesIDs)
				continue
			}
			var fed []int // forms of it another rank of them gives
			for _, id := range a.ids() {
				for _, o := range givers[id] {
					if o != r {
						fed = append(fed, id)
						break
					}
				}
			}
			if len(fed) > 0 {
				out[r.ID] = append(out[r.ID], fed...)
				continue
			}
			for _, id := range a.ids() {
				if gone[id] {
					out[r.ID] = append(out[r.ID], id)
				}
			}
		}
	}
	return out
}

// CMRankByID is a rank of the catalog (nil when none). The catalog is never
// changed in place (a GM's edit loads a new one), so the rank may be read
// without the lock.
func (w *World) CMRankByID(id int) *CMRank {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.cmRank(id)
}

// CMSubject is whose masteries a GM's #cm and #cmreset are about: the player
// the GM targets, else the GM.
func (w *World) CMSubject(sess *session.Session, objectID uint32) *session.Session {
	w.mu.Lock()
	defer w.mu.Unlock()
	if objectID != 0 && objectID != 0xFFFFFFFF && w.SessionManager != nil {
		if ent, ok := w.findEntityByObjectIDLocked(sess, objectID); ok {
			if t, ok := ent.(*Player); ok {
				if s := w.findSessionByEntityIDLocked(t.ServerID); s != nil {
					return s
				}
			}
		}
	}
	return sess
}

// ReloadCMs puts a character's ranks, as charcms holds them now, on it where
// it stands (a GM's edit of its rows in the panel): its name, and false when
// it is not in the world.
func (w *World) ReloadCMs(serverID uint32, owned []database.OwnedCM) (string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.playerByCharacterLocked(serverID)
	if p == nil {
		return "", false
	}
	p.CMs = make(map[int]int, len(owned))
	for _, o := range owned {
		p.CMs[o.ID] = o.Cost
	}
	w.cmChangedLocked(p)
	return p.Name, true
}

func (w *World) cmRank(id int) *CMRank {
	if w.cms == nil {
		return nil
	}
	return w.cms.byID[id]
}

// cmChangedLocked puts the player's ranks on its stats: the effects summed,
// the stats again within the new caps, a new run speed told, and a new
// TrainerCap (0x001C: where the trainer stops a base; mastery.go), and the
// HUD's bar again where it is the way to the next mastery point
// (sendMasteryBarLocked).
func (w *World) cmChangedLocked(p *Player) {
	speed, trainer := p.SpeedNow(), p.TrainerCap()
	p.refreshCMLocked(w.cms)
	p.RecalcStats(false)
	p.StatsDirty = true
	if w.SessionManager == nil {
		return
	}
	w.sendMasteryBarLocked(p)
	if s, t := p.SpeedNow(), p.TrainerCap(); s != speed || t != trainer {
		if sess := w.findSessionByEntityIDLocked(p.ServerID); sess != nil {
			if s != speed {
				sendPlayerSpeed(sess, s)
			}
			if t != trainer {
				SendStatCap(sess, t)
			}
		}
	}
}

// CMCount is how many mastery ranks the session's player holds (a
// rehabilitator says when there is nothing to reset), -1 when it is not in
// the world.
func (w *World) CMCount(sess *session.Session) int {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return -1
	}
	// points spent on no rank held count as one to reset (ResetCMs gives
	// them back; Heirloom petition 4101)
	if len(p.CMs) == 0 && p.Mastery.Spent > 0 {
		return 1
	}
	return len(p.CMs)
}

// ResetCMs takes every rank from the session's player and gives back what
// they cost (#cmreset): the ranks taken.
func (w *World) ResetCMs(sess *session.Session) CMResult {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return CMResult{Refusal: "You are not in the world."}
	}
	var ids []int
	back := 0
	for id, paid := range p.CMs {
		ids = append(ids, id)
		back += paid
	}
	sort.Ints(ids)
	p.CMs = map[int]int{}
	// with every rank gone nothing stays spent: points spent on no rank it
	// holds (a rank taken out of the catalog, a class withdrawn) come back
	// too (Heirloom petition 4101: Hoofbite's 295 spent on none)
	if orphan := p.Mastery.Spent - back; orphan > 0 {
		log.Printf("Mastery: %s's reset returns %d points spent on no rank held", p.Name, orphan)
		back += orphan
	}
	p.Mastery.Points += back
	p.Mastery.Spent = 0
	w.cmChangedLocked(p)
	return CMResult{Paid: back, Mastery: p.Mastery, State: p.cmStateLocked(), Removed: ids}
}

// CMLines is a character's ranks for a GM, by category and name.
func (w *World) CMLines(sess *session.Session) []string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return nil
	}
	cats := [5]string{"general", "racial", "archetype", "class", "master class"}
	var names []string
	for id, paid := range p.CMs {
		r := w.cmRank(id)
		if r == nil {
			names = append(names, fmt.Sprintf("#%d (not in the catalog, %d paid)", id, paid))
			continue
		}
		cat := "?"
		if r.Category >= 0 && r.Category < 5 {
			cat = cats[r.Category]
		}
		names = append(names, fmt.Sprintf("%s (%s, %d)", r.Name, cat, paid))
	}
	sort.Strings(names)
	out := []string{fmt.Sprintf("%s: %d masteries; %s", p.Name, len(p.CMs), masteryLine(p.Mastery))}
	if len(names) > 0 {
		out = append(out, strings.Join(names, ", "))
	}
	var gives []string
	for i, v := range p.CMEffects {
		if v != 0 {
			gives = append(gives, fmt.Sprintf("%s %+d", cmSlotNames[i], v))
		}
	}
	if len(gives) > 0 {
		out = append(out, "They give: "+strings.Join(gives, ", "))
	}
	return out
}
