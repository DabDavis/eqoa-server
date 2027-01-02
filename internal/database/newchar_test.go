package database

import (
	"fmt"
	"testing"
)

func newCharDB(t *testing.T) (*SQLiteDB, *SQLiteCharacterStore) {
	t.Helper()
	db, err := NewSQLite(t.TempDir() + "/newchar.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, q := range []string{
		`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime, power, iconColor, icon, scope, recast, eqprequire, spellname, spelldesc)
		 VALUES (10, 4, 0, 0, 16880, 2, 15, 1, 2, 1, 1, -1, 'Mending', ''), (11, 1, 0, 0, 16880, 2, 15, 1, 2, 1, 1, -1, 'Spark', ''),
		        (12, 1, 0, 0, 16880, 2, 15, 1, 2, 0, 5, -1, 'Going Home', ''), (13, 9, 0, 0, 16880, 2, 15, 1, 2, 1, 1, -1, 'Sword Art', '')`,
		`INSERT INTO classspells (class, spellid, source) VALUES (7, 10, 'test'), (7, 11, 'test'), (7, 12, 'test'), (0, 13, 'test'), (0, 12, 'test')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return db, NewSQLiteCharacterStore(db)
}

type bookRow struct{ spell, order, on, where, lockout, show int }

func book(t *testing.T, db *SQLiteDB, sid uint32) []bookRow {
	t.Helper()
	rows, err := db.Query(`SELECT spellid, addedorder, onHotBar, whereonBar, unk1, showhide FROM spells WHERE serverid = ? ORDER BY addedorder`, sid)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []bookRow
	for rows.Next() {
		var r bookRow
		if err := rows.Scan(&r.spell, &r.order, &r.on, &r.where, &r.lockout, &r.show); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

// With the rules on: the rules' level whatever the record asked, and the
// class's spells in level then name order, on the bar's first slots in that
// order (jib, ticket 9053); another class's are not given. One granted after
// goes in off the bar, as a scribed spell does.
func TestCreateNewWithTheRules(t *testing.T) {
	db, s := newCharDB(t)
	s.SetNewCharacterRules(NewCharacterRules{Level: 50, AllSpells: true})
	c := &CharacterRecord{CharName: "Tester", AccountID: 1, TClass: 7, Level: 3}
	n, err := s.CreateNew(c)
	if err != nil || n != 3 {
		t.Fatalf("spells %d, %v", n, err)
	}
	if got, _ := s.GetByServerID(c.ServerID); got.Level != 50 {
		t.Errorf("level %d", got.Level)
	}
	want := []bookRow{{12, 0, 1, 0, 0, -1}, {11, 1, 1, 1, 0, -1}, {10, 2, 1, 2, 0, -1}}
	got := book(t, db, c.ServerID)
	if len(got) != len(want) {
		t.Fatalf("book %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("book[%d] %+v, want %+v", i, got[i], want[i])
		}
	}
	// granting again adds only what is missing, after what is there
	if _, err := db.Exec(`DELETE FROM spells WHERE serverid = ? AND spellid = 11`, c.ServerID); err != nil {
		t.Fatal(err)
	}
	if n, err := s.GrantClassSpells(c.ServerID, 7); err != nil || n != 1 {
		t.Fatalf("regrant %d, %v", n, err)
	}
	if got := book(t, db, c.ServerID); len(got) != 3 || got[2] != (bookRow{11, 3, 0, -1, 0, -1}) {
		t.Errorf("after the regrant %+v", got)
	}
}

// The control: with no rules, level 1 whatever the record asked (a client's
// creation message says a level), and no spells.
func TestCreateNewWithoutRules(t *testing.T) {
	db, s := newCharDB(t)
	c := &CharacterRecord{CharName: "Plain", AccountID: 1, TClass: 7, Level: 60}
	if n, err := s.CreateNew(c); err != nil || n != 0 {
		t.Fatalf("spells %d, %v", n, err)
	}
	if got, _ := s.GetByServerID(c.ServerID); got.Level != 1 {
		t.Errorf("level %d, want 1", got.Level)
	}
	if got := book(t, db, c.ServerID); len(got) != 0 {
		t.Errorf("book %+v", got)
	}
	s.SetNewCharacterRules(NewCharacterRules{Level: 99})
	c2 := &CharacterRecord{CharName: "Capped", AccountID: 1, TClass: 0}
	if _, err := s.CreateNew(c2); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetByServerID(c2.ServerID); got.Level != 60 {
		t.Errorf("level %d, want at most 60", got.Level)
	}
}

// homeDB adds start spots: a human of the east's warrior and SK, a human of
// the west's warrior, a gnome's enchanter, and spellpattern rows for the
// starting abilities of a warrior and an enchanter.
func homeDB(t *testing.T) (*SQLiteDB, *SQLiteCharacterStore) {
	t.Helper()
	db, s := newCharDB(t)
	for _, q := range []string{
		`INSERT INTO defaultcharacter (tclass, race, humType, level, tunar, bankTunar, unusedTP, totalTP, x, y, z, facing, world)
		 VALUES (0, 0, 1, 1, 0, 0, 0, 0, 25486.5, 61.4, 15547.0, 1.5, 0),
		        (3, 0, 1, 1, 0, 0, 0, 0, 25478.1, 53.5, 15607.3, 0, 0),
		        (0, 0, 2, 1, 0, 0, 0, 0, 4243.7, 58.1, 17169.1, 0, 0),
		        (12, 3, 0, 1, 0, 0, 0, 0, 23757.3, 32.6, 6123.1, 2.25, 0),
		        (0, 9, 0, 1, 0, 0, 0, 0, 9377.7, 53.2, 7385.8, 0, 1)`,
		`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime, power, iconColor, icon, scope, recast, eqprequire, spellname, spelldesc)
		 VALUES (1517, 1, 0, 0, 0, 0, 8, 0, 0, 1, 30, 63, 'Quick Strike', ''), (1623, 1, 0, 0, 0, 60, 25, 0, 0, 0, 5, -1, 'Return Home', ''),
		        (231, 1, 0, 0, 0, 2, 10, 0, 0, 1, 6, -1, 'Lull', '')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return db, s
}

// A new character starts on its race's, class's and city's row, bound
// there by its city's name, with its class's first ability and Return Home;
// a froglok as a human of the east; a class with no row on its race's row;
// a race with none at the origin, unbound (the login spawn takes it).
func TestCreateNewStartsInTheHomeCity(t *testing.T) {
	db, s := homeDB(t)
	cases := []struct {
		name             string
		race, class, hum int
		x, z, face       float32
		world            int
		city             string
		book             []int
	}{
		{"Eastman", 0, 0, 1, 25486.5, 15547.0, 1.5, 0, "Freeport", []int{1517, 1623}},
		{"Westman", 0, 0, 2, 4243.7, 17169.1, 0, 0, "Qeynos", []int{1517, 1623}},
		{"Nocity", 0, 0, 0, 25486.5, 15547.0, 1.5, 0, "Freeport", []int{1517, 1623}},   // the east's
		{"Ribbit", raceFroglok, 3, 0, 25478.1, 15607.3, 0, 0, "Freeport", []int{1623}}, // SK: Chilling Aura absent here
		{"Tinker", 3, 12, 0, 23757.3, 6123.1, 2.25, 0, "Klik'Anon", []int{231, 1623}},
		{"Brute", 9, 0, 0, 9377.7, 7385.8, 0, 1, "Oggok", []int{1517, 1623}},
		{"Oddgnome", 3, 0, 0, 23757.3, 6123.1, 2.25, 0, "Klik'Anon", []int{1517, 1623}}, // no row: the race's
	}
	for _, c := range cases {
		r := &CharacterRecord{CharName: c.name, AccountID: 1, Race: c.race, TClass: c.class, HumType: c.hum}
		n, err := s.CreateNew(r)
		if err != nil || n != len(c.book) {
			t.Fatalf("%s: spells %d, %v", c.name, n, err)
		}
		got, _ := s.GetByServerID(r.ServerID)
		if got.X != c.x || got.Z != c.z || got.World != c.world || got.Facing != c.face {
			t.Errorf("%s: at (%.1f, %.1f) world %d facing %.2f, want (%.1f, %.1f) world %d facing %.2f",
				c.name, got.X, got.Z, got.World, got.Facing, c.x, c.z, c.world, c.face)
		}
		b, ok, err := s.LoadBind(r.ServerID)
		if !ok || err != nil || b.X != c.x || b.Z != c.z || b.World != c.world || b.Spiritmaster != c.city {
			t.Errorf("%s: bind %+v %v %v, want at (%.1f, %.1f) by %q", c.name, b, ok, err, c.x, c.z, c.city)
		}
		var ids []int
		for _, row := range book(t, db, r.ServerID) {
			ids = append(ids, row.spell)
		}
		if fmt.Sprint(ids) != fmt.Sprint(c.book) {
			t.Errorf("%s: book %v, want %v", c.name, ids, c.book)
		}
	}
	// a race with no row stays at the origin and unbound
	r := &CharacterRecord{CharName: "Nowhere", AccountID: 1, Race: 6, TClass: 0}
	if _, err := s.CreateNew(r); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetByServerID(r.ServerID); got.X != 0 || got.Z != 0 {
		t.Errorf("a race with no row moved to (%.1f, %.1f)", got.X, got.Z)
	}
	if _, ok, _ := s.LoadBind(r.ServerID); ok {
		t.Errorf("a race with no row was bound")
	}
	// a place already given is kept and not bound
	r = &CharacterRecord{CharName: "Placed", AccountID: 1, Race: 0, TClass: 0, HumType: 1, X: 10, Y: 20, Z: 30}
	if _, err := s.CreateNew(r); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetByServerID(r.ServerID); got.X != 10 || got.Z != 30 {
		t.Errorf("a given place moved to (%.1f, %.1f)", got.X, got.Z)
	}
}

// Every class has a starting ability and Return Home; the measured ones are
// the reference server's ids.
func TestStartingAbilities(t *testing.T) {
	for class := 0; class < 15; class++ {
		a := StartingAbilities(class)
		want := 2
		if class == 12 {
			want = 3 // the enchanter's Lull and Crawling Skin (jib #1243 item 9)
		}
		if len(a) != want || a[len(a)-1] != returnHome || a[0] == 0 {
			t.Errorf("class %d: %v", class, a)
		}
	}
	if a := StartingAbilities(12); a[0] != 231 || a[1] != 499 {
		t.Errorf("an enchanter starts with %v: want Lull, Crawling Skin, Return Home", a)
	}
	// the table is not shared out: a caller's append leaves it as it was
	_ = append(StartingAbilities(12)[:1], 7)
	if a := StartingAbilities(12); a[1] != 499 {
		t.Errorf("the table was written through: %v", a)
	}
	measured := map[int]int{0: 1517, 1: 1096, 2: 1006, 3: 1420, 4: 785, 6: 1213, 7: 457, 9: 457, 12: 231, 14: 4}
	for class, id := range measured {
		if StartingAbilities(class)[0] != id {
			t.Errorf("class %d starts with %d, Sandstorm's %d", class, StartingAbilities(class)[0], id)
		}
	}
	if got := StartingAbilities(99); len(got) != 1 || got[0] != returnHome {
		t.Errorf("an unknown class: %v", got)
	}
}

// A were form or a were's ability in a class's list is never given by a
// class grant (#template, start_all_spells): the lion forms a necromancer's
// list held (F3 20261025-220040). The control: the class's other spells are.
func TestGrantClassSpellsSkipsWereAbilities(t *testing.T) {
	db, s := newCharDB(t)
	for _, q := range []string{
		`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime, power, iconColor, icon, scope, recast, eqprequire, spellname, spelldesc)
		 VALUES (1816, 30, 0, 0, 0, 0, 0, 0, 0, 0, 0, -1, 'Lionwere', 'Assume the form of the lionwere.'),
		        (1810, 40, 0, 0, 0, 0, 0, 0, 0, 0, 0, -1, 'Feral Lion Form', 'CM: Illusion'),
		        (6116, 50, 0, 0, 0, 0, 0, 0, 0, 0, 0, -1, 'Sabretooth Lion Form', 'This spell grants the power of the beast without changing your form.'),
		        (1200, 40, 0, 0, 0, 0, 0, 0, 0, 0, 0, -1, 'Distracting Squeeks', 'Wererat Melee Ability - Debuff AC'),
		        (496, 1, 0, 0, 0, 0, 0, 0, 0, 1, 0, -1, 'Glamour: Human', 'CM: Illusion and faction change.'),
		        (565, 30, 0, 0, 0, 0, 0, 0, 0, 1, 0, -1, 'Illusion: Troll', 'Illusion only'),
		        (875, 1, 0, 0, 0, 0, 0, 0, 0, 1, 0, -1, 'Disease Cloud', 'A cloud of infection harms your enemy.')`,
		`INSERT INTO classspells (class, spellid, source) VALUES (11, 1816, 'dump'), (11, 1810, 'dump'), (11, 6116, 'dump'),
		        (11, 1200, 'dump'), (11, 496, 'dump'), (11, 565, 'dump'), (11, 875, 'dump')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	c := &CharacterRecord{CharName: "Necro", AccountID: 1, TClass: 11}
	if err := s.Create(c); err != nil {
		t.Fatal(err)
	}
	n, err := s.GrantClassSpells(c.ServerID, 11)
	if err != nil || n != 3 {
		t.Fatalf("given %d, %v", n, err)
	}
	var ids []int
	for _, row := range book(t, db, c.ServerID) {
		ids = append(ids, row.spell)
	}
	if fmt.Sprint(ids) != "[875 496 565]" {
		t.Errorf("book %v, want Disease Cloud, Glamour: Human, Illusion: Troll", ids)
	}
}

func TestIsWereAbility(t *testing.T) {
	for _, w := range [][2]string{
		{"Ratwere", "Assume the form of the ratwere."}, {"Werewolf Form", "Assume the form of the werewolf."},
		{"Mouse Form", "Assume the form of a mouse."}, {"Feral Rat Form", "CM: Illusion"},
		{"Feral Lion Form", "This spell grants the power of the beast without changing your form."},
		{"Defense of the Swarm", "Wererat Tank Buff - Buff AC, STR"}, {"Bearwere", ""}, {"Gatorwere", ""},
	} {
		if !IsWereAbility(w[0], w[1]) {
			t.Errorf("%q (%q) is a were's", w[0], w[1])
		}
	}
	for _, w := range [][2]string{
		{"True Form", "Returns Caster to Natural Self."}, {"Glamour: Elf", "CM: Illusion and faction change."},
		{"Illusion: Dark Elf", "Illusion only"}, {"Remove Illusion", "This ability removes the current illusion on you."},
		{"Lupine Guise", ""}, {"Spirit of the Wolf", "Increases run speed."}, {"Hardening Agent", "were you to"},
	} {
		if IsWereAbility(w[0], w[1]) {
			t.Errorf("%q (%q) is not a were's", w[0], w[1])
		}
	}
}

// A new character carries its race and class's starting items (startitems:
// the reference server's starting weapon and rations, by combo), none worn, each at its
// record's full condition; a froglok an eastern human's; a combo with no rows
// nothing; an item the database lacks is left out.
func TestCreateNewCarriesTheStartingItems(t *testing.T) {
	db, s := homeDB(t)
	for _, q := range []string{
		`INSERT INTO itempattern (patternid, itemcost, unk1, itemicon, unk2, equipslot, unk3, trade, rent, unk4, attacktype,
			weapondamage, unk5, levelreq, maxstack, maxhp, duration, classuse, raceuse, procanim, lore, unk6, craft, itemname, itemdesc, model, color)
			VALUES (1297, 0, 0, 1, 0, 12, 0, 0, 1, 0, 1, 10, 0, 1, 1, 200, 100, 32767, 2047, 0, 0, 0, 0, 'Apprentice Sword', '', -751439115, 0),
			       (8392, 0, 0, 2, 0, -1, 0, 0, 1, 0, 0, 0, 0, 1, 20, 0, 0, 32767, 2047, 0, 0, 0, 0, 'travel cuisine', '', 0, 0)`,
		`INSERT INTO startitems (race, class, humtype, patternid, count) VALUES (2, 3, 0, 8392, 20), (2, 3, 0, 1297, 1),
			(2, 3, 0, 99999, 1), (0, 0, 1, 1297, 1)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	carried := func(id uint32) string {
		rows, err := db.Query(`SELECT patternid, stackleft, remainHP, equiploc FROM charinventory WHERE serverid = ? ORDER BY listnumber`, id)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var p, n, hp, e int
			rows.Scan(&p, &n, &hp, &e)
			out = append(out, fmt.Sprintf("%d x%d hp %d worn %v", p, n, hp, e >= 0))
		}
		return fmt.Sprint(out)
	}
	for _, c := range []struct {
		name             string
		race, class, hum int
		want             string
	}{
		{"Darkone", 2, 3, 0, "[8392 x20 hp 0 worn false 1297 x1 hp 200 worn false]"},
		{"Ribbit", raceFroglok, 0, 0, "[1297 x1 hp 200 worn false]"}, // an eastern human's
		{"Bare", 9, 0, 0, "[]"},
	} {
		r := &CharacterRecord{CharName: c.name, AccountID: 1, Race: c.race, TClass: c.class, HumType: c.hum}
		if _, err := s.CreateNew(r); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := carried(r.ServerID); got != c.want {
			t.Errorf("%s carries %s, want %s", c.name, got, c.want)
		}
	}
}

// The rules' purse is stored in the new row: 5000 on a shard that gives it,
// 0 on one that gives none (world.start_tunar 0), whatever the record asked.
func TestCreateNewStoresThePurse(t *testing.T) {
	_, s := newCharDB(t)
	for _, c := range []struct {
		name string
		rule int
		want int
	}{{"Rich", 5000, 5000}, {"Poor", 0, 0}, {"Odd", -5, 0}} {
		s.SetNewCharacterRules(NewCharacterRules{Tunar: c.rule})
		r := &CharacterRecord{CharName: c.name, AccountID: 1, Tunar: 777, BankTunar: 9}
		if _, err := s.CreateNew(r); err != nil {
			t.Fatal(err)
		}
		got, err := s.GetByServerID(r.ServerID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Tunar != c.want || got.BankTunar != 0 {
			t.Errorf("%s: tunar %d bank %d, want %d and 0", c.name, got.Tunar, got.BankTunar, c.want)
		}
	}
}

// A race with a home spell (racedefs.home_spell) has it in its book last, after its class's; a race with none,
// and one of the game's, have nothing extra.
func TestCreateNewGivesTheRacesHomeSpell(t *testing.T) {
	db, s := newCharDB(t)
	s.SetNewCharacterRules(NewCharacterRules{Level: 1, AllSpells: true})
	for _, q := range []string{`INSERT INTO racedefs (id, name, wire_race, home_spell) VALUES (12, 'Kerran', 0, 13)`,
		`INSERT INTO racedefs (id, name, wire_race) VALUES (13, 'Goblin', 5)`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for race, want := range map[int]int{12: 4, 13: 3, 0: 3} {
		c := &CharacterRecord{CharName: "Race" + string(rune('A'+race)), AccountID: 1, TClass: 7, Race: race}
		if _, err := s.CreateNew(c); err != nil {
			t.Fatal(err)
		}
		got := book(t, db, c.ServerID)
		if len(got) != want || want == 4 && got[3].spell != 13 {
			t.Errorf("race %d: book %+v, want %d spells", race, got, want)
		}
	}
}

// A monk of any race has Return to Monastery last, after its race's home spell; another class has not.
func TestCreateNewGivesAMonkTheMonastery(t *testing.T) {
	db, s := newCharDB(t)
	s.SetNewCharacterRules(NewCharacterRules{Level: 1, AllSpells: true})
	for _, q := range []string{`INSERT INTO racedefs (id, name, wire_race, home_spell) VALUES (12, 'Kerran', 0, 13)`,
		`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime, power, iconColor, icon, scope, recast,
			eqprequire, spellname, spelldesc) VALUES (908034, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 'Return to Monastery', '')`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for i, c := range []struct {
		race, class int
		monastery   bool
	}{{12, classMonk, true}, {2, classMonk, true}, {0, classMonk, true}, {12, 7, false}, {2, 0, false}} {
		r := &CharacterRecord{CharName: "Monk" + string(rune('A'+i)), AccountID: 1, TClass: c.class, Race: c.race}
		if _, err := s.CreateNew(r); err != nil {
			t.Fatal(err)
		}
		got := book(t, db, r.ServerID)
		has := len(got) > 0 && got[len(got)-1].spell == monasteryHome
		if has != c.monastery {
			t.Errorf("race %d class %d: book %+v, Return to Monastery last %v, want %v", c.race, c.class, got, has, c.monastery)
		}
		if c.race == 12 && c.monastery && (len(got) < 2 || got[len(got)-2].spell != 13) {
			t.Errorf("Kerran monk: book %+v, want the race's home spell just before the monastery", got)
		}
	}
}

// A spell goes onto the first free of the ten slots the first two bars have,
// whatever the other slots hold and though one taken off a slot still names
// it; with all ten taken it stays in the book alone.
func TestPutOnFreeBarSlot(t *testing.T) {
	db, s := newCharDB(t)
	c := &CharacterRecord{CharName: "Barred", AccountID: 1, TClass: 7}
	if _, err := s.CreateNew(c); err != nil {
		t.Fatal(err)
	}
	add := func(spell, order, on, where int) {
		t.Helper()
		if _, err := db.Exec(`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime, power, iconColor, icon, scope, recast, eqprequire, spellname, spelldesc)
			VALUES (?, 1, 0, 0, 0, 2, 5, 0, 0, 1, 1, -1, ?, '')`, spell, fmt.Sprintf("S%d", spell)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO spells (serverid, spellid, addedorder, onHotBar, whereonBar, unk1, showhide) VALUES (?, ?, ?, ?, ?, 0, -1)`,
			c.ServerID, spell, order, on, where); err != nil {
			t.Fatal(err)
		}
	}
	// slot 0 taken, slot 1 named by a spell taken off it, slot 2 taken, and a
	// spell on the third bar, which is no matter
	add(100, 0, 1, 0)
	add(101, 1, 0, 1)
	add(102, 2, 1, 2)
	add(103, 3, 1, 10)
	add(104, 4, 0, -1)
	sp := NewSpellbookStore(db)
	put := func(spell, want int, wantOK bool) {
		t.Helper()
		slot, ok, err := sp.PutOnFreeBarSlot(c.ServerID, spell)
		if err != nil || ok != wantOK || ok && slot != want {
			t.Fatalf("spell %d: slot %d, %v, %v; want %d, %v", spell, slot, ok, err, want, wantOK)
		}
	}
	put(104, 1, true)
	for i, slot := range []int{3, 4, 5, 6, 7, 8, 9} {
		add(110+i, 5+i, 0, -1)
		put(110+i, slot, true)
	}
	add(120, 20, 0, -1)
	put(120, 0, false)
	var on, where int
	if err := db.QueryRow(`SELECT onHotBar, whereonBar FROM spells WHERE serverid = ? AND spellid = 120`, c.ServerID).Scan(&on, &where); err != nil || on != 0 || where != -1 {
		t.Errorf("with the bars full: on %d at %d, %v", on, where, err)
	}
}
