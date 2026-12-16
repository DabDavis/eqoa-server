package handlers

import (
	"testing"

	"github.com/eqoa/server/internal/entity"
)

// One of a group starts a quest's fight and the others on the same step go on to the next
// beside them (Live petition 6146: Watcher Gabnu's attack at Honjour). The controls: a fight
// a stranger started, one already over, and one that raises nothing the next step hunts keep
// the step waiting, as before.
func TestAGroupMateJoinsTheFightItsGroupStarted(t *testing.T) {
	for _, tc := range []struct {
		name  string
		mate  bool   // the firer is in the player's group
		loot  string // what the next step hunts
		over  bool   // the run has ended
		wants int    // the step after standing there
	}{
		{"a mate's fight", true, "The Captain", false, 2},
		{"a stranger's fight", false, "The Captain", false, 1},
		{"a mate's other fight", true, "Somebody Else", false, 1},
		{"a mate's fight, over: its own is raised", true, "The Captain", true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newQuestFixture(t)
			f.tw.p.HP, f.tw.p.MaxHP = 100, 100
			f.tw.w.NPCs[705] = &entity.NPC{ServerID: 705, Name: "The Captain", HP: 100, MaxHP: 100, Level: 42, X: 13476, Y: 23, Z: 31456}
			e := NewTriggerEngine(f.db, f.tw.w, f.tw.mgr, f.inv)
			triggerEngine.Store(e)
			t.Cleanup(func() { triggerEngine.CompareAndSwap(e, nil) })
			f.exec(`INSERT INTO gmtriggers (slot, name, world, x, y, z, steps) VALUES (23, 'Attackers', 0, 13476, 23, 31456,
				'[{"do":"lock","lock":"attackers"},{"do":"clock","seconds":3600,"empty":600},{"do":"spawn","npc":"The Captain","hostile":true,"minutes":60},{"do":"awaitdead","npc":"The Captain"},{"do":"end"},{"do":"despawn"}]')`)
			if err := e.Reload(); err != nil {
				t.Fatal(err)
			}
			f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (89, 'Attackers', 1, 'Count')`)
			f.exec(`INSERT INTO queststeps (questid, step, kind, world, x, y, z, radius, journal, events) VALUES
				(89, 1, 'reach', 0, 13476, 34, 31456, 40, 'Climb the tower.',
				'[{"on":"done","do":"trigger","trigger":"Attackers","text":"The attack has begun already."}]')`)
			f.exec(`INSERT INTO queststeps (questid, step, kind, target, count, journal) VALUES (89, 2, 'kill', '` + tc.loot + `', 1, 'Kill it.')`)
			f.qe.Reload()

			mate := &entity.Player{CharServerID: 4242, Name: "Mate"}
			if tc.mate {
				f.qe.mates = func(p *entity.Player) []*entity.Player { return []*entity.Player{p, mate} }
			}
			if _, err := e.FireNamed("Attackers", TriggerFirer{Name: mate.Name, Player: mate, Quiet: true}); err != nil {
				t.Fatal(err)
			}
			if tc.over {
				e.StopRuns(23)
			}
			if _, err := f.qe.SetCharacterQuest(f.sid, 89, QuestGive, 0); err != nil {
				t.Fatal(err)
			}
			f.tw.w.UpdatePosition(f.tw.p.ServerID, 13480, 30, 31460, 0)
			f.qe.checkReach()
			if s, _ := f.progress(89); s != tc.wants {
				t.Errorf("at step %d, want %d", s, tc.wants)
			}
		})
	}
}
