package handlers

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// lootDrop is one drop the engine handed the corpse windows: its corpse, whether it
// dropped with no player of the kill on its step (ahead), and its item.
type lootDrop struct {
	npc     entity.EntityID
	ahead   bool
	pattern int
}

// lootQuest is a loot step (two of an item off "orc pawn" at half a chance)
// then a talk to Malsis, given to the fixture's character; the engine's drops
// recorded and its draws taken in turn from rolls.
func lootQuest(f *questFixture, item int, rolls ...float64) *[]lootDrop {
	f.t.Helper()
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (60, 'Belts', 1, 'Malsis')`)
	f.exec(fmt.Sprintf(`INSERT INTO queststeps (questid, step, kind, target, items, count, chance, journal)
		VALUES (60, 1, 'loot', 'Orc Pawn', '%d', 2, 0.5, 'Bring back two belts.')`, item))
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (60, 2, 'talk', 'Malsis', 'Return to Malsis.')`)
	f.qe.Reload()
	var drops []lootDrop
	f.qe.drop = func(npc entity.EntityID, _ time.Time, rec database.CharInventoryEntry, ahead bool) {
		drops = append(drops, lootDrop{npc, ahead, rec.Pattern.PatternID})
	}
	f.qe.roll = func() float64 {
		if len(rolls) == 0 {
			return 0.99
		}
		r := rolls[0]
		rolls = rolls[1:]
		return r
	}
	return &drops
}

// killFor is a kill of name credited to the fixture's character.
func (f *questFixture) killFor(name string, npc entity.EntityID) {
	f.qe.killed(entity.KillCredit{NPCName: name, NPCSpawn: npc, NPCID: npc, Died: time.Now(),
		Players: []entity.KillPlayer{{Session: f.tw.s, ServerID: f.sid, Name: "Talker"}}})
}

// A loot step's creature drops its item on its corpse at the step's chance and only off its
// creature; a kill credited to a character not on the quest drops it too (the owner,
// 2026-11-21: "players dont need to be on a quest to obtain a quest drop"), and after the
// step is done. Taking the items counts them, and the last one needed does the step.
func TestALootStepDropsItsItemAtItsChance(t *testing.T) {
	f := newQuestFixture(t)
	belt := f.pattern("slashed belt", 20)
	drops := lootQuest(f, belt, 0.7, 0.2, 0.1, 0.1, 0.1)
	if _, err := f.qe.SetCharacterQuest(f.sid, 60, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	f.msgs()

	f.killFor("a bat", 801)
	if len(*drops) != 0 {
		t.Fatalf("a bat dropped a belt: %v", *drops)
	}
	f.killFor("Orc Pawn", 802) // 0.7: no drop at 0.5
	if len(*drops) != 0 {
		t.Fatalf("a draw above the chance dropped: %v", *drops)
	}
	f.killFor("orc pawn", 803) // 0.2: a drop
	if len(*drops) != 1 || (*drops)[0] != (lootDrop{803, false, belt}) {
		t.Fatalf("the drops: %v, want the belt on 803 for the character", *drops)
	}
	// a kill credited to another character, not on the quest: the belt drops on its corpse
	// all the same (0.1), one that keeps the corpse only a while (ahead)
	f.qe.killed(entity.KillCredit{NPCName: "Orc Pawn", NPCID: 804, Died: time.Now(),
		Players: []entity.KillPlayer{{ServerID: f.sid + 50, Name: "Other"}}})
	if len(*drops) != 2 || (*drops)[1] != (lootDrop{804, true, belt}) {
		t.Fatalf("a kill by a character not on the quest: %v, want the belt on 804", *drops)
	}
	*drops = (*drops)[:1]

	// taken: the count said; the second does the step
	f.qe.Looted(f.tw.s, f.tw.p, belt, 1)
	f.want(f.msgs(), "chat:slashed belt: 1 of 2.")
	f.qe.Looted(f.tw.s, f.tw.p, f.bone, 1) // another item: nothing
	if m := f.msgs(); len(m) != 0 {
		t.Errorf("another item counted: %q", m)
	}
	f.killFor("Orc Pawn", 806) // 0.1: one of two taken, so another drops
	if len(*drops) != 2 {
		t.Fatalf("one of two taken, the next kill dropped nothing: %v", *drops)
	}
	f.qe.Looted(f.tw.s, f.tw.p, belt, 1)
	f.want(f.msgs(), "drop:0", "add:Return to Malsis.")
	if s, _ := f.progress(60); s != 2 {
		t.Fatalf("two belts held, the step is %d", s)
	}
	// the step done, the belt drops all the same (0.1), for anyone
	f.killFor("Orc Pawn", 805)
	if len(*drops) != 3 || (*drops)[2] != (lootDrop{805, true, belt}) {
		t.Errorf("after the step: %v, want the belt on 805", *drops)
	}
}

// A loot step counts what is taken while it is the step to do, and what the pack holds
// when it becomes the step to do (questpreloot.go, the owner's "allow pre-looting for all
// quests"): one belt held before the quest counts at once (1 of 2); one taken on the step
// does it. The count outlives the engine.
func TestALootStepCountsWhatIsTakenOnIt(t *testing.T) {
	f := newQuestFixture(t)
	belt := f.pattern("slashed belt", 20)
	lootQuest(f, belt)
	f.own(belt, 1)
	f.qe.Looted(f.tw.s, f.tw.p, belt, 1) // before the quest: not counted as a take
	if _, err := f.qe.SetCharacterQuest(f.sid, 60, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	if s, _ := f.progress(60); s != 1 {
		t.Fatalf("one belt held before it, the step is %d, want 1", s)
	}
	f.msgs()
	again, err := NewQuestEngine(f.db, f.tw.w, f.tw.mgr, f.inv, nil)
	if err != nil {
		t.Fatal(err)
	}
	again.items = f.qe.items
	if got := again.CharacterQuests(f.sid); len(got) != 1 || got[0].Count != 1 {
		t.Fatalf("after a restart: %+v, want the one held counted", got)
	}
	f.qe.Looted(f.tw.s, f.tw.p, belt, 1)
	if s, _ := f.progress(60); s != 2 {
		t.Fatalf("one held and one taken on the step, it is %d, want 2", s)
	}
}

// The events in their places and order: the quest's on taking it after the
// giver's words, its first step's start after them; the step's done after its
// words and rewards, then the quest's finish. A popup is a box with one
// answer, which changes nothing.
func TestQuestEventsInTheirOrder(t *testing.T) {
	f := newQuestFixture(t)
	f.exec(fmt.Sprintf(`INSERT INTO quests (questid, name, enabled, giver, accept, started, events)
		VALUES (70, 'Told', 1, 'Malsis', 'Yes.', 'Go on.', '[{"on":"accept","do":"popup","text":"Welcome, %%p."},
			{"on":"accept","do":"say","npc":"Malsis","text":"Hurry."},{"on":"finish","do":"say","text":"The end."}]')`))
	f.exec(fmt.Sprintf(`INSERT INTO queststeps (questid, step, kind, target, journal, says, events)
		VALUES (70, 1, 'talk', 'Kellina', 'See Kellina.', 'Hello.', '[{"on":"start","do":"give","items":"%d"},
			{"on":"done","do":"popup","text":"Well done.","answer":"Thanks"}]')`, f.aura))
	f.qe.Reload()
	malsis := f.tw.add(1, &entity.NPC{ServerID: 701, Name: "Malsis", SpawnX: 25403.5, SpawnY: 54.1, SpawnZ: 15725.5})
	kellina := f.tw.add(2, &entity.NPC{ServerID: 702, Name: "Kellina", SpawnX: 25404, SpawnY: 54.1, SpawnZ: 15726})

	f.tw.talk(malsis)
	f.tw.pick(boxID(f.msgs()), 0)
	m := f.msgs()
	at := func(want string) int {
		for i, x := range m {
			if x == want || (strings.HasSuffix(want, "*") && strings.HasPrefix(x, strings.TrimSuffix(want, "*"))) {
				return i
			}
		}
		t.Fatalf("no %q in %q", want, m)
		return -1
	}
	order := []int{at("box:Malsis: Go on."), at("ask#*"), at("box:Malsis: Hurry."), at("box:You have received Smoldering Aura.")}
	for i := 1; i < len(order); i++ {
		if order[i] <= order[i-1] {
			t.Fatalf("taken, out of order: %q", m)
		}
	}
	if !hasMsg(m, fmt.Sprintf("ask#%d:Welcome, Talker.|OK", boxID(m))) {
		t.Fatalf("the popup is not one answer with the player's name: %q", m)
	}
	if f.held(f.aura) != 1 {
		t.Fatalf("the start's give: %d auras", f.held(f.aura))
	}
	f.tw.pick(boxID(m), 0) // OK: nothing changes
	if m := f.msgs(); len(m) != 0 {
		t.Fatalf("the popup's answer did something: %q", m)
	}

	f.tw.talk(kellina)
	m = f.msgs()
	done, pop, end := at("box:"+questFinished), at("ask#*"), at("box:The end.")
	if !(at("box:Kellina: Hello.") < done && done < pop && pop < end) {
		t.Fatalf("done, out of order: %q", m)
	}
	if !hasMsg(m, fmt.Sprintf("ask#%d:Well done.|Thanks", boxID(m))) {
		t.Fatalf("the done popup and its answer: %q", m)
	}
}

// A step's spawn is a copy of its NPC before the player for the step: hostile,
// attackable and at the player; gone when the step is done, or when its
// character is away. The control: a spawn not hostile keeps its NPC bit and
// fights no one.
func TestASpawnIsTheSteps(t *testing.T) {
	f := newQuestFixture(t)
	f.tw.p.HP, f.tw.p.MaxHP = 100, 100 // alive, to be attacked
	f.tw.add(5, &entity.NPC{ServerID: 706, Name: "Delvin", NPCType: 0x80, MaxHP: 100, SpawnX: 26000, SpawnY: 54.1, SpawnZ: 15000})
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (80, 'Delvin', 1, 'Malsis')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal, events) VALUES (80, 1, 'kill', 'Delvin', 'Kill Delvin.',
		'[{"on":"start","do":"spawn","npc":"Delvin","hostile":true}]')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal, events) VALUES (80, 2, 'talk', 'Malsis', 'Return to Malsis.',
		'[{"on":"start","do":"spawn","npc":"Delvin"}]')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (80, 3, 'talk', 'Malsis', 'Again.')`)
	f.qe.Reload()
	copies := func() []*entity.NPC {
		var out []*entity.NPC
		for _, n := range f.tw.w.NPCs {
			if n.QuestSpawn {
				out = append(out, n)
			}
		}
		return out
	}
	if _, err := f.qe.SetCharacterQuest(f.sid, 80, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	cs := copies()
	if len(cs) != 1 {
		t.Fatalf("%d copies, want one", len(cs))
	}
	c := cs[0]
	if d := entity.DistanceBetween(f.tw.p, c); d > 5 || !c.Temporary || c.NPCType&0x80 != 0 || c.CurrentEnemy != 0 {
		t.Fatalf("the hostile copy: %.1f off, temporary %v, type %#x, enemy %d before its wait is over", d, c.Temporary, c.NPCType, c.CurrentEnemy)
	}
	f.waitOver()
	if c.CurrentEnemy != f.tw.p.ServerID {
		t.Fatalf("the hostile copy's enemy %d after its wait, want the player", c.CurrentEnemy)
	}
	f.killFor("Delvin", 0)
	if s, _ := f.progress(80); s != 2 {
		t.Fatalf("Delvin killed, the step is %d", s)
	}
	cs = copies()
	if len(cs) != 1 || cs[0] == c {
		t.Fatalf("after the step: %d copies, the first gone %v", len(cs), len(cs) == 0 || cs[0] != c)
	}
	if n := cs[0]; n.NPCType&0x80 == 0 || n.CurrentEnemy != 0 {
		t.Fatalf("the friendly copy: type %#x, enemy %d", n.NPCType, n.CurrentEnemy)
	}
	// away: the character's session gone, its spawn goes
	f.qe.sessionOf = func(uint32) *session.Session { return nil }
	f.qe.expireSpawns()
	if len(copies()) != 0 {
		t.Fatal("a spawn outlived its character's leaving")
	}
}

// A step's spawn events are numbered across the step (jib board #1592/#1602):
// three events of one copy each and one of two stand apart round the player,
// all of them at it. The control: spawnSlots numbers a place of its own apart.
func TestAStepsSpawnEventsStandApart(t *testing.T) {
	f := newQuestFixture(t)
	f.tw.p.HP, f.tw.p.MaxHP = 100, 100
	for i, name := range []string{"Bloodletter", "Bonecaller", "Gravewight"} {
		f.tw.add(5, &entity.NPC{ServerID: entity.EntityID(706 + i), Name: name, NPCType: 0x80, MaxHP: 100, SpawnX: 26000, SpawnY: 54.1, SpawnZ: 15000})
	}
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (81, 'Ambush', 1, 'Malsis')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal, events) VALUES (81, 1, 'kill', 'Bloodletter', 'Kill them.',
		'[{"on":"start","do":"spawn","npc":"Bloodletter","hostile":true},{"on":"start","do":"spawn","npc":"Bonecaller","hostile":true},{"on":"start","do":"spawn","npc":"Gravewight","hostile":true,"count":2},{"on":"start","do":"spawn","npc":"Bonecaller","hostile":true}]')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (81, 2, 'talk', 'Malsis', 'Return.')`)
	f.qe.Reload()
	if _, err := f.qe.SetCharacterQuest(f.sid, 81, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	var cs []*entity.NPC
	for _, n := range f.tw.w.NPCs {
		if n.QuestSpawn {
			cs = append(cs, n)
		}
	}
	if len(cs) != 5 {
		t.Fatalf("%d copies, want 5", len(cs))
	}
	for i, a := range cs {
		if d := entity.DistanceBetween(f.tw.p, a); d > 12 {
			t.Errorf("%s stands %.1f off the player", a.Name, d)
		}
		for _, b := range cs[i+1:] {
			if d := entity.DistanceBetween(a, b); d < 2.5 {
				t.Errorf("%s and %s stand %.1f apart", a.Name, b.Name, d)
			}
		}
	}
	f.waitOver()
	for _, a := range cs {
		if a.CurrentEnemy != f.tw.p.ServerID {
			t.Errorf("%s is not at the player", a.Name)
		}
	}

	evs := []database.QuestEvent{{Do: "spawn", Count: 2}, {Do: "say"}, {Do: "spawn"}, {Do: "spawn", World: 1, X: 5, Z: 5, Count: 3}}
	got := spawnSlots(evs, func(i int) int {
		if evs[i].Do != "spawn" {
			return 0
		}
		return max(evs[i].Count, 1)
	})
	if want := []spawnSlot{{of: 3}, {}, {at: 2, of: 3}, {of: 3}}; !reflect.DeepEqual(got, want) {
		t.Errorf("spawnSlots %v, want %v", got, want)
	}
}

// A visual is a cast's 0x00B1 to the player; a teleport is a travel NPC's warp.
func TestAVisualAndATeleport(t *testing.T) {
	f := newQuestFixture(t)
	f.tw.s.SetPlayerObjectID(500000001) // the id a cast names its player by
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, events) VALUES (90, 'Away', 1, 'Malsis',
		'[{"on":"accept","do":"visual","fx":"0x1DAEB5B6"},{"on":"accept","do":"teleport","world":0,"x":25500,"y":60,"z":15800}]')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (90, 1, 'talk', 'Malsis', 'Talk.')`)
	f.qe.Reload()
	if _, err := f.qe.SetCharacterQuest(f.sid, 90, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	m := f.msgs()
	f.want(m, fmt.Sprintf("op:%04X", uint16(protocol.OpcodeCastingCombat)), fmt.Sprintf("op:%04X", uint16(protocol.OpcodeTeleport)))
	if f.tw.p.X != 25500 || f.tw.p.Z != 15800 {
		t.Errorf("after the teleport the player stands at %.0f, %.0f", f.tw.p.X, f.tw.p.Z)
	}
}

// A give step at a merchant (CLIENT asks for a merchant's window, never talks
// to one) is done when its window is asked for with the items held, the
// window not opened; without them, and once the step is done, the shop opens.
func TestAStepAtAMerchantIsDoneAtItsWindow(t *testing.T) {
	f := newQuestFixture(t)
	gale := &entity.NPC{ServerID: 707, Name: "Merchant Gale", NPCID: 707, NPCType: 0x81, SpawnX: 25403, SpawnY: 54.1, SpawnZ: 15726}
	id := f.tw.add(6, gale)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (95, 'Pincer sale', 1, 'Malsis')`)
	f.exec(fmt.Sprintf(`INSERT INTO queststeps (questid, step, kind, target, items, journal, says)
		VALUES (95, 1, 'give', 'Merchant Gale', '%d', 'Sell Gale a pincer.', 'A fine pincer.')`, f.pincer))
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (95, 2, 'talk', 'Malsis', 'Back to Malsis.')`)
	f.qe.Reload()
	if _, err := f.qe.SetCharacterQuest(f.sid, 95, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	f.msgs()
	wh := NewNPCWindowHandler(f.tw.mgr, f.inv)
	wh.playerOf = func(*session.Session) *entity.Player { return f.tw.p }
	wh.find = func(_ *session.Session, oid uint32) (entity.Entity, bool) { return gale, oid == id }
	open := func() []string {
		t.Helper()
		msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeMerchantDiag)
		msg.SetData(build(protocol.OpcodeMerchantDiag, 8, func(w *buffer.Writer) { w.WriteUint32(id) })[2:])
		if err := wh.HandleMerchantOpen(f.tw.s, msg); err != nil {
			t.Fatal(err)
		}
		return f.msgs()
	}
	shop := fmt.Sprintf("op:%04X", uint16(protocol.OpcodeMerchantBox))
	f.want(open(), shop) // the control: no pincer, the shop
	f.own(f.pincer, 1)
	m := open()
	f.not(m, shop)
	f.want(m, fmt.Sprintf("op:%04X", uint16(protocol.OpcodeCancelPending)), "box:Merchant Gale: A fine pincer.", "add:Back to Malsis.")
	if s, _ := f.progress(95); s != 2 {
		t.Fatalf("the merchant's step done, the quest is at %d", s)
	}
	f.want(open(), shop) // done: the shop again
}

// A merchant that gives a quest offers it first when its window is asked for
// (the user: "have shop NPCs offer the quest first"; CLIENT never talks to a
// merchant), the shop not opened; once a session: the next request opens the
// shop whether the offer was taken or not. The control: a player the quest is
// not for gets the shop at once.
func TestAMerchantOffersItsQuestAtItsWindow(t *testing.T) {
	f := newQuestFixture(t)
	gale := &entity.NPC{ServerID: 708, Name: "Merchant Gale", NPCID: 708, NPCType: 0x81, SpawnX: 25403, SpawnY: 54.1, SpawnZ: 15726}
	id := f.tw.add(7, gale)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, minlevel, maxlevel, classes, offer, accept, decline, started)
		VALUES (96, 'Gale''s errand', 1, 'Merchant Gale', 1, 10, '', 'Merchant Gale: Will you run an errand for me?', 'I will.', 'Not now.', 'Merchant Gale: Off you go.')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (96, 1, 'talk', 'Malsis', 'Tell Malsis the news.')`)
	f.qe.Reload()
	f.msgs()
	wh := NewNPCWindowHandler(f.tw.mgr, f.inv)
	wh.playerOf = func(*session.Session) *entity.Player { return f.tw.p }
	wh.find = func(_ *session.Session, oid uint32) (entity.Entity, bool) { return gale, oid == id }
	open := func() []string {
		t.Helper()
		msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeMerchantDiag)
		msg.SetData(build(protocol.OpcodeMerchantDiag, 8, func(w *buffer.Writer) { w.WriteUint32(id) })[2:])
		if err := wh.HandleMerchantOpen(f.tw.s, msg); err != nil {
			t.Fatal(err)
		}
		return f.msgs()
	}
	shop := fmt.Sprintf("op:%04X", uint16(protocol.OpcodeMerchantBox))

	level := f.tw.p.Level
	f.tw.p.Level = 30 // the control: past the quest's levels
	f.want(open(), shop)
	f.tw.p.Level = level

	m := open()
	f.not(m, shop)
	if !strings.Contains(strings.Join(m, "\n"), "Will you run an errand for me?") {
		t.Fatalf("the window offered no quest: %q", m)
	}
	f.want(open(), shop) // offered once this session: the shop now
}

// A spawn on a step's done is the next step's, as moradhim's rogue L10 has
// it: each mine disabled (a reach step) sends a goblin at the player, to be
// fought on the way to the next mine. It lives through the next step and goes
// when that one is done (the next mine's goblin taking its place), and every
// one goes with the quest finished. Until this, the done step's spawns were
// cleared in the same call and the goblin never stood.
func TestASpawnOnADoneIsTheNextSteps(t *testing.T) {
	f := newQuestFixture(t)
	f.tw.p.HP, f.tw.p.MaxHP = 100, 100
	f.tw.add(5, &entity.NPC{ServerID: 707, Name: "Freezeblood brawler", MaxHP: 100, SpawnX: 26000, SpawnY: 54.1, SpawnZ: 15000})
	mine := `[{"on":"done","do":"popup","text":"A goblin comes at you!"},{"on":"done","do":"spawn","npc":"Freezeblood brawler","hostile":true}]`
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (85, 'The Goblin Mines', 1, 'Malsis')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, world, x, z, radius, journal, events) VALUES
		(85, 1, 'reach', 0, 25403, 15725, 12, 'Disable the first mine.', ?),
		(85, 2, 'reach', 0, 25453, 15725, 12, 'Disable the second mine.', ?)`, mine, mine)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (85, 3, 'talk', 'Malsis', 'Return to Malsis.')`)
	f.qe.Reload()
	malsis := f.tw.add(1, &entity.NPC{ServerID: 701, Name: "Malsis", SpawnX: 25455, SpawnY: 54.1, SpawnZ: 15726})
	copies := func() []entity.EntityID {
		var out []entity.EntityID
		for id, n := range f.tw.w.NPCs {
			if n.QuestSpawn {
				out = append(out, id)
			}
		}
		return out
	}
	if _, err := f.qe.SetCharacterQuest(f.sid, 85, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	f.qe.checkReach() // standing at the first mine
	first := copies()
	if s, _ := f.progress(85); s != 2 || len(first) != 1 {
		t.Fatalf("the first mine done: step %d, %d goblins; want step 2 and one goblin standing", s, len(first))
	}
	f.tw.p.X = 25453
	f.qe.checkReach()
	second := copies()
	if s, _ := f.progress(85); s != 3 || len(second) != 1 || second[0] == first[0] {
		t.Fatalf("the second mine done: step %d, goblins %v (first %v); want step 3 and the second goblin alone", s, second, first)
	}
	f.tw.talk(malsis)
	if s, d := f.progress(85); s != 0 || d != 1 || len(copies()) != 0 {
		t.Errorf("finished: step %d done %d, %d goblins left", s, d, len(copies()))
	}
}

// An attack event turns on the player the NPC it names, else its step's
// target, the one nearest the player: the man himself, no copy (Lady
// Furess's Packages: "Talk to Valraen, he will attack you"), his words first.
// One out of reach stays as it was, and so does one with the NPC bit.
func TestAnAttackTurnsTheNPCTalkedTo(t *testing.T) {
	f := newQuestFixture(t)
	f.tw.p.HP, f.tw.p.MaxHP = 100, 100 // alive, to be attacked
	near := f.tw.add(5, &entity.NPC{ServerID: 707, Name: "Valraen", MaxHP: 100, SpawnX: 25405, SpawnY: 54.1, SpawnZ: 15727})
	f.tw.add(6, &entity.NPC{ServerID: 708, Name: "Valraen", MaxHP: 100, SpawnX: 25405 + 200, SpawnY: 54.1, SpawnZ: 15727})
	box := f.pattern("locked box", 1)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (81, 'Packages', 1, 'Malsis')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal, says, events) VALUES (81, 1, 'talk', 'Valraen', 'Ask Valraen for the box.',
		'The box stays with me.', '[{"on":"done","do":"attack"}]')`)
	f.exec(fmt.Sprintf(`INSERT INTO queststeps (questid, step, kind, target, items, journal) VALUES (81, 2, 'loot', 'Valraen', '%d', 'Take the box.')`, box))
	f.qe.Reload()
	if _, err := f.qe.SetCharacterQuest(f.sid, 81, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	f.msgs()
	f.tw.talk(near)
	f.want(f.msgs(), "box:Valraen: The box stays with me.")
	if s, _ := f.progress(81); s != 2 {
		t.Fatalf("the talk left the quest at step %d", s)
	}
	him, far := f.tw.w.NPCs[707], f.tw.w.NPCs[708]
	if him.CurrentEnemy != 0 {
		t.Fatal("he struck while his words were still up")
	}
	f.waitOver()
	if him.CurrentEnemy != f.tw.p.ServerID || far.CurrentEnemy != 0 {
		t.Fatalf("enemies: his %d, the far one's %d; want the player's and none", him.CurrentEnemy, far.CurrentEnemy)
	}
	for _, n := range f.tw.w.NPCs {
		if n.QuestSpawn {
			t.Fatalf("a copy was made: %q", n.Name)
		}
	}

	// the NPC bit: a townsperson players could not hit back is left alone
	him.CurrentEnemy, him.Threats, him.NPCType = 0, nil, 0x80
	if id, why := f.tw.w.QuestAttack("valraen", f.tw.p); why == "" || him.CurrentEnemy != 0 {
		t.Fatalf("one with the NPC bit turned (%d, %q)", id, why)
	}
	if _, why := f.tw.w.QuestAttack("Nobody", f.tw.p); why == "" {
		t.Fatal("an attack by no NPC there did not say why")
	}
}

// A kill of a later step's creature, before the step to do (petition 1874:
// Quil'Eyne killed while Raldarith's blood was still to get) counts for nothing
// yet (its item drops ahead: questpreloot.go), and the player is told so and
// what to do first, once a minute a quest; a kill no later step names says
// nothing.
func TestAKillOfALaterStepSaysWhatComesFirst(t *testing.T) {
	f := newQuestFixture(t)
	blood := f.pattern("Raldithar's blood", 20)
	journal := f.pattern("quil`eyne's journal", 20)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (61, 'Quil''Eyne''s Journal', 1, 'Malsis')`)
	f.exec(fmt.Sprintf(`INSERT INTO queststeps (questid, step, kind, target, items, count, chance, journal)
		VALUES (61, 1, 'loot', 'Raldarith', '%d', 1, 1, 'Kill Raldarith for his blood.')`, blood))
	f.exec(fmt.Sprintf(`INSERT INTO queststeps (questid, step, kind, target, items, count, chance, journal)
		VALUES (61, 2, 'loot', 'Quil''Eyne', '%d', 1, 1, 'Kill Quil''Eyne for his journal.')`, journal))
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (61, 3, 'talk', 'Malsis', 'Return to Malsis.')`)
	f.qe.Reload()
	var drops []int
	f.qe.drop = func(_ entity.EntityID, _ time.Time, rec database.CharInventoryEntry, _ bool) {
		drops = append(drops, rec.Pattern.PatternID)
	}
	f.qe.roll = func() float64 { return 0 }
	if _, err := f.qe.SetCharacterQuest(f.sid, 61, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	f.msgs()

	f.killFor("Quil'Eyne", 901)
	// his journal drops ahead of its step (questpreloot.go, the owner's "allow pre-looting
	// for all quests", 2026-11-14), and counts only when its step comes
	if len(drops) != 1 || drops[0] != journal {
		t.Fatalf("Quil'Eyne dropped %v before Raldarith's step was done, want his journal ahead", drops)
	}
	drops = nil
	// told that it drops ahead and counts at its step (2026-11-18, "allow pre farming of quest items")
	f.want(f.msgs(), "chat:Quil'Eyne's Journal: Quil'Eyne may drop quil`eyne's journal ahead; it counts when you reach that step. First: Kill Raldarith for his blood.")
	f.killFor("Quil'Eyne", 902) // a moment later: not said again
	if m := f.msgs(); len(m) != 0 {
		t.Errorf("said again at once: %q", m)
	}
	f.killFor("a bat", 903) // named by no step: nothing
	if m := f.msgs(); len(m) != 0 {
		t.Errorf("a kill no step names said %q", m)
	}
	if s, _ := f.progress(61); s != 1 {
		t.Fatalf("the step is %d, want 1", s)
	}
	// in its order: Raldarith's blood, then Quil'Eyne drops his journal
	drops = nil
	f.killFor("Raldarith", 904)
	f.qe.Looted(f.tw.s, f.tw.p, blood, 1)
	f.killFor("Quil'Eyne", 905)
	if len(drops) != 2 || drops[1] != journal {
		t.Fatalf("the drops %v, want the blood then the journal", drops)
	}
}

// A trip into a world the player's game cannot load (a PS2 at a way down into
// Blackvein Deep, world 10) moves no one, and its giver says why.
func TestATripIntoAWorldTheGameLacksIsSaidClosed(t *testing.T) {
	f := newQuestFixture(t)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, events) VALUES (91, 'Down', 1, 'Malsis',
		'[{"on":"accept","do":"teleport","world":10,"x":18745,"y":-59,"z":9170}]')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (91, 1, 'talk', 'Malsis', 'Talk.')`)
	f.qe.Reload()
	x, z := f.tw.p.X, f.tw.p.Z
	if _, err := f.qe.SetCharacterQuest(f.sid, 91, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	m := f.msgs()
	f.not(m, fmt.Sprintf("op:%04X", uint16(protocol.OpcodeTeleport)))
	f.want(m, "box:Malsis: That way is closed to you*")
	if f.tw.p.X != x || f.tw.p.Z != z {
		t.Errorf("the player was moved to %.0f, %.0f", f.tw.p.X, f.tw.p.Z)
	}
}
