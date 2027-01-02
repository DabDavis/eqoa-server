package database

import "fmt"

// charignore and charbuddy: each character's ignore list and buddy list
// (entity/social.go), by its character id; charanon: a row for each character
// that is anonymous (/anon, entity/anon.go). Until 2026-12-23 both lived in the
// server's memory alone, and every restart emptied them (petition 6551).
const socialSchema = `
	CREATE TABLE IF NOT EXISTS charignore (
		serverid INTEGER NOT NULL,
		entryid  INTEGER NOT NULL,
		name     TEXT NOT NULL,
		PRIMARY KEY (serverid, entryid)
	);
	CREATE TABLE IF NOT EXISTS charbuddy (
		serverid INTEGER NOT NULL,
		buddyid  INTEGER NOT NULL,
		PRIMARY KEY (serverid, buddyid)
	);
	CREATE INDEX IF NOT EXISTS charbuddy_buddyid ON charbuddy (buddyid);
	CREATE TABLE IF NOT EXISTS charanon (
		serverid INTEGER PRIMARY KEY
	);`

// IgnoreName is one entry of a character's ignore list: the id 0x1003 gave it.
type IgnoreName struct {
	ID   uint32
	Name string
}

// BuddyRecord is one buddy: its character id, and its name, class, race and
// level.
type BuddyRecord struct {
	ID                 uint32
	Name               string
	Class, Race, Level int
}

// ensureSocial makes the two tables (initSchema).
func (db *SQLiteDB) ensureSocial() error {
	if _, err := db.Exec(socialSchema); err != nil {
		return fmt.Errorf("charignore, charbuddy, charanon: %w", err)
	}
	return nil
}

// Ignores is the character's ignore list, in the order its entries were made.
func (db *SQLiteDB) Ignores(char uint32) ([]IgnoreName, error) {
	rows, err := db.Query(`SELECT entryid, name FROM charignore WHERE serverid = ? ORDER BY entryid`, char)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []IgnoreName
	for rows.Next() {
		var e IgnoreName
		if err := rows.Scan(&e.ID, &e.Name); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// AllIgnores is every character's ignore list, by character id: read once at
// the start, for chat (entity/social.go).
func (db *SQLiteDB) AllIgnores() (map[uint32][]IgnoreName, error) {
	rows, err := db.Query(`SELECT serverid, entryid, name FROM charignore`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uint32][]IgnoreName{}
	for rows.Next() {
		var char uint32
		var e IgnoreName
		if err := rows.Scan(&char, &e.ID, &e.Name); err != nil {
			return nil, err
		}
		out[char] = append(out[char], e)
	}
	return out, rows.Err()
}

// AddIgnore keeps one entry of the character's ignore list.
func (db *SQLiteDB) AddIgnore(char uint32, e IgnoreName) error {
	_, err := db.Exec(`INSERT OR REPLACE INTO charignore (serverid, entryid, name) VALUES (?, ?, ?)`, char, e.ID, e.Name)
	return err
}

// RemoveIgnore takes the entry off, and reports whether it was on.
func (db *SQLiteDB) RemoveIgnore(char, id uint32) (bool, error) {
	res, err := db.Exec(`DELETE FROM charignore WHERE serverid = ? AND entryid = ?`, char, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// Buddies is the character's buddy list, each as its character is now; a
// deleted character is not on it.
func (db *SQLiteDB) Buddies(char uint32) ([]BuddyRecord, error) {
	rows, err := db.Query(`SELECT b.buddyid, c.charName, c.tclass, c.race, c.level
		FROM charbuddy b JOIN characters c ON c.serverid = b.buddyid
		WHERE b.serverid = ? ORDER BY b.buddyid`, char)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BuddyRecord
	for rows.Next() {
		var b BuddyRecord
		if err := rows.Scan(&b.ID, &b.Name, &b.Class, &b.Race, &b.Level); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// BuddyOf is the characters (by character id) whose buddy lists hold char.
func (db *SQLiteDB) BuddyOf(char uint32) ([]uint32, error) {
	rows, err := db.Query(`SELECT serverid FROM charbuddy WHERE buddyid = ? ORDER BY serverid`, char)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []uint32
	for rows.Next() {
		var id uint32
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// AddBuddies puts each of two characters on the other's buddy list.
func (db *SQLiteDB) AddBuddies(a, b BuddyRecord) error {
	_, err := db.Exec(`INSERT OR IGNORE INTO charbuddy (serverid, buddyid) VALUES (?, ?), (?, ?)`, a.ID, b.ID, b.ID, a.ID)
	return err
}

// RemoveBuddy takes buddy off char's list; the other list keeps char.
func (db *SQLiteDB) RemoveBuddy(char, buddy uint32) error {
	_, err := db.Exec(`DELETE FROM charbuddy WHERE serverid = ? AND buddyid = ?`, char, buddy)
	return err
}

// Anons is every anonymous character, by character id: read once at the start
// (entity/anon.go).
func (db *SQLiteDB) Anons() ([]uint32, error) {
	rows, err := db.Query(`SELECT serverid FROM charanon`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []uint32
	for rows.Next() {
		var id uint32
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// SetAnon keeps whether the character is anonymous.
func (db *SQLiteDB) SetAnon(char uint32, on bool) error {
	q := `DELETE FROM charanon WHERE serverid = ?`
	if on {
		q = `INSERT OR IGNORE INTO charanon (serverid) VALUES (?)`
	}
	_, err := db.Exec(q, char)
	return err
}

// deleteSocial drops a deleted character's two lists and its /anon, and it
// off others' buddy lists.
func (db *SQLiteDB) deleteSocial(char uint32) error {
	if err := db.SetAnon(char, false); err != nil {
		return err
	}
	if _, err := db.Exec(`DELETE FROM charignore WHERE serverid = ?`, char); err != nil {
		return err
	}
	_, err := db.Exec(`DELETE FROM charbuddy WHERE serverid = ? OR buddyid = ?`, char, char)
	return err
}
