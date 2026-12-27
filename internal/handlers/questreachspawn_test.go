package handlers

import (
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// reachSpawnFixture is Slagbreath petition 7417's quest: a reach step 120 wide at
// (25440, 15725) whose done raises a creature before the player, then a loot step
// of it; its spawn-only original stands 800 off.
func reachSpawnFixture(t *testing.T) *questFixture {
	t.Helper()
	f := newQuestFixture(t)
	f.tw.p.HP, f.tw.p.MaxHP = 100, 100
	head := f.gearPattern("Ravager's Head", -1, 0)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (142, 'Ravager', 1, 'Elmo Haggar')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, world, x, y, z, radius, height, journal, events) VALUES (142, 1, 'reach', 0, 25440, 54, 15725, 120, 30, 'The valley.',
		'[{"on":"done","do":"spawn","npc":"Klockizar Riddik","hostile":true,"group":true}]')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, count, items, journal) VALUES (142, 2, 'loot', 'Klockizar Riddik', 1, ?, 'Its head.')`, head)
	f.qe.Reload()
	original := &entity.NPC{ServerID: 200024, Name: "Klockizar Riddik", Level: 32, Size: 1, HP: 100, MaxHP: 100,
		SpawnX: 25440, SpawnY: 54, SpawnZ: 16525, X: 25440, Y: 54, Z: 16525}
	f.tw.w.NPCs[original.ServerID] = original
	f.tw.w.SpatialIndex.Insert(original.ServerID, original.X, original.Z)
	return f
}

// Lost, the creature a reached place raised comes again for its player anywhere
// in that place, at the player's front as it first did; not past its edge, nor
// on another floor, nor while one stands.
func TestAReachedPlacesSpawnComesBackInThatPlace(t *testing.T) {
	f := reachSpawnFixture(t)
	f.tw.w.SetSpawnOnly(map[string]bool{database.NPCClassKey("Klockizar Riddik"): true})
	f.tw.p.X, f.tw.p.Y, f.tw.p.Z = 25440+110, 54, 15725 // just inside the valley
	if _, err := f.qe.SetCharacterQuest(f.sid, 142, QuestSetStep, 1); err != nil {
		t.Fatal(err)
	}
	f.qe.checkReach()
	if s, _ := f.progress(142); s != 2 || len(liveRiddiks(f)) != 1 {
		t.Fatalf("in the valley: step %d, %d creatures, want step 2 and one", s, len(liveRiddiks(f)))
	}
	f.qe.respawnLost()
	if n := len(liveRiddiks(f)); n != 1 {
		t.Fatalf("one stands, and %d came of it", n)
	}
	takeRiddik(t, f)

	for _, c := range []struct {
		name    string
		x, y, z float32
		want    int
	}{
		{"past the valley's edge", 25440 + 130, 54, 15725, 0},
		{"on another floor", 25440, 90, 15725, 0},
		{"across the valley", 25440 - 100, 54, 15725 + 40, 1},
	} {
		f.tw.p.X, f.tw.p.Y, f.tw.p.Z = c.x, c.y, c.z
		f.qe.respawnLost()
		cs := liveRiddiks(f)
		if len(cs) != c.want {
			t.Fatalf("%s: %d creatures, want %d", c.name, len(cs), c.want)
		}
		if c.want == 1 {
			if dx, dz := cs[0].X-c.x, cs[0].Z-c.z; dx*dx+dz*dz > 10*10 {
				t.Errorf("%s: it came %.0f, %.0f from its player", c.name, dx, dz)
			}
		}
	}
	f.qe.respawnLost()
	if n := len(liveRiddiks(f)); n != 1 {
		t.Fatalf("made again while one stands: %d", n)
	}
}

// One whose kind stands in that place is not made again: the player there can
// hunt those. One standing elsewhere in the world does not hold it back.
func TestAReachedPlacesSpawnWhoseKindStandsThereStaysGone(t *testing.T) {
	for _, tc := range []struct {
		name string
		z    float32
		want int
	}{{"in the valley", 15725 + 60, 0}, {"800 off", 16525, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			f := reachSpawnFixture(t)
			original := f.tw.w.NPCs[200024]
			original.Z, original.SpawnZ = tc.z, tc.z
			f.tw.p.X, f.tw.p.Y, f.tw.p.Z = 25440, 54, 15725
			if _, err := f.qe.SetCharacterQuest(f.sid, 142, QuestSetStep, 1); err != nil {
				t.Fatal(err)
			}
			f.qe.checkReach()
			if n := len(liveRiddiks(f)); n != 1 {
				t.Fatalf("%d creatures, want one", n)
			}
			takeRiddik(t, f)
			f.qe.respawnLost()
			if n := len(liveRiddiks(f)); n != tc.want {
				t.Errorf("%d came again, want %d", n, tc.want)
			}
		})
	}
}
