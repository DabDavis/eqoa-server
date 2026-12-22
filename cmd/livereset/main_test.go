package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// liveDB is a small Live database: a start row, a kit and two played
// characters with their play.
func liveDB(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "live.db")
	db, err := database.NewSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO defaultcharacter (tclass, race, humType, level, tunar, bankTunar, unusedTP, totalTP, x, y, z, facing, world)
		VALUES (0, 0, 1, 1, 0, 0, 0, 0, 25486.5, 61.4, 15547.0, 1.5, 0)`)
	exec(`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime, power, iconColor, icon, scope, recast, eqprequire, spellname, spelldesc)
		VALUES (1517, 1, 0, 0, 0, 0, 8, 0, 0, 1, 30, 63, 'Quick Strike', ''), (1623, 1, 0, 0, 0, 60, 25, 0, 0, 0, 5, -1, 'Return Home', '')`)
	exec(`INSERT INTO itempattern (patternid, itemcost, unk1, itemicon, unk2, equipslot, unk3, trade, rent, unk4, attacktype,
		weapondamage, unk5, levelreq, maxstack, maxhp, duration, classuse, raceuse, procanim, lore, unk6, craft, itemname, itemdesc, model, color)
		VALUES (1297, 0, 0, 1, 0, 12, 0, 0, 1, 0, 1, 10, 0, 1, 1, 200, 100, 32767, 2047, 0, 0, 0, 0, 'Apprentice Sword', '', -751439115, 0),
		       (5000, 0, 0, 1, 0, 12, 0, 0, 1, 0, 1, 10, 0, 1, 1, 200, 100, 32767, 2047, 0, 0, 0, 0, 'Big Sword', '', -751439115, 0)`)
	exec(`INSERT INTO startitems (race, class, humtype, patternid, count) VALUES (0, 0, 1, 1297, 1)`)

	s := database.NewSQLiteCharacterStore(db)
	for _, name := range []string{"Oldhand", "Veteran"} {
		r := &database.CharacterRecord{CharName: name, AccountID: 7, Race: 0, TClass: 0, HumType: 1, Sex: 1,
			HairColor: 3, HairStyle: 2, FaceOption: 4, ModelID: 0x0D537335}
		if _, err := s.CreateNew(r); err != nil {
			t.Fatal(err)
		}
		// played: levels, money, a better sword, a quest, a guild, mail
		exec(`UPDATE characters SET level = 40, totalXP = 999999, tunar = 123456, x = 1, y = 2, z = 3, world = 2 WHERE serverid = ?`, r.ServerID)
		exec(`INSERT INTO charinventory (serverid, stackleft, remainHP, remaincharge, patternid, equiploc, location, listnumber)
			VALUES (?, 1, 200, 0, 5000, -1, 1, 9)`, r.ServerID)
		exec(`INSERT INTO charlogout (serverid, at) VALUES (?, 1)`, r.ServerID)
		exec(`INSERT INTO charlook (serverid, part, kind, value) VALUES (?, 'skin', 1, 2)`, r.ServerID)
	}
	exec(`INSERT INTO guilds (name, leader_id) VALUES ('Old Guard', 1)`)
	exec(`INSERT INTO petitions (serverid, charname, accountid, filed) VALUES (1, 'Oldhand', 7, '2026-12-01')`)
	return path
}

// The reset makes each character anew as creation does (same name,
// account and look, level 1, its kit, its home) and empties its play, and
// leaves the world and the history; the source is never written.
func TestResetMakesEveryCharacterAnew(t *testing.T) {
	src := liveDB(t)
	srcBefore, _ := os.ReadFile(src)
	out := filepath.Join(t.TempDir(), "fresh.db")
	res, err := reset(src, out, database.NewCharacterRules{Level: 1, Tunar: 0}, options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.made != 2 {
		t.Fatalf("made %d, want 2", res.made)
	}
	if after, _ := os.ReadFile(src); string(after) != string(srcBefore) {
		t.Fatal("the source database was written")
	}

	db, err := database.NewSQLite(out)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := database.NewSQLiteCharacterStore(db)
	all, err := s.GetAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Fatalf("%d characters", len(all))
	}
	for _, c := range all {
		// the server's own load of a selected character
		got, err := s.GetByServerID(c.ServerID)
		if err != nil {
			t.Fatalf("%s does not load: %v", c.CharName, err)
		}
		if got.Level != 1 || got.TotalXP != 0 || got.Tunar != 0 || got.World != 0 || got.X != 25486.5 {
			t.Errorf("%s: level %d xp %d tunar %d world %d x %v", got.CharName, got.Level, got.TotalXP, got.Tunar, got.World, got.X)
		}
		if got.AccountID != 7 || got.Sex != 1 || got.HairColor != 3 || got.HairStyle != 2 || got.FaceOption != 4 || got.ModelID != 0x0D537335 {
			t.Errorf("%s lost who it is: %+v", got.CharName, got)
		}
		if b, ok, err := s.LoadBind(c.ServerID); err != nil || !ok || b.World != 0 {
			t.Errorf("%s bind %+v %v %v", c.CharName, b, ok, err)
		}
		looks, _ := db.CharLooks(c.ServerID)
		if len(looks) != 1 || looks[0].Part != "skin" {
			t.Errorf("%s looks %+v", c.CharName, looks)
		}
		var kit string
		db.QueryRow(`SELECT GROUP_CONCAT(patternid) FROM charinventory WHERE serverid = ?`, c.ServerID).Scan(&kit)
		if kit != "1297" {
			t.Errorf("%s carries %q, want the start kit 1297", c.CharName, kit)
		}
		var spells int
		db.QueryRow(`SELECT COUNT(*) FROM spells WHERE serverid = ?`, c.ServerID).Scan(&spells)
		if spells == 0 {
			t.Errorf("%s has no starting spells", c.CharName)
		}
	}
	count := func(table string) int {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM "` + table + `"`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, tbl := range []string{"guilds", "charlogout"} {
		if n := count(tbl); n != 0 {
			t.Errorf("%s keeps %d rows", tbl, n)
		}
	}
	for tbl, want := range map[string]int{"petitions": 1, "itempattern": 2, "startitems": 1, "livereset_map": 2} {
		if n := count(tbl); n != want {
			t.Errorf("%s has %d rows, want %d", tbl, n, want)
		}
	}
}

// With -drop-looks no skin or tattoo colour comes over, the body and face do;
// with -close-raids every raid is closed, its rows still there, and opening
// them all puts the world back as the old database had it. Slots a character
// bought and its auctions are gone; a household a GM exempted and the house's
// standing lots are not.
func TestResetDropsLooksAndClosesRaids(t *testing.T) {
	src := liveDB(t)
	db, err := database.NewSQLite(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO npcs (id, npc_name, world, x_coord, y_coord, z_coord, facing, modelid, size, npc_level, npc_type, race) VALUES
			(600, 'Granavik', 4, 4318, 50, 4700, 0, 1893243078, 1.0, 62, 0, '0'), (601, 'Kratas', 0, 13475, 50, 31455, 0, 1893243078, 1.0, 57, 0, '0')`,
		`INSERT OR REPLACE INTO quests (questid, name, enabled, giver) VALUES (101300, 'a', 1, 'x'), (101265, 'b', 1, 'x')`,
		`INSERT INTO charslots (serverid, pack, bank, pack_steps, bank_steps, updated) VALUES (1, 5, 0, 1, 0, '')`,
		`INSERT INTO boxexempt (accountid) VALUES (7)`,
		`INSERT INTO autoexempt (accountid, feature, by) VALUES (7, 'heals', 'a GM')`,
		`INSERT INTO auction_lots (seller, seller_name, patternid, stack, remainhp, charges, min_bid, buyout, fee, listed_at, ends_at, perpetual) VALUES
			(0, 'the house', 1297, 1, 0, 0, 5, 5, 0, 0, 4102444800, 1), (1, 'Oldhand', 5000, 1, 0, 0, 5, 5, 0, 0, 4102444800, 0)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()
	out := filepath.Join(t.TempDir(), "fresh.db")
	res, err := reset(src, out, database.NewCharacterRules{Level: 1}, options{dropLooks: true, closeRaids: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.made != 2 || res.looksDropped != 2 || len(res.stages) != len(database.RaidStages) {
		t.Fatalf("%+v", res)
	}
	// the dry run counts the house's lot apart, and the copy, with the accounts
	// in it, is its owner's alone
	ro, err := openReadOnly(src)
	if err != nil {
		t.Fatal(err)
	}
	p, err := survey(ro)
	ro.Close()
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range p.tables {
		if i.name == "auction_lots" && (i.rows != 2 || i.spare != 1) || i.name != "auction_lots" && i.spare != 0 {
			t.Errorf("%s: %d rows, %d of them kept", i.name, i.rows, i.spare)
		}
	}
	if fi, err := os.Stat(out); err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("the copy's mode: %v %v", fi.Mode(), err)
	}
	if db, err = database.NewSQLite(out); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	state := func() (s string) {
		if err := db.QueryRow(`SELECT (SELECT COUNT(*) FROM charlook) || ' ' || (SELECT COUNT(*) FROM charslots) || ' ' || (SELECT COUNT(*) FROM boxexempt) || ' ' || (SELECT GROUP_CONCAT(feature) FROM autoexempt) || ' ' ||
			(SELECT GROUP_CONCAT(seller_name) FROM auction_lots) || ' ' ||
			(SELECT COUNT(*) FROM npcs) || ' ' || (SELECT COALESCE(GROUP_CONCAT(npc_row), '') FROM npchidden) || ' ' ||
			(SELECT GROUP_CONCAT(questid || ':' || enabled) FROM (SELECT * FROM quests WHERE questid IN (101265, 101300) ORDER BY questid))`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if got := state(); got != "0 0 1 heals the house 2 600 101265:1,101300:0" {
		t.Fatalf("closed: %s", got)
	}
	if err := db.SetRaidStage("all", true, "t", time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := state(); got != "0 0 1 heals the house 2  101265:1,101300:1" {
		t.Fatalf("opened: %s", got)
	}
}

// Every table the server makes is placed: one added without a place stops
// the reset rather than being kept or emptied by a guess.
func TestEveryServerTableIsPlaced(t *testing.T) {
	path := filepath.Join(t.TempDir(), "schema.db")
	db, err := database.NewSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p, err := survey(db.DB)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range p.unplaced {
		t.Errorf("table %s (columns %s) is in no list in tables.go", u.name, strings.Join(u.cols, ","))
	}
	if place("charnewthing", []string{"id"}) != "" || place("bounties", []string{"serverid"}) != "" {
		t.Error("an unknown player table was placed")
	}
	if place("npcs", []string{"id", "npc_name"}) != "world" {
		t.Error("npcs is not the world's")
	}
}

// A database a process has open is named (the running server's is refused).
func TestHoldersNamesAnOpenDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "held.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE x (a)`); err != nil {
		t.Fatal(err)
	}
	if len(holders(path)) == 0 {
		t.Error("an open database was not seen as held")
	}
	if len(holders(path+".other")) != 0 {
		t.Error("a file no one holds was seen as held")
	}
}
