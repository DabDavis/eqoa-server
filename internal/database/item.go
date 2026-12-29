package database

import (
	"database/sql"
	"slices"
	"strings"
)

// ItemPatternRecord represents a row from the itempattern table.
// All 44+2 columns from the schema (patternid through fish).
type ItemPatternRecord struct {
	PatternID    int
	ItemCost     int
	Unk1         int
	ItemIcon     int64
	Unk2         int
	EquipSlot    int
	Unk3         int
	Trade        int
	Rent         int
	Unk4         int
	AttackType   int
	WeaponDamage int
	Unk5         int
	LevelReq     int
	MaxStack     int
	MaxHP        int
	Duration     int
	ClassUse     int
	RaceUse      int
	ProcAnim     int
	Lore         int
	Unk6         int
	Craft        int
	ItemName     string
	ItemDesc     string
	Model        int64
	Color        int64
	// Stat columns (nullable in schema)
	Str          *int
	Sta          *int
	Agi          *int
	Wis          *int
	Dex          *int
	Cha          *int
	Intelligence *int
	HPMAX        *int
	POWMAX       *int
	PoT          *int
	HoT          *int
	AC           *int
	PR           *int
	DR           *int
	FR           *int
	CR           *int
	LR           *int
	AR           *int
	WeaponProc   *int
	Fish         *int
	// ProcName and ProcDesc are the weapon whose proc the record carries
	// when not its own: an heirloom from its epic's level (handlers/heirloom.go)
	// carries its epic's (entity.WeaponProcOf reads a proc by a weapon's name,
	// else its description). Never a column; empty: the record's own.
	ProcName, ProcDesc string
}

// ProcSource is the name and description a weapon's proc is read by: the
// weapon it carries the proc of (ProcName), else its own.
func (p *ItemPatternRecord) ProcSource() (name, desc string) {
	if p.ProcName != "" {
		return p.ProcName, p.ProcDesc
	}
	return p.ItemName, p.ItemDesc
}

// CLIENT's item type, VIItem +0x4C, itempattern.procanim (Return Home's import
// named the column; it is no animation and no proc). What CLIENT does with it:
// VIInfoText::IsUsable (2, 5, 7, 8: the HUD's usable items menu lists it, with
// Use), VIWndItemMenu::AssignSlot (2 goes on quick slot 1 or 2, 7 on slot 3),
// VIWndGame::SetMenu0310Item (5's menu has no Prepare), VIInfoText::IsCharged
// (8 is never "charged"), and any type but 0 shows the race, class and level
// lines in an item's info as a worn item's do.
const (
	ItemTypePlain     = 0
	ItemTypeUsable    = 2 // food, drink, potions: quick slots 1-2
	ItemTypeNoPrepare = 5
	ItemTypeGem       = 7 // the fang, the portals, the rock: quick slot 3 (and the live client's 4th)
	ItemTypeUsable8   = 8
)

// ItemTypeWord is one item type the panel names (gmweb's catalog).
type ItemTypeWord struct {
	Value      int
	Name, Help string
}

// ItemTypeWords are the item types CLIENT acts on (ItemType* above). Any
// other value is no type CLIENT names: it acts as a type but 0 does (the
// info's race, class and level lines) and nothing more.
var ItemTypeWords = []ItemTypeWord{
	{ItemTypePlain, "Plain", "no use: equipment, loot, tokens"},
	{ItemTypeUsable, "Usable: food, drink, potion", "listed with Use; Prepare puts it on quick slot 1 or 2"},
	{ItemTypeNoPrepare, "Usable, no quick slot", "listed with Use; its menu has no Prepare"},
	{ItemTypeGem, "Usable: gem / clicky", "listed with Use; Prepare puts it on quick slot 3 (the fang, the portals)"},
	{ItemTypeUsable8, "Usable (8)", "listed with Use; never counted as charged (VIInfoText::IsCharged)"},
}

// ItemPatternStore queries the itempattern table.
type ItemPatternStore struct {
	db *SQLiteDB
}

// NewItemPatternStore creates a new item pattern store.
func NewItemPatternStore(db *SQLiteDB) *ItemPatternStore {
	return &ItemPatternStore{db: db}
}

// GetItemPattern retrieves an item pattern by patternid.
func (s *ItemPatternStore) GetItemPattern(patternID int) (*ItemPatternRecord, error) {
	row := s.db.QueryRow(`
		SELECT patternid, itemcost, unk1, itemicon, unk2, equipslot, unk3,
			trade, rent, unk4, attacktype, weapondamage, unk5,
			levelreq, maxstack, maxhp, duration, classuse, raceuse,
			procanim, lore, unk6, craft, itemname, itemdesc, model, color,
			str, sta, agi, wis, dex, cha, intelligence,
			HPMAX, POWMAX, PoT, HoT, AC, PR, DR, FR, CR, LR, AR,
			weaponproc, fish
		FROM itempattern WHERE patternid = ?
	`, patternID)

	var i ItemPatternRecord
	err := row.Scan(
		&i.PatternID, &i.ItemCost, &i.Unk1, &i.ItemIcon, &i.Unk2,
		&i.EquipSlot, &i.Unk3, &i.Trade, &i.Rent, &i.Unk4,
		&i.AttackType, &i.WeaponDamage, &i.Unk5,
		&i.LevelReq, &i.MaxStack, &i.MaxHP, &i.Duration,
		&i.ClassUse, &i.RaceUse, &i.ProcAnim, &i.Lore, &i.Unk6, &i.Craft,
		&i.ItemName, &i.ItemDesc, &i.Model, &i.Color,
		&i.Str, &i.Sta, &i.Agi, &i.Wis, &i.Dex, &i.Cha, &i.Intelligence,
		&i.HPMAX, &i.POWMAX, &i.PoT, &i.HoT, &i.AC,
		&i.PR, &i.DR, &i.FR, &i.CR, &i.LR, &i.AR,
		&i.WeaponProc, &i.Fish,
	)
	if err != nil {
		return nil, err
	}
	s.db.bindSpell(&i)
	return &i, nil
}

// ItemLabel is an item record's name and the slot it is worn in.
type ItemLabel struct {
	Name      string
	EquipSlot int
}

// ItemLabels is every item record's label by patternid, in one read: for what
// names thousands of them at a time (the quests' words, when they are read).
func (s *ItemPatternStore) ItemLabels() (map[int]ItemLabel, error) {
	rows, err := s.db.Query(`SELECT patternid, itemname, equipslot FROM itempattern`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]ItemLabel{}
	for rows.Next() {
		var id int
		var l ItemLabel
		if err := rows.Scan(&id, &l.Name, &l.EquipSlot); err != nil {
			return nil, err
		}
		out[id] = l
	}
	return out, rows.Err()
}

// UpsertItemPattern inserts or replaces an item pattern by patternid.
func (s *ItemPatternStore) UpsertItemPattern(r *ItemPatternRecord) error {
	return UpsertItemPattern(s.db, r)
}

// UpsertItemPattern writes a pattern using the caller's connection or transaction.
func UpsertItemPattern(db execer, r *ItemPatternRecord) error {
	_, err := db.Exec(`
		INSERT OR REPLACE INTO itempattern (
			patternid, itemcost, unk1, itemicon, unk2, equipslot, unk3,
			trade, rent, unk4, attacktype, weapondamage, unk5,
			levelreq, maxstack, maxhp, duration, classuse, raceuse,
			procanim, lore, unk6, craft, itemname, itemdesc, model, color,
			str, sta, agi, wis, dex, cha, intelligence,
			HPMAX, POWMAX, PoT, HoT, AC, PR, DR, FR, CR, LR, AR,
			weaponproc, fish
		) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
	`,
		r.PatternID, r.ItemCost, r.Unk1, r.ItemIcon, r.Unk2,
		r.EquipSlot, r.Unk3, r.Trade, r.Rent, r.Unk4,
		r.AttackType, r.WeaponDamage, r.Unk5,
		r.LevelReq, r.MaxStack, r.MaxHP, r.Duration,
		r.ClassUse, r.RaceUse, r.ProcAnim, r.Lore, r.Unk6, r.Craft,
		r.ItemName, r.ItemDesc, r.Model, r.Color,
		r.Str, r.Sta, r.Agi, r.Wis, r.Dex, r.Cha, r.Intelligence,
		r.HPMAX, r.POWMAX, r.PoT, r.HoT, r.AC,
		r.PR, r.DR, r.FR, r.CR, r.LR, r.AR,
		r.WeaponProc, r.Fish,
	)
	return err
}

// Count returns the total number of item patterns.
func (s *ItemPatternStore) Count() (int, error) {
	var count int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM itempattern`).Scan(&count)
	return count, err
}

// allGameRaces is the game's own races: 0 to 9, a mask of all of them 1023.
const allGameRaces = 10

// WearablePatterns is every item of the wear slots given that a character of
// class and race may wear at level, as CLIENT's VIPlayer::CanUse judges it:
// its class's bit in classuse (1 << class), its race's in raceuse (1 <<
// race), and levelreq at most the level. In patternid order. An Ascended record
// (ascended.go) is none of them: what is made of these (the heirlooms' figures,
// the balance's kits) is the regular items', and a tuned boss's drop a tenth
// above them would set every heirloom of its role a tenth higher.
func (s *InventoryStore) WearablePatterns(class, race, level int, wear []int) ([]ItemPatternRecord, error) {
	if len(wear) == 0 || class < 0 || class > 30 || race < 0 || race > 30 {
		return nil, nil
	}
	in := "?" + strings.Repeat(", ?", len(wear)-1)
	args := []any{1 << class, 1 << race, level}
	for _, w := range wear {
		args = append(args, w)
	}
	// a race past the game's ten (the froglok's 10) is in a mask naming all ten,
	// the data's "every race" (1023), as handlers.raceUseForWire tells clients:
	// else the froglok's heirlooms and template came from the few items whose
	// mask has its bit
	races := `(raceuse & ?) != 0`
	if race >= allGameRaces {
		races = `((raceuse & ?) != 0 OR (raceuse & 1023) = 1023)`
	}
	rows, err := s.db.Query(`
		SELECT patternid, itemcost, unk1, itemicon, unk2, equipslot, unk3,
			trade, rent, unk4, attacktype, weapondamage, unk5,
			levelreq, maxstack, maxhp, duration, classuse, raceuse,
			procanim, lore, unk6, craft, itemname, itemdesc, model, color,
			str, sta, agi, wis, dex, cha, intelligence,
			HPMAX, POWMAX, PoT, HoT, AC, PR, DR, FR, CR, LR, AR,
			weaponproc, fish
		FROM itempattern
		WHERE (classuse & ?) != 0 AND `+races+` AND levelreq <= ? AND equipslot IN (`+in+`)
			AND patternid NOT IN (SELECT patternid FROM itemascended)
		ORDER BY patternid`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanWearable(rows)
}

// scanWearable reads WearablePatterns' and WearablePool's columns.
func scanWearable(rows *sql.Rows) ([]ItemPatternRecord, error) {
	var out []ItemPatternRecord
	for rows.Next() {
		var i ItemPatternRecord
		if err := rows.Scan(
			&i.PatternID, &i.ItemCost, &i.Unk1, &i.ItemIcon, &i.Unk2,
			&i.EquipSlot, &i.Unk3, &i.Trade, &i.Rent, &i.Unk4,
			&i.AttackType, &i.WeaponDamage, &i.Unk5,
			&i.LevelReq, &i.MaxStack, &i.MaxHP, &i.Duration,
			&i.ClassUse, &i.RaceUse, &i.ProcAnim, &i.Lore, &i.Unk6, &i.Craft,
			&i.ItemName, &i.ItemDesc, &i.Model, &i.Color,
			&i.Str, &i.Sta, &i.Agi, &i.Wis, &i.Dex, &i.Cha, &i.Intelligence,
			&i.HPMAX, &i.POWMAX, &i.PoT, &i.HoT, &i.AC,
			&i.PR, &i.DR, &i.FR, &i.CR, &i.LR, &i.AR,
			&i.WeaponProc, &i.Fish,
		); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// WearablePool is every record worn in one of the wear slots, the Ascended
// records left out, in patternid order: WearablePatterns' rows for every class,
// race and level at once, for a caller that asks many of them (the heirlooms'
// choices: a keep restart's 40-odd characters each asked a dozen, and each ask
// read the whole table, 2026-11-19: most of the restart's pause), to be sifted
// by FilterWearable.
func (s *InventoryStore) WearablePool(wear []int) ([]ItemPatternRecord, error) {
	if len(wear) == 0 {
		return nil, nil
	}
	in := "?" + strings.Repeat(", ?", len(wear)-1)
	args := make([]any, 0, len(wear))
	for _, w := range wear {
		args = append(args, w)
	}
	rows, err := s.db.Query(`
		SELECT patternid, itemcost, unk1, itemicon, unk2, equipslot, unk3,
			trade, rent, unk4, attacktype, weapondamage, unk5,
			levelreq, maxstack, maxhp, duration, classuse, raceuse,
			procanim, lore, unk6, craft, itemname, itemdesc, model, color,
			str, sta, agi, wis, dex, cha, intelligence,
			HPMAX, POWMAX, PoT, HoT, AC, PR, DR, FR, CR, LR, AR,
			weaponproc, fish
		FROM itempattern
		WHERE equipslot IN (`+in+`)
			AND patternid NOT IN (SELECT patternid FROM itemascended)
		ORDER BY patternid`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanWearable(rows)
}

// FilterWearable is WearablePatterns(class, race, level, wear) of a pool
// WearablePool made of a set of slots holding wear: the same rules (the class's
// bit, the race's bit or every game race's mask for a race past the game's, the
// level, the slots), the same order.
func FilterWearable(pool []ItemPatternRecord, class, race, level int, wear []int) []ItemPatternRecord {
	if len(wear) == 0 || class < 0 || class > 30 || race < 0 || race > 30 {
		return nil
	}
	cm, rm := int64(1)<<class, int64(1)<<race
	var out []ItemPatternRecord
	for _, it := range pool {
		if int64(it.ClassUse)&cm == 0 || it.LevelReq > level || !slices.Contains(wear, it.EquipSlot) {
			continue
		}
		ru := int64(it.RaceUse)
		if ru&rm == 0 && !(race >= allGameRaces && ru&1023 == 1023) {
			continue
		}
		out = append(out, it)
	}
	return out
}
