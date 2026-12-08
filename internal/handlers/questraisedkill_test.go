package handlers

import (
	"fmt"
	"testing"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
)

// The Greyvax vampires as quest spawns (board 3039, 2026-12-08): a quest whose
// kill steps each raise their creature, one set for a group, at its original's
// place, the originals standing out of the world; their kills hand over the
// step's blood or journal, and the last step hands them in at the giver.

const greyvaxQuest = 3039

// greyvaxFixture is the quest, its giver beside the player (the object id the
// session knows him by) and its two items: Randarith's blood and the journal.
func greyvaxFixture(t *testing.T) (f *questFixture, giver uint32, blood, journal int) {
	t.Helper()
	f = newQuestFixture(t)
	f.tw.p.HP, f.tw.p.MaxHP = 100, 100
	blood = f.pattern("Randerith's blood", 1)
	journal = f.pattern("Quil`Eyne's Journal", 1)
	for _, n := range []*entity.NPC{
		{ServerID: 122679, Name: "Randarith", Level: 63, HP: 100, MaxHP: 100, SpawnX: 25503, SpawnY: 54, SpawnZ: 15725},
		{ServerID: 122681, Name: "Quil'Eyne", Level: 65, HP: 100, MaxHP: 100, SpawnX: 25503, SpawnY: 54, SpawnZ: 15825},
	} {
		n.X, n.Y, n.Z = n.SpawnX, n.SpawnY, n.SpawnZ
		f.tw.w.NPCs[n.ServerID] = n
		f.tw.w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
	}
	f.tw.w.SetSpawnOnly(map[string]bool{database.NPCClassKey("Randarith"): true, database.NPCClassKey("Quil'Eyne"): true})
	giver = f.tw.add(2, &entity.NPC{ServerID: 104753, Name: "Gelledyn", SpawnX: 25403.5, SpawnY: 54.1, SpawnZ: 15725.5})
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, minlevel, maxlevel, classes, offer, accept, decline, started)
		VALUES (?, 'The Vampires of Greyvax', 1, 'Gelledyn', 1, 70, '10', 'Gelledyn: Bring me their blood.', 'I will.', 'Not now.', 'Gelledyn: Go.')`, greyvaxQuest)
	spawn := func(npc string, x, z float32) string {
		return fmt.Sprintf(`[{"on":"start","do":"spawn","npc":%q,"group":true,"minutes":60,"world":0,"x":%g,"y":54,"z":%g}]`, npc, x, z)
	}
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, count, journal, rewarditems, events) VALUES (?, 1, 'kill', 'Randarith', 1, 'Kill Randarith.', ?, ?)`,
		greyvaxQuest, fmt.Sprint(blood), spawn("Randarith", 25503, 15725))
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, count, journal, rewarditems, events) VALUES (?, 2, 'kill', 'Quil''Eyne', 1, 'Kill Quil''Eyne.', ?, ?)`,
		greyvaxQuest, fmt.Sprint(journal), spawn("Quil'Eyne", 25503, 15825))
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, items, journal) VALUES (?, 3, 'give', 'Gelledyn', ?, 'Bring them to Gelledyn.')`,
		greyvaxQuest, fmt.Sprintf("%d, %d", blood, journal))
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	return f, giver, blood, journal
}

// take is the player taking the quest at its giver.
func (f *questFixture) take(giver uint32) []string {
	f.t.Helper()
	f.msgs()
	f.tw.talk(giver)
	f.tw.pick(boxID(f.msgs()), 0)
	return f.msgs()
}

// giveUp is the player's own delete of the quest's journal line (0x007D).
func (f *questFixture) giveUp(quest int) {
	f.t.Helper()
	token, _ := f.journal()
	f.qe.mu.Lock()
	idx := f.qe.charLocked(f.sid).index(quest)
	f.qe.mu.Unlock()
	if idx < 0 {
		f.t.Fatalf("quest %d is not in the journal", quest)
	}
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeDeleteQuest)
	msg.SetData(build(protocol.OpcodeDeleteQuest, 16, func(w *buffer.Writer) {
		w.WriteUint32(token)
		w.Write7BitEncodedInt64(int64(idx))
	})[2:])
	if err := f.qe.HandleDrop(f.tw.s, msg); err != nil {
		f.t.Fatal(err)
	}
	f.msgs()
}

// relog is the character's quests read again from the database, as at a login.
func (f *questFixture) relog() {
	f.qe.mu.Lock()
	delete(f.qe.chars, f.sid)
	f.qe.mu.Unlock()
}

// liveRaised is the quest spawns of a name that are alive.
func (f *questFixture) liveRaised(name string) []*entity.NPC {
	var out []*entity.NPC
	for _, c := range f.questCopies() {
		if c.Name == name && !c.Dead {
			out = append(out, c)
		}
	}
	return out
}

// killBy is a kill of an NPC credited to players other than the fixture's
// character (the fixture's own listed in ids by f.sid).
func (f *questFixture) killBy(name string, npc entity.EntityID, ids ...uint32) {
	k := entity.KillCredit{NPCName: name, NPCID: npc, Died: time.Now()}
	for _, id := range ids {
		kp := entity.KillPlayer{ServerID: id, Name: fmt.Sprintf("Player%d", id)}
		if id == f.sid {
			kp.Session, kp.Name = f.tw.s, "Talker"
		}
		k.Players = append(k.Players, kp)
	}
	f.qe.killed(k)
}

// stepOf is a character's step and count of a quest (-1, 0: no row).
func (f *questFixture) stepOf(id uint32, quest int) (int, int) {
	f.qe.mu.Lock()
	defer f.qe.mu.Unlock()
	if cq := f.qe.charLocked(id).quests[quest]; cq != nil {
		return cq.Step, cq.Count
	}
	return -1, 0
}

// A raised creature killed by others while the one it was raised for stood out
// of the kill's reach still counts for that one: its step is done, its reward
// given, and coming back to the original raises nothing (before, the step stayed
// and the creature came again once its corpse went: board 3039). The control: a
// kill of the same name that is no spawn raised for the player counts for nothing.
func TestARaisedCreaturesKillCountsForTheOneItWasRaisedFor(t *testing.T) {
	f, giver, blood, _ := greyvaxFixture(t)
	f.take(giver)
	raised := f.liveRaised("Randarith")
	if len(raised) != 1 {
		t.Fatalf("%d Randariths raised on taking the quest, want one", len(raised))
	}
	f.killBy("Randarith", 5555, 900001) // another Randarith, not raised for the player
	if s, n := f.progress(greyvaxQuest); s != 1 || n != 0 {
		t.Fatalf("a Randarith raised for no one moved the quest to step %d (%d)", s, n)
	}

	r := raised[0]
	r.Dead, r.HP = true, 0
	f.killBy("Randarith", r.ServerID, 900001) // the group killed it; the player stood far off
	if s, _ := f.progress(greyvaxQuest); s != 2 {
		t.Fatalf("the Randarith raised for the player killed out of its reach: the quest is at step %d, want 2", s)
	}
	if f.held(blood) != 1 {
		t.Fatalf("the step's blood: %d held, want 1", f.held(blood))
	}
	f.at(25503, 15725) // beside Randarith's original: a lost spawn of a step to do would come again
	f.qe.respawnLost()
	if n := len(f.liveRaised("Randarith")); n != 0 {
		t.Fatalf("%d Randariths raised again after his kill, want none", n)
	}
	if n := len(f.liveRaised("Quil'Eyne")); n != 1 {
		t.Fatalf("%d Quil'Eynes raised by step 2, want one", n)
	}
}

// A group spawn's kill counts too for the raiser's group mates on a step it
// raises, wherever they stand (the mate here not in the world: its count is
// kept, the step done when it comes in); a player on the step not in the group
// does not count it, and nor does a mate whose step raises the creature for itself
// alone (no group spawn).
func TestAGroupSpawnsKillCountsForTheRaisersMates(t *testing.T) {
	f, giver, _, _ := greyvaxFixture(t)
	mate := &entity.Player{ServerID: 2009, CharServerID: f.sid + 1000, Name: "Mate"}
	stranger := f.sid + 2000
	f.qe.mates = func(*entity.Player) []*entity.Player { return []*entity.Player{f.tw.p, mate} }
	for _, id := range []uint32{mate.CharServerID, stranger} {
		f.exec(`INSERT INTO charquests (serverid, questid, step, slot) VALUES (?, ?, 1, 1)`, id, greyvaxQuest)
	}
	f.take(giver)
	raised := f.liveRaised("Randarith")
	if len(raised) != 1 {
		t.Fatalf("%d Randariths raised, want one", len(raised))
	}
	raised[0].Dead = true
	f.killBy("Randarith", raised[0].ServerID, f.sid) // the raiser in reach, its mate not
	if s, _ := f.progress(greyvaxQuest); s != 2 {
		t.Fatalf("the raiser is at step %d, want 2", s)
	}
	if s, n := f.stepOf(mate.CharServerID, greyvaxQuest); s != 1 || n != 1 {
		t.Fatalf("the mate out of reach: step %d, count %d; want step 1 counted 1 (done when it comes in)", s, n)
	}
	if s, n := f.stepOf(stranger, greyvaxQuest); s != 1 || n != 0 {
		t.Fatalf("a player not in the group: step %d, count %d; want 1, 0", s, n)
	}

	// the step not a group's: the raiser's own kill counts, a mate's does not
	f.exec(`UPDATE queststeps SET events = replace(events, '"group":true,', '') WHERE questid = ?`, greyvaxQuest)
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	// step 2 started again: its Quil'Eyne raised anew, for the raiser alone
	if _, err := f.qe.SetCharacterQuest(f.sid, greyvaxQuest, QuestSetStep, 2); err != nil {
		t.Fatal(err)
	}
	quil := f.liveRaised("Quil'Eyne")
	if len(quil) != 1 {
		t.Fatalf("%d Quil'Eynes raised, want one", len(quil))
	}
	f.exec(`UPDATE charquests SET step = 2, count = 0 WHERE serverid = ? AND questid = ?`, mate.CharServerID, greyvaxQuest)
	f.qe.ReloadCharacter(mate.CharServerID)
	quil[0].Dead = true
	f.killBy("Quil'Eyne", quil[0].ServerID, 900001)
	if s, _ := f.progress(greyvaxQuest); s != 3 {
		t.Fatalf("the raiser of a spawn not a group's: step %d, want 3", s)
	}
	if s, n := f.stepOf(mate.CharServerID, greyvaxQuest); s != 2 || n != 0 {
		t.Fatalf("a mate, the spawn not a group's: step %d, count %d; want 2, 0", s, n)
	}
}
