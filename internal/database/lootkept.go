package database

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"slices"
)

// lootkept.go — the loot tables as a death and a spawn read them, kept in
// memory until a row of theirs changes (kept.go). Each roll read them all from
// the database: every lootcreature row for the creature's (its key worked out
// on each), its region's whole pool with every item's record, and every npcitem
// row for its own.

type lootReads struct {
	creatures kept[struct{}, *lootCreatures]
	preset    kept[struct{}, string]
	rates     kept[[2]string, []CategoryRoll] // by preset and profile
	region    kept[string, lootPools]         // every creature's rows of a region
	own       kept[string, lootPools]         // a creature's own rows, by its key
	bound     kept[struct{}, map[string][]LootRoll]
	tables    kept[string, []lootRow]
	npcItems  kept[int, []CharInventoryEntry]
	holders   kept[struct{}, map[int]bool] // the npcs with npcitem rows
	junk      kept[struct{}, map[int]bool] // the items of the junk categories
	topGems   kept[struct{}, map[int]bool] // the items of the top gem and modifier categories
}

var (
	lootCreatureTables = []*tableVersion{lootCreatureRows}
	lootPresetTables   = []*tableVersion{lootPresetRows}
	lootRateTables     = []*tableVersion{lootRateRows}
	lootPoolTables     = []*tableVersion{lootPoolRows, itemPatternRows}
	poolItemTables     = []*tableVersion{lootPoolRows}
	npcLootTables      = []*tableVersion{npcLootRows}
	lootTableTables    = []*tableVersion{lootTableRows, itemPatternRows}
	npcItemTables      = []*tableVersion{npcItemRows, itemPatternRows}
	npcHolderTables    = []*tableVersion{npcItemRows}
)

// lootCreature is a lootcreature row's region and profile.
type lootCreature struct{ region, profile string }

// lootCreatures is every lootcreature row, by its name as stored and by the
// key it makes (RuleKeySQL): of several with one key, the one stored as it,
// else the first.
type lootCreatures struct{ named, keyed map[string]lootCreature }

// of is a spawn's row: its npcs row's own ("" none), else its key's.
func (c *lootCreatures) of(row, key string) lootCreature {
	if r, ok := c.named[row]; ok && row != "" {
		return r
	}
	return c.keyed[key]
}

func (s *InventoryStore) lootCreatures() (*lootCreatures, error) {
	return s.db.loot.creatures.get(s.db, lootCreatureTables, struct{}{}, func() (*lootCreatures, error) {
		rows, err := s.db.Query(`SELECT npc_name, ` + RuleKeySQL("npc_name") + `, region, profile FROM lootcreature ORDER BY rowid`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := &lootCreatures{named: map[string]lootCreature{}, keyed: map[string]lootCreature{}}
		for rows.Next() {
			var name, key string
			var c lootCreature
			if err := rows.Scan(&name, &key, &c.region, &c.profile); err != nil {
				return nil, err
			}
			out.named[name] = c
			if _, had := out.keyed[key]; !had || name == key {
				out.keyed[key] = c
			}
		}
		return out, rows.Err()
	})
}

// activePreset is the loot rates in force, "" for none.
func (s *InventoryStore) activePreset() (string, error) {
	return s.db.loot.preset.get(s.db, lootPresetTables, struct{}{}, func() (name string, err error) {
		err = s.db.QueryRow(`SELECT name FROM lootpreset WHERE active <> 0 ORDER BY name LIMIT 1`).Scan(&name)
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		return name, err
	})
}

// lootRow is one item a table or a pool may give, and to creatures of which
// levels.
type lootRow struct {
	id, min, max int
	c            LootChoice
}

// at is whether a creature of that level may give it.
func (r *lootRow) at(level int) bool { return r.min <= level && level <= r.max }

// choicesAt is the rows a creature of that level may give, in order, several
// lists each in the order of their ids taken as one.
func choicesAt(level int, lists ...[]lootRow) []LootChoice {
	n := 0
	for _, l := range lists {
		for i := range l {
			if l[i].at(level) {
				n++
			}
		}
	}
	if n == 0 {
		return nil
	}
	out := make([]LootChoice, 0, n)
	for {
		next := -1
		for i, l := range lists {
			for len(l) > 0 && !l[0].at(level) {
				l = l[1:]
			}
			lists[i] = l
			if len(l) > 0 && (next < 0 || l[0].id < lists[next][0].id) {
				next = i
			}
		}
		if next < 0 {
			return out
		}
		out = append(out, lists[next][0].c)
		lists[next] = lists[next][1:]
	}
}

// lootPools is a pool's rows by category, each in the order of their ids.
type lootPools map[string][]lootRow

// lootPool reads the pool rows cond (on lootpool l) takes, of every level.
func (s *InventoryStore) lootPool(cond string, arg any) (lootPools, error) {
	rows, err := s.db.Query(`
		SELECT l.category, l.id, l.minlevel, l.maxlevel, l.weight, 0, 1, p.maxhp, 0, -1, 0, 0,
		`+itemPatternColumns+`
		FROM lootpool l
		JOIN itempattern p ON p.patternid = l.patternid
		WHERE l.weight > 0 AND `+cond+`
		ORDER BY l.id`, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := lootPools{}
	for rows.Next() {
		var cat string
		var r lootRow
		r.c.Item, err = scanItemRow(func(dest ...any) error {
			return rows.Scan(append([]any{&cat, &r.id, &r.min, &r.max, &r.c.Weight}, dest...)...)
		})
		if err != nil {
			return nil, err
		}
		s.db.bindSpell(&r.c.Item.Pattern)
		out[cat] = append(out[cat], r)
	}
	return out, rows.Err()
}

// regionPool is every creature's pool rows of a region.
func (s *InventoryStore) regionPool(region string) (lootPools, error) {
	return s.db.loot.region.get(s.db, lootPoolTables, region, func() (lootPools, error) {
		return s.lootPool(`l.npc_name = '' AND l.region = ?`, region)
	})
}

// ownPool is a creature's own pool rows, by its key.
func (s *InventoryStore) ownPool(key string) (lootPools, error) {
	return s.db.loot.own.get(s.db, lootPoolTables, key, func() (lootPools, error) {
		return s.lootPool(`l.npc_name = ?`, key)
	})
}

// categoryPools gives each roll its creature's items at its level: its own
// rows of the category where it has any there, else its region's and any
// region's.
func (s *InventoryStore) categoryPools(out []CategoryRoll, key, region string, level int) error {
	own, err := s.ownPool(key)
	if err != nil {
		return fmt.Errorf("lootpool: %w", err)
	}
	var here, any lootPools
	if key != "" { // one with no name has every region's (its "own" rows are those of no one's)
		if here, err = s.regionPool(region); err == nil && region != AnyLootRegion {
			any, err = s.regionPool(AnyLootRegion)
		}
		if err != nil {
			return fmt.Errorf("lootpool: %w", err)
		}
	}
	for i := range out {
		cat := out[i].Category
		if out[i].Choices = choicesAt(level, own[cat]); len(out[i].Choices) == 0 {
			out[i].Choices = choicesAt(level, here[cat], any[cat])
		}
	}
	return nil
}

// JunkLoot is whether an item is one the junk categories give ("junk weapon", "junk 1-9",
// "named junk gear": the word junk in a lootpool category's name), wherever it dropped.
func (s *InventoryStore) JunkLoot(patternID int) (bool, error) {
	junk, err := s.poolItems(&s.db.loot.junk, `' ' || lower(category) || ' ' LIKE '% junk %'`)
	return junk[patternID], err
}

// TopCraftGem is whether an item is one of the crafts' ultra rare gems and modifiers (Black
// Sapphire, Blue Diamond, Heartsblood Alloy, Mindflow Crystals): what the "top gems" and
// "top modifiers" categories give, wherever it dropped.
func (s *InventoryStore) TopCraftGem(patternID int) (bool, error) {
	top, err := s.poolItems(&s.db.loot.topGems, `(category GLOB 'top gems *' OR category GLOB 'top modifiers *')`)
	return top[patternID], err
}

// poolItems is the items of the lootpool categories where takes, kept in k.
func (s *InventoryStore) poolItems(k *kept[struct{}, map[int]bool], where string) (map[int]bool, error) {
	return k.get(s.db, poolItemTables, struct{}{}, func() (map[int]bool, error) {
		rows, err := s.db.Query(`SELECT DISTINCT patternid FROM lootpool WHERE weight > 0 AND ` + where)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := map[int]bool{}
		for rows.Next() {
			var id int
			if err := rows.Scan(&id); err != nil {
				return nil, err
			}
			out[id] = true
		}
		return out, rows.Err()
	})
}

// lootBound is every creature's tables (npcloot), by its name, each in order,
// with no items.
func (s *InventoryStore) lootBound() (map[string][]LootRoll, error) {
	return s.db.loot.bound.get(s.db, npcLootTables, struct{}{}, func() (map[string][]LootRoll, error) {
		rows, err := s.db.Query(`SELECT npc_name, tablename, chance, rolls, chances, anylevel != 0 FROM npcloot ORDER BY tablename`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := map[string][]LootRoll{}
		for rows.Next() {
			var r LootRoll
			var name, chances string
			if err := rows.Scan(&name, &r.Table, &r.Chance, &r.Rolls, &chances, &r.AnyLevel); err != nil {
				return nil, err
			}
			if r.Chances, err = ParseLootChances(chances); err != nil {
				log.Printf("Loot: npcloot %q / %q left out: %v", name, r.Table, err)
				continue
			}
			out[name] = append(out[name], r)
		}
		return out, rows.Err()
	})
}

// lootTable is a table's items, for creatures of every level.
func (s *InventoryStore) lootTable(table string) ([]lootRow, error) {
	return s.db.loot.tables.get(s.db, lootTableTables, table, func() ([]lootRow, error) {
		rows, err := s.db.Query(`
			SELECT t.id, t.minlevel, t.maxlevel, t.weight, 0, 1, p.maxhp, 0, -1, 0, 0,
			`+itemPatternColumns+`
			FROM loottables t
			JOIN itempattern p ON t.patternid = p.patternid
			WHERE t.tablename = ? AND t.weight > 0
			ORDER BY t.id
		`, table)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []lootRow
		for rows.Next() {
			var r lootRow
			r.c.Item, err = scanItemRow(func(dest ...any) error {
				return rows.Scan(append([]any{&r.id, &r.min, &r.max, &r.c.Weight}, dest...)...)
			})
			if err != nil {
				return nil, err
			}
			s.db.bindSpell(&r.c.Item.Pattern)
			out = append(out, r)
		}
		return out, rows.Err()
	})
}

// npcItems is an NPC's npcitem rows as GetNPCItems gives them, for a copy.
func (s *InventoryStore) npcItems(npcID int) ([]CharInventoryEntry, error) {
	holders, err := s.db.loot.holders.get(s.db, npcHolderTables, struct{}{}, func() (map[int]bool, error) {
		rows, err := s.db.Query(`SELECT DISTINCT npcid FROM npcitem`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := map[int]bool{}
		for rows.Next() {
			var id int
			if err := rows.Scan(&id); err != nil {
				return nil, err
			}
			out[id] = true
		}
		return out, rows.Err()
	})
	if err != nil || !holders[npcID] {
		return nil, err
	}
	return s.db.loot.npcItems.get(s.db, npcItemTables, npcID, func() ([]CharInventoryEntry, error) {
		return s.readNPCItems(npcID)
	})
}

// GetNPCItems returns an NPC's merchant catalog (npcitem joined with
// itempattern) in list order — the order 0x00B7 writes it, so a 0x004A's
// list index names a row of it. The caller's own copy.
func (s *InventoryStore) GetNPCItems(npcID int) ([]CharInventoryEntry, error) {
	items, err := s.npcItems(npcID)
	return slices.Clone(items), err
}
