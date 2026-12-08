package handlers

import (
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// lootRatesRolls is the ways TestLootRatesBeforeAndAfter compares: the
// corpse's roll at its first opening (a creature that shows no loot, or was
// killed before its spawn's roll was kept), and the spawn's roll kept on the
// creature (entity/spawnlook.go) and held by its corpse.
func lootRatesRolls() map[string]ratesRoll {
	return map[string]ratesRoll{
		"at the corpse": corpseLoot,
		"at the spawn": func(h *NPCWindowHandler, npc *entity.NPC, seed uint64) ([]database.CharInventoryEntry, int) {
			h.lootSeed = func(*entity.NPC) uint64 { return seed }
			kept := h.RollSpawnLoot(npc)
			h.lootSeed = func(*entity.NPC) uint64 { return seed ^ 0xBAD5EED } // other dice: the kept roll is what counts
			h.spawnLoot = func(*entity.NPC) (entity.SpawnLoot, bool) { return kept, true }
			defer func() { h.spawnLoot = nil }()
			c := h.rollCorpse(npc, npcDiedForRates, npc.Level)
			h.lootSeed = nil
			items := append([]database.CharInventoryEntry(nil), c.items...)
			for _, s := range c.shares {
				items = append(items, s.rec)
			}
			return items, c.tunar
		},
	}
}
