package entity

import "github.com/eqoa/server/internal/database"

// druidpeace.go — the animals of two druid places leave a druid be (Heirloom
// petition 2293, board #559): in Surefall Glade and Sycamore Joy's Rest, an
// animal (druidPeaceAnimals: wolves, bears, badgers, big cats, boars, birds,
// bats, snakes, rats, fish and the like) does not attack a druid on sight
// (threatensLocked, aggro.go). Spiders, insects, gnolls, undead, treants,
// drakes and weres are not animals here, nor anything not clearly one. An
// animal still fights a druid who attacks it (its hate is the fight's, not
// sight's), and every other class, and every other place, is as before.
//
// A place is a zone of the Tunaria grid (world 0, 2000 by 2000, as the zone
// map's cells: weather.ZoneAt), by where the creature spawns, so one that
// wanders or chases over the edge stays its zone's: Surefall Glade is the cell
// x 8000-10000, z 12000-14000; Sycamore Joy's Rest x 22000-24000, z
// 22000-24000.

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

// druidPeaceAnimals are the animals of those zones, by name as npcclass keys
// one (database.NPCClassKey).
var druidPeaceAnimals = map[string]bool{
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
}

// druidPeaceLocked reports an animal of those zones that leaves p, a druid,
// be on sight (the file's doc). Must be called with the lock held.
func druidPeaceLocked(npc *NPC, p *Player) bool {
	if p == nil || p.Class != classDruid || !druidPeaceAnimals[database.NPCClassKey(npc.Name)] {
		return false
	}
	for _, z := range druidPeaceZones {
		if npc.World == z.world && npc.SpawnX >= z.minX && npc.SpawnX < z.maxX && npc.SpawnZ >= z.minZ && npc.SpawnZ < z.maxZ {
			return true
		}
	}
	return false
}
