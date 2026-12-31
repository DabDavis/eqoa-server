package database

import (
	"strings"
	"testing"
)

func pokerDB(t *testing.T) (*SQLiteDB, uint32) {
	t.Helper()
	db, err := NewSQLite(t.TempDir() + "/poker.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	rec := &CharacterRecord{CharName: "Seated", AccountID: 1, Level: 30}
	if err := NewSQLiteCharacterStore(db).Create(rec); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE characters SET tunar = 1000 WHERE serverid = ?`, rec.ServerID); err != nil {
		t.Fatal(err)
	}
	return db, rec.ServerID
}

// Every move is refused whole when the rows are not what it was told.
func TestPokerMovesAreWhole(t *testing.T) {
	db, id := pokerDB(t)
	inv := NewInventoryStore(db)
	is := func(purse, chips int) {
		t.Helper()
		p, _ := inv.PurseOf(id)
		c, _ := db.PokerHeld(id)
		if p != purse || c != chips {
			t.Fatalf("purse %d, chips %d; want %d and %d", p, c, purse, chips)
		}
	}
	refused := func(err error) {
		t.Helper()
		if err == nil {
			t.Fatal("not refused")
		}
	}
	if err := db.PokerBuyIn("Dealer", id, 0, 300, 700); err != nil {
		t.Fatal(err)
	}
	is(700, 300)
	refused(db.PokerBuyIn("Dealer", id, 0, 300, 400))  // a second seat
	refused(db.PokerBuyIn("Other", id, 299, 300, 400)) // other chips than held
	refused(db.PokerBuyIn("Dealer", id, 300, -5, 705)) // less than none
	refused(db.PokerBuyIn("Dealer", id, 300, 800, -100))
	refused(db.PokerBuyIn("Dealer", 999999, 0, 300, 0)) // nobody
	_, err := db.PokerCashOut(id, 301, -1)
	refused(err)
	refused(db.PokerSettle([]PokerChange{{id, 300, 400}}, 0)) // made of nothing
	refused(db.PokerSettle([]PokerChange{{id, 300, 200}}, 0)) // gone nowhere
	refused(db.PokerSettle([]PokerChange{{id, 300, 400}}, -100))
	refused(db.PokerSettle([]PokerChange{{id, 200, 100}}, 100)) // not what is held
	refused(db.PokerSettle([]PokerChange{{id, 300, 290}, {999999, 10, 20}}, 0))
	is(700, 300)
	if err := db.PokerSettle([]PokerChange{{id, 300, 280}}, 20); err != nil {
		t.Fatal(err)
	}
	if purse, err := db.PokerCashOut(id, 280, 700); err != nil || purse != 980 {
		t.Fatal(purse, err)
	}
	is(980, 0)
	_, err = db.PokerCashOut(id, 280, 700)
	refused(err)
	is(980, 0)
	if err := db.PokerBuyIn("Dealer", id, 0, 500, 480); err != nil {
		t.Fatal(err)
	}
	for i, want := range []int{1, 0} {
		if n, _, err := db.PokerRefundHeld(); n != want || err != nil {
			t.Fatal(i, n, err)
		}
		is(980, 0)
	}
}

func TestPokerTableProblem(t *testing.T) {
	good := PokerTable{NPC: "Dealer", Small: 5, Big: 10, MinBuy: 200, MaxBuy: 1000, RakePct: 5, RakeCap: 30, Seats: 6, TurnSecs: 30}
	if why := PokerTableProblem(good); why != "" {
		t.Fatal(why)
	}
	for want, change := range map[string]func(*PokerTable){
		"name": func(p *PokerTable) { p.NPC = " " }, "blinds": func(p *PokerTable) { p.Small = 0 }, "big one": func(p *PokerTable) { p.Big = 4 },
		"ten big blinds": func(p *PokerTable) { p.MinBuy = 99 }, "under min_buy": func(p *PokerTable) { p.MaxBuy = 100 }, "at most 100000": func(p *PokerTable) { p.MaxBuy = 1 << 40 },
		"rake_pct": func(p *PokerTable) { p.RakePct = 0 }, "rake_cap": func(p *PokerTable) { p.RakeCap = 0 }, "seats": func(p *PokerTable) { p.Seats = 9 }, "turn_secs": func(p *PokerTable) { p.TurnSecs = 1 },
	} {
		p := good
		change(&p)
		if why := PokerTableProblem(p); !strings.Contains(why, want) {
			t.Errorf("%q, want %q", why, want)
		}
	}
	db, _ := pokerDB(t)
	if _, err := db.Exec(`INSERT INTO pokertables (npc) VALUES ('Dealer')`); err != nil {
		t.Fatal(err)
	}
	if ts, wrong, err := db.PokerTables(); err != nil || len(wrong) != 0 || len(ts) != 1 || ts[0].OneHouse != true || PokerTableProblem(ts[0]) != "" {
		t.Errorf("the row's own figures: %+v %v %v", ts, wrong, err)
	}
}
