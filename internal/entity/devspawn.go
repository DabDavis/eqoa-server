package entity

import (
	"maps"
	"sort"
	"strings"
	"time"
)

// What the GM commands need of the world (handlers/devcmds.go): the NPCs'
// names to search, a copy of one placed somewhere, and the travel NPCs'
// places by the names a player knows them by.

// allocFreeIDLocked returns an entity id that no player or NPC holds.
// allocID alone counts up from 1000, and NPC ids are their database rows
// (360..3255 today), so the counter walks straight through them. Must be
// called with the lock held.
func (w *World) allocFreeIDLocked() EntityID {
	for {
		id := w.allocID()
		if _, npc := w.NPCs[id]; npc {
			continue
		}
		if _, p := w.Players[id]; p {
			continue
		}
		return id
	}
}

// NPCNames is every loaded NPC's name, each once, sorted without case.
func (w *World) NPCNames() []string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	seen := make(map[string]bool, len(w.NPCs))
	var names []string
	for _, npc := range w.NPCs {
		if npc.Temporary || seen[npc.Name] {
			continue
		}
		seen[npc.Name] = true
		names = append(names, npc.Name)
	}
	sort.Slice(names, func(i, j int) bool {
		a, b := strings.ToLower(names[i]), strings.ToLower(names[j])
		if a != b {
			return a < b
		}
		return names[i] < names[j]
	})
	return names
}

// NPCByName is the NPC of that name (without case) that a GM command means:
// a live one before a dead one, and of those the lowest id, so the answer
// does not change from one call to the next (map order is random).
func (w *World) NPCByName(name string) (x, y, z, facing float32, world uint8, ok bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if npc := w.npcByNameLocked(name); npc != nil {
		return npc.X, npc.Y, npc.Z, npc.Facing, npc.World, true
	}
	return 0, 0, 0, 0, 0, false
}

// NPCNamesInWorld reports which of names an NPC in the world answers to, as
// NPCByName finds one (a "#n" row, or the name in any case, never a temporary
// copy), under one read lock and one pass over the NPCs however many names are
// asked. NPCByName's own pass is over every NPC (~61,000 on Heirloom) for each
// name: the GM panel's trigger list asked it once a spawn step of every trigger,
// a read lock each, every 3 s while its page stood open, and from 2026-12-03
// 07:05 UTC that page, left open, held the tick behind those read locks at
// 100-240 ms a turn (it ran at 13-16 ms before).
func (w *World) NPCNamesInWorld(names []string) map[string]bool {
	found := make(map[string]bool, len(names))
	byName := make(map[string][]string, len(names)) // lower-cased name: the names asked as
	w.mu.RLock()
	defer w.mu.RUnlock()
	for _, name := range names {
		if _, done := found[name]; done {
			continue
		}
		found[name] = false
		if id, ok := ParseRowKey(name); ok {
			npc := w.NPCs[id]
			found[name] = npc != nil && !npc.Temporary
			continue
		}
		low := strings.ToLower(name)
		byName[low] = append(byName[low], name)
	}
	if len(byName) == 0 {
		return found
	}
	left := len(byName)
	for _, npc := range w.NPCs {
		if npc.Temporary {
			continue
		}
		asked, ok := byName[strings.ToLower(npc.Name)]
		if !ok {
			continue
		}
		for _, name := range asked {
			found[name] = true
		}
		delete(byName, strings.ToLower(npc.Name))
		if left--; left == 0 {
			break
		}
	}
	return found
}

func (w *World) npcByNameLocked(name string) *NPC {
	if id, ok := ParseRowKey(name); ok {
		// "#n": that npcs row, whatever its name (npcrow.go)
		if npc := w.NPCs[id]; npc != nil && !npc.Temporary {
			return npc
		}
		return nil
	}
	var best *NPC
	w.eachNamedLocked(name, false, func(npc *NPC) { // npcfind.go
		if npc.Temporary || !strings.EqualFold(npc.Name, name) {
			return
		}
		switch {
		case best == nil,
			best.Dead && !npc.Dead,
			best.Dead == npc.Dead && npc.ServerID < best.ServerID:
			best = npc
		}
	})
	return best
}

// npcByNameForLocked is the original a copy of the NPC named name put in world
// is of: one standing in that world before one of another, then
// npcByNameLocked's order (a live one, the lowest id); never a dungeon's
// template (dungeons.go, world 14's held-out rows: their level 60-65 and their
// "dungeon trash/named/boss" template by row) for a copy outside the
// dungeons' world while any other has the name. Until 2026-11-13 the copy was
// of npcByNameLocked's pick whatever its world: a quest's spawn of
// Necromancer Warpheus, Ancient Death, Skahyir or Lady Vox's Voxite mage, whose
// open world original was dead, was of the dungeon's copy, a level 65 boss at
// five times the hit points, in the middle of a level 40 quest (petition 1886's
// walk of the stat quests: Sage's Wit's third cases). "#n" is that row, as
// npcByNameLocked's. Must be called with the lock held.
func (w *World) npcByNameForLocked(name string, world uint8) *NPC {
	if _, ok := ParseRowKey(name); ok {
		if npc := w.npcByNameLocked(name); npc != nil && !contentWants(npc) {
			return npc
		}
		return nil // none, or a locked pack's: no copy of it either (contenthold.go)
	}
	rank := func(npc *NPC) int {
		r := 0
		if w.dungeonTemplateLocked(npc) && world != npc.World {
			r += 4 // a dungeon's template for a copy outside its world: the last
		}
		if npc.World != world {
			r += 2
		}
		if npc.Dead {
			r++
		}
		return r
	}
	var best *NPC
	bestRank := 0
	w.eachNamedLocked(name, false, func(npc *NPC) { // npcfind.go
		if npc.Temporary || !strings.EqualFold(npc.Name, name) || contentWants(npc) {
			return
		}
		r := rank(npc)
		if best == nil || r < bestRank || r == bestRank && npc.ServerID < best.ServerID {
			best, bestRank = npc, r
		}
	})
	return best
}

// SpawnNPCCopy places a copy of the NPC named name (as npcByNameForLocked picks it)
// at (x, y, z) in world, facing facing: its model, size, gear, level and
// faction, full health, no fight, in view (an original that stands out of
// the world, spawnonly.go, is copied as any other: the copy is in it). The
// copy is Temporary: no database row, gone after its corpse time once
// killed. It returns the copy's id and the name as the template spells it.
func (w *World) SpawnNPCCopy(name string, x, y, z, facing float32, world uint8) (EntityID, string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	t := w.npcByNameForLocked(name, world)
	if t == nil {
		return 0, "", false
	}
	c := w.spawnCopyLocked(t, x, y, z, facing, world)
	return c.ServerID, t.Name, true
}

// SpawnNPCCopyIn is SpawnNPCCopy in one copy of an instanced world: the copy stands
// in instance inst from its first moment (never a copy of every instance, as 0 is),
// and a dungeon's instance holds it among its creatures (taken away when it closes,
// kept over a keep restart: dungeons.go). inst 0 is SpawnNPCCopy.
func (w *World) SpawnNPCCopyIn(name string, x, y, z, facing float32, world uint8, inst uint32) (EntityID, string, bool) {
	if inst == 0 {
		return w.SpawnNPCCopy(name, x, y, z, facing, world)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	t := w.npcByNameForLocked(name, world)
	if t == nil {
		return 0, "", false
	}
	c := w.spawnCopyLocked(t, x, y, z, facing, world)
	c.Instance = inst
	c.stepPlaced = true // its own spawn, not its row's (keepdungeon.go)
	if in := w.dungeons.insts[inst]; in != nil {
		in.npcs = append(in.npcs, c.ServerID)
	}
	return c.ServerID, t.Name, true
}

// spawnCopyLocked is SpawnNPCCopy's copy of t, put in the world. Must be called
// with the lock held.
func (w *World) spawnCopyLocked(t *NPC, x, y, z, facing float32, world uint8) *NPC {
	c := w.spawnCopyAsLocked(t, x, y, z, facing, world, 0)
	w.sinkLocked(c) // one of the sea put down at a swimmer's feet: its body in the water (seabody.go)
	// a copy of a row that walks a path walks it too, from its nearest leg (the
	// Trial of Contention's Watchman, spawned by Kithgrin's talk on the row's
	// round of the halls: npcrow.go); dropNPCLocked takes it with the copy
	if p := w.paths.byNPC[t.ServerID]; p != nil && p.World == world && !t.Temporary {
		w.setPathLocked(c.ServerID, p)
	}
	return c
}

// spawnCopyAsLocked is spawnCopyLocked's copy under the id given (0: a free
// one; keepcopy.go's corpses ask for their own), walking no path. Must be
// called with the lock held.
func (w *World) spawnCopyAsLocked(t *NPC, x, y, z, facing float32, world uint8, id EntityID) *NPC {
	c := *t
	c.CopyOf = t.row() // a copy of a copy is of the same row (npcrow.go)
	if id == 0 {
		id = w.allocFreeIDLocked()
	}
	c.ServerID = id
	c.X, c.Y, c.Z, c.Facing = x, y, z, facing
	c.SpawnX, c.SpawnY, c.SpawnZ, c.SpawnFacing = x, y, z, facing
	c.World = world
	c.HP = c.MaxHP
	c.Dead = false
	c.DeathTime = time.Time{}
	c.CorpseGone = time.Time{}
	c.corpseHeld = time.Time{}
	c.soloDecay, c.corpseChecks = 0, 0 // its own death's (corpsesolo.go)
	c.stopMoving()
	c.roam = roamState{}
	// none of the original's fight's movement: `c := *t` kept its chase, so a copy
	// made while the original fought or walked home took the original's home as its
	// own, and a quest's copy in another world ran off for it, past every player
	// (Heirloom petition 5033: The Dead Hills' Blight's three Jal Raeth Librarians,
	// copies of Envar's, set off for Envar's spot from the Dead Hills' ruins). Its
	// fights begin where it stands (chaseAcrossLocked); a caller that wants another
	// home sets it after (gukambush.go, keepdungeoncombat.go).
	c.chase = chaseState{}
	c.spots = nil // its own, round its own spawn
	c.Threats = nil
	// its own maps, never the original's: `c := *t` shared them, so every copy of a
	// row (each dungeon instance's) tallied its damage into one map, and a kill in one
	// instance went to the player who had hit that creature in another (Heirloom
	// petition 2574, Nephycelium: Tomb of Kings' Excavation Team twice "another
	// player's", Skywalker's resets' damage, 17,446 and 20,340 on a 14,860 HP creature;
	// killcredit.go). A copy is a new life: no damage on it yet; its hate's holders
	// and its abilities' clocks go on from the original's, as its own.
	c.resetKillCreditLocked()
	c.hcHate = maps.Clone(t.hcHate)
	c.healOnly, c.hurt = nil, nil // of a hate list it does not have (healonly.go, petwait.go)
	c.abilityReady = maps.Clone(t.abilityReady)
	c.CurrentEnemy = 0
	c.castsAt = 0 // a trigger's sic sets its own (gmtriggers.go)
	c.LastCombat = time.Time{}
	c.LastCombatTime = time.Time{}
	// none of the original's spells: the copy shared their list, a body a
	// thrown potion put on the original among them (illusion.go), and kept
	// them past their time (the effect system ends only those of a creature
	// a spell landed on: cast.go's affected)
	c.Effects = nil
	c.Temporary = true
	c.GMSpawn, c.gmCompanionOf, c.keptEvent = false, 0, false // a GM's spawn says so itself (gmcompanions.go)
	c.stepPlaced = false                                      // SpawnNPCCopyIn's says so itself
	c.contentHeld = false
	c.campBat, c.batCarrier = false, false // a camp's says so itself (batcamp.go)
	c.SpawnOnly, c.HiddenUntil = false, time.Time{} // in every view near it
	c.endDummyFight()
	c.tfight = nil                        // its template's fight is its own (classtemplate.go)
	c.turkeyWaves = 0                     // the waves of its own fights (thanksgiving.go)
	c.challenge = nil                     // a duel's is its own (metalmoogie.go)
	c.skyTwins = nil                      // only a dungeon instance attaches its twins (skytwins.go)
	c.noHeal, c.selfHealed = false, false // its own life's (metalv5.go)
	c.path = pathState{}
	c.portBound = false // a bind is its own (port.go)
	// none of the original's spawn's loot, in its hands or for its corpse (spawnlook.go): a copy rolls its
	// own at its corpse; a corpse left to lie takes its creature's back (leaveCorpseLocked)
	c.unshowLoot()
	c.lootAsk = nil
	c.picks = 0 // its own pockets (workbookmore.go)
	if c.carriesOfKit() {
		c.carryKit(0) // its row's whole kit, whatever the original's spawn rolled (heldgear.go)
	}
	if c.levelDraw != 0 {
		w.setNPCLevelLocked(&c, c.ownLevel()) // and its row's level, whatever the original's life drew (levelroll.go)
	}
	w.putNPCLocked(&c)
	w.SpatialIndex.Insert(c.ServerID, x, z)
	return &c
}

// DespawnNPC takes a GM's spawned NPC out of the world at once, and the
// companions its spawning brought with it (gmcompanions.go). An NPC with a
// database row is refused: it would only come back at the next start.
func (w *World) DespawnNPC(id EntityID) (string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	npc, ok := w.NPCs[id]
	if !ok || !npc.Temporary {
		return "", false
	}
	for _, p := range w.gmCompanionsLocked(npc) {
		w.removeNPCLocked(p)
	}
	w.removeNPCLocked(npc)
	return npc.Name, true
}

func (w *World) removeNPCLocked(npc *NPC) {
	w.SpatialIndex.Remove(npc.ServerID, npc.X, npc.Z)
	w.dropNPCLocked(npc)
}

// NPCsNamed is the spawn spot of every NPC (not a GM's temporary copy) whose
// name match takes, as Places' Place with the NPC's name for both names,
// sorted by name and then id: what a place named by its people resolves over
// (handlers' namesakes: "guk" is where the "froglok guk ..." stand).
func (w *World) NPCsNamed(match func(name string) bool) []Place {
	w.mu.RLock()
	defer w.mu.RUnlock()
	type spot struct {
		Place
		id EntityID
	}
	var spots []spot
	for _, npc := range w.NPCs {
		if npc.Temporary || !match(npc.Name) {
			continue
		}
		spots = append(spots, spot{Place{Name: npc.Name, NPC: npc.Name, World: npc.World,
			X: npc.SpawnX, Y: npc.SpawnY, Z: npc.SpawnZ, Facing: npc.SpawnFacing}, npc.ServerID})
	}
	sort.Slice(spots, func(i, j int) bool {
		if spots[i].Name != spots[j].Name {
			return spots[i].Name < spots[j].Name
		}
		return spots[i].id < spots[j].id
	})
	out := make([]Place, len(spots))
	for i, s := range spots {
		out[i] = s.Place
	}
	return out
}

// Place is a travel NPC's spot under the name players know it by: a
// coachman's town ("Neriak") or a harbormaster's or gatekeeper's route.
type Place struct {
	Name            string
	NPC             string
	World           uint8
	X, Y, Z, Facing float32
}

// Places lists the coachmen's and the cross-world travel NPCs' spots by
// their labels (coachLabel, warpLocationNames), sorted by name, of the
// worlds loadable takes (nil: all of them). A label with no NPC loaded is not
// a place.
func (w *World) Places(loadable func(world uint8) bool) []Place {
	w.mu.RLock()
	defer w.mu.RUnlock()
	var out []Place
	for _, npc := range w.NPCs {
		label, ok := warpLocationNames[npc.Name]
		if IsCoachman(npc.Name) {
			label, ok = coachLabel(npc)
		}
		if !ok || npc.Temporary {
			continue
		}
		if loadable != nil && !loadable(npc.World) {
			continue
		}
		out = append(out, Place{Name: label, NPC: npc.Name, World: npc.World,
			X: npc.SpawnX, Y: npc.SpawnY, Z: npc.SpawnZ, Facing: npc.SpawnFacing})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].NPC < out[j].NPC
	})
	return out
}
