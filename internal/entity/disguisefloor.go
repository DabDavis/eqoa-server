package entity

import "strings"

// disguisefloor.go — Master of Disguise's standing with the cities (Heirloom
// petition 3630, Grind; jibrish's yes on his board #539, 2026-11-29). While the
// rogue's disguise is on (World.disguisedLocked: Master of Disguise 700756), every
// city and village faction but Oggok's treats it as having at least
// DisguiseFloor; a higher standing stays as it is, and its own (what a hit
// moves, what the faction window shows: ownStandingLocked) never changes. A
// harmful act still ends the disguise, as it always has (workbookmore.go).
// Source: a rogue's note on QuestMasters id468 (archived 2007-10-22): friendly
// to "pretty much all cities and villages", about 1000 with the evil cities,
// never Oggok, and it worked on Forkwatch's guards cast after Ogre form.
//
// A city or village faction is a "Citizens of ..." faction (each town's, the
// villages' too: Forkwatch, Kerplunk Outpost, Zentar's Keep, ...) or one of the
// towns' own guard, watch and village factions (disguiseTownFactions: the
// factions their guards are of in npcfaction, and the villages named so).
// Oggok's are left out (oggokFactions): its citizens, its bouncers (Craknek
// Warriors) and its guards (Da Bashers) get no floor, but like every faction
// they do not attack a disguised rogue on sight (aggro.go), as before the floor
// (the answers to #548, board #557). The undead some cities count as
// theirs (disguiseFloorExempt) get no floor either: they see the rogue's
// standing as they did before. The floor counts for quests' faction
// requirements too (World.Standing).

// DisguiseFloor is the standing a disguised rogue has at least with a city.
const DisguiseFloor = 1000

// disguiseTownFactions are the towns' guard, watch and village factions that
// are not "Citizens of ...".
var disguiseTownFactions = map[string]bool{
	"The Freeport Militia": true, "The Qeynos Guard": true, "The Highpass Guard": true, "Defenders of Highpass": true,
	"The Indigo Brotherhood": true, "The Stoneguard": true, "The Peacekeepers": true, "The Paladins of Tunare": true,
	"The Emerald Guardians": true, "Klick`Anon Watch": true, "The Wolves of the North": true, "Muniel's Tea Garden": true,
	"Stormhaven Guard": true, "The Farstone Guard": true, "City Warden": true, "Guards of Diren Hold": true,
	"Kejek Village": true, "Kerreth Village": true, "Villagers of Sonderal": true, "Villagers of Waterspout": true,
	"Loreth Kith": true, "Fort Seriak": true, "Proudpine Outpost": true,
	"Hazinak Temple": true, "Library of Highbourne": true, "The Highbourne Senate": true, "The Royal Guard": true,
}

// disguiseExemptNames are the NPCs (lower case) of a city's faction that a
// disguise does not take in: the undead a city counts as its own (petition
// 3630: the first three, then the six other undead that carry a city's
// faction).
var disguiseExemptNames = map[string]bool{
	"mummified guardian": true, "skeletal guard": true, "the dead guardian": true,
	"decaying zombie": true, "ghoul servant": true, "mummified servant": true, "necorik the ghost": true,
	"skeletal minion": true, "unsettled bones": true,
}

// disguiseFloorExempt reports an NPC of this name sees no disguise's floor.
func disguiseFloorExempt(name string) bool {
	return disguiseExemptNames[strings.ToLower(strings.TrimSpace(name))]
}

// oggokFactions are Oggok's: no disguise fools them.
var oggokFactions = map[string]bool{"Citizens of Oggok": true, "Craknek Warriors": true, "Da Bashers": true}

// disguiseFloorFaction reports a city or village faction a disguise is taken
// in by (the file's doc).
func disguiseFloorFaction(faction string) bool {
	f := strings.TrimSpace(faction)
	if oggokFactions[f] {
		return false
	}
	return strings.HasPrefix(f, "Citizens of ") || disguiseTownFactions[f]
}
