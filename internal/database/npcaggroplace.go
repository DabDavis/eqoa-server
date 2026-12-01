package database

import "fmt"

// npcaggroplace: a GM's word on the creatures of one name that spawned in one
// place, over npcaggro's word on the name (entity/aggro.go's aggroRuleLocked).
// aggressive 1: those that spawned within radius of (x, z) in world attack a
// player on sight; 0: never; -1: no word, the name's row (or none) decides, and
// the place row is no aggro rule at all. see_invis 1: they see invisible
// players; 0: they don't; -1 (the default): no word, the name's npcaggro row
// decides. Each setting is decided apart: the smallest place holding a creature
// that has a word on that setting decides it. The rest of the name's row (its
// radius, leash, holds, greens) still holds for them. By NAME as npcclass keys
// it (any case, trimmed, no trailing $).
//
// Heirloom petition 3508 (Sivi, 2026-11-28; the owner approved it as asked):
// "werewolfs in unkempt sw are not hostile". jib's video audit made the name
// werewolf peaceful everywhere (npcaggro, source video-audit: a white face on
// film); the Unkempt Woods' werewolves attack on sight, and his rule stays
// everywhere else.
const npcAggroPlaceSchema = `
	CREATE TABLE IF NOT EXISTS npcaggroplace (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		npc_name   TEXT NOT NULL,
		world      INTEGER NOT NULL DEFAULT 0,
		x          REAL NOT NULL DEFAULT 0,
		z          REAL NOT NULL DEFAULT 0,
		radius     REAL NOT NULL DEFAULT 0,
		aggressive INTEGER NOT NULL DEFAULT 1,
		see_invis  INTEGER NOT NULL DEFAULT -1,
		note       TEXT NOT NULL DEFAULT '',
		source     TEXT NOT NULL DEFAULT 'gm',
		UNIQUE (npc_name, world, x, z, radius)
	);`

// ensureNPCAggroPlace makes table npcaggroplace (initSchema), and gives a
// table made before see_invis by place its column: -1 on every old row, so they
// work as before. Running it again changes nothing.
func (db *SQLiteDB) ensureNPCAggroPlace() error {
	if _, err := db.Exec(npcAggroPlaceSchema); err != nil {
		return fmt.Errorf("npcaggroplace: %w", err)
	}
	has, err := hasColumn(db.DB, "npcaggroplace", "see_invis")
	if err != nil {
		return fmt.Errorf("npcaggroplace: %w", err)
	}
	if !has {
		if _, err := db.Exec(`ALTER TABLE npcaggroplace ADD COLUMN see_invis INTEGER NOT NULL DEFAULT -1`); err != nil {
			return fmt.Errorf("npcaggroplace: see_invis: %w", err)
		}
	}
	return nil
}

// NPCAggroPlace is one row of npcaggroplace. The zero values are "no word" on
// see_invis and a word on aggressive (as the column's default, 1, has).
type NPCAggroPlace struct {
	Name         string
	World        int
	X, Z, Radius float64
	// Aggressive is the row's aggressive 1 (true) or 0 (false); AggroNoWord its
	// -1, no word on attacking on sight (Aggressive is then false and unused)
	Aggressive  bool
	AggroNoWord bool
	// SeeInvisWord: the row's see_invis is 0 or 1 (SeeInvis), not -1
	SeeInvisWord bool
	SeeInvis     bool
}

// NPCAggroPlaces is every row of npcaggroplace with a radius above 0 (a row of
// none holds nothing).
func (db *SQLiteDB) NPCAggroPlaces() ([]NPCAggroPlace, error) {
	rows, err := db.Query(`SELECT npc_name, world, x, z, radius, aggressive, see_invis FROM npcaggroplace WHERE radius > 0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NPCAggroPlace
	for rows.Next() {
		var r NPCAggroPlace
		var aggressive, seeInvis int
		if err := rows.Scan(&r.Name, &r.World, &r.X, &r.Z, &r.Radius, &aggressive, &seeInvis); err != nil {
			return nil, err
		}
		r.Aggressive = aggressive > 0
		r.AggroNoWord = aggressive < 0
		r.SeeInvisWord = seeInvis >= 0
		r.SeeInvis = seeInvis > 0
		out = append(out, r)
	}
	return out, rows.Err()
}
