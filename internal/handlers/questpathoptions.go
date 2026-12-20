package handlers

import (
	"fmt"
	"log"
	"slices"

	"github.com/eqoa/server/internal/database"
)

// questpathoptions.go — the level 49 and 60 path rewards ask what the character's path picks
// earned (jibrish, 2026-12-07: the path reward quests offered every player both paths' choices;
// "It should offer own path or a broken version of the other path if applicable", then: "if a path
// spell does the same thing but with lower values, only at 49 and [60]. So if a player picked path
// 1 at level 20 and level 30, then path 2 at 40 - those would all be the normal spells. However,
// since they were mixed, it would offer a weakened version of both paths at 49 and 60.").
//
// The live game's rule (Prima's guide, 2003: every class's "Level 49 Specialized" and "Level 49
// Non-Specialized" pair of each path; an Allakhazam player, 2005: "if you switch paths neither
// spell will be specialized"): a character whose level 20, 30 and 40 picks were all of one path
// took that path's specialized level 49 ability, one who mixed them the non-specialized ability
// of each path. The non-specialized are the "weaker version": abilities of their own, of the same
// kind and lower values (Boundless Mind's 540 power to Infinite Mind's 640). Ours, by jibrish's
// word: one of a single path may take instead the other path's weaker one. Level 60 as the era had
// it (jibrish, 2026-12-07: "follow era"; TeamJosh's epic guide, 2007; SOE's updates of 2005): a
// path's two epic abilities to its specialists, the 49 specialized of each path to the "Broken"
// path, a third to everyone. The tool adds the era's abilities a reward lacked, after the options
// written before, so the catalog can keep more than six (database.MaxForStepOptions)
// while the player sees only eligible options in the client menu.
//
// The data says it (database.StepOption): an option's "path" is the path a pick of it is of (the
// level 20, 30 and 40 picks, which stay free: nothing is asked by it), its "for" who is asked it
// (path names, and MixedPaths for one whose picks were of two). tools/path_reward_tags_20261207.py
// writes both on the class path quests. A character's standing is read off its kept picks
// (charquests.picks). Class path rewards prove specialization with all three
// matching choices. Other tagged menus can operate on the picks they have.

// shownOptionsLocked is which options c is offered, by index. Class path ability
// rewards require tagged, single-spell choices. Unknown standing qualifies for
// the non-specialist choices. Other tagged menus keep their existing behavior.
func (q *QuestEngine) shownOptionsLocked(c *questChar, st *database.QuestStep) []bool {
	return q.shownOptionsWithPickLocked(c, st, 0, 0, 0)
}

func (q *QuestEngine) shownOptionsWithPickLocked(c *questChar, st *database.QuestStep, quest, step, option int) []bool {
	if st == nil {
		return nil
	}
	opts := st.Choices.Options
	slot := q.cat.pathRewardSlots[st.Quest]
	strict := slot.tier >= 49 && slices.ContainsFunc(opts, func(o database.StepOption) bool {
		return len(o.Reward.Spells) > 0
	})
	if strict {
		standing := q.rewardPathStandingLocked(c, slot.class, quest, step, option)
		shown := make([]bool, len(opts))
		for i, o := range opts {
			shared := slot.tier == 60 && slices.ContainsFunc(o.For, func(name string) bool {
				return database.PathKey(name) == "all"
			})
			shown[i] = !o.Stay && len(o.Reward.Spells) == 1 && len(o.For) > 0 && (shared || o.OfferedTo(standing))
		}
		return shown
	}
	asks := false
	for i := range opts {
		asks = asks || len(opts[i].For) > 0
	}
	if !asks {
		return nil
	}
	standing, ok := q.pathStandingWithPickLocked(c, quest, step, option)
	if !ok {
		return nil
	}
	shown := make([]bool, len(opts))
	pickable := false
	for i := range opts {
		shown[i] = opts[i].OfferedTo(standing)
		pickable = pickable || shown[i] && !opts[i].Stay
	}
	if !pickable {
		return nil
	}
	return shown
}

// Prove specialization with a recorded choice of the same line at each of
// 20, 30 and 40. Mirror completions and contradictory legacy claims do not
// count as proof. A missing pick receives the non-specialist menu.
//
// A tier with no path quest of it at all (none done, none mirrored) is read
// off the book instead (bookPathLinesLocked): the path the Spell Archivist
// wrote there, which is one line (jib board #2463, the owner 2026-12-20,
// Heirloom petition 5019: a druid whose path came from the Archivist read as
// mixed and was written Emblaze, not Calefaction, at 49). A book holding two
// lines' spells of a tier is mixed there.
func (q *QuestEngine) rewardPathStandingLocked(c *questChar, class string, quest, step, option int) database.PathStanding {
	var names [3]string
	var uncertain, rowSeen [3]bool
	if c != nil {
		for id, row := range q.pathQuestRowsLocked(c) {
			slot := q.cat.pathRewardSlots[id]
			if slot.class != class || slot.tier < 20 || slot.tier > 40 {
				continue
			}
			rowSeen[(slot.tier-20)/10] = true
			qu := q.cat.byID[id]
			if q.pathMirrorLocked(c, qu, row) {
				continue
			}
			tier := (slot.tier - 20) / 10
			picks := database.ParsePicks(row.Picks)
			if id == quest {
				picks[step] = option
			}
			for i := range qu.Steps {
				st := &qu.Steps[i]
				if !pathStep(st) || !passed(row, st.Step) {
					continue
				}
				k, ok := picks[st.Step]
				if !ok || k < 0 || k >= len(st.Choices.Options) {
					uncertain[tier] = true
					continue
				}
				name := database.PathKey(st.Choices.Options[k].Path)
				if name == "" || names[tier] != "" && names[tier] != name {
					uncertain[tier] = true
					continue
				}
				names[tier] = name
			}
		}
	}
	if c != nil && (!rowSeen[0] || !rowSeen[1] || !rowSeen[2]) {
		book, bookMixed := q.bookPathLinesLocked(c, class)
		for t := range names {
			if !rowSeen[t] {
				names[t], uncertain[t] = book[t], bookMixed[t]
			}
		}
	}
	if !uncertain[0] && !uncertain[1] && !uncertain[2] && names[0] != "" && names[0] == names[1] && names[1] == names[2] {
		return database.PathStanding{Path: names[0]}
	}
	return database.PathStanding{Mixed: true}
}

// bookPathLinesLocked is the path line the character's book holds at each of
// 20, 30 and 40 (rewardPathStandingLocked's tiers with no path quest): the
// Path of each of the class's path quests' options of the tier whose spell,
// or whose scroll's name (a level 20 pick), the book holds by ability name
// (pathAbilityKey: an Ascended record is its base's); two lines at a tier
// are mixed there, none is "". While the Spell Archivist plans a path
// (pathBookChoicesAs: q.assumeLine) every tier is that path's, the book as
// it will be once he writes it. Must be called with q.mu held.
func (q *QuestEngine) bookPathLinesLocked(c *questChar, class string) (names [3]string, mixed [3]bool) {
	if q.assumeLine != "" {
		return [3]string{q.assumeLine, q.assumeLine, q.assumeLine}, mixed
	}
	if q.spells == nil || c == nil {
		return names, mixed
	}
	book, err := q.spells.GetCharacterSpells(c.serverID)
	if err != nil {
		log.Printf("Quests: character %d's book for its path: %v", c.serverID, err)
		return names, mixed
	}
	held := map[string]bool{}
	for _, e := range book {
		held[pathAbilityKey(e.Pattern.SpellName)] = true
	}
	spellName := map[int]string{}
	nameOf := func(id int) string {
		if name, ok := spellName[id]; ok {
			return name
		}
		name := ""
		if pat, err := q.spells.SpellPattern(id); err == nil && pat != nil {
			name = pathAbilityKey(pat.SpellName)
		}
		spellName[id] = name
		return name
	}
	for id, slot := range q.cat.pathRewardSlots {
		if slot.class != class || slot.tier < 20 || slot.tier > 40 {
			continue
		}
		qu := q.cat.byID[id]
		if qu == nil || !qu.Enabled {
			continue
		}
		t := (slot.tier - 20) / 10
		for i := range qu.Steps {
			for _, o := range qu.Steps[i].Choices.Options {
				path := database.PathKey(o.Path)
				if o.Stay || path == "" {
					continue
				}
				holds := false
				for _, sid := range o.Reward.Spells {
					holds = holds || held[nameOf(sid)]
				}
				if q.items != nil {
					for _, it := range o.Reward.Items {
						if pat, err := q.items.GetItemPattern(it.PatternID); err == nil && pat != nil && isScroll(pat) {
							holds = holds || held[pathAbilityKey(pat.ItemName)]
						}
					}
				}
				switch {
				case !holds:
				case names[t] == "":
					names[t] = path
				case names[t] != path:
					mixed[t] = true
				}
			}
		}
	}
	return names, mixed
}

// pathStandingWithPickLocked reads the picks for other tagged menus, where
// a missing pick leaves standing unknown. Must be called with q.mu held.
func (q *QuestEngine) pathStandingWithPickLocked(c *questChar, questID, step, option int) (database.PathStanding, bool) {
	if c == nil {
		return database.PathStanding{}, false
	}
	paths := map[string]string{} // key -> the name as written first
	for id, cq := range q.pathQuestRowsLocked(c) {
		qu := q.cat.byID[id]
		if qu == nil || q.pathMirrorLocked(c, qu, cq) {
			continue
		}
		picks := database.ParsePicks(cq.Picks)
		if id == questID {
			picks[step] = option
		}
		for i := range qu.Steps {
			st := &qu.Steps[i]
			if !pathStep(st) || !passed(cq, st.Step) {
				continue
			}
			k, ok := picks[st.Step]
			if !ok || k < 0 || k >= len(st.Choices.Options) {
				return database.PathStanding{}, false // passed before picks were kept: not known
			}
			if p := st.Choices.Options[k].Path; p != "" {
				if _, seen := paths[database.PathKey(p)]; !seen {
					paths[database.PathKey(p)] = p
				}
			}
		}
	}
	switch len(paths) {
	case 0:
		return database.PathStanding{}, false
	case 1:
		for _, p := range paths {
			return database.PathStanding{Path: p}, true
		}
	}
	return database.PathStanding{Mixed: true}, true
}

// A lower-tier respec cannot leave an upper-tier choice the new path would
// have refused. The player can change that reward before changing this pick.
func (q *QuestEngine) pathChangeRefusal(serverID uint32, pick pathPick, option int) string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.pathChangeRefusalLocked(q.charLocked(serverID), pick, option)
}

func (q *QuestEngine) pathChangeRefusalLocked(c *questChar, pick pathPick, option int) string {
	if !pathStep(pick.pq.quest.Step(pick.step)) {
		return ""
	}
	for id, row := range q.pathQuestRowsLocked(c) {
		tier := q.cat.pathRewardSlots[id].tier
		if tier < 49 {
			continue
		}
		qu := q.cat.byID[id]
		picks := database.ParsePicks(row.Picks)
		for i := range qu.Steps {
			st := &qu.Steps[i]
			if !passed(row, st.Step) {
				continue
			}
			opts := st.Choices.Options
			before := q.shownOptionsLocked(c, st)
			after := q.shownOptionsWithPickLocked(c, st, pick.pq.quest.ID, pick.step, option)
			if after == nil {
				continue
			}
			if k, ok := picks[st.Step]; ok && k >= 0 && k < len(opts) {
				if (before == nil || before[k]) && !after[k] {
					return fmt.Sprintf("Change your level %d reward to an option your new path can keep first.", tier)
				}
				continue
			}
			for k, o := range opts {
				if !o.Stay && (before == nil || before[k]) && !after[k] {
					return fmt.Sprintf("Ask a GM to review your saved level %d reward choice before changing paths.", tier)
				}
			}
		}
	}
	return ""
}

// pathStep is whether a step's options name the paths they are of (a path quest's pick).
func pathStep(st *database.QuestStep) bool {
	if st == nil {
		return false
	}
	for i := range st.Choices.Options {
		if st.Choices.Options[i].Path != "" {
			return true
		}
	}
	return false
}

// offeredOptions is which options of a quest's step the character is asked (shownOptionsLocked),
// nil for every one: a rehabilitator's change of a pick offers no other (rehab.go).
func (q *QuestEngine) offeredOptions(serverID uint32, questID, step int) []bool {
	if q == nil {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	qu := q.cat.byID[questID]
	if qu == nil {
		return nil
	}
	return q.shownOptionsLocked(q.charLocked(serverID), qu.Step(step))
}
