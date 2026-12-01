package database

import (
	"errors"
	"fmt"
	"testing"
)

func TestHeroicMarksRedemption(t *testing.T) {
	db, chars := newCharDB(t)
	set := HeroicMarksFor("mythic_nagafen")
	const godTouched = "FR:25,CR:25,LR:25,AR:25,PR:25,DR:25"
	if _, err := db.Exec(`INSERT INTO cmcatalog (id,name,mastery,rank,cost,level,spent,effects)
		VALUES (?, 'God Touched', 'God Touched', 1, 75, 50, 500, ?)`, set.Mastery.Base, godTouched); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.InstallHeroicMarks(); err != nil {
			t.Fatal(err)
		}
	}
	var name, effects string
	var rank, parent, cost, level, spent int
	if err := db.QueryRow(`SELECT name,rank,parent,cost,level,spent,effects FROM cmcatalog WHERE id=?`, set.Mastery.ID).
		Scan(&name, &rank, &parent, &cost, &level, &spent, &effects); err != nil {
		t.Fatal(err)
	}
	if name != "God Touched II" || rank != 2 || parent != set.Mastery.Base || cost != 75 || level != 50 || spent != 500 || effects != godTouched {
		t.Fatalf("bad second rank: %q rank %d parent %d cost %d level %d spent %d effects %q", name, rank, parent, cost, level, spent, effects)
	}
	a := &CharacterRecord{AccountID: 1, CharName: "Ember"}
	b := &CharacterRecord{AccountID: 1, CharName: "Ash"}
	for _, c := range []*CharacterRecord{a, b} {
		if err := chars.Create(c); err != nil {
			t.Fatal(err)
		}
	}
	inv := NewInventoryStore(db)
	role, wrong := set.RoleFor(7), set.RoleFor(0)
	put := func(pat, qty, loc int) {
		t.Helper()
		if _, err := inv.AddCharItem(a.ServerID, pat, qty, 0, 0, loc); err != nil {
			t.Fatal(err)
		}
	}
	spend := func(reward HeroicReward, limit int, want error) HeroicRedemption {
		t.Helper()
		got, err := inv.RedeemHeroicMarks(a.ServerID, 7, limit, set.Boss, reward)
		if !errors.Is(err, want) {
			t.Fatalf("redeem %d: got %v, want %v", reward, err, want)
		}
		return got
	}
	put(wrong.MarkID, 99, 0)
	put(role.MarkID, 99, 1)
	spend(HeroicUnlock, 40, ErrHeroicShort)
	put(role.MarkID, 1, 0)
	put(role.MarkID, 2, 0)
	if got := spend(HeroicUnlock, 40, nil); len(got.Taken) != 2 {
		t.Fatalf("unlock should use two stacks: %+v", got.Taken)
	}
	spend(HeroicUnlock, 40, ErrHeroicClaimed)
	for _, c := range []*CharacterRecord{a, b} {
		flags, err := chars.HeroicMasteryUnlocks(c.ServerID)
		if err != nil || flags[set.Boss] != (c == a) {
			t.Fatalf("%s unlocks %v: %v", c.CharName, flags, err)
		}
	}
	put(role.MarkID, 7, 0)
	spend(HeroicRelic, 2, ErrHeroicPackFull)
	ring := spend(HeroicRelic, 40, nil).Item
	if ring.Pattern.PatternID != role.RelicID || ring.Pattern.Trade != 1 || ring.Pattern.Lore != 1 {
		t.Fatalf("bad relic: %+v", ring)
	}
	if err := inv.DeleteCharItem(a.ServerID, ring.ItemID); err != nil {
		t.Fatal(err)
	}
	spend(HeroicRelic, 40, ErrHeroicClaimed)
	for range 2 {
		stone := spend(HeroicTeleport, 40, nil).Item
		if stone.Charges != 50 || stone.Pattern.PatternID != set.Teleport.ID || stone.Pattern.ProcAnim != ItemTypeGem {
			t.Fatalf("bad teleport item: %+v", stone)
		}
	}
	spend(HeroicTeleport, 40, ErrHeroicShort)
	spell, err := NewSpellbookStore(db).SpellPattern(set.Teleport.Spell)
	if err != nil || spell.CastTime != 2 {
		t.Fatalf("teleport definition: %+v, %v", spell, err)
	}
}

// A start keeps a row a GM edited, with the marks on, and puts a deleted one
// back. Only a set's first install refuses: another record's ID, or no mastery
// to copy; then nothing of the catalog is in.
func TestHeroicMarksKeepEditedRows(t *testing.T) {
	set := HeroicMarksFor("mythic_nagafen")
	ring, mark, stone := set.Roles[0].RelicID, set.Roles[0].MarkID, set.Teleport
	fresh := func() *SQLiteDB {
		db, _ := newCharDB(t)
		for _, each := range heroicMarkSets {
			if _, err := db.Exec(`INSERT INTO cmcatalog (id,name,mastery,rank,cost) VALUES (?, 'Test', 'Test', 1, 75)`,
				each.Mastery.Base); err != nil {
				t.Fatal(err)
			}
		}
		return db
	}
	count := func(db *SQLiteDB, where string) (n int) {
		t.Helper()
		if err := db.QueryRow(`SELECT COUNT(*) FROM ` + where).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	item := func(id int, is string) string { return fmt.Sprintf(`itempattern WHERE patternid = %d AND %s`, id, is) }

	db := fresh()
	if err := db.InstallHeroicMarks(); err != nil {
		t.Fatal(err)
	}
	if count(db, item(ring, fmt.Sprintf(`itemicon = %d`, heroicRingIcon))) != 1 ||
		count(db, item(mark, fmt.Sprintf(`itemicon = %d`, heroicRingIcon))) != 0 {
		t.Error("a ring, and only a ring, is to have the ring icon")
	}
	for _, c := range []struct{ table, change, where string }{
		{"itempattern", `itemname = 'Renamed'`, fmt.Sprintf(`patternid = %d`, ring)},
		{"itempattern", `itemdesc = 'Reworded'`, fmt.Sprintf(`patternid = %d`, ring)},
		{"itempattern", `trade = 0`, fmt.Sprintf(`patternid = %d`, mark)},
		{"itempattern", `rent = 0`, fmt.Sprintf(`patternid = %d`, mark)},
		{"itempattern", `maxstack = 5`, fmt.Sprintf(`patternid = %d`, mark)},
		{"itempattern", `classuse = 32767`, fmt.Sprintf(`patternid = %d`, ring)},
		{"itempattern", `equipslot = 3`, fmt.Sprintf(`patternid = %d`, ring)},
		{"itempattern", `lore = 0`, fmt.Sprintf(`patternid = %d`, ring)},
		{"itempattern", `itemdesc = 'Reworded'`, fmt.Sprintf(`patternid = %d`, stone.ID)},
		{"spellpattern", `spellname = 'Renamed'`, fmt.Sprintf(`spellid = %d`, stone.Spell)},
		{"spelleffect", `source = 'gm'`, fmt.Sprintf(`spellid = %d`, stone.Spell)},
		{"itemeffect", `source = 'gm'`, fmt.Sprintf(`patternid = %d`, stone.ID)},
		{"itemspell", `source = 'gm'`, fmt.Sprintf(`patternid = %d`, stone.ID)},
		{"cmcatalog", `enabled = 0`, fmt.Sprintf(`id = %d`, set.Mastery.Base)},
	} {
		db := fresh()
		if err := db.InstallHeroicMarks(); err != nil {
			t.Fatal(err)
		}
		res, err := db.Exec(`UPDATE ` + c.table + ` SET ` + c.change + ` WHERE ` + c.where)
		if err != nil {
			t.Fatal(err)
		}
		if n, _ := res.RowsAffected(); n != 1 {
			t.Fatalf("%s, %s: changed %d rows", c.table, c.change, n)
		}
		if err := db.InstallHeroicMarks(); err != nil {
			t.Errorf("%s, %s: the next start: %v", c.table, c.change, err)
		}
		if count(db, c.table+` WHERE `+c.where+` AND `+c.change) != 1 {
			t.Errorf("%s, %s: the edit was not kept", c.table, c.change)
		}
		if count(db, fmt.Sprintf(`cmcatalog WHERE id = %d AND enabled = 1`, set.Mastery.ID)) != 1 {
			t.Errorf("%s, %s: the second rank is gone", c.table, c.change)
		}
	}
	if _, err := db.Exec(`DELETE FROM itempattern WHERE patternid = ?`, ring); err != nil {
		t.Fatal(err)
	}
	if err := db.InstallHeroicMarks(); err != nil || count(db, item(ring, `lore = 1`)) != 1 {
		t.Errorf("a deleted ring was not put back: %v", err)
	}

	taken := fresh()
	other := heroicItem(ring, "Test Sword", "", 32767)
	tx, err := taken.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := insertItemRecord(tx, ring, &other); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	noBase, _ := newCharDB(t)
	for name, db := range map[string]*SQLiteDB{"another record's ID": taken, "no mastery to copy": noBase} {
		if err := db.InstallHeroicMarks(); err == nil {
			t.Errorf("%s: installed", name)
		}
		if count(db, item(mark, `1`)) != 0 {
			t.Errorf("%s: part of the catalog is in", name)
		}
	}
}
