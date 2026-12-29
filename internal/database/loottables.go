package database

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// loottables and npcloot: what a creature's corpse rolls at its death, beside
// its npcitem rows (handlers/loot.go; F3 pass 18, the user's "if you see the
// loot tables for them add them"). loottables is the tables' items, a row an
// item of a table: tablename (an EQOA-Data biome's, "generic", a named
// creature's own), the item, its weight among the table's, and the creature
// levels it drops for (minlevel..maxlevel). npcloot binds a creature by NAME,
// as npcclass keys it (NPCClassKey), to a table: chance is a roll's, in
// percent, rolls how many a kill makes; or, with chances set ("100,75,20"),
// a roll each, in turn, at its own chance (chance and rolls then unused);
// each roll that lands takes one item of the table for the creature's level,
// by weight. anylevel 1 lets this creature drop the table's equipment however
// far above its own level (handlers/loot.go lootLevelReach). source: gm, or
// camp-seed for tools/seed_camp_loot.py's rows (its --undo deletes those it
// wrote that no GM has changed).
const lootSchema = `
	CREATE TABLE IF NOT EXISTS loottables (
		id        INTEGER PRIMARY KEY AUTOINCREMENT,
		tablename TEXT NOT NULL,
		patternid INTEGER NOT NULL,
		weight    INTEGER NOT NULL DEFAULT 1,
		minlevel  INTEGER NOT NULL DEFAULT 1,
		maxlevel  INTEGER NOT NULL DEFAULT 60,
		source    TEXT NOT NULL DEFAULT 'gm'
	);
	CREATE INDEX IF NOT EXISTS idx_loottables_table ON loottables(tablename);
	CREATE TABLE IF NOT EXISTS npcloot (
		npc_name  TEXT NOT NULL,
		tablename TEXT NOT NULL,
		chance    INTEGER NOT NULL DEFAULT 25,
		rolls     INTEGER NOT NULL DEFAULT 1,
		note      TEXT NOT NULL DEFAULT '',
		source    TEXT NOT NULL DEFAULT 'gm',
		chances   TEXT NOT NULL DEFAULT '',
		anylevel  INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (npc_name, tablename)
	);`

// ensureLootTables makes tables loottables and npcloot, and the categories'
// lootcategory, lootpool and lootregion (lootcategory.go) (initSchema); an
// npcloot made before its chances or anylevel column gets it, empty or 0 (every
// row rolls as before).
func (db *SQLiteDB) ensureLootTables() error {
	if _, err := db.Exec(lootSchema); err != nil {
		return fmt.Errorf("loottables: %w", err)
	}
	for _, c := range []struct{ name, def string }{
		{"chances", "TEXT NOT NULL DEFAULT ''"},
		{"anylevel", "INTEGER NOT NULL DEFAULT 0"},
	} {
		has, err := hasColumn(db.DB, "npcloot", c.name)
		if err != nil {
			return fmt.Errorf("npcloot: %w", err)
		}
		if !has {
			if _, err := db.Exec(`ALTER TABLE npcloot ADD COLUMN ` + c.name + ` ` + c.def); err != nil {
				return fmt.Errorf("npcloot %s: %w", c.name, err)
			}
		}
	}
	if _, err := db.Exec(lootCategorySchema); err != nil {
		return fmt.Errorf("lootcategory: %w", err)
	}
	return nil
}

// LootChoice is one item a table may give a creature: the corpse's record of
// it (one, at full condition) and its weight among the table's.
type LootChoice struct {
	Item   CharInventoryEntry
	Weight int
}

// LootRoll is one table bound to a creature: its chance a roll (percent; a
// fraction may be written, npcloot.chance 0.1 for one in a thousand: work board
// 1310 item 2, 1599), its rolls a kill, and its items for the creature's level.
type LootRoll struct {
	Table  string
	Chance float64
	Rolls  int
	// Chances, when set (npcloot.chances), is each roll's own chance in
	// percent, in turn: a roll each, in place of Rolls rolls at Chance.
	Chances []float64
	// AnyLevel (npcloot.anylevel) keeps the table's equipment however far
	// above the creature's level.
	AnyLevel bool
	Choices  []LootChoice
}

// RollCount is how many rolls a kill makes: one a chance in Chances, else
// Rolls (none below one).
func (r LootRoll) RollCount() int {
	if len(r.Chances) > 0 {
		return len(r.Chances)
	}
	return max(r.Rolls, 0)
}

// RollChance is roll i's chance in percent (i from 0 to RollCount()-1).
func (r LootRoll) RollChance(i int) float64 {
	if len(r.Chances) > 0 {
		return r.Chances[i]
	}
	return r.Chance
}

// ParseLootChances reads an npcloot.chances column: each roll's chance in
// percent, in turn, comma separated ("100,75,20": a sure roll, then one at
// 75%, then one at 20%); empty, none (the row rolls rolls times at chance).
// A chance below 0, above 100 or unreadable is an error.
func ParseLootChances(s string) ([]float64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	var out []float64
	for _, f := range strings.Split(s, ",") {
		v, err := strconv.ParseFloat(strings.TrimSpace(f), 64)
		if err != nil || math.IsNaN(v) || v < 0 || v > 100 {
			return nil, fmt.Errorf("chances %q: %q is no chance from 0 to 100", s, f)
		}
		out = append(out, v)
	}
	return out, nil
}

// NPCLootRolls is the loot tables bound to a creature of that name, each with
// its items for that level (none: the table gives nothing at this level). A
// binding whose chances cannot be read is left out, and logged: the creature's
// other tables still roll.
func (s *InventoryStore) NPCLootRolls(name string, level int) ([]LootRoll, error) {
	bound, err := s.lootBound()
	if err != nil {
		return nil, err
	}
	out := slices.Clone(bound[NPCClassKey(name)])
	for i := range out {
		rows, err := s.lootTable(out[i].Table)
		if err != nil {
			return nil, err
		}
		out[i].Choices = choicesAt(level, rows)
	}
	return out, nil
}
