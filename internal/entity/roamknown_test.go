package entity

import (
	"testing"
	"time"
)

// roamknown_test.go — the wander's roamers known to be in the world by their own
// word, the map not asked (npcsets.go's inWorldLocked; 2026-11-29's known roamers
// before), changes nothing: two worlds seeded alike, one asking the map of every roamer
// every tick (npcAskMap, the way before) and one not, through creatures taken out
// of the world and put back by dropNPCLocked and putNPCLocked, a creature
// made again under its id (a new NPC), creatures taken out and put back by
// hand (a test's way, the map's size), new creatures put in, all between the
// looks for the roamers and at them, stay the same tick for tick.

func TestRoamKnownChangesNothing(t *testing.T) {
	defer func(v bool) { npcAskMap = v }(npcAskMap)
	const n = 300
	wa, na := roamRestWorld(t, n)
	wb, nb := roamRestWorld(t, n)
	for _, r := range []struct {
		w    *World
		npcs []*NPC
	}{{wa, na}, {wb, nb}} { // put in as the server puts them, the map's size known
		clear(r.w.NPCs)
		for _, npc := range r.npcs {
			r.w.putNPCLocked(npc)
		}
	}
	start := time.Unix(1_800_000_000, 0)
	// the same events in both, by tick (their NPCs by index: a remade one
	// takes the place of the old in the list)
	event := func(w *World, npcs []*NPC, tick int) {
		switch tick % 100 {
		case 13: // out of the world by the hook, the roamers keeping them
			for i := 2; i < n; i += 17 {
				w.dropNPCLocked(npcs[i])
			}
		case 16: // and back before the creatures are found again
			for i := 2; i < n; i += 17 {
				w.putNPCLocked(npcs[i])
			}
		case 33: // made again under its id: the roamers' old one is no more the map's
			for i := 4; i < n; i += 23 {
				old := npcs[i]
				nn := &NPC{ServerID: old.ServerID, Name: old.Name, X: old.X, Z: old.Z, SpawnX: old.SpawnX, SpawnZ: old.SpawnZ,
					ModelID: old.ModelID, NPCType: old.NPCType, Level: old.Level, HP: old.HP, MaxHP: old.MaxHP, Dummy: old.Dummy}
				w.applyNPCSettingsLocked(nn)
				w.putNPCLocked(nn)
				npcs[i] = nn
			}
		case 51: // out by hand, as tests do
			for i := 6; i < n; i += 29 {
				delete(w.NPCs, npcs[i].ServerID)
			}
		case 55: // and back by hand
			for i := 6; i < n; i += 29 {
				w.NPCs[npcs[i].ServerID] = npcs[i]
			}
		case 70: // one more creature, by the hook, at a look's tick
			id := EntityID(10_000 + tick)
			x, z := float32(1000+(tick%40)*3), float32(1010)
			nn := &NPC{ServerID: id, Name: "beetle", X: x, Z: z, SpawnX: x, SpawnZ: z, ModelID: creatureModel, Level: 5, HP: 50, MaxHP: 50}
			w.applyNPCSettingsLocked(nn)
			w.putNPCLocked(nn)
			w.SpatialIndex.Insert(id, x, z)
		}
	}
	now := start
	moved, fast := 0, 0
	for tick := 0; tick < 900; tick++ {
		for _, r := range []struct {
			w    *World
			npcs []*NPC
			ask  bool
		}{{wa, na, false}, {wb, nb, true}} {
			npcAskMap = r.ask
			event(r.w, r.npcs, tick)
			r.w.TickCount++
			if !r.ask && len(r.w.NPCs) == r.w.npcLen {
				fast++
			}
			r.w.roamSystem(now)
		}
		for i := range na {
			a, b := roamRestState(na[i]), roamRestState(nb[i])
			if a != b {
				t.Fatalf("tick %d, creature %d: known %s, asked %s", tick, i, a, b)
			}
			if na[i].moving() {
				moved++
			}
		}
		if len(wa.roamers) != len(wb.roamers) {
			t.Fatalf("tick %d: %d roamers known, %d asked", tick, len(wa.roamers), len(wb.roamers))
		}
		now = now.Add(100 * time.Millisecond)
	}
	if moved == 0 || fast < 600 {
		t.Fatalf("the test tests little: %d creature-ticks walking, %d ticks on the known way of 900", moved, fast)
	}
	t.Logf("%d creature-ticks walking of %d; %d ticks of 900 on the known way", moved, 900*n, fast)
}
