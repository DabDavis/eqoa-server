package handlers

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/entity"
)

// A step's killlevel (QuestStep.KillLevel; petition 8908): a creature of the name below it
// neither drops the step's item, ahead of the quest or on its step, nor counts for a kill
// step; one at it or above does, as ever.
func TestAStepTakesOnlyCreaturesOfItsLevel(t *testing.T) {
	f := newQuestFixture(t)
	belt := f.pattern("slashed belt", 20)
	drops := lootQuest(f, belt, 0.1, 0.1, 0.1, 0.1)
	f.exec(`UPDATE queststeps SET killlevel = 35 WHERE questid = 60 AND step = 1`)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (62, 'Rats', 1, 'Malsis')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, count, journal, killlevel)
		VALUES (62, 1, 'kill', 'a rat', 2, 'Two grown rats.', 35)`)
	f.qe.Reload()
	kill := func(name string, npc entity.EntityID, level int) {
		f.qe.killed(entity.KillCredit{NPCName: name, NPCSpawn: npc, NPCID: npc, Level: level, Died: time.Now(),
			Players: []entity.KillPlayer{{Session: f.tw.s, ServerID: f.sid, Name: "Talker"}}})
	}

	kill("Orc Pawn", 801, 34) // not on the quest: no drop ahead of it
	if len(*drops) != 0 {
		t.Fatalf("a young creature dropped ahead: %v", *drops)
	}
	kill("Orc Pawn", 802, 35)
	if len(*drops) != 1 || (*drops)[0] != (lootDrop{802, true, belt}) {
		t.Fatalf("drops %v, want the belt on the level 35", *drops)
	}
	if _, err := f.qe.SetCharacterQuest(f.sid, 60, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	kill("Orc Pawn", 803, 14) // on its step: still none
	if len(*drops) != 1 {
		t.Fatalf("a young creature dropped on the step: %v", *drops)
	}
	kill("Orc Pawn", 804, 43)
	if len(*drops) != 2 {
		t.Fatalf("drops %v, want a second belt on the level 43", *drops)
	}

	if _, err := f.qe.SetCharacterQuest(f.sid, 62, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	kill("a rat", 805, 34)
	kill("a rat", 806, 40)
	var step, n int
	if err := f.db.QueryRow(`SELECT step, count FROM charquests WHERE serverid = ? AND questid = 62`, f.sid).Scan(&step, &n); err != nil {
		t.Fatal(err)
	}
	if step != 1 || n != 1 {
		t.Fatalf("step %d, %d rats counted, want step 1 with 1 (the level 34 one not)", step, n)
	}
}
