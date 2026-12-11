package database

import "testing"

func TestIcetombRelicRestoresTheExactGearDespiteRetry(t *testing.T) {
	db, add := lastsDB(t)
	const char = 73
	add(101, char, 1, LocPack, 14)
	add(102, char, 1, LocPack, 15)
	add(103, char, 1, LocPack, 3)
	pattern := ItemPatternRecord{PatternID: 2, MaxHP: 100}
	item, err := db.EquipIcetombRelic(char, pattern)
	if err != nil {
		t.Fatal(err)
	}
	slots := func(id, want int) {
		t.Helper()
		var got int
		if err := db.QueryRow(`SELECT equiploc FROM charinventory WHERE serverid=? AND itemid=?`, char, id).Scan(&got); err != nil || got != want {
			t.Fatalf("item %d slot=%d want=%d err=%v", id, got, want, err)
		}
	}
	slots(101, -1)
	slots(102, -1)
	slots(103, 3)
	slots(item, 14)
	if _, err := db.EquipIcetombRelic(char, pattern); err == nil {
		t.Fatal("character was allowed a second relic")
	}
	slots(item, 14)
	if changed, err := db.ReturnIcetombRelic(char, item+1); changed || err != nil {
		t.Fatalf("wrong row: changed=%t err=%v", changed, err)
	}
	if changed, err := db.ReturnIcetombRelic(char, 0); !changed || err != nil {
		t.Fatalf("login recovery: changed=%t err=%v", changed, err)
	}
	if changed, err := db.ReturnIcetombRelic(char, item); changed || err != nil {
		t.Fatalf("repeated cleanup: changed=%t err=%v", changed, err)
	}
	slots(101, 14)
	slots(102, 15)
	slots(103, 3)
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM charinventory WHERE serverid=? AND patternid=2`, char).Scan(&count); err != nil || count != 0 {
		t.Fatalf("relics remaining %d: %v", count, err)
	}
}

func TestIcetombManualRelicLeavesEquipmentToThePlayer(t *testing.T) {
	db, add := lastsDB(t)
	const char = 73
	add(101, char, 1, LocPack, 14)
	add(102, char, 1, LocPack, 15)
	pattern := ItemPatternRecord{PatternID: 2, MaxHP: 100}
	item, err := db.GiveIcetombRelic(char, pattern)
	if err != nil {
		t.Fatal(err)
	}
	assertSlot := func(id, want int) {
		t.Helper()
		var got int
		if err := db.QueryRow("SELECT equiploc FROM charinventory WHERE itemid=?", id).Scan(&got); err != nil || got != want {
			t.Fatalf("item %d: slot %d want %d, err %v", id, got, want, err)
		}
	}
	assertSlot(item, -1)
	assertSlot(101, 14)
	assertSlot(102, 15)
	if _, err := db.GiveIcetombRelic(char, pattern); err == nil {
		t.Fatal("issued a second copy")
	}
	if _, err := db.Exec("UPDATE charinventory SET equiploc=CASE itemid WHEN ? THEN 14 ELSE -1 END WHERE serverid=? AND itemid IN (101,?)", item, char, item); err != nil {
		t.Fatal(err)
	}
	if changed, err := db.ReturnIcetombRelic(char, item); !changed || err != nil {
		t.Fatalf("return changed=%t: %v", changed, err)
	}
	assertSlot(101, -1)
	assertSlot(102, 15)
	if changed, err := db.ReturnIcetombRelic(char, item); changed || err != nil {
		t.Fatalf("second return changed=%t: %v", changed, err)
	}
}
