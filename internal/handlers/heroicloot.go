package handlers

import (
	"log"
	"time"

	"github.com/eqoa/server/internal/database"
)

// rollHeroicMarks gives each guaranteed mark its own drop, then picks
// additional marks with equal odds for each role up to DropCount.
func (h *NPCWindowHandler) rollHeroicMarks(boss string) []database.CharInventoryEntry {
	set := database.HeroicMarksFor(boss)
	if set == nil {
		return nil
	}
	marks := make([]database.CharInventoryEntry, 0, len(set.Roles))
	for _, role := range set.Roles {
		mark, ok, err := h.inv.ItemPatternByID(role.MarkID)
		if err != nil || !ok {
			log.Printf("Heroic loot: %s's mark %d unavailable: %v", set.Name, role.MarkID, err)
			return nil
		}
		marks = append(marks, database.CharInventoryEntry{Pattern: mark, StackLeft: 1, EquipLoc: -1})
	}
	count := set.DropCount
	if count <= 0 {
		count = 2 + h.raidIntn(3)
	}
	drops := make([]database.CharInventoryEntry, 0, count)
	for range set.DropsPerRole {
		drops = append(drops, marks...)
	}
	for len(drops) < count {
		drops = append(drops, marks[h.raidIntn(len(marks))])
	}
	return drops
}

func lootLockoutFor(patternID int) database.LootLockout {
	if set := database.HeroicMarksForPattern(patternID); set != nil && set.LootLockoutHours > 0 {
		return database.LootLockout{Key: "heroic:" + set.Boss, Name: set.Name,
			Duration: time.Duration(set.LootLockoutHours) * time.Hour}
	}
	return database.LootLockout{}
}
