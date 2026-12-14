package handlers

import (
	"strings"

	"github.com/eqoa/server/internal/database"
)

// Only awards count. A scroll required for a hand-in is not itself a
// reward, and a spell taught directly has no transferable item.
func questAwardItems(all []*database.Quest) map[int]bool {
	ids := map[int]bool{}
	add := func(items []database.ItemCount) {
		for _, it := range items {
			ids[it.PatternID] = true
		}
	}
	events := func(events []database.QuestEvent) {
		for _, e := range events {
			if e.Do == database.EventGive {
				add(database.ParseItemCounts(e.Items))
			}
		}
	}
	for _, qu := range all {
		events(qu.Events)
		for i := range qu.Steps {
			st := &qu.Steps[i]
			add(st.RewardItems)
			for _, reward := range st.ByClass {
				add(reward.Items)
			}
			for _, option := range st.Choices.Options {
				add(option.Reward.Items)
			}
			events(st.Events)
		}
	}
	return ids
}

// Recipes, letters and other quest objects reuse the scroll art. Resolve
// the name as the scribe does, including class tags and bard variants.
func (q *QuestEngine) publishPersonalSpells(all []*database.Quest) error {
	store := database.NewSpellbookStore(q.db)
	records, err := store.ScrollRecords(scrollIcon)
	if err != nil {
		return err
	}
	names, err := store.SpellNames()
	if err != nil {
		return err
	}
	spells := newSpellIndex(names)
	awards := questAwardItems(all)
	var ids []int
	for id, rec := range records {
		if rec.Trade == 0 && !awards[id] {
			continue
		}
		// Some older scrolls explicitly describe a spell but have no
		// matching spell record (e.g. "Pillar of Deads"). Keep those
		// personal without changing what the scribe can teach.
		desc := strings.ToLower(strings.TrimSpace(rec.Description))
		_, ok := spells.scrollSpell(rec.Name, rec.LevelReq, nil)
		if ok || strings.HasPrefix(desc, "this allows you to scribe ") || strings.HasPrefix(desc, "a scroll of ") {
			ids = append(ids, id)
		}
	}
	q.db.SetPersonalSpells(ids)
	return nil
}
