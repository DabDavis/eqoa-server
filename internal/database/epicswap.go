package database

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// epicswap.go — a level 60 epic's ability changed for another of its pick at
// a rehabilitator (handlers/rehabepic.go): the book, the quest's kept pick,
// the count and what it cost, in one transaction.

// RoseOfRenewal is the rose of renewal's item (itempattern), the disc's own
// record: what pays for a swap of a level 60 epic's ability once the free
// ones are used. It is not the Rose of Rehabilitation (rehab.go), which pays
// for nothing since every path is free.
const RoseOfRenewal = 1001

// EpicPay is how a swap of a level 60 epic's ability is paid for.
type EpicPay int

const (
	EpicPayFree  EpicPay = iota // a free swap used
	EpicPayRose                 // a rose of renewal carried in the pack
	EpicPayTunar                // tunar from the purse
)

// EpicSwap is one swap of a level 60 epic's ability, as it was planned.
type EpicSwap struct {
	Out, In []int // spells out of the book, and into it
	Order   int   // the first display index In take, once Out are gone
	QuestID int
	// PicksWas is the quest row's picks as the swap was planned, Picks as it
	// leaves them
	PicksWas, Picks string
	Pay             EpicPay
	// Free is how many free swaps every character has (EpicPayFree: refused
	// when the character has none left, what a GM gave it counted)
	Free   int
	RoseID int // EpicPayRose: the rose's row, unworn in the pack
	Purse  int // EpicPayTunar: the purse once the price is taken
}

// ErrEpicSwapMoved is a swap whose book, pick, free count or rose is no
// longer as it was planned: nothing was changed.
var ErrEpicSwapMoved = errors.New("the swap is no longer as it was planned")

// SwapEpicAbility does a swap: the spells, the pick, the count and the cost
// all at once, or none of them. Every row is checked to be as it was planned
// (ErrEpicSwapMoved).
func (db *SQLiteDB) SwapEpicAbility(serverID uint32, x EpicSwap, at time.Time) error {
	if x.Order < 0 || x.Order+len(x.In) > 252 {
		return fmt.Errorf("%d spells from display index %d: the book ends at 252", len(x.In), x.Order)
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// one runs a write that has to change a row
	one := func(what, query string, args ...any) error {
		res, err := tx.Exec(query, args...)
		if err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
		if n < 1 {
			return fmt.Errorf("%s: %w", what, ErrEpicSwapMoved)
		}
		return nil
	}
	if err := swapRewardSpellRows(one, serverID, x.Out, x.In, x.Order); err != nil {
		return err
	}
	if err := one("the pick", `UPDATE charquests SET picks = ? WHERE serverid = ? AND questid = ? AND picks = ?`,
		x.Picks, serverID, x.QuestID, x.PicksWas); err != nil {
		return err
	}
	col := "paid"
	switch x.Pay {
	case EpicPayFree:
		col = "used"
		var used, bonus int
		err := tx.QueryRow(`SELECT used, bonus FROM charresets WHERE serverid = ? AND kind = ?`, serverID, ResetEpic).Scan(&used, &bonus)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("the free swaps: %w", err)
		}
		if (CharReset{Used: used, Bonus: bonus}).Left(x.Free) < 1 {
			return fmt.Errorf("the free swaps: %w", ErrEpicSwapMoved)
		}
	case EpicPayRose:
		// one of the row: the record does not stack, but a GM could make it
		const held = ` WHERE itemid = ? AND serverid = ? AND patternid = ? AND location = ? AND equiploc < 0`
		args := []any{x.RoseID, serverID, RoseOfRenewal, LocPack}
		if err := one("the rose", `UPDATE charinventory SET stackleft = stackleft - 1`+held+` AND stackleft >= 1`, args...); err != nil {
			return err
		}
		res, err := tx.Exec(`DELETE FROM charinventory`+held+` AND stackleft = 0`, args...)
		if err != nil {
			return fmt.Errorf("the rose: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil {
			return fmt.Errorf("the rose: %w", err)
		} else if n > 0 {
			if _, err := tx.Exec(`DELETE FROM quickslots WHERE serverid = ? AND itemid = ?`, serverID, x.RoseID); err != nil {
				return fmt.Errorf("the rose's quick slot: %w", err)
			}
		}
	case EpicPayTunar:
		if x.Purse < 0 {
			return fmt.Errorf("the purse: %d", x.Purse)
		}
		if err := one("the purse", `UPDATE characters SET tunar = ? WHERE serverid = ?`, x.Purse, serverID); err != nil {
			return err
		}
	default:
		return fmt.Errorf("no such payment: %d", x.Pay)
	}
	if err := one("the count", `INSERT INTO charresets (serverid, kind, `+col+`, updated) VALUES (?, ?, 1, ?)
		ON CONFLICT (serverid, kind) DO UPDATE SET `+col+` = `+col+` + 1, updated = excluded.updated`,
		serverID, ResetEpic, at.UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	return tx.Commit()
}

func swapRewardSpellRows(one func(string, string, ...any) error, serverID uint32, out, in []int, order int) error {
	for _, id := range out {
		if err := one(fmt.Sprintf("spell %d out", id), `DELETE FROM spells WHERE serverid = ? AND spellid = ?`, serverID, id); err != nil {
			return err
		}
	}
	for i, id := range in {
		if err := one(fmt.Sprintf("spell %d in", id), `INSERT INTO spells (serverid, spellid, addedorder, onHotBar, whereonBar, unk1, showhide)
			SELECT ?, ?, ?, 0, -1, 0, -1 WHERE NOT EXISTS (SELECT 1 FROM spells WHERE serverid = ? AND spellid = ?)`,
			serverID, id, order+i, serverID, id); err != nil {
			return err
		}
	}
	return nil
}
