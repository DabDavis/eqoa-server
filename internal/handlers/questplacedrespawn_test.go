package handlers

import (
	"fmt"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// Board entry 3700: Clockwork Invasion's Klockizar Riddik rose on his hill,
// 633 from the spawn-only creature he is made from, so once one of a group had
// looted him nothing brought him back for the rest.

const riddikX, riddikZ = 25415, 15741

// placedRespawnFixture is its shape: a reach step at the player whose done
// raises him at a place 20 off, then a loot step of him; his spawn-only
// original stands some 630 off.
func placedRespawnFixture(t *testing.T) *questFixture {
	t.Helper()
	f := newQuestFixture(t)
	f.tw.p.HP, f.tw.p.MaxHP = 100, 100
	plans := f.gearPattern("Stage 4 Operations", -1, 0)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (141, 'Riddik', 1, 'Recon Wecon')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, world, x, y, z, radius, journal, events) VALUES (141, 1, 'reach', 0, 25403, 54, 15725, 40, 'The hill.',
		'[{"on":"done","do":"spawn","npc":"Klockizar Riddik","hostile":true,"group":true,"world":0,"x":25415,"y":54,"z":15741}]')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, count, items, journal) VALUES (141, 2, 'loot', 'Klockizar Riddik', 1, ?, 'His plans.')`, fmt.Sprint(plans))
	f.qe.Reload()
	original := &entity.NPC{ServerID: 200024, Name: "Klockizar Riddik", Level: 32, Size: 1, HP: 100, MaxHP: 100,
		SpawnX: 26000, SpawnY: 54, SpawnZ: 15973, X: 26000, Y: 54, Z: 15973}
	f.tw.w.NPCs[original.ServerID] = original
	f.tw.w.SpatialIndex.Insert(original.ServerID, original.X, original.Z)
	f.tw.w.SetSpawnOnly(map[string]bool{database.NPCClassKey(original.Name): true})
	return f
}

// liveRiddiks are his copies alive in the world.
func liveRiddiks(f *questFixture) []*entity.NPC {
	var out []*entity.NPC
	for _, c := range f.tw.w.NPCs {
		if c.Temporary && !c.Dead && c.Name == "Klockizar Riddik" {
			out = append(out, c)
		}
	}
	return out
}

// takeRiddik kills every live copy and takes its corpse away, as another
// player looting it does.
func takeRiddik(t *testing.T, f *questFixture) {
	t.Helper()
	for _, c := range liveRiddiks(f) {
		if !f.tw.w.KillNPCNow(c.ServerID) {
			t.Fatal("Riddik could not be killed")
		}
		died, _ := f.tw.w.CorpseLies(c.ServerID)
		f.tw.w.ClearCorpse(c.ServerID, died)
	}
}

// Looted by another, he comes back for the player on the step standing near the
// spot he rose at, at that spot; from 45 off he does not, and once he stands in
// the world he is never made again.
func TestAPlacedSpawnComesBackByItsSpot(t *testing.T) {
	f := placedRespawnFixture(t)
	if _, err := f.qe.SetCharacterQuest(f.sid, 141, QuestSetStep, 1); err != nil {
		t.Fatal(err)
	}
	f.qe.checkReach()
	if s, _ := f.progress(141); s != 2 || len(liveRiddiks(f)) != 1 {
		t.Fatalf("on the hill: step %d, %d Riddiks, want step 2 and one", s, len(liveRiddiks(f)))
	}
	takeRiddik(t, f)

	f.tw.p.X, f.tw.p.Z = riddikX+45, riddikZ
	f.qe.respawnLost()
	if n := len(liveRiddiks(f)); n != 0 {
		t.Fatalf("45 from his spot, %d came", n)
	}
	f.tw.p.X = riddikX + 30
	f.qe.respawnLost()
	cs := liveRiddiks(f)
	if len(cs) != 1 {
		t.Fatalf("30 from his spot, %d Riddiks, want one", len(cs))
	}
	if dx, dz := cs[0].X-riddikX, cs[0].Z-riddikZ; dx*dx+dz*dz > 0.01 {
		t.Errorf("he rose at %.1f, %.1f, not his spot", cs[0].X, cs[0].Z)
	}

	takeRiddik(t, f)
	f.tw.w.SetSpawnOnly(nil)
	f.qe.respawnLost()
	if n := len(liveRiddiks(f)); n != 0 {
		t.Errorf("a creature that stands in the world was made again: %d", n)
	}
}

// A groupmate's Riddik of the step standing is the group's; once it is looted
// another comes for the player, so each on the step can have his in turn.
func TestAPlacedSpawnComesBackForTheRestOfAGroup(t *testing.T) {
	f := placedRespawnFixture(t)
	mate := &entity.Player{ServerID: 2009, CharServerID: f.sid + 1000, Name: "Mate"}
	f.qe.mates = func(*entity.Player) []*entity.Player { return []*entity.Player{f.tw.p, mate} }
	if _, err := f.qe.SetCharacterQuest(f.sid, 141, QuestSetStep, 2); err != nil {
		t.Fatal(err)
	}
	theirs, _, ok := f.tw.w.SpawnNPCCopy("Klockizar Riddik", riddikX, 54, riddikZ, 0, 0)
	if !ok {
		t.Fatal("no copy for the mate")
	}
	f.qe.mu.Lock()
	f.qe.spawns = map[uint32][]questSpawn{mate.CharServerID: {{id: theirs, quest: 141, step: 2, until: time.Now().Add(time.Minute), npc: "Klockizar Riddik"}}}
	f.qe.mu.Unlock()

	f.tw.p.X, f.tw.p.Z = riddikX+20, riddikZ
	f.qe.respawnLost()
	if n := len(liveRiddiks(f)); n != 1 {
		t.Fatalf("%d Riddiks with the mate's standing, want the mate's alone", n)
	}
	takeRiddik(t, f)
	f.qe.respawnLost()
	if n := len(liveRiddiks(f)); n != 1 {
		t.Fatalf("the mate's looted, %d Riddiks, want one for the player", n)
	}
}
