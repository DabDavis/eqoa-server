package database

import (
	"strconv"
	"testing"
	"time"
)

// The owner, 2026-12-11: the Isle of Dread's Ascended loot at +30% from the base, adjustable per zone or per boss,
// leaving the rest of the Heirloom gear as it is. A record in a tier is its base its tier's percent more at the start
// (figures and use effects); a record with no tier, or a tier the table does not name, keeps the rule's tenth; a
// tier's new percent reaches its records at the next start.
func TestAnAscendedTierScalesItsRecordsByItsOwnPercent(t *testing.T) {
	db := ascendedDB(t)
	sword, _, _ := ascendedCopy(t, db, 1026)
	helm, _, _ := ascendedCopy(t, db, 6207)
	ring, _, _ := ascendedCopy(t, db, 715011)
	// a first start makes the tables and leaves every record at the rule's tenth
	if _, err := SyncAscendedCopies(db, time.Unix(1_800_000_000, 0)); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO ascendedtier (tier, percent, note) VALUES ('isle of dread', 30, 'test')`,
		`UPDATE itemascended SET tier = 'Isle of Dread' WHERE patternid = ` + strconv.Itoa(helm),
		`UPDATE itemascended SET tier = 'no such tier' WHERE patternid = ` + strconv.Itoa(ring),
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}
	if n, err := SyncAscendedCopies(db, time.Unix(1_800_000_000, 0)); err != nil || n != 1 {
		t.Fatalf("synced %d (%v), want the helm alone", n, err)
	}
	figures := func(id int) (str, ac int) {
		t.Helper()
		if err := db.QueryRow(`SELECT COALESCE(str, 0), COALESCE(AC, 0) FROM itempattern WHERE patternid = ?`, id).Scan(&str, &ac); err != nil {
			t.Fatal(err)
		}
		return
	}
	for _, c := range []struct {
		name     string
		id, base int
		percent  int
	}{{"the sword (no tier)", sword, 1026, 10}, {"the helm (+30)", helm, 6207, 30}, {"the ring (unknown tier)", ring, 715011, 10}} {
		bs, ba := figures(c.base)
		cs, ca := figures(c.id)
		if cs != AscendedFigureAt(bs, c.percent) || ca != AscendedFigureAt(ba, c.percent) {
			t.Errorf("%s: str %d AC %d from %d/%d, want +%d%%", c.name, cs, ca, bs, ba, c.percent)
		}
	}
	var line string
	if err := db.QueryRow(`SELECT line FROM itemeffect WHERE patternid = ?`, helm).Scan(&line); err != nil {
		t.Fatal(err)
	}
	if want := "Self, Increase AR by 98, Increase STR by 33, 30min"; line != want {
		t.Errorf("the helm's use effect at +30: %q, want %q", line, want)
	}
	m, err := AscendedTierPercents(db)
	if err != nil || len(m) != 1 || m[helm] != 30 {
		t.Errorf("tier percents %v (%v), want the helm's 30 alone", m, err)
	}
	// the owner turns the tier to +20: the helm follows at the next start, nothing else moves
	if _, err := db.Exec(`UPDATE ascendedtier SET percent = 20 WHERE tier = 'isle of dread'`); err != nil {
		t.Fatal(err)
	}
	if n, err := SyncAscendedCopies(db, time.Unix(1_800_000_000, 0)); err != nil || n != 1 {
		t.Fatalf("synced %d (%v) after the tier's change, want the helm alone", n, err)
	}
	if _, ac := figures(helm); ac != AscendedFigureAt(130, 20) {
		t.Errorf("the helm at +20: AC %d, want %d", ac, AscendedFigureAt(130, 20))
	}
	if n, err := SyncAscendedCopies(db, time.Unix(1_800_000_000, 0)); err != nil || n != 0 {
		t.Errorf("a second start synced %d (%v), want none", n, err)
	}
	// a tier at the rule's own percent is no tier of its own
	if _, err := db.Exec(`UPDATE ascendedtier SET percent = ? WHERE tier = 'isle of dread'`, AscendedPercent); err != nil {
		t.Fatal(err)
	}
	if m, err := AscendedTierPercents(db); err != nil || len(m) != 0 {
		t.Errorf("tier percents at the rule's %d: %v (%v), want none", AscendedPercent, m, err)
	}
}

// A database the start has not migrated (no ascendedtier, no itemascended.tier) has no tiers and no error, so the
// catalog is read as before.
func TestNoAscendedTiersBeforeTheStart(t *testing.T) {
	db := ascendedDB(t)
	if m, err := AscendedTierPercents(db); err != nil || len(m) != 0 {
		t.Errorf("tier percents %v (%v), want none", m, err)
	}
}

func TestAnAscendedFigureAtAPercent(t *testing.T) {
	for _, c := range []struct{ v, pct, want int }{{10, 30, 13}, {25, 30, 33}, {5, 30, 7}, {0, 30, 0}, {-50, 30, -50}, {15, 10, 17}} {
		if got := AscendedFigureAt(c.v, c.pct); got != c.want {
			t.Errorf("%d at +%d%%: %d, want %d", c.v, c.pct, got, c.want)
		}
		if c.pct == AscendedPercent && AscendedFigureAt(c.v, c.pct) != AscendedFigure(c.v) {
			t.Errorf("%d: AscendedFigureAt at the rule's percent differs from AscendedFigure", c.v)
		}
	}
}

func TestLegacyBaseName(t *testing.T) {
	for in, want := range map[string]string{
		"Carnage -Legacy": "Carnage", "Ascended Carnage -Legacy": "Carnage", " ascended Twilight -legacy ": "Twilight",
		"Carnage": "Carnage", "Ascended Carnage": "Ascended Carnage", "Legacy-Free": "Legacy-Free",
	} {
		if got := LegacyBaseName(in); got != want {
			t.Errorf("LegacyBaseName(%q) = %q, want %q", in, got, want)
		}
	}
}

// The start makes table itemlegacy; LegacyMap reads it, and reads none before it.
func TestTheLegacyTableIsMadeAndRead(t *testing.T) {
	db := ascendedDB(t)
	if m, err := LegacyMap(db); err != nil || len(m) != 0 {
		t.Fatalf("before the start: %v (%v)", m, err)
	}
	if _, err := SyncAscendedCopies(db, time.Unix(1_800_000_000, 0)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO itemlegacy (patternid, base, percent) VALUES (967001, 1026, 10)`); err != nil {
		t.Fatal(err)
	}
	if m, err := LegacyMap(db); err != nil || m[967001] != (LegacyItem{Base: 1026, Percent: 10}) {
		t.Errorf("LegacyMap %v (%v)", m, err)
	}
}
