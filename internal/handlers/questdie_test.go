package handlers

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// A step's die event (Live petition 5638: Delwin Stitchfinger plays no death
// when he eats Ilenar's poisoned chocolates) lays the step's target nearest the
// player down dead: its death played, a corpse of nothing, no one's kill. The
// controls: a Delwin 200 off and an NPC of another name beside the player stay
// alive; a die on a quest (not a step) and a misspelled action are refused.
func TestADieEventKillsTheNearestTarget(t *testing.T) {
	f := newQuestFixture(t)
	f.tw.p.HP, f.tw.p.MaxHP = 100, 100
	f.tw.add(5, &entity.NPC{ServerID: 801, Name: "Delwin Stitchfinger", NPCType: 0x80, Level: 10, MaxHP: 100, HP: 100, SpawnX: 25405, SpawnY: 54.1, SpawnZ: 15727})
	f.tw.add(6, &entity.NPC{ServerID: 802, Name: "Delwin Stitchfinger", NPCType: 0x80, Level: 10, MaxHP: 100, HP: 100, SpawnX: 25600, SpawnY: 54.1, SpawnZ: 15727})
	f.tw.add(7, &entity.NPC{ServerID: 803, Name: "Fritz Belgor", NPCType: 0x80, Level: 10, MaxHP: 100, HP: 100, SpawnX: 25406, SpawnY: 54.1, SpawnZ: 15727})
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (82, 'Assassination', 1, 'Ilenar Crelwin')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal, events) VALUES (82, 1, 'talk', 'Delwin Stitchfinger', 'Chocolates.',
		'[{"on":"done","do":"die"}]')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (82, 2, 'talk', 'Ilenar Crelwin', 'Back.')`)
	f.qe.Reload()
	if _, err := f.qe.SetCharacterQuest(f.sid, 82, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	if f.tw.w.NPCs[801].Dead {
		t.Fatal("Delwin dead before the step was done")
	}
	f.tw.talk(f.tw.at(5, 801)) // the step done before him
	d := f.tw.w.NPCs[801]
	if !d.Dead || d.HP != 0 {
		t.Fatalf("Delwin beside the player: dead %v, HP %d", d.Dead, d.HP)
	}
	if !d.CorpseOfNothing() {
		t.Error("his corpse carries loot")
	}
	if f.tw.w.NPCs[802].Dead {
		t.Error("the control: a Delwin 200 off died too")
	}
	if f.tw.w.NPCs[803].Dead {
		t.Error("the control: Fritz beside him died")
	}

	if p := database.EventProblems(`[{"on":"finish","do":"die","npc":"Delwin Stitchfinger"}]`, false); len(p) == 0 {
		t.Error("a quest's die was taken")
	}
	if p := database.EventProblems(`[{"on":"done","do":"die"}]`, true); len(p) != 0 {
		t.Errorf("a step's die refused: %v", p)
	}
	if p := database.EventProblems(`[{"on":"done","do":"dies"}]`, true); len(p) == 0 {
		t.Error("the control: an unknown action was taken")
	}
}

// An NPC that dies as its step is done has its last words first (Live petition
// 8140: Delwin fell before his were read): a box of them, four seconds. The
// controls: one with nothing to say falls at once (above), and so does an NPC
// the event names that is not the one speaking; one already dead when the words
// are over is let be.
func TestADyingNPCHasItsLastWords(t *testing.T) {
	type later struct {
		d time.Duration
		f func()
	}
	var due []later
	was := afterWords
	afterWords = func(d time.Duration, f func()) { due = append(due, later{d, f}) }
	t.Cleanup(func() { afterWords = was })

	f := newQuestFixture(t)
	f.tw.p.HP, f.tw.p.MaxHP = 100, 100
	f.tw.add(5, &entity.NPC{ServerID: 801, Name: "Delwin Stitchfinger", NPCType: 0x80, Level: 10, MaxHP: 100, HP: 100, SpawnX: 25405, SpawnY: 54.1, SpawnZ: 15727})
	f.tw.add(6, &entity.NPC{ServerID: 802, Name: "Fritz Belgor", NPCType: 0x80, Level: 10, MaxHP: 100, HP: 100, SpawnX: 25406, SpawnY: 54.1, SpawnZ: 15727})
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (82, 'Assassination', 1, 'Ilenar Crelwin')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal, says, events) VALUES (82, 1, 'talk', 'Delwin Stitchfinger', 'Chocolates.',
		'More chocolates? What a kind man.' || char(10) || 'Mmm... oh. Oh, I feel... strange... the room is...',
		'[{"on":"done","do":"die"},{"on":"done","do":"die","npc":"Fritz Belgor"}]')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (82, 2, 'talk', 'Ilenar Crelwin', 'Back.')`)
	f.qe.Reload()
	if _, err := f.qe.SetCharacterQuest(f.sid, 82, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	f.tw.talk(f.tw.at(5, 801))
	if f.tw.w.NPCs[801].Dead {
		t.Fatal("Delwin fell before his words were read")
	}
	if !f.tw.w.NPCs[802].Dead {
		t.Error("the control: Fritz, who says nothing here, did not fall at once")
	}
	if len(due) != 1 || due[0].d != 2*lastWords {
		t.Fatalf("Delwin's end: %+v, want one %s off, two boxes'", due, 2*lastWords)
	}
	due[0].f()
	if d := f.tw.w.NPCs[801]; !d.Dead || !d.CorpseOfNothing() {
		t.Errorf("his words over: dead %v, a corpse of nothing %v", d.Dead, d.CorpseOfNothing())
	}
	due[0].f() // another player's chocolates, and him down already: nothing more
}
