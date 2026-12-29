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

const honorsTunic = 10049

// honorsTunicFixture is The Honor's Tunic's middle: Dolby takes two medallions,
// Grocer Peltham hands over a silver glowing bar (edit: his step's columns, set
// before the quest is read) and Dolby wants it. The player holds the bar, Dolby's
// step next.
func honorsTunicFixture(t *testing.T, edit string, cost int) (f *questFixture, dolby, peltham uint32, bar int) {
	t.Helper()
	f = newQuestFixture(t)
	bar = f.pattern("Silver Glowing Bar", 999)
	medal := f.pattern("orcish war medallion", 20)
	f.exec(`UPDATE itempattern SET trade = 0, itemcost = ? WHERE patternid = ?`, cost, bar)
	add := func(id int, serverID entity.EntityID, name string, x float32) uint32 {
		return f.tw.add(id, &entity.NPC{ServerID: serverID, Name: name, NPCID: int(serverID), SpawnX: x, SpawnY: 54.1, SpawnZ: 15725.5})
	}
	dolby = add(2, 104081, "Dolby", 25403.5)
	peltham = add(3, 104082, "Grocer Peltham", 25404.5)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, minlevel, maxlevel, classes, offer, accept, decline, started)
		VALUES (?, 'The Honor''s Tunic', 1, 'Dolby', 1, 60, '10', 'Dolby: Will you?', 'Yes.', 'No.', 'Dolby: Go.')`, honorsTunic)
	step := `INSERT INTO queststeps (questid, step, kind, target, items, tunar, journal, rewarditems, xp) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`
	f.exec(step, honorsTunic, 1, "give", "Dolby", fmt.Sprintf("%d*2", medal), 0, "Bring two medallions.", "", 0)
	f.exec(step, honorsTunic, 2, "give", "Grocer Peltham", "", 260, "Buy a silver glowing bar.", fmt.Sprint(bar), 0)
	f.exec(step, honorsTunic, 3, "give", "Dolby", fmt.Sprint(bar), 0, "Bring the bar to Dolby.", "", 100)
	if edit != "" {
		f.exec(`UPDATE queststeps SET `+edit+` WHERE questid = ? AND step = 2`, honorsTunic)
	}
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	f.tw.p.Tunar = 600
	f.take(dolby)
	f.own(medal, 2)
	f.tw.talk(dolby)
	f.tw.talk(peltham)
	f.msgs()
	if s, _ := f.progress(honorsTunic); s != 3 || f.held(bar) != 1 {
		t.Fatalf("the bar had, step %d with %d bars, want step 3 with one", s, f.held(bar))
	}
	return
}

// Live petition 8150: a quest given up without the item it wants, one that trades
// and was bought, goes on from the step that sells it, is told so, and can be
// finished once it is paid for again. The controls go on where they were left: the
// item in the pack or the bank, a step that paid, and an item handed out for
// nothing that a merchant would buy; one a merchant pays nothing for is had again.
func TestAQuestTakenAgainGoesBackToBuyALostItem(t *testing.T) {
	const name = "The Honor's Tunic"
	left := "box:" + fmt.Sprintf(questResumeLine, name)
	lost := "box:" + fmt.Sprintf(questResumeLostLine, name, "Silver Glowing Bar")
	t.Run("sold", func(t *testing.T) {
		f, dolby, peltham, bar := honorsTunicFixture(t, "", 260)
		f.lose(bar)
		f.giveUp(honorsTunic)
		f.relog()
		f.tw.p.Tunar = 340
		msgs := f.take(dolby)
		if s, _ := f.progress(honorsTunic); s != 2 || f.held(bar) != 0 {
			t.Fatalf("taken again, step %d with %d bars, want step 2 with none", s, f.held(bar))
		}
		f.want(msgs, lost, "add:Buy a silver glowing bar.")
		f.not(msgs, left)
		f.tw.talk(peltham)
		if s, _ := f.progress(honorsTunic); s != 3 || f.held(bar) != 1 || f.tw.p.Tunar != 80 {
			t.Fatalf("bought again, step %d, %d bars, %d tunar left, want step 3, one and 80", s, f.held(bar), f.tw.p.Tunar)
		}
		f.tw.talk(dolby)
		f.msgs()
		if _, done := f.progress(honorsTunic); done != 1 {
			t.Fatal("the bar bought again did not finish the quest")
		}
	})
	for _, c := range []struct {
		name, edit string
		cost       int
		have       string // where the bar is when the quest is given up
		step       int    // the step it is taken again at
	}{
		{"in the pack", "", 260, "pack", 3},
		{"in the bank", "", 260, "bank", 3},
		{"the step paid experience", "xp = 50", 260, "", 3},
		{"the step gave tunar", "rewardtunar = 5", 260, "", 3},
		{"the step had an event", `events = '[{"on":"done","do":"say","text":"Here."}]'`, 260, "", 3},
		{"free, and a merchant buys it", "kind = 'talk', tunar = 0", 260, "", 3},
		{"free, and worth nothing", "kind = 'talk', tunar = 0", 0, "", 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, dolby, _, bar := honorsTunicFixture(t, c.edit, c.cost)
			switch c.have {
			case "":
				f.lose(bar)
			case "bank":
				f.exec(`UPDATE charinventory SET location = 1 WHERE serverid = ? AND patternid = ?`, f.sid, bar)
			}
			f.giveUp(honorsTunic)
			msgs := f.take(dolby)
			if s, _ := f.progress(honorsTunic); s != c.step {
				t.Fatalf("taken again at step %d, want %d", s, c.step)
			}
			if c.step == 3 {
				f.want(msgs, left)
				f.not(msgs, lost)
			} else {
				f.want(msgs, lost)
			}
		})
	}
}
