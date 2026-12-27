package database

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"modernc.org/sqlite"
)

// keptDB is a database with an item, a pool, a table and a merchant for a
// "beetle", its kept reads standing on their versions alone.
func keptDB(t *testing.T) (*SQLiteDB, *InventoryStore, func(string, ...any)) {
	t.Helper()
	was := SetInventorySettle(0)
	t.Cleanup(func() { SetInventorySettle(was) })
	db, err := NewSQLite(filepath.Join(t.TempDir(), "kept.db"))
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
	exec(`DELETE FROM lootpool`)
	exec(`DELETE FROM lootrate`)
	exec(`DELETE FROM lootpreset`)
	exec(`DELETE FROM lootcreature`)
	exec(`DELETE FROM npcloot`)
	exec(`DELETE FROM loottables`)
	for i, name := range []string{"Shell", "Wing", "Eye"} {
		exec(`INSERT INTO itempattern (patternid, itemcost, unk1, itemicon, unk2, equipslot, unk3, trade, rent, unk4, attacktype,
			weapondamage, unk5, levelreq, maxstack, maxhp, duration, classuse, raceuse, procanim, lore, unk6, craft, itemname, itemdesc, model, color)
			VALUES (?, 1, 0, 0, 0, -1, 0, 0, 1, 0, 0, 0, 0, 1, 1, 0, 0, 32767, 32767, 0, 0, 0, 0, ?, '', 0, 0)`, 9001+i, name)
	}
	exec(`INSERT INTO lootpreset (name, active) VALUES ('a', 1), ('b', 0)`)
	exec(`INSERT INTO lootrate (preset, profile, category, rate, position) VALUES ('a', 'xp', 'trash', 0.5, 1), ('b', 'xp', 'gems', 1, 1),
		('a', 'boss', 'gems', 1, 1)`)
	exec(`INSERT INTO lootcreature (npc_name, region, profile) VALUES ('beetle', 'plains', '')`)
	exec(`INSERT INTO lootpool (category, region, npc_name, patternid, weight, minlevel, maxlevel) VALUES
		('trash', 'plains', '', 9001, 1, 1, 10), ('trash', '*', '', 9002, 2, 5, 20), ('trash', 'plains', '', 9003, 3, 1, 60)`)
	exec(`INSERT INTO npcloot (npc_name, tablename, chance) VALUES ('beetle', 'bugs', 25)`)
	exec(`INSERT INTO loottables (tablename, patternid, weight, minlevel, maxlevel) VALUES ('bugs', 9001, 1, 1, 60)`)
	exec(`INSERT INTO npcs (id, npc_name) SELECT 5, 'beetle' WHERE NOT EXISTS (SELECT 1 FROM npcs WHERE id = 5)`)
	return db, NewInventoryStore(db), exec
}

// rollsText is a creature's category rolls and table rolls and its own items.
func rollsText(t *testing.T, inv *InventoryStore, name string, level int) string {
	t.Helper()
	cats, err := inv.CategoryRolls(name, level)
	if err != nil {
		t.Fatal(err)
	}
	s := ""
	list := func(cs []LootChoice) {
		for _, c := range cs {
			s += fmt.Sprintf(" %s*%d", c.Item.Pattern.ItemName, c.Weight)
		}
		s += ";"
	}
	for _, r := range cats {
		s += fmt.Sprintf("%s %g:", r.Category, r.Rate)
		list(r.Choices)
	}
	tables, err := inv.NPCLootRolls(name, level)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range tables {
		s += fmt.Sprintf(" %s %g:", r.Table, r.Chance)
		list(r.Choices)
	}
	items, err := inv.GetNPCItems(5)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		s += " own " + it.Pattern.ItemName
	}
	return s
}

// What a creature rolls is kept, and follows every row it is made of: each
// table's change is in the next read.
func TestLootReadsFollowTheirRows(t *testing.T) {
	db, inv, exec := keptDB(t)
	is := func(what, want string) {
		t.Helper()
		for range 2 { // read, and kept
			if got := rollsText(t, inv, "Beetle", 7); got != want {
				t.Fatalf("%s: %q, want %q", what, got, want)
			}
		}
	}
	is("as stored", "trash 0.5: Shell*1 Wing*2 Eye*3; bugs 25: Shell*1;")
	a, err := inv.lootCreatures()
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := inv.lootCreatures(); a != b {
		t.Error("the creatures were read again with nothing changed")
	}
	if p, _ := inv.regionPool("plains"); len(p["trash"]) != 2 {
		t.Errorf("the plains' pool: %d of trash", len(p["trash"]))
	}
	exec(`UPDATE lootpool SET weight = 9 WHERE patternid = 9002`)
	is("a pool's row changed", "trash 0.5: Shell*1 Wing*9 Eye*3; bugs 25: Shell*1;")
	exec(`INSERT INTO lootpool (category, region, npc_name, patternid, weight) VALUES ('trash', '*', 'beetle', 9003, 4)`)
	is("its own pool", "trash 0.5: Eye*4; bugs 25: Shell*1;")
	exec(`DELETE FROM lootpool WHERE npc_name = 'beetle'`)
	exec(`UPDATE itempattern SET itemname = 'Horn' WHERE patternid = 9001`)
	is("an item's record", "trash 0.5: Horn*1 Wing*9 Eye*3; bugs 25: Horn*1;")
	exec(`UPDATE lootrate SET rate = 0.25 WHERE preset = 'a' AND category = 'trash'`)
	is("a rate", "trash 0.25: Horn*1 Wing*9 Eye*3; bugs 25: Horn*1;")
	exec(`UPDATE lootcreature SET profile = 'boss' WHERE npc_name = 'beetle'`)
	is("its profile", "gems 1:; bugs 25: Horn*1;")
	exec(`UPDATE lootcreature SET profile = '', region = '-'`)
	is("a creature that rolls none", " bugs 25: Horn*1;")
	exec(`UPDATE lootcreature SET region = 'swamp'`)
	is("another region", "trash 0.25: Wing*9; bugs 25: Horn*1;")
	exec(`UPDATE lootpreset SET active = 1 - active`)
	is("the other preset", "gems 1:; bugs 25: Horn*1;")
	exec(`UPDATE npcloot SET chance = 60`)
	is("a table's chance", "gems 1:; bugs 60: Horn*1;")
	exec(`UPDATE loottables SET minlevel = 8`)
	is("a table's level", "gems 1:; bugs 60:;")
	exec(`INSERT INTO npcitem (npcid, patternid) VALUES (5, 9002)`)
	is("an item of its own", "gems 1:; bugs 60:; own Wing")
	db.SetPersonalSpells([]int{9002}) // no row's change: the records are read by it (bindSpell)
	if items, _ := inv.GetNPCItems(5); items[0].Pattern.Trade != 1 {
		t.Error("a quest's spell is still for trade")
	}
	items, _ := inv.GetNPCItems(5)
	items[0].Pattern.ItemName, items[0].StackLeft = "Mine", 7
	is("a caller's change to its copy", "gems 1:; bugs 60:; own Wing")
	exec(`DELETE FROM npcitem`)
	is("none of its own again", "gems 1:; bugs 60:;")
}

// A creature's lootcreature row is its spawn's own, else its key's, however
// it was stored.
func TestLootCreatureRowsByKey(t *testing.T) {
	_, inv, exec := keptDB(t)
	exec(`INSERT INTO lootcreature (npc_name, region) VALUES ('#77', 'desert'), (' Sand Rat$', 'coast'), ('WOLF', 'one'), ('wolf', 'two')`)
	c, err := inv.lootCreatures()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct{ row, key, region string }{
		{"", "beetle", "plains"}, {"#77", "beetle", "desert"}, {"#78", "beetle", "plains"},
		{"", "sand rat", "coast"}, {"", "wolf", "two"}, {"", "bear", ""}, {"", "", ""},
	} {
		if got := c.of(want.row, want.key).region; got != want.region {
			t.Errorf("row %q, key %q: region %q, want %q", want.row, want.key, got, want.region)
		}
	}
}

// Another process's change is seen at the next ask, not before; within
// InventorySettle of a change nothing is kept.
func TestKeptReadsSeeOtherProcesses(t *testing.T) {
	db, inv, exec := keptDB(t)
	other, err := NewSQLite(db.path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	ctx := context.Background()
	conn, err := other.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.Raw(func(dc any) error { // no hooks on it: as another process's
		h := dc.(sqlite.HookRegisterer)
		h.RegisterPreUpdateHook(nil)
		h.RegisterCommitHook(nil)
		return nil
	})
	db.noteOtherWriters(time.Now())
	before := rollsText(t, inv, "beetle", 7)
	if _, err := conn.ExecContext(ctx, `UPDATE loottables SET weight = 5`); err != nil {
		t.Fatal(err)
	}
	if got := rollsText(t, inv, "beetle", 7); got != before {
		t.Errorf("before the ask: %q, was %q", got, before)
	}
	db.noteOtherWriters(time.Now().Add(time.Hour))
	if got := rollsText(t, inv, "beetle", 7); got == before {
		t.Errorf("after the ask, still %q", got)
	}

	SetInventorySettle(time.Hour)
	exec(`UPDATE lootcreature SET region = 'coast'`)
	a, _ := inv.lootCreatures()
	if b, _ := inv.lootCreatures(); a == b {
		t.Error("a read just after a change was kept")
	}
}

// A character's hands and its book are kept until its own rows change, or a
// record they are read with; the book's also when it goes to another account.
func TestHandsAndBooksFollowTheirRows(t *testing.T) {
	db, inv, exec := keptDB(t)
	exec(`INSERT INTO accountinfo (accountid, username) VALUES (1, 'one'), (2, 'two')`)
	for i, name := range []string{"Ann", "Bob"} {
		exec(`INSERT INTO characters (charName, accountid, serverid, modelid, tclass, race, humType, level, haircolor, hairlength, hairstyle, faceoption, sex)
			VALUES (?, 1, ?, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0)`, name, 71+i)
	}
	exec(`UPDATE itempattern SET unk3 = 1 WHERE patternid = 9003`) // arrows
	const give = `INSERT INTO charinventory (serverid, stackleft, remainHP, remaincharge, patternid, equiploc, location, listnumber) VALUES (?, 1, 0, 0, ?, ?, ?, ?)`
	exec(give, 71, 9001, 14, 0, 1) // in its hand
	exec(give, 71, 9002, -1, 0, 2) // in its pack
	exec(give, 71, 9003, -1, 0, 3) // its arrows
	exec(give, 71, 9003, -1, 1, 4) // arrows in the bank
	hands := func(id uint32) string {
		t.Helper()
		rows, err := inv.HandRows(id)
		if err != nil {
			t.Fatal(err)
		}
		s := ""
		for _, r := range rows {
			s += fmt.Sprintf("%s@%d ", r.Pattern.ItemName, r.EquipLoc)
		}
		return s
	}
	is := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Fatalf("%s: %q, want %q", what, got, want)
		}
	}
	is("its hands", hands(71), "Shell@14 Eye@-1 ")
	is("its hands, kept", hands(71), "Shell@14 Eye@-1 ")
	is("another's", hands(72), "")
	rows, _ := inv.HandRows(71)
	rows[0].Pattern.ItemName = "Mine"
	is("a caller's change to its copy", hands(71), "Shell@14 Eye@-1 ")
	exec(`UPDATE charinventory SET equiploc = -1 WHERE serverid = 71 AND equiploc = 14`)
	is("taken off", hands(71), "Eye@-1 ")
	exec(`UPDATE charinventory SET equiploc = 16 WHERE serverid = 71 AND patternid = 9002`)
	is("another taken up", hands(71), "Wing@16 Eye@-1 ")
	exec(`UPDATE itempattern SET itemname = 'Great Wing' WHERE patternid = 9002`)
	is("its record changed", hands(71), "Great Wing@16 Eye@-1 ")
	db.SetPatternView(func(id uint32, p *ItemPatternRecord) { p.ItemName = fmt.Sprintf("%s of %d", p.ItemName, id) })
	is("a view of the character's own", hands(71), "Great Wing of 71@16 Eye of 71@-1 ")
	db.SetPatternView(func(id uint32, p *ItemPatternRecord) {})
	is("no longer", hands(71), "Great Wing@16 Eye@-1 ")

	spells := NewSpellbookStore(db)
	for i, name := range []string{"Bolt", "Heal"} {
		exec(`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime, power, iconColor, icon, scope, recast, eqprequire, spellname, spelldesc)
			VALUES (?, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, ?, '')`, 801+i, name)
	}
	const learn = `INSERT INTO spells (serverid, spellid, addedorder, onHotBar, whereonBar, unk1, showhide) VALUES (?, ?, ?, 0, -1, 0, -1)`
	exec(learn, 71, 801, 0)
	book := func(id uint32) string {
		t.Helper()
		b, err := spells.Book(id)
		if err != nil {
			t.Fatal(err)
		}
		s := ""
		for _, e := range b {
			s += fmt.Sprintf("%s:%d ", e.Pattern.SpellName, e.OnHotBar)
		}
		return s
	}
	is("its book", book(71), "Bolt:0 ")
	a, _ := spells.Book(71)
	if b, _ := spells.Book(71); &a[0] != &b[0] {
		t.Error("the book was read again with nothing changed")
	}
	exec(learn, 71, 802, 1)
	is("a spell learned", book(71), "Bolt:0 Heal:0 ")
	exec(learn, 72, 802, 0)
	if c, _ := spells.Book(71); len(c) != 2 {
		t.Error("another's spell in its book")
	}
	exec(`UPDATE spells SET onHotBar = 1 WHERE serverid = 71 AND spellid = 802`)
	is("one put on its bar", book(71), "Bolt:0 Heal:1 ")
	exec(`UPDATE spellpattern SET spellname = 'Great Bolt' WHERE spellid = 801`)
	is("its record changed", book(71), "Great Bolt:0 Heal:1 ")
	exec(`INSERT INTO spellowners (spellid, accountid) VALUES (802, 1)`)
	is("a spell of its account's", book(71), "Great Bolt:0 Heal:1 ")
	exec(`UPDATE characters SET level = 2 WHERE serverid = 71`)
	exec(`UPDATE characters SET accountid = 2 WHERE serverid = 71`)
	is("moved to another account", book(71), "Great Bolt:0 ")
	exec(`DELETE FROM spells WHERE serverid = 71`)
	is("all forgotten", book(71), "")
}

// A spell's own rows and an item by its name follow their tables.
func TestSpellReadsFollowTheirRows(t *testing.T) {
	db, inv, exec := keptDB(t)
	s := NewSpellbookStore(db)
	if _, ok, err := s.SpellEffectRow(801); ok || err != nil {
		t.Fatalf("no effect yet: %v, %v", ok, err)
	}
	exec(`INSERT INTO spelleffect (spellid, line, fxdict, source) VALUES (801, 'Damage 5', 3, 'gm')`)
	if r, ok, _ := s.SpellEffectRow(801); !ok || r.Line != "Damage 5" || r.FX != 3 {
		t.Errorf("its effect: %+v, %v", r, ok)
	}
	exec(`UPDATE spelleffect SET line = 'Damage 9' WHERE spellid = 801`)
	if r, _, _ := s.SpellEffectRow(801); r.Line != "Damage 9" {
		t.Errorf("its effect changed: %+v", r)
	}
	if grp, _, err := s.RecastGroup(801); grp != "" || err != nil {
		t.Errorf("no group yet: %q, %v", grp, err)
	}
	if err := s.SetRecastGroup(801, "bolts"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRecastGroup(802, "bolts"); err != nil {
		t.Fatal(err)
	}
	if grp, ids, _ := s.RecastGroup(801); grp != "bolts" || len(ids) != 2 {
		t.Errorf("its group: %q %v", grp, ids)
	}
	if _, ok, err := s.SpellArea(801); ok || err != nil {
		t.Fatalf("no area yet: %v, %v", ok, err)
	}
	exec(`INSERT INTO spellarea (spellid, centre, radius, maxtargets) VALUES (801, 1, 12, 4)`)
	if r, ok, err := s.SpellArea(801); !ok || r.Radius != 12 || err != nil {
		t.Errorf("its area: %+v, %v, %v", r, ok, err)
	}
	if f, err := s.LegacyFormsOf(801); len(f) != 0 || err != nil {
		t.Errorf("no older form yet: %v, %v", f, err)
	}
	exec(`INSERT INTO legacyforms (spellid, legacy_spellid, mastery_id, note, enabled) VALUES (801, 802, 4, '', 1)`)
	if f, _ := s.LegacyFormsOf(801); len(f) != 1 || f[0].LegacySpellID != 802 {
		t.Errorf("its older form: %v", f)
	}
	if p, ok, _ := inv.ItemPatternByName(" WING "); !ok || p.PatternID != 9002 {
		t.Errorf("the wing: %+v, %v", p.PatternID, ok)
	}
	exec(`UPDATE itempattern SET itemname = 'Feather' WHERE patternid = 9002`)
	if _, ok, _ := inv.ItemPatternByName("wing"); ok {
		t.Error("a wing no item is named any more")
	}
	if p, ok, _ := inv.ItemPatternByName("feather"); !ok || p.PatternID != 9002 {
		t.Errorf("the feather: %+v, %v", p.PatternID, ok)
	}
}
