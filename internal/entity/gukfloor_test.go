package entity

import (
	"testing"

	"github.com/eqoa/server/internal/worlds"
)

// floorMarksOn turns the Heroic Guk floor markers on for one test
// (world.guk_floor_marks; off by default).
func floorMarksOn(t *testing.T) {
	t.Helper()
	was := gukFloorMarks.Load()
	SetGukFloorMarks(true)
	t.Cleanup(func() { SetGukFloorMarks(was) })
}

// Off (the default: their art is not served), no floor marker is spawned,
// and the encounter runs on: its mists still come and go.
func TestShutakiFloorMarksOffByDefault(t *testing.T) {
	if gukFloorMarks.Load() {
		t.Fatal("world.guk_floor_marks is on by default")
	}
	r, in, b := shutakiRig(t, "heirloom")
	f, w := in.shutaki, r.w
	if !w.TalkShutaki(r.ps[0], b.ServerID) {
		t.Fatal("Shutaki did not engage")
	}
	for i, id := range f.floors {
		if id != 0 || w.NPCs[id] != nil {
			t.Fatalf("floor %d spawned with the markers off: id %d", i, id)
		}
	}
	for _, n := range w.NPCs {
		if n.Instance == in.id && (n.Name == "Spore Glow" || n.Name == "Exposed Ground" || len(n.Name) > 5 && n.Name[len(n.Name)-5:] == " Lane") {
			t.Fatalf("a floor marker %q spawned with the markers off", n.Name)
		}
	}
	w.spellHitLocked(r.ps[0], r.ss[0], b, 10000, numberProc)
	if !b.shutakiMist {
		t.Fatal("the mist did not come with the markers off")
	}
	w.dungeonCloseLocked(in, "test", r.now)
}

func TestShutakiFloorSignals(t *testing.T) {
	floorMarksOn(t)
	r, in, b := shutakiRig(t, "heirloom")
	f, w := in.shutaki, r.w
	if f.floors[0] != 0 || !w.TalkShutaki(r.ps[0], b.ServerID) {
		t.Fatal("floor must appear on engage")
	}
	check := func(mist bool) {
		t.Helper()
		for i, bed := range shutakiBeds {
			a := worlds.GreenSporeFloor
			if bed.pr == shutakiBlue {
				a = worlds.BlueSporeFloor
			}
			model := a.Ready
			if mist {
				model = a.Unsafe
				if bed.pr == f.color {
					model = a.Safe
				}
			}
			n := w.NPCs[f.floors[i]]
			if n == nil || n.Instance != in.id || n.ModelID != model || n.Size != shutakiRadius || n.X != bed.x || n.Z != bed.z || n.Y <= shutakiFloor {
				t.Fatalf("floor %d does not match cover", i)
			}
		}
	}
	check(false)
	for range 3 {
		prev := f.floors
		w.spellHitLocked(r.ps[0], r.ss[0], b, 10000, numberProc)
		check(true)
		for _, id := range prev {
			if w.NPCs[id] != nil {
				t.Fatal("superseded floor still visible")
			}
		}
		for range shutakiPulses {
			for _, bed := range shutakiBeds {
				if bed.pr == f.color {
					w.putAtLocked(r.ps[0], 14, bed.x, shutakiFloor, bed.z)
					break
				}
			}
			w.stepShutakiLocked(in, f.next)
		}
		check(false)
	}
	last := f.floors
	w.dungeonCloseLocked(in, "test", r.now)
	for _, id := range last {
		if w.NPCs[id] != nil {
			t.Fatal("floor survived close")
		}
	}
}
