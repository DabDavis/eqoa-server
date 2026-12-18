package database

import (
	"fmt"
	"time"
)

// wikicodes holds the player wiki's sign-in codes (world.wiki_codes,
// handlers/wikicode.go): a player's /wiki makes one, and the wiki's own program
// reads this table to sign that account in. A row is a code's SHA-256 (never
// the code), its account and when it was made and stops working, in Unix
// seconds. The wiki keeps which codes it has taken in a store of its own; this
// table is only written here. A new code takes the account's earlier ones away,
// and every write drops the codes past their time.
const wikiCodesSchema = `
	CREATE TABLE IF NOT EXISTS wikicodes (
		codehash  BLOB PRIMARY KEY,
		accountid INTEGER NOT NULL,
		made      INTEGER NOT NULL,
		expires   INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS wikicodes_account ON wikicodes (accountid);`

func (db *SQLiteDB) ensureWikiCodes() error {
	if _, err := db.Exec(wikiCodesSchema); err != nil {
		return fmt.Errorf("wikicodes: %w", err)
	}
	return nil
}

// PutWikiCode keeps a new code (its SHA-256) for an account until expires: the
// codes past their time and the account's earlier ones go in the same step.
func (db *SQLiteDB) PutWikiCode(accountID int, hash []byte, made, expires time.Time) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM wikicodes WHERE expires <= ? OR accountid = ?`, made.Unix(), accountID); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO wikicodes (codehash, accountid, made, expires) VALUES (?, ?, ?, ?)`,
		hash, accountID, made.Unix(), expires.Unix()); err != nil {
		return err
	}
	return tx.Commit()
}
