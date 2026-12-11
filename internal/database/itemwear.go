package database

import "fmt"

// SetItemsRemainHP writes worn items' hit points (itemid → hit points: their
// wear in combat, entity/durability.go) in one transaction. A row the
// character no longer holds is passed over.
func (s *InventoryStore) SetItemsRemainHP(serverID uint32, hp map[int]int) error {
	if len(hp) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := `UPDATE charinventory SET remainHP = ? WHERE itemid = ? AND ` + heldOf(serverID)
	for itemID, n := range hp {
		if _, err := tx.Exec(q, append([]any{n, itemID}, heldArgsOf(serverID)...)...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RepairPackItems repairs the quoted pack rows and saves the new purse together.
// A move or a change in wear invalidates the batch before anything is charged.
func (s *InventoryStore) RepairPackItems(serverID uint32, items []CharInventoryEntry, purse int) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	update := func(query string, args ...any) error {
		res, err := tx.Exec(query, args...)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return fmt.Errorf("repair all: updated %d rows, want 1", n)
		}
		return nil
	}
	for _, item := range items {
		err := update(`UPDATE charinventory SET remainHP = ?
			WHERE serverid = ? AND location = 0 AND itemid = ? AND remainHP = ? AND patternid = ?`,
			item.Pattern.MaxHP, serverID, item.ItemID, item.RemainHP, item.Pattern.PatternID)
		if err != nil {
			return err
		}
	}
	if err := update(`UPDATE characters SET tunar = ? WHERE serverid = ?`, purse, serverID); err != nil {
		return err
	}
	return tx.Commit()
}
