package database

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// account_settings are the sets of a client's own options an account keeps on
// the server, by name (handlers/accountsettings.go; jibrish, 2026-12-07: "would
// it be possible to give players the option to import UI settings between
// clients / characters?"). A set is the client's bytes as they came: the server
// never reads inside one. An account keeps AccountSettingsSets of at most
// AccountSettingsMost bytes each, 48 KB at most; they go with the account (the
// trigger). Each shard keeps its own, in its own database.
const accountSettingsSchema = `
	CREATE TABLE IF NOT EXISTS account_settings (
		accountid INTEGER NOT NULL,
		name TEXT NOT NULL,
		data BLOB NOT NULL,
		saved_at INTEGER NOT NULL,
		PRIMARY KEY (accountid, name)
	);
	CREATE TRIGGER IF NOT EXISTS remove_account_settings AFTER DELETE ON accountinfo
	BEGIN
		DELETE FROM account_settings WHERE accountid = OLD.accountid;
	END;`

// The most an account keeps: AccountSettingsSets sets of at most
// AccountSettingsMost bytes each (the offer says both).
const (
	AccountSettingsMost = 12000
	AccountSettingsSets = 4
)

// ErrAccountSettingsFull refuses a save under a new name from an account that
// keeps AccountSettingsSets already.
var ErrAccountSettingsFull = errors.New("the account keeps the most settings sets")

// ErrAccountSettingsSize refuses a set that is empty or past AccountSettingsMost.
var ErrAccountSettingsSize = errors.New("a settings set is empty or too big")

// ensureAccountSettings makes account_settings and its trigger (initSchema,
// after accountinfo).
func (db *SQLiteDB) ensureAccountSettings() error {
	if _, err := db.Exec(accountSettingsSchema); err != nil {
		return fmt.Errorf("account_settings: %w", err)
	}
	return nil
}

// AccountSetting is one set an account keeps, without its bytes.
type AccountSetting struct {
	Name    string
	Size    int
	SavedAt int64 // Unix seconds, UTC
}

// AccountSettings lists the sets account keeps, the newest first.
func (db *SQLiteDB) AccountSettings(account int) ([]AccountSetting, error) {
	rows, err := db.Query(`SELECT name, length(data), saved_at FROM account_settings
		WHERE accountid = ? ORDER BY saved_at DESC, name`, account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AccountSetting
	for rows.Next() {
		var s AccountSetting
		if err := rows.Scan(&s.Name, &s.Size, &s.SavedAt); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// AccountSettingData is the set account keeps under name, false with none.
func (db *SQLiteDB) AccountSettingData(account int, name string) ([]byte, bool, error) {
	var data []byte
	err := db.QueryRow(`SELECT data FROM account_settings WHERE accountid = ? AND name = ?`, account, name).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

// SaveAccountSetting keeps data as account's set under name, saved at now: a
// set already kept under name is overwritten, a new name refused
// (ErrAccountSettingsFull) when the account keeps AccountSettingsSets already.
// The count and the write are one statement, so two saves at once cannot both
// pass the count.
func (db *SQLiteDB) SaveAccountSetting(account int, name string, data []byte, now time.Time) error {
	if len(data) == 0 || len(data) > AccountSettingsMost {
		return ErrAccountSettingsSize
	}
	res, err := db.Exec(`INSERT INTO account_settings (accountid, name, data, saved_at)
		SELECT ?, ?, ?, ?
		WHERE EXISTS (SELECT 1 FROM account_settings WHERE accountid = ? AND name = ?)
			OR (SELECT COUNT(*) FROM account_settings WHERE accountid = ?) < ?
		ON CONFLICT (accountid, name) DO UPDATE SET data = excluded.data, saved_at = excluded.saved_at`,
		account, name, data, now.Unix(), account, name, account, AccountSettingsSets)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrAccountSettingsFull
	}
	return nil
}

// DeleteAccountSetting forgets account's set under name: false when none was
// kept.
func (db *SQLiteDB) DeleteAccountSetting(account int, name string) (bool, error) {
	res, err := db.Exec(`DELETE FROM account_settings WHERE accountid = ? AND name = ?`, account, name)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
