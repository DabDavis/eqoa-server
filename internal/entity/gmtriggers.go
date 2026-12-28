package entity

import (
	"math"
	"sort"
	"strings"
	"time"
)

// What a GM's trigger needs of the world (handlers/gmtriggers.go): copies of
// an NPC placed round a point on the ground, hostile ones attacking any
// player on sight, and where a player stands.

// triggerFloorReach is how far from the trigger's height the ground's floor
// may be for a spawn to stand on it; past it (a cave under the place, a
// cliff's top above) the spawn keeps the place's height.
const triggerFloorReach float32 = 20

// SpawnEventNPC places a copy of the NPC named name (SpawnNPCCopy's pick) at
// (x, z) in world, on the ground's floor under cy when the server has the
// ground files and one lies within triggerFloorReach, else at cy, facing
// (cx, cz): a GM trigger's spawn. A hostile one may be attacked (the NPC bit
// 0x80 cleared) and attacks any player on sight (EventAggro). It returns the
// copy's id and the name as the NPC spells it.
func (w *World) SpawnEventNPC(name string, world uint8, cx, cy, cz, x, z float32, hostile bool) (EntityID, string, bool) {
	return w.SpawnEventNPCFacing(name, world, cx, cy, cz, x, z, -1, hostile)
}

// SpawnEventNPCFacing is SpawnEventNPC with the copy's facing given (a heading:
// radians, 0 south, pi/2 east, as headingTo's); a negative one faces (cx, cz) as
// SpawnEventNPC's (a trigger spawn step's face: Heirloom petition 2253).
func (w *World) SpawnEventNPCFacing(name string, world uint8, cx, cy, cz, x, z, face float32, hostile bool) (EntityID, string, bool) {
	return w.SpawnEventNPCFacingIn(name, world, 0, cx, cy, cz, x, z, face, hostile)
}

// SpawnEventNPCFacingIn is SpawnEventNPCFacing in one instance of an instanced world
// (SpawnNPCCopyIn: a heroic raid's trigger spawn); inst 0 is SpawnEventNPCFacing.
func (w *World) SpawnEventNPCFacingIn(name string, world uint8, inst uint32, cx, cy, cz, x, z, face float32, hostile bool) (EntityID, string, bool) {
	y := w.EventSpawnFloor(world, x, cy, z)
	return w.spawnEventNPCAt(name, world, inst, cx, cz, x, y, z, face, hostile)
}

// EventSpawnFloor is the height a quest's or a trigger's spawn at (x, z) for a
// place at height y stands at: a floor within eventStandReach of y, placed ones
// too (a dungeon's floor under the terrain), first; else the terrain's floor
// within triggerFloorReach (a place written a little off the ground); else y.
// Live petition 5832: Specialization's ghoul (quest 100536 step 5) is placed on
// a cave's floor at 38.8 under terrain at 42.9, and the terrain alone (asked
// from 3 over the place) stood it in the cave's ceiling.
func (w *World) EventSpawnFloor(world uint8, x, y, z float32) float32 {
	w.mu.RLock()
	g := w.ground
	w.mu.RUnlock()
	if g == nil {
		return y
	}
	if s, ok := g.(supportGround); ok {
		if f, ok := s.Support(world, x, y, z, eventStandReach, eventStandReach); ok {
			return f
		}
	}
	if fy, ok := g.Floor(world, x, y+3, z); ok && fy-y <= triggerFloorReach && y-fy <= triggerFloorReach {
		return fy
	}
	return y
}

// eventStandReach is how far over or under an event spawn's place a floor is
// the place's own: a step, never the terrain over a cave.
const eventStandReach float32 = 1

// SpawnEventNPCExactIn is SpawnEventNPCFacingIn at the place's own height (cy),
// never put down on the ground's floor: a trigger spawn step's exact (Heirloom
// petition 3517: the Thulite Golem's anvil in its hut is a floor the ground
// files lack, so the floor under it, 15.7 down in a tree, took him).
func (w *World) SpawnEventNPCExactIn(name string, world uint8, inst uint32, cx, cy, cz, x, z, face float32, hostile bool) (EntityID, string, bool) {
	return w.spawnEventNPCAt(name, world, inst, cx, cz, x, cy, z, face, hostile)
}

// spawnEventNPCAt is a trigger's spawn at (x, y, z), facing face (negative: (cx, cz)).
func (w *World) spawnEventNPCAt(name string, world uint8, inst uint32, cx, cz, x, y, z, face float32, hostile bool) (EntityID, string, bool) {
	facing := float32(0)
	if face >= 0 {
		facing = face
	} else if dx, dz := cx-x, cz-z; dx != 0 || dz != 0 {
		facing = headingTo(dx, dz)
	}
	id, spelled, ok := w.SpawnNPCCopyIn(name, x, y, z, facing, world, inst)
	if !ok {
		return 0, "", false
	}
	if hostile {
		w.mu.Lock()
		if c := w.NPCs[id]; c != nil {
			c.NPCType &^= 0x80
			c.EventAggro = true
		}
		w.mu.Unlock()
	}
	return id, spelled, true
}

// PatrolSpawn gives a trigger's spawn its patrol (database.TriggerStep.Patrol):
// the route walked in a loop, or back and forth (pingPong), pause at each point,
// at pace (0: walking); a temporary copy's path goes when it does (dropNPCLocked).
// False for an NPC gone or a route of no points.
func (w *World) PatrolSpawn(id EntityID, route [][3]float32, pingPong bool, pause time.Duration, pace float32) bool {
	if len(route) == 0 {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	n := w.NPCs[id]
	if n == nil {
		return false
	}
	pts := make([]PathPoint, 0, len(route))
	for _, q := range route {
		pts = append(pts, PathPoint{X: q[0], Y: q[1], Z: q[2], Pause: -1})
	}
	mode := PathLoop
	if pingPong {
		mode = PathPingPong
	}
	w.setPathLocked(id, &NPCPath{World: n.World, Mode: mode, Pause: pause, Run: pace >= pathRunFrom, Pace: pace, Points: pts})
	w.wakeNPCLocked(n)
	return true
}

// PlayerSpot is where a player stands and whether it is dead; ok false for
// one that is no longer the world's.
func (w *World) PlayerSpot(p *Player) (world uint8, x, y, z float32, dead, ok bool) {
	if p == nil {
		return 0, 0, 0, 0, false, false
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	cur, found := w.Players[p.ServerID]
	if !found || cur != p {
		return 0, 0, 0, 0, false, false
	}
	return p.World, p.X, p.Y, p.Z, p.IsDead(), true
}

// NPCSpot is where an NPC stands, its corpse too: false for one gone.
func (w *World) NPCSpot(id EntityID) (world uint8, x, y, z float32, ok bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	npc := w.NPCs[id]
	if npc == nil {
		return 0, 0, 0, 0, false
	}
	return npc.World, npc.X, npc.Y, npc.Z, true
}

// npcsNearLocked is the living NPCs named name (any case) within reach of (x, z) in
// world: what a trigger's walk, home and hide take, the spawn-only originals not
// among them. Must be called with the lock held.
func (w *World) npcsNearLocked(name string, world uint8, x, z, reach float32) []*NPC {
	return w.npcsNearInLocked(name, world, 0, x, z, reach)
}

// npcsNearInLocked is npcsNearLocked in one copy of an instanced world: inst 0
// takes every NPC of the world as before, another only those standing in that
// instance (a heroic raid's trigger run: handlers/gmtriggers.go). Must be called
// with the lock held.
func (w *World) npcsNearInLocked(name string, world uint8, inst uint32, x, z, reach float32) []*NPC {
	var out []*NPC
	w.eachNamedLocked(name, true, func(n *NPC) { // npcfind.go
		if n.Dead || n.SpawnOnly || n.World != world || !strings.EqualFold(strings.TrimSpace(n.Name), name) {
			return
		}
		if inst != 0 && n.Instance != inst {
			return
		}
		if distXZ(n.X, n.Z, x, z) <= reach {
			out = append(out, n)
		}
	})
	sort.Slice(out, func(i, j int) bool { return out[i].ServerID < out[j].ServerID })
	return out
}

// NearestNPC is the living NPC named name (any case) nearest (x, z) in world within
// reach, not hidden: what a trigger's protect step guards. False: none.
func (w *World) NearestNPC(name string, world uint8, x, z, reach float32) (EntityID, bool) {
	return w.NearestNPCIn(name, world, 0, x, z, reach)
}

// NearestNPCIn is NearestNPC in one instance (inst 0: any, as NearestNPC).
func (w *World) NearestNPCIn(name string, world uint8, inst uint32, x, z, reach float32) (EntityID, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	now := time.Now()
	var best *NPC
	var bestD float32
	for _, n := range w.npcsNearInLocked(strings.TrimSpace(name), world, inst, x, z, reach) {
		if n.hiddenAt(now) {
			continue
		}
		if d := distXZ(n.X, n.Z, x, z); best == nil || d < bestD {
			best, bestD = n, d
		}
	}
	if best == nil {
		return 0, false
	}
	return best.ServerID, true
}

// PlayerNear reports a living player within reach of (x, z) in world.
func (w *World) PlayerNear(world uint8, x, z, reach float32) bool {
	return w.PlayerNearIn(world, 0, x, z, reach)
}

// PlayerNearIn is PlayerNear in one instance (inst 0: any, as PlayerNear).
func (w *World) PlayerNearIn(world uint8, inst uint32, x, z, reach float32) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	for _, p := range w.Players {
		if p.World == world && (inst == 0 || p.Instance == inst) && !w.introHeldLocked(world, p.Instance) && !p.IsDead() && distXZ(p.X, p.Z, x, z) <= reach {
			return true
		}
	}
	return false
}

// PlayerNearAt reports a living player within reach of (x, z) in world, standing no
// more than height above or below y: a trigger's awaitnear (the Plane of Sky's isles
// lie over one another, so the flat reach alone would take a player on the isle above).
func (w *World) PlayerNearAt(world uint8, x, y, z, reach, height float32) bool {
	return w.PlayerNearAtIn(world, 0, x, y, z, reach, height)
}

// PlayerNearAtIn is PlayerNearAt in one instance (inst 0: any, as PlayerNearAt).
func (w *World) PlayerNearAtIn(world uint8, inst uint32, x, y, z, reach, height float32) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	for _, p := range w.Players {
		if p.World == world && (inst == 0 || p.Instance == inst) && !w.introHeldLocked(world, p.Instance) && !p.IsDead() && distXZ(p.X, p.Z, x, z) <= reach && p.Y-y <= height && y-p.Y <= height {
			return true
		}
	}
	return false
}

// InstancesNearAt is the instances (each once, in order) of the living players within
// reach of (x, z) in world, no more than height above or below y: where an awaitnear
// start of an instanced world's trigger fires, one run an instance (handlers/gmtriggers.go
// StartNear). Players in no instance (0) are left out.
func (w *World) InstancesNearAt(world uint8, x, y, z, reach, height float32) []uint32 {
	w.mu.RLock()
	defer w.mu.RUnlock()
	seen := map[uint32]bool{}
	var out []uint32
	for _, p := range w.Players {
		if p.World == world && p.Instance != 0 && !seen[p.Instance] && !w.introHeldLocked(world, p.Instance) && !p.IsDead() && distXZ(p.X, p.Z, x, z) <= reach && p.Y-y <= height && y-p.Y <= height {
			seen[p.Instance] = true
			out = append(out, p.Instance)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// PlayerInstance is the instance a player stands in (0: none); false for one no longer
// the world's.
func (w *World) PlayerInstance(p *Player) (uint32, bool) {
	if p == nil {
		return 0, false
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	cur, found := w.Players[p.ServerID]
	if !found || cur != p {
		return 0, false
	}
	return p.Instance, true
}

// NPCInstance is the instance an NPC stands in (0: none, or every copy); false for one gone.
func (w *World) NPCInstance(id EntityID) (uint32, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	npc := w.NPCs[id]
	if npc == nil {
		return 0, false
	}
	return npc.Instance, true
}

// InstanceOpen reports a dungeon's instance of that id open.
func (w *World) InstanceOpen(inst uint32) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.dungeons.insts[inst] != nil
}

// SpawnName is the name a copy of name would have: a row key's ("#119543") row's own
// name, else name as it is. What a trigger's spawn counts its max by.
func (w *World) SpawnName(name string, world uint8) string {
	if _, ok := ParseRowKey(name); !ok {
		return name
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	if t := w.npcByNameForLocked(name, world); t != nil {
		return t.Name
	}
	return name
}

// CountNear is how many living NPCs of that name stand within reach of (x, z) in world.
func (w *World) CountNear(name string, world uint8, x, z, reach float32) int {
	return w.CountNearIn(name, world, 0, x, z, reach)
}

// CountNearIn is CountNear in one instance (inst 0: any, as CountNear).
func (w *World) CountNearIn(name string, world uint8, inst uint32, x, z, reach float32) int {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return len(w.npcsNearInLocked(name, world, inst, x, z, reach))
}

// MarkSpawn sets what a trigger's spawn step asks of its copy beyond hostile and
// attackable: untouchable sets its NPC bit (no player hurts it, it attacks no one:
// the Erych Arbiter asleep in her ring), noloot makes its corpse one of nothing.
func (w *World) MarkSpawn(id EntityID, untouchable, noloot bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if c := w.NPCs[id]; c != nil {
		if untouchable {
			c.NPCType |= 0x80
			c.EventAggro = false
		}
		c.NoLoot = noloot
	}
}

// LevelSpawn gives a quest's copy a level of its own (its con to the player who
// raised it: database.QuestEvent.Con) and the balance's hit points of that
// level, whole. A copy gone or dead is left.
func (w *World) LevelSpawn(id EntityID, level int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if c := w.NPCs[id]; c != nil && !c.Dead && level > 0 {
		c.Level = level
		w.applyBalanceLocked(c)
	}
}

// MakeAttackable clears a copy's NPC bit, and no more: it does not attack on sight.
func (w *World) MakeAttackable(id EntityID) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if c := w.NPCs[id]; c != nil {
		c.NPCType &^= 0x80
	}
}

// RouseNPC has a run's copy attack any player on sight (EventAggro). False for one gone.
func (w *World) RouseNPC(id EntityID) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	c := w.NPCs[id]
	if c == nil || c.Dead {
		return false
	}
	c.NPCType &^= 0x80
	c.EventAggro = true
	if c.turkeyKing() {
		c.HP = c.MaxHP
	} // the staged blows precede the raid pull
	return true
}

// SetNPCOn sets the NPC id on the nearest living NPC named target within reach
// of it, in its world (a trigger's sic: the user, 2026-11-08, "spawn nagafen
// attacking mr moogie"): a threat on it, as a hit would leave, so it is its
// enemy (aiSystem's fight with an NPC, guards.go); the target fights back at
// its first hit, as any creature hit does. Never itself, a pet, a dummy, a
// hidden one. With casts it fights that NPC by its whole class template, its
// casts and specials as well as its melee (the user, 2026-11-09: Tunare, "a
// strong druid god", fights Mr. Moogie with a druid's spells; castsAt,
// classtemplate.go); the target's own fighting back is its melee alone, as
// before. It reports the target's name, or false when none is near.
func (w *World) SetNPCOn(id EntityID, target string, reach float32, casts bool) (string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	c := w.NPCs[id]
	if c == nil || c.Dead {
		return "", false
	}
	now := time.Now()
	var best *NPC
	var bestD float32
	for _, n := range w.npcsNearInLocked(strings.TrimSpace(target), c.World, c.Instance, c.X, c.Z, reach) {
		if n == c || n.Owner != 0 || n.Dummy != NotDummy || n.hiddenAt(now) || n.challenge != nil {
			continue // a Metal Moogie is his challenger's alone (metalmoogie.go)
		}
		if d := distXZ(c.X, c.Z, n.X, n.Z); best == nil || d < bestD {
			best, bestD = n, d
		}
	}
	if best == nil {
		return "", false
	}
	w.addThreatLocked(c, best.ServerID, 1)
	c.CurrentEnemy = best.ServerID
	w.wakeNPCLocked(c) // npcsets.go
	c.castsAt = 0
	if casts {
		c.castsAt = best.ServerID
	}
	return best.Name, true
}

// WalkNPCsTo sets the NPCs of that name within reach of (x, z) running to a place
// (a guide's "the guards scurry over"), a step apart so they do not stand in each
// other: a path walked once, until SendNPCsHome. A fight takes them off it as it
// takes anyone off a path. It says how many went.
func (w *World) WalkNPCsTo(name string, world uint8, x, z, reach float32, toWorld uint8, tx, ty, tz float32) int {
	return w.WalkNPCsRoute(name, world, x, z, reach, toWorld, nil, tx, ty, tz, 0)
}

// WalkNPCsRoute is WalkNPCsTo by a route: the points in order, then (tx, ty, tz), at a
// pace of its own (0: the run's; under pathRunFrom it is walked: an escort, Ryini down
// her mountain).
func (w *World) WalkNPCsRoute(name string, world uint8, x, z, reach float32, toWorld uint8, route [][3]float32, tx, ty, tz, pace float32) int {
	return w.WalkNPCsRouteIn(name, world, 0, x, z, reach, toWorld, route, tx, ty, tz, pace)
}

// WalkNPCsRouteIn is WalkNPCsRoute in one instance (inst 0: any, as WalkNPCsRoute).
func (w *World) WalkNPCsRouteIn(name string, world uint8, inst uint32, x, z, reach float32, toWorld uint8, route [][3]float32, tx, ty, tz, pace float32) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	now := time.Now()
	var npcs []*NPC
	for _, n := range w.npcsNearInLocked(name, world, inst, x, z, reach) {
		if !n.hiddenAt(now) {
			npcs = append(npcs, n)
		}
	}
	for i, n := range npcs {
		// it goes whatever it fought: "at some point it will run across the next bridge"
		n.Threats, n.CurrentEnemy, n.EventAggro = nil, 0, false
		a := float64(i) * 2 * math.Pi / float64(max(len(npcs), 1))
		px, pz := tx, tz
		if len(npcs) > 1 {
			px += float32(3 * math.Sin(a))
			pz += float32(3 * math.Cos(a))
		}
		pts := make([]PathPoint, 0, len(route)+1)
		for _, q := range route {
			pts = append(pts, PathPoint{X: q[0], Y: q[1], Z: q[2], Pause: 0})
		}
		pts = append(pts, PathPoint{X: px, Y: ty, Z: pz, Pause: -1})
		w.setPathLocked(n.ServerID, &NPCPath{World: toWorld, Mode: PathOnce, Run: pace == 0 || pace >= pathRunFrom, Pace: pace, Points: pts})
		w.wakeNPCLocked(n)
	}
	return len(npcs)
}

// SendNPCsHome takes the path WalkNPCsTo gave the NPCs of that name within reach of
// (x, z): each walks back to its spawn. Reach is from the place they left, so
// wherever they are now they are looked for across the world when it is wide
// enough. It says how many went.
func (w *World) SendNPCsHome(name string, world uint8, x, z, reach float32) int {
	return w.SendNPCsHomeIn(name, world, 0, x, z, reach)
}

// SendNPCsHomeIn is SendNPCsHome in one instance (inst 0: any, as SendNPCsHome).
func (w *World) SendNPCsHomeIn(name string, world uint8, inst uint32, x, z, reach float32) int {
	w.mu.Lock()
	var ids []EntityID
	for _, n := range w.npcsNearInLocked(name, world, inst, x, z, reach) {
		if w.paths.byNPC[n.ServerID] != nil {
			ids = append(ids, n.ServerID)
		}
	}
	w.mu.Unlock()
	for _, id := range ids {
		w.ClearNPCPath(id)
	}
	return len(ids)
}

// HideNPCs keeps the NPCs of that name within reach of (x, z) out of every view until
// then (zero: back in view at once), as the panel's refresh hold does (hiddenAt): a
// guide's "he disappears". It says how many.
func (w *World) HideNPCs(name string, world uint8, x, z, reach float32, until time.Time) int {
	return w.HideNPCsIn(name, world, 0, x, z, reach, until)
}

// HideNPCsIn is HideNPCs in one instance (inst 0: any, as HideNPCs).
func (w *World) HideNPCsIn(name string, world uint8, inst uint32, x, z, reach float32, until time.Time) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	npcs := w.npcsNearInLocked(name, world, inst, x, z, reach)
	for _, n := range npcs {
		n.HiddenUntil = until
		if !until.IsZero() {
			w.respawnNPCLocked(n)
		}
	}
	return len(npcs)
}

// HoldDeadNPCsIn keeps the creatures of that name that lie dead, their spawn places
// within reach of (x, z), from coming back before until (zero: as ever), their corpses
// left as they are: the dead's half of a trigger's hide. Its own fighters had just
// killed four of the six crocodiles it cleared an island of, and those, their corpses
// emptied, were back in half a minute (Live petition 7812). inst as HideNPCsIn's. It
// says how many.
func (w *World) HoldDeadNPCsIn(name string, world uint8, inst uint32, x, z, reach float32, until time.Time) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	held := 0
	w.eachNamedLocked(name, false, func(n *NPC) { // no copies: a dead one of those never comes back
		if !n.Dead || n.Temporary || n.SpawnOnly || n.World != world || inst != 0 && n.Instance != inst ||
			!strings.EqualFold(strings.TrimSpace(n.Name), name) || distXZ(n.SpawnX, n.SpawnZ, x, z) > reach {
			return
		}
		n.returnHeld = until
		held++
	})
	return held
}

// CopyStands reports a copy (a trigger's, a quest's or a GM's spawn: Temporary, not
// a spawn-only original) named any of names (any case) alive, or with corpses dead
// and its corpse still lying: what a quest's kill step (a loot step: its corpse too)
// could still be done on (handlers/questencounter.go).
func (w *World) CopyStands(names []string, corpses bool) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	now, stands := time.Now(), false
	w.eachCopyLocked(func(n *NPC) { // npcfind.go: asked once a second for each character on such a step
		if stands || !n.Temporary || n.SpawnOnly || n.Dead && (!corpses || !n.corpseLies(now, w.corpseDecay)) {
			return
		}
		for _, name := range names {
			if strings.TrimSpace(name) != "" && strings.EqualFold(strings.TrimSpace(n.Name), strings.TrimSpace(name)) {
				stands = true
			}
		}
	})
	return stands
}
