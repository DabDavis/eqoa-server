package database

import "testing"

// A name's lowest row, whatever its case, its spaces or a trailing '$'; and
// every item record's name and wear slot. Each in one read.
func TestNamesReadTogether(t *testing.T) {
	db, err := NewSQLite(t.TempDir() + "/names.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, q := range []string{
		`DELETE FROM npcs`,
		`INSERT INTO npcs (id, npc_id, npc_name) VALUES (9, 9, 'Lord Koreshaa'), (7, 7, ' lord koreshaa$ '), (8, 8, 'lord koreshaa'), (3, 3, 'a rat')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	byName, err := db.NPCRowsByName()
	if err != nil {
		t.Fatal(err)
	}
	if len(byName) != 2 || byName["lord koreshaa"] != 7 || byName["a rat"] != 3 || byName["a bat"] != 0 {
		t.Fatalf("the names' lowest rows: %v", byName)
	}

	items := NewItemPatternStore(db)
	for _, r := range []ItemPatternRecord{{PatternID: 100, ItemName: "Iron Helm", EquipSlot: 1}, {PatternID: 101, ItemName: "Apple"}} {
		if err := items.UpsertItemPattern(&r); err != nil {
			t.Fatal(err)
		}
	}
	labels, err := items.ItemLabels()
	if err != nil {
		t.Fatal(err)
	}
	if labels[100] != (ItemLabel{Name: "Iron Helm", EquipSlot: 1}) || labels[101] != (ItemLabel{Name: "Apple"}) {
		t.Fatalf("the records' labels: %v", labels)
	}
	if _, ok := labels[102]; ok {
		t.Fatal("a label for no record")
	}
}
