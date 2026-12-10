package handlers

import (
	"fmt"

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
// written before, so a choice may keep more than six (database.MaxForStepOptions): a character is
// asked those for it, and one whose standing is not known every option, a PS2's box of six
// showing the first, the options as they were.
//
// The data says it (database.StepOption): an option's "path" is the path a pick of it is of (the
// level 20, 30 and 40 picks, which stay free: nothing is asked by it), its "for" who is asked it
// (path names, and MixedPaths for one whose picks were of two). tools/path_reward_tags_20261207.py
// writes both on the class path quests. A character's standing is read off its kept picks
// (charquests.picks) at every step it passed whose options name a path. When it is not known (a
// step passed with no pick kept: a character of before picks were kept, one moved from another
// server without them; or no such step passed at all), every option is asked, as before; so is
// every option of a step none of whose options says "for" (the data as it was), and every option
// when none but a stay is for the character (a step its data leaves no option for it).

// shownOptionsLocked is which of a step's options c is asked, by index; nil when every one is (no
// option says "for", c's standing is not known, or none but a stay is for it). Must be called with
// q.mu held.
func (q *QuestEngine) shownOptionsLocked(c *questChar, st *database.QuestStep) []bool {
	if st == nil {
		return nil
	}
	opts := st.Choices.Options
	asks := false
	for i := range opts {
		asks = asks || len(opts[i].For) > 0
	}
	if !asks {
		return nil
	}
	standing, ok := q.pathStandingLocked(c)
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

// pathStandingLocked is c's path standing (the file's doc): the paths of its kept picks at every
// step it passed whose options name a path; false when one of those steps kept no pick, or none
// was passed. Must be called with q.mu held.
func (q *QuestEngine) pathStandingLocked(c *questChar) (database.PathStanding, bool) {
	return q.pathStandingWithPickLocked(c, 0, 0, 0)
}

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
	before, knownBefore := q.pathStandingLocked(c)
	after, knownAfter := q.pathStandingWithPickLocked(c, pick.pq.quest.ID, pick.step, option)
	if !knownAfter || knownBefore && before == after {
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
			if k, ok := picks[st.Step]; ok && k >= 0 && k < len(opts) {
				if (!knownBefore || opts[k].OfferedTo(before)) && !opts[k].OfferedTo(after) {
					return fmt.Sprintf("Change your level %d reward to an option your new path can keep first.", tier)
				}
				continue
			}
			for _, o := range opts {
				if !o.Stay && (!knownBefore || o.OfferedTo(before)) && !o.OfferedTo(after) {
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
