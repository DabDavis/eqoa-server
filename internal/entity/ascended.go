package entity

import (
	"database/sql"
	"sync/atomic"

	"github.com/eqoa/server/internal/database"
)

// Weapon and armor procs are read from the base record. Raid drops and
// crafted items each apply their own bonus before any import damper.

// ascendedItems is the raid and quest Ascended catalog (copy -> base).
var ascendedItems atomic.Pointer[map[int]int]
var craftedAscendedItems atomic.Pointer[map[int]int]

type ascendedKind uint8

const (
	notAscended ascendedKind = iota
	raidAscended
	craftedAscended
)

// SetAscendedItems names the Ascended records (database.AscendedMap), at the
// start, every minute after (a tool's new records need no restart) and when
// a quest's reward makes one.
func SetAscendedItems(m map[int]int) { ascendedItems.Store(&m) }

// LoadAscendedItems reads the Ascended records out of db (SetAscendedItems)
// and says how many there are.
func LoadAscendedItems(db *sql.DB) (int, error) {
	m, err := database.AscendedMap(db)
	if err != nil {
		return 0, err
	}
	crafted, err := database.CraftedAscendedMap(db)
	if err != nil {
		return 0, err
	}
	SetAscendedItems(m)
	craftedAscendedItems.Store(&crafted)
	return len(m) + len(crafted), nil
}

// AscendedBase finds the raid or quest base record used by quest hand-ins.
func AscendedBase(patternID int) (int, bool) {
	m := ascendedItems.Load()
	if m == nil {
		return 0, false
	}
	b, ok := (*m)[patternID]
	return b, ok
}

// AscendedItems is the raid and quest Ascended catalog as last read (copy -> base;
// never written to), nil for none.
func AscendedItems() map[int]int {
	if m := ascendedItems.Load(); m != nil {
		return *m
	}
	return nil
}

// IsAscended reports whether a record is an Ascended record.
func IsAscended(patternID int) bool {
	if _, ok := craftedAscendedBase(patternID); ok {
		return true
	}
	_, ok := AscendedBase(patternID)
	return ok
}

func craftedAscendedBase(patternID int) (int, bool) {
	if m := craftedAscendedItems.Load(); m != nil {
		b, ok := (*m)[patternID]
		return b, ok
	}
	return 0, false
}

// copyRecord is what a record's proc and hit effect are read by and how they
// scale: an import's copy is its base's, damped; an Ascended record its base's
// (by its base's name), a tenth more; an import of an Ascended record both.
func copyRecord(patternID int, name string) (record int, lookup string, imported bool, ascended ascendedKind) {
	record, lookup = patternID, name
	if b, ok := ImportedBase(record); ok {
		record, imported = b, true
	}
	if b, ok := craftedAscendedBase(record); ok {
		record, ascended = b, craftedAscended
	} else if b, ok := AscendedBase(record); ok {
		record, ascended = b, raidAscended
	}
	if ascended != notAscended {
		lookup = database.AscendedBaseName(lookup)
	}
	return record, lookup, imported, ascended
}

func (a ascendedKind) figure() func(int) int {
	if a == craftedAscended {
		return database.CraftedAscendedFigure
	}
	return database.AscendedFigure
}

// ascended is the proc as an Ascended record's weapon has it.
func (wp WeaponProc) ascended(kind ascendedKind) WeaponProc {
	f := kind.figure()
	wp.Damage, wp.DamageTo, wp.Power, wp.RoundMost = f(wp.Damage), f(wp.DamageTo), f(wp.Power), f(wp.RoundMost)
	if kind == craftedAscended {
		wp.FormStatBy, wp.ScalePct, wp.DebuffBy = f(wp.FormStatBy), f(wp.ScalePct), f(wp.DebuffBy)
		if wp.Snare || wp.Kind == ProcSnare {
			wp.SnarePct = min(f(wp.snarePct()), 100)
		}
	}
	return wp
}

// ascended is the hit effect as an Ascended record's worn item has it.
func (s WornShield) ascended(kind ascendedKind) WornShield {
	f := kind.figure()
	s.Damage, s.DamageTo, s.Heal, s.Power = f(s.Damage), f(s.DamageTo), f(s.Heal), f(s.Power)
	s.DamageMax, s.HealMax, s.HealPct = f(s.DamageMax), f(s.HealMax), f(s.HealPct)
	if kind == craftedAscended {
		s.ResistedHeal = f(s.ResistedHeal)
	}
	return s
}
