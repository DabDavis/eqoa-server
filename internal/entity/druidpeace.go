package entity

// druidpeace.go — two druid places leave a druid be (Heirloom petition 2293,
// board #559; the owner's decision, 2026-12-07): in Surefall Glade and Sycamore
// Joy's Rest no creature attacks a druid on sight (threatensLocked, aggro.go):
// spiders, insects, gnolls, undead, treants and drakes too, not only the
// animals (the first version, an animal list, left the others hostile). A
// creature there still fights a druid who attacks it (its hate is the fight's,
// not sight's, and its social kin come to that attack as before:
// socialaggro.go), and every other class, and every other place, is as before.
//
// A place is a zone of the Tunaria grid (world 0, 2000 by 2000, as the zone
// map's cells: weather.ZoneAt), by where the creature spawns, so one that
// wanders or chases over the edge stays its zone's: Surefall Glade is the cell
// x 8000-10000, z 12000-14000; Sycamore Joy's Rest x 22000-24000, z
// 22000-24000.
//
// What else this reaches, checked: a player's pet or a charmed creature
// (Owner set) attacks no one on sight anyway (threatensLocked's first test); a
// GM copy put down in those cells (devspawn.go) has its spawn where it was put,
// so it is the place's like any other, but a GM trigger's or a scripted event's
// creature (EventAggro), a challenge, a reserve and a quest wall's holder rule
// are decided before this and still attack; a creature's own pets spawn beside
// it (creaturepets.go), so they follow their owner's place; and a creature
// with no spawn point (0, 0) is in neither cell.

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

// druidPeaceLocked reports a creature of those zones, of any kind, that leaves
// p, a druid, be on sight (the file's doc). Must be called with the lock held.
func druidPeaceLocked(npc *NPC, p *Player) bool {
	if p == nil || p.Class != classDruid {
		return false
	}
	for _, z := range druidPeaceZones {
		if npc.World == z.world && npc.SpawnX >= z.minX && npc.SpawnX < z.maxX && npc.SpawnZ >= z.minZ && npc.SpawnZ < z.maxZ {
			return true
		}
	}
	return false
}
