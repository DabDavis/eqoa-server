package database

import (
	"database/sql"
	"errors"
	"fmt"
)

// account_terms_renewals are the agreements asked for once more. A GM who sets
// a temporary password knows it, so an account that had accepted accepts again
// once its owner has set a password of their own: a row waits (accepted_at
// "") from the temporary password until that acceptance, and then stays as its
// record. The receipts themselves are never changed. The trigger covers every
// way a password is made temporary; one row waits at a time.
const playerTermsRenewalsSchema = `
	CREATE TABLE IF NOT EXISTS account_terms_renewals (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		accountid INTEGER NOT NULL REFERENCES accountinfo(accountid) ON DELETE CASCADE,
		required_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
		version TEXT NOT NULL DEFAULT '',
		accepted_at TEXT NOT NULL DEFAULT ''
	);
	CREATE UNIQUE INDEX IF NOT EXISTS account_terms_renewals_waiting
		ON account_terms_renewals(accountid) WHERE accepted_at = '';
	CREATE TRIGGER IF NOT EXISTS require_account_terms_renewal AFTER UPDATE OF pwtemp ON accountinfo
	WHEN NEW.pwtemp = 1 AND EXISTS(SELECT 1 FROM account_terms_acceptances WHERE accountid = NEW.accountid)
	BEGIN
		INSERT OR IGNORE INTO account_terms_renewals(accountid) VALUES (NEW.accountid);
	END;
	CREATE TRIGGER IF NOT EXISTS remove_account_terms_renewals AFTER DELETE ON accountinfo
	BEGIN
		DELETE FROM account_terms_renewals WHERE accountid = OLD.accountid;
	END;`

// ensurePlayerTermsRenewals makes account_terms_renewals and its triggers
// (initSchema, after ensurePwResets: they read accountinfo.pwtemp).
func (db *SQLiteDB) ensurePlayerTermsRenewals() error {
	if _, err := db.Exec(playerTermsRenewalsSchema); err != nil {
		return fmt.Errorf("account_terms_renewals: %w", err)
	}
	return nil
}

// CreateWithPlayerTerms records the affirmative signup and the new account together.
func (s *SQLiteAccountStore) CreateWithPlayerTerms(username, hash, version string) (*AccountRecord, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	account, err := insertAccount(tx, username, hash)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`INSERT INTO account_terms_acceptances(accountid, version) VALUES (?, ?)`, account.ID, version); err != nil {
		return nil, err
	}
	return account, tx.Commit()
}

// AcceptPlayerTerms rechecks the credential at the write. A repeat acceptance
// keeps the first UTC timestamp, and a new version has its own receipt. A
// renewal that waits is answered with it, in its own row.
func (db *SQLiteDB) AcceptPlayerTerms(account *AccountRecord, version string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec(`INSERT INTO account_terms_acceptances(accountid, version)
		SELECT accountid, ? FROM accountinfo WHERE accountid = ? AND CAST(pwhash AS TEXT) = ?
		AND COALESCE(acctstatus, 0) >= 0 AND COALESCE(pwtemp, 0) = 0
		ON CONFLICT(accountid, version) DO UPDATE SET version = excluded.version`, version, account.ID, account.PasswordHash)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("account credentials or status changed")
	}
	if _, err := tx.Exec(`UPDATE account_terms_renewals SET version = ?, accepted_at = CURRENT_TIMESTAMP
		WHERE accountid = ? AND accepted_at = ''`, version, account.ID); err != nil {
		return err
	}
	return tx.Commit()
}

func hasPlayerTerms(db *sql.DB, id int, version string) (bool, error) {
	var allowed bool
	err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM account_terms_acceptances
		JOIN accountinfo USING(accountid) WHERE accountid = ? AND version = ?
		AND COALESCE(acctstatus, 0) >= 0 AND COALESCE(pwtemp, 0) = 0
		AND NOT EXISTS(SELECT 1 FROM account_terms_renewals AS renewal
			WHERE renewal.accountid = accountinfo.accountid AND renewal.accepted_at = ''))`, id, version).Scan(&allowed)
	return allowed, err
}

func (db *SQLiteDB) HasPlayerTerms(id int, version string) (bool, error) {
	return hasPlayerTerms(db.DB, id, version)
}

// A shard with mirrored accounts asks the account authority, including after
// restore. A stale local database must never admit an unaccepted account.
func (m *AccountMirror) HasPlayerTerms(id int, version string) (bool, error) {
	db, err := m.open()
	if err != nil {
		return false, err
	}
	defer db.Close()
	return hasPlayerTerms(db, id, version)
}
