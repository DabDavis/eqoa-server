package database

// PreviewItem is a new one of the item as serverID would be given it (its view of the record, heirlooms.go, and a
// scroll's spell), held by nobody: what a quest's reward choices link (handlers/questrewardlinks.go). It reports
// false for an item there is none of.
func (s *InventoryStore) PreviewItem(serverID uint32, patternID, count int) (CharInventoryEntry, bool, error) {
	p, ok, err := s.ItemPatternByID(patternID)
	if err != nil || !ok {
		return CharInventoryEntry{}, false, err
	}
	s.db.bindSpell(&p)
	s.db.ViewPattern(serverID, &p)
	return CharInventoryEntry{StackLeft: max(count, 1), RemainHP: p.MaxHP, Charges: s.ItemCharges(patternID), EquipLoc: -1,
		Location: LocPack, Pattern: p}, true, nil
}
