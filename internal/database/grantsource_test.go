package database

import (
	"fmt"
	"testing"
)

func TestGotByTheSource(t *testing.T) {
	for _, c := range []struct{ source, got, master string }{
		{"eqoa-data cm", "mastery", ""},
		{"EQOA-Data CM", "mastery", ""},
		{"cm", "mastery", ""},
		{"eqoa-data epic", "epic", ""},
		{"eqoa-data mca", "master class", ""},
		{"eqoa-data master Lich", "master class", "Lich"},
		{"eqoa-data master Storm Caller", "master class", "Storm Caller"},
		{"master Hero", "master class", "Hero"},
		// a spell a character of the class gets by level
		{"eqoa-data", "", ""}, {"dump", "", ""}, {"vendor", "", ""}, {"", "", ""}, {"test", "", ""},
		{"eqoa-data cleric", "", ""}, {"mastermind", "", ""},
	} {
		if got := GotBy(c.source); got != c.got {
			t.Errorf("GotBy(%q) = %q, want %q", c.source, got, c.got)
		}
		if m := MasterOf(c.source); m != c.master {
			t.Errorf("MasterOf(%q) = %q, want %q", c.source, m, c.master)
		}
		if Granted(c.source) != (c.got == "") {
			t.Errorf("Granted(%q) = %v", c.source, Granted(c.source))
		}
	}
}

// A mastery's, an epic's or a master class's row in a class's list is never
// given by a class grant (#template, start_all_spells): none can be bought
// or earned here. The control: the same spell on a leveled row is given.
func TestGrantClassSpellsSkipsWhatNoLevelGives(t *testing.T) {
	for _, c := range []struct {
		source string
		want   string
	}{
		{"eqoa-data cm", "[875]"},
		{"eqoa-data epic", "[875]"},
		{"eqoa-data master Lich", "[875]"},
		{"eqoa-data mca", "[875]"},
		{"eqoa-data", "[875 700900]"}, // the control: a leveled row is given
	} {
		t.Run(c.source, func(t *testing.T) {
			db, s := newCharDB(t)
			for _, q := range []string{
				`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime, power, iconColor, icon, scope, recast, eqprequire, spellname, spelldesc)
				 VALUES (875, 1, 0, 0, 0, 0, 0, 0, 0, 1, 0, -1, 'Disease Cloud', 'A cloud of infection harms your enemy.'),
				        (700900, 60, 0, 0, 0, 0, 0, 0, 0, 1, 0, -1, 'Lich', 'Self, Increase Power per tic by 40')`,
				`INSERT INTO classspells (class, spellid, source) VALUES (11, 875, 'dump')`,
			} {
				if _, err := db.Exec(q); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := db.Exec(`INSERT INTO classspells (class, spellid, source) VALUES (11, 700900, ?)`, c.source); err != nil {
				t.Fatal(err)
			}
			ch := &CharacterRecord{CharName: "Necro", AccountID: 1, TClass: 11}
			if err := s.Create(ch); err != nil {
				t.Fatal(err)
			}
			if _, err := s.GrantClassSpells(ch.ServerID, 11); err != nil {
				t.Fatal(err)
			}
			var ids []int
			for _, row := range book(t, db, ch.ServerID) {
				ids = append(ids, row.spell)
			}
			if fmt.Sprint(ids) != c.want {
				t.Errorf("book %v, want %s", ids, c.want)
			}
		})
	}
}

// A pet taps with what its master gets by level: a mastery's tap on the
// class's list is not one of ClassSpellLines'. The control: a leveled one is.
func TestClassSpellLinesLeaveOutWhatNoLevelGives(t *testing.T) {
	db, _ := newCharDB(t)
	for _, q := range []string{
		`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime, power, iconColor, icon, scope, recast, eqprequire, spellname, spelldesc)
		 VALUES (1, 20, 0, 0, 0, 0, 0, 0, 0, 1, 0, -1, 'Siphon Life', ''),
		        (700901, 55, 0, 0, 0, 0, 0, 0, 0, 1, 0, -1, 'Group Life Tap', '')`,
		`INSERT INTO classspells (class, spellid, source) VALUES (11, 1, 'eqoa-data'), (11, 700901, 'eqoa-data cm')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	lines, err := db.ClassSpellLines(11)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || lines[0].SpellID != 1 {
		t.Errorf("lines %+v, want Siphon Life alone", lines)
	}
}

// The Plateau rewards, their Ascended copies and their combined masteries are
// never put in a book by a class grant (NoFreeGrant), though their rows read
// as leveled ones: GrantClassSpells (start_all_spells) and a classdefs level
// grant give every other spell of the list as before, in the same order, and
// #template's GrantEveryClassSpell skips them too, giving a mastery's row
// still. The control: a spell next to the blocked ids is given.
func TestClassGrantsSkipPlateauRewards(t *testing.T) {
	blocked := []int{
		900776, 900777, 900778, 900784, 907245, 907246, 907247,
		5873, 901615, 901620, 901618, 907251, 907252,
		901204, 901207, 901212, 901206, 907248, 907249, 907250,
		900487, 900488, 900493, 900491, 907242, 907243, 907244,
	}
	for _, id := range blocked {
		if !NoFreeGrant(id) {
			t.Errorf("NoFreeGrant(%d) = false", id)
		}
	}
	for _, id := range []int{0, 875, 900775, 900779, 900783, 900785, 907241, 907253} {
		if NoFreeGrant(id) {
			t.Errorf("NoFreeGrant(%d) = true", id)
		}
	}
	setup := func(t *testing.T) (*SQLiteDB, *SQLiteCharacterStore, uint32) {
		db, s := newCharDB(t)
		for _, q := range []string{
			`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime, power, iconColor, icon, scope, recast, eqprequire, spellname, spelldesc)
			 VALUES (875, 1, 0, 0, 0, 0, 0, 0, 0, 1, 0, -1, 'Burn', ''),
			        (900775, 60, 0, 0, 0, 0, 0, 0, 0, 1, 0, -1, 'Blessing', ''),
			        (900776, 60, 0, 0, 0, 0, 0, 0, 0, 1, 0, -1, 'Fingers of Flame', ''),
			        (900777, 60, 0, 0, 0, 0, 0, 0, 0, 1, 0, -1, 'Fingers of Frost', ''),
			        (900778, 60, 0, 0, 0, 0, 0, 0, 0, 1, 0, -1, 'Fingers of Thunder', ''),
			        (900779, 60, 0, 0, 0, 0, 0, 0, 0, 1, 0, -1, 'Gale', ''),
			        (900784, 60, 0, 0, 0, 0, 0, 0, 0, 1, 0, -1, 'Wiggling Fingers', ''),
			        (907245, 60, 0, 0, 0, 0, 0, 0, 0, 1, 0, -1, 'Ascended Fingers of Flame', '')`,
			`INSERT INTO classspells (class, spellid, source) VALUES (13, 875, 'dump'), (13, 900775, 'eqoaemu'),
			 (13, 900776, 'eqoaemu'), (13, 900777, 'eqoaemu'), (13, 900778, 'eqoaemu'), (13, 900779, 'eqoaemu'),
			 (13, 900784, 'eqoaemu'), (13, 907245, 'eqoa-data')`,
		} {
			if _, err := db.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
		ch := &CharacterRecord{CharName: "Wiz", AccountID: 1, TClass: 13}
		if err := s.Create(ch); err != nil {
			t.Fatal(err)
		}
		return db, s, ch.ServerID
	}
	ids := func(t *testing.T, db *SQLiteDB, sid uint32) string {
		var v []int
		for _, r := range book(t, db, sid) {
			v = append(v, r.spell)
		}
		return fmt.Sprint(v)
	}
	t.Run("start_all_spells", func(t *testing.T) {
		db, s, sid := setup(t)
		n, err := s.GrantClassSpells(sid, 13)
		if err != nil {
			t.Fatal(err)
		}
		if got := ids(t, db, sid); n != 3 || got != "[875 900775 900779]" {
			t.Errorf("gave %d, book %s, want 3: [875 900775 900779]", n, got)
		}
	})
	t.Run("level grant", func(t *testing.T) {
		db, s, sid := setup(t)
		got, err := s.GrantClassSpellsToLevel(sid, 13, 60)
		if err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(got) != "[875 900775 900779]" || ids(t, db, sid) != "[875 900775 900779]" {
			t.Errorf("gave %v, book %s", got, ids(t, db, sid))
		}
	})
	t.Run("template", func(t *testing.T) {
		db, s, sid := setup(t)
		if _, err := db.Exec(`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime, power, iconColor, icon, scope, recast, eqprequire, spellname, spelldesc)
			VALUES (900790, 60, 0, 0, 0, 0, 0, 0, 0, 1, 0, -1, 'Mastered Bolt', '')`); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO classspells (class, spellid, source) VALUES (13, 900790, 'cm (eqoaemu)')`); err != nil {
			t.Fatal(err)
		}
		if _, err := s.GrantEveryClassSpell(sid, 13); err != nil {
			t.Fatal(err)
		}
		if got := ids(t, db, sid); got != "[875 900775 900779 900790]" {
			t.Errorf("book %s", got)
		}
	})
}

// The bard's old combat path buffs (Sweeping, Flowing, Fluid, Decisive and
// Elegant Combat) are never put in a book by a class grant (NoFreeGrant),
// though their rows read as leveled ones; the Flurry attacks that replace
// them, and every other spell of the list, are given as before.
func TestClassGrantsSkipTheBardsOldCombatBuffs(t *testing.T) {
	old := []int{700225, 700329, 700455, 700585, 700593}
	flurries := []int{900165, 900178, 900191, 900203, 900204}
	for _, id := range old {
		if !NoFreeGrant(id) {
			t.Errorf("NoFreeGrant(%d) = false", id)
		}
	}
	for _, id := range append([]int{164, 707029}, flurries...) {
		if NoFreeGrant(id) {
			t.Errorf("NoFreeGrant(%d) = true", id)
		}
	}
	setup := func(t *testing.T) (*SQLiteDB, *SQLiteCharacterStore, uint32) {
		db, s := newCharDB(t)
		for _, q := range []string{
			`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime, power, iconColor, icon, scope, recast, eqprequire, spellname, spelldesc)
			 VALUES (164, 20, 0, 0, 0, 0, 0, 0, 0, 1, 0, -1, 'Power Dance', ''),
			        (700225, 20, 0, 0, 0, 0, 0, 0, 0, 1, 0, -1, 'Sweeping Combat', ''),
			        (700329, 30, 0, 0, 0, 0, 0, 0, 0, 1, 0, -1, 'Flowing Combat', ''),
			        (700455, 40, 0, 0, 0, 0, 0, 0, 0, 1, 0, -1, 'Fluid Combat', ''),
			        (700585, 49, 0, 0, 0, 0, 0, 0, 0, 1, 0, -1, 'Decisive Combat', ''),
			        (700593, 49, 0, 0, 0, 0, 0, 0, 0, 1, 0, -1, 'Elegant Combat', ''),
			        (900165, 20, 0, 0, 0, 0, 0, 0, 0, 1, 0, 19, 'Sweeping Flurry', ''),
			        (900178, 30, 0, 0, 0, 0, 0, 0, 0, 1, 0, 19, 'Flowing Flurry', ''),
			        (900191, 40, 0, 0, 0, 0, 0, 0, 0, 1, 0, 19, 'Fluid Flurry', ''),
			        (900203, 49, 0, 0, 0, 0, 0, 0, 0, 1, 0, 19, 'Decisive Flurry', ''),
			        (900204, 49, 0, 0, 0, 0, 0, 0, 0, 1, 0, 19, 'Elegant Flurry', '')`,
			`INSERT INTO classspells (class, spellid, source) VALUES (5, 164, 'eqoa-data'),
			 (5, 700225, 'eqoa-data'), (5, 700329, 'eqoa-data'), (5, 700455, 'eqoa-data'), (5, 700585, 'eqoa-data'),
			 (5, 700593, 'eqoa-data'), (5, 900165, 'eqoaemu'), (5, 900178, 'eqoaemu'), (5, 900191, 'eqoaemu'),
			 (5, 900203, 'eqoaemu'), (5, 900204, 'eqoaemu')`,
		} {
			if _, err := db.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
		ch := &CharacterRecord{CharName: "Brd", AccountID: 1, TClass: 5}
		if err := s.Create(ch); err != nil {
			t.Fatal(err)
		}
		return db, s, ch.ServerID
	}
	ids := func(t *testing.T, db *SQLiteDB, sid uint32) string {
		var v []int
		for _, r := range book(t, db, sid) {
			v = append(v, r.spell)
		}
		return fmt.Sprint(v)
	}
	const want = "[164 900165 900178 900191 900203 900204]"
	t.Run("start_all_spells", func(t *testing.T) {
		db, s, sid := setup(t)
		n, err := s.GrantClassSpells(sid, 5)
		if err != nil {
			t.Fatal(err)
		}
		if got := ids(t, db, sid); n != 6 || got != want {
			t.Errorf("gave %d, book %s, want 6: %s", n, got, want)
		}
	})
	t.Run("level grant", func(t *testing.T) {
		db, s, sid := setup(t)
		got, err := s.GrantClassSpellsToLevel(sid, 5, 60)
		if err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(got) != want || ids(t, db, sid) != want {
			t.Errorf("gave %v, book %s, want %s", got, ids(t, db, sid), want)
		}
	})
	t.Run("template", func(t *testing.T) {
		db, s, sid := setup(t)
		if _, err := s.GrantEveryClassSpell(sid, 5); err != nil {
			t.Fatal(err)
		}
		if got := ids(t, db, sid); got != want {
			t.Errorf("book %s, want %s", got, want)
		}
	})
}
