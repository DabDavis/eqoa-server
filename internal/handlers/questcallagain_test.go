package handlers

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// callFixture is Live petition 8168's quest: two enraged earths killed call two
// mountain spirits before the player, who hold an ore each; the creature they
// copy stands out of the world, 800 from there.
func callFixture(t *testing.T) *questFixture {
	t.Helper()
	f := newQuestFixture(t)
	f.tw.p.HP, f.tw.p.MaxHP = 100, 100
	ore := f.gearPattern("mountain ore", -1, 0)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (20200, 'Earth and Stone', 1, 'Madrias Tam')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, count, journal) VALUES (20200, 1, 'kill', 'Enraged Earth', 2, 'Kill earths until the spirits come.')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, count, items, journal, events) VALUES (20200, 2, 'loot', 'mountain spirit', 2, ?, 'Kill the spirits.',
		'[{"on":"start","do":"spawn","npc":"mountain spirit","hostile":true},{"on":"start","do":"spawn","npc":"mountain spirit","hostile":true}]')`, ore)
	f.qe.Reload()
	for i, n := range []struct {
		name string
		z    float32
	}{{"mountain spirit", 16525}, {"Enraged Earth", 15740}} {
		npc := &entity.NPC{ServerID: entity.EntityID(200030 + i), Name: n.name, Level: 20, Size: 1, HP: 100, MaxHP: 100,
			SpawnX: 25440, SpawnY: 54, SpawnZ: n.z, X: 25440, Y: 54, Z: n.z}
		f.tw.w.NPCs[npc.ServerID] = npc
		f.tw.w.SpatialIndex.Insert(npc.ServerID, npc.X, npc.Z)
	}
	f.tw.w.SetSpawnOnly(map[string]bool{database.NPCClassKey("mountain spirit"): true})
	f.tw.p.X, f.tw.p.Y, f.tw.p.Z = 25440, 54, 15725
	if _, err := f.qe.SetCharacterQuest(f.sid, 20200, QuestSetStep, 1); err != nil {
		t.Fatal(err)
	}
	f.msgs()
	return f
}

// spirits is the live creatures made of the quest's.
func (f *questFixture) spirits() (out []*entity.NPC) {
	for _, n := range f.tw.w.NPCs {
		if n.Temporary && n.Name == "mountain spirit" && !n.Dead {
			out = append(out, n)
		}
	}
	return out
}

func (f *questFixture) killsEarth() {
	f.qe.killed(entity.KillCredit{NPCName: "Enraged Earth", X: 25440, Z: 15740, Players: []entity.KillPlayer{{Session: f.tw.s, ServerID: f.sid, Name: f.tw.p.Name}}})
}

// timeUp is the quest's spawns' ten minutes over, their fight long done.
func (f *questFixture) timeUp() {
	for _, n := range f.spirits() {
		n.CurrentEnemy, n.Threats = 0, nil
	}
	f.qe.mu.Lock()
	for id := range f.qe.spawns[f.sid] {
		f.qe.spawns[f.sid][id].until = time.Now().Add(-time.Second)
	}
	f.qe.mu.Unlock()
	f.qe.expireSpawns()
}

const spiritsGone = "chat:Mountain spirit is gone. Kill another Enraged Earth and it comes again."

// Gone with their time, the spirits say how they come again, once for the two of
// them, and one more earth calls both, before the player; none while they stand.
func TestAHuntsCreaturesAreCalledAgain(t *testing.T) {
	f := callFixture(t)
	f.killsEarth()
	if n := len(f.spirits()); n != 0 {
		t.Fatalf("one earth of two called %d", n)
	}
	f.killsEarth()
	if s, _ := f.progress(20200); s != 2 || len(f.spirits()) != 2 {
		t.Fatalf("both earths killed: step %d, %d spirits", s, len(f.spirits()))
	}
	f.killsEarth()
	if n := len(f.spirits()); n != 2 {
		t.Fatalf("called while they stand: %d", n)
	}
	f.msgs()
	f.timeUp()
	if m := f.msgs(); countMsgs(m, spiritsGone) != 1 || len(f.spirits()) != 0 {
		t.Fatalf("their time up: %d spirits, %q", len(f.spirits()), m)
	}
	f.qe.respawnLost()
	if n := len(f.spirits()); n != 0 {
		t.Fatalf("%d came with nothing killed", n)
	}
	f.killsEarth()
	cs := f.spirits()
	if s, _ := f.progress(20200); s != 2 || len(cs) != 2 {
		t.Fatalf("one more earth: step %d, %d spirits", s, len(cs))
	}
	for _, c := range cs {
		if dx, dz := c.X-f.tw.p.X, c.Z-f.tw.p.Z; dx*dx+dz*dz > 10*10 {
			t.Errorf("one came %.0f, %.0f from its player", dx, dz)
		}
	}
}

// Killed, their corpses unlooted when their time is up, nothing is said: they
// hold the ores yet. A corpse gone, one more earth calls them.
func TestAHuntsCreaturesKilledAreCalledAgain(t *testing.T) {
	f := callFixture(t)
	f.killsEarth()
	f.killsEarth()
	dead := f.spirits()
	for _, c := range dead {
		f.tw.w.KillNPCNow(c.ServerID)
	}
	f.killsEarth()
	if n := len(f.spirits()); n != 0 {
		t.Fatalf("%d called while the corpses lie", n)
	}
	f.msgs()
	f.timeUp()
	if m := f.msgs(); hasMsg(m, spiritsGone) {
		t.Fatalf("said %q with the corpses lying", m)
	}
	for _, c := range dead {
		died, _ := f.tw.w.CorpseLies(c.ServerID)
		f.tw.w.ClearCorpse(c.ServerID, died)
	}
	f.killsEarth()
	if n := len(f.spirits()); n != 2 {
		t.Fatalf("one more earth called %d", n)
	}
}

// Nothing is called, nor said, but for a creature nobody can hunt otherwise,
// lost by a living player on that very step.
func TestAHuntsCreaturesAreNotCalledAgain(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(f *questFixture)
		said bool
	}{
		{"one stands in the world", func(f *questFixture) { f.tw.w.SetSpawnOnly(map[string]bool{}) }, false},
		{"they come at a place of their own", func(f *questFixture) {
			f.exec(`UPDATE queststeps SET events = '[{"on":"start","do":"spawn","npc":"mountain spirit","hostile":true,"x":25440,"y":54,"z":15725}]' WHERE questid = 20200 AND step = 2`)
			f.qe.Reload()
		}, false},
		{"no hunt called them", func(f *questFixture) {
			f.exec(`UPDATE queststeps SET kind = 'talk' WHERE questid = 20200 AND step = 1`)
			f.qe.Reload()
		}, false},
		{"what called them was called itself", func(f *questFixture) {
			f.tw.w.SetSpawnOnly(map[string]bool{database.NPCClassKey("mountain spirit"): true, database.NPCClassKey("Enraged Earth"): true})
		}, false},
		{"the player is dead", func(f *questFixture) { f.tw.p.HP = 0 }, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := callFixture(t)
			f.killsEarth()
			f.killsEarth()
			c.do(f)
			f.msgs()
			f.timeUp()
			if m := f.msgs(); hasMsg(m, spiritsGone) != c.said {
				t.Errorf("said %q", m)
			}
			if c.name == "what called them was called itself" {
				return // the one called may be killed yet, and calls them
			}
			f.killsEarth()
			if n := len(f.spirits()); n != 0 {
				t.Errorf("%d called", n)
			}
		})
	}
}
