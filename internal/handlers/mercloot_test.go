package handlers

import (
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// mercloot.go: a merc loots its owner's group's kill into its owner's pack, as
// the owner's Loot All would, never another's kill, a raid's or a corpse
// another's window holds; a full pack stops it, or (delete) its cheapest item
// a merc may destroy goes for a better one; the choice is kept; the round does
// nothing with mercs off or the tick busy.

// mercLootFixture is the corpse fixture with the kill its owner's.
func mercLootFixture(t *testing.T, items int) *corpseFixture {
	t.Helper()
	f := newCorpseFixture(t, items)
	f.h.killRights.Store(f.npc.ServerID, lootRight{died: f.npc.DeathTime, chars: map[uint32]bool{f.charSID: true}})
	return f
}

func (f *corpseFixture) mercCorpse() entity.MercLootCorpse {
	return entity.MercLootCorpse{ID: f.npc.ServerID, Died: f.npc.DeathTime}
}

// packCount is the character's pack rows of a pattern.
func (f *corpseFixture) packCount(pattern int) int {
	n := 0
	for _, r := range f.rows() {
		if r.Location == 0 && r.Pattern.PatternID == pattern {
			n += max(r.StackLeft, 1)
		}
	}
	return n
}

func mercSentText(msgs [][]byte) string {
	var b strings.Builder
	for _, m := range msgs {
		for _, c := range m {
			if c != 0 { // the game's text is UTF-16
				b.WriteByte(c)
			}
		}
	}
	return b.String()
}

// carry is the fixture's merc of slot 1 looting, with the mercs out given.
func (f *corpseFixture) carry(outs ...entity.MercOut) *mercCarry {
	if len(outs) == 0 {
		outs = []entity.MercOut{{Slot: 1, Name: "Ralthas"}}
	}
	return &mercCarry{m: NewMercs(nil, f.db, nil), slot: 1, name: "Ralthas", outs: outs}
}

// mercHolds is the merc of the slot's records of a pattern (its stack counted).
func (f *corpseFixture) mercHolds(slot, pattern int) int {
	f.t.Helper()
	items, err := f.db.MercItems(f.charSID, slot)
	if err != nil {
		f.t.Fatal(err)
	}
	n := 0
	for _, it := range items {
		if it.PatternID == pattern {
			n += max(it.Stack, 1)
		}
	}
	return n
}

// mercItem gives the merc of the slot a record: looted or its owner's give,
// worn at equip (-1 carried).
func (f *corpseFixture) mercItem(slot, pattern, equip int, looted bool) {
	f.t.Helper()
	if _, err := f.db.Exec(`INSERT INTO charmercitem (serverid, slot, patternid, stack, remainhp, equiploc, looted) VALUES (?, ?, ?, 1, 100, ?, ?)`,
		f.charSID, slot, pattern, equip, looted); err != nil {
		f.t.Fatal(err)
	}
}

// fillMerc fills the merc of the slot to MercItemsMax with looted records of the pattern.
func (f *corpseFixture) fillMerc(slot, pattern int) {
	f.t.Helper()
	have, _ := f.db.MercItemCount(f.charSID, slot)
	for i := have; i < database.MercItemsMax; i++ {
		f.mercItem(slot, pattern, -1, true)
	}
}

func TestAMercLootsItsOwnersKillIntoItsOwnPack(t *testing.T) {
	f := mercLootFixture(t, 2)
	if !f.h.mercMayLoot(f.sess, f.player, f.npc, f.mercCorpse()) {
		t.Fatal("the owner's own kill is not the merc's to loot")
	}
	carry := f.carry()
	f.h.mercLoot(f.sess, f.player, f.npc, f.mercCorpse(), carry, false)
	if n := f.mercHolds(1, f.sword); n != 2 {
		t.Fatalf("the merc carries %d swords, want both", n)
	}
	if n := f.packCount(f.sword); n != 0 {
		t.Fatalf("%d swords in the owner's pack, want none (the merc carries them)", n)
	}
	if got := mercSentText(f.sent()); !strings.Contains(got, "Ralthas loots") || !strings.Contains(got, "(it carries it)") {
		t.Fatalf("the owner was not told: %q", got)
	}
	if !carry.changed[1] {
		t.Fatal("the merc's kit is not made again")
	}
	if len(f.cleared) != 1 {
		t.Fatalf("emptied, the corpse was not cleared: %v", f.cleared)
	}
	items, _ := f.db.MercLooted(f.charSID)
	if len(items) != 2 {
		t.Fatalf("%d looted records, want 2", len(items))
	}
}

// A quest's item goes into the owner's pack (the quests count what it holds).
func TestAMercLootsAQuestsItemIntoItsOwnersPack(t *testing.T) {
	f := mercLootFixture(t, 1)
	f.h.questItem = func(p int) bool { return p == f.sword }
	f.h.mercLoot(f.sess, f.player, f.npc, f.mercCorpse(), f.carry(), false)
	if f.packCount(f.sword) != 1 || f.mercHolds(1, f.sword) != 0 {
		t.Fatalf("a quest's item: pack %d, merc %d; want it in the owner's pack", f.packCount(f.sword), f.mercHolds(1, f.sword))
	}
	if got := mercSentText(f.sent()); !strings.Contains(got, "Ralthas loots Rusty Sword for you.") {
		t.Fatalf("the owner was not told: %q", got)
	}
}

func TestAMercLeavesAnothersKillARaidsAndAnOpenCorpse(t *testing.T) {
	// another's kill, not its group's
	f := newCorpseFixture(t, 1)
	f.h.killRights.Store(f.npc.ServerID, lootRight{died: f.npc.DeathTime, chars: map[uint32]bool{f.charSID + 1: true}})
	if f.h.mercMayLoot(f.sess, f.player, f.npc, f.mercCorpse()) {
		t.Fatal("another's kill is the merc's to loot")
	}
	f.h.mercLoot(f.sess, f.player, f.npc, f.mercCorpse(), f.carry(), false)
	if f.mercHolds(1, f.sword) != 0 {
		t.Fatal("the merc took another's kill's loot")
	}
	// a raid's kill: its rolls are its raid's
	g := mercLootFixture(t, 1)
	g.h.raids.kills.Store(g.npc.ServerID, entity.KillCredit{NPCID: g.npc.ServerID, Died: g.npc.DeathTime})
	g.h.mercLoot(g.sess, g.player, g.npc, g.mercCorpse(), g.carry(), false)
	if g.mercHolds(1, g.sword) != 0 {
		t.Fatal("the merc took a raid's kill's loot")
	}
	// another's window open on it
	o := mercLootFixture(t, 1)
	other := testSession()
	ls := o.h.loots()
	ls.mu.Lock()
	ls.open[other] = o.npc.ServerID
	ls.mu.Unlock()
	o.h.mercLoot(o.sess, o.player, o.npc, o.mercCorpse(), o.carry(), false)
	if o.mercHolds(1, o.sword) != 0 {
		t.Fatal("the merc took from a corpse another's window holds")
	}
	// the control: the same corpse once the window closes
	ls.mu.Lock()
	delete(ls.open, other)
	ls.mu.Unlock()
	o.h.mercLoot(o.sess, o.player, o.npc, o.mercCorpse(), o.carry(), false)
	if o.mercHolds(1, o.sword) != 1 {
		t.Fatal("the control: the merc did not loot the corpse once free")
	}
}

// Stop: a full looter hands its loot to another merc out with room; every one
// full, the rest stays on the corpse.
func TestAFullMercStopsOrAnotherCarries(t *testing.T) {
	f := mercLootFixture(t, 1)
	junk := f.pattern("Junk", 0, 1, 100, 0)
	f.fillMerc(1, junk)
	f.h.mercLoot(f.sess, f.player, f.npc, f.mercCorpse(), f.carry(), false)
	if f.mercHolds(1, f.sword) != 0 || f.mercHolds(1, junk) != database.MercItemsMax {
		t.Fatalf("stop: swords %d, junk %d", f.mercHolds(1, f.sword), f.mercHolds(1, junk))
	}
	if got := mercSentText(f.sent()); !strings.Contains(got, "no room for more") {
		t.Fatalf("the owner was not told the merc is full: %q", got)
	}
	if len(f.cleared) != 0 {
		t.Fatal("the corpse went with its sword on it")
	}
	// another merc out, with room, carries it
	f.h.mercLoot(f.sess, f.player, f.npc, f.mercCorpse(), f.carry(entity.MercOut{Slot: 1, Name: "Ralthas"}, entity.MercOut{Slot: 2, Name: "Ithiel"}), false)
	if f.mercHolds(2, f.sword) != 1 {
		t.Fatal("the second merc, with room, did not carry it")
	}
	if got := mercSentText(f.sent()); !strings.Contains(got, "(Ithiel carries it)") {
		t.Fatalf("the owner was not told who carries it: %q", got)
	}
}

// Delete: the looted worthless first, then the cheapest; never a worn record,
// one its owner gave it, a No Trade one or a quest's; an item worth less than
// all of them stays on the corpse.
func TestAFullMercMakesRoomFromItsCheapestLoot(t *testing.T) {
	f := mercLootFixture(t, 3) // three swords (100 each)
	worthless := f.pattern("Worthless Rock", 0, 1, 100, 0)
	cheap := f.pattern("Cheap Ring", 20, 1, 100, 0)
	noTrade := f.pattern("Bound Charm", 0, 1, 100, 0)
	quest := f.pattern("Quest Note", 0, 1, 100, 0)
	given := f.pattern("Owner's Gift", 0, 1, 100, 0)
	worn := f.pattern("Old Cap", 0, 1, 100, 0)
	if _, err := f.db.Exec(`UPDATE itempattern SET trade = 1 WHERE patternid = ?`, noTrade); err != nil {
		t.Fatal(err)
	}
	f.h.questItem = func(p int) bool { return p == quest }
	f.mercItem(1, worn, 2, true)
	f.mercItem(1, given, -1, false)
	f.mercItem(1, noTrade, -1, true)
	f.mercItem(1, quest, -1, true)
	f.mercItem(1, cheap, -1, true)
	f.mercItem(1, worthless, -1, true)
	f.fillMerc(1, f.bait) // bait (38) fills the rest, dearer than the cheap ring
	f.h.mercLoot(f.sess, f.player, f.npc, f.mercCorpse(), f.carry(), true)
	if f.mercHolds(1, worthless) != 0 || f.mercHolds(1, cheap) != 0 {
		t.Fatalf("delete: the worthless rock (%d) and the cheap ring (%d) should have gone first", f.mercHolds(1, worthless), f.mercHolds(1, cheap))
	}
	for name, p := range map[string]int{"a worn": worn, "a given": given, "a No Trade": noTrade, "a quest's": quest} {
		if f.mercHolds(1, p) != 1 {
			t.Fatalf("%s item was destroyed", name)
		}
	}
	if n := f.mercHolds(1, f.sword); n != 3 {
		t.Fatalf("%d swords carried, want 3 (the third for a bait)", n)
	}
	if got := mercSentText(f.sent()); !strings.Contains(got, "Ralthas destroys Worthless Rock") {
		t.Fatalf("the owner was not told what went: %q", got)
	}
	if buys, err := f.inv.BuyBacks(f.charSID); err != nil || len(buys) == 0 {
		t.Fatalf("no buy-back kept for what was destroyed: %v %v", buys, err)
	}

	// an item worth less than everything a merc may destroy stays
	g := mercLootFixture(t, 0)
	pebble := g.pattern("Pebble", 0, 1, 100, 0)
	if _, err := g.db.Exec(`INSERT INTO npcitem (npcid, stackleft, remainHP, patternid, listnumber) VALUES (?, 1, 100, ?, 0)`, corpseNPCID, pebble); err != nil {
		t.Fatal(err)
	}
	g.fillMerc(1, g.sword)
	g.h.mercLoot(g.sess, g.player, g.npc, g.mercCorpse(), g.carry(), true)
	if g.mercHolds(1, pebble) != 0 || g.mercHolds(1, g.sword) != database.MercItemsMax {
		t.Fatal("a sword went for a worthless pebble")
	}
}

// /merc loot take hands the owner what its mercs looted, as its pack has room;
// what the owner gave a merc stays with it.
func TestMercsHandBackWhatTheyLooted(t *testing.T) {
	f := mercLootFixture(t, 2)
	gift := f.pattern("Owner's Gift", 0, 1, 100, 0)
	f.mercItem(1, gift, -1, false)
	carry := f.carry()
	f.h.mercLoot(f.sess, f.player, f.npc, f.mercCorpse(), carry, false)
	f.sent()
	carry.m.lootCommand(f.sess, f.player, []string{"take"})
	if f.packCount(f.sword) != 2 || f.mercHolds(1, f.sword) != 0 {
		t.Fatalf("handed back: pack %d, merc %d; want both in the pack", f.packCount(f.sword), f.mercHolds(1, f.sword))
	}
	if f.mercHolds(1, gift) != 1 || f.packCount(gift) != 0 {
		t.Fatal("the owner's own gift was handed back as loot")
	}
	if got := mercSentText(f.sent()); !strings.Contains(got, "hand you 2 items") {
		t.Fatalf("the owner was not told: %q", got)
	}
	carry.m.lootCommand(f.sess, f.player, []string{"take"})
	if got := mercSentText(f.sent()); !strings.Contains(got, "carry nothing they looted") {
		t.Fatalf("nothing left, said %q", got)
	}
}

func TestMercLootChoiceIsKept(t *testing.T) {
	f := newShopFixture(t)
	m := NewMercs(nil, f.db, nil)
	sess := testSession()
	m.lootCommand(sess, f.player, []string{"on"})
	m.lootCommand(sess, f.player, []string{"full", "delete"})
	again := NewMercs(nil, f.db, nil) // a restart's
	if p := again.lootPref(f.charSID); !p.On || !p.Delete {
		t.Fatalf("kept %+v, want on and delete", p)
	}
	m.lootCommand(sess, f.player, []string{"off"})
	if p := NewMercs(nil, f.db, nil).lootPref(f.charSID); p.On || !p.Delete {
		t.Fatalf("kept %+v, want off, delete as it was", p)
	}
	other := database.MercLootPref{}
	if p := m.lootPref(f.charSID + 9); p != other {
		t.Fatalf("a character with no choice: %+v, want off and stop", p)
	}
	// a bad word changes nothing
	m.lootCommand(sess, f.player, []string{"full", "maybe"})
	if p := m.lootPref(f.charSID); p.On || !p.Delete {
		t.Fatalf("a bad word changed the choice: %+v", p)
	}
}

// The round: nothing with mercs off (Live), and nothing while the tick is busy.
func TestMercLootRoundIdlesOffAndBusy(t *testing.T) {
	f := newShopFixture(t)
	w := entity.NewWorld()
	m := NewMercs(w, f.db, nil)
	m.lootH, m.sm = f.h, session.NewManager()
	if err := m.setLootPref(f.charSID, database.MercLootPref{On: true}); err != nil {
		t.Fatal(err)
	}
	was := MercsOn()
	t.Cleanup(func() { SetMercs(was) })
	SetMercs(false)
	m.lootTurn(time.Now())
	if m.looter().turn != 0 {
		t.Fatal("the round ran with mercs off")
	}
	SetMercs(true)
	start := time.Now()
	for i := 0; i < 60; i++ { // turns of twice the tick
		w.TickTurn(start, start.Add(200*time.Millisecond), start.Add(200*time.Millisecond), 100*time.Millisecond)
	}
	if w.TickLoad() <= mercLootBusy {
		t.Fatalf("the load %.2f is not busy", w.TickLoad())
	}
	m.lootTurn(time.Now())
	if l := m.looter(); l.turn != 1 || l.next != 0 {
		t.Fatalf("busy: turn %d next %d, want the turn counted and no player worked", l.turn, l.next)
	}
	for i := 0; i < 80; i++ { // quiet turns
		w.TickTurn(start, start.Add(10*time.Millisecond), start.Add(10*time.Millisecond), 100*time.Millisecond)
	}
	m.lootTurn(time.Now())
	if l := m.looter(); l.next == 0 {
		t.Fatal("quiet: no player worked")
	}
}
