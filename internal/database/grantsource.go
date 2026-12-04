package database

import "strings"

// A classspells row's source says where the row came from (dump, vendor,
// eqoa-data) and, for a spell no level gives, how it is got instead:
//
//	eqoa-data cm             a class mastery, bought with mastery points
//	eqoa-data epic           a level-60 epic, quested
//	eqoa-data quest <id>     a quest-earned ability, excluded from normal class grants
//	eqoa-data mca            a master class's (the lists name no class)
//	eqoa-data master <name>  a master class's own ability ("master Lich")
//
// Such a row says whose the spell is, so the community spell-visual page
// lists it with its class (internal/spellfx), but no class grant gives it:
// world.start_all_spells (GrantClassSpells), grant_spell's
// "all" (the GM panel) and a necromancer pet's taps (ClassSpellLines) skip
// it, as they skip the were forms (IsWereAbility) and the spells no bulk
// grant gives (NoFreeGrant). #template deliberately
// uses GrantEveryClassSpell and includes these abilities under the owner's
// explicit GM template policy, but not those NoFreeGrant names. tools/import_eqoadata_mastery_spells.py writes
// them; a GM may write one by hand (the "eqoa-data " is optional).

// GotBy is how a spell of a classspells row of that source is got when no
// level gives it: "mastery", "epic", "quest" or "master class"; "" for a spell a
// character of the class gets by level (dump, vendor, eqoa-data, anything
// else).
func GotBy(source string) string {
	words := strings.Fields(strings.ToLower(sourceKind(source)))
	if len(words) == 0 {
		return ""
	}
	switch words[0] {
	case "cm", "mastery":
		return "mastery"
	case "epic":
		return "epic"
	case "quest":
		return "quest"
	case "mca", "master":
		return "master class"
	}
	return ""
}

// MasterOf is the master class a "master <name>" source names, as written
// ("Lich", "Storm Caller"); "" for any other source.
func MasterOf(source string) string {
	k := sourceKind(source)
	if len(k) > 7 && strings.EqualFold(k[:7], "master ") {
		return strings.TrimSpace(k[7:])
	}
	return ""
}

// Granted reports whether a class grant gives a classspells row of that
// source: every source but a mastery's, an epic's, a quest's and a master class's.
func Granted(source string) bool { return GotBy(source) == "" }

// NoFreeGrant reports whether a spell is one no bulk grant may put in a
// player's book, whatever its classspells row says. Zaoran Plateau rewards,
// their Ascended versions and their combined masteries require their quest,
// scroll or mastery acquisition path (the co-owner, 2026-11-30 and 2026-12-04).
// #template's
// GrantEveryClassSpell (the owner, 2026-11-30), GrantClassSpells (and so
// world.start_all_spells and a class of classdefs' level grants), grant_spell's
// "all", a character move's class spells and the Spell Archivist's grants skip
// them. A drop's scroll, a quest's scroll, a trade, the mastery's purchase and
// its undo, and a GM's grant of the spell by name still give them; an NPC's,
// a pet's and a mercenary's spells (classspells read for them) are not grants
// to a player and are untouched.
func NoFreeGrant(spellID int) bool { return noFreeGrant[spellID] }

var noFreeGrant = map[int]bool{
	900776: true, 900777: true, 900778: true, // Fingers of Flame, Frost, Thunder
	900784: true,                             // Warlock's Wiggling Fingers
	907245: true, 907246: true, 907247: true, // their Ascended copies

	// Tank rewards and Planar Fury.
	5873: true, 901615: true, 901620: true, 901618: true,
	907251: true, 907252: true,

	// Melee rewards and Brawler's Aegis.
	901204: true, 901207: true, 901212: true, 901206: true,
	907248: true, 907249: true, 907250: true,

	// Healer rewards and Radiance.
	900487: true, 900488: true, 900493: true, 900491: true,
	907242: true, 907243: true, 907244: true,

	// The bard's old combat path buffs (the co-owner, 2026-11-30): the path
	// gives the Flurry attacks in their place, so no bulk grant gives Sweeping,
	// Flowing, Fluid, Decisive or Elegant Combat. Their records and scroll
	// stay; the Flurries are given as before.
	700225: true, 700329: true, 700455: true, 700585: true, 700593: true,
}

// sourceKind is a source with "eqoa-data " taken off its front.
func sourceKind(source string) string {
	s := strings.TrimSpace(source)
	if len(s) > 10 && strings.EqualFold(s[:10], "eqoa-data ") {
		s = strings.TrimSpace(s[10:])
	}
	return s
}
