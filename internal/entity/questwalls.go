package entity

import (
	"fmt"
	"math"
	"sort"
	"sync"

	"github.com/eqoa/server/internal/database"
)

// Walls a quest lets a character through, and what a character holds that a
// creature's aggro looks at (the Cazic-Thule trials, 2026-11-11; work board
// 430's code ask 5, 656's ask 1).
//
// A wall is an NPC (an invisible blocker's body: CHAR.ESF 0x6F412342, a box
// CLIENT stops a walk at, drawn as nothing: claude-notes/invisible-blockers-
// 20261029.md) of table questwalls, by its npcs row: in the view, so solid, to
// every character but those past a step of its quest (database.QuestWall: the
// quest finished, or under way at a step after Step), to whom it is in no
// view at all, so CLIENT makes no actor of it and the walk goes through. "Each
// completed trial lets the questor pass a new invisible wall" (the t196
// walkthrough); "logging off and on to run through walls can be done also":
// so it was the client's collision, as here. A wall near a player is in its
// view before any other entity (visibilitySystem's pins), so a crowd round it
// never pushes it out of the slots.
//
// The quest engine (handlers) holds the characters' quests and items: it
// tells the World each second which walls each character in the world passes
// and which of the watched items (npcaggro's holding) it holds
// (SetQuestState), since the World's lock may not wait on the engine's.

// questWallPin is how near a player a wall must stand to be pinned into its
// view before nearer entities (visibilitySystem).
const questWallPin float32 = 120

// questWallState is the World's walls and what each character passes and holds.
type questWallState struct {
	walls map[EntityID]database.QuestWall
	// marks has a bit for each wall by its id's low ten (set): an id without
	// its bit is no wall, and the view asks it of every creature it meets
	marks  [16]uint64
	passes map[uint32]map[EntityID]bool // by character id
	holds  map[uint32]map[int]bool      // by character id: the watched items it holds
	// at is, by character id, the creatures (NPCClassKey) whose kick zone
	// spares it: one of its quests' steps to do is at that creature (kickzone.go)
	at map[uint32]map[string]bool
	// leaving is the (character, wall) pairs last seen on a wall of an item's
	// far side: the pass holds while the character is still in the wall's
	// own box (wallKey; petition 4079). A sync.Map: the view build reads walls
	// under the read lock.
	leaving sync.Map
}

// set makes walls the walls.
func (s *questWallState) set(walls map[EntityID]database.QuestWall) {
	s.walls, s.marks = walls, [16]uint64{}
	for id := range walls {
		s.marks[id>>6&15] |= 1 << (id & 63)
	}
}

// has is whether the NPC of that id is a wall.
func (s *questWallState) has(id EntityID) bool {
	if s.marks[id>>6&15]&(1<<(id&63)) == 0 {
		return false
	}
	_, ok := s.walls[id]
	return ok
}

// wallKey is a character and a wall it walks out of from the far side.
type wallKey struct {
	char uint32
	wall EntityID
}

// SetQuestWalls sets table questwalls' rows (at the start and after a GM's edit).
func (w *World) SetQuestWalls(rows []database.QuestWall) {
	w.mu.Lock()
	defer w.mu.Unlock()
	walls := make(map[EntityID]database.QuestWall, len(rows))
	for _, r := range rows {
		walls[EntityID(r.NPCID)] = r
	}
	w.qwalls.set(walls)
}

// LoadQuestWalls reads table questwalls into the world; it reports how many.
func (w *World) LoadQuestWalls(db *database.SQLiteDB) (int, error) {
	rows, err := db.QuestWalls()
	if err != nil {
		return 0, fmt.Errorf("questwalls: %w", err)
	}
	w.SetQuestWalls(rows)
	return len(rows), nil
}

// QuestWalls is every wall, by npcs row.
func (w *World) QuestWalls() []database.QuestWall {
	w.mu.RLock()
	defer w.mu.RUnlock()
	out := make([]database.QuestWall, 0, len(w.qwalls.walls))
	for _, q := range w.qwalls.walls {
		out = append(out, q)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].NPCID < out[j].NPCID })
	return out
}

// WatchedItems is every item a creature's aggro looks for (npcaggro's
// holding) and every item a wall or a door opens for (questwalls' and
// questdoors' item).
func (w *World) WatchedItems() []int {
	w.mu.RLock()
	defer w.mu.RUnlock()
	seen := map[int]bool{}
	var out []int
	for _, r := range w.aggro.rules {
		if r.Holding > 0 && !seen[r.Holding] {
			seen[r.Holding] = true
			out = append(out, r.Holding)
		}
	}
	for _, q := range w.qwalls.walls {
		if q.Item > 0 && !seen[q.Item] {
			seen[q.Item] = true
			out = append(out, q.Item)
		}
	}
	for _, d := range w.qdoors {
		if d.Item > 0 && !seen[d.Item] {
			seen[d.Item] = true
			out = append(out, d.Item)
		}
	}
	sort.Ints(out)
	return out
}

// SetQuestState sets the walls a character passes and the watched items it
// holds (nil none), as the quest engine reads them; a character gone from the
// world is forgotten with ForgetQuestState.
func (w *World) SetQuestState(charID uint32, passes map[EntityID]bool, holds map[int]bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.qwalls.passes == nil {
		w.qwalls.passes = map[uint32]map[EntityID]bool{}
		w.qwalls.holds = map[uint32]map[int]bool{}
	}
	w.qwalls.passes[charID] = passes
	w.qwalls.holds[charID] = holds
}

// ForgetQuestState drops what SetQuestState kept of a character.
func (w *World) ForgetQuestState(charID uint32) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.qwalls.passes, charID)
	delete(w.qwalls.holds, charID)
	delete(w.qwalls.at, charID)
}

// SetQuestAt sets the creatures (NPCClassKey) one of whose quest steps to do
// is at it, among KickZoneSpareNames (nil: none), as the quest engine reads them.
func (w *World) SetQuestAt(charID uint32, names map[string]bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(names) == 0 {
		delete(w.qwalls.at, charID)
		return
	}
	if w.qwalls.at == nil {
		w.qwalls.at = map[uint32]map[string]bool{}
	}
	w.qwalls.at[charID] = names
}

// isQuestWallLocked is whether the NPC is a wall (a copy of none).
func (w *World) isQuestWallLocked(npc *NPC) bool {
	return !npc.Temporary && w.qwalls.has(npc.ServerID)
}

// wallPassedLocked is whether p walks through the wall npc: out of its view.
// The quest engine says who passes by a quest or an item held
// (SetQuestState); a wall of an item lets through a GM with /noclip on (the
// owner, 2026-11-13: "make bbox require /noclip from gms"; a GM walks into it
// as a player does otherwise), and anyone standing on its far side (its inner
// boxes), so the way back is always open.
func (w *World) wallPassedLocked(npc *NPC, p *Player) bool {
	if !w.isQuestWallLocked(npc) {
		return false
	}
	if w.qwalls.passes[p.CharServerID][npc.ServerID] {
		return true
	}
	wl := w.qwalls.walls[npc.ServerID]
	if wl.GroupOpens {
		// a passer's group (a raid's too) near the passer walks through with it
		// (Heirloom petition 4348), and one half through when the passer moved
		// off finishes its step (as an item's wall's far side, below)
		key := wallKey{p.CharServerID, npc.ServerID}
		if w.wallMateNearLocked(npc, p) {
			w.qwalls.leaving.Store(key, true)
			return true
		}
		if _, ok := w.qwalls.leaving.Load(key); ok {
			if inWallBody(npc, p) {
				return true
			}
			w.qwalls.leaving.Delete(key)
		}
	}
	if wl.Item <= 0 {
		return false
	}
	if p.GM && p.Noclip {
		return true
	}
	// The far side: in an inner box, or still in the wall's own box after one
	// (petition 4079, Beaker): an inner box ends at the wall's middle, and the
	// wall come back round a player half through it was pushed back to the far
	// side, so a player sent upstairs never reached Fatima.
	key := wallKey{p.CharServerID, npc.ServerID}
	if insideWall(wl, npc, p) {
		w.qwalls.leaving.Store(key, true)
		return true
	}
	if _, ok := w.qwalls.leaving.Load(key); ok {
		if inWallBody(npc, p) {
			return true
		}
		w.qwalls.leaving.Delete(key)
	}
	return false
}

// WallGroupReach is how near a passer of a group_opens wall a member of its group
// must stand to walk through with it (ours).
const WallGroupReach float32 = 50

// wallMateNearLocked is whether a member of p's group (a raid's too) who passes
// the wall npc by its quest stands within WallGroupReach of p, in its world and
// instance. Must be called with the lock held (the read lock will do).
func (w *World) wallMateNearLocked(npc *NPC, p *Player) bool {
	if p.GroupID == 0 {
		return false
	}
	g := w.groups[p.GroupID]
	if g == nil {
		return false
	}
	for _, id := range g.Members {
		m := w.Players[id]
		if m == nil || m == p || m.World != p.World || m.Instance != p.Instance {
			continue
		}
		if !w.qwalls.passes[m.CharServerID][npc.ServerID] {
			continue
		}
		dx, dy, dz := m.X-p.X, m.Y-p.Y, m.Z-p.Z
		if dx*dx+dy*dy+dz*dz <= WallGroupReach*WallGroupReach {
			return true
		}
	}
	return false
}

// inWallBody is whether p stands in the wall npc's own box (a blocker's,
// movecheck.go), with a step's room round it for the walker's own width.
func inWallBody(npc *NPC, p *Player) bool {
	if p.World != npc.World {
		return false
	}
	size := npc.Size
	if size <= 0 {
		size = 1
	}
	h := size*blockerHalf + 2
	c, sn := float32(math.Cos(float64(npc.Facing))), float32(math.Sin(float64(npc.Facing)))
	dx, dz := p.X-npc.X, p.Z-npc.Z
	lx, lz := dx*c-dz*sn, dx*sn+dz*c
	return absf(lx) <= h && absf(p.Y-npc.Y) <= h && absf(lz) <= h
}

// insideWall is whether p stands on the wall's far side: in one of its inner
// boxes, in its world.
func insideWall(wl database.QuestWall, npc *NPC, p *Player) bool {
	if p.World != npc.World {
		return false
	}
	for _, b := range wl.Inner {
		if b.Holds(p.X, p.Y, p.Z) {
			return true
		}
	}
	return false
}

// WallStop is a wall of an item near a player that stops it: the wall's npcs
// row, how far off its middle the player stands, and the wall's line.
type WallStop struct {
	NPCID int
	Dist  float32
	Text  string
}

// ItemWallsStopping are the walls of an item within reach of p that it does
// not pass (wallPassedLocked): the quest engine tells it a wall's line once as
// it comes up against it (handlers/questwalls.go).
func (w *World) ItemWallsStopping(p *Player, reach float32) []WallStop {
	if p == nil {
		return nil
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	var out []WallStop
	for id, wl := range w.qwalls.walls {
		if wl.Item <= 0 {
			continue
		}
		n := w.NPCs[id]
		if n == nil || n.World != p.World {
			continue
		}
		dx, dz := n.X-p.X, n.Z-p.Z
		d := float32(math.Sqrt(float64(dx*dx + dz*dz)))
		if d > reach || w.wallPassedLocked(n, p) {
			continue
		}
		out = append(out, WallStop{NPCID: int(id), Dist: d, Text: wl.Text})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].NPCID < out[j].NPCID })
	return out
}

// holdsLocked is whether p holds the item (one watched: SetQuestState).
func (w *World) holdsLocked(p *Player, pattern int) bool {
	return w.qwalls.holds[p.CharServerID][pattern]
}

// questHoldReach is how near a creature whose aggro looks for an item a player
// must be for the engine to look at what it holds (NearHoldingRule).
const questHoldReach float32 = 150

// NearHoldingRule is whether p stands within questHoldReach of a creature
// whose aggro looks for an item (npcaggro's holding) or of a wall or a door
// an item opens (questwalls' and questdoors' item).
func (w *World) NearHoldingRule(p *Player) bool {
	if p == nil {
		return false
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	for id, wl := range w.qwalls.walls {
		if wl.Item <= 0 {
			continue
		}
		if n := w.NPCs[id]; n != nil && n.World == p.World {
			dx, dz := n.X-p.X, n.Z-p.Z
			if dx*dx+dz*dz <= questHoldReach*questHoldReach {
				return true
			}
		}
	}
	if w.nearDoorItemLocked(p, questHoldReach) {
		return true
	}
	if w.SpatialIndex == nil {
		return false
	}
	for _, id := range w.SpatialIndex.QueryRadius(p.X, p.Z, questHoldReach) {
		n := w.NPCs[id]
		if n == nil || n.World != p.World || n.Dead {
			continue
		}
		if r, ok := w.aggro.ruleFor(n.Name); ok && r.Holding > 0 {
			return true
		}
	}
	return false
}
