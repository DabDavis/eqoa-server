package database

import "testing"

func TestIcetombRelicEquipsBothHandsAndReturnsOnlyTheIssuedSword(t *testing.T) {
	db, add := lastsDB(t)
	const char = 73
	add(101, char, 1, LocPack, 14)
	add(102, char, 1, LocPack, 15)
	add(103, char, 1, LocPack, 3)
	add(104, char, 2, LocPack, -1) // another copy of the same No Rent pattern
	pattern := ItemPatternRecord{PatternID: 2, EquipSlot: 15, MaxHP: 100}
	item, err := db.EquipIcetombRelic(char, pattern, 16)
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
	slots(item, 16)
	if _, err := db.EquipIcetombRelic(char, pattern, 16); err == nil {
		t.Fatal("character was allowed a second relic")
	}
	slots(item, 16)
	if changed, err := db.ReturnIcetombRelic(char, 104); changed || err != nil {
		t.Fatalf("wrong row: changed=%t err=%v", changed, err)
	}
	if changed, err := db.ReturnIcetombRelic(char, item); !changed || err != nil {
		t.Fatalf("relic return: changed=%t err=%v", changed, err)
	}
	if changed, err := db.ReturnIcetombRelic(char, item); changed || err != nil {
		t.Fatalf("repeated cleanup: changed=%t err=%v", changed, err)
	}
	slots(101, 14)
	slots(102, 15)
	slots(103, 3)
	slots(104, -1)
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM charinventory WHERE serverid=? AND itemid=?`, char, item).Scan(&count); err != nil || count != 0 {
		t.Fatalf("issued relic still present: count=%d err=%v", count, err)
	}
}

func TestIcetombLegacyRelicReturnsWithoutRestoringHands(t *testing.T) {
	db, add := lastsDB(t)
	const char = 73
	add(101, char, 1, LocPack, 14)
	add(102, char, 1, LocPack, 15)
	const item = 103
	add(item, char, 2, LocPack, 16)
	if _, err := db.Exec(`INSERT INTO icetomb_relic (serverid, itemid, hands) VALUES (?, ?, '[]')`, char, item); err != nil {
		t.Fatal(err)
	}
	assertSlot := func(id, want int) {
		t.Helper()
		var got int
		if err := db.QueryRow("SELECT equiploc FROM charinventory WHERE itemid=?", id).Scan(&got); err != nil || got != want {
			t.Fatalf("item %d: slot %d want %d, err %v", id, got, want, err)
		}
	}
	if changed, err := db.ReturnIcetombRelic(char, 0); !changed || err != nil {
		t.Fatalf("return changed=%t: %v", changed, err)
	}
	assertSlot(101, 14)
	assertSlot(102, 15)
	if changed, err := db.ReturnIcetombRelic(char, item); changed || err != nil {
		t.Fatalf("second return changed=%t: %v", changed, err)
	}
}
