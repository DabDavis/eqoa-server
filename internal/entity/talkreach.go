package entity

import (
	"fmt"

	"github.com/eqoa/server/internal/database"
)

// LoadTalkReach reads table npctalkreach (database/npctalkreach.go) into the
// world: at the start and after a GM's edit. Call it without the database
// held. It reports how many rows set a limit.
func (w *World) LoadTalkReach(db *database.SQLiteDB) (int, error) {
	rows, err := db.NPCTalkReach()
	if err != nil {
		return 0, fmt.Errorf("npctalkreach: %w", err)
	}
	m := make(map[EntityID]database.TalkReach, len(rows))
	for id, r := range rows {
		m[EntityID(id)] = r
	}
	w.mu.Lock()
	w.talkReach = m
	w.mu.Unlock()
	return len(m), nil
}

// InTalkReach reports whether p is near enough to talk to e: within
// InteractRange, and within an NPC's own narrower reach where its row has one.
func (w *World) InTalkReach(p *Player, e Entity) bool {
	if !InRange(p, e, InteractRange) {
		return false
	}
	npc, ok := e.(*NPC)
	if !ok {
		return true
	}
	w.mu.RLock()
	r, ok := w.talkReach[npc.ServerID]
	w.mu.RUnlock()
	if !ok {
		return true
	}
	px, py, pz := p.GetPosition()
	nx, ny, nz := npc.GetPosition()
	if r.Reach > 0 && distXZ(px, pz, nx, nz) > r.Reach {
		return false
	}
	return r.Height <= 0 || max(py-ny, ny-py) <= r.Height
}
