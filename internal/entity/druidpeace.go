package entity

import "github.com/eqoa/server/internal/database"

// druidpeace.go — the creatures of two druid places that leave a druid be
// (Heirloom petition 2293, board #559; the owner's scope, 2026-12-08: "its the
// animals, treants, anything inside of the green dome in sycamore joys rest",
// and the kinds the petition named; "There's things like tier'dal and what not
// that very much want to kill the druid and should be agro"). On sight
// (threatensLocked, aggro.go) a druid is left be by:
//
//   - every creature, of any kind, that spawns inside Sycamore Joy's Rest's
//     green dome (druidPeaceDome): its forest keepers, Lyria Whitepaw,
//     Xannasu, nymphs, dryads, Stone Golems and its emerald drake;
//   - in Surefall Glade's and Sycamore Joy's Rest's cells, the kinds named in
//     druidPeaceKinds: the animals (wolves, bears, badgers, big cats, boars,
//     birds, bats, snakes, rats, fish), the treants, and Surefall Glade's
//     beetles, flies, bixies, griffenne and jade drakes.
//
// Everything else there attacks a druid as anywhere: the Teir'Dal, Nasehir and
// House N'Ryt, Sycamore's other drakes, griffons, scorpions, spiders and
// golems outside the dome, the undead, Surefall's ants, mosquitoes, wasps,
// widows and spiders, the goo, the Shambler, the gnolls and sleshers, and
// anything not named. (The 2026-12-07 version left a druid be by everything
// in the two cells; this narrows it.) A creature that leaves a druid be still
// fights one who attacks it (its hate is the fight's, not sight's, and its
// social kin come to that attack as before: socialaggro.go), and every other
// class, and every other place, is as before.
//
// A place is by where the creature spawns, so one that wanders or chases over
// the edge stays its place's. The cells are zones of the Tunaria grid (world
// 0, 2000 by 2000, as the zone map's cells: weather.ZoneAt): Surefall Glade x
// 8000-10000, z 12000-14000; Sycamore Joy's Rest x 22000-24000, z
// 22000-24000. The dome is a circle on the ground: its centre the grove's on
// the disc (TUNARIA.ESF zone 132 places the grove's sound, its light shafts
// and its ground fog at about (23000, 23028)), its radius 150, past the
// dome's farthest resident (about 127 off) and short of the first creature
// outside it (an emerald drake about 181 off, then the scorpions past 200).
//
// What else this reaches, checked: a player's pet or a charmed creature
// (Owner set) attacks no one on sight anyway (threatensLocked's first test); a
// GM copy put down in a place (devspawn.go) has its spawn where it was put, so
// it is the place's like any other, but a GM trigger's or a scripted event's
// creature (EventAggro), a challenge, a reserve and a quest wall's holder rule
// are decided before this and still attack; a creature's own pets spawn beside
// it (creaturepets.go), so they follow their owner's place; and a creature
// with no spawn point (0, 0) is in no place.

// classDruid is the druid's class id.
const classDruid = 7

// druidPeaceZone is a zone of the grid by its cell's corner.
type druidPeaceZone struct {
	world      uint8
	minX, minZ float32
	maxX, maxZ float32
}

// druidPeaceZones are Surefall Glade's and Sycamore Joy's Rest's cells.
var druidPeaceZones = []druidPeaceZone{
	{world: 0, minX: 8000, minZ: 12000, maxX: 10000, maxZ: 14000},  // Surefall Glade
	{world: 0, minX: 22000, minZ: 22000, maxX: 24000, maxZ: 24000}, // Sycamore Joy's Rest
}

// druidPeaceDome is Sycamore Joy's Rest's green dome, a circle on the ground
// (the file's doc).
var druidPeaceDome = struct {
	world  uint8
	x, z   float32
	radius float32
}{world: 0, x: 23000, z: 23028, radius: 150}

// druidPeaceKinds are the kinds of those cells that leave a druid be, by name
// as npcclass keys one (database.NPCClassKey).
var druidPeaceKinds = map[string]bool{
	// wolves
	"black wolf cub": true, "wolf cub": true, "glade wolf": true, "night wolf": true,
	// bears
	"brown bear cub": true, "greatbear": true, "sacred bear": true, "jasmine": true,
	// badgers
	"badger": true, "large badger": true, "rabid badger": true, "young badger": true,
	// big cats
	"mirgmor stalker": true,
	// boars
	"surefall boar": true,
	// birds
	"crow": true, "magpie": true, "raven": true, "rook": true,
	// bats
	"bat": true, "large bat": true, "marrow bat": true, "muck bat": true, "rabid bat": true, "swamp bat": true,
	"vampire bat": true,
	// snakes and their like
	"anaconda": true, "bog serpent": true, "grass snake": true, "grass viper": true, "kingsnake": true,
	"moss snake": true, "python": true, "tree snake": true, "shoreline gharial": true,
	// rats
	"diseased rat": true, "giant rat": true, "grim rat": true, "large rat": true,
	// fish
	"pike": true, "small pike": true,
	// treants
	"treant": true, "weary treant": true,
	// Surefall Glade's drakes, bixies and griffenne
	"jade drake": true, "bixie": true, "griffenne": true,
	// Surefall Glade's beetles
	"firebeetle": true, "fire beetle": true, "borer beetle": true, "tiger beetle": true, "large beetle": true,
	"giant beetle": true, "beetle": true,
	// Surefall Glade's flies
	"fireflies": true, "emberflies": true, "bloodflies": true, "scorchflies": true, "sparkflies": true,
	"dragonflies": true, "damselflies": true, "drakeflies": true, "saurianflies": true, "firefly swarm": true,
	"lightning bug": true,
}

// druidPeaceLocked reports a creature of those places that leaves p, a druid,
// be on sight (the file's doc). Must be called with the lock held.
func druidPeaceLocked(npc *NPC, p *Player) bool {
	if p == nil || p.Class != classDruid {
		return false
	}
	d := druidPeaceDome
	if dx, dz := npc.SpawnX-d.x, npc.SpawnZ-d.z; npc.World == d.world && dx*dx+dz*dz <= d.radius*d.radius {
		return true
	}
	if !druidPeaceKinds[database.NPCClassKey(npc.Name)] {
		return false
	}
	for _, z := range druidPeaceZones {
		if npc.World == z.world && npc.SpawnX >= z.minX && npc.SpawnX < z.maxX && npc.SpawnZ >= z.minZ && npc.SpawnZ < z.maxZ {
			return true
		}
	}
	return false
}
