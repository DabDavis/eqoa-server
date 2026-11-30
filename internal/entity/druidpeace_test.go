package entity

import "testing"

// Heirloom petition 2293 (board #559): in Surefall Glade (and Sycamore Joy's
// Rest) a druid walks past the animals; a ranger beside it is attacked (the
// control), as is the druid by a spider there and by the same wolf spawned
// one zone over. A druid who strikes the wolf is fought back.
func TestTheGladesAnimalsLeaveADruidBe(t *testing.T) {
	for _, class := range []int{classDruid, 1} {
		f := newAggroFix(t, 40)
		f.p.Class = class
		old := [2]float32{f.p.X, f.p.Z}
		f.p.X, f.p.Z = 9000, 12500
		f.w.SpatialIndex.Update(f.p.ServerID, old[0], old[1], f.p.X, f.p.Z)
		wolf := f.npc(2001, "glade wolf", 40, bearBody, 9010, 12500)
		spider := f.npc(2002, "large spider", 40, bearBody, 8990, 12500)
		bat := f.npc(2003, "Swamp Bat", 40, bearBody, 9000, 12510)
		outside := f.npc(2004, "glade wolf", 40, bearBody, 10005, 12500)
		outside.X, outside.Z = 9000, 12490 // spawned one zone east, wandered in
		f.w.SpatialIndex.Update(outside.ServerID, 10005, 12500, outside.X, outside.Z)
		f.look()
		druid := class == classDruid
		if f.attacks(wolf) == druid || f.attacks(bat) == druid {
			t.Errorf("class %d: the glade's wolf attacks %v, its bat %v", class, f.attacks(wolf), f.attacks(bat))
		}
		if druid && f.face(wolf) == FaceHostile {
			t.Error("the druid sees the glade's wolf's red face")
		}
		if !f.attacks(spider) {
			t.Errorf("class %d: the spider (no animal here) did not attack", class)
		}
		if !f.attacks(outside) {
			t.Errorf("class %d: the wolf spawned outside the glade did not attack", class)
		}
		if druid {
			f.w.mu.Lock()
			f.w.addThreatLocked(wolf, f.p.ServerID, 50) // the druid strikes it
			f.w.mu.Unlock()
			if !f.attacks(wolf) {
				t.Error("the wolf the druid struck does not fight back")
			}
		}
	}
}

// The zones' edges: a cell's west and north edges are its own, its east and
// south edges the next cell's; Sycamore Joy's Rest's cell counts too; another
// world's place at the same numbers does not.
func TestDruidPeaceZones(t *testing.T) {
	p := &Player{Class: classDruid}
	for _, c := range []struct {
		world uint8
		x, z  float32
		want  bool
	}{
		{0, 8000, 12000, true}, {0, 9999.9, 13999.9, true}, {0, 10000, 13000, false}, {0, 9000, 14000, false},
		{0, 7999.9, 13000, false}, {0, 22000, 22000, true}, {0, 23999, 23999, true}, {0, 24000, 23000, false},
		{3, 9000, 13000, false},
	} {
		n := &NPC{Name: "shoreline gharial", World: c.world, SpawnX: c.x, SpawnZ: c.z}
		if got := druidPeaceLocked(n, p); got != c.want {
			t.Errorf("world %d (%.1f, %.1f): %v, want %v", c.world, c.x, c.z, got, c.want)
		}
	}
	if druidPeaceLocked(&NPC{Name: "crag spider", SpawnX: 23000, SpawnZ: 23000}, p) {
		t.Error("a spider in Sycamore Joy's Rest leaves the druid be")
	}
}
