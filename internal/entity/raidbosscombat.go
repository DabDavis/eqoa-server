package entity

import (
	"fmt"

	"github.com/eqoa/server/internal/database"
)

// LoadRaidBossCombat reads the shard's curated #raidboss list, independent of
// the HP and loot rules used by #raidboss all and Testing Heroes.
func (w *World) LoadRaidBossCombat(db *database.SQLiteDB) error {
	names, err := db.RaidBossList()
	if err != nil {
		return fmt.Errorf("raidbosslist: %w", err)
	}
	w.setRaidBossCombat(names)
	return nil
}

func (w *World) setRaidBossCombat(names []string) {
	listed := make(map[string]bool, len(names))
	for _, key := range names {
		listed[key] = true // RaidBossList already returns NPCClassKey keys
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.sets.listedBosses = listed
	for _, n := range w.NPCs {
		w.applyRaidBossCombatLocked(n)
		if n.raidBossCombat() {
			// A GM may list a creature mid-fight. Keep the damage and
			// other components of any effect already on it.
			for _, e := range n.Effects {
				e.clearRootAndSnare()
			}
		}
	}
}

func (w *World) applyRaidBossCombatLocked(n *NPC) {
	n.listedRaidBoss = w.sets.listedBosses != nil && w.sets.listedBosses[database.NPCClassKey(n.Name)]
}

// The level 60 epic encounters keep their usual pace. They still use
// raidBossCombat for root, snare and charm immunity.
func (n *NPC) raidBossSoW() bool {
	return n.raidBossCombat() && !database.IsLevel60EpicBoss(n.Name)
}

func (n *NPC) raidBossCombat() bool {
	if n.Owner != 0 || n.Charm != nil || n.petOf != 0 || n.add != nil || !balanced(n) {
		return false
	}
	if n.listedRaidBoss || n.icetombKing || n.mythic != nil || n.skyTwins != nil {
		return true
	}
	// Trigger raids share the regular dungeon map. Only the boss tier of
	// their instance spawns gets the rule (heroic_raids2_20261128.py).
	return n.Instance != 0 && n.stepPlaced && n.TemplateName() == "dungeon boss"
}
