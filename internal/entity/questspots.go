package entity

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"
)

// spotsAtOnce is how many NPCs NPCSpotsNamed asks before it lets the lock go.
const spotsAtOnce = 2000

// NPCSpot is where an NPC of a name stands: its entity, world and spawn, for
// the quest marks a client draws on its map (handlers/questmarks.go).
type NPCSpot struct {
	ID    EntityID
	World uint8
	X, Z  float32
	// Y is how high it stands; zero where that is not known
	Y    float32
	Name string
	// Level is the creature's as it stands; zero where that is not known (a
	// kind a spawn only comes back as at times)
	Level int
	// SpawnOnly is an original that stands out of the world (spawnonly.go):
	// a step's spawns come again by it, so a mark may point there, but a
	// standing NPC of the name is where a player meets it
	SpawnOnly bool
	// Placeholder is a spawn that comes back as a creature of this name (a
	// rare's, npcrare.go, or a camp's, campspawn.go), or stands as it now: where
	// it is hunted, rather than the name's spawn-only originals
	Placeholder bool
	// Back is when a creature that is down stands here again: zero while it
	// stands, and where that is not known
	Back time.Time
	// Respawn is how long after its corpse goes the creature comes back (the
	// least of it, where that is rolled); zero where that is not known
	Respawn time.Duration
}

// NPCSpotsNamed is the spawns of the NPCs of each name in names (trimmed and
// lowered, as the quests match a name), by that name: the World's own NPCs,
// not a GM's copies or pets, each name's in entity order.
//
// It is asked each half minute (markSpotsEvery), and a turn waits for its lock:
// so only the rows filed under one of the names are asked (npcfind.go), at most
// spotsAtOnce of them before the lock is let go for a turn, and they are sorted
// after it. Until 2026-12-27 it asked every NPC, 25 ms of the lock at a time.
func (w *World) NPCSpotsNamed(names map[string]bool) map[string][]NPCSpot {
	type spotOf struct {
		k string
		NPCSpot
	}
	var found []spotOf
	var last, k string // the last NPC's name and its key among names: most share the next one's
	wanted := false
	look := func(n *NPC) {
		if n.Temporary || n.Owner != 0 {
			return
		}
		if n.Name != last || k == "" {
			last = n.Name
			k = strings.ToLower(strings.TrimSpace(last))
			wanted = names[k]
		}
		if wanted {
			s := NPCSpot{ID: n.ServerID, World: n.World, X: n.SpawnX, Y: n.SpawnY, Z: n.SpawnZ, Name: n.Name, Level: n.Level,
				SpawnOnly: n.SpawnOnly || w.npcSpawnOnlyLocked(n), Respawn: n.RespawnTime,
				Placeholder: w.rareKindChangedLocked(n) || w.campKindChangedLocked(n)}
			if n.Dead && !n.GMHeld && !n.DeathTime.IsZero() {
				s.Back = n.respawnFrom(w.corpseDecay).Add(n.respawnDue())
			}
			found = append(found, spotOf{k, s})
		}
	}
	filed := make(map[string]bool, len(names))
	for name := range names {
		filed[npcNameKey(name)] = true
	}
	keys := slices.Collect(maps.Keys(filed))
	w.mu.RLock()
	for asked := 0; len(keys) > 0; keys = keys[1:] {
		if asked >= spotsAtOnce {
			asked = 0
			w.mu.RUnlock()
			w.mu.RLock()
		}
		if w.find.n != len(w.NPCs) { // the filing does not know the map: one pass over it
			found, k = found[:0], ""
			for _, n := range w.NPCs {
				look(n)
			}
			break
		}
		if npcFindCheck {
			w.checkNPCFindLocked()
		}
		for _, n := range w.find.names[keys[0]] {
			look(n)
		}
		asked += 1 + len(w.find.names[keys[0]])
	}
	// a spawn that can come back as another kind (a camp's placeholder,
	// campspawn.go, or a rare's, npcrare.go) is a spot of that kind too, the
	// place it comes again (petition 4331: Sothimus the Brigand is only the
	// Tak'Xiv bandits' rare roll, so his quests had no mark while he was down)
	kindAt := func(id EntityID, name string) {
		k := strings.ToLower(strings.TrimSpace(name))
		if !names[k] {
			return
		}
		n := w.NPCs[id]
		if n == nil || n.Temporary || n.Owner != 0 || strings.ToLower(strings.TrimSpace(n.Name)) == k {
			return // gone, or standing as that kind now: counted above
		}
		found = append(found, spotOf{k, NPCSpot{ID: n.ServerID, World: n.World, X: n.SpawnX, Y: n.SpawnY, Z: n.SpawnZ, Name: name, SpawnOnly: true, Placeholder: true}})
	}
	for id, cs := range w.camps.spawns {
		for _, kind := range cs.kinds {
			if r := w.camps.recs[kind]; r != nil {
				kindAt(id, r.rec.NPCName)
			}
		}
	}
	for id, r := range w.rares {
		kindAt(id, r.rare.rec.NPCName)
	}
	w.mu.RUnlock()
	out := map[string][]NPCSpot{}
	for i := 0; i < len(found); { // a name's come together: its key's rows are filed together
		j := i + 1
		for j < len(found) && found[j].k == found[i].k {
			j++
		}
		l := slices.Grow(out[found[i].k], j-i)
		for _, f := range found[i:j] {
			l = append(l, f.NPCSpot)
		}
		out[found[i].k] = l
		i = j
	}
	for _, s := range out {
		slices.SortStableFunc(s, func(a, b NPCSpot) int { return cmp.Compare(a.ID, b.ID) })
	}
	return out
}
