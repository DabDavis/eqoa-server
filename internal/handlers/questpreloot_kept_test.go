package handlers

import (
	"testing"

	"github.com/eqoa/server/internal/database"
)

// Heirloom 4559, Captain Scilond's Scouts: five swords looted at step 2 are step 3's hand-in;
// at step 3, not yet given, they are kept for it, not held ahead of step 5's swords. Once step
// 3 is done (the character at step 4) they are given, and a sword held then counts ahead.
func TestKeptForEarlierCountsOnlyDoneHandIns(t *testing.T) {
	const sword = 701435
	qu := &database.Quest{Steps: []database.QuestStep{
		{Step: 1, Kind: database.StepReach},
		{Step: 2, Kind: database.StepLoot, Count: 5, Items: []database.ItemCount{{PatternID: sword, Count: 5}}},
		{Step: 3, Kind: database.StepGive, Count: 1, Items: []database.ItemCount{{PatternID: sword, Count: 5}}},
		{Step: 4, Kind: database.StepTalk},
		{Step: 5, Kind: database.StepLoot, Count: 5, Items: []database.ItemCount{{PatternID: sword, Count: 5}}},
	}}
	later := &qu.Steps[4]
	if got := keptForEarlier(qu, later, sword, 3); got != 5 {
		t.Errorf("at step 3, the hand-in to do: kept %d, want 5", got)
	}
	if got := keptForEarlier(qu, later, sword, 4); got != 0 {
		t.Errorf("at step 4, the hand-in done: kept %d, want 0", got)
	}
	if got := keptForEarlier(qu, later, sword, 5); got != 0 {
		t.Errorf("at step 5 itself: kept %d, want 0", got)
	}
}
