package handlers

import (
	"fmt"
	"slices"

	"github.com/eqoa/server/internal/content"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// The quests at the content packs' gate (package content). A quest is closed
// when a locked pack names it, or when something it is sure to give the player
// (a reward for its class, an event's item, every option of a choice) is locked:
// it is then not offered, marked or shown in the helper (mayTakeAtLocked), so no
// one hands anything in for a reward that cannot be given. One already under way
// when a pack is locked waits: its NPC says so and takes nothing (atNPCLocked), a
// step done away from an NPC keeps its count and is done once the pack opens, as
// one waiting for room in the pack is (waitsForRoomLocked, questroom.go).

// questLockedLine is what is said of a quest under way that waits for its pack.
const questLockedLine = "%q cannot go on yet: its next part is not open on this server (%s). Nothing you hold is taken."

// contentKey is what contentMemo is kept by.
type contentKey struct{ quest, class int }

// contentMemo is what the packs' locks say of each quest for a class, kept while
// content.Gen stands (the engine's lock held).
type contentMemo struct {
	gen uint64
	of  map[contentKey]string
}

// ContentChanged has the quests' offers and marks read again after a change of
// the packs.
func (q *QuestEngine) ContentChanged() {
	if q != nil {
		q.nudge() // takeCands go by content.Gen themselves (questtakecache.go)
	}
}

// contentRefusalLocked is "" when no locked pack closes the quest to the player,
// else why. Must be called with q.mu held.
func (q *QuestEngine) contentRefusalLocked(p *entity.Player, qu *database.Quest) string {
	if content.Now() == nil || p == nil || content.Bypassed(p.CharServerID) {
		return ""
	}
	if g := content.Gen(); q.content.of == nil || q.content.gen != g {
		q.content = contentMemo{gen: g, of: map[contentKey]string{}}
	}
	k := contentKey{qu.ID, p.Class}
	why, ok := q.content.of[k]
	if !ok {
		if title := questContentLock(p, qu); title != "" {
			why = "its content is locked (" + title + ")"
		}
		q.content.of[k] = why
	}
	return why
}

// questContentLock is the title of a locked pack that closes the quest to the
// player's class, "" for none.
func questContentLock(p *entity.Player, qu *database.Quest) string {
	if title, on := content.Locked(content.Quest, int64(qu.ID)); on {
		return title
	}
	if st := qu.First(); st != nil {
		if title := gainsLocked(startGains(qu, st)); title != "" {
			return title
		}
	}
	for i := range qu.Steps {
		if title := stepContentLock(p, qu, &qu.Steps[i], nil); title != "" {
			return title
		}
		if title := optionsLocked(&qu.Steps[i]); title != "" {
			return title
		}
	}
	return ""
}

// stepContentLock is the title of a locked pack that holds something doing the
// step gives the player (extra: the option picked), "" for none.
func stepContentLock(p *entity.Player, qu *database.Quest, st *database.QuestStep, extra *database.ClassReward) string {
	if content.Now() == nil {
		return ""
	}
	if title := gainsLocked(stepGains(p, qu, st, extra)); title != "" {
		return title
	}
	rw := st.RewardFor(p.Class)
	if extra != nil {
		rw = rw.Plus(*extra)
	}
	return spellsLocked(rw.Spells)
}

func gainsLocked(items []database.ItemCount) string {
	for _, it := range items {
		if title, on := content.Locked(content.Item, int64(it.PatternID)); on {
			return title
		}
	}
	return ""
}

func spellsLocked(ids []int) string {
	for _, id := range ids {
		if title, on := content.Locked(content.Spell, int64(id)); on {
			return title
		}
	}
	return ""
}

// optionLocked is the title of a locked pack that holds an option's reward.
func optionLocked(o *database.StepOption) string {
	if title := gainsLocked(o.Reward.Items); title != "" {
		return title
	}
	return spellsLocked(o.Reward.Spells)
}

// optionsLocked is the title of a pack that locks every option of a step's
// choice that would do the step, "" when one is open or there is no choice.
func optionsLocked(st *database.QuestStep) string {
	last := ""
	for i := range st.Choices.Options {
		o := &st.Choices.Options[i]
		if o.Stay || o.Back > 0 {
			continue
		}
		title := optionLocked(o)
		if title == "" {
			return ""
		}
		last = title
	}
	return last
}

// openOptions is which options of a step's choice a player is shown (shown: as
// shownOptionsLocked has it, nil all), without those whose reward is locked.
func openOptions(char uint32, st *database.QuestStep, shown []bool) []bool {
	if st == nil || content.Now() == nil || content.Bypassed(char) {
		return shown
	}
	var out []bool // shown itself until one is locked: it is the caller's
	for i := range st.Choices.Options {
		if optionLocked(&st.Choices.Options[i]) == "" {
			continue
		}
		if out == nil {
			if out = slices.Clone(shown); out == nil {
				out = slices.Repeat([]bool{true}, len(st.Choices.Options))
			}
		}
		out[i] = false
	}
	if out == nil {
		return shown
	}
	return out
}

// stepWaitsLine is what a player is told when a step of a quest under way cannot
// be done for a locked pack: the quest's own, or something the step gives. ""
// when it can.
func (q *QuestEngine) stepWaitsLine(p *entity.Player, qu *database.Quest, st *database.QuestStep, extra *database.ClassReward) string {
	if content.Now() == nil || p == nil || content.Bypassed(p.CharServerID) {
		return ""
	}
	title, on := content.Locked(content.Quest, int64(qu.ID))
	if !on {
		title = stepContentLock(p, qu, st, extra)
	}
	if title == "" {
		return ""
	}
	return fmt.Sprintf(questLockedLine, qu.Name, title)
}
