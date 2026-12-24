package database

import (
	"fmt"
	"time"
)

// charcoaches: the stables' ledgers, the coach towns each character has
// signed (handlers/coachledger.go; the user, 2026-10-30: "make it unlocked by
// talking to the coachman and also only coach to connecting"). Talking to a
// town's coachman signs his ledger, and a coachman's menu offers only the
// towns his coach runs to (entity/coachnetwork.go) whose ledgers the
// character has signed; a GM's offers every coach town. town is the name the
// coach menus list it by (entity/coachtowns.go: Freeport, Klik'Anon, Hazinak
// (Evil)); source talk (signed in the game), coachman-all (every ledger at
// once, at a coachman's offer: SignCoachLedgers) or gm (the GM panel's
// grant); signed when, RFC 3339 in UTC (empty for a grant that left it out).
// No row, no town: a character made before the ledgers signs them as it talks.
// asked is when the character picked the coachman's "I just need to sign your
// ledger." (RFC 3339 in UTC), which his menu then leaves out; empty: not yet.
const charCoachesSchema = `
	CREATE TABLE IF NOT EXISTS charcoaches (
		serverid INTEGER NOT NULL,
		town     TEXT NOT NULL,
		source   TEXT NOT NULL DEFAULT 'gm',
		signed   TEXT NOT NULL DEFAULT '',
		asked    TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (serverid, town)
	);`

// ensureCharCoaches makes table charcoaches (initSchema), with its asked
// column on a table from before it.
func (db *SQLiteDB) ensureCharCoaches() error {
	if _, err := db.Exec(charCoachesSchema); err != nil {
		return fmt.Errorf("charcoaches: %w", err)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('charcoaches') WHERE name = 'asked'`).Scan(&n); err != nil {
		return fmt.Errorf("charcoaches: %w", err)
	}
	if n == 0 {
		if _, err := db.Exec(`ALTER TABLE charcoaches ADD COLUMN asked TEXT NOT NULL DEFAULT ''`); err != nil {
			return fmt.Errorf("charcoaches: %w", err)
		}
	}
	return nil
}

// CoachLedgerAsked is whether the character has picked the entry to sign the
// town's ledger; one it has not signed, it has not.
func (s *SQLiteCharacterStore) CoachLedgerAsked(serverID uint32, town string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM charcoaches WHERE serverid = ? AND town = ? AND asked <> ''`, serverID, town).Scan(&n)
	return n > 0, err
}

// MarkCoachLedgerAsked keeps that the character picked the entry to sign the
// town's ledger, at; the first time stays.
func (s *SQLiteCharacterStore) MarkCoachLedgerAsked(serverID uint32, town string, at time.Time) error {
	_, err := s.db.Exec(`UPDATE charcoaches SET asked = ? WHERE serverid = ? AND town = ? AND asked = ''`,
		at.UTC().Format(time.RFC3339), serverID, town)
	return err
}

// CoachTowns is the coach towns whose ledger the character has signed.
func (s *SQLiteCharacterStore) CoachTowns(serverID uint32) (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT town FROM charcoaches WHERE serverid = ?`, serverID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var town string
		if err := rows.Scan(&town); err != nil {
			return nil, err
		}
		out[town] = true
	}
	return out, rows.Err()
}

// SignCoachLedger signs the town's ledger for the character, at; signed is
// false when it already had (the row is left as it was).
func (s *SQLiteCharacterStore) SignCoachLedger(serverID uint32, town string, at time.Time) (signed bool, err error) {
	res, err := s.db.Exec(`INSERT INTO charcoaches (serverid, town, source, signed) VALUES (?, ?, 'talk', ?)
		ON CONFLICT (serverid, town) DO NOTHING`, serverID, town, at.UTC().Format(time.RFC3339))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// CoachLedgersAll is the source of the rows a coachman's offer to sign every
// ledger at once writes (handlers/coachledger.go).
const CoachLedgersAll = "coachman-all"

// SignCoachLedgers signs, in one transaction, each of the towns' ledgers the
// character had not, at, under source; a town it had keeps its row as it
// was. It returns how many it signed.
func (s *SQLiteCharacterStore) SignCoachLedgers(serverID uint32, towns []string, source string, at time.Time) (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	stamp := at.UTC().Format(time.RFC3339)
	n := 0
	for _, town := range towns {
		res, err := tx.Exec(`INSERT INTO charcoaches (serverid, town, source, signed) VALUES (?, ?, ?, ?)
			ON CONFLICT (serverid, town) DO NOTHING`, serverID, town, source, stamp)
		if err != nil {
			return 0, err
		}
		if k, err := res.RowsAffected(); err != nil {
			return 0, err
		} else if k == 1 {
			n++
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}
