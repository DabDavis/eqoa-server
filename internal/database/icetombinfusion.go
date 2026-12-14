package database

import (
	"database/sql"
	"errors"
)

const IcetombOrbName = "Icetomb Orb"

var (
	ErrIcetombChanged = errors.New("the Icetomb piece or recipe changed")
	ErrIcetombLore    = errors.New("the character already holds that upgrade")
	ErrIcetombShort   = errors.New("not enough Icetomb Orbs in the pack")
)

// IcetombOffer identifies an exact unworn piece and the one step shown to its owner.
type IcetombOffer struct {
	ItemID, From, To, Orb, Cost int
	Name, Result                string
	ResultClassUse              int
}

// IcetombOffers is only called when speaking to the Blue Queen. The raid
// installer owns the recipe table. No NPC or item is created at server start.
func (s *InventoryStore) IcetombOffers(char uint32) ([]IcetombOffer, int, error) {
	rows, err := s.db.Query(`SELECT c.itemid, f.input, f.output, f.orb, f.cost, a.itemname, b.itemname, b.classuse,
        (SELECT coalesce(sum(stackleft),0) FROM charinventory
           WHERE serverid=c.serverid AND patternid=f.orb AND location=0 AND equiploc=-1 AND stackleft>0)
        FROM charinventory c JOIN icetomb_infusion f ON c.patternid=f.input
        JOIN itempattern a ON a.patternid=f.input JOIN itempattern b ON b.patternid=f.output
        WHERE c.serverid=? AND c.location=0 AND c.equiploc=-1 AND c.stackleft=1
        ORDER BY f.cost, c.itemid`, char)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var offers []IcetombOffer
	var count int
	for rows.Next() {
		var o IcetombOffer
		if err := rows.Scan(&o.ItemID, &o.From, &o.To, &o.Orb, &o.Cost, &o.Name, &o.Result, &o.ResultClassUse, &count); err != nil {
			return nil, 0, err
		}
		offers = append(offers, o)
	}
	return offers, count, rows.Err()
}

// InfuseIcetomb preserves the item's identity and durability. The returned
// deltas replace the pack entry on the client without needing an extra slot.
func (s *InventoryStore) InfuseIcetomb(char uint32, o IcetombOffer) (HeroicRedemption, error) {
	var out HeroicRedemption
	tx, err := s.db.Begin()
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	// Re-read the offer and its price from the database. Neither an old
	// confirmation nor a different piece can spend this character's orbs.
	item, err := scanItemRow(func(dest ...any) error {
		return tx.QueryRow(`SELECT c.itemid,1,c.remainHP,c.remaincharge,-1,0,c.listnumber,`+itemPatternColumns+`
          FROM charinventory c JOIN icetomb_infusion f ON f.input=c.patternid
          JOIN itempattern p ON p.patternid=f.output
          JOIN itempattern token ON token.patternid=f.orb
          WHERE c.serverid=? AND c.itemid=? AND c.location=0 AND c.equiploc=-1 AND c.stackleft=1
          AND f.input=? AND f.output=? AND f.orb=? AND f.cost=? AND f.cost IN (2,6)
          AND token.itemname=? AND p.itemname=? AND p.classuse=?`,
			char, o.ItemID, o.From, o.To, o.Orb, o.Cost, IcetombOrbName, o.Result, o.ResultClassUse).Scan(dest...)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return out, ErrIcetombChanged
	}
	if err != nil {
		return out, err
	}
	var exists bool
	err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM charinventory WHERE serverid=? AND patternid=?)`, char, o.To).Scan(&exists)
	if err != nil {
		return out, err
	}
	if exists {
		return out, ErrIcetombLore
	}
	left := o.Cost
	var taken []HeroicMarkDebit
	for left > 0 {
		var id, qty int
		err = tx.QueryRow(`SELECT itemid,stackleft FROM charinventory WHERE serverid=? AND location=0
            AND equiploc=-1 AND patternid=? AND stackleft>0 ORDER BY stackleft,itemid LIMIT 1`, char, o.Orb).Scan(&id, &qty)
		if errors.Is(err, sql.ErrNoRows) {
			return out, ErrIcetombShort
		}
		if err != nil {
			return out, err
		}
		n := min(qty, left)
		var result sql.Result
		if n == qty {
			result, err = tx.Exec(`DELETE FROM charinventory WHERE itemid=? AND serverid=? AND stackleft=?`, id, char, qty)
		} else {
			result, err = tx.Exec(`UPDATE charinventory SET stackleft=stackleft-? WHERE itemid=? AND serverid=? AND stackleft=?`, n, id, char, qty)
		}
		if err != nil {
			return out, err
		}
		if changed, err := result.RowsAffected(); err != nil || changed != 1 {
			return out, ErrIcetombChanged
		}
		taken = append(taken, HeroicMarkDebit{ItemID: id, Amount: n})
		left -= n
	}
	res, err := tx.Exec(`UPDATE charinventory SET patternid=? WHERE itemid=? AND serverid=?
        AND patternid=? AND location=0 AND equiploc=-1 AND stackleft=1`, o.To, o.ItemID, char, o.From)
	if err != nil {
		return out, err
	}
	if changed, err := res.RowsAffected(); err != nil || changed != 1 {
		return out, ErrIcetombChanged
	}
	if err := tx.Commit(); err != nil {
		return out, err
	}
	out.Taken = append(taken, HeroicMarkDebit{ItemID: o.ItemID, Amount: 1})
	out.Item = item
	return out, nil
}
