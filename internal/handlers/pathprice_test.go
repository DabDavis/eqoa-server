package handlers

import (
	"fmt"
	"testing"

	"github.com/eqoa/server/internal/database"
)

// purses are what the character carries, in the world and in its row.
func (f *rehabFixture) purses() (int, int) {
	var row int
	if err := f.db.QueryRow(`SELECT tunar FROM characters WHERE serverid = ?`, f.sid).Scan(&row); err != nil {
		f.t.Fatal(err)
	}
	return f.tw.p.Tunar, row
}

func pricedPaths(t *testing.T, purse int) *rehabFixture {
	f := newRehabFixture(t)
	SetPathSwitchPrice(250000)
	t.Cleanup(func() { SetPathSwitchPrice(0) })
	f.warriorPaths()
	f.tw.p.Tunar = purse
	f.exec(`UPDATE characters SET tunar = ? WHERE serverid = ?`, purse, f.sid)
	return f
}

// A server's price for a path (world.path_switch_tunar) is said, taken once
// with the change, and saved with it.
func TestRehabPathCostsItsPrice(t *testing.T) {
	f := pricedPaths(t, 250000)
	f.pathsAsked()
	f.pick(1)
	m := f.pick(0)
	if q, _ := asked(m); q != fmt.Sprintf(rehabAskPaid, tunarText(250000)) {
		t.Fatalf("the question: %q", q)
	}
	f.pick(1) // not now
	if w, row := f.purses(); w != 250000 || row != 250000 {
		t.Fatalf("Not now. took tunar: %d, %d", w, row)
	}
	f.pathsAsked()
	f.pick(1)
	f.pick(0)
	f.pick(0)
	if w, row := f.purses(); f.picks(qL30) != "1:1" || w != 0 || row != 0 {
		t.Fatalf("picks %q, purse %d in the world and %d in the row", f.picks(qL30), w, row)
	}
}

func TestRehabPathTooDearChangesNothing(t *testing.T) {
	f := pricedPaths(t, 249999)
	f.pathsAsked()
	f.pick(1)
	if m := f.pick(0); !rehabSays(m, fmt.Sprintf(rehabPathPoor, tunarText(250000), tunarText(249999))) {
		t.Fatalf("told: %q", m)
	}
	if w, row := f.purses(); f.picks(qL30) != "1:0" || w != 249999 || row != 249999 {
		t.Fatalf("picks %q, purses %d and %d", f.picks(qL30), w, row)
	}
}

// Spent between the question and the answer, and a save that fails: nothing
// changes hands.
func TestRehabPathPriceGivenBack(t *testing.T) {
	f := pricedPaths(t, 300000)
	f.pathsAsked()
	f.pick(1)
	f.pick(0)
	f.tw.p.Tunar = 100
	f.pick(0)
	if f.picks(qL30) != "1:0" || f.tw.p.Tunar != 100 {
		t.Fatalf("a purse spent since: picks %q, purse %d", f.picks(qL30), f.tw.p.Tunar)
	}
	f.tw.p.Tunar = 300000
	f.pathsAsked()
	f.pick(1)
	f.pick(0)
	f.exec(fmt.Sprintf(`CREATE TRIGGER fail_path_swap BEFORE INSERT ON spells WHEN NEW.spellid = %d
		BEGIN SELECT RAISE(ABORT, 'test failure'); END`, spStrength))
	f.pick(0)
	var resets int
	f.db.QueryRow("SELECT count(*) FROM charresets WHERE serverid=? AND kind=?", f.sid, database.ResetPath).Scan(&resets)
	if w, row := f.purses(); f.picks(qL30) != "1:0" || w != 300000 || row != 300000 || resets != 0 {
		t.Fatalf("a failed save: picks %q, purses %d and %d, resets %d", f.picks(qL30), w, row, resets)
	}
}

// The first change free (world.path_switch_free), then the price each time; a
// change made before there was a price was the free one.
func TestRehabPathFirstFreeThenPriced(t *testing.T) {
	f := pricedPaths(t, 250000)
	SetPathSwitchFree(1)
	t.Cleanup(func() { SetPathSwitchFree(0) })
	change := func(want string) {
		t.Helper()
		f.pathsAsked()
		f.pick(1)
		if q, _ := asked(f.pick(0)); q != want {
			t.Fatalf("the question: %q, want %q", q, want)
		}
		f.pick(0)
	}
	counts := func() (used, paid int) {
		t.Helper()
		if err := f.db.QueryRow("SELECT used, paid FROM charresets WHERE serverid=? AND kind=?", f.sid, database.ResetPath).Scan(&used, &paid); err != nil {
			t.Fatal(err)
		}
		return
	}
	change(fmt.Sprintf(rehabAskFree, tunarText(250000)))
	w, row := f.purses()
	if used, paid := counts(); f.picks(qL30) != "1:1" || w != 250000 || row != 250000 || used != 1 || paid != 0 {
		t.Fatalf("the free one: picks %q, purses %d and %d, used %d, paid %d", f.picks(qL30), w, row, used, paid)
	}
	change(fmt.Sprintf(rehabAskPaid, tunarText(250000)))
	w, row = f.purses()
	if used, paid := counts(); f.picks(qL30) != "1:0" || w != 0 || row != 0 || used != 1 || paid != 1 {
		t.Fatalf("the second: picks %q, purses %d and %d, used %d, paid %d", f.picks(qL30), w, row, used, paid)
	}
	f.pathsAsked()
	f.pick(1)
	if m := f.pick(0); !rehabSays(m, fmt.Sprintf(rehabPathPoor, tunarText(250000), tunarText(0))) {
		t.Fatalf("the third, with nothing: %q", m)
	}
}

// Too poor for the price, the free one is still had.
func TestRehabPathFreeWithEmptyPurse(t *testing.T) {
	f := pricedPaths(t, 0)
	SetPathSwitchFree(1)
	t.Cleanup(func() { SetPathSwitchFree(0) })
	f.pathsAsked()
	f.pick(1)
	f.pick(0)
	f.pick(0)
	if f.picks(qL30) != "1:1" {
		t.Fatalf("picks %q", f.picks(qL30))
	}
}

// The free one used elsewhere between the question and the answer: the price
// is asked, and nothing is taken or changed by the old answer.
func TestRehabPathFreeGoneSinceAsked(t *testing.T) {
	f := pricedPaths(t, 250000)
	SetPathSwitchFree(1)
	t.Cleanup(func() { SetPathSwitchFree(0) })
	f.pathsAsked()
	f.pick(1)
	f.pick(0)
	f.exec("INSERT INTO charresets (serverid, kind, used) VALUES (?, ?, 1)", f.sid, database.ResetPath)
	if q, _ := asked(f.pick(0)); q != fmt.Sprintf(rehabAskPaid, tunarText(250000)) {
		t.Fatalf("the question: %q", q)
	}
	if w, row := f.purses(); f.picks(qL30) != "1:0" || w != 250000 || row != 250000 {
		t.Fatalf("picks %q, purses %d and %d", f.picks(qL30), w, row)
	}
}
