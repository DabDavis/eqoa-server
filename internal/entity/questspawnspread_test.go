package entity

import (
	"math"
	"testing"
)

// A step's spawns stand apart round the player's front, a body's width and
// questSpawnGap between them, a big body farther out, and all come at the
// player (jib board #1592/#1602: four separate spawn events of one copy each
// stood on one spot). The control: a single copy of a man's body stands
// QuestSpawnAhead in front, as ever.
func TestAStepsQuestSpawnsStandApart(t *testing.T) {
	const big uint32 = 0x0B16B0D1
	SetModelRadii(map[uint32]float32{humanBody: humanRadius, big: 6})
	t.Cleanup(func() { SetModelRadii(nil) })
	f := newAggroFix(t, 10)
	f.p.Facing = 0
	f.npc(2001, "Rotting Thing", 11, humanBody, 1300, 1300)
	f.npc(2002, "Great Beast", 11, big, 1400, 1400)

	id, _, ok := f.w.SpawnForQuestOf("rotting thing", f.p, true, 0, 1)
	if !ok {
		t.Fatal("no copy")
	}
	if d := DistanceBetween(f.p, f.w.NPCs[id]); math.Abs(float64(d-QuestSpawnAhead)) > 0.01 {
		t.Errorf("one copy of a man's body stands %.2f off, want %v", d, QuestSpawnAhead)
	}
	if id, _, _ := f.w.SpawnForQuestOf("great beast", f.p, true, 0, 1); DistanceBetween(f.p, f.w.NPCs[id]) < 6+1 {
		t.Errorf("a big body alone stands %.2f off: on the player", DistanceBetween(f.p, f.w.NPCs[id]))
	}

	for _, c := range []struct {
		name string
		edge float32
		n    int
	}{{"rotting thing", humanRadius, 2}, {"rotting thing", humanRadius, 4}, {"rotting thing", humanRadius, 12}, {"great beast", 6, 3}} {
		var got []*NPC
		for i := 0; i < c.n; i++ {
			id, _, ok := f.w.SpawnForQuestOf(c.name, f.p, true, i, c.n)
			if !ok {
				t.Fatalf("%s %d of %d: no copy", c.name, i, c.n)
			}
			got = append(got, f.w.NPCs[id])
		}
		for i, a := range got {
			if !f.attacks(a) {
				t.Errorf("%s %d of %d is not at the player", c.name, i, c.n)
			}
			if d := DistanceBetween(f.p, a); d < c.edge+QuestSpawnAhead-0.01 {
				t.Errorf("%s %d of %d stands %.2f off the player", c.name, i, c.n, d)
			}
			// in front: z ahead of the player (facing 0 is +z) or level with it
			if a.Z < f.p.Z-0.01 {
				t.Errorf("%s %d of %d stands behind the player (z %.2f)", c.name, i, c.n, a.Z-f.p.Z)
			}
			for j := i + 1; j < len(got); j++ {
				if d := DistanceBetween(a, got[j]); d < 2*c.edge+1 {
					t.Errorf("%s %d and %d of %d stand %.2f apart, want %.2f at least", c.name, i, j, c.n, d, 2*c.edge+1)
				}
			}
		}
	}
}
