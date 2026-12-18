package handlers

import (
	"testing"

	"github.com/eqoa/server/internal/entity"
)

// A group mate does not join a run whose kill has already fallen (Heirloom
// petition 4872: the Khal hounds' Pack Leader dead, the run still on for its
// signpost, a mate's step done and no hounds until the run ran out). The step
// waits, as for a stranger's run; the control: the same run with its kill
// still standing is joined.
func TestAMateDoesNotJoinARunWhoseKillFell(t *testing.T) {
	for _, tc := range []struct {
		name   string
		killed bool
		wants  int
	}{
		{"its kill standing", false, 2},
		{"its kill fallen", true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newQuestFixture(t)
			f.tw.p.HP, f.tw.p.MaxHP = 100, 100
			f.tw.w.NPCs[706] = &entity.NPC{ServerID: 706, Name: "Pack Leader", HP: 100, MaxHP: 100, Level: 42, X: 13476, Y: 23, Z: 31456}
			e := NewTriggerEngine(f.db, f.tw.w, f.tw.mgr, f.inv)
			triggerEngine.Store(e)
			t.Cleanup(func() { triggerEngine.CompareAndSwap(e, nil) })
			f.exec(`INSERT INTO gmtriggers (slot, name, world, x, y, z, steps) VALUES (24, 'Hounds', 0, 13476, 23, 31456,
				'[{"do":"lock","lock":"hounds"},{"do":"clock","seconds":3600,"empty":600},{"do":"spawn","npc":"Pack Leader","hostile":true,"minutes":60},{"do":"awaitdead","npc":"Pack Leader"},{"do":"wait","seconds":1800},{"do":"end"},{"do":"despawn"}]')`)
			if err := e.Reload(); err != nil {
				t.Fatal(err)
			}
			f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (90, 'Hounds', 1, 'Count')`)
			f.exec(`INSERT INTO queststeps (questid, step, kind, world, x, y, z, radius, journal, events) VALUES
				(90, 1, 'reach', 0, 13476, 34, 31456, 40, 'Go to the portal.',
				'[{"on":"done","do":"trigger","trigger":"Hounds","text":"The hounds are out already."}]')`)
			f.exec(`INSERT INTO queststeps (questid, step, kind, target, count, journal) VALUES (90, 2, 'kill', 'Pack Leader', 1, 'Kill it.')`)
			f.qe.Reload()

			mate := &entity.Player{CharServerID: 4243, Name: "Mate"}
			f.qe.mates = func(p *entity.Player) []*entity.Player { return []*entity.Player{p, mate} }
			if _, err := e.FireNamed("Hounds", TriggerFirer{Name: mate.Name, Player: mate, Quiet: true}); err != nil {
				t.Fatal(err)
			}
			if tc.killed {
				var ids []entity.EntityID
				for id, npc := range f.tw.w.NPCs { // nothing ticks the world in this fixture
					if npc.Name == "Pack Leader" && id != 706 { // the run's copy, not the one it copied
						ids = append(ids, id)
					}
				}
				for _, id := range ids {
					f.tw.w.DespawnNPC(id) // dead and gone, as NPCAlive reads it
				}
				if len(ids) == 0 {
					t.Fatal("the run spawned no Pack Leader")
				}
				e.Tick()
				if !e.RunningNamed("Hounds") || !e.RunKilled("Hounds", "Pack Leader") {
					t.Fatalf("the run: on %v, kill fallen %v; want both", e.RunningNamed("Hounds"), e.RunKilled("Hounds", "Pack Leader"))
				}
			}
			if _, err := f.qe.SetCharacterQuest(f.sid, 90, QuestGive, 0); err != nil {
				t.Fatal(err)
			}
			f.tw.w.UpdatePosition(f.tw.p.ServerID, 13480, 30, 31460, 0)
			f.qe.checkReach()
			if s, _ := f.progress(90); s != tc.wants {
				t.Errorf("at step %d, want %d", s, tc.wants)
			}
		})
	}
}
