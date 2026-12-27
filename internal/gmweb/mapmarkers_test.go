package gmweb

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"

	"github.com/eqoa/server/internal/entity"
)

// markersAsValues is map_markers' answer as it was made until 2026-12-27: every
// NPC's whole state, its marker a row of values.
func markersAsValues(states []entity.NPCState) ([][7]any, []string) {
	index := map[string]int{}
	var names []string
	npcs := make([][7]any, 0, 4096)
	for _, n := range states {
		i, ok := index[n.Name]
		if !ok {
			i = len(names)
			index[n.Name] = i
			names = append(names, n.Name)
		}
		flags := 0
		if n.Dead {
			flags |= 1
		}
		if n.Temporary {
			flags |= 2
		}
		if n.Faction == entity.FactionHostile {
			flags |= 4
		}
		npcs = append(npcs, [7]any{n.ID, round1(n.X), round1(n.Z), n.Level, n.NPCType, flags, i})
	}
	return npcs, names
}

// The markers written at once are byte for byte the ones made as values first,
// for every kind of NPC, one world and all of them, more of them than one hold
// of the world's lock reads.
func TestMapMarkersAreTheSameBytes(t *testing.T) {
	w := entity.NewWorld()
	coords := []float32{0, -0.04, 0.05, 1234.5678, -98.25, 33554432, 1e7 + 0.5, 25279.49}
	for i := range 5000 {
		n := &entity.NPC{ServerID: entity.EntityID(9_000_000 - 7*i), Name: []string{"a rat", "Guard \"Q\" <b>", "Dûnn", ""}[i%4], World: uint8(i % 3),
			X: coords[i%len(coords)] + float32(i)/16, Z: -coords[(i/3)%len(coords)], Level: i % 61, NPCType: 128 * (i % 2),
			Dead: i%5 == 0, Temporary: i%11 == 0, Faction: byte(i % 4), HP: 10, MaxHP: 10}
		w.NPCs[n.ServerID] = n
	}
	for _, world := range []int{0, 1, 2, 3, -1} {
		values, wantNames := markersAsValues(w.NPCStates(world))
		want, err := json.Marshal(values)
		if err != nil {
			t.Fatal(err)
		}
		got, names := mapMarkers(w.NPCMarks(world))
		if string(got) != string(want) {
			t.Fatalf("world %d: %d bytes, %d as values", world, len(got), len(want))
		}
		if !reflect.DeepEqual(names, wantNames) {
			t.Fatalf("world %d: names %q, want %q", world, names, wantNames)
		}
		if whole, err := json.Marshal(map[string]any{"npcs": got, "names": names}); err != nil || !json.Valid(whole) {
			t.Fatalf("world %d: the answer: %v", world, err)
		}
		if world == 3 && string(got) != "[]" {
			t.Fatalf("an empty world: %s", got)
		}
	}
	// what JSON has no number for is 0, not an answer cut short
	if got, _ := mapMarkers([]entity.NPCMark{{ID: 1, X: float32(math.NaN()), Z: float32(math.Inf(1))}}); string(got) != "[[1,0,0,0,0,0,0]]" {
		t.Fatalf("no number: %s", got)
	}
}
