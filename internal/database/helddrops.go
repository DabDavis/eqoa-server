package database

import (
	"fmt"
	"strings"
	"time"
)

// What a creature holds is a look and nothing more (jibrish, 2026-12-07: "The
// graphic should never determine what loot a mob has ... This should in NO WAY
// generate extra loot, or higher drop chances"). From 2026-11-17 a corpse
// dropped the catalog's record of each weapon and shield look its creature
// held, a rare one 1 in 500 (the owner: "if a mob is holding a weapon/shield
// they will drop it as loot"), and table npcheld named the very record a name
// dropped of a hand (Vallon Zek's Sapphyra's Sword: "put sword in hand if he
// will drop it"). Both are gone: a monster now shows the weapons and shield its
// spawn's loot rolled (entity/spawnlook.go), and npcheld's rows are moved into
// ordinary loot rows at the start (MoveNPCHeldToLoot), each at the chance its
// creature carried that hand, so they drop as often as they did.

// The itempattern equip slots of what a hand or the arm holds.
const (
	ItemSlotEitherHand = 12 // a one-handed weapon either hand may hold
	ItemSlotShield     = 13
	ItemSlotPrimary    = 14 // a one-handed weapon of the primary hand
	ItemSlotTwoHand    = 15
	ItemSlotRanged     = 16 // a bow, a crossbow, a thrown weapon
	ItemSlotHeld       = 18 // a held item: a wand, a totem, a book
)

// npcheld: the record a creature of a name dropped of what it held in one hand (hand 0 the primary,
// 1 the secondary, 2 the shield), npc_name as npcclass keys a name. Read only to be moved: a row
// found at the start becomes loot rows (MoveNPCHeldToLoot) and goes to npcheld_moved.
const npcHeldSchema = `
	CREATE TABLE IF NOT EXISTS npcheld (
		npc_name  TEXT NOT NULL,
		hand      INTEGER NOT NULL,
		patternid INTEGER NOT NULL,
		note      TEXT NOT NULL DEFAULT '',
		source    TEXT NOT NULL DEFAULT 'gm',
		PRIMARY KEY (npc_name, hand)
	);
	CREATE TABLE IF NOT EXISTS npcheld_moved (
		npc_name  TEXT NOT NULL,
		hand      INTEGER NOT NULL,
		patternid INTEGER NOT NULL,
		note      TEXT NOT NULL DEFAULT '',
		source    TEXT NOT NULL DEFAULT 'gm',
		moved     TEXT NOT NULL,
		bound     TEXT NOT NULL DEFAULT ''
	);`

// The hands of npcheld.hand.
const (
	NPCHeldPrimary   = 0
	NPCHeldSecondary = 1
	NPCHeldShield    = 2
)

// heldBarredSchema: a boss's or a raid's own loot no creature dropped as what it held (2026-11-19,
// tools/held_barred_20261119.py). Nothing reads it since no corpse drops a look; kept for its tool.
const heldBarredSchema = `
	CREATE TABLE IF NOT EXISTS heldbarred (
		patternid INTEGER PRIMARY KEY,
		note      TEXT NOT NULL DEFAULT '',
		source    TEXT NOT NULL DEFAULT 'gm'
	);`

// ensureNPCHeld makes tables npcheld, npcheld_moved and heldbarred (initSchema).
func (db *SQLiteDB) ensureNPCHeld() error {
	if _, err := db.Exec(npcHeldSchema); err != nil {
		return fmt.Errorf("npcheld: %w", err)
	}
	if _, err := db.Exec(heldBarredSchema); err != nil {
		return fmt.Errorf("heldbarred: %w", err)
	}
	return nil
}

// NPCHeldRow is a row of table npcheld.
type NPCHeldRow struct {
	Name         string // as npcclass keys it
	Hand         int
	Pattern      int
	Note, Source string
}

// NPCHeldRows is table npcheld (none: nothing to move).
func (s *InventoryStore) NPCHeldRows() ([]NPCHeldRow, error) {
	rows, err := s.db.Query(`SELECT npc_name, hand, patternid, note, source FROM npcheld ORDER BY npc_name, hand`)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return nil, nil
		}
		return nil, fmt.Errorf("npcheld: %w", err)
	}
	defer rows.Close()
	var out []NPCHeldRow
	for rows.Next() {
		var r NPCHeldRow
		if err := rows.Scan(&r.Name, &r.Hand, &r.Pattern, &r.Note, &r.Source); err != nil {
			return nil, fmt.Errorf("npcheld: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// HeldLootBind is an npcheld row's drop as a loot row: npcloot binds Key (a
// name's NPCClassKey, or a row's "#<id>") to the hand's table at Chance
// (percent) a kill.
type HeldLootBind struct {
	Key    string
	Chance float64
}

// HeldLootSource is the source column of the loot rows an npcheld row became
// (tools and the panel tell them by it; deleting them, and putting npcheld_moved's
// rows back, undoes the move).
const HeldLootSource = "npcheld"

// heldLootMinLevel and heldLootMaxLevel are the creature levels an npcheld row's table gives its item
// at: any.
const (
	heldLootMinLevel = 0
	heldLootMaxLevel = 1000
)

// HeldLootTable is the loottables name an npcheld row's item drops from: one a
// record and hand.
func HeldLootTable(pattern, hand int) string {
	word := "primary"
	switch hand {
	case NPCHeldSecondary:
		word = "secondary"
	case NPCHeldShield:
		word = "shield"
	}
	return fmt.Sprintf("npcheld %d %s", pattern, word)
}

// HeldMoved is what MoveNPCHeldToLoot did.
type HeldMoved struct {
	Rows, Tables, Binds int // npcheld rows moved, loottables rows and npcloot rows written
}

// MoveNPCHeldToLoot makes each npcheld row ordinary loot, in one transaction:
// its record in its hand's table (HeldLootTable, one weight, every level), each
// of binds[i] (the row's) an npcloot row of that table at its chance, one roll,
// source HeldLootSource; then the row goes from npcheld to npcheld_moved, with
// what it was bound to. A row with no binds (its creatures hold nothing in that
// hand, so it never dropped) is moved all the same. A loot row there already is
// left as it is.
func (s *InventoryStore) MoveNPCHeldToLoot(rows []NPCHeldRow, binds [][]HeldLootBind, now time.Time) (HeldMoved, error) {
	var m HeldMoved
	if len(rows) == 0 {
		return m, nil
	}
	if len(binds) != len(rows) {
		return m, fmt.Errorf("npcheld: %d rows, %d binds", len(rows), len(binds))
	}
	tx, err := s.db.Begin()
	if err != nil {
		return m, fmt.Errorf("npcheld: %w", err)
	}
	defer tx.Rollback()
	at := now.UTC().Format(time.RFC3339)
	for i, r := range rows {
		table := HeldLootTable(r.Pattern, r.Hand)
		var bound []string
		if len(binds[i]) > 0 {
			res, err := tx.Exec(`INSERT INTO loottables (tablename, patternid, weight, minlevel, maxlevel, source)
				SELECT ?, ?, 1, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM loottables WHERE tablename = ? AND patternid = ?)`,
				table, r.Pattern, heldLootMinLevel, heldLootMaxLevel, HeldLootSource, table, r.Pattern)
			if err != nil {
				return HeldMoved{}, fmt.Errorf("npcheld %q %d: loottables: %w", r.Name, r.Hand, err)
			}
			if n, _ := res.RowsAffected(); n > 0 {
				m.Tables++
			}
		}
		for _, b := range binds[i] {
			note := fmt.Sprintf("npcheld: %s hand %d, carried %g%%", r.Name, r.Hand, b.Chance)
			res, err := tx.Exec(`INSERT INTO npcloot (npc_name, tablename, chance, rolls, note, source) VALUES (?, ?, ?, 1, ?, ?)
				ON CONFLICT(npc_name, tablename) DO NOTHING`, b.Key, table, b.Chance, note, HeldLootSource)
			if err != nil {
				return HeldMoved{}, fmt.Errorf("npcheld %q %d: npcloot %q: %w", r.Name, r.Hand, b.Key, err)
			}
			if n, _ := res.RowsAffected(); n > 0 {
				m.Binds++
			}
			bound = append(bound, fmt.Sprintf("%s %g", b.Key, b.Chance))
		}
		if _, err := tx.Exec(`INSERT INTO npcheld_moved (npc_name, hand, patternid, note, source, moved, bound) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			r.Name, r.Hand, r.Pattern, r.Note, r.Source, at, strings.Join(bound, "; ")); err != nil {
			return HeldMoved{}, fmt.Errorf("npcheld %q %d: npcheld_moved: %w", r.Name, r.Hand, err)
		}
		if _, err := tx.Exec(`DELETE FROM npcheld WHERE npc_name = ? AND hand = ?`, r.Name, r.Hand); err != nil {
			return HeldMoved{}, fmt.Errorf("npcheld %q %d: %w", r.Name, r.Hand, err)
		}
		m.Rows++
	}
	if err := tx.Commit(); err != nil {
		return HeldMoved{}, fmt.Errorf("npcheld: %w", err)
	}
	return m, nil
}

// OwnLootProfiles is the names (lootcreature's, NPCClassKey) of a loot profile
// of their own: every profile but the default's (xp) and trash.
func (s *InventoryStore) OwnLootProfiles() (map[string]bool, error) {
	out := map[string]bool{}
	rows, err := s.db.Query(`SELECT npc_name FROM lootcreature WHERE profile NOT IN ('', ?, 'trash')`, DefaultLootProfile)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return out, nil
		}
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out[NPCClassKey(n)] = true
	}
	return out, rows.Err()
}
