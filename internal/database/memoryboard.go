package database

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// memoryboard.go — the Board of Memories' rows (handlers/memoryboard.go): who the players were on a server before
// this one, so that an old friend can find and write to them without knowing who they are here.
//
// memoryboard: a row a character an account says it was. main is 0, or the id of the account's own row it is an alt
// of. shown is the character of this server named beside the row (a main's, its alts' with it), 0 for none: hidden,
// as every row begins. Several accounts may claim one character, each with a row of its own. An id is never used
// twice (AUTOINCREMENT): a client writes to a row by its id, and a removed one must not become another player's.
// shownname is the name the character had as its player showed it. It is shown only while the account has a character
// of that id and that name, so a wipe that starts the characters' ids again, or a rename, hides it: never another
// character its player did not choose. The rows themselves are the accounts' and may outlive a wipe.
//
// Two servers show one board (handlers/memoryshare.go), kept in the database of the one that owns the accounts.
// shownon is the server the shown character is of (a shardchat.Realm), "" this database's: another's is checked
// there, never against the characters here.
//
// Nothing but a character its player chose to show ties a row to who the player is now: accountid never leaves the
// server.
const memoryBoardSchema = `
	CREATE TABLE IF NOT EXISTS memoryboard (
		id        INTEGER PRIMARY KEY AUTOINCREMENT,
		accountid INTEGER NOT NULL,
		main      INTEGER NOT NULL DEFAULT 0,
		name      TEXT NOT NULL,
		server    TEXT NOT NULL,
		guild     TEXT NOT NULL DEFAULT '',
		shown     INTEGER NOT NULL DEFAULT 0,
		shownname TEXT NOT NULL DEFAULT '',
		added     TEXT NOT NULL DEFAULT '',
		shownon   TEXT NOT NULL DEFAULT ''
	);
	CREATE UNIQUE INDEX IF NOT EXISTS idx_memoryboard_own ON memoryboard(accountid, name COLLATE NOCASE, server COLLATE NOCASE);`

// MemoryMost is how many rows an account may have, its alts among them.
const MemoryMost = 20

// What a change of the board's rows can be refused for.
var (
	ErrMemoryTwice = errors.New("memoryboard: the account has that character on that server already")
	ErrMemoryFull  = errors.New("memoryboard: the account has as many rows as it may")
	ErrMemoryGone  = errors.New("memoryboard: no such row of the account's")
)

// Memory is one row as the board lists it.
type Memory struct {
	ID                  int64
	AccountID           int
	Main                int64 // the row it is an alt of, 0 none
	Name, Server, Guild string
	// Shown is the name of the character of this server shown beside it, "" hidden: an alt's is its main's. One the
	// account no longer has under the name it was shown by (deleted, renamed, another account's now) is hidden.
	Shown string
	// ShownID and ShownName are the character its player chose to show, 0 none. ShownOn is the other server it is of,
	// "" this one: its Shown is "" until that server has checked it (handlers/memoryshare.go).
	ShownOn   string
	ShownID   uint32
	ShownName string
}

// ensureMemoryBoard makes table memoryboard (initSchema).
func (db *SQLiteDB) ensureMemoryBoard() error {
	if _, err := db.Exec(memoryBoardSchema); err != nil {
		return fmt.Errorf("memoryboard: %w", err)
	}
	// a table from before two servers shared the board
	ok, err := hasColumn(db.DB, "memoryboard", "shownon")
	if err == nil && !ok {
		_, err = db.Exec(`ALTER TABLE memoryboard ADD COLUMN shownon TEXT NOT NULL DEFAULT ''`)
	}
	if err != nil && !strings.Contains(err.Error(), "duplicate column") {
		return fmt.Errorf("memoryboard.shownon: %w", err)
	}
	return nil
}

// Memories is every row listed, the oldest first: not a banned account's, nor one whose account is gone.
func (db *SQLiteDB) Memories() ([]Memory, error) {
	rows, err := db.Query(`SELECT m.id, m.accountid, m.main, m.name, m.server, m.guild, COALESCE(c.charName, ''),
			COALESCE(p.shownon, m.shownon), COALESCE(p.shown, m.shown), COALESCE(p.shownname, m.shownname)
		FROM memoryboard m
		JOIN accountinfo a ON a.accountid = m.accountid AND COALESCE(a.acctstatus, 0) >= 0
		LEFT JOIN memoryboard p ON p.id = m.main AND p.accountid = m.accountid
		LEFT JOIN characters c ON c.serverid = COALESCE(p.shown, m.shown) AND c.serverid > 0 AND c.accountid = m.accountid
			AND c.charName = COALESCE(p.shownname, m.shownname) AND COALESCE(p.shownon, m.shownon) = ''
		ORDER BY m.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Memory
	for rows.Next() {
		var m Memory
		if err := rows.Scan(&m.ID, &m.AccountID, &m.Main, &m.Name, &m.Server, &m.Guild, &m.Shown,
			&m.ShownOn, &m.ShownID, &m.ShownName); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// AddMemory writes m, hidden, and gives its id. Its main, when it has one, is a main of the same account's.
func (db *SQLiteDB) AddMemory(m Memory, at time.Time) (int64, error) {
	if m.AccountID <= 0 || strings.TrimSpace(m.Name) == "" || strings.TrimSpace(m.Server) == "" {
		return 0, errors.New("memoryboard: a row needs an account, a name and a server")
	}
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var n, same int
	if err := tx.QueryRow(`SELECT COUNT(*), COALESCE(SUM(name = ? COLLATE NOCASE AND server = ? COLLATE NOCASE), 0)
		FROM memoryboard WHERE accountid = ?`, m.Name, m.Server, m.AccountID).Scan(&n, &same); err != nil {
		return 0, err
	}
	switch {
	case same > 0:
		return 0, ErrMemoryTwice
	case n >= MemoryMost:
		return 0, ErrMemoryFull
	}
	if m.Main != 0 {
		err := tx.QueryRow(`SELECT 1 FROM memoryboard WHERE id = ? AND accountid = ? AND main = 0`, m.Main, m.AccountID).Scan(&n)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrMemoryGone
		}
		if err != nil {
			return 0, err
		}
	}
	res, err := tx.Exec(`INSERT INTO memoryboard (accountid, main, name, server, guild, added) VALUES (?, ?, ?, ?, ?, ?)`,
		m.AccountID, m.Main, m.Name, m.Server, m.Guild, at.UTC().Format(time.RFC3339))
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// memoryChanged is a change of one row's outcome: ErrMemoryGone when it changed none.
func memoryChanged(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrMemoryGone
	}
	return err
}

// SetMemoryGuild gives account's row id its guild ("" none).
func (db *SQLiteDB) SetMemoryGuild(account int, id int64, guild string) error {
	return memoryChanged(db.Exec(`UPDATE memoryboard SET guild = ? WHERE id = ? AND accountid = ?`, guild, id, account))
}

// ShowMemory shows the account's character serverID beside its main row id and that row's alts; 0 hides it.
func (db *SQLiteDB) ShowMemory(account int, id int64, serverID uint32) error {
	return memoryChanged(db.Exec(`UPDATE memoryboard SET shown = ?1, shownon = '',
			shownname = COALESCE((SELECT charName FROM characters WHERE serverid = ?1 AND accountid = ?3), '')
		WHERE id = ?2 AND accountid = ?3 AND main = 0
		AND (?1 = 0 OR EXISTS (SELECT 1 FROM characters WHERE serverid = ?1 AND accountid = ?3))`, serverID, id, account))
}

// ShowMemoryOn shows a character of the server on, which checked that it is the account's, beside its main row id and
// that row's alts.
func (db *SQLiteDB) ShowMemoryOn(account int, id int64, on string, serverID uint32, name string) error {
	if on == "" || serverID == 0 || name == "" {
		return errors.New("memoryboard: another server's character needs the server, its id and its name")
	}
	return memoryChanged(db.Exec(`UPDATE memoryboard SET shown = ?, shownname = ?, shownon = ?
		WHERE id = ? AND accountid = ? AND main = 0`, serverID, name, on, id, account))
}

// AccountCharacterName is the name of account's character serverID, "" when it has none of that id.
func (db *SQLiteDB) AccountCharacterName(account int, serverID uint32) (string, error) {
	var name string
	err := db.QueryRow(`SELECT charName FROM characters WHERE serverid = ? AND serverid > 0 AND accountid = ?`,
		serverID, account).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return name, err
}

// RemoveMemory deletes account's row id, and its alts when it is a main.
func (db *SQLiteDB) RemoveMemory(account int, id int64) error {
	return memoryChanged(db.Exec(`DELETE FROM memoryboard WHERE accountid = ? AND (id = ? OR main = ?)`, account, id, id))
}

// GramAccountCharacters is every character of an account, each as GramRecipientNamed gives one.
func (db *SQLiteDB) GramAccountCharacters(account int) ([]GramRecipient, error) {
	rows, err := db.Query(`SELECT serverid, charName, COALESCE(hardcore, 0), accountid FROM characters
		WHERE accountid = ? ORDER BY serverid`, account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GramRecipient
	for rows.Next() {
		var r GramRecipient
		var hc int
		if err := rows.Scan(&r.ServerID, &r.Name, &hc, &r.AccountID); err != nil {
			return nil, err
		}
		r.Hardcore = hc != 0
		out = append(out, r)
	}
	return out, rows.Err()
}
