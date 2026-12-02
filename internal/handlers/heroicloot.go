package handlers

import (
	"log"
	"time"

	"github.com/eqoa/server/internal/database"
)

// rollHeroicMarks is a heroic boss's marks, each its own drop: DropCount picks
// of any role, each role as likely. With DropEachRole every role's mark drops
// once first, and only the marks past those are picked (Nagafen's and the Sky
// Twins': the four roles' and one of any; jibrish, 2026-11-30).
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
	if set.DropEachRole {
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
