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

// ascendedTierPercents is each raid or quest Ascended record whose tier has a percent other than the rule's
// (database.AscendedTierPercents: copy -> percent), read with the catalog.
var ascendedTierPercents atomic.Pointer[map[int]int]

// legacyItems is each Legacy record's base and percent (database.LegacyMap), read with the catalog.
var legacyItems atomic.Pointer[map[int]database.LegacyItem]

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
	tiers, err := database.AscendedTierPercents(db)
	if err != nil {
		return 0, err
	}
	legacy, err := database.LegacyMap(db)
	if err != nil {
		return 0, err
	}
	ascendedTierPercents.Store(&tiers)
	legacyItems.Store(&legacy)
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

// ascendedScale is how an Ascended record's proc and hit effect scale: its
// kind, and for a raid or quest record in a tier of its own its tier's percent
// (0: the rule's).
type ascendedScale struct {
	kind    ascendedKind
	percent int
}

// tierPercent is a raid or quest Ascended record's tier percent, 0 for the rule's.
func tierPercent(patternID int) int {
	if m := ascendedTierPercents.Load(); m != nil {
		return (*m)[patternID]
	}
	return 0
}

// copyRecord is what a record's proc and hit effect are read by and how they
// scale: an import's copy is its base's, damped; an Ascended record its base's
// (by its base's name), a tenth more (its tier's percent more, ascendedtier.go);
// an import of an Ascended record both.
func copyRecord(patternID int, name string) (record int, lookup string, imported bool, ascended ascendedScale) {
	record, lookup = patternID, name
	if b, ok := ImportedBase(record); ok {
		record, imported = b, true
	}
	// a Legacy record (database.LegacySuffix): its base's, as its Ascended record was when it was made Legacy
	if m := legacyItems.Load(); m != nil {
		if l, ok := (*m)[record]; ok {
			record, lookup = l.Base, database.LegacyBaseName(lookup)
			if l.Percent > 0 {
				ascended = ascendedScale{kind: raidAscended, percent: l.Percent}
			}
			return record, lookup, imported, ascended
		}
	}
	if b, ok := craftedAscendedBase(record); ok {
		ascended = ascendedScale{kind: craftedAscended}
		record = b
	} else if b, ok := AscendedBase(record); ok {
		ascended = ascendedScale{kind: raidAscended, percent: tierPercent(record)}
		record = b
	}
	if ascended.kind != notAscended {
		lookup = database.AscendedBaseName(lookup)
	}
	return record, lookup, imported, ascended
}

func (a ascendedScale) figure() func(int) int {
	if a.kind == craftedAscended {
		return database.CraftedAscendedFigure
	}
	if a.percent > 0 {
		pct := a.percent
		return func(v int) int { return database.AscendedFigureAt(v, pct) }
	}
	return database.AscendedFigure
}

// ascended is the proc as an Ascended record's weapon has it.
func (wp WeaponProc) ascended(kind ascendedScale) WeaponProc {
	f := kind.figure()
	wp.Damage, wp.DamageTo, wp.Power, wp.RoundMost = f(wp.Damage), f(wp.DamageTo), f(wp.Power), f(wp.RoundMost)
	if kind.kind == craftedAscended {
		wp.FormStatBy, wp.ScalePct, wp.DebuffBy = f(wp.FormStatBy), f(wp.ScalePct), f(wp.DebuffBy)
		if wp.Snare || wp.Kind == ProcSnare {
			wp.SnarePct = min(f(wp.snarePct()), 100)
		}
	}
	return wp
}

// ascended is the hit effect as an Ascended record's worn item has it.
func (s WornShield) ascended(kind ascendedScale) WornShield {
	f := kind.figure()
	s.Damage, s.DamageTo, s.Heal, s.Power = f(s.Damage), f(s.DamageTo), f(s.Heal), f(s.Power)
	s.DamageMax, s.HealMax, s.HealPct = f(s.DamageMax), f(s.HealMax), f(s.HealPct)
	s.SelfCost, s.GroupHeal, s.GroupPower = f(s.SelfCost), f(s.GroupHeal), f(s.GroupPower)
	if kind.kind == craftedAscended {
		s.ResistedHeal = f(s.ResistedHeal)
	}
	return s
}
