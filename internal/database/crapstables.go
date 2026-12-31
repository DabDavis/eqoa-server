package database

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// crapstables.go — the craps tables NPCs run (handlers/craps.go; jibrish,
// 2026-12-31: "create a craps game in Muniels tea garden, players need to roll
// the dice, the house has an edge and it should be a slight net draw out of
// the economy without crazy insane payouts (aka no one should be able to hit a
// jackpot over 1mil)").
//
// crapstables is a table by the name of the NPC who runs it, a GM's to change:
// whether it is open, the stakes offered, the most one roll may pay. What each
// bet pays is the game's own (handlers/craps.go) and no column: no edit can
// make a bet pay more than it costs. No row, no game.
//
// crapsbanks is what a table's house has left to lose: every stake goes into
// it, everything paid comes out, the most a waiting bet can pay set aside, and
// it never holds more than the table's bank column. A bet it could not pay in
// full is not taken. So from any moment on a table gives out at most its bank
// more than it takes, whatever the dice do; what it wins past that is gone
// from the game for good.
//
// crapsrounds is a line bet still on the table: its stake is out of the purse
// and its point set, until the point or a seven is rolled. It is written with
// the purse in one transaction, so a logout, a crash or a restart neither
// loses the bet nor gives it back.
const crapsTablesSchema = `
	CREATE TABLE IF NOT EXISTS crapstables (
		npc      TEXT PRIMARY KEY COLLATE NOCASE,
		open     INTEGER NOT NULL DEFAULT 1,
		stakes   TEXT NOT NULL DEFAULT '',
		most_win INTEGER NOT NULL DEFAULT 100000,
		bank     INTEGER NOT NULL DEFAULT 250000,
		table_npc TEXT NOT NULL DEFAULT 'Craps Table',
		note     TEXT NOT NULL DEFAULT '',
		source   TEXT NOT NULL DEFAULT 'gm'
	);
	CREATE TABLE IF NOT EXISTS crapsbanks (
		npc  TEXT PRIMARY KEY COLLATE NOCASE,
		held INTEGER NOT NULL
	);
	CREATE TABLE IF NOT EXISTS crapsrounds (
		serverid INTEGER PRIMARY KEY,
		npc      TEXT NOT NULL,
		bet      TEXT NOT NULL,
		stake    INTEGER NOT NULL,
		point    INTEGER NOT NULL,
		at       TEXT NOT NULL DEFAULT ''
	);`

const (
	// CrapsStakes are a table's own where its row leaves them blank. The top one
	// is small beside the bank on purpose: at 5,000 the luck of a busy week
	// outweighs the house's edge and empties it.
	CrapsStakes = "10 50 100 250 1000"
	// CrapsMostWin is the most any table may hand over for one roll, the stake
	// in it, whatever its row says.
	CrapsMostWin = 1000000
	// CrapsMostBank is the most any table's bank may be: the most a table can
	// ever cost the server.
	CrapsMostBank = 1000000
)

// CrapsTable is one table.
type CrapsTable struct {
	NPC    string
	Open   bool
	Stakes []int
	// MostWin is the most a roll pays, the stake in it: a bet that would pay
	// more at a stake is not offered at it.
	MostWin int
	// Bank is the most the house can lose, from its best on.
	Bank int
	// Table is the name of the NPC that is the table the dealer stands at: the
	// dice are seen on it, and a GM's /move takes the two together.
	Table string
}

// CrapsRound is a line bet waiting on its point.
type CrapsRound struct {
	NPC   string // whose table it lies on: his bank set its payment aside
	Bet   string
	Stake int
	Point int
}

// CrapsRoundProblem is what is wrong with a waiting bet, "" for nothing: the
// server's own never are, and one written by hand is not rolled for, so it
// cannot pay past CrapsMostWin either.
func CrapsRoundProblem(bet string, stake, point int) string {
	switch {
	case bet != "pass" && bet != "dontpass":
		return fmt.Sprintf("bet %q: pass or dontpass", bet)
	case stake < 1 || stake > CrapsMostWin/2:
		return fmt.Sprintf("stake %d: 1 to %d tunar", stake, CrapsMostWin/2)
	case point < 4 || point > 10 || point == 7:
		return fmt.Sprintf("point %d: 4, 5, 6, 8, 9 or 10", point)
	}
	return ""
}

// ensureCrapsTables makes tables crapstables and crapsrounds (initSchema).
func (db *SQLiteDB) ensureCrapsTables() error {
	if _, err := db.Exec(crapsTablesSchema); err != nil {
		return fmt.Errorf("crapstables: %w", err)
	}
	has, err := hasColumn(db.DB, "crapstables", "table_npc") // the tables from before the dice were seen
	if err != nil {
		return fmt.Errorf("crapstables: %w", err)
	}
	if !has {
		if _, err := db.Exec(`ALTER TABLE crapstables ADD COLUMN table_npc TEXT NOT NULL DEFAULT 'Craps Table'`); err != nil {
			return fmt.Errorf("crapstables: %w", err)
		}
	}
	return nil
}

// CrapsTableProblem is what is wrong with a table's row, "" for nothing: the
// panel refuses an edit for it, and the server leaves the row out.
func CrapsTableProblem(npc, stakes string, mostWin, bank int) string {
	if strings.TrimSpace(npc) == "" {
		return "it needs the name of the NPC who runs it"
	}
	all, err := ParseDiceStakes(orElse(stakes, CrapsStakes))
	if err != nil {
		return err.Error()
	}
	if mostWin < 1 || mostWin > CrapsMostWin {
		return fmt.Sprintf("most_win %d: 1 to %d tunar", mostWin, CrapsMostWin)
	}
	if bank < 0 || bank > CrapsMostBank {
		return fmt.Sprintf("bank %d: 0 to %d tunar", bank, CrapsMostBank)
	}
	if top := all[len(all)-1]; top > mostWin/2 {
		return fmt.Sprintf("stake %d: an even bet on it pays more than most_win %d", top, mostWin)
	}
	return ""
}

// CrapsTables is every table, and what is wrong with the rows left out.
func (db *SQLiteDB) CrapsTables() (tables []CrapsTable, wrong []string, err error) {
	rows, err := db.Query(`SELECT npc, open, stakes, most_win, bank, table_npc FROM crapstables ORDER BY npc`)
	if err != nil {
		return nil, nil, fmt.Errorf("crapstables: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var t CrapsTable
		var stakes string
		if err := rows.Scan(&t.NPC, &t.Open, &stakes, &t.MostWin, &t.Bank, &t.Table); err != nil {
			// this row alone: the others are still a GM's to open and shut
			wrong = append(wrong, fmt.Sprintf("a row that does not read (%q): %v", t.NPC, err))
			continue
		}
		t.NPC = strings.TrimSpace(t.NPC)
		if why := CrapsTableProblem(t.NPC, stakes, t.MostWin, t.Bank); why != "" {
			wrong = append(wrong, fmt.Sprintf("%s: %s", t.NPC, why))
			continue
		}
		t.Stakes, _ = ParseDiceStakes(orElse(stakes, CrapsStakes))
		tables = append(tables, t)
	}
	return tables, wrong, rows.Err()
}

// CrapsRoundOf is the bet a character has waiting on its point, nil for none.
func (db *SQLiteDB) CrapsRoundOf(serverID uint32) (*CrapsRound, error) {
	var r CrapsRound
	err := db.QueryRow(`SELECT npc, bet, stake, point FROM crapsrounds WHERE serverid = ?`, serverID).Scan(&r.NPC, &r.Bet, &r.Stake, &r.Point)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("crapsrounds: %w", err)
	}
	return &r, nil
}

// CrapsBank is what the house of an NPC's table has left to lose, at most full:
// full where it has no row yet.
func (db *SQLiteDB) CrapsBank(npc string, full int) (int, error) {
	var held int
	err := db.QueryRow(`SELECT held FROM crapsbanks WHERE npc = ?`, npc).Scan(&held)
	if errors.Is(err, sql.ErrNoRows) {
		return full, nil
	}
	if err != nil {
		return 0, fmt.Errorf("crapsbanks: %w", err)
	}
	return max(0, min(held, full)), nil
}

// SaveCrapsRoll keeps a roll in one transaction: the purse after it, what the
// NPC's bank holds, and the bet still waiting on its point (nil: none is).
func (db *SQLiteDB) SaveCrapsRoll(serverID uint32, purse int, npc string, bank int, round *CrapsRound, at time.Time) error {
	if purse < 0 || bank < 0 {
		return fmt.Errorf("craps: purse %d of %d, bank %d of %s", purse, serverID, bank, npc)
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE characters SET tunar = ? WHERE serverid = ?`, purse, serverID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return fmt.Errorf("crapsrounds: purse of %d: %d rows changed, want 1 (%v)", serverID, n, err)
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO crapsbanks (npc, held) VALUES (?, ?)`, npc, bank); err != nil {
		return err
	}
	if round == nil {
		_, err = tx.Exec(`DELETE FROM crapsrounds WHERE serverid = ?`, serverID)
	} else {
		_, err = tx.Exec(`INSERT OR REPLACE INTO crapsrounds (serverid, npc, bet, stake, point, at) VALUES (?, ?, ?, ?, ?, ?)`,
			serverID, npc, round.Bet, round.Stake, round.Point, at.UTC().Format(time.RFC3339))
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}
