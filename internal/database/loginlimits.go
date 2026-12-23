package database

import (
	"fmt"
	"strings"
	"time"

	"github.com/eqoa/server/internal/auth"
)

// The login limit (auth.Limiter) as the GM panel sees it. The limit is each
// process's own memory, and the panel is often not the process that refuses a
// player: the login service is one of its own (-role login). So each process
// that checks logins writes down here which accounts have failed attempts
// (loginfails, its own rows alone), and takes a GM's unlocks from here
// (loginunlocks, in the order made). See network/tcp/loginwatch.go.
//
// Neither says where an attempt came from, and a name that is no account's is
// not written down: it may be a password typed in the wrong box.
const loginLimitsSchema = `
	CREATE TABLE IF NOT EXISTS loginfails (
		service    TEXT NOT NULL,
		accountid  INTEGER NOT NULL,
		fails      INTEGER NOT NULL,
		last       TEXT NOT NULL,
		until      TEXT NOT NULL DEFAULT '',
		by_address INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (service, accountid)
	);
	CREATE TABLE IF NOT EXISTS loginunlocks (
		id        INTEGER PRIMARY KEY AUTOINCREMENT,
		accountid INTEGER NOT NULL,
		at        TEXT NOT NULL,
		by        TEXT NOT NULL DEFAULT ''
	);`

func (db *SQLiteDB) ensureLoginLimits() error {
	if _, err := db.Exec(loginLimitsSchema); err != nil {
		return fmt.Errorf("loginfails: %w", err)
	}
	return nil
}

// LoginFail is an account's failed logins at one service.
type LoginFail struct {
	Service   string
	AccountID int
	Username  string
	Fails     int
	Last      time.Time
	Until     time.Time // zero: not locked
	ByAddress bool      // locked for its address's attempts, not its own
}

// SetLoginFails replaces what service has written down with tries.
func (db *SQLiteDB) SetLoginFails(service string, tries []auth.Tries) error {
	ids := map[string]int{} // the accounts by name as the limiter keeps it, read once however many names were tried
	if len(tries) > 0 {
		rows, err := db.Query(`SELECT accountid, username FROM accountinfo ORDER BY accountid DESC`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int
			var name string
			if err := rows.Scan(&id, &name); err != nil {
				return err
			}
			ids[strings.ToLower(strings.TrimSpace(name))] = id
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows.Close()
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM loginfails WHERE service = ?`, service); err != nil {
		return err
	}
	for _, t := range tries {
		id, ok := ids[t.Name]
		if !ok {
			continue
		}
		until := ""
		if !t.Until.IsZero() {
			until = t.Until.UTC().Format(time.RFC3339)
		}
		if _, err := tx.Exec(`INSERT INTO loginfails (service, accountid, fails, last, until, by_address)
			VALUES (?, ?, ?, ?, ?, ?)`,
			service, id, t.Fails, t.Last.UTC().Format(time.RFC3339), until, t.ByAddress); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// LoginFails is the accounts with failed logins still counted at now, one
// account's alone when accountID is not 0; the locked first, then the latest.
func (db *SQLiteDB) LoginFails(accountID int, now time.Time) ([]LoginFail, error) {
	rows, err := db.Query(`SELECT f.service, f.accountid, a.username, f.fails, f.last, f.until, f.by_address
		FROM loginfails f JOIN accountinfo a ON a.accountid = f.accountid
		WHERE (? = 0 OR f.accountid = ?) AND (f.last > ? OR f.until > ?)
		ORDER BY f.until > ? DESC, f.last DESC, f.accountid`, accountID, accountID,
		now.Add(-auth.FailWindow).UTC().Format(time.RFC3339), now.UTC().Format(time.RFC3339), now.UTC().Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LoginFail
	for rows.Next() {
		var f LoginFail
		var last, until string
		if err := rows.Scan(&f.Service, &f.AccountID, &f.Username, &f.Fails, &last, &until, &f.ByAddress); err != nil {
			return nil, err
		}
		f.Last, _ = time.Parse(time.RFC3339, last)
		if u, err := time.Parse(time.RFC3339, until); err == nil && u.After(now) {
			f.Until = u
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// AddLoginUnlock asks every service to forget an account's failed logins.
func (db *SQLiteDB) AddLoginUnlock(accountID int, by string, now time.Time) error {
	if _, err := db.Exec(`DELETE FROM loginunlocks WHERE at < ?`, now.Add(-24*time.Hour).UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	_, err := db.Exec(`INSERT INTO loginunlocks (accountid, at, by) VALUES (?, ?, ?)`,
		accountID, now.UTC().Format(time.RFC3339), strings.TrimSpace(by))
	return err
}

// LastLoginUnlock is the newest unlock's id: a service that starts has no
// attempts to forget, so it takes those after this.
func (db *SQLiteDB) LastLoginUnlock() (int64, error) {
	var id int64
	err := db.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM loginunlocks`).Scan(&id)
	return id, err
}

// LoginUnlocksAfter is the names unlocked since the unlock after, and the
// newest one's id.
func (db *SQLiteDB) LoginUnlocksAfter(after int64) (names []string, last int64, err error) {
	last = after
	rows, err := db.Query(`SELECT u.id, COALESCE(a.username, '') FROM loginunlocks u
		LEFT JOIN accountinfo a ON a.accountid = u.accountid WHERE u.id > ? ORDER BY u.id`, after)
	if err != nil {
		return nil, after, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&last, &name); err != nil {
			return nil, after, err
		}
		if name != "" {
			names = append(names, name)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, after, err
	}
	return names, last, nil
}
