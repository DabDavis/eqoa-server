package database

import (
	"fmt"
	"time"
)

type PathSwapTake struct {
	HandInTake
	PatternID, Location int
}

type PathSwapGive struct {
	PatternID, Count, RemainHP, Charges int
	StackID, StackWas                   int // zero StackID creates a pack row
}

type PathRewardSwap struct {
	Before CharQuest
	Picks  string
	Out    []int
	In     []int
	Order  int
	Takes  []PathSwapTake
	Gives  []PathSwapGive
	// Paid is what the switch cost, and Purse the carried tunar once it was
	// taken, saved with the rest; Paid 0: free, the purse left alone.
	Paid, Purse int
}

// SwapPathReward exchanges the book and inventory rewards, saves the choice
// and counts the respec (used when free, else paid) together. It returns the new or updated pack
// row for each give, in the order the session will display them.
func (s *InventoryStore) SwapPathReward(x PathRewardSwap, at time.Time) ([]int, error) {
	if x.Order < 0 || x.Order+len(x.In) > 252 {
		return nil, fmt.Errorf("invalid path swap spell order %d", x.Order)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	one := func(what, query string, args ...any) error {
		res, err := tx.Exec(query, args...)
		if err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("%s: %w", what, ErrEpicSwapMoved)
		}
		return nil
	}
	row := x.Before
	stamp := at.UTC().Format(time.RFC3339)
	if err := one("path choice", `UPDATE charquests SET picks = ?, updated = ? WHERE serverid = ? AND questid = ? AND step = ? AND done = ? AND picks = ?`,
		x.Picks, stamp, row.ServerID, row.QuestID, row.Step, row.Done, row.Picks); err != nil {
		return nil, err
	}
	held, hargs := s.db.accessibleItems("", row.ServerID)
	for _, item := range x.Takes {
		if item.N < 1 || item.N > item.Left {
			return nil, fmt.Errorf("invalid return count for item %d", item.ItemID)
		}
		where := ` WHERE itemid = ? AND patternid = ? AND location = ? AND equiploc < 0 AND stackleft = ? AND ` + held
		args := append([]any{item.ItemID, item.PatternID, item.Location, item.Left}, hargs...)
		if item.N == item.Left {
			if err := one("return reward", `DELETE FROM charinventory`+where, args...); err != nil {
				return nil, err
			}
			if _, err := tx.Exec(`DELETE FROM quickslots WHERE serverid = ? AND itemid = ?`, row.ServerID, item.ItemID); err != nil {
				return nil, err
			}
		} else if err := one("return part of reward", `UPDATE charinventory SET stackleft = ?`+where,
			append([]any{item.Left - item.N}, args...)...); err != nil {
			return nil, err
		}
	}
	items := make([]int, 0, len(x.Gives))
	for _, item := range x.Gives {
		id := item.StackID
		if id == 0 {
			id, err = addCharItem(tx.Exec, row.ServerID, item.PatternID, item.Count, item.RemainHP, item.Charges, LocPack)
		} else {
			err = one("add to reward stack", `UPDATE charinventory SET stackleft = stackleft + ? WHERE serverid = ? AND patternid = ?
				AND itemid = ? AND location = ? AND stackleft = ?`, item.Count, row.ServerID, item.PatternID, id, LocPack, item.StackWas)
		}
		if err != nil {
			return nil, err
		}
		items = append(items, id)
	}
	if err := swapRewardSpellRows(one, row.ServerID, x.Out, x.In, x.Order); err != nil {
		return nil, err
	}
	if x.Paid > 0 {
		if x.Purse < 0 {
			return nil, fmt.Errorf("the purse: %d", x.Purse)
		}
		if err := one("the purse", `UPDATE characters SET tunar = ? WHERE serverid = ?`, x.Purse, row.ServerID); err != nil {
			return nil, err
		}
	}
	col := "used"
	if x.Paid > 0 {
		col = "paid"
	}
	if err := one("path respec count", `INSERT INTO charresets (serverid,kind,`+col+`,updated) VALUES (?,?,1,?)
		ON CONFLICT (serverid,kind) DO UPDATE SET `+col+`=`+col+`+1,updated=excluded.updated`, row.ServerID, ResetPath, stamp); err != nil {
		return nil, err
	}
	return items, tx.Commit()
}
