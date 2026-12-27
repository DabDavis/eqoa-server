package database

import "slices"

// InventoryStore queries character inventory data (charinventory joined with itempattern).
type InventoryStore struct {
	db *SQLiteDB
}

// NewInventoryStore creates a new inventory store.
func NewInventoryStore(db *SQLiteDB) *InventoryStore {
	return &InventoryStore{db: db}
}

// CharInventoryEntry combines per-character inventory instance data with item pattern data.
type CharInventoryEntry struct {
	// Per-instance (from charinventory)
	ItemID    int // PK auto-increment, used as 'key' on wire
	StackLeft int
	RemainHP  int
	Charges   int
	EquipLoc  int // equipment slot (-1 = not equipped)
	Location  int // LocPack (worn and carried), LocBank; LocPackKept, LocBankKept never read here (itemlists.go)
	ListNum   int
	// AuraTag is the copy's own tag (instanceaura.tag, "Virtuous": shown as
	// "Aura: Virtuous" at the head of its description), "" none; set as a
	// copy is read (tagRows), carried by every copy of the entry.
	AuraTag string
	// Pattern data (from itempattern)
	Pattern ItemPatternRecord
}

// HoldsStack lets a stack already over its record's maxstack keep its count
// and move whole. A limit brought down leaves the stacks held over it, and the
// client keeps of a new record no more than the maxstack sent with it
// (VIItemList::AddItem 0x00BBD130), so one is sent and moved with its own count
// as its maxstack (petition 7349: mailed potions "pack is full"). No other of
// the item stacks onto it past the record's: what comes in is judged by its
// own.
func (p *ItemPatternRecord) HoldsStack(n int) {
	if n > 1 && n > p.MaxStack {
		p.MaxStack = n
	}
}

// GetCharacterItems returns all inventory+bank items for a character, joined with patterns:
// the pack (LocPack) and the bank (LocBank), never the rows kept for a larger client
// (LocPackKept, LocBankKept: itemlists.go), which nothing in the game may reach.
func (s *InventoryStore) GetCharacterItems(serverID uint32) ([]CharInventoryEntry, error) {
	// with the account bank, the pack's rows and the account's bank (accountbank.go)
	held, args := s.db.accessibleItems("c.", serverID)
	return s.itemsWhere(serverID, held, args)
}

// GetPackItems is GetCharacterItems' pack rows alone (location 0: worn and
// carried), in its order: no bank, so no account bank's rows to read and view.
// For what reads only the pack and asks often (a swing's hands, at each
// target: handlers/combat.go's swingOf).
func (s *InventoryStore) GetPackItems(serverID uint32) ([]CharInventoryEntry, error) {
	return s.itemsWhere(serverID, `c.serverid = ? AND c.location = 0`, []any{serverID})
}

// handRowsWhere is the pack rows a swing reads (HandRows).
const handRowsWhere = `c.serverid = ? AND c.location = 0
	AND (c.equiploc BETWEEN 14 AND 20 OR p.equipslot = -1 AND p.unk3 <> 0)`

var handTables = []*tableVersion{itemPatternRows}

// HandRows is the rows of the character's pack a swing reads, in GetPackItems'
// order: what its hands hold (equip slots 14 to 20: weapons, shield, held
// items) and what may be ammunition (entity.IsAmmo: a kind, never worn). A
// client asks for a new target every few seconds, and each reads them, so they
// are kept until the pack changes (kept.go). The caller's own copy.
func (s *InventoryStore) HandRows(serverID uint32) ([]CharInventoryEntry, error) {
	rows, err := s.db.hands.get(s.db, &invVersions, handTables, serverID, func() ([]CharInventoryEntry, error) {
		return s.readItems(handRowsWhere, []any{serverID})
	})
	if err != nil {
		return nil, err
	}
	rows = slices.Clone(rows)
	s.viewItems(serverID, rows)
	return rows, nil
}

// itemsWhere is GetCharacterItems' read of the rows cond (on charinventory c)
// takes, serverID's view of their records.
func (s *InventoryStore) itemsWhere(serverID uint32, cond string, args []any) ([]CharInventoryEntry, error) {
	items, err := s.readItems(cond, args)
	if err == nil {
		s.viewItems(serverID, items)
	}
	return items, err
}

// readItems reads itemsWhere's rows as the database holds them.
func (s *InventoryStore) readItems(cond string, args []any) ([]CharInventoryEntry, error) {
	order := `c.location, c.listnumber`
	if AccountBankOn() {
		order += `, c.itemid`
	}
	rows, err := s.db.Query(`
		SELECT c.itemid, c.stackleft, c.remainHP, c.remaincharge, c.equiploc, c.location, c.listnumber,
			p.patternid, p.itemcost, p.unk1, p.itemicon, p.unk2, p.equipslot, p.unk3,
			p.trade, p.rent, p.unk4, p.attacktype, p.weapondamage, p.unk5,
			p.levelreq, p.maxstack, p.maxhp, p.duration, p.classuse, p.raceuse,
			p.procanim, p.lore, p.unk6, p.craft, p.itemname, p.itemdesc, p.model, p.color,
			p.str, p.sta, p.agi, p.wis, p.dex, p.cha, p.intelligence,
			p.HPMAX, p.POWMAX, p.PoT, p.HoT, p.AC, p.PR, p.DR, p.FR, p.CR, p.LR, p.AR
		FROM charinventory c
		JOIN itempattern p ON c.patternid = p.patternid
		WHERE `+cond+`
		ORDER BY `+order, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []CharInventoryEntry
	for rows.Next() {
		var e CharInventoryEntry
		err := rows.Scan(
			&e.ItemID, &e.StackLeft, &e.RemainHP, &e.Charges, &e.EquipLoc, &e.Location, &e.ListNum,
			&e.Pattern.PatternID, &e.Pattern.ItemCost, &e.Pattern.Unk1, &e.Pattern.ItemIcon,
			&e.Pattern.Unk2, &e.Pattern.EquipSlot, &e.Pattern.Unk3,
			&e.Pattern.Trade, &e.Pattern.Rent, &e.Pattern.Unk4,
			&e.Pattern.AttackType, &e.Pattern.WeaponDamage, &e.Pattern.Unk5,
			&e.Pattern.LevelReq, &e.Pattern.MaxStack, &e.Pattern.MaxHP, &e.Pattern.Duration,
			&e.Pattern.ClassUse, &e.Pattern.RaceUse, &e.Pattern.ProcAnim,
			&e.Pattern.Lore, &e.Pattern.Unk6, &e.Pattern.Craft,
			&e.Pattern.ItemName, &e.Pattern.ItemDesc, &e.Pattern.Model, &e.Pattern.Color,
			&e.Pattern.Str, &e.Pattern.Sta, &e.Pattern.Agi, &e.Pattern.Wis,
			&e.Pattern.Dex, &e.Pattern.Cha, &e.Pattern.Intelligence,
			&e.Pattern.HPMAX, &e.Pattern.POWMAX, &e.Pattern.PoT, &e.Pattern.HoT, &e.Pattern.AC,
			&e.Pattern.PR, &e.Pattern.DR, &e.Pattern.FR, &e.Pattern.CR, &e.Pattern.LR, &e.Pattern.AR,
		)
		if err != nil {
			return nil, err
		}
		items = append(items, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}

// viewItems makes rows as read the character's own view of its items.
func (s *InventoryStore) viewItems(serverID uint32, items []CharInventoryEntry) {
	for i := range items {
		s.db.bindSpell(&items[i].Pattern)
		s.db.ViewPattern(serverID, &items[i].Pattern) // heirlooms.go: the character's own view
		items[i].Pattern.HoldsStack(items[i].StackLeft)
	}
	tagRows(items) // each copy's own tag (instanceaura.go)
}

// HandInRows is the character's pack rows (LocPack) in GetCharacterItems's
// order, with only what a hand-in's count reads: ItemID, StackLeft, EquipLoc,
// Location, ListNum and Pattern.PatternID (no record's other columns, no
// heirloom view, no copy's tag: neither changes a record or a count). The
// quest marks' passes read it for each player every second
// (handlers/questpass.go).
func (s *InventoryStore) HandInRows(serverID uint32) ([]CharInventoryEntry, error) {
	order := `c.listnumber`
	if AccountBankOn() {
		order += `, c.itemid`
	}
	rows, err := s.db.Query(`
		SELECT c.itemid, c.stackleft, c.equiploc, c.location, c.listnumber, p.patternid
		FROM charinventory c
		JOIN itempattern p ON c.patternid = p.patternid
		WHERE c.serverid = ? AND c.location = 0
		ORDER BY `+order, serverID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []CharInventoryEntry
	for rows.Next() {
		var e CharInventoryEntry
		if err := rows.Scan(&e.ItemID, &e.StackLeft, &e.EquipLoc, &e.Location, &e.ListNum, &e.Pattern.PatternID); err != nil {
			return nil, err
		}
		items = append(items, e)
	}
	return items, rows.Err()
}

// SetEquipLoc moves an item to an equipment slot, or to -1 to unequip it.
// SetInventoryOrder keeps the order of a character's pack (location 0) as the
// client's list holds it after the item menu's Arrange (0x003D): the rows of
// itemIDs first, in that order, then every other row of the pack in its old
// order, numbered from 0 (listnumber, which GetCharacterItems orders by, so
// the next MemoryDump lists them so). Scoped by serverID: an itemid not the
// character's is passed over.
func (s *InventoryStore) SetInventoryOrder(serverID uint32, itemIDs []int) error {
	rows, err := s.db.Query(`SELECT itemid FROM charinventory WHERE serverid = ? AND location = 0 ORDER BY listnumber, itemid`, serverID)
	if err != nil {
		return err
	}
	var all []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		all = append(all, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	have := make(map[int]bool, len(all))
	for _, id := range all {
		have[id] = true
	}
	order := make([]int, 0, len(all))
	placed := make(map[int]bool, len(all))
	for _, id := range itemIDs {
		if have[id] && !placed[id] {
			order = append(order, id)
			placed[id] = true
		}
	}
	for _, id := range all {
		if !placed[id] {
			order = append(order, id)
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, id := range order {
		if _, err := tx.Exec(`UPDATE charinventory SET listnumber = ? WHERE itemid = ? AND serverid = ? AND location = 0`, i, id, serverID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Scoped by serverID as well as itemid so a bad key cannot touch another
// character's inventory.
func (s *InventoryStore) SetEquipLoc(serverID uint32, itemID int, equipLoc int) error {
	_, err := s.db.Exec(
		`UPDATE charinventory SET equiploc = ? WHERE itemid = ? AND `+heldOf(serverID),
		append([]any{equipLoc, itemID}, heldArgsOf(serverID)...)...)
	return err
}
