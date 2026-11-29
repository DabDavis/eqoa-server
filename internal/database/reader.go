package database

import (
	"database/sql"
	"log"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
)

// The reader: a second pool on the database's file, opened read only, for the
// long reads that are not the game's (the GM panel's sql_query and the VACUUM INTO
// of its backups). The game's pool has ONE connection (NewSQLite), so a read on it
// held every write the game makes behind it: on 2026-11-29 the panel's queries
// held it up to the 5 s they may run and its backups 8 to 9 s, and the tick, whose
// bestiary, progress saves and merc notes write after the world lock, stood still
// that long (Heirloom petition 3652, "fps locking up in freeport": 4.0 s at the
// filing, the longest afterlock callback "bestiary 3944 ms"). The file is in WAL
// (walMode), where a reader on another connection never holds a writer up.

// readerConns is how many reads the reader runs at once: a query beside a backup.
const readerConns = 2

type readerPool struct {
	once sync.Once
	db   *sql.DB // nil: no reader; Reader gives the game's pool
}

// readerDSN is the read-only DSN for the database at path, "" for a database no
// second connection can open as the same one (":memory:" is a new, empty
// database to each connection; a "file:" DSN is a test's or a tool's own).
func readerDSN(path string) string {
	if path == "" || path == ":memory:" || strings.HasPrefix(path, "file:") {
		return ""
	}
	u := url.URL{Scheme: "file", Opaque: (&url.URL{Path: filepath.ToSlash(path)}).EscapedPath()}
	return u.String() + "?mode=ro&" + BusyTimeoutDSN
}

// Reader is the pool the long reads go to: the reader when the database's file
// can be opened read only a second time, else the game's own pool (a database in
// memory; the reader failing to open, said once in its place).
func (db *SQLiteDB) Reader() *sql.DB {
	db.reader.once.Do(func() {
		dsn := readerDSN(db.path)
		if dsn == "" {
			return
		}
		r, err := sql.Open("sqlite", dsn)
		if err == nil {
			err = r.Ping()
		}
		if err != nil {
			if r != nil {
				r.Close()
			}
			logReaderFailed(err)
			return
		}
		r.SetMaxOpenConns(readerConns)
		r.SetMaxIdleConns(readerConns)
		db.reader.db = r
	})
	if db.reader.db != nil {
		return db.reader.db
	}
	return db.DB
}

// closeReader closes the reader, if it was opened (Close).
func (db *SQLiteDB) closeReader() {
	db.reader.once.Do(func() {}) // none opened from here on
	if db.reader.db != nil {
		db.reader.db.Close()
	}
}

func logReaderFailed(err error) {
	log.Printf("SQLite: the read-only pool did not open (the panel's long reads stay on the game's connection): %v", err)
}
