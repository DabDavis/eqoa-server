package entity

import (
	"testing"

	"github.com/eqoa/server/internal/database"
)

// Petition 1446: an Ascended record's proc and worn hit effect are its base's
// a tenth more, read by its base's record and name (its own name is
// "Ascended <name>"): an epic's proc by its name, a proc its description
// writes, a worn effect by its record or by its name. An import of an
// Ascended record is a tenth more, then damped. The controls: the bases do it
// as they did; a record named "Ascended ..." that is none (not in
// itemascended) is not read as its namesake; a proc's chance and kind do not
// move.
func TestAnAscendedRecordsProcAndWornEffectAreATenthMore(t *testing.T) {
	defer database.SetImportedShare(database.SetImportedShare(0.85))
	defer SetAscendedItems(nil)
	defer SetImportedItems(nil)
	SetAscendedItems(map[int]int{980001: 1100, 980002: 1101, 980003: 2251, 980004: 3203})
	SetImportedItems(map[int]int{990001: 980001})

	for _, c := range []struct {
		pattern    int
		name, desc string
		want       int
	}{
		{1100, "Selo's Jeweled Rapier", "", 140},
		{980001, "Ascended Selo's Jeweled Rapier", "", 154},
		{990001, "Ascended Selo's Jeweled Rapier", "", 131}, // 154 at 85%
		{1101, "a blade", "Procs a 100 point DD Spell.", 100},
		{980002, "Ascended a blade", "Procs a 100 point DD Spell.", 110},
		{424242, "Ascended Selo's Jeweled Rapier", "", 0}, // no Ascended record: no proc by that name
	} {
		wp, ok := WeaponProcOf(c.pattern, c.name, c.desc)
		if c.want == 0 {
			if ok {
				t.Errorf("record %d %q, no Ascended record: proc %+v", c.pattern, c.name, wp)
			}
			continue
		}
		if !ok || wp.Damage != c.want || wp.Item != c.name {
			t.Errorf("record %d %q: proc %+v (%v), want damage %d", c.pattern, c.name, wp, ok, c.want)
		}
	}
	whole, _ := WeaponProcOf(1101, "a blade", "Procs a 100 point DD Spell, a 10% chance each hit.")
	more, _ := WeaponProcOf(980002, "Ascended a blade", "Procs a 100 point DD Spell, a 10% chance each hit.")
	if whole.Chance != 10 || more.Chance != whole.Chance || more.Kind != whole.Kind || more.Damage != 110 {
		t.Errorf("the Ascended record's chance or kind moved: %+v against %+v", more, whole)
	}
	if hp, _ := WeaponProcOf(1102, "Hammer of the Paragon", ""); hp.Damage != 50 || hp.Power != 0 { // t203: no power (jibrish, 2026-12-03)
		t.Errorf("Hammer of the Paragon: %+v", hp)
	}

	if s, ok := WornShieldOf(2251, "Mithril Breastplate"); !ok || s.Power != 15 {
		t.Errorf("Mithril Breastplate: %+v (%v), want 15 power", s, ok)
	}
	if s, ok := WornShieldOf(980003, "Ascended Mithril Breastplate"); !ok || s.Power != 17 {
		t.Errorf("its Ascended record: %+v (%v), want 17 power (by its base's record)", s, ok)
	}
	if s, ok := WornShieldOf(980004, "Ascended Nightshade Gloves"); !ok || s.Damage != 33 || s.Heal != 17 || s.Item != "Ascended Nightshade Gloves" {
		t.Errorf("Nightshade Gloves' Ascended record: %+v (%v), want 33 damage and 17 heal (by its base's name)", s, ok)
	}
	if s, ok := WornShieldOf(3203, "Nightshade Gloves"); !ok || s.Damage != 30 || s.Heal != 15 {
		t.Errorf("Nightshade Gloves: %+v (%v), want 30 and 15", s, ok)
	}
	if s, ok := WornShieldOf(424243, "Ascended Nightshade Gloves"); ok {
		t.Errorf("a record named so that is no Ascended record: %+v", s)
	}
	if !IsAscended(980001) || IsAscended(1100) {
		t.Error("IsAscended")
	}
}

// The owner, 2026-12-11: an Ascended record in a tier of its own (the Isle of Dread's, +30%) has its proc and worn
// hit effect its tier's percent more; a record of the same base kind outside the tier keeps the rule's tenth.
func TestAnAscendedTiersProcAndWornEffectAreItsPercentMore(t *testing.T) {
	defer SetAscendedItems(nil)
	defer ascendedTierPercents.Store(nil)
	SetAscendedItems(map[int]int{980001: 1100, 980002: 1101, 980003: 2251, 980004: 3203})
	tiers := map[int]int{980001: 30, 980002: 30, 980004: 30}
	ascendedTierPercents.Store(&tiers)

	if wp, ok := WeaponProcOf(980001, "Ascended Selo's Jeweled Rapier", ""); !ok || wp.Damage != 182 { // 140 +30%
		t.Errorf("the tier's rapier: %+v (%v), want damage 182", wp, ok)
	}
	if wp, ok := WeaponProcOf(980002, "Ascended a blade", "Procs a 100 point DD Spell."); !ok || wp.Damage != 130 {
		t.Errorf("the tier's blade: %+v (%v), want damage 130", wp, ok)
	}
	if s, ok := WornShieldOf(980003, "Ascended Mithril Breastplate"); !ok || s.Power != 17 {
		t.Errorf("a record outside the tier: %+v (%v), want the rule's 17 power", s, ok)
	}
	if s, ok := WornShieldOf(980004, "Ascended Nightshade Gloves"); !ok || s.Damage != 39 || s.Heal != 20 {
		t.Errorf("the tier's gloves: %+v (%v), want 39 damage and 20 heal", s, ok)
	}
}

// A Legacy record (the owner, 2026-12-11: looted gear kept as it was, "<name> -Legacy") keeps its base's proc and
// hit effect: a regular one as its base has them, the Legacy of an Ascended record its percent more. A record named
// so that is in no itemlegacy row is read by its own name (none).
func TestALegacyRecordKeepsItsBasesProcAndWornEffect(t *testing.T) {
	defer legacyItems.Store(nil)
	legacy := map[int]database.LegacyItem{967001: {Base: 1100}, 967002: {Base: 1100, Percent: 10}, 967003: {Base: 3203, Percent: 10}}
	legacyItems.Store(&legacy)
	if wp, ok := WeaponProcOf(967001, "Selo's Jeweled Rapier -Legacy", ""); !ok || wp.Damage != 140 || wp.Item != "Selo's Jeweled Rapier -Legacy" {
		t.Errorf("a regular Legacy record: %+v (%v), want damage 140", wp, ok)
	}
	if wp, ok := WeaponProcOf(967002, "Ascended Selo's Jeweled Rapier -Legacy", ""); !ok || wp.Damage != 154 {
		t.Errorf("an Ascended record's Legacy: %+v (%v), want damage 154", wp, ok)
	}
	if s, ok := WornShieldOf(967003, "Ascended Nightshade Gloves -legacy"); !ok || s.Damage != 33 || s.Heal != 17 {
		t.Errorf("an Ascended record's Legacy gloves: %+v (%v), want 33 and 17", s, ok)
	}
	if wp, ok := WeaponProcOf(424244, "Selo's Jeweled Rapier -Legacy", ""); ok {
		t.Errorf("a record named so with no itemlegacy row: %+v", wp)
	}
}
