package handlers

import (
	"testing"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
)

// dropOf is a corpse record of a pattern, as a loot step drops one.
func (f *corpseFixture) dropOf(pattern int) database.CharInventoryEntry {
	f.t.Helper()
	pat, err := database.NewItemPatternStore(f.db).GetItemPattern(pattern)
	if err != nil || pat == nil {
		f.t.Fatalf("pattern %d: %v", pattern, err)
	}
	return database.CharInventoryEntry{StackLeft: 1, EquipLoc: -1, Pattern: *pat}
}

// A loot step's drop is anyone's who may loot the corpse (the owner, 2026-12-22: "anyone in
// the group can loot it off the corpse. Not per character flagging this"): every character
// sees the one item after the corpse's own, the first to take it has it, and it is gone for
// the rest. Two drops of it are one stack, not one to a character.
func TestAGroupsQuestDropIsOneForAnyone(t *testing.T) {
	f := newCorpseFixture(t, 1)
	other := uint32(f.charSID + 100)
	f.h.AddCorpseQuestDrop(f.npc.ServerID, f.npc.DeathTime, f.dropOf(f.bait), false)

	f.h.OpenCorpse(f.sess, f.npc)
	if n := lootCount(t, f.sent()[0]); n != 2 {
		t.Fatalf("the first character sees %d records, want the corpse's 1 and the drop", n)
	}
	f.send(protocol.OpcodeClientCloseLoot, nil) // left for another
	f.sent()

	f.player.CharServerID = other
	f.h.OpenCorpse(f.sess, f.npc)
	if n := lootCount(t, f.sent()[0]); n != 2 {
		t.Fatalf("the other character sees %d records, want the same 2", n)
	}
	f.send(protocol.OpcodeClientLoot, func(w *buffer.Writer) { w.WriteUint32(1); w.WriteUint32(1) })
	f.sent()
	if f.heldOf(f.bait) != 1 || f.heldOf(f.sword) != 0 {
		t.Fatalf("after taking the drop: bait %d sword %d, want 1 0", f.heldOf(f.bait), f.heldOf(f.sword))
	}
	f.send(protocol.OpcodeClientCloseLoot, nil)
	f.sent()

	f.player.CharServerID = f.charSID
	f.sess.SetInventoryList(newInvList(nil))
	f.h.OpenCorpse(f.sess, f.npc)
	if n := lootCount(t, f.sent()[0]); n != 1 {
		t.Fatalf("the drop taken, the first character sees %d records, want the corpse's 1", n)
	}
	f.send(protocol.OpcodeLootTakeAll, nil)
	f.sent()
	if len(f.cleared) != 1 {
		t.Fatalf("everything taken, the corpse did not go: cleared %v", f.cleared)
	}
}

// A drop of another death (the creature dead again) is not on this corpse,
// and a corpse forgotten forgets its drops.
func TestAQuestDropIsOneDeaths(t *testing.T) {
	f := newCorpseFixture(t, 0)
	f.h.AddCorpseQuestDrop(f.npc.ServerID, f.npc.DeathTime.Add(-60e9), f.dropOf(f.bait), false)
	f.h.OpenCorpse(f.sess, f.npc)
	if n := lootCount(t, f.sent()[0]); n != 0 {
		t.Fatalf("an earlier death's drop shows: %d records", n)
	}
	f.h.AddCorpseQuestDrop(f.npc.ServerID, f.npc.DeathTime, f.dropOf(f.bait), false)
	f.h.AddCorpseQuestDrop(f.npc.ServerID, f.npc.DeathTime, f.dropOf(f.bait), false)
	f.h.OpenCorpse(f.sess, f.npc)
	got := f.sent()
	if n := lootCount(t, got[0]); n != 1 {
		t.Fatalf("two drops of one item are %d records, want one stack", n)
	}
	f.lies = false // the World takes it away, then tells
	f.h.CorpsesGone([]entity.EntityID{f.npc.ServerID})
	if f.h.loots().drops[f.npc.ServerID] != nil {
		t.Fatal("a gone corpse's drops are remembered")
	}
}

// A shared drop (a season's token) is the kill group's, not one character's
// (2026-11-16: "lootable by anyone with kill credit, not a specific
// player. This is crushing multiboxers"): two credited characters' tokens are
// one stack on the corpse, listed after its own items and beside a loot
// step's drop; one character takes the whole stack, the other sees it gone; one
// outside the kill group still may not open the corpse; and the corpse goes
// with the last of its items and drops taken.
func TestASharedDropIsTheKillGroups(t *testing.T) {
	r := newRightsRig(t, 1)
	first := r.player.CharServerID
	second := first + 100 // the same player's other window
	r.h.heardKillRight(entity.KillCredit{NPCID: r.npc.ServerID, Died: r.npc.DeathTime,
		Players: []entity.KillPlayer{{ServerID: first, Name: "First"}, {ServerID: second, Name: "Second"}}})
	r.h.AddSharedDrop(r.npc.ServerID, r.npc.DeathTime, r.dropOf(r.bait)) // the first's roll
	r.h.AddSharedDrop(r.npc.ServerID, r.npc.DeathTime, r.dropOf(r.bait)) // the second's
	r.h.AddCorpseQuestDrop(r.npc.ServerID, r.npc.DeathTime, r.dropOf(r.sword), false)

	r.h.OpenCorpse(r.other, r.npc)
	if got := why(r.other); got != lootAnotherOwner {
		t.Fatalf("an outsider's opening: 0x0085 %d, want %d", got, lootAnotherOwner)
	}

	// the second character takes both tokens: they are the second record, one stack
	r.player.CharServerID = second
	r.h.OpenCorpse(r.sess, r.npc)
	if n := lootCount(t, r.sent()[0]); n != 3 {
		t.Fatalf("the second character sees %d records, want the corpse's 1, the tokens and the quest drop", n)
	}
	r.send(protocol.OpcodeClientLoot, func(w *buffer.Writer) { w.WriteUint32(1); w.WriteUint32(2) })
	r.sent()
	if r.heldOf(r.bait) != 2 {
		t.Fatalf("the second character holds %d tokens, want both", r.heldOf(r.bait))
	}
	r.h.HandleLootClose(r.sess, nil)
	r.sent()

	// the first sees no token left, and the quest drop, after the corpse's item
	r.player.CharServerID = first
	r.sess.SetInventoryList(newInvList(nil))
	r.h.OpenCorpse(r.sess, r.npc)
	if n := lootCount(t, r.sent()[0]); n != 2 {
		t.Fatalf("the first character sees %d records, want the corpse's 1 and the quest drop", n)
	}
	r.send(protocol.OpcodeClientLoot, func(w *buffer.Writer) { w.WriteUint32(1); w.WriteUint32(1) })
	r.sent()
	if r.heldOf(r.bait) != 0 || r.heldOf(r.sword) != 1 {
		t.Fatalf("the first character holds bait %d sword %d, want the quest drop alone", r.heldOf(r.bait), r.heldOf(r.sword))
	}
	if len(r.cleared) != 0 {
		t.Fatal("the corpse went with its own item on it")
	}
	r.send(protocol.OpcodeLootTakeAll, nil)
	r.sent()
	if len(r.cleared) != 1 {
		t.Fatalf("everything taken, the corpse did not go: cleared %v", r.cleared)
	}
}

// The control: a shared drop left on the corpse keeps it, and the take of a
// loot step's drop after it takes that one (the positions: the corpse's items,
// then its drops in order).
func TestASharedDropKeepsTheCorpse(t *testing.T) {
	f := newCorpseFixture(t, 0)
	f.h.AddSharedDrop(f.npc.ServerID, f.npc.DeathTime, f.dropOf(f.bait))
	f.h.AddCorpseQuestDrop(f.npc.ServerID, f.npc.DeathTime, f.dropOf(f.sword), false)
	f.h.OpenCorpse(f.sess, f.npc)
	if n := lootCount(t, f.sent()[0]); n != 2 {
		t.Fatalf("the looter sees %d records, want the token and the quest drop", n)
	}
	f.send(protocol.OpcodeClientLoot, func(w *buffer.Writer) { w.WriteUint32(1); w.WriteUint32(1) })
	got := f.sent()
	if f.heldOf(f.sword) != 1 || f.heldOf(f.bait) != 0 {
		t.Fatalf("the second record taken: sword %d bait %d, want the quest drop", f.heldOf(f.sword), f.heldOf(f.bait))
	}
	// the token left: the take answered in place (0x0019 slot 1, petition 2616),
	// the client's corpse the token alone as the server's view is
	if opOf(got[0]) != protocol.OpcodeClientLoot || got[0][2] != 1 {
		t.Fatalf("after the quest drop: %s, want 0x0019 for slot 1", ops(got))
	}
	f.send(protocol.OpcodeClientCloseLoot, nil)
	f.sent()
	if len(f.cleared) != 0 {
		t.Fatal("the corpse went with a token on it")
	}
}

// heldOf is how many of a pattern the fixture's character holds.
func (f *corpseFixture) heldOf(pattern int) int {
	f.t.Helper()
	var n int
	f.db.QueryRow(`SELECT COALESCE(SUM(stackleft), 0) FROM charinventory WHERE serverid = ? AND patternid = ?`,
		f.player.CharServerID, pattern).Scan(&n)
	return n
}

// A drop ahead of its step (questpreloot.go) keeps no corpse past aheadKeep (Live
// petition 5118, a player: ant soldiers lay on, empty to their killer, holding Ant
// Chitin dropped ahead for his other characters): the corpse's own item taken
// after the keep, the corpse goes at the close with the drop ahead left on it.
func TestADropAheadKeepsNoCorpse(t *testing.T) {
	f := newCorpseFixture(t, 1)
	f.h.lootNow = func() time.Time { return f.npc.DeathTime.Add(aheadKeep + time.Second) }
	f.h.AddCorpseQuestDrop(f.npc.ServerID, f.npc.DeathTime, f.dropOf(f.bait), true)
	f.h.OpenCorpse(f.sess, f.npc)
	if n := lootCount(t, f.sent()[0]); n != 2 {
		t.Fatalf("the looter sees %d records, want its corpse's 1 and the drop ahead", n)
	}
	f.send(protocol.OpcodeClientLoot, func(w *buffer.Writer) { w.WriteUint32(0); w.WriteUint32(1) })
	f.send(protocol.OpcodeClientCloseLoot, nil)
	f.sent()
	if len(f.cleared) != 1 {
		t.Fatalf("emptied but for a drop ahead, the corpse did not go: cleared %v", f.cleared)
	}
}

// The control: a drop ahead is taken while the corpse lies, by a take-all as any item.
func TestADropAheadIsTakenWhileTheCorpseLies(t *testing.T) {
	f := newCorpseFixture(t, 1)
	f.h.AddCorpseQuestDrop(f.npc.ServerID, f.npc.DeathTime, f.dropOf(f.bait), true)
	f.h.OpenCorpse(f.sess, f.npc)
	if n := lootCount(t, f.sent()[0]); n != 2 {
		t.Fatalf("the looter sees %d records, want its corpse's 1 and the drop ahead", n)
	}
	f.send(protocol.OpcodeLootTakeAll, nil)
	f.sent()
	if f.heldOf(f.bait) != 1 || len(f.cleared) != 1 {
		t.Fatalf("the drop ahead not taken: bait %d, cleared %v", f.heldOf(f.bait), f.cleared)
	}
}

// Within aheadKeep of the death a drop ahead keeps the corpse (Live petitions 5337,
// 5340, 5347: a corpse went before the rest of its group came to it): the looter's
// window closes with the drop left and the corpse lies for the other character, who
// sees it; past the keep, closed with none taken, it goes at the sweep.
func TestADropAheadKeepsTheCorpseAWhile(t *testing.T) {
	f := newCorpseFixture(t, 1)
	now := f.npc.DeathTime.Add(10 * time.Second)
	f.h.lootNow = func() time.Time { return now }
	other := uint32(f.charSID + 100)
	f.h.AddCorpseQuestDrop(f.npc.ServerID, f.npc.DeathTime, f.dropOf(f.bait), true)
	f.h.OpenCorpse(f.sess, f.npc)
	f.sent()
	f.send(protocol.OpcodeClientLoot, func(w *buffer.Writer) { w.WriteUint32(0); w.WriteUint32(1) })
	f.send(protocol.OpcodeClientCloseLoot, nil)
	f.sent()
	if len(f.cleared) != 0 {
		t.Fatalf("the corpse went at once with a drop ahead on it: cleared %v", f.cleared)
	}
	ls := f.h.loots()
	ls.mu.Lock()
	f.h.sweepAheadLocked(ls, f.npc.ServerID, f.npc.DeathTime, now)
	ls.mu.Unlock()
	if len(f.cleared) != 0 {
		t.Fatal("swept inside the keep")
	}
	if v := ls.viewLocked(f.npc.ServerID, ls.corpses[f.npc.ServerID], other); len(v) != 1 {
		t.Fatalf("the other character sees %d records, want the drop ahead", len(v))
	}
	now = f.npc.DeathTime.Add(aheadKeep + time.Second)
	ls.mu.Lock()
	f.h.sweepAheadLocked(ls, f.npc.ServerID, f.npc.DeathTime, now)
	ls.mu.Unlock()
	if len(f.cleared) != 1 {
		t.Fatalf("past the keep the corpse with only a drop ahead on it did not go: cleared %v", f.cleared)
	}
}

// A drop ahead left on the corpse keeps it when the window closes
// (Heirloom petition 2469: a corpse whose only loot was the SK exemplar's skull
// rotted the moment its window closed), until the keep's end.
func TestADropAheadLeftKeepsTheCorpse(t *testing.T) {
	f := newCorpseFixture(t, 0)
	now := f.npc.DeathTime.Add(5 * time.Second)
	f.h.lootNow = func() time.Time { return now }
	f.h.AddCorpseQuestDrop(f.npc.ServerID, f.npc.DeathTime, f.dropOf(f.bait), true)
	f.h.OpenCorpse(f.sess, f.npc)
	if n := lootCount(t, f.sent()[0]); n != 1 {
		t.Fatalf("the looter sees %d records, want its drop ahead", n)
	}
	f.send(protocol.OpcodeClientCloseLoot, nil)
	f.sent()
	if len(f.cleared) != 0 {
		t.Fatal("the corpse rotted at the close with the looter's drop ahead on it")
	}
	f.h.OpenCorpse(f.sess, f.npc)
	if n := lootCount(t, f.sent()[0]); n != 1 {
		t.Fatalf("opened again: %d records, want the drop ahead", n)
	}
	f.send(protocol.OpcodeClientLoot, func(w *buffer.Writer) { w.WriteUint32(0); w.WriteUint32(1) })
	f.sent()
	if f.heldOf(f.bait) != 1 || len(f.cleared) != 1 {
		t.Fatalf("taken: bait %d, cleared %v; want it held and the corpse gone", f.heldOf(f.bait), f.cleared)
	}
	// past the keep, a close leaves no corpse for a drop ahead alone (5118)
	g := newCorpseFixture(t, 0)
	g.h.lootNow = func() time.Time { return g.npc.DeathTime.Add(aheadKeep) }
	g.h.AddCorpseQuestDrop(g.npc.ServerID, g.npc.DeathTime, g.dropOf(g.bait), true)
	g.h.OpenCorpse(g.sess, g.npc)
	g.sent()
	g.send(protocol.OpcodeClientCloseLoot, nil)
	g.sent()
	if len(g.cleared) != 1 {
		t.Fatal("past the keep a closed corpse with only a drop ahead on it stayed")
	}
}

// A kill's quest drops come from the quests' queue, after the death (Heirloom
// petition 2833, 2026-11-24: a corpse opened and emptied in the two seconds
// before its quest ring was placed went, and the ring with it). While the kill
// waits (QuestDropsPending) the emptied corpse stays and its window waits; the
// drop placed (QuestDropsPlaced), the window shows it, it is taken, and the
// corpse goes then. The control: a kill the quests have worked goes at once.
func TestACorpseWaitsForItsQuestDrops(t *testing.T) {
	f := newCorpseFixture(t, 1)
	f.h.lootNow = func() time.Time { return f.npc.DeathTime.Add(2 * time.Second) }
	f.h.QuestDropsPending(f.npc.ServerID, f.npc.DeathTime) // heard: the queue not yet worked

	f.h.OpenCorpse(f.sess, f.npc)
	if n := lootCount(t, f.sent()[0]); n != 1 {
		t.Fatalf("the looter sees %d records, want the corpse's 1", n)
	}
	f.send(protocol.OpcodeLootTakeAll, nil) // emptied before the drop is placed
	f.sent()
	if f.heldOf(f.sword) != 1 {
		t.Fatalf("the corpse's item not taken: %d", f.heldOf(f.sword))
	}
	if len(f.cleared) != 0 {
		t.Fatal("the corpse went with its kill's quest drops still to come")
	}

	// the quests work the kill: the ring on the corpse, and no window opened on
	// the looter, whose window the Take all closed (Heirloom petition 2980: it
	// came back seconds later on a player who had walked on)
	f.h.AddCorpseQuestDrop(f.npc.ServerID, f.npc.DeathTime, f.dropOf(f.bait), true)
	f.h.QuestDropsPlaced(f.npc.ServerID, f.npc.DeathTime)
	if got := f.sent(); len(got) != 0 {
		t.Fatalf("the drop placed: %s sent to a looter whose window was closed, want nothing", ops(got))
	}
	if len(f.cleared) != 0 {
		t.Fatal("the corpse went with its quest drop on it")
	}
	// opened again, the drop is there
	f.h.OpenCorpse(f.sess, f.npc)
	if n := lootCount(t, f.sent()[0]); n != 1 {
		t.Fatalf("opened again, the corpse shows %d records, want the drop", n)
	}
	f.send(protocol.OpcodeLootTakeAll, nil)
	f.sent()
	if f.heldOf(f.bait) != 1 {
		t.Fatalf("the quest drop not looted: %d", f.heldOf(f.bait))
	}
	if len(f.cleared) != 1 {
		t.Fatalf("everything taken, the corpse did not go: cleared %v", f.cleared)
	}

	// the control: no kill waiting, an emptied corpse goes at once
	g := newCorpseFixture(t, 1)
	g.h.lootNow = func() time.Time { return g.npc.DeathTime.Add(2 * time.Second) }
	g.h.QuestDropsPending(g.npc.ServerID, g.npc.DeathTime)
	g.h.QuestDropsPlaced(g.npc.ServerID, g.npc.DeathTime) // worked before the opening: nothing dropped
	g.h.OpenCorpse(g.sess, g.npc)
	g.sent()
	g.send(protocol.OpcodeLootTakeAll, nil)
	g.sent()
	if len(g.cleared) != 1 {
		t.Fatalf("worked and emptied, the corpse did not go: cleared %v", g.cleared)
	}
}

// A corpse closed empty while its kill waits lies on; the kill worked with no
// drop for it, it goes then (QuestDropsPlaced), and a waiting kill keeps no
// corpse past questPendingHold.
func TestACorpseClosedWhileItsKillWaitsGoesWhenWorked(t *testing.T) {
	f := newCorpseFixture(t, 1)
	now := f.npc.DeathTime.Add(time.Second)
	f.h.lootNow = func() time.Time { return now }
	f.h.QuestDropsPending(f.npc.ServerID, f.npc.DeathTime)
	f.h.OpenCorpse(f.sess, f.npc)
	f.send(protocol.OpcodeLootTakeAll, nil)
	f.send(protocol.OpcodeClientCloseLoot, nil)
	f.sent()
	if len(f.cleared) != 0 {
		t.Fatal("closed empty, the corpse went with its kill still waiting")
	}
	f.h.QuestDropsPlaced(f.npc.ServerID, f.npc.DeathTime)
	if len(f.cleared) != 1 {
		t.Fatalf("the kill worked with nothing for it, the corpse did not go: cleared %v", f.cleared)
	}

	g := newCorpseFixture(t, 1)
	g.h.lootNow = func() time.Time { return g.npc.DeathTime.Add(questPendingHold + time.Second) }
	g.h.QuestDropsPending(g.npc.ServerID, g.npc.DeathTime) // never worked (an engine stopped)
	g.h.OpenCorpse(g.sess, g.npc)
	g.send(protocol.OpcodeLootTakeAll, nil)
	g.sent()
	if len(g.cleared) != 1 {
		t.Fatalf("past the hold, the emptied corpse did not go: cleared %v", g.cleared)
	}
}

// Heirloom petitions 2980 and 2981 (2026-11-25, Matonxwiz in Guk): with the
// quests' queue behind, a fungal's Flavored Mushroom and the Elder Froglok Guk
// Diviner's second page of pardon came onto their corpses one to ten seconds
// after the windows opened, the windows sent again then. A corpse whose kill
// waits in the queue now has it worked as it opens (workKill): the first window
// lists the quest drop, and nothing is sent after. The control: a kill worked
// already is not worked again.
func TestACorpseOpensWithItsQuestDropsOnIt(t *testing.T) {
	f := newCorpseFixture(t, 1)
	f.h.lootNow = func() time.Time { return f.npc.DeathTime.Add(time.Second) }
	worked := 0
	f.h.workKill = func(id entity.EntityID, died time.Time) {
		worked++
		f.h.AddCorpseQuestDrop(id, died, f.dropOf(f.bait), true)
		f.h.QuestDropsPlaced(id, died)
	}
	f.h.QuestDropsPending(f.npc.ServerID, f.npc.DeathTime) // the kill in the queue
	f.h.OpenCorpse(f.sess, f.npc)
	got := f.sent()
	if worked != 1 || len(got) != 1 || opOf(got[0]) != protocol.OpcodeLoot {
		t.Fatalf("opened: worked %d, sent %s; want the kill worked and one window", worked, ops(got))
	}
	if n := lootCount(t, got[0]); n != 2 {
		t.Fatalf("the window opened with %d records, want the corpse's 1 and the quest drop", n)
	}
	f.send(protocol.OpcodeClientCloseLoot, nil)
	f.sent()
	f.h.OpenCorpse(f.sess, f.npc)
	if worked != 1 {
		t.Fatalf("opened again, the kill was worked %d times", worked)
	}
	if n := lootCount(t, f.sent()[0]); n != 2 {
		t.Fatalf("opened again, %d records, want 2", n)
	}
}

// The quests' queue and a corpse's opening work a kill once between them,
// whichever comes first (workKill): the queue skips one an opening worked.
func TestAQueuedKillIsWorkedOnce(t *testing.T) {
	q := &QuestEngine{}
	died := time.Now()
	k := entity.KillCredit{NPCID: 77, Died: died, NPCName: "fungal adept"}
	var pend, placed int
	q.pending = func(entity.EntityID, time.Time) { pend++ }
	q.placed = func(entity.EntityID, time.Time) { placed++ }
	q.kills = newKillQueue("Quests")
	q.heardKill(k)
	if pend != 1 || q.kills.waiting() != 1 {
		t.Fatalf("heard: pending %d, queue %d; want 1 and 1", pend, q.kills.waiting())
	}
	if !q.workKill(77, died) || placed != 1 {
		t.Fatalf("the opening did not work the queued kill (placed %d)", placed)
	}
	if k, _ := q.kills.take(); q.workKill(k.NPCID, died) || placed != 1 {
		t.Fatalf("the queue worked the kill again (placed %d)", placed)
	}
	if q.workKill(78, died) {
		t.Fatal("a kill never queued was worked")
	}
}

// Live petition 5723 (2026-11-29, Wreckage): an empty corpse lay on after Take
// all, gone only when opened again half a minute after the kill. The quests' queue
// (run) took the kill between heardKill's send and its pending mark, worked it,
// and told the loot (placed) before the loot was told it waited (pending): the
// mark then held the corpse, emptied or not, for questPendingHold, with nothing to
// lift it. The queue here takes the kill at the worst moment, inside the pending
// hook where the send came first; the corpse must still go at its emptying.
func TestAKillWorkedAheadOfItsPendingMarkKeepsNoCorpse(t *testing.T) {
	f := newCorpseFixture(t, 1)
	f.h.lootNow = func() time.Time { return f.npc.DeathTime.Add(time.Second) }
	q := &QuestEngine{kills: newKillQueue("Quests")}
	runQueue := func() { // run: the queue's goroutine, each kill in it worked
		q.kills.drain(func(k entity.KillCredit) { q.workKill(k.NPCID, k.Died) })
	}
	q.pending = func(id entity.EntityID, died time.Time) {
		runQueue() // the queue's goroutine gets in first, where it can
		f.h.QuestDropsPending(id, died)
	}
	q.placed = f.h.QuestDropsPlaced
	f.h.workKill = q.WorkKill
	q.heardKill(entity.KillCredit{NPCID: f.npc.ServerID, Died: f.npc.DeathTime, NPCName: f.npc.Name})
	runQueue() // and where it cannot, after

	f.h.OpenCorpse(f.sess, f.npc)
	f.send(protocol.OpcodeLootTakeAll, nil)
	f.sent()
	if f.heldOf(f.sword) != 1 {
		t.Fatalf("the corpse's item not taken: %d", f.heldOf(f.sword))
	}
	if len(f.cleared) != 1 {
		t.Fatalf("its kill worked and the corpse emptied, it lay on: cleared %v", f.cleared)
	}
}

// Slagbreath 2026-12-27: the quest worker's passes wait for the World's lock on
// a busy server, and the kills heard meanwhile filled the queue and were
// dropped. The kills waiting are worked between the passes, not only once they
// are all done.
func TestKillsWaitingAreWorkedBetweenPasses(t *testing.T) {
	q := &QuestEngine{kills: newKillQueue("Quests")}
	placed := 0
	q.placed = func(entity.EntityID, time.Time) { placed++ }
	q.passes(
		func() {
			q.heardKill(entity.KillCredit{NPCID: 77, Died: time.Now(), NPCName: "a gharial"})
		},
		func() {
			if placed != 1 || q.kills.waiting() != 0 {
				t.Fatalf("the kill waited for the passes to end: worked %d, queued %d", placed, q.kills.waiting())
			}
		},
	)
}
