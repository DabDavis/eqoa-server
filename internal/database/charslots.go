package database

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// charslots: the pack and bank records a character has bought past the
// server's own (world.slot_upgrade_prices; handlers/slotupgrade.go), and how
// many upgrades of each, which is what the next one's price goes by.
const charSlotsSchema = `CREATE TABLE IF NOT EXISTS charslots (
	serverid   INTEGER PRIMARY KEY,
	pack       INTEGER NOT NULL DEFAULT 0,
	bank       INTEGER NOT NULL DEFAULT 0,
	pack_steps INTEGER NOT NULL DEFAULT 0,
	bank_steps INTEGER NOT NULL DEFAULT 0,
	updated    TEXT NOT NULL DEFAULT ''
)`

func (db *SQLiteDB) ensureCharSlots() error {
	if _, err := db.Exec(charSlotsSchema); err != nil {
		return fmt.Errorf("charslots: %w", err)
	}
	return nil
}

// CharSlots is what a character has bought; none is the zero value.
type CharSlots struct{ Pack, Bank, PackSteps, BankSteps int }

// ErrSlotsMoved is a purchase whose character is not as it was when asked.
var ErrSlotsMoved = errors.New("the character's slots or purse changed")

// CharSlotsOf is what a character has bought.
func (db *SQLiteDB) CharSlotsOf(serverID uint32) (CharSlots, error) {
	var s CharSlots
	err := db.QueryRow(`SELECT pack, bank, pack_steps, bank_steps FROM charslots WHERE serverid = ?`, serverID).
		Scan(&s.Pack, &s.Bank, &s.PackSteps, &s.BankSteps)
	if errors.Is(err, sql.ErrNoRows) {
		return CharSlots{}, nil
	}
	return s, err
}

// BuyCharSlots saves a purchase and the purse left after it together: was is
// what the character had, next what it has now. Nothing is saved unless it
// still had was.
func (db *SQLiteDB) BuyCharSlots(serverID uint32, was, next CharSlots, purse int, at time.Time) error {
	if purse < 0 || next.Pack < was.Pack || next.Bank < was.Bank {
		return fmt.Errorf("slots %+v to %+v, purse %d", was, next, purse)
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT OR IGNORE INTO charslots (serverid) VALUES (?)`, serverID); err != nil {
		return err
	}
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`UPDATE charslots SET pack = ?, bank = ?, pack_steps = ?, bank_steps = ?, updated = ?
			WHERE serverid = ? AND pack = ? AND bank = ? AND pack_steps = ? AND bank_steps = ?`,
			[]any{next.Pack, next.Bank, next.PackSteps, next.BankSteps, at.UTC().Format(time.RFC3339),
				serverID, was.Pack, was.Bank, was.PackSteps, was.BankSteps}},
		{`UPDATE characters SET tunar = ? WHERE serverid = ?`, []any{purse, serverID}},
	} {
		res, err := tx.Exec(q.sql, q.args...)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrSlotsMoved
		}
	}
	return tx.Commit()
}
