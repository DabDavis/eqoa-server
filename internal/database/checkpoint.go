package database

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"net/url"
	"path/filepath"
	"strings"
	"time"
)

// The write-ahead log's checkpoint, off the game's connection. SQLite moves the
// log back into the database file by itself, on the commit that takes the log
// past 1,000 pages, and that commit then waits for the disk (synchronous NORMAL
// syncs only there). The game has one connection and some of its writes are the
// tick's own (a respawn, a level's save, the bestiary), so on a slow disk the
// world stood still while one of them synced: 2026-12-22, on a disk whose fsync
// took 19 ms in the middle and up to 832, turns of 1 to 21 seconds, the longest
// callback a different write each time.
//
// A second connection checkpoints instead, PASSIVE: it takes no lock a reader or
// the writer waits on, so the game writes on while the disk syncs. The game's
// connection keeps a checkpoint of its own at walOwnPages, only to bound the log
// should the second one ever fail.
const (
	checkpointEvery = 5 * time.Second
	walOwnPages     = 25000 // 100 MB: the game's own connection does it after all
)

// checkpointer is the second connection and its goroutine.
type checkpointer struct {
	db   *sql.DB
	stop context.CancelFunc
	done chan struct{}
}

// checkpointDSN is the DSN of the second connection for the database at path, ""
// where none can open the same database (readerDSN's cases).
func checkpointDSN(path string) string {
	if path == "" || path == ":memory:" || strings.HasPrefix(path, "file:") {
		return ""
	}
	u := url.URL{Scheme: "file", Opaque: (&url.URL{Path: filepath.ToSlash(path)}).EscapedPath()}
	return u.String() + "?mode=rw&" + BusyTimeoutDSN + "&" + SynchronousDSN
}

// startCheckpointer opens the second connection and starts it, and only then
// takes the ordinary checkpoints off the game's connection. A database it cannot
// open a second time keeps SQLite's own checkpoints.
func (db *SQLiteDB) startCheckpointer() {
	dsn := checkpointDSN(db.path)
	if dsn == "" {
		return
	}
	c, err := sql.Open("sqlite", dsn)
	if err == nil {
		c.SetMaxOpenConns(1)
		c.SetMaxIdleConns(1)
		err = c.Ping()
	}
	if err == nil {
		_, err = db.Exec(fmt.Sprintf(`PRAGMA wal_autocheckpoint = %d`, walOwnPages))
	}
	if err != nil {
		if c != nil {
			c.Close()
		}
		log.Printf("SQLite: no checkpoint connection (the game's own checkpoints): %v", err)
		return
	}
	ctx, stop := context.WithCancel(context.Background())
	db.ckpt = &checkpointer{db: c, stop: stop, done: make(chan struct{})}
	go db.ckpt.run(ctx)
}

// run checkpoints every checkpointEvery until ctx ends.
func (c *checkpointer) run(ctx context.Context) {
	defer close(c.done)
	t := time.NewTicker(checkpointEvery)
	defer t.Stop()
	var said time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		start := time.Now()
		pages, moved, err := c.checkpoint(ctx)
		took := time.Since(start)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil && time.Since(said) > time.Minute:
			said = time.Now()
			log.Printf("SQLite: checkpoint: %v", err)
		case err == nil && took > time.Second && time.Since(said) > time.Minute:
			said = time.Now()
			log.Printf("SQLite: a checkpoint of %d of %d pages took %v, beside the game", moved, pages, took.Round(time.Millisecond))
		}
	}
}

// checkpoint moves what it can of the log into the database file: how many pages
// the log holds, and how many of them are in the file now.
func (c *checkpointer) checkpoint(ctx context.Context) (pages, moved int, err error) {
	var busy int
	err = c.db.QueryRowContext(ctx, `PRAGMA wal_checkpoint(PASSIVE)`).Scan(&busy, &pages, &moved)
	return pages, moved, err
}

// close stops the goroutine, waiting for a checkpoint under way, and closes the
// connection. Nil is no checkpointer.
func (c *checkpointer) close() {
	if c == nil {
		return
	}
	c.stop()
	<-c.done
	c.db.Close()
}
