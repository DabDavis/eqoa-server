package entity

import (
	"math/rand"
	"slices"
	"testing"
)

// The one walk for every player at once (nearany.go) finds what a query for each
// of them finds together: over crowds, players alone, two worlds and the copies
// of an instanced one, on the index's edges and beyond them.
func TestNearAnyIsEveryQuery(t *testing.T) {
	const homeWorld uint8 = 211
	SetInstancedWorld(homeWorld, true)
	defer SetInstancedWorld(homeWorld, false)
	rnd := rand.New(rand.NewSource(3))
	const r = 1000
	most := 0
	for round := range 40 {
		w := NewWorld()
		b := w.SpatialIndex.bounds
		at := func() (x, z float32) {
			switch rnd.Intn(4) {
			case 0: // anywhere
				return b.X + rnd.Float32()*b.Width, b.Y + rnd.Float32()*b.Height
			case 1: // a town
				return b.X + b.Width/2 + rnd.Float32()*300, b.Y + b.Height/2 + rnd.Float32()*300
			}
			return b.X + b.Width/2 + float32(rnd.NormFloat64())*2500, b.Y + b.Height/2 + float32(rnd.NormFloat64())*2500
		}
		for i := range 3000 {
			x, z := at()
			npc := &NPC{ServerID: EntityID(1000 + i), Name: "beetle", X: x, Z: z, SpawnX: x, SpawnZ: z, World: uint8(rnd.Intn(2))}
			if rnd.Intn(5) == 0 {
				npc.World, npc.Instance = homeWorld, uint32(rnd.Intn(4))
			}
			w.NPCs[npc.ServerID] = npc
			w.SpatialIndex.Insert(npc.ServerID, x, z)
		}
		for i := range []int{0, 1, 3, 200}[round%4] {
			x, z := at()
			p := &Player{ServerID: EntityID(1 + i), X: x, Z: z, World: uint8(rnd.Intn(2))}
			if rnd.Intn(4) == 0 {
				p.World, p.Instance = homeWorld, uint32(rnd.Intn(4))
			}
			w.Players[p.ServerID] = p
			w.SpatialIndex.Insert(p.ServerID, x, z)
		}
		want := map[EntityID]bool{}
		var points []nearPoint
		for _, p := range w.Players {
			points = append(points, nearPoint{p.X, p.Z, nearPlaceOf(p), p})
			for id, npc := range w.NPCs {
				if dx, dz := npc.X-p.X, npc.Z-p.Z; dx*dx+dz*dz <= r*r && w.SpatialIndex.bounds.Contains(npc.X, npc.Z) && w.npcSharesLocked(npc, p) {
					want[id] = true
				}
			}
		}
		var s nearSearch
		s.find(w.SpatialIndex, points, r)
		var got []EntityID
		n := 0
		for k := range s.leaves {
			l := &s.leaves[k]
			if l.at != n {
				t.Fatalf("round %d: leaf %d begins at %d, want %d", round, k, l.at, n)
			}
			n += len(l.entries)
			most = max(most, len(l.whole)+len(l.some))
			for i := range l.entries {
				if npc := w.NPCs[l.entries[i].ID]; npc != nil && l.sharesNearLocked(w, i, npc, s.r2) {
					got = append(got, npc.ServerID)
				}
			}
		}
		if n != s.total {
			t.Errorf("round %d: %d entries in the leaves, not the %d told", round, n, s.total)
		}
		if len(got) != len(want) {
			t.Errorf("round %d: %d creatures near a player, want %d", round, len(got), len(want))
		}
		for _, id := range got {
			if !want[id] {
				t.Errorf("round %d: creature %d is near no player", round, id)
			}
		}
		if slices.Sort(got); len(slices.Compact(got)) != len(want) {
			t.Errorf("round %d: a creature found twice", round)
		}
	}
	t.Logf("a leaf asked of %d players at the most", most)
}
