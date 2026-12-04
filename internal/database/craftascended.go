package database

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
)

const (
	AscendedCraftSource = "ascended-crafting"
	// Separate from the raid and import ranges. Keeping the IDs below existing
	// content's high-water mark also leaves ordinary item allocation alone.
	ascendedCraftFirst = 760000
	ascendedCraftLast  = 779999
)

const ascendedCraftRecipeSchema = `CREATE TABLE IF NOT EXISTS craftascended (
	base   INTEGER PRIMARY KEY,
	recipe INTEGER NOT NULL UNIQUE,
	active INTEGER NOT NULL DEFAULT 1
)`

type craftProduct struct {
	name           string
	ascended       int
	source         string
	usesItemEffect bool
}

type ascendedRecipeRow struct {
	id     int
	active bool
}

// EnableAscendedCrafting installs the shard's Ascended recipes at startup. The
// game keeps generated recipe IDs across starts so scribed books keep working.
func (db *SQLiteDB) EnableAscendedCrafting(now time.Time) (int, error) {
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	n, err := syncAscendedCrafting(tx, now)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	db.ascendedCrafting.Store(true)
	InvalidateCraftRecipes()
	return n, nil
}

func syncAscendedCrafting(tx *sql.Tx, now time.Time) (int, error) {
	if _, err := tx.Exec(ascendedCraftRecipeSchema); err != nil {
		return 0, err
	}
	if err := ascendedLookMigrate(tx); err != nil {
		return 0, err
	}
	recipes, _, err := readCraftRecipes(tx, `WHERE r.source <> ?`, AscendedCraftSource)
	if err != nil {
		return 0, err
	}
	gems, err := droppedCraftGems(tx)
	if err != nil {
		return 0, err
	}
	products, err := craftGear(tx)
	if err != nil {
		return 0, err
	}
	stored, err := storedAscendedRecipes(tx)
	if err != nil {
		return 0, err
	}

	keys := make(map[string]int, len(recipes))
	for _, r := range recipes {
		keys[CombineKey(r.Units())] = r.ID
	}
	cols, err := tableColumns(tx, "itempattern")
	if err != nil {
		return 0, err
	}
	set, from := ascendedColumnsFor(cols, false, true)
	copyItem, err := tx.Prepare(`INSERT INTO itempattern (patternid, ` + set + `) SELECT ?, ` + from + ` FROM itempattern WHERE patternid = ?`)
	if err != nil {
		return 0, err
	}
	defer copyItem.Close()
	saveRecipe, err := tx.Prepare(saveAscendedRecipeSQL)
	if err != nil {
		return 0, err
	}
	defer saveRecipe.Close()

	var highestItem, highestRecipe int
	if err := tx.QueryRow(`SELECT COALESCE(MAX(patternid), ?) FROM itempattern WHERE patternid BETWEEN ? AND ?`,
		ascendedCraftFirst-1, ascendedCraftFirst, ascendedCraftLast).Scan(&highestItem); err != nil {
		return 0, err
	}
	if err := tx.QueryRow(`SELECT MAX(COALESCE((SELECT MAX(id) FROM craftrecipes), 0),
		COALESCE((SELECT MAX(recipe) FROM craftascended), 0))`).Scan(&highestRecipe); err != nil {
		return 0, err
	}
	count := 0
	for _, base := range recipes {
		gear, ok := products[base.Product]
		if !ok {
			continue
		}
		r, eligible, err := ascendedRecipe(base, gems)
		if err != nil {
			return 0, err
		}
		if !eligible {
			continue
		}
		key := CombineKey(r.Units())
		if other, ok := keys[key]; ok {
			return 0, fmt.Errorf("Ascended recipe from %d has the same ingredients as recipe from %d", base.ID, other)
		}
		keys[key] = base.ID
		if gear.ascended != 0 && gear.source != AscendedCraftSource {
			return 0, fmt.Errorf("item %d already has a raid Ascended copy", base.Product)
		}
		if units(AscendedName(gear.name)) > MaxItemNameChars {
			return 0, fmt.Errorf("item %d: %w", base.Product, ErrAscendedNameTooLong)
		}
		if gear.ascended == 0 {
			highestItem++
			if highestItem > ascendedCraftLast {
				return 0, fmt.Errorf("no item ID left for Ascended crafting (%d-%d)", ascendedCraftFirst, ascendedCraftLast)
			}
			gear.ascended = highestItem
			if _, err := copyItem.Exec(gear.ascended, base.Product); err != nil {
				return 0, fmt.Errorf("copying item %d: %w", base.Product, err)
			}
			if gear.usesItemEffect {
				if err := copyItemEffects(tx, base.Product, gear.ascended, craftedAscendedLine); err != nil {
					return 0, err
				}
			}
			if _, err := tx.Exec(`INSERT INTO itemascended (patternid, base, made, source, basemodel, baseicon)
				SELECT ?, patternid, ?, ?, CAST(model AS INTEGER), CAST(itemicon AS INTEGER) FROM itempattern WHERE patternid = ?`,
				gear.ascended, now.UTC().Format(time.RFC3339), AscendedCraftSource, base.Product); err != nil {
				return 0, err
			}
			gear.source = AscendedCraftSource
			products[base.Product] = gear
		}

		entry, exists := stored[base.ID]
		if !exists {
			highestRecipe++
			entry.id = highestRecipe
		}
		ingredients, err := json.Marshal(r.Ingredients)
		if err != nil {
			return 0, err
		}
		if _, err := saveRecipe.Exec(entry.id, r.Skill, r.Comp, r.Level, r.Rarity, r.Name, gear.ascended,
			r.Yield, string(ingredients), r.Difficulty, r.XP, r.Discover, r.Scroll, r.Description, AscendedCraftSource); err != nil {
			return 0, fmt.Errorf("saving Ascended recipe for %d: %w", base.ID, err)
		}
		if !exists || !entry.active {
			if _, err := tx.Exec(`INSERT INTO craftascended (base, recipe) VALUES (?, ?) ON CONFLICT(base) DO UPDATE SET active = 1`,
				base.ID, entry.id); err != nil {
				return 0, err
			}
		}
		delete(stored, base.ID)
		count++
	}
	for base, entry := range stored {
		if entry.active {
			// Keep its recipe ID reserved for books if the base returns later.
			if _, err := tx.Exec(`UPDATE craftascended SET active = 0 WHERE base = ?`, base); err != nil {
				return 0, err
			}
		}
	}
	return count, nil
}

const saveAscendedRecipeSQL = `INSERT INTO craftrecipes
	(id, skill, comp, level, rarity, name, product, yield, ingredients, difficulty, xp, discover, scroll, description, source)
	VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(id) DO UPDATE SET (skill, comp, level, rarity, name, product, yield, ingredients, difficulty, xp, discover, scroll, description, source) =
		(excluded.skill, excluded.comp, excluded.level, excluded.rarity, excluded.name, excluded.product, excluded.yield, excluded.ingredients,
		 excluded.difficulty, excluded.xp, excluded.discover, excluded.scroll, excluded.description, excluded.source)
	WHERE (skill, comp, level, rarity, name, product, yield, ingredients, difficulty, xp, discover, scroll, description, source) IS NOT
		(excluded.skill, excluded.comp, excluded.level, excluded.rarity, excluded.name, excluded.product, excluded.yield, excluded.ingredients,
		 excluded.difficulty, excluded.xp, excluded.discover, excluded.scroll, excluded.description, excluded.source)`

func ascendedRecipe(base CraftRecipe, gems map[int]bool) (CraftRecipe, bool, error) {
	r := base
	r.Ingredients = append([]CraftIngredient(nil), base.Ingredients...)
	var eligible bool
	var total int
	for i, in := range r.Ingredients {
		if gems[in.Item] {
			eligible = true
			if in.Count > math.MaxInt/2 {
				return r, false, fmt.Errorf("doubled ingredient count exceeds the limit in recipe %d", base.ID)
			}
			r.Ingredients[i].Count *= 2
		}
		total += min(r.Ingredients[i].Count, CraftExperimentMax+1)
	}
	if !eligible {
		return r, false, nil
	}
	if r.Discover && total > CraftExperimentMax && r.Scroll == 0 {
		return r, false, fmt.Errorf("Ascended recipe from %d needs more than %d ingredients in Experiment", base.ID, CraftExperimentMax)
	}
	r.Name = AscendedName(base.Name)
	if problems := craftShownProblems(r); len(problems) > 0 {
		return r, false, fmt.Errorf("Ascended recipe from %d: %s", base.ID, strings.Join(problems, ", "))
	}
	return r, true, nil
}

// Gemmed trades include the dropped modifiers used by weapon, armor and
// tailoring recipes, even when the original item's name calls it an alloy.
func droppedCraftGems(tx *sql.Tx) (map[int]bool, error) {
	rows, err := tx.Query(`SELECT patternid FROM lootpool WHERE weight > 0 AND
		(category IN ('gems', 'modifiers') OR category GLOB 'top gems *' OR category GLOB 'top modifiers *')
		UNION SELECT patternid FROM loottables WHERE weight > 0 AND tablename IN ('craft gems', 'craft modifiers')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := map[int]bool{}
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		items[id] = true
	}
	return items, rows.Err()
}

func craftGear(tx *sql.Tx) (map[int]craftProduct, error) {
	rows, err := tx.Query(`SELECT p.patternid, p.itemname, p.equipslot, COALESCE(p.maxstack, 0), COALESCE(p.attacktype, 0),
		COALESCE(a.patternid, 0), COALESCE(a.source, ''), EXISTS (SELECT 1 FROM itemeffect e WHERE e.patternid = p.patternid)
		FROM itempattern p LEFT JOIN itemascended a ON a.base = p.patternid
		WHERE p.patternid IN (SELECT product FROM craftrecipes WHERE source <> ?)
		AND NOT EXISTS (SELECT 1 FROM itemascended x WHERE x.patternid = p.patternid)
		AND NOT EXISTS (SELECT 1 FROM itemimported x WHERE x.patternid = p.patternid)`, AscendedCraftSource)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := map[int]craftProduct{}
	for rows.Next() {
		var p craftProduct
		var id, slot, stack, attack int
		if err := rows.Scan(&id, &p.name, &slot, &stack, &attack, &p.ascended, &p.source, &p.usesItemEffect); err != nil {
			return nil, err
		}
		if IsAscendableGear(slot, stack, attack, p.name) {
			items[id] = p
		}
	}
	return items, rows.Err()
}

func storedAscendedRecipes(tx *sql.Tx) (map[int]ascendedRecipeRow, error) {
	rows, err := tx.Query(`SELECT a.base, a.recipe, a.active, r.source FROM craftascended a LEFT JOIN craftrecipes r ON r.id = a.recipe`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := map[int]ascendedRecipeRow{}
	for rows.Next() {
		var base int
		var r ascendedRecipeRow
		var source sql.NullString
		if err := rows.Scan(&base, &r.id, &r.active, &source); err != nil {
			return nil, err
		}
		if source.Valid && source.String != AscendedCraftSource {
			return nil, fmt.Errorf("Ascended recipe ID %d is in use by a regular recipe", r.id)
		}
		entries[base] = r
	}
	return entries, rows.Err()
}
