package handlers

import (
	"fmt"
	"iter"
	"regexp"
	"strconv"

	"github.com/eqoa/server/internal/database"
)

var reHomelandL20Key = regexp.MustCompile(`^homelands/[^/]+/L20/([a-z]+)$`)

// City, homeland and alignment variants pay the same class's reward for a tier.
// A tier can be claimed once, independently of the path chosen at other tiers.
type pathRewardSlot struct {
	tier  int
	class string
}

func pathRewardSlotOf(qu *database.Quest) pathRewardSlot {
	key := importKey(qu.Source)
	if m := reL20Key.FindStringSubmatch(key); m != nil && pathClasses[m[1]] {
		return pathRewardSlot{20, m[1]}
	}
	if m := reHomelandL20Key.FindStringSubmatch(key); m != nil && pathClasses[m[1]] {
		return pathRewardSlot{20, m[1]}
	}
	if m := rePathKey.FindStringSubmatch(key); m != nil && pathClasses[m[3]] {
		tier, _ := strconv.Atoi(m[2])
		return pathRewardSlot{tier, m[3]}
	}
	if m := reEpic60Key.FindStringSubmatch(key); m != nil && pathClasses[m[1]] {
		return pathRewardSlot{60, m[1]}
	}
	return pathRewardSlot{}
}

// The first choice or spell reward establishes the claim even if the quest
// continues to a separate weapon choice. A legacy completion also counts.
func pathRewardPassed(qu *database.Quest, row database.CharQuest) bool {
	if row.Done > 0 {
		return true
	}
	for i := range qu.Steps {
		st := &qu.Steps[i]
		if st.Step >= row.Step {
			break
		}
		if len(st.Choices.Options) > 0 || len(st.Spells) > 0 {
			return true
		}
	}
	return false
}

// pathQuestRowsLocked includes a paid reward whose journal entry was dropped.
// The row in resume is the same entitlement when the quest is picked up again.
func (q *QuestEngine) pathQuestRowsLocked(c *questChar) iter.Seq2[int, database.CharQuest] {
	return func(yield func(int, database.CharQuest) bool) {
		for id, row := range c.quests {
			if row != nil && !yield(id, *row) {
				return
			}
		}
		for id, resume := range c.resume {
			if c.quests[id] != nil || q.cat.pathRewardSlots[id].tier == 0 {
				continue
			}
			row := database.CharQuest{ServerID: c.serverID, QuestID: id, Step: resume.Step, Picks: resume.Picks}
			if pathRewardPassed(q.cat.byID[id], row) && !yield(id, row) {
				return
			}
		}
	}
}

// A homeland marks matching mainland quests complete to unlock their
// successors. Those pickless mirror rows have no reward of their own.
func (q *QuestEngine) pathMirrorLocked(c *questChar, qu *database.Quest, row database.CharQuest) bool {
	slot := q.cat.pathRewardSlots[qu.ID]
	if slot.tier != 20 || row.Done == 0 || row.Picks != "" || database.ClassQuestLevel(qu.Source) != 20 {
		return false
	}
	for id, other := range c.quests {
		if other != nil && other.Done > 0 && q.cat.pathRewardSlots[id] == slot && classQuestLevel(q.cat.byID[id]) == 20 {
			return true
		}
	}
	return false
}

// An active alternate suppresses a new offer. At a hand-in only a reward
// already earned elsewhere blocks completion, so old parallel journal entries
// can still finish one route.
func (q *QuestEngine) pathRewardRefusalLocked(c *questChar, qu *database.Quest, starting bool) string {
	slot := q.cat.pathRewardSlots[qu.ID]
	if slot.tier == 0 {
		return ""
	}
	if own, ok := c.resume[qu.ID]; ok && pathRewardPassed(qu, database.CharQuest{Step: own.Step, Picks: own.Picks}) {
		starting = false // let an already-paid route resume past an unpaid journal entry
	}
	for id, row := range q.pathQuestRowsLocked(c) {
		if id != qu.ID && q.cat.pathRewardSlots[id] == slot &&
			!q.pathMirrorLocked(c, q.cat.byID[id], row) &&
			(pathRewardPassed(q.cat.byID[id], row) || starting && row.Active()) {
			return fmt.Sprintf("You can only earn one level %d path reward. Another route is already underway or claimed.", slot.tier)
		}
	}
	return ""
}
