package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

func roadOf(width float32, pts ...[2]float32) []database.Road {
	return []database.Road{{ID: 1, Name: "road", Width: width, Points: pts}}
}

// The rule a leg at a time: onto a road and along it refused, across it, beside it and off it taken;
// a creature that is no wildlife, another world, and no roads at all held to nothing.
func TestAWildLegCrossesARoadButDoesNotKeepToIt(t *testing.T) {
	w := roamWorld(t)
	w.SetRoads(roadOf(14, [2]float32{800, 1000}, [2]float32{1200, 1000})) // on it within 10 of z 1000
	npc := addNPC(w, 100, "beetle", 1000, 980, creatureModel, 0)
	orc := addNPC(w, 101, "orc pawn", 1000, 980, creatureModel, 0)
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, c := range []struct {
		what         string
		fx, fz, x, z float32
		want         bool
	}{
		{"onto it", 1000, 980, 1000, 1000, true},
		{"onto its edge", 1000, 980, 1000, 991, true},
		{"straight across", 1000, 980, 1000, 1020, false},
		{"across at a slant", 1000, 985, 1030, 1015, false},
		{"along it, both ends off", 1000, 989, 1070, 1011, true},
		{"beside it", 1000, 985, 1060, 985, false},
		{"off it from the middle", 1000, 1000, 1010, 1020, false},
		{"on along it from the middle", 1000, 1000, 1040, 1000, true},
	} {
		npc.X, npc.Z = c.fx, c.fz
		if got := w.legOnRoadLocked(npc, c.x, c.z); got != c.want {
			t.Errorf("%s: refused %v, want %v", c.what, got, c.want)
		}
	}
	if w.legOnRoadLocked(orc, 1000, 1000) {
		t.Error("a creature that is no wildlife is held to the roads")
	}
	npc.X, npc.Z, npc.World = 1000, 980, 1
	if w.legOnRoadLocked(npc, 1000, 1000) {
		t.Error("another world's road")
	}
}

// Over two hours beside a road a beetle rests on both its sides, never on it; the control, with no
// roads, rests on it. One spawned on it leaves it and does not come back to rest there.
func TestWildlifeRestsOnBothSidesOfARoadNotOnIt(t *testing.T) {
	const half = 10
	rests := func(roads []database.Road, spawnZ float32) (near, on, far int) {
		w := roamWorld(t)
		w.SetRoads(roads)
		npc := addNPC(w, 100, "beetle", 1000, spawnZ, creatureModel, 0)
		was, left := false, spawnZ < 1000-half
		run(w, time.Now(), 2*time.Hour, func(time.Time) {
			if was && !npc.roam.walking {
				switch {
				case npc.Z < 1000-half:
					near, left = near+1, true
				case npc.Z > 1000+half:
					far, left = far+1, true
				case left:
					on++
				}
			}
			was = npc.roam.walking
		})
		return
	}
	road := roadOf(14, [2]float32{800, 1000}, [2]float32{1200, 1000})
	if _, on, _ := rests(nil, 975); on == 0 {
		t.Fatal("the control never rested on the road: the test shows nothing")
	}
	for _, z := range []float32{975, 1000} {
		near, on, far := rests(road, z)
		if on != 0 {
			t.Errorf("spawned at z %.0f: rested on the road %d times", z, on)
		}
		if near < 50 || far < 50 {
			t.Errorf("spawned at z %.0f: rested %d and %d times on its sides: the road parts it from its ground", z, near, far)
		}
	}
}

// One whose whole ground is road wanders it rather than stand.
func TestWildlifeWithNothingButRoadStillWanders(t *testing.T) {
	w := roamWorld(t)
	w.SetRoads(roadOf(200, [2]float32{800, 1000}, [2]float32{1200, 1000}))
	npc := addNPC(w, 100, "beetle", 1000, 1000, creatureModel, 0)
	npc.RoamRadius = 30
	moved := false
	run(w, time.Now(), 5*time.Minute, func(time.Time) { moved = moved || distXZ(npc.X, npc.Z, 1000, 1000) > 5 })
	if !moved {
		t.Error("it stood")
	}
}

// Table roads: a good row read as written, a bad one left out and named, and what a row may be.
func TestRoadsAreReadFromTheirTable(t *testing.T) {
	for _, bad := range []struct {
		world  int
		width  float64
		points string
	}{{30, 16, "[[0,0],[1,1]]"}, {0, 1, "[[0,0],[1,1]]"}, {0, 16, "[[0,0]]"}, {0, 16, "[[0,0],[1]]"}, {0, 16, "x"}, {0, 16, "[[0,0],[1,999999]]"}} {
		if _, err := database.ParseRoad(bad.world, bad.width, bad.points); err == nil {
			t.Errorf("%v taken", bad)
		}
	}
	r, err := database.ParseRoad(2, 16, "[[-5,10],[20,-30.5]]")
	if err != nil || r.World != 2 || len(r.Points) != 2 || r.Points[1] != [2]float32{20, -30.5} {
		t.Errorf("%+v %v", r, err)
	}
	w := NewWorld()
	w.SetRoads([]database.Road{r})
	if roadHalfAt(w.roads.byWorld[2], -5, 10) != 11 || roadHalfAt(w.roads.byWorld[2], 20, -30) != 11 || roadHalfAt(w.roads.byWorld[2], 40, 10) != 0 {
		t.Error("a road over the world's middle is not found where it lies")
	}
}
