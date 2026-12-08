package entity

import "testing"

// Heirloom petition 2293 (board #559; the owner's decision, 2026-12-07): in
// Surefall Glade (and Sycamore Joy's Rest) a druid walks past every creature,
// the animals and the spiders, gnolls, treants and drakes alike; a ranger
// beside it is attacked by them all (the control), as is the druid by the same
// gnoll spawned one zone over. A druid who strikes the glade's gnoll is fought
// back.
func TestTheGladesCreaturesLeaveADruidBe(t *testing.T) {
	for _, class := range []int{classDruid, 1} {
		f := newAggroFix(t, 40)
		f.p.Class = class
		old := [2]float32{f.p.X, f.p.Z}
		f.p.X, f.p.Z = 9000, 12500
		f.w.SpatialIndex.Update(f.p.ServerID, old[0], old[1], f.p.X, f.p.Z)
		glade := []*NPC{
			f.npc(2001, "glade wolf", 40, bearBody, 9010, 12500),
			f.npc(2002, "large spider", 40, bearBody, 8990, 12500),
			f.npc(2003, "Swamp Bat", 40, bearBody, 9000, 12510),
			f.npc(2004, "gnoll scout", 40, bearBody, 9000, 12490),
			f.npc(2005, "treant", 40, bearBody, 9008, 12508),
			f.npc(2006, "forest drake", 40, bearBody, 8992, 12492),
		}
		gnoll := glade[3]
		outside := f.npc(2007, "gnoll scout", 40, bearBody, 10005, 12500)
		outside.X, outside.Z = 9005, 12495 // spawned one zone east, wandered in
		f.w.SpatialIndex.Update(outside.ServerID, 10005, 12500, outside.X, outside.Z)
		f.look()
		druid := class == classDruid
		for _, n := range glade {
			if f.attacks(n) == druid {
				t.Errorf("class %d: the glade's %s attacks %v", class, n.Name, f.attacks(n))
			}
			if druid && f.face(n) == FaceHostile {
				t.Errorf("the druid sees the glade's %s's red face", n.Name)
			}
		}
		if !f.attacks(outside) {
			t.Errorf("class %d: the gnoll spawned outside the glade did not attack", class)
		}
		if druid {
			f.w.mu.Lock()
			f.w.addThreatLocked(gnoll, f.p.ServerID, 50) // the druid strikes it
			f.w.mu.Unlock()
			if !f.attacks(gnoll) {
				t.Error("the gnoll the druid struck does not fight back")
			}
		}
	}
}

// The zones' edges: a cell's west and north edges are its own, its east and
// south edges the next cell's; Sycamore Joy's Rest's cell counts too; another
// world's place at the same numbers does not. Any creature of the cells counts,
// for a druid alone.
func TestDruidPeaceZones(t *testing.T) {
	p := &Player{Class: classDruid}
	for _, c := range []struct {
		world uint8
		x, z  float32
		want  bool
	}{
		{0, 8000, 12000, true}, {0, 9999.9, 13999.9, true}, {0, 10000, 13000, false}, {0, 9000, 14000, false},
		{0, 7999.9, 13000, false}, {0, 22000, 22000, true}, {0, 23999, 23999, true}, {0, 24000, 23000, false},
		{3, 9000, 13000, false}, {0, 0, 0, false},
	} {
		n := &NPC{Name: "shoreline gharial", World: c.world, SpawnX: c.x, SpawnZ: c.z}
		if got := druidPeaceLocked(n, p); got != c.want {
			t.Errorf("world %d (%.1f, %.1f): %v, want %v", c.world, c.x, c.z, got, c.want)
		}
	}
	for _, name := range []string{"crag spider", "decaying skeleton", "fire beetle", "gnoll pup", "treant", "young drake"} {
		if !druidPeaceLocked(&NPC{Name: name, SpawnX: 23000, SpawnZ: 23000}, p) {
			t.Errorf("a %s in Sycamore Joy's Rest attacks the druid", name)
		}
	}
	gnoll := &NPC{Name: "gnoll pup", SpawnX: 9000, SpawnZ: 13000}
	if druidPeaceLocked(gnoll, &Player{Class: 1}) || druidPeaceLocked(gnoll, nil) {
		t.Error("the glade's gnoll leaves a non-druid be")
	}
}
