package database

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
)

// shop.go — what the merchant, bank and blacksmith windows read and write:
// an NPC's catalog (npcitem), single inventory rows, and the purse.

// itemPatternColumns is the itempattern half of every item row read here, in
// the order scanItemRow scans it.
const itemPatternColumns = `
	p.patternid, p.itemcost, p.unk1, p.itemicon, p.unk2, p.equipslot, p.unk3,
	p.trade, p.rent, p.unk4, p.attacktype, p.weapondamage, p.unk5,
	p.levelreq, p.maxstack, p.maxhp, p.duration, p.classuse, p.raceuse,
	p.procanim, p.lore, p.unk6, p.craft, p.itemname, p.itemdesc, p.model, p.color,
	p.str, p.sta, p.agi, p.wis, p.dex, p.cha, p.intelligence,
	p.HPMAX, p.POWMAX, p.PoT, p.HoT, p.AC, p.PR, p.DR, p.FR, p.CR, p.LR, p.AR`

// scanItemRow scans the instance columns (itemid, stackleft, remainHP,
// remaincharge, equiploc, location, listnumber) and then itemPatternColumns.
func scanItemRow(scan func(...any) error) (CharInventoryEntry, error) {
	var e CharInventoryEntry
	err := scan(append([]any{
		&e.ItemID, &e.StackLeft, &e.RemainHP, &e.Charges, &e.EquipLoc, &e.Location, &e.ListNum,
	}, patternDest(&e.Pattern)...)...)
	return e, err
}

// patternDest is where itemPatternColumns scan to, in their order.
func patternDest(p *ItemPatternRecord) []any {
	return []any{
		&p.PatternID, &p.ItemCost, &p.Unk1, &p.ItemIcon,
		&p.Unk2, &p.EquipSlot, &p.Unk3,
		&p.Trade, &p.Rent, &p.Unk4,
		&p.AttackType, &p.WeaponDamage, &p.Unk5,
		&p.LevelReq, &p.MaxStack, &p.MaxHP, &p.Duration,
		&p.ClassUse, &p.RaceUse, &p.ProcAnim,
		&p.Lore, &p.Unk6, &p.Craft,
		&p.ItemName, &p.ItemDesc, &p.Model, &p.Color,
		&p.Str, &p.Sta, &p.Agi, &p.Wis,
		&p.Dex, &p.Cha, &p.Intelligence,
		&p.HPMAX, &p.POWMAX, &p.PoT, &p.HoT, &p.AC,
		&p.PR, &p.DR, &p.FR, &p.CR, &p.LR, &p.AR,
	}
}

// readNPCItems reads GetNPCItems' rows (lootkept.go).
func (s *InventoryStore) readNPCItems(npcID int) ([]CharInventoryEntry, error) {
	rows, err := s.db.Query(`
		SELECT n.itemid, n.stackleft, n.remainHP, n.remaincharge, n.equiploc, n.location, n.listnumber,
		`+itemPatternColumns+`
		FROM npcitem n
		JOIN itempattern p ON n.patternid = p.patternid
		WHERE n.npcid = ?
		ORDER BY n.listnumber, n.itemid
	`, npcID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []CharInventoryEntry
	for rows.Next() {
		e, err := scanItemRow(rows.Scan)
		if err != nil {
			return nil, err
		}
		s.db.bindSpell(&e.Pattern)
		items = append(items, e)
	}
	return items, rows.Err()
}

// GetCharItem returns one of a character's item rows with its pattern: one in its
// pack or its bank, never one kept for a larger client (itemlists.go).
func (s *InventoryStore) GetCharItem(serverID uint32, itemID int) (CharInventoryEntry, error) {
	held, args := s.db.accessibleItems("c.", serverID)
	row := s.db.QueryRow(`
		SELECT c.itemid, c.stackleft, c.remainHP, c.remaincharge, c.equiploc, c.location, c.listnumber,
		`+itemPatternColumns+`
		FROM charinventory c
		JOIN itempattern p ON c.patternid = p.patternid
		WHERE c.itemid = ? AND `+held, append([]any{itemID}, args...)...)
	e, err := scanItemRow(row.Scan)
	if err == sql.ErrNoRows {
		return e, fmt.Errorf("character %d has no item %d", serverID, itemID)
	}
	if err == nil {
		s.db.bindSpell(&e.Pattern)
		s.db.ViewPattern(serverID, &e.Pattern) // heirlooms.go: the character's own view
		e.Pattern.HoldsStack(e.StackLeft)
		e.AuraTag = InstanceTag(e.ItemID) // the copy's own tag (instanceaura.go)
	}
	return e, err
}

// AddCharItem gives a character a new item row at the end of the list at
// location (0 the inventory, 1 the bank), unequipped, and returns its itemid.
func (s *InventoryStore) AddCharItem(serverID uint32, patternID, stack, remainHP, charges, location int) (int, error) {
	if charges == 0 {
		charges = s.ItemCharges(patternID) // a new one holds them all
	}
	return addCharItem(s.db.Exec, serverID, patternID, stack, remainHP, charges, location)
}

func addCharItem(exec func(string, ...any) (sql.Result, error), serverID uint32, patternID, stack, remainHP, charges, location int) (int, error) {
	next, nargs := nextListSQL(serverID, location) // the account bank's end (accountbank.go)
	res, err := exec(`
		INSERT INTO charinventory (serverid, stackleft, remainHP, remaincharge, patternid, equiploc, location, listnumber)
		VALUES (?, ?, ?, ?, ?, -1, ?, `+next+`)
	`, append([]any{serverID, stack, remainHP, charges, patternID, location}, nargs...)...)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	return int(id), err
}

// TakeItems takes n off a row's stack, the row with its last (its quick slot
// too). It counts from the stack the row holds now; one that holds fewer is an
// error and stays as it is. Scoped by serverID as SetEquipLoc is, and like
// every change here to a row in the pack or the bank, never to one kept for a
// larger client (itemlists.go): that is an error, as a row not there is.
func (s *InventoryStore) TakeItems(serverID uint32, itemID, n int) error {
	if n < 1 {
		return fmt.Errorf("taking %d of item %d", n, itemID)
	}
	held, args := s.db.accessibleItems("", serverID)
	res, err := s.db.Exec(`UPDATE charinventory SET stackleft = stackleft - ?, remaincharge =
		CASE WHEN patternid = ? AND stackleft = 2 AND ? = 1 THEN remaincharge % 10 ELSE remaincharge END
		WHERE itemid = ? AND stackleft > ? AND `+held, append([]any{n, DrunkUncleProtection, n, itemID, n}, args...)...)
	if err != nil {
		return err
	}
	if some, err := res.RowsAffected(); err != nil || some == 1 {
		return err
	}
	// a row of 0 is one item (GetCharItem's readers count it so)
	if err := s.execOne(`DELETE FROM charinventory WHERE itemid = ? AND MAX(stackleft, 1) = ? AND `+held,
		append([]any{itemID, n}, args...)...); err != nil {
		return fmt.Errorf("taking %d of item %d: %w", n, itemID, err)
	}
	return s.dropQuickSlot(serverID, itemID)
}

// AddToStack puts n more onto a row's stack, scoped as TakeItems is.
func (s *InventoryStore) AddToStack(serverID uint32, itemID, n int) error {
	if n < 1 {
		return fmt.Errorf("adding %d to item %d", n, itemID)
	}
	held, args := s.db.accessibleItems("", serverID)
	return s.execOne(`UPDATE charinventory SET stackleft = stackleft + ? WHERE itemid = ? AND `+held,
		append([]any{n, itemID}, args...)...)
}

// ItemCharges is how many uses a new one of the item holds (itemeffect.charges),
// Ordinary stacks take uses off their quantity. Giblet's two-copy stacks
// retain each copy's charges.
func (s *InventoryStore) ItemCharges(patternID int) int {
	var n int
	if err := s.db.QueryRow(`SELECT e.charges FROM itemeffect e JOIN itempattern p ON p.patternid = e.patternid
		WHERE e.patternid = ? AND (p.maxstack < 2 OR (p.maxstack = 2 AND ?))`,
		patternID, isGibletReward(patternID)).Scan(&n); err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			log.Printf("Items: record %d's charges: %v", patternID, err)
		}
		return 0
	}
	return n
}

// SetItemCharges sets a row's charges left (a use).
func (s *InventoryStore) SetItemCharges(serverID uint32, itemID, charges int) error {
	return s.execOne(`UPDATE charinventory SET remaincharge = ? WHERE itemid = ? AND `+heldOf(serverID),
		append([]any{charges, itemID}, heldArgsOf(serverID)...)...)
}

// SetItemRemainHP sets a row's condition (a repair).
func (s *InventoryStore) SetItemRemainHP(serverID uint32, itemID, hp int) error {
	return s.execOne(`UPDATE charinventory SET remainHP = ? WHERE itemid = ? AND `+heldOf(serverID),
		append([]any{hp, itemID}, heldArgsOf(serverID)...)...)
}

// DeleteCharItem removes a row (sold, or the last of a stack moved).
func (s *InventoryStore) DeleteCharItem(serverID uint32, itemID int) error {
	held, args := s.db.accessibleItems("", serverID)
	if err := s.execOne(`DELETE FROM charinventory WHERE itemid = ? AND `+held,
		append([]any{itemID}, args...)...); err != nil {
		return err
	}
	return s.dropQuickSlot(serverID, itemID)
}

// MoveCharItem moves a row to the end of the list at location, unequipped
// (an item crosses between the inventory and the bank whole) and off its
// quick slot.
//
// With the account bank the row becomes the character's as it moves (one out of
// the account's bank is the withdrawer's), and one into the bank goes at the end
// of the account's (accountbank.go).
func (s *InventoryStore) MoveCharItem(serverID uint32, itemID, location int) error {
	next, nargs := nextListSQL(serverID, location)
	held, hargs := s.db.accessibleItems("", serverID)
	args := append([]any{location, serverID}, nargs...)
	args = append(append(args, itemID), hargs...)
	if err := s.execOne(`
		UPDATE charinventory SET location = ?, equiploc = -1, serverid = ?,
			listnumber = `+next+`
		WHERE itemid = ? AND `+held, args...); err != nil {
		return err
	}
	return s.dropQuickSlot(serverID, itemID)
}

// SetPurse stores a character's purse alone (characters.tunar).
func (s *InventoryStore) SetPurse(serverID uint32, tunar int) error {
	return s.execOne(`UPDATE characters SET tunar = ? WHERE serverid = ?`, tunar, serverID)
}

// PurseOf is a character's purse as its row holds it.
func (s *InventoryStore) PurseOf(serverID uint32) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COALESCE(tunar, 0) FROM characters WHERE serverid = ?`, serverID).Scan(&n)
	return n, err
}

// SetTunar stores a character's purse and bank tunar.
func (s *InventoryStore) SetTunar(serverID uint32, tunar, bankTunar int) error {
	if !personalBank(s.db, serverID) {
		// the bank is the account's (accountbank.go): both rows or neither
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := execInventoryRow(tx.Exec, `UPDATE characters SET tunar = ? WHERE serverid = ?`, tunar, serverID); err != nil {
			return err
		}
		if ok, err := setBankTunarTx(tx, serverID, bankTunar); err != nil {
			return err
		} else if !ok {
			return fmt.Errorf("character %d has no account's bank", serverID)
		}
		return tx.Commit()
	}
	return s.execOne(`UPDATE characters SET tunar = ?, bankTunar = ? WHERE serverid = ?`,
		tunar, bankTunar, serverID)
}

// execOne runs an UPDATE or DELETE that must touch exactly one row.
func (s *InventoryStore) execOne(query string, args ...any) error {
	return execInventoryRow(s.db.Exec, query, args...)
}

func execInventoryRow(exec func(string, ...any) (sql.Result, error), query string, args ...any) error {
	res, err := exec(query, args...)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n != 1 {
		return fmt.Errorf("%d rows changed, want 1", n)
	}
	return nil
}
