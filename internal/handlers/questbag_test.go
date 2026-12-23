package handlers

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// The owner, 2026-12-23: a player's own copy of a loot step's item held its corpse, and the
// creature down, until that player came to it. It goes into the pack at the kill and counts
// at once; only a copy that cannot go there lies on the corpse, where it holds it no longer
// than a drop ahead does.
func TestAPlayersOwnQuestCopyGoesIntoThePack(t *testing.T) {
	f := newQuestFixture(t)
	blood := f.pattern("blood of the desert madman", 1)
	drops := lootQuest(f, blood, 0.1, 0.1, 0.1)
	if _, err := f.qe.SetCharacterQuest(f.sid, 60, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	h := &NPCWindowHandler{inv: f.inv}
	f.qe.bag = h.BagQuestDrop
	var onCorpse []uint32
	f.qe.dropFor = func(_ entity.EntityID, _ time.Time, sid uint32, _ database.CharInventoryEntry) {
		onCorpse = append(onCorpse, sid)
	}

	f.killFor("Orc Pawn", 991)
	if n := f.held(blood); n != 1 || len(onCorpse) != 0 || len(*drops) != 0 {
		t.Fatalf("one kill: %d held, on the corpse %v, shared %v; want one in the pack and nothing on the corpse", n, onCorpse, *drops)
	}
	f.killFor("Orc Pawn", 992)
	if n := f.held(blood); n != 2 || len(onCorpse) != 0 {
		t.Fatalf("two kills: %d held, on the corpse %v", n, onCorpse)
	}
	if step, _ := f.progress(60); step != 2 {
		t.Fatalf("two in the pack, the quest is at step %d, want 2", step)
	}
}

// A player who is away gets nothing into the pack (no corpse opens for it either,
// entity/attend.go): its copy lies on the corpse, uncounted.
func TestAnAwayPlayersQuestCopyStaysOnTheCorpse(t *testing.T) {
	f := newQuestFixture(t)
	blood := f.pattern("blood of the desert madman", 1)
	lootQuest(f, blood, 0.1)
	if _, err := f.qe.SetCharacterQuest(f.sid, 60, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	h := &NPCWindowHandler{inv: f.inv}
	h.afkLoot = func(*entity.Player, entity.EntityID, time.Time, time.Time) (string, bool) { return "", true }
	f.qe.bag = h.BagQuestDrop
	var onCorpse []uint32
	f.qe.dropFor = func(_ entity.EntityID, _ time.Time, sid uint32, _ database.CharInventoryEntry) {
		onCorpse = append(onCorpse, sid)
	}
	f.killFor("Orc Pawn", 993)
	if n := f.held(blood); n != 0 || len(onCorpse) != 1 || onCorpse[0] != f.sid {
		t.Fatalf("away: %d held, on the corpse %v; want none held and the copy on the corpse", n, onCorpse)
	}
}
