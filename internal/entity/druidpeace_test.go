package entity

import (
	"math"
	"testing"
)

// druidPeaceScene puts a player of the class at (x, z) and, round it 10 off,
// one level 40 creature of each name, spawned where it stands; it returns them
// in order after one look of the aggro scan.
func druidPeaceScene(t *testing.T, class int, x, z float32, names []string) (*aggroFix, []*NPC) {
	t.Helper()
	f := newAggroFix(t, 40)
	f.p.Class = class
	old := [2]float32{f.p.X, f.p.Z}
	f.p.X, f.p.Z = x, z
	f.w.SpatialIndex.Update(f.p.ServerID, old[0], old[1], f.p.X, f.p.Z)
	var out []*NPC
	for i, name := range names {
		a := 2 * math.Pi * float64(i) / float64(len(names))
		out = append(out, f.npc(EntityID(2001+i), name, 40, bearBody, x+float32(10*math.Cos(a)), z+float32(10*math.Sin(a))))
	}
	f.look()
	return f, out
}

// checkDruidPeace has the druid left be by the first calm creatures and
// attacked by the rest, and a non-druid attacked by all; a calm one the druid
// strikes fights back.
func checkDruidPeace(t *testing.T, place string, x, z float32, calm, hostile []string) {
	t.Helper()
	for _, class := range []int{classDruid, 1} {
		f, ns := druidPeaceScene(t, class, x, z, append(append([]string{}, calm...), hostile...))
		druid := class == classDruid
		for i, n := range ns {
			leaves := druid && i < len(calm)
			if f.attacks(n) == leaves {
				t.Errorf("%s, class %d: the %s attacks %v, want %v", place, class, n.Name, f.attacks(n), !leaves)
			}
			if leaves && f.face(n) == FaceHostile {
				t.Errorf("%s: the druid sees the %s's red face", place, n.Name)
			}
		}
		if druid && len(calm) > 0 {
			n := ns[0]
			f.w.mu.Lock()
			f.w.addThreatLocked(n, f.p.ServerID, 50) // the druid strikes it
			f.w.mu.Unlock()
			if !f.attacks(n) {
				t.Errorf("%s: the %s the druid struck does not fight back", place, n.Name)
			}
		}
	}
}

// Heirloom petition 2293 (board #559; the owner's scope, 2026-12-08): in
// Surefall Glade a druid walks past the animals, treants, beetles, flies,
// bixies, griffenne and jade drakes, while the spiders, ants, mosquitoes,
// gnolls, sleshers and undead attack it; a ranger is attacked by all (the
// control). A badger spawned one zone east that wandered in still attacks.
func TestSurefallGladesKindsLeaveADruidBe(t *testing.T) {
	checkDruidPeace(t, "Surefall Glade", 9000, 12500,
		[]string{"badger", "firebeetle", "sparkflies", "bixie", "griffenne", "jade drake", "treant"},
		[]string{"widow spiderling", "ant", "mosquitos", "gnoll coward", "slesher guard", "unsettled bones"})

	f, _ := druidPeaceScene(t, classDruid, 9000, 12500, nil)
	outside := f.npc(2101, "badger", 40, bearBody, 10005, 12500)
	outside.X, outside.Z = 9005, 12495 // spawned one zone east, wandered in
	f.w.SpatialIndex.Update(outside.ServerID, 10005, 12500, outside.X, outside.Z)
	f.look()
	if !f.attacks(outside) {
		t.Error("the badger spawned outside the glade did not attack the druid")
	}
}

// Sycamore Joy's Rest: inside the green dome everything leaves a druid be, a
// Stone Golem and an emerald drake too; just outside it a Teir'Dal knight, a
// torrid drake, a pox griffon, a crag spider and an emerald drake attack,
// while a weary treant leaves it be.
func TestSycamoreJoysRestsDomeLeavesADruidBe(t *testing.T) {
	checkDruidPeace(t, "the dome", 23060, 23040,
		[]string{"Stone Golem", "emerald drake", "forest keeper", "nymph"}, nil)
	// 23185: the creatures 10 round it stand 175 to 195 off the dome's centre
	checkDruidPeace(t, "outside the dome", 23185, 23028,
		[]string{"weary treant"},
		[]string{"Teir'Dal knight", "torrid drake", "pox griffon", "crag spider", "emerald drake"})
}

// The places' edges: a cell's west and north edges are its own, its east and
// south edges the next cell's; Sycamore Joy's Rest's cell counts too; another
// world's place at the same numbers does not. The dome takes any creature
// within 150 of its centre, in world 0 alone; a druid alone.
func TestDruidPeacePlaces(t *testing.T) {
	p := &Player{Class: classDruid}
	for _, c := range []struct {
		name  string
		world uint8
		x, z  float32
		want  bool
	}{
		{"shoreline gharial", 0, 8000, 12000, true}, {"shoreline gharial", 0, 9999.9, 13999.9, true},
		{"shoreline gharial", 0, 10000, 13000, false}, {"shoreline gharial", 0, 9000, 14000, false},
		{"shoreline gharial", 0, 7999.9, 13000, false}, {"shoreline gharial", 0, 22000, 22000, true},
		{"shoreline gharial", 0, 23999, 23999, true}, {"shoreline gharial", 0, 24000, 23000, false},
		{"shoreline gharial", 3, 9000, 13000, false}, {"shoreline gharial", 0, 0, 0, false},
		{"Weary Treant", 0, 23500, 23500, true}, {"fire beetle$", 0, 9000, 13000, true},
		{"crag spider", 0, 23500, 23500, false}, {"large spider", 0, 9000, 13000, false},
		// the dome: its edge, just past it, another world
		{"Stone Golem", 0, 23150, 23028, true}, {"Stone Golem", 0, 23000, 22878, true},
		{"Stone Golem", 0, 23151, 23028, false}, {"Stone Golem", 0, 23107, 23135, false},
		{"Stone Golem", 3, 23000, 23028, false}, {"Teir'Dal knight", 0, 23000, 23028, true},
	} {
		n := &NPC{Name: c.name, World: c.world, SpawnX: c.x, SpawnZ: c.z}
		if got := druidPeaceLocked(n, p); got != c.want {
			t.Errorf("%s, world %d (%.1f, %.1f): %v, want %v", c.name, c.world, c.x, c.z, got, c.want)
		}
	}
	golem := &NPC{Name: "Stone Golem", SpawnX: 23000, SpawnZ: 23028}
	badger := &NPC{Name: "badger", SpawnX: 9000, SpawnZ: 13000}
	for _, q := range []*Player{{Class: 1}, nil} {
		if druidPeaceLocked(golem, q) || druidPeaceLocked(badger, q) {
			t.Error("the dome's golem or the glade's badger leaves a non-druid be")
		}
	}
}
