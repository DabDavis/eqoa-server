package database

import (
	"context"
	"log"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// invversion.go — a version of each character's pack, so a reader can keep
// what it read until the rows change (the quest marks' passes,
// handlers/questtakecache.go). The owner 2026-11-26: "can we optimize the CPU
// cost"; the marks were 23% of each shard's CPU (pprof, 68 players), a pack
// read (InventoryStore.HandInRows) a player a second among it, almost always
// the rows of the second before.
//
// The rows are written from some thirty places (the inventory's own store,
// trades, mail, the auction, the bank, the GM panel's SQL, ...), so the
// version is not bumped by them but by SQLite: every connection the driver
// opens in this process carries a pre-update hook that bumps the character of
// each charinventory row inserted, updated or deleted (the old row's
// character and the new one's: an item handed over bumps both), at the write
// and again as its transaction commits (a reader that took the version between
// the two read the rows before the commit, and its version is then stale).
// Deleting an item record (itempattern) bumps every character: HandInRows
// joins it. What the hooks cannot see:
//
//   - another process's commit (a data tool's --apply against the live
//     database): NoteOtherWriters asks the connection's PRAGMA data_version,
//     which counts exactly those, and bumps every character when it moved;
//   - the instant between the commit hook and the commit itself: a read
//     begun within InventorySettle of a character's last bump is not to be
//     kept (InventoryStamp.Settled);
//   - a connection opened without the hooks (another driver's): Versions then
//     says so, and a reader reads every time.

// InventorySettle is how long after a character's last bump a read of its
// rows stays provisional: used once, never kept.
const InventorySettle = 2 * time.Second

// inventorySettle is InventorySettle unless a test set another
// (SetInventorySettle).
var inventorySettle atomic.Int64

func init() { inventorySettle.Store(int64(InventorySettle)) }

// SetInventorySettle sets the settle (tests: 0, so a kept read stands on its
// version alone) and returns the one before.
func SetInventorySettle(d time.Duration) time.Duration {
	return time.Duration(inventorySettle.Swap(int64(d)))
}

// InventoryStamp is a character's pack's version: Seq grows at every change
// (its own rows, or every character's), At is when it last did.
type InventoryStamp struct {
	Seq uint64
	At  time.Time
}

// Settled is whether rows read at readAt under this stamp may be kept: read
// at least InventorySettle after the stamp's last bump.
func (s InventoryStamp) Settled(readAt time.Time) bool {
	return readAt.Sub(s.At) >= time.Duration(inventorySettle.Load())
}

// invVersions is the packs' versions, bookVersions the spellbooks' (table
// spells): the same, by the same hooks (kept.go).
var invVersions, bookVersions charVersions

// invUntracked is set when a connection was opened without the hooks: no
// version can be trusted from then on.
var invUntracked atomic.Bool

// invColumnOK is whether charinventory's second column is serverid in every
// database opened (NewSQLite checks it); false, every write to it bumps every
// character. bookColumnOK is the same of spells.
var invColumnOK, bookColumnOK atomic.Bool

func init() {
	invColumnOK.Store(true)
	bookColumnOK.Store(true)
	sqlite.RegisterConnectionHook(func(conn sqlite.ExecQuerierContext, _ string) error {
		h, ok := conn.(sqlite.HookRegisterer)
		if !ok {
			invUntracked.Store(true)
			return nil
		}
		hookInventoryWrites(h)
		return nil
	})
}

// pendingRows is the characters whose rows of one table a transaction has
// written so far.
type pendingRows struct {
	of  *charVersions
	ids []uint32
	all bool
}

// wrote notes the rows' characters and moves their versions (all: every
// character's).
func (p *pendingRows) wrote(ids []uint32, all bool) {
	p.ids, p.all = append(p.ids, ids...), p.all || all
	p.of.bump(ids, all)
}

// done forgets what the transaction wrote; committed moves its versions again.
func (p *pendingRows) done(committed bool) {
	if committed && (p.all || len(p.ids) > 0) {
		p.of.bump(p.ids, p.all)
	}
	p.ids, p.all = p.ids[:0], false
}

// secondColumn is the character in a written row's second column (serverid, in
// charinventory and in spells): the old row's and, when another, the new one's.
// False when it cannot be read.
func secondColumn(d *sqlite.SQLitePreUpdateData) ([]uint32, bool) {
	// the driver stores each column's value in the slot of the slice it is
	// handed (not through a pointer in it): the slice is passed as is
	var ids []uint32
	vals := make([]any, 2)
	add := func(err error) bool {
		id, ok := vals[1].(int64)
		if err != nil || !ok {
			return false
		}
		if len(ids) == 0 || ids[0] != uint32(id) {
			ids = append(ids, uint32(id))
		}
		return true
	}
	if d.Op != sqlite3.SQLITE_INSERT && !add(d.Old(vals...)) {
		return nil, false
	}
	vals[0], vals[1] = nil, nil
	if d.Op != sqlite3.SQLITE_DELETE && !add(d.New(vals...)) {
		return nil, false
	}
	return ids, true
}

// movedAccount is whether an update of a characters row (charName, accountid,
// serverid, ...) gives it to another account: what its book may hold is its
// account's (spellowners.go). Anything that cannot be read counts.
func movedAccount(d *sqlite.SQLitePreUpdateData) bool {
	if d.Op != sqlite3.SQLITE_UPDATE {
		return d.Op == sqlite3.SQLITE_DELETE
	}
	was, is := make([]any, 2), make([]any, 2)
	if d.Old(was...) != nil || d.New(is...) != nil {
		return true
	}
	a, ok := was[1].(int64)
	b, ok2 := is[1].(int64)
	return !ok || !ok2 || a != b
}

// hookInventoryWrites puts the hooks on one connection. A connection runs one
// statement at a time, so its pending sets need no lock of their own; the
// versions' do (every connection bumps them).
func hookInventoryWrites(h sqlite.HookRegisterer) {
	pack, book := pendingRows{of: &invVersions}, pendingRows{of: &bookVersions}
	tables := map[*tableVersion]bool{} // the watched tables written (kept.go)
	h.RegisterPreUpdateHook(func(d sqlite.SQLitePreUpdateData) {
		if v := watchedTables[d.TableName]; v != nil {
			tables[v] = true
			v.bump(time.Now())
		}
		switch d.TableName {
		case "charinventory":
			ids, ok := []uint32(nil), invColumnOK.Load()
			if ok {
				ids, ok = secondColumn(&d)
			}
			pack.wrote(ids, !ok)
		case "itempattern":
			if d.Op == sqlite3.SQLITE_DELETE {
				pack.wrote(nil, true)
			}
		case "spells":
			ids, ok := []uint32(nil), bookColumnOK.Load()
			if ok {
				ids, ok = secondColumn(&d)
			}
			book.wrote(ids, !ok)
		case "characters":
			if movedAccount(&d) {
				book.wrote([]uint32{uint32(d.OldRowID)}, false) // serverid is the row's id
			}
		}
	})
	done := func(committed bool) {
		pack.done(committed)
		book.done(committed)
		if len(tables) > 0 {
			if committed {
				now := time.Now()
				for v := range tables {
					v.bump(now)
				}
			}
			clear(tables)
		}
	}
	h.RegisterCommitHook(func() int32 {
		done(true)
		return 0 // never vetoes the commit
	})
	h.RegisterRollbackHook(func() {
		// the bumps at the writes stand: a reader reads again, finds the old rows
		done(false)
	})
}

// bumpInventory moves the characters' packs' versions (all: every character's).
func bumpInventory(ids []uint32, all bool) { invVersions.bump(ids, all) }

// InventoryVersion is the character's pack's version, false when none is
// kept (a connection was opened without the hooks): every read is then to
// be made again.
func InventoryVersion(serverID uint32) (InventoryStamp, bool) {
	return invVersions.version(serverID)
}

// checkInventoryColumns notes whether the database's charinventory and spells
// have serverid as their second column, as the hooks read it (initSchema's
// tables).
func (db *SQLiteDB) checkInventoryColumns() {
	for table, ok := range map[string]*atomic.Bool{"charinventory": &invColumnOK, "spells": &bookColumnOK} {
		if db.secondColumnOf(table) != "serverid" {
			log.Printf("Row versions: %s's second column is not serverid: every write to it bumps every character", table)
			ok.Store(false)
		}
	}
}

// secondColumnOf is a table's second column's name, "" for none.
func (db *SQLiteDB) secondColumnOf(table string) string {
	var name string
	if err := db.QueryRow(`SELECT name FROM pragma_table_info(?) WHERE cid = 1`, table).Scan(&name); err != nil {
		return ""
	}
	return name
}

// otherWriters is a database's PRAGMA data_version as last asked
// (NoteOtherWriters).
type otherWriters struct {
	mu  sync.Mutex
	at  time.Time
	ver int64
	id  uintptr // the connection it was read on
	// read is whether ver stands (false before the first ask and after a
	// failed one), ever whether one was ever read
	read, ever bool
}

// noteOtherWritersEvery is how often NoteOtherWriters asks at most.
const noteOtherWritersEvery = time.Second

// NoteOtherWriters is noteOtherWriters for the readers of packs.
func (s *InventoryStore) NoteOtherWriters(now time.Time) {
	if s == nil || s.db == nil {
		return
	}
	s.db.noteOtherWriters(now)
}

// noteOtherWriters bumps every character's versions and every watched table's
// when a connection other than the server's own has committed to the database
// since the last ask (another process's: a data tool; PRAGMA data_version,
// which a connection's own commits never move), at most once a
// noteOtherWritersEvery; while one asks the others go on with what they have.
// The server's pool has one connection (NewSQLite); a value read on another
// connection than the last ask's (the pool made a new one) counts as a change.
func (db *SQLiteDB) noteOtherWriters(now time.Time) {
	w := &db.writers
	if !w.mu.TryLock() {
		return
	}
	defer w.mu.Unlock()
	if w.read && now.Sub(w.at) < noteOtherWritersEvery {
		return
	}
	w.at = now
	changed := func() {
		bumpInventory(nil, true)
		bookVersions.bump(nil, true)
		bumpAllTables(time.Now())
	}
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		changed()
		w.read = false
		return
	}
	defer conn.Close()
	var v int64
	if err := conn.QueryRowContext(ctx, `PRAGMA data_version`).Scan(&v); err != nil {
		changed()
		w.read = false
		return
	}
	var id uintptr
	conn.Raw(func(dc any) error {
		id = connIdentity(dc)
		return nil
	})
	// a change since the last ask, or an ask that failed between (what was
	// committed then is unknown)
	if w.read && (v != w.ver || id != w.id) || !w.read && w.ever {
		changed()
	}
	w.ver, w.id, w.read, w.ever = v, id, true, true
}

// connIdentity is a driver connection's identity (its pointer).
func connIdentity(dc any) uintptr {
	v := reflect.ValueOf(dc)
	if v.Kind() == reflect.Pointer {
		return v.Pointer()
	}
	return 0
}
