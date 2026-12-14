package handlers

import (
	"fmt"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

func TestQuestScrollAwardSources(t *testing.T) {
	quest := &database.Quest{
		Events: []database.QuestEvent{{Do: database.EventGive, Items: "1*2, 2"}},
		Steps: []database.QuestStep{{
			Items:       database.ParseItemCounts("7"), // a required item
			RewardItems: database.ParseItemCounts("3"),
			ByClass:     map[int]database.ClassReward{4: {Items: database.ParseItemCounts("4")}},
			Choices: database.StepChoices{Options: []database.StepOption{
				{Reward: database.ClassReward{Items: database.ParseItemCounts("5")}},
			}},
			Events: []database.QuestEvent{{Do: database.EventGive, Items: "6"}, {Do: "bind", Items: "8"}},
		}},
	}
	ids := questAwardItems([]*database.Quest{quest})
	for id := 1; id <= 8; id++ {
		if ids[id] != (id <= 6) {
			t.Fatalf("award set %v, unexpected result for item %d", ids, id)
		}
	}
}

func TestQuestScrollReload(t *testing.T) {
	f := newAcctFixture(t, true, 0)
	id := f.scroll("Arcanic Assault", 0, 1)
	f.spell("Arcanic Assault")
	recipe := f.scroll("Glass Trinket Recipe", 0, 1)
	q := f.loadScrollQuest(recipe)
	stored := f.own("Ash", id, 1, 1, database.LocBank)[0]
	pack := f.own("Ash", id, 1, 1, database.LocPack)[0]
	a, b := f.login("Ash", 40), f.login("Birch", 40)
	key := f.keyOf("Birch", true, stored)
	h := NewTradeHandler(f.mgr, f.h)
	h.SetGameWorld(&entity.World{})
	me := &tradeSide{sess: a, player: f.players[a], asker: true}
	you := &tradeSide{sess: b, player: f.players[b]}
	tr := &trade{a: me, b: you, open: true}
	h.offerLocked(tr, me, you, f.keyOf("Ash", false, pack), 1)
	if len(me.offers) != 1 {
		t.Fatal("ordinary spell was not offered")
	}
	if _, err := f.db.Exec("UPDATE queststeps SET rewarditems=? WHERE questid=42", fmt.Sprint(id)); err != nil {
		t.Fatal(err)
	}
	if err := q.Reload(); err != nil {
		t.Fatal(err)
	}
	// Both clients have pre-reload lists. Neither the stale bank key nor
	// an offer made while the item was tradeable can move the scroll.
	f.bankItem("Birch", true, key, 1)
	h.completeLocked(tr)
	for item, want := range map[int]int{stored: database.LocBank, pack: database.LocPack} {
		if sid, loc := f.rowAt(item); sid != f.sid["Ash"] || loc != want {
			t.Fatalf("stale request moved %d to %d/%d", item, sid, loc)
		}
	}
	me.offers = nil
	h.offerLocked(tr, me, you, f.keyOf("Ash", false, pack), 1)
	if len(me.offers) != 0 {
		t.Fatal("newly bound scroll was offered")
	}
	if p, err := q.items.GetItemPattern(recipe); err != nil || p.Trade != 0 {
		t.Fatalf("a recipe was bound as a spell: %v", err)
	}
	if _, err := f.db.Exec("INSERT INTO loottables (tablename,patternid) VALUES ('zp spells',?)", id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("INSERT INTO npcloot (npc_name,tablename) VALUES ('guardian','zp spells')"); err != nil {
		t.Fatal(err)
	}
	rolls, err := f.inv.NPCLootRolls("guardian", 60)
	if err != nil || len(rolls) != 1 || len(rolls[0].Choices) != 1 || rolls[0].Choices[0].Item.Pattern.Trade != 1 {
		t.Fatalf("matching drop is not NO TRADE: %+v, %v", rolls, err)
	}
}
