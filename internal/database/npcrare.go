package database

import "fmt"

// npcrare: a rare spawn on a placeholder (the server owner, 2026-11-13: "wehali
// myrmidon in kerran isle is a placeholder" for Lord Koreshaa). By the
// placeholder's npcs row: each time that row's creature comes back from a death
// it comes back as the rare (an NPC name: the row of that name, the lowest id,
// is what it is made from, on the placeholder's spot) chance percent of the
// time, while no other creature of the rare's name stands alive in the world;
// otherwise as its own row. The rare is never on a clock of its own: its
// original row stands out of the world (npcspawnonly by its row, "#id"), and
// the placeholder's spot comes back after it as the placeholder's respawn time
// says (entity/npcrare.go). chance above 0 and at most 100; a row outside that
// counts as none.
const npcRareSchema = `
	CREATE TABLE IF NOT EXISTS npcrare (
		npc_row INTEGER PRIMARY KEY,
		rare    TEXT NOT NULL,
		chance  REAL NOT NULL DEFAULT 10,
		note    TEXT NOT NULL DEFAULT '',
		source  TEXT NOT NULL DEFAULT 'gm'
	);`

// ensureNPCRare makes table npcrare (initSchema).
func (db *SQLiteDB) ensureNPCRare() error {
	if _, err := db.Exec(npcRareSchema); err != nil {
		return fmt.Errorf("npcrare: %w", err)
	}
	return nil
}

// NPCRare is one row of npcrare that counts.
type NPCRare struct {
	NPCRow int
	Rare   string
	Chance float64 // percent, (0, 100]
}

// NPCRares is every row of npcrare that counts (a rare named, its chance above 0
// and at most 100), by placeholder row.
func (db *SQLiteDB) NPCRares() ([]NPCRare, error) {
	rows, err := db.Query(`SELECT npc_row, rare, chance FROM npcrare
		WHERE trim(rare) <> '' AND chance > 0 AND chance <= 100 ORDER BY npc_row`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NPCRare
	for rows.Next() {
		var r NPCRare
		if err := rows.Scan(&r.NPCRow, &r.Rare, &r.Chance); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// NPCRowsByName is every NPC name's lowest npcs row, by the name's key
// (NPCClassKey: any case, trimmed, no trailing '$'), in one read of the names'
// index. Asking for each rare's name by itself looked through every row of
// npcs each time: 1.4 s of a start of the server (2026-12-29), which the
// players a restart keeps wait through.
func (db *SQLiteDB) NPCRowsByName() (map[string]int, error) {
	rows, err := db.Query(`SELECT npc_name, min(id) FROM npcs GROUP BY npc_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var name string
		var id int
		if err := rows.Scan(&name, &id); err != nil {
			return nil, err
		}
		k := NPCClassKey(name)
		if have, ok := out[k]; !ok || id < have {
			out[k] = id
		}
	}
	return out, rows.Err()
}
