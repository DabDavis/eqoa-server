package database

import (
	"encoding/json"
	"time"
)

// A quest spell is NO TRADE for every copy of its pattern, including drops
// and copies already in circulation. Existing NO TRADE spells are personal
// too. Keep the lookup and the SQL parameter in one immutable snapshot.
type personalSpellSet struct {
	patterns map[int]bool
	ids      string
}

func (db *SQLiteDB) SetPersonalSpells(ids []int) {
	set := &personalSpellSet{patterns: make(map[int]bool, len(ids))}
	for _, id := range ids {
		set.patterns[id] = true
	}
	data, _ := json.Marshal(ids) // integers only
	set.ids = string(data)
	db.personalSpells.Store(set)
	itemPatternRows.bump(time.Now()) // the records kept read as before it (bindSpell)
}

func (db *SQLiteDB) bindSpell(p *ItemPatternRecord) {
	if set := db.personalSpells.Load(); set != nil && set.patterns[p.PatternID] {
		p.Trade = 1
	}
}

// A bank row retains its depositor's serverid. Filter before paging or
// choosing a stack, and enforce the same restriction in the write itself.
// Keep bankCond unfiltered for physical capacity and list numbering.
func (db *SQLiteDB) personalBankFilter(prefix string, serverID uint32, cond string, args []any) (string, []any) {
	set := db.personalSpells.Load()
	if !AccountBankOn() || set == nil || len(set.patterns) == 0 {
		return cond, args
	}
	return cond + " AND (" + prefix + "serverid = ? OR " + prefix +
		"patternid NOT IN (SELECT value FROM json_each(?)))", append(args, serverID, set.ids)
}

func (db *SQLiteDB) accessibleItems(prefix string, serverID uint32) (string, []any) {
	cond, args := heldCond(prefix, serverID)
	return db.personalBankFilter(prefix, serverID, cond, args)
}
