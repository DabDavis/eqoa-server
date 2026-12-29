package entity

import (
	"log"

	"github.com/eqoa/server/internal/database"
)

// closedareas.go — the places of the raid stages closed now (database/raidstages.go), for
// the trips that must not end in one: a vampires' coffin (handlers/waysender.go). They are
// read whenever the NPCs are, which opening or closing a stage does too.

// readClosedAreas reads them, the lock not held meanwhile; the last ones stay when it cannot.
func (w *World) readClosedAreas(store *database.NPCStore) {
	areas, err := store.ClosedRaidAreas()
	if err != nil {
		log.Printf("Closed raid areas: %v", err)
		return
	}
	w.SetClosedAreas(areas)
}

// SetClosedAreas makes areas the closed ones.
func (w *World) SetClosedAreas(areas database.ClosedAreas) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closedAreas = areas
}

// InClosedArea reports whether a place is in a raid stage closed now.
func (w *World) InClosedArea(world uint8, x, z float32) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.closedAreas.Holds(int(world), float64(x), float64(z))
}
