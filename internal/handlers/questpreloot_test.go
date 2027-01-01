package handlers

import (
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// The owner, 2026-11-14: "allow pre-looting for all quests"; 2026-11-21: "players dont need to
// be on a quest to obtain a quest drop" (questpreloot.go). Before the quest is taken, a kill of
// its loot step's creature drops the step's item on the corpse at the step's chance (0.7
// nothing, 0.2 a belt). Holding the two the step wants, it drops all the same (it once
// stopped). Taken with the two in the pack, the step is done at once. Finished (not
// repeatable), it drops still; another creature none ever.
func TestAQuestsItemDropsBeforeItsStep(t *testing.T) {
	f := newQuestFixture(t)
	belt := f.pattern("slashed belt", 20)
	drops := lootQuest(f, belt, 0.7, 0.2, 0.2, 0.1, 0.1)
	f.killFor("a bat", 801)
	f.killFor("Orc Pawn", 802) // 0.7: none
	if len(*drops) != 0 {
		t.Fatalf("drops before: %v", *drops)
	}
	f.killFor("orc pawn", 803) // 0.2: a belt, not on the quest
	if len(*drops) != 1 || (*drops)[0] != (lootDrop{803, true, belt}) {
		t.Fatalf("the drops: %v, want the belt on 803 before the quest", *drops)
	}
	f.own(belt, 2)
	f.killFor("Orc Pawn", 804) // two held: 0.2, a belt all the same
	if len(*drops) != 2 || (*drops)[1] != (lootDrop{804, true, belt}) {
		t.Fatalf("two held of two: %v, want another belt on 804", *drops)
	}
	if _, err := f.qe.SetCharacterQuest(f.sid, 60, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	if s, _ := f.progress(60); s != 2 {
		t.Fatalf("taken with the two belts held, the step is %d, want 2 (done at once)", s)
	}
	if _, err := f.qe.SetCharacterQuest(f.sid, 60, QuestComplete, 0); err != nil {
		t.Fatal(err)
	}
	f.tw.s.SetInventoryList(newInvList(nil))
	f.killFor("Orc Pawn", 805) // finished, not repeatable: 0.1, a belt all the same
	if len(*drops) != 3 || (*drops)[2] != (lootDrop{805, true, belt}) {
		t.Fatalf("a finished quest's item: %v, want a belt on 805", *drops)
	}
}

// A character on an earlier step (a talk first) has the later loot step's item drop too; one
// on the step of one quest and before another's step of the same item has one drop a kill,
// one roll (the corpse rolls each item once), not two.
func TestAQuestsItemDropsOnAnEarlierStep(t *testing.T) {
	f := newQuestFixture(t)
	belt := f.pattern("slashed belt", 20)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (61, 'Belts Later', 1, 'Malsis')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (61, 1, 'talk', 'Malsis', 'See Malsis.')`)
	drops := lootQuest(f, belt, 0.1, 0.1, 0.1)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, items, count, chance, journal)
		VALUES (61, 2, 'loot', 'Orc Pawn', '` + strconv.Itoa(belt) + `', 1, 0.5, 'One belt.')`)
	f.qe.Reload()
	if _, err := f.qe.SetCharacterQuest(f.sid, 61, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	f.killFor("Orc Pawn", 810)
	if len(*drops) != 1 {
		t.Fatalf("on the talk before the loot step: drops %v, want one", *drops)
	}
	if _, err := f.qe.SetCharacterQuest(f.sid, 60, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	f.killFor("Orc Pawn", 811) // on quest 60's step and before 61's: one belt
	if len(*drops) != 2 {
		t.Fatalf("on one step and before another of the same item: drops %v, want one more", *drops)
	}
}

// Petition 2098 (Heirloom), Harbingers of Khalimet: two loot steps in a row off one
// creature (Armis's tome, then his wand), the creature spawned by the first step's start and
// gone once looted. On the first step one kill drops both: its own item, and the next step's
// ahead of it. Taken in either order, the tome does step 1 and the wand held does step 2 at once.
func TestTwoLootStepsOffOneCreatureDropBothOnOneKill(t *testing.T) {
	f := newQuestFixture(t)
	belt := f.pattern("slashed belt", 20)
	tome, wand := f.pattern("Tome of Khalimet", 1), f.pattern("Wand of Shattered Souls", 1)
	drops := lootQuest(f, belt, 0.1, 0.1)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (62, 'Harbingers', 1, 'Malsis')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, items, count, chance, journal)
		VALUES (62, 1, 'loot', 'Armis', '` + strconv.Itoa(tome) + `', 1, 1.0, 'The tome.')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, items, count, chance, journal)
		VALUES (62, 2, 'loot', 'Armis', '` + strconv.Itoa(wand) + `', 1, 1.0, 'The wand.')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (62, 3, 'talk', 'Malsis', 'Back.')`)
	f.qe.Reload()
	if _, err := f.qe.SetCharacterQuest(f.sid, 62, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	f.killFor("Armis", 820)
	if len(*drops) != 2 || (*drops)[0] != (lootDrop{820, false, tome}) || (*drops)[1] != (lootDrop{820, true, wand}) {
		t.Fatalf("one kill on the tome's step dropped %v, want the tome and the wand", *drops)
	}
	f.own(wand, 1) // the wand taken first: step 1 still wants the tome
	f.own(tome, 1)
	f.qe.Looted(f.tw.s, f.tw.p, tome, 1)
	if s, _ := f.progress(62); s != 3 {
		t.Fatalf("both taken: step %d, want 3 (the wand held does step 2 at once)", s)
	}
}

// The Split Ruby (Oggok, 100535): a ruby half off one creature at step 1, one off another at
// step 2, both handed in at step 3. Step 2, become the step to do, does not count step 1's half
// as its own (it would be done at once and the hand-in short of a half the quest never drops
// again): it waits for its own, which its kill drops, and the two do the hand-in. The control:
// a quest whose earlier step hands the item in counts the half held at the later step.
func TestALaterLootStepOfTheSameItemWantsItsOwn(t *testing.T) {
	f := newQuestFixture(t)
	belt := f.pattern("slashed belt", 20)
	ruby := f.pattern("ruby half", 1)
	drops := lootQuest(f, belt, 0.1, 0.1, 0.1, 0.1)
	r := strconv.Itoa(ruby)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (63, 'The Split Ruby', 1, 'Oligan')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, items, count, chance, journal)
		VALUES (63, 1, 'loot', 'wandering forager', '` + r + `', 1, 1.0, 'A half.')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, items, count, chance, journal)
		VALUES (63, 2, 'loot', 'fat piranha', '` + r + `', 1, 1.0, 'The other half.')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, items, journal) VALUES (63, 3, 'give', 'Oligan', '` + r + `*2', 'Both.')`)
	f.qe.Reload()
	if _, err := f.qe.SetCharacterQuest(f.sid, 63, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	f.killFor("wandering forager", 830)
	f.own(ruby, 1)
	f.qe.Looted(f.tw.s, f.tw.p, ruby, 1)
	if s, _ := f.progress(63); s != 2 {
		t.Fatalf("the first half taken: step %d, want 2 (waiting for its own half)", s)
	}
	*drops = nil
	f.killFor("fat piranha", 831)
	if len(*drops) != 1 || (*drops)[0] != (lootDrop{831, false, ruby}) {
		t.Fatalf("the piranha dropped %v, want the second half", *drops)
	}
	f.own(ruby, 1)
	f.qe.Looted(f.tw.s, f.tw.p, ruby, 1)
	if s, _ := f.progress(63); s != 3 {
		t.Fatalf("the second half taken: step %d, want 3", s)
	}

	// the control: the first half handed in before the second loot step
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (64, 'Halves Apart', 1, 'Oligan')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, items, count, chance, journal)
		VALUES (64, 1, 'loot', 'wandering forager', '` + r + `', 1, 1.0, 'A half.')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, items, journal) VALUES (64, 2, 'give', 'Oligan', '` + r + `', 'One.')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, items, count, chance, journal)
		VALUES (64, 3, 'loot', 'fat piranha', '` + r + `', 1, 1.0, 'Another.')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (64, 4, 'talk', 'Oligan', 'Back.')`)
	f.qe.Reload()
	if _, err := f.qe.SetCharacterQuest(f.sid, 64, QuestSetStep, 3); err != nil {
		t.Fatal(err)
	}
	if s, _ := f.progress(64); s != 4 {
		t.Fatalf("a half held at a loot step after the hand-in: step %d, want 4 (counted at once)", s)
	}
}

// Live petition 5248: an item a loot step wants, handed over in a trade while the
// step is under way, counts as one taken off a corpse does. One belt in: 1 of 2, the step
// stays; the second in: the step is done.
func TestATradedItemCountsOnItsLootStep(t *testing.T) {
	f := newQuestFixture(t)
	belt := f.pattern("slashed belt", 20)
	lootQuest(f, belt)
	if _, err := f.qe.SetCharacterQuest(f.sid, 60, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	f.own(belt, 1)
	f.qe.Received(f.tw.s, f.tw.p)
	if s, _ := f.progress(60); s != 1 {
		t.Fatalf("one belt traded in: step %d, want 1 (one of two)", s)
	}
	f.qe.Received(f.tw.s, f.tw.p) // told again with nothing new: still one of two
	if s, _ := f.progress(60); s != 1 {
		t.Fatalf("told again: step %d, want 1", s)
	}
	f.own(belt, 1)
	f.qe.Received(f.tw.s, f.tw.p)
	if s, _ := f.progress(60); s != 2 {
		t.Fatalf("both belts traded in: step %d, want 2", s)
	}
}

// The owner, 2026-11-18: "allow pre farming of quest items". prefarmQuest is quest 70: a talk
// to Malsis, a kill of a bat, a loot step of two belts off orc pawns at half a chance, a talk;
// the engine's drops recorded (as lootQuest's) and its draws taken from rolls.
func prefarmQuest(f *questFixture, belt int, rolls ...float64) *[]lootDrop {
	f.t.Helper()
	drops := lootQuest(f, f.pattern("unused", 1), rolls...) // quest 60 off "Orc Pawn" too: take it out of the game
	f.exec(`UPDATE quests SET enabled = 0 WHERE questid = 60`)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (70, 'Belts Ahead', 1, 'Malsis')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (70, 1, 'talk', 'Malsis', 'See Malsis.')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (70, 2, 'kill', 'a bat', 'Kill a bat.')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, items, count, chance, journal)
		VALUES (70, 3, 'loot', 'Orc Pawn', '` + strconv.Itoa(belt) + `', 2, 0.5, 'Two belts.')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (70, 4, 'talk', 'Malsis', 'Back.')`)
	f.qe.Reload()
	return drops
}

// On step 1, a kill of step 3's creature drops its item at the step's chance (0.7 none, 0.2 a
// belt), past the two the step wants too (two held: a third); the tracker shows the two
// "(ahead)"; reaching step 3 (the bat killed) counts the two at once and moves on to step 4.
func TestPreFarmALaterStepsItemCountsWhenItsStepComes(t *testing.T) {
	f := newQuestFixture(t)
	belt := f.pattern("slashed belt", 20)
	drops := prefarmQuest(f, belt, 0.7, 0.2, 0.2, 0.2)
	if _, err := f.qe.SetCharacterQuest(f.sid, 70, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	f.killFor("Orc Pawn", 840) // 0.7: none
	f.killFor("Orc Pawn", 841) // 0.2: a belt
	if len(*drops) != 1 || (*drops)[0] != (lootDrop{841, true, belt}) {
		t.Fatalf("on step 1 the drops are %v, want a belt ahead of step 3 on 841", *drops)
	}
	f.own(belt, 1)
	f.killFor("Orc Pawn", 842) // 0.2: the second
	f.own(belt, 1)
	f.killFor("Orc Pawn", 843) // two held of two: 0.2, a third (it once stopped at the two)
	if len(*drops) != 3 {
		t.Fatalf("drops %v, want three: what is held stops no drop", *drops)
	}
	f.qe.mu.Lock()
	tracker := show(f.qe.progressLocked(sessionInvList(f.tw.s), f.tw.p, f.qe.namedLocked(f.sid, "Talker")))
	f.qe.mu.Unlock()
	if !strings.Contains(tracker, "slashed belt (ahead) 2/2") {
		t.Errorf("the tracker %q shows no belts ahead", tracker)
	}
	if s, _ := f.progress(70); s != 1 {
		t.Fatalf("the step is %d, want 1 (held items count only at their step)", s)
	}
	if _, err := f.qe.SetCharacterQuest(f.sid, 70, QuestSetStep, 2); err != nil {
		t.Fatal(err)
	}
	f.killFor("a bat", 844)
	if s, _ := f.progress(70); s != 4 {
		t.Fatalf("the bat killed with the two belts held: step %d, want 4 (step 3 counted at once)", s)
	}
	// the control: one belt held of two counts one, the step waits for the other
	f.exec(`DELETE FROM charinventory WHERE serverid = ?`, f.sid)
	f.own(belt, 1)
	if _, err := f.qe.SetCharacterQuest(f.sid, 70, QuestSetStep, 3); err != nil {
		t.Fatal(err)
	}
	if s, _ := f.progress(70); s != 3 {
		t.Fatalf("one of two held at step 3: step %d, want 3", s)
	}
}

// The owner, 2026-11-18: "do not require quest at all, just drops". A quest not taken drops
// its loot steps' items as one under way does: quest 70's step 3, after a kill step, and quest
// 71's tusk though the quest begins at level 20 and the player is level 5. One held, another
// drops (2026-11-21); taken with the tusk held, its step is done at once; finished (not
// repeatable), it drops again.
func TestPreFarmANotTakenQuestDropsToo(t *testing.T) {
	f := newQuestFixture(t)
	belt := f.pattern("slashed belt", 20)
	tusk := f.pattern("boar tusk", 20)
	drops := prefarmQuest(f, belt, 0, 0, 0, 0, 0, 0)
	f.killFor("Orc Pawn", 850)
	if len(*drops) != 1 || (*drops)[0] != (lootDrop{850, true, belt}) {
		t.Fatalf("not taken, a loot step after a kill: drops %v, want the belt", *drops)
	}
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, minlevel) VALUES (71, 'Tusks', 1, 'Malsis', 20)`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, items, count, chance, journal)
		VALUES (71, 1, 'loot', 'a boar', '` + strconv.Itoa(tusk) + `', 1, 1.0, 'A tusk.')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (71, 2, 'talk', 'Malsis', 'Back.')`)
	f.qe.Reload()
	*drops = nil
	f.killFor("a boar", 852)
	if len(*drops) != 1 || (*drops)[0].pattern != tusk {
		t.Fatalf("level 5, a quest from level 20, not taken: drops %v, want the tusk", *drops)
	}
	f.own(tusk, 1)
	*drops = nil
	f.killFor("a boar", 853) // one held of one: another all the same
	if len(*drops) != 1 || (*drops)[0].pattern != tusk {
		t.Fatalf("the tusk held: dropped %v, want another tusk", *drops)
	}
	f.tw.p.Level = 20
	if _, err := f.qe.SetCharacterQuest(f.sid, 71, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	if s, _ := f.progress(71); s != 2 {
		t.Fatalf("taken with the tusk held: step %d, want 2", s)
	}
	if _, err := f.qe.SetCharacterQuest(f.sid, 71, QuestComplete, 0); err != nil {
		t.Fatal(err)
	}
	f.exec(`DELETE FROM charinventory WHERE serverid = ?`, f.sid)
	f.tw.s.SetInventoryList(newInvList(nil))
	*drops = nil
	f.killFor("a boar", 854)
	if len(*drops) != 1 || (*drops)[0] != (lootDrop{854, true, tusk}) {
		t.Fatalf("finished, not repeatable: dropped %v, want the tusk", *drops)
	}
}

// The exclusions (questpreloot.go's doc), each against a control that drops: a loot step whose
// doing fires a trigger; a key an event reads (Tallon's Key); a creature the quest brings (the
// mirrored soul, spawned by step 3: none on step 1, its item on step 3's own kill for step 4);
// an item an earlier loot step still to do wants too (the Spider Queen's shards). None of them
// drops to a killer with no quest either; Grosp's shard, the control, does.
func TestPreFarmExclusions(t *testing.T) {
	f := newQuestFixture(t)
	belt := f.pattern("slashed belt", 20)
	key := f.pattern("Tallon's Key", 1)
	scepter, orb := f.pattern("Scepter of Reflection", 1), f.pattern("mirror orb", 1)
	shard := f.pattern("Crystal Spider Shard", 20)
	ember := f.pattern("ember", 20)
	drops := prefarmQuest(f, belt, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (72, 'Ahead Or Not', 1, 'Malsis')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (72, 1, 'talk', 'Malsis', 'See Malsis.')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (72, 2, 'kill', 'a bat', 'A bat.')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, items, count, chance, journal, events)
		VALUES (72, 3, 'loot', 'mirrored soul', '` + strconv.Itoa(orb) + `', 1, 1.0, 'The orb.',
		'[{"on":"start","do":"spawn","npc":"mirrored soul","hostile":true}]')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, items, count, chance, journal)
		VALUES (72, 4, 'loot', 'mirrored soul', '` + strconv.Itoa(scepter) + `', 1, 1.0, 'The scepter.')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, items, count, chance, journal, events)
		VALUES (72, 5, 'loot', 'fire beetle', '` + strconv.Itoa(ember) + `', 1, 1.0, 'An ember.',
		'[{"on":"done","do":"trigger","trigger":"Fire Lord"}]')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, items, count, chance, journal)
		VALUES (72, 6, 'loot', 'Zek Sergeant', '` + strconv.Itoa(key) + `', 1, 1.0, 'The key.')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, items, count, chance, journal)
		VALUES (72, 7, 'loot', 'Grosp', '` + strconv.Itoa(shard) + `', 1, 1.0, 'Grosp''s shard.')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, items, count, chance, journal)
		VALUES (72, 8, 'loot', 'Fengzel', '` + strconv.Itoa(shard) + `', 1, 1.0, 'Fengzel''s shard.')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (72, 9, 'talk', 'Malsis', 'Back.')`)
	f.qe.Reload()
	if _, err := f.qe.SetCharacterQuest(f.sid, 72, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"mirrored soul", "fire beetle", "Zek Sergeant", "Fengzel"} {
		f.killFor(name, entity.EntityID(860+i))
		if len(*drops) != 0 {
			t.Fatalf("on step 1, %s dropped %v ahead: excluded", name, *drops)
		}
	}
	f.killFor("Grosp", 865) // the control: the first of the shards' steps drops ahead
	if len(*drops) != 1 || (*drops)[0].pattern != shard {
		t.Fatalf("on step 1, Grosp dropped %v, want his shard ahead", *drops)
	}
	// a killer with no quest: the same
	*drops = nil
	for i, name := range []string{"mirrored soul", "fire beetle", "Zek Sergeant", "Fengzel", "Grosp"} {
		f.qe.killed(entity.KillCredit{NPCName: name, NPCSpawn: entity.EntityID(880 + i), NPCID: entity.EntityID(880 + i), Died: time.Now(),
			Players: []entity.KillPlayer{{ServerID: f.sid + 77, Name: "Stranger"}}})
	}
	if len(*drops) != 1 || (*drops)[0] != (lootDrop{884, true, shard}) {
		t.Fatalf("a killer with no quest: drops %v, want Grosp's shard alone", *drops)
	}
	// on the step that brings the mirrored soul: its own kill drops the next step's scepter too
	*drops = nil
	if _, err := f.qe.SetCharacterQuest(f.sid, 72, QuestSetStep, 3); err != nil {
		t.Fatal(err)
	}
	f.killFor("mirrored soul", 866)
	if len(*drops) != 2 || (*drops)[0].pattern != orb || (*drops)[1].pattern != scepter {
		t.Fatalf("on step 3, the mirrored soul dropped %v, want the orb and the scepter", *drops)
	}
	// past Grosp's step, Fengzel's shard drops ahead (Grosp's held, kept for his step)
	*drops = nil
	f.exec(`DELETE FROM charinventory WHERE serverid = ?`, f.sid)
	f.own(shard, 1)
	if _, err := f.qe.SetCharacterQuest(f.sid, 72, QuestSetStep, 7); err != nil {
		t.Fatal(err)
	}
	if s, _ := f.progress(72); s != 8 {
		t.Fatalf("Grosp's shard held at step 7: step %d, want 8", s)
	}
	f.killFor("Fengzel", 867)
	if len(*drops) != 1 || (*drops)[0].pattern != shard {
		t.Fatalf("on step 8, Fengzel dropped %v, want his shard", *drops)
	}
}

// A shared kill drops ONE belt on the corpse, at one draw, whoever of the kill is on the quest
// (the owner, 2026-11-21: "no instanced quest items for each character, so all 4 players dont
// need to loot the corpse"): before, each player had its own belt at its own draw.
func TestPreFarmASharedKillDropsOneBelt(t *testing.T) {
	f := newQuestFixture(t)
	belt := f.pattern("slashed belt", 20)
	drops := prefarmQuest(f, belt, 0.2, 0.7, 0)
	rec := &database.CharacterRecord{CharName: "Second", AccountID: 2}
	if err := database.NewSQLiteCharacterStore(f.db).Create(rec); err != nil {
		t.Fatal(err)
	}
	s2 := f.tw.mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 10), Port: 7010}, 10, 2, 3, 4, true)
	p2 := &entity.Player{ServerID: 1010, Name: "Second", Level: 5, Class: 10, CharServerID: rec.ServerID}
	f.tw.w.Players[p2.ServerID] = p2
	s2.SetECSEntity(p2)
	s2.SetCharacterInWorld(true)
	s2.SetInventoryList(newInvList(nil))
	both := func(npc entity.EntityID) {
		f.qe.killed(entity.KillCredit{NPCName: "Orc Pawn", NPCSpawn: npc, NPCID: npc, Died: time.Now(),
			Players: []entity.KillPlayer{{Session: f.tw.s, ServerID: f.sid, Name: "Talker"}, {Session: s2, ServerID: rec.ServerID, Name: "Second"}}})
	}
	if _, err := f.qe.SetCharacterQuest(f.sid, 70, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	both(870) // 0.2: one belt
	if len(*drops) != 1 || (*drops)[0] != (lootDrop{870, true, belt}) {
		t.Fatalf("drops %v, want one belt", *drops)
	}
	both(871) // 0.7: none, for either (one draw, not one each)
	if len(*drops) != 1 {
		t.Fatalf("drops %v after a draw of 0.7, want none more", *drops)
	}
	both(872) // 0: one belt, not one each
	if len(*drops) != 2 || (*drops)[1] != (lootDrop{872, true, belt}) {
		t.Fatalf("drops %v, want one belt on 872", *drops)
	}
}

// A drop of copies (questCopies) lies on the corpse as that many records of one each, and a
// restart's kept drops keep them apart; any other item's second drop still joins its stack.
func TestADynmathTotemDropsFourApart(t *testing.T) {
	totem := database.CharInventoryEntry{StackLeft: 1, EquipLoc: -1, Pattern: database.ItemPatternRecord{PatternID: 701347, MaxStack: 999, Lore: 1}}
	other := database.CharInventoryEntry{StackLeft: 1, EquipLoc: -1, Pattern: database.ItemPatternRecord{PatternID: 5, MaxStack: 999}}
	d := &questDrops{}
	for range questCopies[701347] {
		d.add(totem)
	}
	d.add(other)
	d.add(other)
	check := func(what string, d *questDrops) {
		t.Helper()
		if len(d.items) != 5 {
			t.Fatalf("%s: %d records, want 4 totems and one stack", what, len(d.items))
		}
		for _, r := range d.items {
			want := 1
			if r.Pattern.PatternID == 5 {
				want = 2
			}
			if r.StackLeft != want {
				t.Fatalf("%s: item %d holds %d, want %d", what, r.Pattern.PatternID, r.StackLeft, want)
			}
		}
	}
	check("placed", d)
	check("kept", restoreDrops(d.died, d.kept()))
}

// A kill's drop of copies puts each on the corpse.
func TestAKillDropsItsCopies(t *testing.T) {
	f := newQuestFixture(t)
	belt := f.pattern("slashed belt", 20)
	drops := prefarmQuest(f, belt, 0, 0, 0)
	questCopies[belt] = 4
	defer delete(questCopies, belt)
	if _, err := f.qe.SetCharacterQuest(f.sid, 70, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	f.qe.killed(entity.KillCredit{NPCName: "Orc Pawn", NPCSpawn: 870, NPCID: 870, Died: time.Now(),
		Players: []entity.KillPlayer{{Session: f.tw.s, ServerID: f.sid, Name: "Talker"}}})
	if len(*drops) != 4 {
		t.Fatalf("drops %v, want 4", *drops)
	}
}

// The Tae Ew Tunneler's corpse holds two of his ore, a record each,
// so that two of a group can take one each; a restart's kept drops keep them apart.
func TestTheTunnelersOreDropsTwoApart(t *testing.T) {
	const ore = 700824
	d := &questDrops{}
	for range questCopies[ore] {
		d.add(database.CharInventoryEntry{StackLeft: 1, EquipLoc: -1, Pattern: database.ItemPatternRecord{PatternID: ore, MaxStack: 999}})
	}
	for what, d := range map[string]*questDrops{"placed": d, "kept": restoreDrops(d.died, d.kept())} {
		if len(d.items) != 2 || d.items[0].StackLeft != 1 || d.items[1].StackLeft != 1 {
			t.Fatalf("%s: %v, want two records of one ore", what, d.items)
		}
	}
}

// A Lore piece that every player of the kill holds already stays off the corpse: none of them could
// take it, and the body lay there with it (Live petition 7771). One of them without it, one on the
// step, or a piece that is no Lore item, and it drops as ever.
func TestALorePieceEveryoneHoldsStaysOffTheCorpse(t *testing.T) {
	f := newQuestFixture(t)
	purse := f.pattern("siloth coin purse", 1)
	f.exec(`UPDATE itempattern SET lore = 1 WHERE patternid = ?`, purse)
	drops := prefarmQuest(f, purse, 0, 0, 0, 0, 0, 0)
	kill := func(what string, npc entity.EntityID, want int, players ...entity.KillPlayer) {
		t.Helper()
		*drops = nil
		f.qe.killed(entity.KillCredit{NPCName: "Orc Pawn", NPCSpawn: npc, NPCID: npc, Died: time.Now(), Players: players})
		if len(*drops) != want {
			t.Fatalf("%s: drops %v, want %d", what, *drops, want)
		}
	}
	me := entity.KillPlayer{Session: f.tw.s, ServerID: f.sid, Name: "Talker"}
	kill("holding none", 870, 1, me)
	f.own(purse, 1)
	kill("holding one", 871, 0, me)

	rec := &database.CharacterRecord{CharName: "Second", AccountID: 2}
	if err := database.NewSQLiteCharacterStore(f.db).Create(rec); err != nil {
		t.Fatal(err)
	}
	s2 := f.tw.mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 10), Port: 7010}, 10, 2, 3, 4, true)
	p2 := &entity.Player{ServerID: 1010, Name: "Second", Level: 5, Class: 10, CharServerID: rec.ServerID}
	f.tw.w.Players[p2.ServerID] = p2
	s2.SetECSEntity(p2)
	s2.SetCharacterInWorld(true)
	s2.SetInventoryList(newInvList(nil))
	second := entity.KillPlayer{Session: s2, ServerID: rec.ServerID, Name: "Second"}
	kill("the other holds none", 872, 1, me, second)

	f.exec(`UPDATE itempattern SET lore = 0 WHERE patternid = ?`, purse)
	kill("no Lore item", 873, 1, me)
}

// With world.quest_no_trade_needs_taker (the owner, 2026-12-30), a No Trade quest item stays
// off the corpse when no player of the kill is of a class and race that may take a quest
// wanting it. It drops as ever with the switch off, to a kill that holds one who may, to one
// on the step, for a tradeable item, and while another quest open to them wants it.
func TestANoTradeQuestItemNeedsSomeoneWhoCouldUseIt(t *testing.T) {
	f := newQuestFixture(t) // the player: a magician (10), human (0)
	belt := f.pattern("slashed belt", 20)
	f.exec(`UPDATE itempattern SET trade = 1 WHERE patternid = ?`, belt)
	drops := prefarmQuest(f, belt, make([]float64, 16)...)
	f.exec(`UPDATE quests SET classes = '0' WHERE questid = 70`) // warriors alone
	f.qe.Reload()
	npc := entity.EntityID(880)
	kill := func(what string, want int, more ...entity.KillPlayer) {
		t.Helper()
		*drops = nil
		npc++
		players := append([]entity.KillPlayer{{Session: f.tw.s, ServerID: f.sid, Name: "Talker"}}, more...)
		f.qe.killed(entity.KillCredit{NPCName: "Orc Pawn", NPCSpawn: npc, NPCID: npc, Died: time.Now(), Players: players})
		if len(*drops) != want {
			t.Fatalf("%s: drops %v, want %d", what, *drops, want)
		}
	}
	kill("the switch off", 1)
	f.qe.SetNoTradeNeedsTaker(true)
	kill("a magician alone, a warriors' quest", 0)

	rec := &database.CharacterRecord{CharName: "Second", AccountID: 2}
	if err := database.NewSQLiteCharacterStore(f.db).Create(rec); err != nil {
		t.Fatal(err)
	}
	s2 := f.tw.mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 10), Port: 7010}, 10, 2, 3, 4, true)
	p2 := &entity.Player{ServerID: 1010, Name: "Second", Level: 60, Class: 0, CharServerID: rec.ServerID}
	f.tw.w.Players[p2.ServerID] = p2
	s2.SetECSEntity(p2)
	s2.SetCharacterInWorld(true)
	s2.SetInventoryList(newInvList(nil))
	warrior := entity.KillPlayer{Session: s2, ServerID: rec.ServerID, Name: "Second"}
	kill("a warrior in the group, past the quest's level", 1, warrior)

	f.exec(`UPDATE quests SET classes = '10' WHERE questid = 70`)
	f.qe.Reload()
	kill("a magicians' quest", 1)
	f.exec(`UPDATE quests SET races = '1' WHERE questid = 70`) // and elves alone
	f.qe.Reload()
	kill("an elf magicians' quest, a human magician", 0)

	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (71, 'A belt for anyone', 1, 'Malsis')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, items, journal)
		VALUES (71, 1, 'give', 'Malsis', '` + strconv.Itoa(belt) + `', 'A belt.')`)
	f.qe.Reload()
	kill("another quest open to all takes a belt", 1)
	f.exec(`UPDATE quests SET enabled = 0 WHERE questid = 71`)
	f.qe.Reload()
	kill("that quest a draft", 0)

	f.exec(`UPDATE itempattern SET trade = 0 WHERE patternid = ?`, belt)
	f.qe.Reload()
	kill("a belt that trades", 1)
	f.exec(`UPDATE itempattern SET trade = 1 WHERE patternid = ?`, belt)
	f.qe.Reload()
	kill("No Trade again", 0)

	if _, err := f.qe.SetCharacterQuest(f.sid, 70, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := f.qe.SetCharacterQuest(f.sid, 70, QuestSetStep, 3); err != nil {
		t.Fatal(err)
	}
	kill("on the step, whatever the quest asks", 1)
}
