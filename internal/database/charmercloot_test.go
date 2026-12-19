package database

import (
	"errors"
	"testing"
)

// A character's merc looting choice: off and stop until set, kept as set.
func TestMercLootChoiceKept(t *testing.T) {
	db, err := NewSQLite(t.TempDir() + "/m.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if p, err := db.MercLoot(7); err != nil || p.On || p.Delete {
		t.Fatalf("no row: %+v %v, want off and stop", p, err)
	}
	if err := db.SetMercLoot(7, MercLootPref{On: true, Delete: true}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetMercLoot(7, MercLootPref{On: true}); err != nil {
		t.Fatal(err)
	}
	if p, err := db.MercLoot(7); err != nil || !p.On || p.Delete {
		t.Fatalf("kept %+v %v, want on and stop", p, err)
	}
	if p, _ := db.MercLoot(8); p.On {
		t.Fatal("another character's choice set")
	}
}

// A merc's loot: onto a carried stack with room, else a record of its own while
// it holds fewer than MercItemsMax; marked looted, worn records not listed.
func TestLootToMerc(t *testing.T) {
	db, err := NewSQLite(t.TempDir() + "/m.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	res, err := db.Exec(`INSERT INTO itempattern
		(itemcost, unk1, itemicon, unk2, equipslot, unk3, trade, rent, unk4, attacktype,
		 weapondamage, unk5, levelreq, maxstack, maxhp, duration, classuse, raceuse,
		 procanim, lore, unk6, craft, itemname, itemdesc, model, color)
		VALUES (1, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 20, 100, 0, 32767, 1023, 0, 0, 0, 0, 'Bait', '', 0, 0)`)
	if err != nil {
		t.Fatal(err)
	}
	bait, _ := res.LastInsertId()
	a, err := db.LootToMerc(7, 1, int(bait), 3, 100, 0, 20)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := db.LootToMerc(7, 1, int(bait), 5, 100, 0, 20); err != nil || b != a {
		t.Fatalf("a second stack: record %d %v, want onto %d", b, err, a)
	}
	items, err := db.MercLooted(7)
	if err != nil || len(items) != 1 || items[0].Stack != 8 || !items[0].Looted {
		t.Fatalf("looted %+v %v, want one record of 8", items, err)
	}
	if _, err := db.Exec(`UPDATE charmercitem SET equiploc = 3 WHERE id = ?`, a); err != nil {
		t.Fatal(err)
	}
	if items, _ := db.MercLooted(7); len(items) != 0 {
		t.Fatal("a worn record listed as looted")
	}
	for i := 1; i < MercItemsMax; i++ {
		if _, err := db.LootToMerc(7, 1, int(bait), 20, 100, 0, 20); err != nil {
			t.Fatalf("record %d: %v", i, err)
		}
	}
	if _, err := db.LootToMerc(7, 1, int(bait), 20, 100, 0, 20); !errors.Is(err, ErrMercFull) {
		t.Fatalf("a full merc: %v, want ErrMercFull", err)
	}
	if n, _ := db.MercItemCount(7, 1); n != MercItemsMax {
		t.Fatalf("count %d", n)
	}
}
