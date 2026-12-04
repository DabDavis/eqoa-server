package handlers

import (
	"math"

	"github.com/eqoa/server/internal/database"
)

// A Relive's own gear, scaled (the owner, 2026-12-03, Heirloom petition 3890: "gear is also locked ... i cant swap
// between my high level bows or armor"). Until then a Relive was refused while anything worn but an
// heirloom asked a level above the one picked, and while reliving such an item could not go on
// (equip.go's cannotWear: the player's level, the Relive level, below the record's). The owner's
// answer: allow the character's own gear while reliving, its stats scaled down to the Relive level.
//
// So a reliving character's view of a wearable record (database.PatternView, the heirlooms' view:
// its items as they are read, the worn gear's stats, its inventory in a MemoryDump, a merchant's
// list for it) that asks a level above the Relive level asks the Relive level, and its figures are
// times the Relive level over the record's: its stats, hit points and power, HoT and PoT, AC,
// resists and its weapon's damage, each at least 1 where it had any (Plate of 55's 300 AC at Relive
// 30 is 164). Its range, proc, slot and the rest are its own. An heirloom is its own view as before
// (the best of its role at the wearer's level). The proportion is ours, as the spells' is
// (entity/relivescale.go). The Relive's start and end send a MemoryDump and refresh the worn gear
// (relive.go), so the client and the server's figures turn with it.

// NoteRelive is the character's Relive level for its gear's view; 0 is none.
func (h *Heirlooms) NoteRelive(serverID uint32, level int) {
	if h == nil || serverID == 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if level <= 0 {
		delete(h.relive, serverID)
		return
	}
	if h.relive == nil {
		h.relive = map[uint32]int{}
	}
	h.relive[serverID] = level
}

// reliveLevel is the character's Relive level as NoteRelive left it, 0 none.
func (h *Heirlooms) reliveLevel(serverID uint32) int {
	if h == nil {
		return 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.relive[serverID]
}

// reliveGearView scales a wearable record that asks more than level down to it (the file's doc).
func reliveGearView(p *database.ItemPatternRecord, level int) {
	if level <= 0 || p.EquipSlot < 1 || p.LevelReq <= level {
		return
	}
	f := float64(level) / float64(p.LevelReq)
	p.LevelReq = level
	p.WeaponDamage = reliveFigure(p.WeaponDamage, f)
	for _, s := range []**int{&p.Str, &p.Sta, &p.Agi, &p.Wis, &p.Dex, &p.Cha, &p.Intelligence, &p.HPMAX, &p.POWMAX,
		&p.PoT, &p.HoT, &p.AC, &p.PR, &p.DR, &p.FR, &p.CR, &p.LR, &p.AR} {
		if *s == nil {
			continue
		}
		v := reliveFigure(**s, f) // a new int: the record's own may be shared
		*s = &v
	}
}

// reliveFigure is n times f, rounded, at least 1 (of its sign) where n was not 0.
func reliveFigure(n int, f float64) int {
	if n == 0 {
		return 0
	}
	v := int(math.Round(float64(n) * f))
	switch {
	case v == 0 && n > 0:
		return 1
	case v == 0 && n < 0:
		return -1
	}
	return v
}
