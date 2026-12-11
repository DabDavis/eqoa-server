package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// A creature whose row holds nothing shows the weapon and shield its spawn rolled (Garrak, Heirloom
// ticket 4406), on a body that holds items; wildlife, a townsperson and a fixed look never do.
func TestABareCreatureShowsItsLoot(t *testing.T) {
	was := bodySwings.Load()
	SetBodySwings(map[uint32]BodySwings{0x12345678: {Holds: true}})
	defer bodySwings.Store(was)
	shield := database.CharInventoryEntry{Pattern: database.ItemPatternRecord{EquipSlot: database.ItemSlotShield, Model: 0x7E0000AA}}
	rows := []heldRow{
		{601, "gnoll scout", 0, 0, 0, 0},
		{602, "Golgareht", 0, 0, 0, 0}, // named, nothing hard coded
		{603, "young wolf", 0, 0, 0, 0},
		{604, "town crier", 0x80, 0, 0, 0},
		{605, "Vallon Zek", 0, 0, 0, heldShieldModel}, // named, its look fixed
		{606, "gnoll pawn", 0, 0, 0, 0},               // rolls nothing it can hold
		{607, "gnoll axeman", 0, 0, 0, 0},
	}
	w := heldWorld(t, DefaultHeldGear, rows, 3)
	items := map[string][]database.CharInventoryEntry{}
	for _, r := range rows {
		items[r.name] = []database.CharInventoryEntry{lootSword, shield}
	}
	items["gnoll pawn"] = nil
	items["gnoll axeman"] = []database.CharInventoryEntry{lootAxe, shield}
	r := &lootRoll{by: items}
	if len(w.spawnLoot.asks) != 0 {
		t.Fatalf("the start asks for %d bare creatures", len(w.spawnLoot.asks))
	}
	w.Players[1] = &Player{X: 2100, Z: 2000}
	w.askSpawnLootNear()
	if len(w.spawnLoot.asks) != 4 {
		t.Errorf("asks near a player: %v, want 601, 602, 606, 607", w.spawnLoot.asks)
	}
	w.rollSpawnLoot(r.roll, 20)
	check := func(w *World, when string) {
		t.Helper()
		for id, want := range map[EntityID][3]int{
			601: {lootSwordLook, 0, 0x7E0000AA}, 602: {lootSwordLook, 0, 0x7E0000AA}, 603: {}, 604: {},
			605: {0, 0, heldShieldModel}, 606: {}, 607: {lootAxeLook, 0, 0},
		} {
			if got := carried(w.NPCs[id]); got != want {
				t.Errorf("%s: %d shows %08X, want %08X", when, id, got, want)
			}
		}
		if got := w.NPCs[601].PrimaryType; got != 1 {
			t.Errorf("%s: its hand's attack type is %d, want 1", when, got)
		}
	}
	check(w, "near")
	if _, ok := w.SpawnLootOf(w.NPCs[601]); !ok {
		t.Error("the loot it shows is not its corpse's")
	}
	if _, ok := w.SpawnLootOf(w.NPCs[606]); ok {
		t.Error("a roll that shows nothing is kept")
	}
	w.askSpawnLootNear()
	if len(w.spawnLoot.asks) != 0 {
		t.Errorf("asked again: %v", w.spawnLoot.asks)
	}
	// a keep restart carries the look
	w2 := heldWorld(t, DefaultHeldGear, rows, 4)
	w2.RestoreNPCs(w.KeepNPCs())
	check(w2, "kept")
	// the next life rolls anew, and shows nothing where it rolled nothing
	npc := w.NPCs[601]
	w.mu.Lock()
	npc.Dead, npc.DeathTime = true, time.Now()
	w.respawnNPCLocked(npc)
	w.mu.Unlock()
	if got := carried(npc); got != [3]int{} || npc.PrimaryType != 0 {
		t.Errorf("back from its death it shows %08X (type %d) before its roll", got, npc.PrimaryType)
	}
	r.by["gnoll scout"] = nil
	w.rollSpawnLoot(r.roll, 20)
	if got := carried(npc); got != [3]int{} || npc.lootAsk == nil {
		t.Errorf("its next life shows %08X", got)
	}
}
