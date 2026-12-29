package entity

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// The world knows a closed raid stage's place from its start, and an opened one's no more
// as soon as the NPCs are read again, as the panel's opening does.
func TestTheClosedAreasAreReadWithTheNPCs(t *testing.T) {
	db, err := database.NewSQLite(filepath.Join(t.TempDir(), "closed.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store, now := database.NewNPCStore(db), time.Unix(1797800000, 0)
	if err := db.SetRaidStage("all", false, "tester", now); err != nil {
		t.Fatal(err)
	}
	w := NewWorld()
	w.LoadNPCs(store)
	if !w.InClosedArea(5, 4322, 6180) || w.InClosedArea(0, 12948, 11255) {
		t.Error("closed: the Plateau is not, or Mount Hatespike is")
	}
	if err := db.SetRaidStage("all", true, "tester", now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.ReloadNPCs(store); err != nil {
		t.Fatal(err)
	}
	if w.InClosedArea(5, 4322, 6180) {
		t.Error("opened, the Plateau is closed still")
	}
}
