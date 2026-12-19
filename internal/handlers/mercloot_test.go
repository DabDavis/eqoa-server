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

func TestAMercLootsItsOwnersKill(t *testing.T) {
	f := mercLootFixture(t, 2)
	if !f.h.mercMayLoot(f.sess, f.player, f.npc, f.mercCorpse()) {
		t.Fatal("the owner's own kill is not the merc's to loot")
	}
	f.h.mercLoot(f.sess, f.player, f.npc, f.mercCorpse(), "Ralthas", false)
	if n := f.packCount(f.sword); n != 2 {
		t.Fatalf("%d swords in the pack, want both", n)
	}
	if got := mercSentText(f.sent()); !strings.Contains(got, "Ralthas loots") {
		t.Fatalf("the owner was not told: %q", got)
	}
	if len(f.cleared) != 1 {
		t.Fatalf("emptied, the corpse was not cleared: %v", f.cleared)
	}
}

func TestAMercLeavesAnothersKillARaidsAndAnOpenCorpse(t *testing.T) {
	// another's kill, not its group's
	f := newCorpseFixture(t, 1)
	f.h.killRights.Store(f.npc.ServerID, lootRight{died: f.npc.DeathTime, chars: map[uint32]bool{f.charSID + 1: true}})
	if f.h.mercMayLoot(f.sess, f.player, f.npc, f.mercCorpse()) {
		t.Fatal("another's kill is the merc's to loot")
	}
	f.h.mercLoot(f.sess, f.player, f.npc, f.mercCorpse(), "Ralthas", false)
	if f.packCount(f.sword) != 0 {
		t.Fatal("the merc took another's kill's loot")
	}
	// a raid's kill: its rolls are its raid's
	g := mercLootFixture(t, 1)
	g.h.raids.kills.Store(g.npc.ServerID, entity.KillCredit{NPCID: g.npc.ServerID, Died: g.npc.DeathTime})
	g.h.mercLoot(g.sess, g.player, g.npc, g.mercCorpse(), "Ralthas", false)
	if g.packCount(g.sword) != 0 {
		t.Fatal("the merc took a raid's kill's loot")
	}
	// another's window open on it
	o := mercLootFixture(t, 1)
	other := testSession()
	ls := o.h.loots()
	ls.mu.Lock()
	ls.open[other] = o.npc.ServerID
	ls.mu.Unlock()
	o.h.mercLoot(o.sess, o.player, o.npc, o.mercCorpse(), "Ralthas", false)
	if o.packCount(o.sword) != 0 {
		t.Fatal("the merc took from a corpse another's window holds")
	}
	// the control: the same corpse once the window closes
	ls.mu.Lock()
	delete(ls.open, other)
	ls.mu.Unlock()
	o.h.mercLoot(o.sess, o.player, o.npc, o.mercCorpse(), "Ralthas", false)
	if o.packCount(o.sword) != 1 {
		t.Fatal("the control: the merc did not loot the corpse once free")
	}
}

// fillPack fills the pack to the client's 40 with junk of the pattern.
func (f *corpseFixture) fillPack(pattern, room int) {
	f.t.Helper()
	have := 0
	for _, r := range f.rows() {
		if r.Location == 0 {
			have++
		}
	}
	for i := have; i < entity.ClientItemSlots-room; i++ {
		f.own(pattern, 1, 100, 0)
	}
	f.loadLists()
}

func TestAMercStopsAtAFullPack(t *testing.T) {
	f := mercLootFixture(t, 1)
	junk := f.pattern("Junk", 0, 1, 100, 0)
	f.fillPack(junk, 0)
	f.h.mercLoot(f.sess, f.player, f.npc, f.mercCorpse(), "Ralthas", false)
	if f.packCount(f.sword) != 0 || f.packCount(junk) != entity.ClientItemSlots {
		t.Fatalf("stop: swords %d, junk %d", f.packCount(f.sword), f.packCount(junk))
	}
	if got := mercSentText(f.sent()); !strings.Contains(got, "pack full") {
		t.Fatalf("the owner was not told the pack is full: %q", got)
	}
	if len(f.cleared) != 0 {
		t.Fatal("the corpse went with its sword on it")
	}
}

// Delete: the worthless go first, then the cheapest; never a No Trade, a
// quest's or a worn item; an item worth less than all of them stays.
func TestAMercMakesRoomFromTheCheapest(t *testing.T) {
	f := mercLootFixture(t, 3) // three swords (100 each)
	worthless := f.pattern("Worthless Rock", 0, 1, 100, 0)
	cheap := f.pattern("Cheap Ring", 20, 1, 100, 0)
	noTrade := f.pattern("Bound Charm", 0, 1, 100, 0)
	quest := f.pattern("Quest Note", 0, 1, 100, 0)
	if _, err := f.db.Exec(`UPDATE itempattern SET trade = 1 WHERE patternid = ?`, noTrade); err != nil {
		t.Fatal(err)
	}
	f.h.questItem = func(p int) bool { return p == quest }
	f.own(noTrade, 1, 100, 0)
	f.own(quest, 1, 100, 0)
	f.own(cheap, 1, 100, 0)
	f.own(worthless, 1, 100, 0)
	f.fillPack(f.bait, 0) // bait (38) fills the rest, dearer than the cheap ring
	f.h.mercLoot(f.sess, f.player, f.npc, f.mercCorpse(), "Ralthas", true)
	if f.packCount(worthless) != 0 || f.packCount(cheap) != 0 {
		t.Fatalf("delete: the worthless rock (%d) and the cheap ring (%d) should have gone first", f.packCount(worthless), f.packCount(cheap))
	}
	if f.packCount(noTrade) != 1 || f.packCount(quest) != 1 {
		t.Fatal("a No Trade or a quest's item was destroyed")
	}
	if n := f.packCount(f.sword); n != 3 {
		t.Fatalf("%d swords looted, want 3 (the third for a bait)", n)
	}
	if got := mercSentText(f.sent()); !strings.Contains(got, "Ralthas destroys Worthless Rock") {
		t.Fatalf("the owner was not told what went: %q", got)
	}
	buys, err := f.inv.BuyBacks(f.charSID)
	if err != nil || len(buys) == 0 {
		t.Fatalf("no buy-back kept for what was destroyed: %v %v", buys, err)
	}

	// an item worth less than everything a merc may destroy stays
	g := mercLootFixture(t, 0)
	pebble := g.pattern("Pebble", 0, 1, 100, 0)
	if _, err := g.db.Exec(`INSERT INTO npcitem (npcid, stackleft, remainHP, patternid, listnumber) VALUES (?, 1, 100, ?, 0)`, corpseNPCID, pebble); err != nil {
		t.Fatal(err)
	}
	g.fillPack(g.sword, 0)
	g.h.mercLoot(g.sess, g.player, g.npc, g.mercCorpse(), "Ralthas", true)
	if g.packCount(pebble) != 0 || g.packCount(g.sword) != entity.ClientItemSlots {
		t.Fatal("a sword went for a worthless pebble")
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
