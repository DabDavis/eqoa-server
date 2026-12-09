package entity

import (
	"sort"
	"strings"
)

// NPCSpot is where an NPC of a name stands: its entity, world and spawn, for
// the quest marks a client draws on its map (handlers/questmarks.go).
type NPCSpot struct {
	ID    EntityID
	World uint8
	X, Z  float32
	Name  string
	// SpawnOnly is an original that stands out of the world (spawnonly.go):
	// a step's spawns come again by it, so a mark may point there, but a
	// standing NPC of the name is where a player meets it
	SpawnOnly bool
}

// NPCSpotsNamed is the spawns of the NPCs of each name in names (trimmed and
// lowered, as the quests match a name), by that name: the World's own NPCs,
// not a GM's copies or pets, each name's in entity order.
func (w *World) NPCSpotsNamed(names map[string]bool) map[string][]NPCSpot {
	w.mu.RLock()
	defer w.mu.RUnlock()
	out := map[string][]NPCSpot{}
	for _, n := range w.NPCs {
		if n.Temporary || n.Owner != 0 {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(n.Name))
		if !names[k] {
			continue
		}
		out[k] = append(out[k], NPCSpot{ID: n.ServerID, World: n.World, X: n.SpawnX, Z: n.SpawnZ, Name: n.Name,
			SpawnOnly: n.SpawnOnly || w.npcSpawnOnlyLocked(n)})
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
		out[k] = append(out[k], NPCSpot{ID: n.ServerID, World: n.World, X: n.SpawnX, Z: n.SpawnZ, Name: name, SpawnOnly: true})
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
	for k := range out {
		s := out[k]
		sort.Slice(s, func(i, j int) bool { return s[i].ID < s[j].ID })
	}
	return out
}
