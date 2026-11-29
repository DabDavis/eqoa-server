package database

import (
	"testing"
	"time"
)

// The owner, 2026-11-29: GM forestwood's panel edits of Ascended copies (a mace's slot, a focus's classes) were put
// back to their bases' at the next start. Once a start has synced a copy, a column a GM changes on it after is the
// copy's own at every start after; its other columns still follow the base (a base's new strength reaches it), and a
// column taken out of own follows the base again. The control: a copy edited before any start of this code has synced
// it is made its base again (nothing tells that edit from what the old code left).
func TestAGMsEditOfAnAscendedCopySurvivesTheStart(t *testing.T) {
	db := ascendedDB(t)
	sword, _, _ := ascendedCopy(t, db, 1026)
	at := time.Unix(1_800_000_000, 0)
	if _, err := db.Exec(`UPDATE itempattern SET equipslot = 18 WHERE patternid = ?`, sword); err != nil {
		t.Fatal(err)
	}
	if _, err := SyncAscendedCopies(db, at); err != nil {
		t.Fatal(err)
	}
	read := func() (slot, classes, str int) {
		t.Helper()
		if err := db.QueryRow(`SELECT equipslot, classuse, str FROM itempattern WHERE patternid = ?`, sword).Scan(&slot, &classes, &str); err != nil {
			t.Fatal(err)
		}
		return
	}
	if slot, _, _ := read(); slot != 14 {
		t.Fatalf("the control: an edit before any sync of this code kept (slot %d), want the base's 14", slot)
	}
	// the GM's edits after that start, and the base's own change
	if _, err := db.Exec(`UPDATE itempattern SET equipslot = 18, classuse = 32767 WHERE patternid = ?`, sword); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE itempattern SET str = 30 WHERE patternid = 1026`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := SyncAscendedCopies(db, at); err != nil {
			t.Fatal(err)
		}
		if slot, classes, str := read(); slot != 18 || classes != 32767 || str != 33 {
			t.Fatalf("start %d: slot %d classes %d str %d, want the GM's 18 and 32767 and the base's 30 a tenth more", i+1, slot, classes, str)
		}
	}
	var own string
	if err := db.QueryRow(`SELECT own FROM itemcopysynced WHERE patternid = ?`, sword).Scan(&own); err != nil || own != "classuse,equipslot" {
		t.Fatalf("own %q (%v)", own, err)
	}
	if n, err := SyncAscendedCopies(db, at); err != nil || n != 0 {
		t.Errorf("a start with nothing new synced %d (%v)", n, err)
	}
	// the slot given back to the base
	if _, err := db.Exec(`UPDATE itemcopysynced SET own = 'classuse' WHERE patternid = ?`, sword); err != nil {
		t.Fatal(err)
	}
	if _, err := SyncAscendedCopies(db, at); err != nil {
		t.Fatal(err)
	}
	if slot, classes, _ := read(); slot != 14 || classes != 32767 {
		t.Errorf("slot taken out of own: slot %d classes %d, want the base's 14 and the GM's 32767", slot, classes)
	}
}

// The same for an imported copy (Sapphyra's Sword's and Tower of Woe's icons, the owner 2026-11-29).
func TestAGMsEditOfAnImportedCopySurvivesTheStart(t *testing.T) {
	db := importedDB(t)
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	cp, _, err := ImportedCopyTx(tx, 1026, "test", time.Unix(1_800_000_000, 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1_800_000_000, 0)
	if _, err := SyncImportedCopies(db, at); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE itempattern SET itemicon = 848266163 WHERE patternid = ?`, cp); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := SyncImportedCopies(db, at); err != nil {
			t.Fatal(err)
		}
		var icon int
		if err := db.QueryRow(`SELECT itemicon FROM itempattern WHERE patternid = ?`, cp).Scan(&icon); err != nil || icon != 848266163 {
			t.Fatalf("start %d: icon %d (%v), want the GM's 848266163", i+1, icon, err)
		}
	}
}
