package database

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

// SwapEpicAbility writes a swap only while every row is as it was planned:
// each thing moved refuses the whole of it (ErrEpicSwapMoved), nothing
// changed. The control is each payment's swap as planned, done and counted.
func TestSwapEpicAbilityAllOrNothing(t *testing.T) {
	const sid, oldSpell, newSpell, quest, rose = 41, 7001, 7002, 8001, 501
	setup := func(t *testing.T) (*SQLiteDB, func(string, ...any), func() string) {
		t.Helper()
		db, err := NewSQLite(t.TempDir() + "/epic.db")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		exec := func(q string, args ...any) {
			t.Helper()
			if _, err := db.Exec(q, args...); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
		rec := &CharacterRecord{CharName: "Swapper", AccountID: 1, Level: 60}
		if err := NewSQLiteCharacterStore(db).Create(rec); err != nil {
			t.Fatal(err)
		}
		exec(`UPDATE characters SET serverid = ?, tunar = 9000000 WHERE serverid = ?`, sid, rec.ServerID)
		exec(`DELETE FROM spells`)
		exec(`INSERT INTO spells (serverid, spellid, addedorder, onHotBar, whereonBar, unk1, showhide) VALUES (?, ?, 0, 0, -1, 0, -1)`, sid, oldSpell)
		exec(`INSERT INTO charquests (serverid, questid, step, done, picks) VALUES (?, ?, 0, 1, '1:0, 2:1')`, sid, quest)
		exec(`DELETE FROM charinventory`)
		exec(`INSERT INTO charinventory (itemid, serverid, stackleft, remainHP, remaincharge, patternid, equiploc, location, listnumber)
			VALUES (?, ?, 1, 0, 0, ?, -1, 0, 0)`, rose, sid, RoseOfRenewal)
		state := func() string {
			t.Helper()
			var hasOld, hasNew, roses, tunar int
			var picks string
			for q, into := range map[string]any{
				fmt.Sprintf(`SELECT COUNT(*) FROM spells WHERE spellid = %d`, oldSpell): &hasOld,
				fmt.Sprintf(`SELECT COUNT(*) FROM spells WHERE spellid = %d`, newSpell): &hasNew,
				`SELECT COUNT(*) FROM charinventory`:                                    &roses,
				fmt.Sprintf(`SELECT tunar FROM characters WHERE serverid = %d`, sid):    &tunar,
				`SELECT picks FROM charquests`:                                          &picks,
			} {
				if err := db.QueryRow(q).Scan(into); err != nil {
					t.Fatalf("%s: %v", q, err)
				}
			}
			all, err := db.CharResets(sid)
			if err != nil {
				t.Fatal(err)
			}
			return fmt.Sprintf("old %d new %d picks %s roses %d tunar %d used %d paid %d", hasOld, hasNew, picks, roses, tunar,
				all[ResetEpic].Used, all[ResetEpic].Paid)
		}
		return db, exec, state
	}
	swap := func(pay EpicPay) EpicSwap {
		return EpicSwap{Out: []int{oldSpell}, In: []int{newSpell}, QuestID: quest, PicksWas: "1:0, 2:1", Picks: "1:2, 2:1",
			Pay: pay, Free: 2, RoseID: rose, Purse: 4_000_000}
	}

	for pay, want := range map[EpicPay]string{
		EpicPayFree:  "old 0 new 1 picks 1:2, 2:1 roses 1 tunar 9000000 used 1 paid 0",
		EpicPayRose:  "old 0 new 1 picks 1:2, 2:1 roses 0 tunar 9000000 used 0 paid 1",
		EpicPayTunar: "old 0 new 1 picks 1:2, 2:1 roses 1 tunar 4000000 used 0 paid 1",
	} {
		db, _, state := setup(t)
		if err := db.SwapEpicAbility(sid, swap(pay), time.Now()); err != nil || state() != want {
			t.Errorf("payment %d: %v\n got %s\nwant %s", pay, err, state(), want)
		}
	}

	for _, c := range []struct {
		name string
		pay  EpicPay
		sql  string
	}{
		{"the old spell gone", EpicPayTunar, `DELETE FROM spells`},
		{"the new spell known", EpicPayTunar, fmt.Sprintf(`INSERT INTO spells (serverid, spellid, addedorder, onHotBar, whereonBar, unk1, showhide)
			VALUES (%d, %d, 1, 0, -1, 0, -1)`, sid, newSpell)},
		{"the pick changed", EpicPayTunar, `UPDATE charquests SET picks = '1:1, 2:1'`},
		{"no free swap left", EpicPayFree, fmt.Sprintf(`INSERT INTO charresets (serverid, kind, used) VALUES (%d, 'epic', 2)`, sid)},
		{"the rose worn", EpicPayRose, `UPDATE charinventory SET equiploc = 3`},
		{"the rose banked", EpicPayRose, `UPDATE charinventory SET location = 1`},
		{"the rose another's", EpicPayRose, `UPDATE charinventory SET serverid = 99`},
		{"the rose another item", EpicPayRose, fmt.Sprintf(`UPDATE charinventory SET patternid = %d`, RoseOfRehabilitation)},
	} {
		t.Run(c.name, func(t *testing.T) {
			db, exec, state := setup(t)
			exec(c.sql)
			before := state()
			if err := db.SwapEpicAbility(sid, swap(c.pay), time.Now()); !errors.Is(err, ErrEpicSwapMoved) {
				t.Errorf("the error: %v", err)
			}
			if got := state(); got != before {
				t.Errorf("changed:\n got %s\nwant %s", got, before)
			}
		})
	}
	t.Run("a free swap a GM gave", func(t *testing.T) {
		db, exec, state := setup(t)
		exec(fmt.Sprintf(`INSERT INTO charresets (serverid, kind, used, bonus) VALUES (%d, 'epic', 2, 1)`, sid))
		if err := db.SwapEpicAbility(sid, swap(EpicPayFree), time.Now()); err != nil {
			t.Errorf("%v: %s", err, state())
		}
	})
}

// A new database has the swap's settings at the owner's figures.
func TestEpicSwapSettings(t *testing.T) {
	db, err := NewSQLite(t.TempDir() + "/epic.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	set, err := db.RehabSettings()
	if err != nil || set.FreeEpic != 2 || set.PriceEpic != 5_000_000 || set.Free(ResetEpic) != 2 {
		t.Errorf("free %d, price %d (%v): want 2 and 5000000", set.FreeEpic, set.PriceEpic, err)
	}
}
