package database

import (
	"database/sql"
	"fmt"
)

// spellowners: a GM-only spell's owners. A spell with rows here belongs only to
// the accounts they name; a spell with none is everyone's, as before. Another
// account's character keeps the spells row (nothing is deleted, so taking an
// owner row back undoes it), but its book never shows the spell
// (GetCharacterSpells), so it can neither see it, bar it nor cast it, and
// grant_spell refuses to give it (CanHoldSpell). An owner's new characters hold
// it as soon as a GM grants it to them.
//
// The rows are each shard's own data, like the GM-only spells they name; the
// table starts empty.
const spellOwnersSchema = `
	CREATE TABLE IF NOT EXISTS spellowners (
		spellid   INTEGER NOT NULL,
		accountid INTEGER NOT NULL,
		note      TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (spellid, accountid)
	);`

// ensureSpellOwners makes table spellowners (initSchema).
func (db *SQLiteDB) ensureSpellOwners() error {
	if _, err := db.Exec(spellOwnersSchema); err != nil {
		return fmt.Errorf("spellowners: %w", err)
	}
	return nil
}

// spellHeldSQL is true for a spells row s that its character may hold: the
// spell has no owners, or the character's account is one of them.
const spellHeldSQL = `(NOT EXISTS (SELECT 1 FROM spellowners o WHERE o.spellid = s.spellid)
	OR EXISTS (SELECT 1 FROM spellowners o JOIN characters c ON c.accountid = o.accountid
		WHERE o.spellid = s.spellid AND c.serverid = s.serverid))`

// CanHoldSpell reports whether the character may hold the spell (spellowners):
// true when the spell has no owners or the character's account is one of them.
func CanHoldSpell(db *sql.DB, serverID uint32, spellID int64) (bool, error) {
	var ok int
	err := db.QueryRow(`SELECT `+spellHeldSQL+` FROM (SELECT ? AS serverid, ? AS spellid) s`,
		serverID, spellID).Scan(&ok)
	return ok != 0, err
}
