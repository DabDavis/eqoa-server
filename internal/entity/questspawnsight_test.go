package entity

import "testing"

// A quest's copy stands where its raiser sees it (Slagbreath petition 7310: a
// guard raised ahead of one facing a wall stood behind it).
func TestQuestSpawnStandsInSight(t *testing.T) {
	a := newAssistWorld(t)
	p := a.a
	p.HP, p.Facing = 100, 0 // +z, at (100, 0, 100)
	a.orc.NPCType = 0x80

	// no wall: the spot ahead as ever
	open, _, ok := a.w.SpawnForQuest(a.orc.Name, p, true)
	if !ok {
		t.Fatal("no copy")
	}
	if c := a.w.NPCs[open]; c.X != 100 || c.Z <= 101 {
		t.Fatalf("copy at %.1f %.1f, want ahead of the player", c.X, c.Z)
	}

	// a wall across the way ahead, 2 past the player: both of a pair in sight
	wall := pillarWorld{x0: 90, x1: 110, z0: 102, z1: 103}
	a.w.SetGround(wall)
	for i := range 2 {
		id, _, ok := a.w.SpawnForQuestOf(a.orc.Name, p, true, i, 2)
		if !ok {
			t.Fatal("no copy")
		}
		c := a.w.NPCs[id]
		if !wall.Sees(0, p.X, 0, p.Z, c.X, 0, c.Z) || c.Z >= 102 {
			t.Errorf("copy %d of 2 at %.1f %.1f: behind the wall", i, c.X, c.Z)
		}
	}

	// walled in on every side: at the player's own spot
	a.w.SetGround(pillarWorld{x0: 0, x1: 200, z0: 0, z1: 200})
	id, _, ok := a.w.SpawnForQuest(a.orc.Name, p, true)
	if !ok {
		t.Fatal("no copy")
	}
	if c := a.w.NPCs[id]; c.X != p.X || c.Z != p.Z {
		t.Errorf("copy at %.1f %.1f, want the player's spot", c.X, c.Z)
	}
}
