package database

import "testing"

// A spell's rank for the one-proc rule (entity/procpick.go): its spellpattern level, a master
// class's ("eqoa-data master Animator", "mca") or an epic's from any classspells row, the
// sources as Heirloom writes them.
func TestSpellRanks(t *testing.T) {
	db, err := NewSQLite(t.TempDir() + "/spellrank.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime, power, iconColor,
		icon, scope, recast, eqprequire, spellname, spelldesc) VALUES
		(701218, 60, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 'Rune of Animation', ''),
		(701261, 60, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 'Rune of Karana', ''),
		(701150, 60, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 'Graal''s Final Strike', ''),
		(701072, 55, 0, 0, 0, 0, 0, 0, 0, 2, 0, 0, 'Anarchic Rune', ''),
		(700651, 49, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 'Stormblade', '')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO classspells (class, spellid, source) VALUES
		(12, 701218, 'eqoa-data master Animator'), (12, 701261, 'master Animator'), (1, 701150, 'eqoa-data epic'),
		(12, 701072, 'eqoa-data cm'), (1, 700651, 'eqoa-data'), (5, 700651, 'mca')`); err != nil {
		t.Fatal(err)
	}
	got, err := db.SpellRanks()
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int]SpellRank{
		701218: {Master: true, Level: 60},
		701261: {Master: true, Level: 60},
		701150: {Epic: true, Level: 60},
		701072: {Level: 55},               // a mastery is neither
		700651: {Master: true, Level: 49}, // any row that says so
	} {
		if got[id] != want {
			t.Errorf("%d: %+v, want %+v", id, got[id], want)
		}
	}
}
