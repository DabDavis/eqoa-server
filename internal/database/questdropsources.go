package database

import (
	"database/sql"
	"errors"
	"strings"
)

// DropSources is, for each item (patternid) asked, the names of the creatures
// whose loot tables drop it: npcloot's tables joined to loottables, and a
// lootpool row that names a creature; a table of one spawn's ("#id") under that
// spawn's name. Read for the quest marks (a give step's
// item the player has to farm; petition 3221). A database lacking a table
// gives nothing from it.
func (s *QuestStore) DropSources(items map[int]bool) (map[int][]string, map[int]map[string][]DropLevels, error) {
	out := map[int][]string{}
	levels := map[int]map[string][]DropLevels{}
	seen := map[int]map[string]bool{}
	for _, q := range []string{
		`SELECT t.patternid, COALESCE(one.npc_name, n.npc_name) AS name, t.minlevel, t.maxlevel, COALESCE(one.id, 0) FROM loottables t
			JOIN npcloot n ON n.tablename = t.tablename
			LEFT JOIN npcs one ON n.npc_name LIKE '#%' AND one.id = CAST(SUBSTR(n.npc_name, 2) AS INTEGER) ORDER BY name`,
		`SELECT patternid, npc_name, minlevel, maxlevel, 0 FROM lootpool WHERE npc_name IS NOT NULL AND npc_name <> '' ORDER BY npc_name`,
	} {
		rows, err := s.db.Query(q)
		if err != nil {
			if strings.Contains(err.Error(), "no such table") {
				continue
			}
			return nil, nil, err
		}
		for rows.Next() {
			var id int
			var name string
			var lv DropLevels
			if err := rows.Scan(&id, &name, &lv.Min, &lv.Max, &lv.NPC); err != nil {
				rows.Close()
				return nil, nil, err
			}
			if !items[id] {
				continue
			}
			k := strings.ToLower(strings.TrimSpace(name))
			if k == "" {
				continue
			}
			if seen[id] == nil {
				seen[id] = map[string]bool{}
				levels[id] = map[string][]DropLevels{}
			}
			levels[id][k] = append(levels[id][k], lv)
			if !seen[id][k] {
				seen[id][k] = true
				out[id] = append(out[id], strings.TrimSpace(name))
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, nil, err
		}
	}
	return out, levels, nil
}

// DropLevels is the creature levels a loot row drops its item for, and the one
// spawn it is for (an npcloot name of "#id": that npcs row alone), 0 for every
// creature of the name.
type DropLevels struct{ Min, Max, NPC int }

// Leaves is whether a creature of a name leaves an item on its body: a loot table
// of its name's, or of one of its rows' (npcloot's "#n"), holds it, or a lootpool
// row that names the creature. Read for the quests' links to their encounters
// (handlers/questencounter.go). A database lacking a table gives nothing from it.
func (s *QuestStore) Leaves(creature string, item int) (bool, error) {
	for _, q := range []string{
		`SELECT 1 FROM loottables t JOIN npcloot n ON n.tablename = t.tablename WHERE t.patternid = ?1
			AND (LOWER(TRIM(n.npc_name)) = LOWER(TRIM(?2))
				OR n.npc_name IN (SELECT '#' || id FROM npcs WHERE LOWER(TRIM(npc_name)) = LOWER(TRIM(?2)))) LIMIT 1`,
		`SELECT 1 FROM lootpool WHERE patternid = ?1 AND LOWER(TRIM(npc_name)) = LOWER(TRIM(?2)) LIMIT 1`,
	} {
		var one int
		switch err := s.db.QueryRow(q, item, creature).Scan(&one); {
		case err == nil:
			return true, nil
		case errors.Is(err, sql.ErrNoRows) || strings.Contains(err.Error(), "no such table"):
		default:
			return false, err
		}
	}
	return false, nil
}
