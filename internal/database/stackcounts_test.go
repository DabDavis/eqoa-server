package database

import (
	"sync"
	"sync/atomic"
	"testing"
)

// A row's stack counts down and up from what it holds, and a take of more than
// that changes nothing.
func TestAStackCountsFromWhatItHolds(t *testing.T) {
	db, err := NewSQLite(t.TempDir() + "/stack.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	rec := &CharacterRecord{CharName: "Counter", AccountID: 1}
	if err := NewSQLiteCharacterStore(db).Create(rec); err != nil {
		t.Fatal(err)
	}
	res, err := db.Exec(`INSERT INTO itempattern
		(itemcost, unk1, itemicon, unk2, equipslot, unk3, trade, rent, unk4, attacktype,
		 weapondamage, unk5, levelreq, maxstack, maxhp, duration, classuse, raceuse,
		 procanim, lore, unk6, craft, itemname, itemdesc, model, color)
		VALUES (1, 0, 0, 0, -1, 0, 0, 1, 0, 0, 0, 0, 1, 20, 100, 0, 32767, 1023, 0, 0, 0, 0, 'Gem', '', 0, 0)`)
	if err != nil {
		t.Fatal(err)
	}
	pat, _ := res.LastInsertId()
	inv, sid := NewInventoryStore(db), rec.ServerID
	add := func(n int) int {
		t.Helper()
		id, err := inv.AddCharItem(sid, int(pat), n, 100, 0, LocPack)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	stack := func(id int) int { // -1: no row
		n := -1
		_ = db.QueryRow(`SELECT stackleft FROM charinventory WHERE itemid = ?`, id).Scan(&n)
		return n
	}

	id := add(5)
	if err := inv.TakeItems(sid, id, 2); err != nil || stack(id) != 3 {
		t.Errorf("2 of 5: %v, %d left", err, stack(id))
	}
	if err := inv.AddToStack(sid, id, 4); err != nil || stack(id) != 7 {
		t.Errorf("4 onto 3: %v, %d", err, stack(id))
	}
	for _, n := range []int{8, 0, -1} {
		if err := inv.TakeItems(sid, id, n); err == nil || stack(id) != 7 {
			t.Errorf("%d of 7: %v, %d left", n, err, stack(id))
		}
	}
	if err := inv.AddToStack(sid, id, 0); err == nil {
		t.Error("none added")
	}
	if err := inv.TakeItems(sid+1, id, 1); err == nil || stack(id) != 7 {
		t.Errorf("another character's: %v, %d left", err, stack(id))
	}
	if err := inv.TakeItems(sid, id, 7); err != nil || stack(id) != -1 {
		t.Errorf("the last 7: %v, %d left", err, stack(id))
	}
	if err := inv.TakeItems(sid, id, 1); err == nil {
		t.Error("one of a row that is gone")
	}
	if one := add(0); inv.TakeItems(sid, one, 1) != nil || stack(one) != -1 {
		t.Errorf("a row of 0 is one item: %d left", stack(one))
	}

	// many at once: as many taken as there were
	id = add(20)
	var wg sync.WaitGroup
	var took atomic.Int32
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if inv.TakeItems(sid, id, 1) == nil {
				took.Add(1)
			}
		}()
	}
	wg.Wait()
	if took.Load() != 20 || stack(id) != -1 {
		t.Errorf("%d taken of 20, %d left", took.Load(), stack(id))
	}
}
