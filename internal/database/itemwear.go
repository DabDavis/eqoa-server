package database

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
