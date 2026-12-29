package handlers

import (
	"bytes"
	"slices"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
)

// A vampires' trainer insults a player who is no vampire, whatever the row's
// mood or race, never the same line twice running, and offers it no quest; a
// vampire gets the quest and no insult. The controls: an NPC without such
// rows, and a trainer whose rows are gone, treat a mortal as any other.
func TestVampireTrainersSnubMortals(t *testing.T) {
	f := newQuestFixture(t)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, offer) VALUES (96, 'Lessons', 1, 'Creed', 'I can teach you.')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (96, 1, 'talk', 'Creed', 'Speak to Creed.')`)
	f.qe.Reload()
	creed := f.tw.add(1, &entity.NPC{ServerID: 122747, Name: "Creed", NPCType: 128, SpawnX: 25403.5, SpawnY: 54.1, SpawnZ: 15725.5})
	other := f.tw.add(2, &entity.NPC{ServerID: 122748, Name: "Weaver", NPCType: 128, SpawnX: 25404, SpawnY: 54.1, SpawnZ: 15726})
	row := func(id int, line string) database.NPCDialogLine {
		return database.NPCDialogLine{ID: id, Name: "Creed", Use: database.DialogUseMortal, Mood: entity.MoodHostile, Line: line,
			Weight: 1, Race: 4, SpeakerRace: -1, Class: -1, NotRace: -1}
	}
	rows := []database.NPCDialogLine{row(1, "Filthy daywalker."), row(2, "Begone, %p.")}
	f.tw.h.SetDialogLines(func() ([]database.NPCDialogLine, error) { return rows, nil })
	a, b := "box:Creed: Filthy daywalker.", "box:Creed: Begone, "+f.tw.p.Name+"."
	talk := func(n uint32) []string {
		f.tw.s.Queue().GetPending()
		f.tw.talk(n)
		return questMsgs(f.tw.s)
	}
	insult := func(m []string) bool { return slices.Contains(m, a) || slices.Contains(m, b) }

	prev := ""
	for i := 0; i < 6; i++ {
		m := talk(creed)
		if len(m) != 1 || !insult(m) || m[0] == prev {
			t.Fatalf("talk %d: a mortal was sent %q after %q, want the other insult alone", i, m, prev)
		}
		prev = m[0]
	}
	if m := talk(other); insult(m) {
		t.Errorf("an NPC with no such row said %q", m)
	}

	f.tw.p.Vampire = true
	if m := talk(creed); insult(m) || !slices.Contains(m, "box:Creed: I can teach you.") {
		t.Errorf("a vampire was sent %q, want the quest", m)
	}

	f.tw.p.Vampire = false
	rows = nil
	if m := talk(creed); insult(m) || !slices.Contains(m, "box:You finished a quest!") {
		t.Errorf("the control, no rows: sent %q, want the quest's step done", m)
	}
}

// The vampires' grocer sells a vampire no meal and no drink, in its own words
// and at no cost, and anything else as before. The controls: a mortal buys the
// meal and the drink, and so does a vampire of a grocer without the row.
func TestTheGrocerSellsVampiresNoFood(t *testing.T) {
	f := newBackFixture(t)
	food := func(name, desc string) int {
		id := f.pattern(name, 20, 20, 1, -1)
		if _, err := f.db.Exec(`UPDATE itempattern SET itemdesc = ? WHERE patternid = ?`, desc, id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	for _, id := range []int{food("dried beef", "A hearty meal that will increase health regeneration."),
		food("elven wine", "A refreshing beverage that aids in power regeneration."), f.bait} {
		f.catalog(id, 1, 1)
		if _, err := f.db.Exec(`UPDATE npcitem SET listnumber = ? WHERE patternid = ?`, id, id); err != nil {
			t.Fatal(err)
		}
	}
	f.loadLists()
	f.h.gameWorld = entity.NewWorld()
	rows := []database.NPCDialogLine{useRow(1, "Merchant", database.DialogUseNoFood, "That is for the living.")}
	f.h.SetDialogLines(func() ([]database.NPCDialogLine, error) { return rows, nil })
	wares, err := f.h.waresFor(f.player, f.npcs[shopMerchantID], false)
	if err != nil || len(wares) != 3 {
		t.Fatalf("%d wares (%v), want 3", len(wares), err)
	}
	// buy asks for one of the ware and is whether it came; refused, the merchant's words and an untouched purse
	buy := func(name string) bool {
		t.Helper()
		i := slices.IndexFunc(wares, func(e database.CharInventoryEntry) bool { return e.Pattern.ItemName == name })
		had := f.player.Tunar
		got, said := false, false
		for _, m := range f.buyItem(i, 1) {
			got = got || bytes.HasPrefix(m, []byte{byte(protocol.OpcodeAddInvItem), 0})
			said = said || bytes.Contains(m, utf16le("Merchant: That is for the living."))
		}
		if got == said && len(rows) > 0 && f.player.Vampire {
			t.Errorf("%s: came %v, refused in words %v", name, got, said)
		}
		if got == (f.player.Tunar == had) {
			t.Errorf("%s: came %v, the purse %d of %d", name, got, f.player.Tunar, had)
		}
		return got
	}
	if !buy("dried beef") || !buy("elven wine") {
		t.Error("a mortal was not sold food and drink")
	}
	f.player.Vampire = true
	if buy("dried beef") || buy("elven wine") {
		t.Error("a vampire was sold food or drink")
	}
	if !buy("Fishing Bait") {
		t.Error("a vampire was not sold bait")
	}
	rows = nil
	if !buy("dried beef") {
		t.Error("the control: a grocer without the row did not sell a vampire food")
	}
}
