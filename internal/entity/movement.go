package entity

import (
	"fmt"
	"math"

	"github.com/eqoa/server/internal/database"
)

// How the creatures of a name move: table npcmove (database/npcmove.go; the
// GM panel's "Creature movement", applied at once). Whether a creature
// wanders is its row's roam: 1 it wanders (a designated roamer, wildlife or
// not: Klik'Anon's pirate patrols), 0 it stands on its spawn until a fight
// takes it (F3 20261026-021730, a GM: "hexbones in zentaurs keep do NOT roam,
// they are static spawn until agrod"), -1 (the default) or no row as its
// kind: wildlife wanders (wildlife.go) and anything else stands (F3
// 20261026-042712: "Not all mobs are wild life. Fire Giants are roaming
// currently when they should not be unless otherwise specified / designated
// as a roamer with a path"). A path (path.go) walks any NPC. radius is its
// own wander radius; water what it keeps to (water.go).
//
// Wherever it wanders, a creature must be able to stand all along the leg
// (legOKLocked): one on the ground finds a floor at every two units and no
// drop past legDrop between two of them (a cliff it would fall off), one
// keeping to the land meets no water, one keeping to the water leaves none
// and passes under no rising sea floor. And one that stands off the ground
// (on what the ground leaves out: a keep's floor, a bridge, a dock; or with
// no floor under it) does not wander at all, whatever its row says, but for
// one swimming where it spawned: walked at its spawn's height it would float
// wherever the floor beneath it fell away (F3 20261026-021425).
//
// Nor does a leg pass through a wall (F3 pass 24, the user: "they are
// walking outside the walls of the tavern basement, also city cat does the
// same and walks through walls"): from each of those points to the next, at
// a creature's knee above the floor (legKnee, and as far again as it spawned
// above the terrain: a house's floor over the street), the way meets no wall
// of the terrain and nothing placed on it (the ground's walls files: Neriak's
// tavern is a house placed in the city's cavern, its rats spawned on its
// floor over the cavern's, and they walked the cavern's floor out through
// its walls). A wall lower than the knee (a kerb, a step, a threshold) is
// stepped over, as a table or a fence higher than it is not.
//
// And every point of a leg is one where CLIENT sets the creature down on its
// own floor (clearLocked; the user, 2026-10-31: "the tavern rats (and
// probably any mob) though they are confined by the walls can still somewhat
// walk up them"). Its ExtrapolateGround (viaiextrapolate.cpp) sweeps a ball
// 0.1 round down from 1.5 above the height the server sends and stands the
// creature where it first touches: on a bench or a stair tread it was walked
// under or over, up a wall it came within 0.1 of. Over two hours of the
// Double Daggers' cellar rats' wander, 1.3% of their places were drawn so
// (vanilla's own collision, bit-exact to the console): on the benches 0.47
// over the floor, up the walls and the stairs to 0.72. So nothing placed
// may stand between the creature's floor and the ball's start at any point
// of a leg (each unit, and half a unit past its end, where the client's
// carrying it on until the stop comes may take it), and no placed wall
// within clearReach of it at its feet.

// legSample is the spacing of the points a wander leg is tried at, and
// legDrop how far the floor may fall between two of them (51 degrees);
// legKnee how far above the floor the way between two is tested for walls.
const (
	legSample float32 = 2
	legDrop   float32 = 2.5
	legKnee   float32 = 1
	// legHead is how far above the floor a pet's way is tested again where it
	// meets the terrain at its knee: a wall there too is a wall, not a step
	// (petwalk.go)
	legHead float32 = 3
)

// A big creature's knee is as high over the floor as its body is wider than a
// man's (petition 1883, 2026-11-13: "Tenacious Frost Giants pathing is
// all messed up when xping"): a frost giant, its body's edge 3.19 against a
// man's 1.395 (reach.go's models.txt), steps over the knee-high stones of its
// camp (1.4 tall, 27 of them round it) where it went round each one in its
// chase, to a point past its enemy and back. At most bodyKneeMost times a man's.
const bodyKneeMost float32 = 3

// bodyKnee is the creature's knee (legKnee) by its body: its model's edge
// times its size over a man's edge, never below a man's knee nor past
// bodyKneeMost of it; a man's for a body the server does not know.
func bodyKnee(npc *NPC) float32 {
	return legKnee * bodyScale(npc)
}

// bodyScale is how many times a man's the creature's body is, for its knee
// (bodyKnee) and its heights as a target is looked at (sight.go): its model's
// edge times its size over a man's edge, never below 1 nor past
// bodyKneeMost; 1 for a body the server does not know.
func bodyScale(npc *NPC) float32 {
	r, ok := ModelRadius(uint32(npc.ModelID))
	if !ok || r <= 0 {
		return 1
	}
	size := npc.Size
	if size <= 0 {
		size = 1
	}
	return min(max(r*size/humanRadius, 1), bodyKneeMost)
}

// CLIENT's ground probe and the room a creature is kept clear in
// (clearLocked): the ball's start over the height sent (1.5, and the ball's
// 0.1); how far over its own floor something counts as standing above it;
// how far round it no wall may be, and how high over its floor that is
// looked at; and how far past a leg's end the client may carry it.
const (
	clearProbe     float32 = 1.6
	clearAbove     float32 = 0.15
	clearReach     float32 = 0.4
	clearFeet      float32 = 0.3
	clearOvershoot float32 = 0.5
)

// clearDirs are the directions a creature's room is looked at in.
var clearDirs = [8][2]float32{{1, 0}, {0.7071, 0.7071}, {0, 1}, {-0.7071, 0.7071}, {-1, 0}, {-0.7071, -0.7071}, {0, -1}, {0.7071, -0.7071}}

// clearLocked is whether CLIENT sets a creature sent at height y over (x, z)
// down on its own floor, floor (the package's doc): nothing placed under
// its ground probe's start above that floor, and no placed wall within
// clearReach at its feet. Must be called with the lock held.
func clearLocked(p Placed, world uint8, x, y, z, floor float32) bool {
	if p.Placed(world, x, y+clearProbe, z, x, floor+clearAbove, z) {
		return false // a bench, a stair, a ledge: it would be set on it
	}
	feet := floor + clearFeet
	for _, d := range clearDirs {
		if p.Placed(world, x, feet, z, x+d[0]*clearReach, feet, z+d[1]*clearReach) {
			return false // a wall it would be set up
		}
	}
	return true
}

// SetMoveRules sets table npcmove's rules, keyed as database.NPCClassKey
// keys a name.
func (w *World) SetMoveRules(rules map[string]database.NPCMoveRule) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.moveRules = rules
	w.moveGen++ // each NPC's own answer read again (moveKindLocked)
}

// LoadMoveRules reads table npcmove into the world: at the start and after a
// GM's edit. Call it without the database held. It reports how many names it
// read.
func (w *World) LoadMoveRules(db *database.SQLiteDB) (int, error) {
	rules, err := db.NPCMoveRules()
	if err != nil {
		return 0, fmt.Errorf("npcmove: %w", err)
	}
	w.SetMoveRules(rules)
	return len(rules), nil
}

// SetRowWander sets table npcwander's rows: a creature's own wander by its
// npcs row, with its radius (0: its name's or the server's; below 0: it does
// not wander at all).
func (w *World) SetRowWander(rows map[EntityID]float32) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.rowWander = rows
	w.moveGen++
}

// LoadRowWander reads table npcwander into the world (at the start). It
// reports how many rows it read.
func (w *World) LoadRowWander(db *database.SQLiteDB) (int, error) {
	rows, err := db.NPCWanderRows()
	if err != nil {
		return 0, fmt.Errorf("npcwander: %w", err)
	}
	m := make(map[EntityID]float32, len(rows))
	for id, r := range rows {
		m[EntityID(id)] = r
	}
	w.SetRowWander(m)
	return len(m), nil
}

// RowWanderOf is a creature's own wander radius as the world holds it (table
// npcwander, by its npcs row's id), and whether it has a row.
func (w *World) RowWanderOf(id EntityID) (float32, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	r, ok := w.rowWander[id]
	return r, ok
}

// MoveSummary says how creatures move, for the log at the start.
func (w *World) MoveSummary() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	stand, roam, both, water := 0, 0, 0, 0
	for _, r := range w.moveRules {
		switch {
		case r.ByKind:
		case r.Roam:
			roam++
		default:
			stand++
		}
		switch r.Water {
		case keepsToBoth:
			both++
		case keepsToWater:
			water++
		}
	}
	where := "no water known (no <world>.env)"
	if w.env != nil {
		where = "the water known"
	}
	return fmt.Sprintf("movement: %d names in npcmove (%d stand, %d wander whatever their kind, the rest as their kind: wildlife wanders; "+
		"%d go in and out of the water, %d keep to it), %s", len(w.moveRules), stand, roam, both, water, where)
}

// moveRuleLocked is a creature's row of npcmove, false with none. Must be
// called with the lock held.
func (w *World) moveRuleLocked(npc *NPC) (database.NPCMoveRule, bool) {
	r, ok := w.moveRules[database.NPCClassKey(npc.Name)]
	return r, ok
}

// walkSpeedLocked is the pace a creature wanders at (roam.go) and walks
// home off a path (path.go): its name's npcmove speed, else its body's own
// (bodywalk.go), at most NPCWalkSpeed.
// A body whose walk covers less ground a cycle than a man's is given a slower
// one (petition 5189, 2026-11-16: "Gharial conned runs too fast
// when roaming"): CLIENT plays byte 58's walk at the body's own rate,
// whatever the velocity (VIClient::UpdateCreatures, SetLocomotion), so at a
// man's 5.0 a crocodile's short stride slides along the ground. A chase
// keeps its run (chase.go). Must be called with the lock held.
func (w *World) walkSpeedLocked(npc *NPC) float32 {
	if r, ok := w.moveRuleLocked(npc); ok && r.Speed > 0 {
		return r.Speed
	}
	return w.bodyWalkLocked(npc)
}

// WalkSpeedOf is the pace the creatures called name wander at
// (walkSpeedLocked) at the most: their npcmove speed, else NPCWalkSpeed (a
// body's own may be slower: bodywalk.go).
func (w *World) WalkSpeedOf(name string) float32 {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if r, ok := w.moveRules[database.NPCClassKey(name)]; ok && r.Speed > 0 {
		return r.Speed
	}
	return NPCWalkSpeed
}

// moveWhy is why an NPC wanders or stands (movementLocked), said in a GM's
// words by MoveWhyText.
type moveWhy uint8

const (
	whyDead moveWhy = iota
	whyPet
	whyDummy
	whyPath
	whyNoBody
	whyTalkedTo
	whyNoRadius
	whyRowStands
	whyRowWanders
	whyTownsfolk
	whyWildlife
	whyUndead
	whyNotWildlife
	whyOffGround
	whySpawnOnly
	whyCampSpawn
	whyCompanion
	whyRowOwnWanders
	whySiege
	whyRowOwnStands
	whyOffHours
)

// MoveWhyText says why, in a GM's words (the panel's NPC page); word is the
// name's animal noun for whyWildlife and whyUndead.
func MoveWhyText(why moveWhy, word string) string {
	switch why {
	case whyDead:
		return "dead"
	case whyPet:
		return "a pet: it follows its owner"
	case whyDummy:
		return "a training dummy: it stands"
	case whyPath:
		return "it walks its path"
	case whyNoBody:
		return "no body: it stands"
	case whyTalkedTo:
		return "an NPC players talk to (the NPC bit): it stands; a path walks it"
	case whyNoRadius:
		return "nothing wanders on this server (world.roam_radius 0)"
	case whyRowStands:
		return "it stands on its spawn until pulled: Creature movement says so"
	case whyRowWanders:
		return "it wanders: Creature movement says so"
	case whyTownsfolk:
		return "townsfolk (a player race's body): it stands"
	case whyWildlife:
		return fmt.Sprintf("it wanders: wildlife (its name's %q)", word)
	case whyUndead:
		return "undead: it stands on its spawn until pulled"
	case whyNotWildlife:
		return "not wildlife: it stands on its spawn until pulled (Creature movement's Wanders 1 makes it wander)"
	case whyOffGround:
		return "it stands off the ground (a keep's floor, a bridge, a dock): it does not wander"
	case whySpawnOnly:
		return "spawned only (NPC spawn only): it stands on its spawn out of every view, there for the quests and triggers that copy it"
	case whyCampSpawn:
		return "a camp's static spawn (Camp spawns, a GM's /camp): it stands on its spawn until pulled, whatever its kind, and pops one of its kinds each time it comes back"
	case whyRowOwnWanders:
		return "it wanders: its own row says so (npcwander), whatever its name's"
	case whyCompanion:
		return "a creature's own pet (companion.go): it keeps beside its owner, walking where its owner wanders"
	case whySiege:
		return "a siege's King or gate (siege.go): it stands where the siege put it"
	case whyOffHours:
		return "outside its time of day (NPC times of day): it stands on its spawn out of every view until its time comes"
	case whyRowOwnStands:
		return "it stands on its spawn until pulled: its own row says so (npcwander, a negative radius), whatever its name's"
	}
	return ""
}

// movementLocked is whether an NPC wanders round its spawn, and why (the
// file's comment and roam.go's); word is the name's animal noun, if any. Must
// be called with the lock held (a read lock will do).
func (w *World) movementLocked(npc *NPC) (wanders bool, why moveWhy, word string) {
	if why, stands := w.standsLocked(npc); stands {
		return false, why, ""
	}
	if wanders, why, word = w.moveByRuleLocked(npc); !wanders {
		return false, why, word
	}
	if w.offItsGroundLocked(npc) {
		return false, whyOffGround, word
	}
	return true, why, word
}

// standsLocked is what keeps an NPC from wandering whatever its row and its
// name say: what it is now, a path, a camp, an owner. Must be called with the
// lock held (a read lock will do).
func (w *World) standsLocked(npc *NPC) (why moveWhy, stands bool) {
	switch {
	case npc.SpawnOnly, npc.contentHeld:
		return whySpawnOnly, true // spawnonly.go
	case npc.offHours:
		return whyOffHours, true // npctime.go
	case npc.Dead:
		return whyDead, true
	case npc.Owner != 0:
		return whyPet, true
	case npc.Dummy != NotDummy:
		return whyDummy, true
	case npc.siege != nil:
		return whySiege, true
	case w.pathedLocked(npc.ServerID):
		return whyPath, true
	case w.campSpawnLocked(npc.ServerID):
		// a camp's static spawn, by its row (campspawn.go): ahead of every
		// rule by name, as a path is
		return whyCampSpawn, true
	case w.companionOf[npc.ServerID] != 0 && companionFighter(npc):
		// a creature's own pet (companion.go): it does not wander of itself,
		// it walks beside its owner (companionsFollowLocked)
		return whyCompanion, true
	case npc.ModelID == 0:
		return whyNoBody, true
	case npc.NPCType&0x80 != 0:
		return whyTalkedTo, true
	case npc.RoamRadius <= 0:
		return whyNoRadius, true
	}
	return 0, false
}

// moveByRuleLocked is whether an NPC wanders by its row, its name and its
// body (npcwander, npcmove, the players' bodies, its kind), and why. Must be
// called with the lock held (a read lock will do).
func (w *World) moveByRuleLocked(npc *NPC) (wanders bool, why moveWhy, word string) {
	if r, own := w.rowWander[npc.ServerID]; own && r < 0 {
		// its row's own "it does not roam" (a negative radius: the GM
		// a GM's petitions 2088-2089, Croc Island's crocodiles in the
		// hut), ahead of its name's and its kind
		return false, whyRowOwnStands, ""
	} else if own {
		return true, whyRowOwnWanders, "" // its row's rule, ahead of its name's and its kind (npcwander)
	}
	if r, ok := w.moveRuleLocked(npc); ok && !r.ByKind {
		if !r.Roam {
			return false, whyRowStands, ""
		}
		return true, whyRowWanders, ""
	}
	if w.playerModels[uint32(npc.ModelID)] {
		return false, whyTownsfolk, ""
	}
	word, wild := w.wildlifeLocked(npc)
	switch {
	case wild:
		return true, whyWildlife, word
	case word != "":
		return false, whyUndead, word
	}
	return false, whyNotWildlife, ""
}

// offItsGroundLocked reports a creature spawned off the ground; or high on a
// placed floor (a tower's), which was off it before the ground knew placed
// floors (groundnpc.go). Must be called with the lock held.
func (w *World) offItsGroundLocked(npc *NPC) bool {
	return w.ground != nil && ((!w.spawnOnGroundLocked(npc) && !w.spawnInWaterLocked(npc)) || npc.spawnDeck)
}

// moveKind is what the tables say of an NPC's walk by its row, its name and
// its body, kept on it (moveKindLocked).
type moveKind struct {
	gen     uint64 // World.moveGen it was read at, one up (0: never read)
	id      EntityID
	name    string
	model   int64
	size    float32
	wanders bool    // moveByRuleLocked's
	speed   float32 // walkSpeedLocked's
}

// moveKindLocked is npc's moveKind, read of the tables again only when one of
// them was set since or its row, its name, its body or its size is another: the wander
// asks it of every creature walking near a player every tick. Must be called
// with the lock held to write, or by the split wander's worker whose turn npc
// is (roam.go).
func (w *World) moveKindLocked(npc *NPC) *moveKind {
	k := &npc.moveKind
	if gen := w.moveGen + 1; k.gen != gen || k.id != npc.ServerID || k.name != npc.Name || k.model != npc.ModelID || k.size != npc.Size {
		wanders, _, _ := w.moveByRuleLocked(npc)
		*k = moveKind{gen, npc.ServerID, npc.Name, npc.ModelID, npc.Size, wanders, w.walkSpeedLocked(npc)}
	}
	if moveKindCheck {
		if wanders, _, _ := w.moveByRuleLocked(npc); wanders != k.wanders || w.walkSpeedLocked(npc) != k.speed {
			panic(fmt.Sprintf("the wander: %d (%s) kept as wandering %v at %v, the tables say %v at %v", npc.ServerID, npc.Name,
				k.wanders, k.speed, wanders, w.walkSpeedLocked(npc)))
		}
	}
	return k
}

// moveKindCheck has every kept moveKind checked against the tables, and panic
// on one they no longer say (this package's tests: main_test.go; a test that
// sets a table by hand raises moveGen).
var moveKindCheck = false

// roamsLocked is wanders for the wander's own pass, the tables' part kept
// (moveKindLocked, whose lock it asks).
func (w *World) roamsLocked(npc *NPC) bool {
	if npc.NPCType&0x80 != 0 || npc.RoamRadius <= 0 {
		return false // standsLocked's cheapest first: most of a town
	}
	if _, stands := w.standsLocked(npc); stands {
		return false
	}
	return w.moveKindLocked(npc).wanders && !w.offItsGroundLocked(npc)
}

// roamRadiusLocked is how far from its spawn a creature wanders: its npcs
// row's radius (npcwander), else its name's row's, else its own. Must be called with the lock held.
func (w *World) roamRadiusLocked(npc *NPC) float32 {
	if r, ok := w.rowWander[npc.ServerID]; ok && r > 0 {
		return r // its row's own (npcwander)
	}
	if r, ok := w.moveRuleLocked(npc); ok && r.Radius > 0 {
		return r.Radius
	}
	return npc.RoamRadius
}

// legOKLocked reports a wander leg from where a creature stands to (x, z)
// that it can walk (the file's comment). Must be called with the lock held.
func (w *World) legOKLocked(npc *NPC, x, z float32) bool {
	return w.legCheckLocked(npc, x, z, nil)
}

// legCheckLocked is legOKLocked keeping, when heights is not nil and the
// creature is on the ground, the floor it finds: its start's, then each
// point's, legSample apart (roam.go keeps them for the walk: roamState.legY).
// What a failed check left in heights means nothing. Must be called with the
// lock held.
func (w *World) legCheckLocked(npc *NPC, x, z float32, heights *[]float32) bool {
	return w.legLocked(npc, x, z, heights, legWhole)
}

// legFloorsLocked is legCheckLocked's floor alone, for a leg of a creature
// on the ground found walkable before (roam.go's spots): the same heights
// read the same way, none of the walls, CLIENT's set-down or the water
// asked again; false where a point has no floor or one past a fall (the leg
// is not as it was found, and is checked whole). Must be called with the
// lock held.
func (w *World) legFloorsLocked(npc *NPC, x, z float32, heights *[]float32) bool {
	return w.spawnOnGroundLocked(npc) && w.legLocked(npc, x, z, heights, legFloor)
}

// What a leg's check asks: its floor alone (legFloorsLocked); its floor at
// every routeSample, no steeper than a wander leg's slope, and what is placed
// across it (a chase's way, chaseroute.go: a running creature steps a unit a
// tick, and a gap between two points legSample apart took it off a ledge; the
// terrain's own steep faces are its slope's at every sample, most of a
// search's cost asked again, and the whole leg at once at its knee: a wall of
// the terrain's standing on a floor flat either side of it); or all of it, the floor, the walls, CLIENT's set-down and the water
// (legCheckLocked).
type legChecks int

const (
	legFloor legChecks = iota
	legRoute
	legWhole
)

// legLocked is the leg's check from where the creature stands: its floor, and
// what more checks says (legCheckLocked). Must be called with the lock held.
func (w *World) legLocked(npc *NPC, x, z float32, heights *[]float32, checks legChecks) bool {
	return w.legFromLocked(npc, npc.X, npc.Y, npc.Z, x, z, heights, checks)
}

// legFromLocked is legLocked's check of the leg from (fx, fy, fz) rather than
// where the creature stands, as that creature would walk it: a chase's route
// round a ledge is planned so (chaseroute.go). Must be called with the lock
// held.
func (w *World) legFromLocked(npc *NPC, fx, fy, fz, x, z float32, heights *[]float32, checks legChecks) bool {
	d := distXZ(fx, fz, x, z)
	n := int(d/legSample) + 1
	drop, rise := legDrop, float32(math.MaxFloat32) // a rise past the ground's step finds no floor
	if checks == legRoute {
		// every routeSample, its slope no steeper than a wander leg's (legDrop in
		// legSample, up or down) between any two
		n = int(d/routeSample) + 1
		drop = legDrop * (d / float32(n)) / legSample
		rise = drop
	}
	onGround, spawnLift := w.legStandLocked(npc) // a pet's the terrain where it stands (petwalk.go)
	keeps := keepsToBoth
	if w.env != nil && checks == legWhole {
		keeps = w.keepsToLocked(npc)
	} else if w.env != nil && checks == legRoute && !npc.walksTerrain() && w.keepsToLocked(npc) == keepsToWater {
		// a chase's way round, of a creature of the water: in its water, as
		// its straight steps are (chase.go: a fish ran up a bank of the
		// Plane of Disease's slime by a way round to its enemy over it).
		// Not a summoned pet's or a mercenary's: its "spawn" is where it was
		// summoned, and one summoned in the water was kept to it, every leg
		// of its way over the land refused, so sent at a creature down a bank
		// it stood (Heirloom petition 4936, 2026-12-19: Charm's Storm of
		// Blades, summoned in Quintashi's slime, "Enc pet also wont go down
		// slope to attack"). It swims where it is in the water (pet.go).
		keeps = keepsToWater
	}
	y := fy
	var walls, solid Walls
	kneeOnly := false // solid's wall at the knee is enough (a creature's chase)
	var placed, placedWalls Placed
	switch checks { // else the floor alone
	case legRoute:
		placedWalls, _ = w.ground.(Placed)
		// and no wall of the terrain's across the whole leg: a pet's way
		// (petwalk.go) from its knee to its head; a creature's chase at its
		// knee alone, low walls too. A building's or a city's wall that is
		// terrain stands on a floor flat either side of it, no slope the
		// floor's samples meet, and a chase's way round ran through one
		solid, _ = w.ground.(Walls)
		kneeOnly = !npc.walksTerrain()
	case legWhole:
		walls, _ = w.ground.(Walls)
		placed, _ = w.ground.(Placed)
	}
	if !onGround {
		placed = nil // set down where it was sent: nothing of the ground's to keep it off
	}
	lift := max(spawnLift, 0) // its own floor over the terrain (a house's over the street)
	// a wander of a creature spawned on the terrain keeps to the terrain's
	// floors, as it did before the ground knew placed ones (a bench, a stair:
	// clearLocked kept it off them); one spawned on a placed floor walks it
	offPlaced := checks == legWhole && onGround && !npc.walksTerrain() && !npc.spawnPlaced
	knee, px, py, pz := bodyKnee(npc), fx, y, fz
	if onGround {
		knee += spawnLift
		if f, ok := w.floorLocked(npc.World, fx, y, fz); ok {
			py = f
		}
		if heights != nil {
			*heights = append(*heights, py)
		}
	}
	// a creature of the land standing in the water (a fight left it there) may
	// walk out of it: its leg may be in the water until its first point out
	// of it, and not after (landwater.go)
	leaving := keeps == keepsToLand && w.waterAtLocked(npc.World, fx, py+bodyAbove, fz)
	// and one of the water off its slime's surface (up a bank) may come down
	// through the slime to it, not out of the slime (water.go)
	stranded := keeps == keepsToWater && !w.keepsInLocked(npc, fx, py, fz)
	for i := 1; i <= n; i++ {
		t := float32(i) / float32(n)
		sx, sz := fx+(x-fx)*t, fz+(z-fz)*t
		if onGround {
			f, onPlaced, roofed, ok := w.standLocked(npc.World, sx, y, sz)
			if !ok || f < y-drop || f > y+rise || (onPlaced && offPlaced) || roofed {
				return false // no floor, a fall, a climb up a face, onto something placed, or under a floor
			}
			y = f
			if heights != nil {
				*heights = append(*heights, y)
			}
		}
		if walls != nil && walls.Wall(npc.World, px, py+knee, pz, sx, y+knee, sz) {
			return false // a wall in the way
		}
		if placedWalls != nil && placedWalls.Placed(npc.World, px, py+knee, pz, sx, y+knee, sz) {
			return false // a house's wall, a fence, a trunk in the way
		}

		if placed != nil {
			// set down on its own floor here and halfway from the last point
			mx, my, mz := (px+sx)/2, (py+y)/2, (pz+sz)/2
			if !clearLocked(placed, npc.World, mx, my, mz, my+lift) || !clearLocked(placed, npc.World, sx, y, sz, y+lift) {
				return false
			}
			if i == n && d > 0 {
				ox, oz := sx+(x-fx)/d*clearOvershoot, sz+(z-fz)/d*clearOvershoot
				if !clearLocked(placed, npc.World, ox, y, oz, y+lift) {
					return false // where the client may carry it on to before it stops
				}
			}
		}
		if solid != nil && i == n && d > 0 {
			// the whole leg at once, from its first floor to its last: a wall from
			// its knee to its head is a cave's side, not a step of the slope
			y0 := fy
			if onGround && heights != nil && len(*heights) > 0 {
				y0 = (*heights)[len(*heights)-n-1]
			}
			if solid.Wall(npc.World, fx, y0+knee, fz, sx, y+knee, sz) && (kneeOnly || solid.Wall(npc.World, fx, y0+legHead, fz, sx, y+legHead, sz)) {
				return false
			}
		}
		lastY := py
		px, py, pz = sx, y, sz
		if checks == legRoute && w.routeDry && w.waterAtLocked(npc.World, sx, y+bodyAbove, sz) {
			w.routeWet += d / float32(n) // its length in the water (landwater.go)
		}
		switch keeps {
		case keepsToLand:
			if !w.waterAtLocked(npc.World, sx, y+bodyAbove, sz) {
				leaving = false
			} else if !leaving {
				return false
			}
		case keepsToWater:
			if w.keepsInLocked(npc, sx, y, sz) {
				stranded = false
			} else if !stranded || y > lastY || !w.waterAtLocked(npc.World, sx, y+bodyAbove, sz) || w.inGroundLocked(npc.World, sx, y, sz) {
				return false // out of its water, or under the sand where its leaf runs on (water.go, petition 5582)
			}
			if !onGround && w.ground != nil {
				if f, ok := w.floorLocked(npc.World, sx, y, sz); ok && f > y {
					return false // the sea floor rises above it
				}
			}
		}
	}
	return true
}
