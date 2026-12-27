package database

import (
	"sync"
	"sync/atomic"
	"time"
)

// kept.go — reads of tables the game asks again and again and almost nothing
// writes, kept in memory until a row of theirs changes.
//
// The game has ONE connection to its database (NewSQLite), so what it reads
// over and over holds up everything else that waits for it. Measured on a live
// server at 560 players (2026-12-27): 2.7 s of SQLite's CPU in 15 s, a third of
// it one table scanned whole at every creature's death and every spawn (the
// loot profiles) and a quarter the packs of the players that turned to a new
// target; the players' casts read their whole spellbooks. The waits behind
// that, not the reads, were what a player saw: a respawn's world took 400 ms to
// build and once 22 s.
//
// What is kept stands on the tables' versions, which SQLite moves itself (the
// hooks of invversion.go: every connection the driver opens in this process,
// at each row written and again as its transaction commits; another process's
// commit within a second, noteOtherWriters). A read begun within
// InventorySettle of the last move is used and not kept, as the packs' are.

// tableVersion is one table's version.
type tableVersion struct {
	seq atomic.Uint64 // grows at every change
	at  atomic.Int64  // when it last did (Unix nanoseconds)
}

// bump moves the version: when, then the number, so a reader that sees the new
// number sees the new time.
func (v *tableVersion) bump(now time.Time) {
	v.at.Store(now.UnixNano())
	v.seq.Add(1)
}

// watchedTables is every table with a version, by name. Filled here, only read
// after.
var watchedTables = map[string]*tableVersion{}

func watchTable(name string) *tableVersion {
	v := &tableVersion{}
	watchedTables[name] = v
	return v
}

var (
	itemPatternRows  = watchTable("itempattern")
	itemEffectRows   = watchTable("itemeffect")
	npcItemRows      = watchTable("npcitem")
	npcLootRows      = watchTable("npcloot")
	lootTableRows    = watchTable("loottables")
	lootCreatureRows = watchTable("lootcreature")
	lootPresetRows   = watchTable("lootpreset")
	lootRateRows     = watchTable("lootrate")
	lootPoolRows     = watchTable("lootpool")
	spellPatternRows = watchTable("spellpattern")
	spellEffectRows  = watchTable("spelleffect")
	spellAreaRows    = watchTable("spellarea")
	spellOwnerRows   = watchTable("spellowners")
	spellRecastRows  = watchTable("spellrecastgroup")
	spellLegacyRows  = watchTable("legacyforms")
)

// bumpAllTables moves every watched table's version (another process wrote:
// which table is not known).
func bumpAllTables(now time.Time) {
	for _, v := range watchedTables {
		v.bump(now)
	}
}

// stampOf is the versions of several tables as one: their numbers' sum, which
// moves with any of them (each only grows), and the latest time.
func stampOf(tables []*tableVersion) InventoryStamp {
	var seq uint64
	var at int64
	for _, v := range tables {
		seq += v.seq.Load()
		at = max(at, v.at.Load())
	}
	return InventoryStamp{Seq: seq, At: time.Unix(0, at)}
}

// kept keeps what one read of tables gave, by the key it was asked for, until
// one of the tables changes. What it returns is shared by everyone who asks:
// a caller that changes it copies it first.
type kept[K comparable, V any] struct {
	mu  sync.RWMutex
	seq uint64 // the tables' version everything in m was read at
	m   map[K]V
}

// keptMax is how many keys a kept holds at most: with one more it starts again.
const keptMax = 8192

// get is key's value: the one kept, else what read gives.
func (k *kept[K, V]) get(db *SQLiteDB, tables []*tableVersion, key K, read func() (V, error)) (V, error) {
	if invUntracked.Load() {
		return read() // a connection without the hooks: no version can be trusted
	}
	now := time.Now()
	db.noteOtherWriters(now)
	st := stampOf(tables)
	k.mu.RLock()
	if k.seq == st.Seq {
		if v, ok := k.m[key]; ok {
			k.mu.RUnlock()
			return v, nil
		}
	}
	k.mu.RUnlock()
	v, err := read()
	if err != nil || !st.Settled(now) {
		return v, err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	switch {
	case k.seq > st.Seq:
		return v, nil // read before a change that others have read since
	case k.m == nil, k.seq < st.Seq, len(k.m) >= keptMax:
		k.m, k.seq = map[K]V{}, st.Seq
	}
	k.m[key] = v
	return v, nil
}

// charVersions is a version of each character's rows of one table
// (charinventory, spells): the last change to its own rows, or to every
// character's.
type charVersions struct {
	mu  sync.Mutex
	seq uint64
	all InventoryStamp
	by  map[uint32]InventoryStamp
}

// bump moves the characters' versions (all: every character's).
func (c *charVersions) bump(ids []uint32, all bool) {
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq++
	st := InventoryStamp{Seq: c.seq, At: now}
	if all {
		c.all = st
		// every character's stamp is older now; the map need not keep them
		clear(c.by)
		return
	}
	if c.by == nil {
		c.by = map[uint32]InventoryStamp{}
	}
	for _, id := range ids {
		c.by[id] = st
	}
}

// version is the character's, false when none is kept (a connection was opened
// without the hooks).
func (c *charVersions) version(serverID uint32) (InventoryStamp, bool) {
	if invUntracked.Load() {
		return InventoryStamp{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	st := c.all
	if own, ok := c.by[serverID]; ok && own.Seq > st.Seq {
		st = own
	}
	return st, true
}

// charKept keeps what a read of a character's rows gave, until they or one of
// the other tables it reads change. Shared by everyone who asks, as kept's.
type charKept[V any] struct {
	mu sync.RWMutex
	m  map[uint32]charKeptRow[V]
}

type charKeptRow[V any] struct {
	seq uint64
	v   V
}

func (k *charKept[V]) get(db *SQLiteDB, chars *charVersions, tables []*tableVersion, serverID uint32, read func() (V, error)) (V, error) {
	now := time.Now()
	db.noteOtherWriters(now)
	own, ok := chars.version(serverID)
	if !ok {
		return read()
	}
	st := stampOf(tables)
	st.Seq += own.Seq // each only grows, so the sum moves with either
	if own.At.After(st.At) {
		st.At = own.At
	}
	k.mu.RLock()
	row, had := k.m[serverID]
	k.mu.RUnlock()
	if had && row.seq == st.Seq {
		return row.v, nil
	}
	v, err := read()
	if err != nil || !st.Settled(now) {
		return v, err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.m == nil || len(k.m) >= keptMax {
		k.m = map[uint32]charKeptRow[V]{}
	}
	if row, had = k.m[serverID]; !had || row.seq < st.Seq {
		k.m[serverID] = charKeptRow[V]{st.Seq, v}
	}
	return v, nil
}
