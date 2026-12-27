package entity

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// Live petition 7696 ("the ones in Halas, like rats, bats, etc are moving
// faster than normal for their pathing animation"): a creature wanders at its
// own body's pace (bodywalk.go).

const (
	ratModel   = 0x12098D20
	giantModel = 0x00A124DE
)

// strolls walks npc's wander for d and gives the paces it was seen at and its
// share of the time on its feet.
func strolls(w *World, npc *NPC, d time.Duration) (slowest, fastest float32, feet float64, rests []time.Duration) {
	slowest = math.MaxFloat32
	walked, all := 0, 0
	var from time.Time
	run(w, time.Now(), d, func(now time.Time) {
		all++
		if !npc.moving() {
			if from.IsZero() {
				from = now
			}
			return
		}
		if !from.IsZero() {
			rests = append(rests, now.Sub(from))
			from = time.Time{}
		}
		walked++
		v := float32(math.Hypot(float64(npc.VelX), float64(npc.VelZ)))
		slowest, fastest = min(slowest, v), max(fastest, v)
	})
	return slowest, fastest, float64(walked) / float64(all), rests
}

func TestACreatureWandersAtItsBodysOwnPace(t *testing.T) {
	near := func(a, b float32) bool { return math.Abs(float64(a-b)) < 0.05 }
	for _, c := range []struct {
		name  string
		model int64
		size  float32
		want  float32
	}{
		{"a rat of size 1", ratModel, 1, 2.4},
		{"a rat with no size given", ratModel, 0, 2.4},
		{"a small rat", ratModel, 0.75, 1.8},
		{"a tiny rat is no slower than a creep", ratModel, 0.1, bodyWalkLeast},
		{"a rat as big as a horse walks as a man does, not faster", ratModel, 4, NPCWalkSpeed},
		{"a giant's stride is not lengthened past the walk", giantModel, 1, NPCWalkSpeed},
		{"a body nobody measured", creatureModel, 0.5, NPCWalkSpeed},
	} {
		w := roamWorld(t)
		w.SetBodyWalks(map[uint32]float32{ratModel: 2.4, giantModel: 6.8})
		npc := addNPC(w, 100, "large rat", 1005, 1000, c.model, 0)
		npc.Size = c.size
		slowest, fastest, feet, rests := strolls(w, npc, 30*time.Minute)
		// its last step to a leg's end may be a short one, never a faster one
		if !near(fastest, c.want) {
			t.Errorf("%s: walks at %.2f, want %.2f (slowest step %.2f)", c.name, fastest, c.want, slowest)
		}
		// as much of the time on its feet as any other: its rests as much longer as its walk is slower
		if feet < 0.35 || feet > 0.65 {
			t.Errorf("%s: on its feet %.0f%% of the time, want about half", c.name, feet*100)
		}
		least := time.Duration(float64(roamRestMin) * float64(NPCWalkSpeed/c.want))
		most := time.Duration(float64(roamRestMax)*float64(NPCWalkSpeed/c.want)) + 250*time.Millisecond
		for i, r := range rests {
			if i > 0 && (r < least-250*time.Millisecond || r > most) { // the first is roamFirstRest's
				t.Errorf("%s: rested %v, want %v to %v", c.name, r, least, most)
				break
			}
		}
	}
}

// A GM's own speed for a name goes before its body's, and a creature that
// grows or takes another body walks at the new one's pace from its next step.
func TestABodysPaceGivesWayToItsNamesOwnAndFollowsItsBody(t *testing.T) {
	w := roamWorld(t)
	npc := addNPC(w, 100, "large rat", 1005, 1000, ratModel, 0)
	npc.Size = 1
	if v := w.moveKindLocked(npc).speed; v != NPCWalkSpeed {
		t.Fatalf("with no paces known: %v, want %v", v, NPCWalkSpeed)
	}
	w.SetBodyWalks(map[uint32]float32{ratModel: 2, giantModel: 6})
	if v := w.moveKindLocked(npc).speed; v != 2 {
		t.Fatalf("the paces set: %v, want 2", v)
	}
	npc.Size = 1.5
	if v := w.moveKindLocked(npc).speed; v != 3 {
		t.Fatalf("grown half as big again: %v, want 3", v)
	}
	npc.ModelID = giantModel
	if v := w.moveKindLocked(npc).speed; v != NPCWalkSpeed {
		t.Fatalf("a giant's body: %v, want %v", v, NPCWalkSpeed)
	}
	npc.ModelID, npc.Size = ratModel, 1
	w.SetMoveRules(map[string]database.NPCMoveRule{"large rat": {Roam: true, Speed: 4}})
	if v := w.moveKindLocked(npc).speed; v != 4 {
		t.Fatalf("a GM's 4 for large rats: %v", v)
	}
}

func TestTheBodiesWalksAreReadAndABadLineRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "walks.txt")
	write := func(s string) {
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("# the bodies' walking pace\n12098D20 2.40\n\n70D898C6 5.00 # a man\n")
	m, err := LoadBodyWalks(path)
	if err != nil || len(m) != 2 || m[ratModel] != 2.4 || m[humanModel] != 5 {
		t.Fatalf("read %v, %v", m, err)
	}
	for _, bad := range []string{"12098D20\n", "12098D20 fast\n", "rat 2.4\n", "12098D20 0\n", "12098D20 -1\n", "12098D20 NaN\n", "12098D20 2.4 3\n"} {
		write(bad)
		if m, err := LoadBodyWalks(path); err == nil {
			t.Errorf("%q read as %v", bad, m)
		}
	}
	if _, err := LoadBodyWalks(filepath.Join(t.TempDir(), "none.txt")); !os.IsNotExist(err) {
		t.Errorf("no file: %v", err)
	}
}
