package database

import (
	"path/filepath"
	"strings"
	"testing"
)

// Every guess a game offers unless its row says otherwise pays back 90 to 96
// of every 100 staked: all hundred throws counted.
func TestDiceBetsKeepTheHouse(t *testing.T) {
	bets, err := ParseDiceBets(DiceBets)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"below 48": 94, "above 53": 94, "below 33": 96, "below 20": 95, "below 10": 90,
		"above 95": 95, "below 5": 92, "exactly 77": 90}
	for _, b := range bets {
		paid := 0
		for throw := 1; throw <= DiceSides; throw++ {
			if b.Wins(throw) {
				paid += b.Pays
			}
		}
		if paid != want[b.String()] || paid != b.Of()*b.Pays {
			t.Errorf("%s pays back %d of 100, want %d", b, paid, want[b.String()])
		}
	}
	if len(bets) != len(want) {
		t.Errorf("%d guesses, want %d", len(bets), len(want))
	}
	if why := DiceTableProblem("Lucky Grix", "", "", 2, 1000, 200); why != "" {
		t.Errorf("the game as it is: %s", why)
	}
}

func TestDiceRowsRefused(t *testing.T) {
	for _, bets := range []string{"<33:4", "=77:100", "<1:2", ">0:1", "33:3", "<33", "<33:0", "<33:x", "<33:-3", ">100:5",
		"<2:9 <3:9 <4:9 <5:9 <6:9 <7:9 <8:9 <9:9 <10:9 <11:9"} {
		if got, err := ParseDiceBets(bets); err == nil {
			t.Errorf("%q read as %v", bets, got)
		}
	}
	for _, stakes := range []string{"0", "-5", "ten", "1.5", "1 2 3 4 5 6 7 8 9 10"} {
		if got, err := ParseDiceStakes(stakes); err == nil {
			t.Errorf("%q read as %v", stakes, got)
		}
	}
	if got, _ := ParseDiceStakes("250, 10 50\n10"); len(got) != 3 || got[0] != 10 || got[2] != 250 {
		t.Errorf("stakes %v", got)
	}
	// the best guess pays back 96 of 100: a pot worth 4 more leaves the house nothing
	for times, ok := range map[int]bool{0: true, 200: true, 399: true, 400: false, 9000: false} {
		if why := DiceTableProblem("Grix", "10", "<33:3", 2, 0, times); (why == "") != ok {
			t.Errorf("pot_times %d: %q", times, why)
		}
	}
	for _, r := range []struct {
		npc       string
		pct       float64
		seed, tms int
	}{{"", 2, 0, 0}, {"Grix", 11, 0, 0}, {"Grix", -1, 0, 0}, {"Grix", 2, -1, 0}, {"Grix", 2, 0, -1}} {
		if why := DiceTableProblem(r.npc, "", "", r.pct, r.seed, r.tms); why == "" {
			t.Errorf("%+v passed", r)
		}
	}
}

func TestDiceTablesAndPots(t *testing.T) {
	db, err := NewSQLite(filepath.Join(t.TempDir(), "dice.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`INSERT INTO dicetables (npc) VALUES ('Lucky Grix')`,
		`INSERT INTO dicetables (npc, open, stakes, bets) VALUES ('Other', 0, '5 1', '=7:50')`,
		`INSERT INTO dicetables (npc, bets) VALUES ('Fool', '<51:3')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	games, wrong, err := db.DiceTables()
	if err != nil || len(games) != 2 || len(wrong) != 1 || !strings.HasPrefix(wrong[0], "Fool: ") {
		t.Fatalf("%v, wrong %q, %v", games, wrong, err)
	}
	if g := games[0]; g.NPC != "Lucky Grix" || !g.Open || len(g.Stakes) != 5 || len(g.Bets) != 8 ||
		g.MostWin != 120000 || g.PotPct != 2 || g.PotSeed != 1000 || g.PotTimes != 200 {
		t.Errorf("%+v", g)
	}
	if g := games[1]; g.Open || len(g.Stakes) != 2 || g.Stakes[0] != 1 || len(g.Bets) != 1 {
		t.Errorf("%+v", g)
	}
	if err := db.SaveDicePot("lucky grix", DicePot{Pot: 1234.5}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveDicePot("lucky grix", DicePot{Pot: 1000, Winner: "Pim", Won: 2000, WonAt: "2026-12-30T09:10:00Z"}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveDicePot("lucky grix", DicePot{Pot: 1001}); err != nil { // its growth leaves the winner
		t.Fatal(err)
	}
	pots, err := db.DicePots()
	if p := pots["lucky grix"]; err != nil || p != (DicePot{Pot: 1001, Winner: "Pim", Won: 2000, WonAt: "2026-12-30T09:10:00Z"}) {
		t.Errorf("%+v %v", pots, err)
	}
}
