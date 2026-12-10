package database

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

func (db *SQLiteDB) ensureIcetombRelics() error {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS icetomb_relic (
		serverid INTEGER PRIMARY KEY, itemid INTEGER NOT NULL UNIQUE, hands TEXT NOT NULL
	)`)
	return err
}

type relicHand struct {
	Item int
	Slot int
}

// EquipIcetombRelic reserves the old hand rows and adds the equipped sword in
// one transaction. Both the equipped item and the restoration survive a crash.
func (db *SQLiteDB) EquipIcetombRelic(char uint32, pattern ItemPatternRecord) (int, error) {
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT itemid, equiploc FROM charinventory
		WHERE serverid=? AND location=0 AND equiploc BETWEEN 14 AND 20 ORDER BY equiploc`, char)
	if err != nil {
		return 0, err
	}
	var hands []relicHand
	for rows.Next() {
		var h relicHand
		if err := rows.Scan(&h.Item, &h.Slot); err != nil {
			rows.Close()
			return 0, err
		}
		hands = append(hands, h)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	saved, err := json.Marshal(hands)
	if err != nil {
		return 0, err
	}
	if _, err = tx.Exec(`UPDATE charinventory SET equiploc=-1
		WHERE serverid=? AND location=0 AND equiploc BETWEEN 14 AND 20`, char); err != nil {
		return 0, err
	}
	res, err := tx.Exec(`INSERT INTO charinventory (serverid, stackleft, remainHP, remaincharge, patternid, equiploc, location, listnumber)
		VALUES (?, 1, ?, 0, ?, 14, 0, (SELECT COALESCE(MAX(listnumber), 0)+1 FROM charinventory WHERE serverid=? AND location=0))`,
		char, pattern.MaxHP, pattern.PatternID, char)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if _, err = tx.Exec(`INSERT INTO icetomb_relic (serverid, itemid, hands) VALUES (?, ?, ?)`, char, id, string(saved)); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return int(id), nil
}

// GiveIcetombRelic grants an unequipped temporary sword and records its exact row.
func (db *SQLiteDB) GiveIcetombRelic(char uint32, pattern ItemPatternRecord) (int, error) {
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`INSERT INTO charinventory (serverid, stackleft, remainHP, remaincharge, patternid, equiploc, location, listnumber)
		VALUES (?, 1, ?, 0, ?, -1, 0, (SELECT COALESCE(MAX(listnumber), 0)+1 FROM charinventory WHERE serverid=? AND location=0))`,
		char, pattern.MaxHP, pattern.PatternID, char)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if _, err = tx.Exec(`INSERT INTO icetomb_relic (serverid, itemid, hands) VALUES (?, ?, '[]')`, char, id); err != nil {
		return 0, err
	}
	return int(id), tx.Commit()
}

// ReturnIcetombRelic retires an exact relic or, at login, any orphaned relic
// (item zero). Once returned, a repeated cleanup cannot touch later gear.
func (db *SQLiteDB) ReturnIcetombRelic(char uint32, item int) (bool, error) {
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var id int
	var raw string
	err = tx.QueryRow(`SELECT itemid, hands FROM icetomb_relic WHERE serverid=? AND (?=0 OR itemid=?)`, char, item, item).Scan(&id, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var hands []relicHand
	if err := json.Unmarshal([]byte(raw), &hands); err != nil {
		return false, fmt.Errorf("Icetomb relic for character %d: %w", char, err)
	}
	if _, err = tx.Exec(`DELETE FROM charinventory WHERE serverid=? AND itemid=?`, char, id); err != nil {
		return false, err
	}
	if raw != "[]" {
		if _, err = tx.Exec(`UPDATE charinventory SET equiploc=-1
			WHERE serverid=? AND location=0 AND equiploc BETWEEN 14 AND 20`, char); err != nil {
			return false, err
		}
	}
	for _, hand := range hands {
		if _, err = tx.Exec(`UPDATE charinventory SET equiploc=? WHERE serverid=? AND itemid=? AND location=0`, hand.Slot, char, hand.Item); err != nil {
			return false, err
		}
	}
	if _, err = tx.Exec(`DELETE FROM icetomb_relic WHERE serverid=? AND itemid=?`, char, id); err != nil {
		return false, err
	}
	return true, tx.Commit()
}
