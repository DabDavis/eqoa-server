package database

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// A read held open on the reader holds no write of the game's up (Heirloom
// petition 3652: the panel's query on the game's one connection stood the tick
// still for seconds), and VACUUM INTO copies the file from it, read only.
func TestReaderHoldsNoWriteUp(t *testing.T) {
	dir := t.TempDir()
	db, err := NewSQLite(filepath.Join(dir, "eqoa.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE r (v INTEGER)`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		if _, err := db.Exec(`INSERT INTO r (v) VALUES (?)`, i); err != nil {
			t.Fatal(err)
		}
	}
	rd := db.Reader()
	if rd == db.DB {
		t.Fatal("a database on a file got no reader of its own")
	}

	// a read held open on the reader, as a long query is
	ctx := context.Background()
	conn, err := rd.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := conn.QueryContext(ctx, `SELECT v FROM r`)
	if err != nil {
		t.Fatal(err)
	}
	if !rows.Next() {
		t.Fatal("no row")
	}
	start := time.Now()
	if _, err := db.Exec(`INSERT INTO r (v) VALUES (99)`); err != nil {
		t.Fatalf("the game's write beside an open read: %v", err)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("the game's write waited %v for the reader", took)
	}
	rows.Close()

	// the reader writes nothing
	if _, err := conn.ExecContext(ctx, `INSERT INTO r (v) VALUES (100)`); err == nil {
		t.Fatal("the reader wrote")
	}
	conn.Close()

	// the backup's copy, from the reader: every committed row
	out := filepath.Join(dir, "copy.db")
	if _, err := rd.Exec(`VACUUM INTO ?`, out); err != nil {
		t.Fatalf("VACUUM INTO on the reader: %v", err)
	}
	cp, err := NewSQLite(out)
	if err != nil {
		t.Fatal(err)
	}
	defer cp.Close()
	var n int
	if err := cp.QueryRow(`SELECT count(*) FROM r`).Scan(&n); err != nil || n != 51 {
		t.Fatalf("the copy holds %d rows (%v), want 51", n, err)
	}
}

// A database in memory is a new one to each connection: its reader is its own pool.
func TestReaderInMemoryIsTheGamesPool(t *testing.T) {
	db, err := NewSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if db.Reader() != db.DB {
		t.Fatal("an in-memory database got a second pool, a database of its own")
	}
}
