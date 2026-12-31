package database

import (
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
)

// pokertables.go — the hold 'em tables NPCs run (handlers/poker.go; the
// owner, 2026-12-31: "a poker table players can play in muniels tea garden
// where the house has an edge ... be careful to not allow dupes").
//
// pokertables is a table by the name of the NPC who deals at it, a GM's to
// change (the panel's Poker tables).
//
// pokerseats is the chips each seated character holds, a tunar a chip, the
// server's own. As with a duel's wager (duel.go) every move is one
// transaction, so a tunar is always in exactly one place: a purse, or here.
//   - PokerBuyIn takes it from the purse, PokerCashOut gives it back.
//   - PokerSettle moves it between seats when a hand ends, and only then: a
//     hand cut short by a stop of the server never happened.
//   - Each names the chips it believes a seat holds and is refused whole when
//     the row says otherwise, so nothing is paid twice.
//   - What a stopped server left here goes back at the next start
//     (PokerRefundHeld).
const pokerTablesSchema = `
	CREATE TABLE IF NOT EXISTS pokertables (
		npc         TEXT PRIMARY KEY COLLATE NOCASE,
		open        INTEGER NOT NULL DEFAULT 1,
		small_blind INTEGER NOT NULL DEFAULT 5,
		big_blind   INTEGER NOT NULL DEFAULT 10,
		min_buy     INTEGER NOT NULL DEFAULT 200,
		max_buy     INTEGER NOT NULL DEFAULT 1000,
		rake_pct    REAL NOT NULL DEFAULT 5,
		rake_cap    INTEGER NOT NULL DEFAULT 30,
		seats       INTEGER NOT NULL DEFAULT 6,
		turn_secs   INTEGER NOT NULL DEFAULT 30,
		one_house INTEGER NOT NULL DEFAULT 1,
		note        TEXT NOT NULL DEFAULT '',
		source      TEXT NOT NULL DEFAULT 'gm'
	);
	CREATE TABLE IF NOT EXISTS pokerseats (
		serverid INTEGER PRIMARY KEY,
		npc      TEXT NOT NULL DEFAULT '',
		chips    INTEGER NOT NULL CHECK (chips >= 0)
	);`

// PokerTable is one table.
type PokerTable struct {
	NPC        string
	Open       bool
	Small, Big int // the blinds
	MinBuy     int
	MaxBuy     int
	RakePct    float64 // the house's part of a pot that saw a flop
	RakeCap    int     // and its most of one hand
	Seats      int
	TurnSecs   int
	OneHouse   bool // one seat for each address
}

const (
	pokerMostSeats = 8
	pokerMostBuy   = 100000
)

// PokerTableProblem is what is wrong with a table's row, "" for nothing: the
// panel refuses an edit for it, and the server leaves the row out.
func PokerTableProblem(t PokerTable) string {
	switch {
	case strings.TrimSpace(t.NPC) == "":
		return "it needs the name of the NPC who deals"
	case t.Small < 1 || t.Big < t.Small:
		return fmt.Sprintf("blinds %d and %d: 1 or more, the big one no less than the small", t.Small, t.Big)
	case t.MaxBuy > pokerMostBuy:
		return fmt.Sprintf("max_buy %d: at most %d", t.MaxBuy, pokerMostBuy)
	case t.Big > t.MinBuy/10:
		return fmt.Sprintf("min_buy %d: at least ten big blinds", t.MinBuy)
	case t.MaxBuy < t.MinBuy:
		return fmt.Sprintf("max_buy %d is under min_buy %d", t.MaxBuy, t.MinBuy)
	case math.IsNaN(t.RakePct) || t.RakePct < 1 || t.RakePct > 10:
		return fmt.Sprintf("rake_pct %.2f: 1 to 10 percent of a pot", t.RakePct)
	case t.RakeCap < 1:
		return "rake_cap is 1 or more: the house keeps something"
	case t.Seats < 2 || t.Seats > pokerMostSeats:
		return fmt.Sprintf("seats %d: 2 to %d", t.Seats, pokerMostSeats)
	case t.TurnSecs < 15 || t.TurnSecs > 120:
		return fmt.Sprintf("turn_secs %d: 15 to 120", t.TurnSecs)
	}
	return ""
}

// ensurePokerTables makes tables pokertables and pokerseats (initSchema).
func (db *SQLiteDB) ensurePokerTables() error {
	if _, err := db.Exec(pokerTablesSchema); err != nil {
		return fmt.Errorf("pokertables: %w", err)
	}
	return nil
}

// PokerTables is every table, and what is wrong with the rows left out.
func (db *SQLiteDB) PokerTables() (tables []PokerTable, wrong []string, err error) {
	rows, err := db.Query(`SELECT npc, open, small_blind, big_blind, min_buy, max_buy, rake_pct, rake_cap, seats, turn_secs, one_house
		FROM pokertables ORDER BY npc`)
	if err != nil {
		return nil, nil, fmt.Errorf("pokertables: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var t PokerTable
		if err := rows.Scan(&t.NPC, &t.Open, &t.Small, &t.Big, &t.MinBuy, &t.MaxBuy, &t.RakePct, &t.RakeCap, &t.Seats, &t.TurnSecs, &t.OneHouse); err != nil {
			return nil, nil, fmt.Errorf("pokertables: %w", err)
		}
		t.NPC = strings.TrimSpace(t.NPC)
		if why := PokerTableProblem(t); why != "" {
			wrong = append(wrong, fmt.Sprintf("%s: %s", t.NPC, why))
			continue
		}
		tables = append(tables, t)
	}
	return tables, wrong, rows.Err()
}

// ErrPokerUnsure is a move whose last word, the commit, failed: it may have
// been made all the same. Any other error is a move not made.
var ErrPokerUnsure = errors.New("poker: not known to be kept")

func (db *SQLiteDB) pokerTx(fn func(tx *sql.Tx) error) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("%w: %v", ErrPokerUnsure, err)
	}
	return nil
}

// PokerSeated is whether a character has a row here, of no chips too.
func (db *SQLiteDB) PokerSeated(serverID uint32) (bool, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM pokerseats WHERE serverid = ?`, serverID).Scan(&n)
	return n > 0, err
}

// PokerHeld is the chips a character has here.
func (db *SQLiteDB) PokerHeld(serverID uint32) (int, error) {
	var n int
	err := db.QueryRow(`SELECT COALESCE(SUM(chips), 0) FROM pokerseats WHERE serverid = ?`, serverID).Scan(&n)
	return n, err
}

// PokerBuyIn puts add chips before a character who has had there (0: it sits
// down), and writes the purse they came out of.
func (db *SQLiteDB) PokerBuyIn(npc string, serverID uint32, had, add, purseNow int) error {
	if add < 1 || had < 0 || purseNow < 0 {
		return fmt.Errorf("poker: %d chips more on %d, a purse of %d", add, had, purseNow)
	}
	return db.pokerTx(func(tx *sql.Tx) error {
		if err := execOneDuel(tx, `UPDATE characters SET tunar = ? WHERE serverid = ?`, purseNow, serverID); err != nil {
			return fmt.Errorf("poker: purse of %d: %w", serverID, err)
		}
		if had == 0 { // the key refuses a second seat
			if err := execOneDuel(tx, `INSERT INTO pokerseats (serverid, npc, chips) VALUES (?, ?, ?)`, serverID, npc, add); err != nil {
				return fmt.Errorf("poker: seat of %d: %w", serverID, err)
			}
			return nil
		}
		if err := execOneDuel(tx, `UPDATE pokerseats SET chips = chips + ? WHERE serverid = ? AND chips = ?`, add, serverID, had); err != nil {
			return fmt.Errorf("poker: chips of %d: %w", serverID, err)
		}
		return nil
	})
}

// PokerCashOut takes a character's chips away and pays them: onto the purse
// the game holds for it (held 0 or more), or with none in the world (held -1)
// onto its row. It returns the purse after, with ErrPokerUnsure too.
func (db *SQLiteDB) PokerCashOut(serverID uint32, chips, held int) (purse int, err error) {
	err = db.pokerTx(func(tx *sql.Tx) error {
		if err := execOneDuel(tx, `DELETE FROM pokerseats WHERE serverid = ? AND chips = ?`, serverID, chips); err != nil {
			return fmt.Errorf("poker: %d chips of %d: %w", chips, serverID, err)
		}
		if held < 0 {
			if err := tx.QueryRow(`SELECT COALESCE(tunar, 0) FROM characters WHERE serverid = ?`, serverID).Scan(&held); err == sql.ErrNoRows {
				return nil // a character deleted since: its chips go with its purse
			} else if err != nil {
				return fmt.Errorf("poker: purse of %d: %w", serverID, err)
			}
		}
		purse = held + chips
		if err := execOneDuel(tx, `UPDATE characters SET tunar = ? WHERE serverid = ?`, purse, serverID); err != nil {
			return fmt.Errorf("poker: paying %d: %w", serverID, err)
		}
		return nil
	})
	return purse, err
}

// PokerChange is a seat's chips before a hand and after it.
type PokerChange struct {
	ServerID      uint32
	Before, After int
}

// PokerSettle writes what a hand came to: refused whole unless what the seats
// hold after it and what the house took are what they held before, and each row
// still holds that.
func (db *SQLiteDB) PokerSettle(changes []PokerChange, taken int) error {
	n := taken
	for _, c := range changes {
		if c.After < 0 {
			return fmt.Errorf("poker: %d left with %d", c.ServerID, c.After)
		}
		n += c.After - c.Before
	}
	if n != 0 || taken < 0 {
		return fmt.Errorf("poker: a hand is off by %d (the house took %d)", n, taken)
	}
	return db.pokerTx(func(tx *sql.Tx) error {
		for _, c := range changes {
			if err := execOneDuel(tx, `UPDATE pokerseats SET chips = ? WHERE serverid = ? AND chips = ?`, c.After, c.ServerID, c.Before); err != nil {
				return fmt.Errorf("poker: chips of %d: %w", c.ServerID, err)
			}
		}
		return nil
	})
}

// PokerRefundHeld gives every chip still here back to its owner's purse (a
// server that stopped with players seated): how many seats, how much. Only at
// a start, before anyone is in the world.
func (db *SQLiteDB) PokerRefundHeld() (seats, tunar int, err error) {
	err = db.pokerTx(func(tx *sql.Tx) error {
		if err := tx.QueryRow(`SELECT COUNT(*), COALESCE(SUM(chips), 0) FROM pokerseats`).Scan(&seats, &tunar); err != nil {
			return err
		}
		if seats == 0 {
			return nil
		}
		// a character deleted since has no purse to go back to
		if _, err := tx.Exec(`UPDATE characters SET tunar = COALESCE(tunar, 0) +
			(SELECT chips FROM pokerseats s WHERE s.serverid = characters.serverid)
			WHERE serverid IN (SELECT serverid FROM pokerseats)`); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM pokerseats`)
		return err
	})
	return seats, tunar, err
}
