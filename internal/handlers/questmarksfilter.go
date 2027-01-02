package handlers

import (
	"fmt"
	"log"
	"regexp"
	"sort"
	"strings"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// questmarksfilter.go — the map's quest filters (the owner, 2026-12-09: "When
// they click quests lets add some filters that show relevant spell quests",
// "another for armor quests", "quests that eventually unlock a new place, like
// PoD entry quest, ZP entry quest, plane of sky and so on", "Epic/path quests
// or quests required to unlock an epic or path quest", "Hunt & Gather quests";
// "show you the next one on the chain. So if you have the level 30 path done,
// aren't level 40 yet, itll show you the level 40 path next but it should say
// that its for level 40").
//
// A client that reads the server's offer of quest marks (OpcodeQuestMarkers'
// u32 with questMarksOfferFilters) may answer with filter bits in the u32's
// second byte (markFilter*); its set is then the filter's quests to take, and every
// step under way:
//
//   - a quest is the filter's when it is one itself (questOwnFilters, for the
//     player's class: a spell, armour or any gear among its rewards for the
//     class, a class mastery of the class's it opens, a trip it opens, a path or epic, a hunt and gather, a were line's, the
//     werehunters' or the vampires'), or when a quest of
//     the filter the class may take requires it, at any remove (its chain's
//     earlier quests: questFilters' lead, which its words name);
//   - its quests to take are marked at any level below the player's (not
//     only near it: SetQuestMarksBelow is for the unfiltered set);
//   - a quest of the filter the player's level alone keeps from it (mayTakeAt
//     at its lowest level) is marked too, flagged questFlagLater: one whose
//     earlier quests are all finished (the next of its chain, however far its
//     level), and one that requires none within laterStartWithin levels;
//   - the steps of every quest under way are marked, the filter's or not: until
//     2027-01-01 a filter hid them, and as it is kept for every character, players
//     wrote that their marks were gone (petitions 7089, 7302 and 8149).
//
// A filter's quest's detail says what it opens or leads to before its
// rewards; a were line's quest says its line first, whatever the filter
// ("Starts the ratwere line"). A set without a filter is as before: an old client never sends
// one, and a server before them reads the answer as nonzero, every quest.

// The filters, a bit each, as a client answers them (the u32's second byte).
const (
	markFilterSpells  uint8 = 1 << iota // a spell for the player's class among its rewards (questText.abilityFor)
	markFilterArmour                    // armour for the class among its rewards (armourWear)
	markFilterPlaces                    // it opens a trip (questunlocks: the Plane of Disease, the Plane of Sky, Zaoran Plateau...)
	markFilterEpic                      // a path quest (30, 40, 49), a tank's exemplar or a level 60 epic quest (epicPathQuest)
	markFilterHunt                      // a hunt and gather (huntGatherQuest)
	markFilterWeres                     // a were line's, the werehunters' or the vampires' (wereLineOf)
	markFilterMastery                   // it opens a class mastery of the class's (cmcatalog.require_quests: masteryQuests)
	markFilterGear                      // anything worn or wielded among its rewards for the class, armour too (gearWear)
	markFiltersAll    = markFilterSpells | markFilterArmour | markFilterPlaces | markFilterEpic | markFilterHunt | markFilterWeres | markFilterMastery | markFilterGear
	markFilterLast    = markFilterGear
)

// questMarksOfferFilters is the offer's bit saying this server takes a
// filter in the answer (beside 1, the marks offered).
const questMarksOfferFilters uint32 = 2

// questMarksOfferMore is the offer's bit saying the filter can be the class
// masteries' or the gear's too (Jibrish, 2027-01-01): a client shows those two
// only then, as a server before them answers their bits with every quest.
const questMarksOfferMore uint32 = 4

// laterStartWithin is how many levels above the player's a filter's quest
// that requires no other may start and be marked for later.
const laterStartWithin = 10

// armourWear is the wear slots (itempattern.equipslot) that are armour: the
// six armour slots and the robe (dyeArmorSlots'), and a shield.
var armourWear = map[int]bool{1: true, 2: true, 5: true, 7: true, 10: true, 11: true, 13: true, 19: true}

// gearWear is whether a wear slot (itempattern.equipslot) is one something is
// worn or wielded in: what loot.go's level rule calls equipment.
func gearWear(slot int) bool {
	return slot >= 1 && slot <= 19
}

// masteryQuests is the quests a class mastery needs finished
// (cmcatalog.require_quests, each alternative), by class: of the enabled ranks
// any race of the class is offered, none that one character or a boss's mark
// alone opens.
func masteryQuests(rows []database.CMRankRow) [database.MaxClassID + 1]map[int]bool {
	var out [database.MaxClassID + 1]map[int]bool
	for _, row := range rows {
		if strings.TrimSpace(row.RequireQuests) == "" {
			continue
		}
		r := entity.ParseCMRank(row)
		for class := range out {
			if !r.OfferedToClass(class) {
				continue
			}
			if out[class] == nil {
				out[class] = map[int]bool{}
			}
			for _, id := range r.RequireQuests {
				out[class][id] = true
			}
		}
	}
	return out
}

// reEpicPathSource finds a path's, an exemplar's or an epic's set in a
// quest's source where it has no import key ("EQOA-Data TankExemplar/...",
// "(60/evil-caster/start-dwarf, ...").
var reEpicPathSource = regexp.MustCompile(`(^|[\s(])(60|30,40,49|TankExemplar)/`)

// epicPathQuest is whether a quest is a path quest (EQOA-Data's 30-40-49), a
// tank's exemplar or a level 60 epic quest: by its import key, else its
// source.
func epicPathQuest(qu *database.Quest, key string) bool {
	switch kind, _, _ := strings.Cut(strings.TrimSpace(key), "/"); kind {
	case "60", "30,40,49", "TankExemplar":
		return true
	}
	return reEpicPathSource.MatchString(qu.Source)
}

// wereLineOf is the line a quest is of by its import key ("Weres/ratwere/p1":
// ratwere), else the key its source names: the five were lines, the
// werehunters' and the vampires' (the owner, 2026-12-10, board 1627: a "Weres &
// Vampires" filter; Live petition 5996, who did Debts and Favors not knowing it
// opens the ratwere line). "" for any other.
func wereLineOf(qu *database.Quest, key string) string {
	if strings.TrimSpace(key) == "" {
		key = database.QuestImportKey(qu.Source)
	}
	parts := strings.Split(strings.TrimSpace(key), "/")
	if len(parts) != 3 || parts[0] != "Weres" || parts[1] == "" {
		return ""
	}
	return parts[1]
}

// wereLineWords is what a were line's quest says of its line on the map's card:
// the line's opening quest (one requiring no other) "Starts the ratwere line",
// the rest "Part of the ratwere line".
func wereLineWords(qu *database.Quest, line string) string {
	if line == "" {
		return ""
	}
	if len(qu.Required()) == 0 {
		return "Starts the " + line + " line"
	}
	return "Part of the " + line + " line"
}

// huntGatherQuest is whether a quest is a hunt and gather: EQOA-Data's
// (huntAndGather, the import key) or another giver's set of them ("H&G").
func huntGatherQuest(qu *database.Quest, key string) bool {
	if kind, _, _ := strings.Cut(strings.TrimSpace(key), "/"); kind == "HuntAndGather" {
		return true
	}
	return huntAndGather(qu) || strings.Contains(qu.Source, "H&G")
}

// filterKey is a quest's lead for one filter.
type filterKey struct {
	quest int
	bit   uint8
}

// classFilters is one class's: each quest's filter bits, its own and those of
// the quests it leads to; the quest of each bit it leads to, nearest first
// (for one with the bit from what it leads to alone); and the quests with any
// bit, in id order (what a filtered pass looks through).
type classFilters struct {
	bits  map[int]uint8
	leads map[filterKey]int
	list  []*database.Quest
}

// questFilters is the filters by class (database.MaxClassID), and each
// quest's trips' words ("the Plane of Sky and Rain 1").
type questFilters struct {
	byClass [database.MaxClassID + 1]classFilters
	trips   map[int]string
	// lines is each were line's quest's words of its line (wereLineWords),
	// on its card whatever the filter
	lines map[int]string
}

// of is the class's (none past the classes).
func (f *questFilters) of(class int) *classFilters {
	if f == nil || class < 0 || class > database.MaxClassID {
		return nil
	}
	return &f.byClass[class]
}

// questOwnFilters is a quest's own filter bits for a class.
func questOwnFilters(qu *database.Quest, class int, t *questText, key string, armour, gear func(id int) bool, masteries map[int]bool) uint8 {
	var b uint8
	if t.abilityFor(class) {
		b |= markFilterSpells
	}
	if rewardsItem(qu, class, armour) {
		b |= markFilterArmour
	}
	if rewardsItem(qu, class, gear) {
		b |= markFilterGear
	}
	if masteries[qu.ID] {
		b |= markFilterMastery
	}
	if len(qu.Unlocks) > 0 {
		b |= markFilterPlaces
	}
	if epicPathQuest(qu, key) {
		b |= markFilterEpic
	}
	if huntGatherQuest(qu, key) {
		b |= markFilterHunt
	}
	if wereLineOf(qu, key) != "" {
		b |= markFilterWeres
	}
	return b
}

// rewardsItem is whether a step's rewards for the class, or one of a step's
// choice's options, hold an item is says.
func rewardsItem(qu *database.Quest, class int, is func(id int) bool) bool {
	for i := range qu.Steps {
		for _, it := range qu.Steps[i].RewardFor(class).Items {
			if is(it.PatternID) {
				return true
			}
		}
		for _, o := range qu.Steps[i].Choices.Options {
			if o.Stay {
				continue
			}
			for _, it := range o.Reward.Items {
				if is(it.PatternID) {
					return true
				}
			}
		}
	}
	return false
}

// questFiltersOf makes every class's filters (when the quests are read: never
// per pass). A quest a class may not take (its classes) is none of the
// class's, nor is a draft; the bits go back along every quest a quest
// requires (each alternative), nearest lead first.
func (q *QuestEngine) questFiltersOf(cat *questCatalog, texts map[int]*questText, labels map[int]database.ItemLabel) *questFilters {
	keys := map[int]string{}
	if q.db != nil {
		k, err := q.db.QuestImportKeys()
		if err != nil {
			log.Printf("Quests: the import keys for the map's filters: %v", err)
		}
		if k != nil {
			keys = k
		}
	}
	armour := func(id int) bool {
		l, ok := labels[id]
		return ok && armourWear[l.EquipSlot]
	}
	gear := func(id int) bool {
		l, ok := labels[id]
		return ok && gearWear(l.EquipSlot)
	}
	var masteries [database.MaxClassID + 1]map[int]bool
	if q.db != nil {
		rows, err := q.db.CMCatalog()
		if err != nil {
			log.Printf("Quests: the class masteries for the map's filters: %v", err)
		}
		masteries = masteryQuests(rows)
	}
	out := &questFilters{trips: map[int]string{}, lines: map[int]string{}}
	for _, qu := range cat.all {
		if w := wereLineWords(qu, wereLineOf(qu, keys[qu.ID])); w != "" {
			out.lines[qu.ID] = w
		}
		if len(qu.Unlocks) == 0 {
			continue
		}
		var dests []string
		seen := map[string]bool{}
		for _, u := range qu.Unlocks {
			if d := strings.TrimSpace(u.Dest); d != "" && !seen[strings.ToLower(d)] {
				seen[strings.ToLower(d)] = true
				dests = append(dests, d)
			}
		}
		out.trips[qu.ID] = strings.Join(dests, " and ")
	}
	for class := 0; class <= database.MaxClassID; class++ {
		cf := classFilters{bits: map[int]uint8{}, leads: map[filterKey]int{}}
		open := func(qu *database.Quest) bool {
			return qu != nil && qu.Enabled && (len(qu.Classes) == 0 || containsInt(qu.Classes, class))
		}
		own := map[int]uint8{}
		for _, qu := range cat.all {
			if !open(qu) {
				continue
			}
			if b := questOwnFilters(qu, class, texts[qu.ID], keys[qu.ID], armour, gear, masteries[class]); b != 0 {
				own[qu.ID] = b
				cf.bits[qu.ID] = b
			}
		}
		// back along the requirements, a bit at a time from all its quests at
		// once: what a quest is reached from first is its nearest lead
		for bit := markFilterSpells; bit != 0 && bit <= markFilterLast; bit <<= 1 {
			var front []int
			for _, qu := range cat.all { // id order: the same leads every load
				if own[qu.ID]&bit != 0 {
					front = append(front, qu.ID)
				}
			}
			seen := map[int]bool{}
			for _, id := range front {
				seen[id] = true
			}
			for len(front) > 0 {
				var next []int
				for _, id := range front {
					lead := id
					if l, ok := cf.leads[filterKey{id, bit}]; ok {
						lead = l
					}
					for _, g := range cat.byID[id].Required() {
						for _, r := range g {
							rq := cat.byID[r]
							if seen[r] || !open(rq) {
								continue
							}
							seen[r] = true
							cf.bits[r] |= bit
							cf.leads[filterKey{r, bit}] = lead
							next = append(next, r)
						}
					}
				}
				front = next
			}
		}
		for _, qu := range cat.all {
			if cf.bits[qu.ID] != 0 {
				cf.list = append(cf.list, qu)
			}
		}
		sort.SliceStable(cf.list, func(i, j int) bool { return cf.list[i].ID < cf.list[j].ID })
		out.byClass[class] = cf
	}
	return out
}

// inFilterLocked is whether a quest is one of the filter's for the player
// (every quest without a filter). Must be called with q.mu held.
func (q *QuestEngine) inFilterLocked(p *entity.Player, qu *database.Quest, filter uint8) bool {
	if filter == 0 {
		return true
	}
	cf := q.cat.filters.of(p.Class)
	return cf != nil && cf.bits[qu.ID]&filter != 0
}

// filterWordsLocked is what a quest's card says before its detail: a were
// line's quest its line ("Starts the ratwere line", whatever the filter), then
// what a filter's quest opens or leads to (filterOnlyWordsLocked). Must be
// called with q.mu held.
func (q *QuestEngine) filterWordsLocked(p *entity.Player, qu *database.Quest, filter uint8) string {
	line := ""
	if q.cat.filters != nil {
		line = q.cat.filters.lines[qu.ID]
	}
	return filterDetail(line, q.filterOnlyWordsLocked(p, qu, filter))
}

// filterOnlyWordsLocked is what a filter's quest opens or leads to, for the
// front of its detail ("Opens travel to the Plane of Sky", "Leads to Further
// Training (level 3)"); "" without a filter or words. The filter's lowest bit
// the quest has decides. Must be called with q.mu held.
func (q *QuestEngine) filterOnlyWordsLocked(p *entity.Player, qu *database.Quest, filter uint8) string {
	cf := q.cat.filters.of(p.Class)
	if filter == 0 || cf == nil {
		return ""
	}
	have := cf.bits[qu.ID] & filter
	for bit := markFilterSpells; bit != 0 && bit <= markFilterLast; bit <<= 1 {
		if have&bit == 0 {
			continue
		}
		lead, led := cf.leads[filterKey{qu.ID, bit}]
		switch {
		case !led && bit == markFilterPlaces:
			if t := q.cat.filters.trips[qu.ID]; t != "" {
				return "Opens travel to " + t
			}
		case led && bit == markFilterPlaces:
			if t := q.cat.filters.trips[lead]; t != "" {
				return "Leads to travel to " + t
			}
		case led:
			if lq := q.cat.byID[lead]; lq != nil {
				if lq.MinLevel > 1 {
					return fmt.Sprintf("Leads to %s (level %d)", strings.TrimSpace(lq.Name), lq.MinLevel)
				}
				return "Leads to " + strings.TrimSpace(lq.Name)
			}
		}
		return ""
	}
	return ""
}

// filterDetail is a filter's words before a quest's detail.
func filterDetail(words, detail string) string {
	switch {
	case words == "":
		return detail
	case strings.TrimSpace(detail) == "":
		return words
	}
	return words + ". " + detail
}

// laterRefusedAtLocked is whether a filter's quest the player's level keeps
// from is refused for later by what the take cache watches (takeRefusedAtLocked
// at its lowest level), or by the window for a quest that requires none.
// Must be called with q.mu held.
func (q *QuestEngine) laterRefusedAtLocked(p *entity.Player, c *questChar, qu *database.Quest, markers map[int]string) bool {
	if qu.MinLevel <= p.Level {
		return true // taken now, or not: the unfiltered tests' (takeCands)
	}
	if len(qu.Required()) == 0 && qu.MinLevel > p.Level+laterStartWithin {
		return true
	}
	return q.takeRefusedAtLocked(p, c, qu, markers, qu.MinLevel)
}

// laterCandsLocked is the filter's quests to ask mayTakeAt of for later, at
// their lowest levels, in id order. Must be called with q.mu held.
func (q *QuestEngine) laterCandsLocked(p *entity.Player, c *questChar, filter uint8) []*database.Quest {
	cf := q.cat.filters.of(p.Class)
	if filter == 0 || cf == nil {
		return nil
	}
	markers := q.wereQuestsLocked().markerLine
	var out []*database.Quest
	for _, qu := range cf.list {
		if cf.bits[qu.ID]&filter != 0 && !q.laterRefusedAtLocked(p, c, qu, markers) {
			out = append(out, qu)
		}
	}
	return out
}
