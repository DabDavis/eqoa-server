package handlers

import (
	"fmt"
	"testing"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

const clothPants = 10077

// clothPantsFixture is The Thin Cloth Pants as Neriak's wizards have it: the
// chef takes crab legs and, the step done, hands over a crate the sorceress wants.
func clothPantsFixture(t *testing.T) (f *questFixture, chef, sorceress, merchant uint32, win *NPCWindowHandler, crate int) {
	t.Helper()
	f = newQuestFixture(t)
	crate = f.pattern("shipment of froglok legs", 1)
	legs := f.pattern("crab leg", 20)
	f.exec(`UPDATE itempattern SET trade = 1 WHERE patternid = ?`, crate)
	add := func(id int, serverID entity.EntityID, name string, kind int, x float32) uint32 {
		return f.tw.add(id, &entity.NPC{ServerID: serverID, Name: name, NPCID: int(serverID), NPCType: kind, SpawnX: x, SpawnY: 54.1, SpawnZ: 15725.5})
	}
	chef = add(2, 104081, "Chef Blignart", 0, 25403.5)
	sorceress = add(3, 104082, "Sorceress X`Lottl", 0, 25404.5)
	merchant = add(4, 104083, "Merchant Tolik", 0x81, 25405.5)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, minlevel, maxlevel, classes, offer, accept, decline, started)
		VALUES (?, 'The Thin Cloth Pants', 1, 'Chef Blignart', 1, 60, '10', 'Chef Blignart: Legs?', 'Yes.', 'No.', 'Chef Blignart: Go.')`, clothPants)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, items, journal, events) VALUES (?, 1, 'give', 'Chef Blignart', ?, 'Bring two crab legs.', ?)`,
		clothPants, fmt.Sprintf("%d*2", legs), fmt.Sprintf(`[{"on":"done","do":"give","items":"%d"}]`, crate))
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, items, journal, xp) VALUES (?, 2, 'give', 'Sorceress X`+"`"+`Lottl', ?, 'Bring the shipment.', 100)`,
		clothPants, fmt.Sprint(crate))
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	win = NewNPCWindowHandler(f.tw.mgr, f.inv)
	win.SetGameWorld(f.tw.w)
	win.questNeeds, win.questAsks = f.qe.NeedsItem, f.qe.PartingAsks
	f.take(chef)
	f.own(legs, 2)
	f.tw.talk(chef)
	f.msgs()
	if s, _ := f.progress(clothPants); s != 2 || f.held(crate) != 1 {
		t.Fatalf("the legs given, step %d with %d crates, want step 2 with one", s, f.held(crate))
	}
	return
}

// sellOne offers the merchant one of an item the pack holds.
func (f *questFixture) sellOne(win *NPCWindowHandler, merchant uint32, pattern int) bool {
	f.t.Helper()
	rows, err := f.inv.GetCharacterItems(f.sid)
	if err != nil {
		f.t.Fatal(err)
	}
	l := newInvList(rows)
	f.tw.s.SetInventoryList(l)
	for _, r := range rows {
		if r.Pattern.PatternID == pattern {
			rec, _ := l.at(l.indexOfItem(r.ItemID))
			return win.sell(f.tw.s, merchant, rec.key, 1)
		}
	}
	f.t.Fatalf("no item %d to sell", pattern)
	return false
}

// lose empties the pack of an item, as a destroy pushed off the buy-back list does.
func (f *questFixture) lose(pattern int) {
	f.t.Helper()
	f.exec(`DELETE FROM charinventory WHERE serverid = ? AND patternid = ?`, f.sid, pattern)
	rows, err := f.inv.GetCharacterItems(f.sid)
	if err != nil {
		f.t.Fatal(err)
	}
	f.tw.s.SetInventoryList(newInvList(rows))
}

// A merchant refuses the crate while the quest needs it, under way or given up
// at a kept step, and says which quest; a second copy sells, and so does the
// crate once the quest is done.
func TestAMerchantRefusesWhatAQuestStillNeeds(t *testing.T) {
	f, chef, sorceress, merchant, win, crate := clothPantsFixture(t)
	if f.sellOne(win, merchant, crate) || f.held(crate) != 1 {
		t.Fatal("a merchant bought the crate the quest needs")
	}
	if got := texts(heard(t, f.tw.s)); !hasLine(got, questNotSold("shipment of froglok legs", "The Thin Cloth Pants")) {
		t.Errorf("the refusal not said: %q", got)
	}
	f.own(crate, 1)
	if !f.sellOne(win, merchant, crate) || f.held(crate) != 1 {
		t.Fatalf("a spare crate did not sell (%d held)", f.held(crate))
	}
	f.giveUp(clothPants)
	f.relog()
	if f.sellOne(win, merchant, crate) {
		t.Fatal("a merchant bought the crate of a quest given up at a kept step")
	}
	f.take(chef)
	if n := f.held(crate); n != 1 {
		t.Fatalf("taken again with the crate held, %d crates, want one", n)
	}
	f.tw.talk(sorceress)
	f.msgs()
	if _, done := f.progress(clothPants); done != 1 {
		t.Fatal("the crate given, the quest is not done")
	}
	f.own(crate, 1)
	if !f.sellOne(win, merchant, crate) {
		t.Fatal("the quest done, a crate did not sell")
	}
}

// A follow-up of a quest under way keeps what it wants before it is offered,
// whatever the level it starts at (petition 7255); one for another class, or one
// already done, does not.
func TestAMerchantRefusesWhatAFollowUpNeeds(t *testing.T) {
	f, _, _, merchant, win, _ := clothPantsFixture(t)
	tablet := f.pattern("runed tablet", 1)
	f.exec(`UPDATE itempattern SET trade = 1 WHERE patternid = ?`, tablet)
	const next = clothPants + 1
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, minlevel, maxlevel, classes, requires, offer, accept, decline, started)
		VALUES (?, 'The Tablet', 1, 'Chef Blignart', 50, 60, '10', ?, 'Chef Blignart: Tablet?', 'Yes.', 'No.', 'Chef Blignart: Go.')`, next, fmt.Sprint(clothPants))
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, items, journal) VALUES (?, 1, 'give', 'Chef Blignart', ?, 'Bring it.')`, next, fmt.Sprint(tablet))
	reload := func() {
		t.Helper()
		if err := f.qe.Reload(); err != nil {
			t.Fatal(err)
		}
	}
	reload()
	f.own(tablet, 1)
	if f.sellOne(win, merchant, tablet) || f.held(tablet) != 1 {
		t.Fatal("a merchant bought what a follow-up needs")
	}
	if got := texts(heard(t, f.tw.s)); !hasLine(got, questNotSold("runed tablet", "The Tablet")) {
		t.Errorf("the refusal not said: %q", got)
	}
	f.exec(`UPDATE quests SET classes = '3' WHERE questid = ?`, next)
	reload()
	if !f.sellOne(win, merchant, tablet) {
		t.Fatal("another class's follow-up kept the item")
	}
	f.exec(`UPDATE quests SET classes = '10' WHERE questid = ?`, next)
	f.exec(`INSERT INTO charquests (serverid, questid, step, done) VALUES (?, ?, 0, 1)`, f.sid, next)
	reload()
	f.relog()
	f.own(tablet, 1)
	if !f.sellOne(win, merchant, tablet) {
		t.Fatal("a follow-up already done kept the item")
	}
}

// An item that trades and a quest under way needs is asked about once, by the
// quest's name; offered again it sells, and what more of it there is for a while
// (Live petition 7710). The controls: a spare one sells at once; the question a
// minute old is asked again; one the quest, given up, would want again sells at
// once, as before.
func TestAMerchantAsksBeforeAQuestItemThatTrades(t *testing.T) {
	f, _, _, merchant, win, crate := clothPantsFixture(t)
	f.exec(`UPDATE itempattern SET trade = 0 WHERE patternid = ?`, crate)
	asked := func() bool {
		said := texts(heard(t, f.tw.s))
		f.msgs() // read: the next look has only what comes after
		return hasLine(said, `You still need the shipment of froglok legs for "The Thin Cloth Pants". Do it once more to sell it anyway.`)
	}
	f.own(crate, 1)
	if !f.sellOne(win, merchant, crate) || asked() {
		t.Fatal("a spare one did not sell at once")
	}
	if f.sellOne(win, merchant, crate) || f.held(crate) != 1 || !asked() {
		t.Fatal("the one the quest needs sold with no question")
	}
	a := f.qe.partAsked[f.sid]
	a.until = a.until.Add(-2 * partSureFor)
	f.qe.partAsked[f.sid] = a
	if f.sellOne(win, merchant, crate) || !asked() {
		t.Fatal("the answer to a question long asked sold it")
	}
	if !f.sellOne(win, merchant, crate) || f.held(crate) != 0 || asked() {
		t.Fatal("offered again, it did not sell")
	}
	f.own(crate, 1)
	if !f.sellOne(win, merchant, crate) || asked() {
		t.Fatal("sure a moment ago, it was asked again")
	}
	delete(f.qe.partAsked, f.sid)
	f.own(crate, 1)
	f.giveUp(clothPants)
	f.relog()
	if !f.sellOne(win, merchant, crate) || asked() {
		t.Fatal("one a quest given up would want did not sell at once")
	}
}

// Destroying what a quest under way needs, No Trade or not, is asked about once
// and done the second time (Live petition 7702). The controls: the server's own
// taking of an item whose hours are up asks nothing, nor does a spare one.
func TestDestroyingAQuestItemIsAskedFirst(t *testing.T) {
	f, _, _, _, _, crate := clothPantsFixture(t)
	eq := NewEquipHandler(f.tw.mgr, f.inv, nil, nil)
	eq.playerOf = func(*session.Session) *entity.Player { return f.tw.p }
	eq.questAsks = f.qe.PartingAsks
	destroy := func(byHand bool) bool {
		t.Helper()
		rows, err := f.inv.GetCharacterItems(f.sid)
		if err != nil {
			t.Fatal(err)
		}
		l := newInvList(rows)
		f.tw.s.SetInventoryList(l)
		for _, r := range rows {
			if r.Pattern.PatternID == crate {
				rec, _ := l.at(l.indexOfItem(r.ItemID))
				return eq.destroyAs(f.tw.s, rec.key, 1, byHand)
			}
		}
		t.Fatal("no crate to destroy")
		return false
	}
	asked := func() bool {
		said := texts(heard(t, f.tw.s))
		f.msgs() // read: the next look has only what comes after
		return hasLine(said, `You still need the shipment of froglok legs for "The Thin Cloth Pants". Do it once more to destroy it anyway.`)
	}
	f.own(crate, 1)
	if !destroy(true) || asked() {
		t.Fatal("a spare one was not destroyed at once")
	}
	if destroy(true) || f.held(crate) != 1 || !asked() {
		t.Fatal("the one the quest needs destroyed with no question")
	}
	if !destroy(true) || f.held(crate) != 0 || asked() {
		t.Fatal("asked, and done again, it was not destroyed")
	}
	delete(f.qe.partAsked, f.sid)
	f.own(crate, 1)
	if !destroy(false) || f.held(crate) != 0 || asked() {
		t.Fatal("the server's own taking was asked about")
	}
}

// Taken again at its kept step, the quest hands the lost crate over again, once,
// and it can be finished; one in the bank, or one that trades, is not given.
func TestAQuestTakenAgainHandsOverALostItem(t *testing.T) {
	t.Run("lost", func(t *testing.T) {
		f, chef, sorceress, _, _, crate := clothPantsFixture(t)
		f.lose(crate)
		f.giveUp(clothPants)
		f.relog()
		f.take(chef)
		if s, _ := f.progress(clothPants); s != 2 || f.held(crate) != 1 {
			t.Fatalf("taken again, step %d with %d crates, want step 2 with one", s, f.held(crate))
		}
		f.giveUp(clothPants)
		f.take(chef)
		if n := f.held(crate); n != 1 {
			t.Fatalf("taken a third time, %d crates, want one", n)
		}
		f.tw.talk(sorceress)
		f.msgs()
		if _, done := f.progress(clothPants); done != 1 {
			t.Fatal("the crate handed over again did not finish the quest")
		}
	})
	t.Run("in the bank", func(t *testing.T) {
		f, chef, _, _, _, crate := clothPantsFixture(t)
		f.exec(`UPDATE charinventory SET location = 1 WHERE serverid = ? AND patternid = ?`, f.sid, crate)
		f.giveUp(clothPants)
		f.take(chef)
		if n := f.held(crate); n != 1 {
			t.Fatalf("one in the bank, %d crates after taking it again, want one", n)
		}
	})
	t.Run("trades", func(t *testing.T) {
		f, chef, _, _, _, crate := clothPantsFixture(t)
		f.exec(`UPDATE itempattern SET trade = 0 WHERE patternid = ?`, crate)
		f.lose(crate)
		f.giveUp(clothPants)
		f.take(chef)
		if n := f.held(crate); n != 0 {
			t.Fatalf("an item that trades given again (%d)", n)
		}
	})
}
