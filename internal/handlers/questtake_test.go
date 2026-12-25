package handlers

import (
	"fmt"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// A take event takes a quest's tool back when the hand-in is done, and a player
// who threw it away hands in all the same (petitions 6984, 6986).
func TestATakeEventTakesTheToolBackIfHeld(t *testing.T) {
	for _, held := range []bool{true, false} {
		f := newQuestFixture(t)
		pick := f.pattern("Washburn's Pickaxe", 1)
		ore := f.pattern("iron ore", 20)
		f.exec(`INSERT INTO quests (questid, name, enabled, giver, minlevel, maxlevel, classes) VALUES (10020, 'The ore', 1, 'Washburn', 1, 10, '10')`)
		f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (10020, 1, 'talk', 'Washburn', 'Speak to Washburn.')`)
		f.exec(fmt.Sprintf(`INSERT INTO queststeps (questid, step, kind, target, items, journal, events)
			VALUES (10020, 2, 'give', 'Washburn', '%d*3', 'Bring Washburn three ores.', '[{"on":"done","do":"take","items":"%d"}]')`, ore, pick))
		f.qe.ReloadQuests()
		washburn := f.tw.add(1, &entity.NPC{ServerID: 703, Name: "Washburn", SpawnX: 25403.5, SpawnY: 54.1, SpawnZ: 15725.5})
		f.tw.talk(washburn) // takes the quest
		f.tw.talk(washburn) // does step 1
		if step, _ := f.progress(10020); step != 2 {
			t.Fatalf("held %v: at step %d, want 2: %q", held, step, f.msgs())
		}
		f.msgs()
		if held {
			f.own(pick, 1)
		}
		f.own(ore, 3)
		f.tw.talk(washburn)
		m := f.msgs()
		if id := boxID(m); id != 0 {
			f.tw.pick(id, 0)
			m = append(m, f.msgs()...)
		}
		if _, done := f.progress(10020); done != 1 {
			t.Fatalf("held %v: the hand-in did not finish: %q", held, m)
		}
		if f.held(pick) != 0 || f.held(ore) != 0 {
			t.Errorf("held %v: pickaxes %d ores %d after, want none", held, f.held(pick), f.held(ore))
		}
		if held != hasMsg(m, "box:You have given away Washburn's Pickaxe.*") && held != hasMsg(m, "chat:You have given away Washburn's Pickaxe.*") {
			t.Errorf("held %v: the pickaxe's line: %q", held, m)
		}
	}
}

// The panel and the loader accept the action, and say so when it names nothing.
func TestATakeEventIsAKnownAction(t *testing.T) {
	if p := database.EventProblems(`[{"on":"done","do":"take","items":"5"}]`, true); len(p) != 0 {
		t.Errorf("a take with an item: %v", p)
	}
	if p := database.EventProblems(`[{"on":"done","do":"take"}]`, true); len(p) == 0 {
		t.Error("a take with no item passed")
	}
}
