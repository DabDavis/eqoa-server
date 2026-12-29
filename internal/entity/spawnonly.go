package entity

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/eqoa/server/internal/database"
)

// The NPCs that stand in no one's world (table npcspawnonly, by name): the
// original a quest step's spawn event copies (questhooks.go's SpawnForQuest),
// and a GM trigger's or a GM's #spawn, and nothing else. The user, playing a
// level 10 quest at Jarek N`Toxis's hut, 2026-10-30: "his creation is already
// spawned waiting, but should spawn after I complete the steps to bring him the
// crab and fungus cockroach parts. he then makes his creation and thats when
// you fight it". A spawn copies a LIVE NPC of its name (devspawn.go's
// npcByNameLocked), so tools/seed_quest_npcs.py stood one in the world for each
// creature a quest spawns, where FrontiersForge saw it or the guide put it, and
// there it waited for anyone to kill, beside the copy the quest made.
//
// Such an NPC is loaded as any other and kept out of the world by the test that
// keeps out one the GM panel is remaking (hiddenAt; HiddenUntil, gmlive.go): it
// is in no view (visibility.go), so no client can target, fight, talk to or
// cast at it; it attacks no one on sight (aggro.go), comes to no one's help
// (socialaggro.go), is in no area spell or thrown potion's splash (area.go,
// potion.go), and never wanders (movement.go). It is a field of its own, not a
// far HiddenUntil: the panel's edit of its row sets that hold afresh (UpsertNPC,
// ReloadNPCs) and the NPC would be back in view 1.2 s later. A copy
// (SpawnNPCCopy, and a pet made from its body, pet.go) is neither.
//
// Where it stands still counts: the quest marks point there (questspots.go),
// and a player on a kill or loot step who lost the step's spawn of it (its
// copy's ten minutes up, its corpse gone unlooted, a logout) gets the step's
// spawns again on coming near it (handlers/questevents.go).

// hiddenAt reports an NPC kept out of every view at now: spawn-only, or the
// panel's refresh hold not over, or its content pack locked (contenthold.go), or a door's ward down with its guardian dead
// (doorwards.go), or outside its time of day (npctime.go).
func (n *NPC) hiddenAt(now time.Time) bool {
	return n.SpawnOnly || n.contentHeld || n.wardDown || n.offHours || now.Before(n.HiddenUntil)
}

// spawnOnlyLocked is whether the NPCs of that name stand out of the world.
// Must be called with the lock held.
func (w *World) spawnOnlyLocked(name string) bool {
	return w.spawnOnly[database.NPCClassKey(name)]
}

// npcSpawnOnlyLocked is whether the NPC stands out of the world: its name's
// row (unless its own npcs row stands, table npcstands: a GM's /place of the
// name), or its own npcs row's ("#n", npcrow.go), or a dungeon's template.
// Must be called with the lock held.
func (w *World) npcSpawnOnlyLocked(npc *NPC) bool {
	return w.spawnOnlyLocked(npc.Name) && !w.spawnStands[npc.ServerID] || w.spawnOnlyRowLocked(npc.ServerID) ||
		w.dungeonTemplateLocked(npc)
}

// spawnOnlyRowLocked is spawnOnly's answer for the row's own key (RowKey), the
// key made on the stack: it is asked of tens of thousands of NPCs at a time
// (questspots.go). Must be called with the lock held.
func (w *World) spawnOnlyRowLocked(id EntityID) bool {
	var b [12]byte
	return w.spawnOnly[string(strconv.AppendUint(append(b[:0], '#'), uint64(id), 10))]
}

// StandsDespiteName reports an npcs row that stands in the world though its
// name stands out of it (table npcstands; database/npcstands.go).
func (w *World) StandsDespiteName(id EntityID) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	npc := w.NPCs[id]
	return npc != nil && w.spawnStands[id] && w.spawnOnlyLocked(npc.Name)
}

// SpawnOnlyNamed is whether the NPCs of that name stand out of the world
// (handlers/questevents.go: a quest step's spawns come again by its NPC).
func (w *World) SpawnOnlyNamed(name string) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.spawnOnlyLocked(name)
}

// SetSpawnOnly sets table npcspawnonly's names (keyed as database.NPCClassKey
// keys a name) and applies them to every NPC a row made: one newly spawn-only
// is put back on its spawn, out of any fight, and leaves every view at the next
// visibility round; one no longer is comes back into them. A GM's copy and a
// pet are never spawn-only, and a charmed NPC is left as it is until it is read
// again. It reports how many NPCs are spawn-only now, and how many changed.
func (w *World) SetSpawnOnly(names map[string]bool) (held, changed int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.setSpawnOnlyLocked(names, w.spawnStands)
}

// SetSpawnOnlyStands is SetSpawnOnly with table npcstands's rows too: those
// rows stand in the world whatever their names.
func (w *World) SetSpawnOnlyStands(names map[string]bool, stands map[int64]bool) (held, changed int) {
	byID := make(map[EntityID]bool, len(stands))
	for id, on := range stands {
		if on && id > 0 && id <= math.MaxUint32 {
			byID[EntityID(id)] = true
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.setSpawnOnlyLocked(names, byID)
}

func (w *World) setSpawnOnlyLocked(names map[string]bool, stands map[EntityID]bool) (held, changed int) {
	w.spawnOnly = names
	w.spawnStands = stands
	for _, npc := range w.NPCs {
		if npc.Temporary || npc.Owner != 0 {
			continue
		}
		want := w.npcSpawnOnlyLocked(npc)
		if want {
			held++
		}
		if npc.SpawnOnly == want {
			continue
		}
		npc.SpawnOnly = want
		changed++
		if want && !npc.Dead {
			// as RespawnNPCNow (gmlive.go): no fight goes on out of sight
			w.respawnNPCLocked(npc)
			npc.Effects = nil
			npc.endDummyFight()
			delete(w.affected, npc.ServerID)
		}
	}
	return held, changed
}

// LoadSpawnOnly reads tables npcspawnonly, npcstands and npcseason (a season's
// NPCs while it is off) into the world: at the start, after a GM's edit and
// when a season turns. Call it without the database held. It reports
// SetSpawnOnly's counts.
func (w *World) LoadSpawnOnly(db *database.SQLiteDB) (held, changed int, err error) {
	names, err := db.NPCSpawnOnly()
	if err != nil {
		return 0, 0, fmt.Errorf("npcspawnonly: %w", err)
	}
	// the NPCs of a season that is off (table npcseason, database/seasons.go)
	// are held out as these are
	off, err := db.NPCSeasonHeld()
	if err != nil {
		return 0, 0, fmt.Errorf("npcseason: %w", err)
	}
	for k := range off {
		names[k] = true
	}
	stands, err := db.NPCStands()
	if err != nil {
		return 0, 0, fmt.Errorf("npcstands: %w", err)
	}
	held, changed = w.SetSpawnOnlyStands(names, stands)
	return held, changed, nil
}

// SpawnOnlySummary says what stands out of the world, for the log at the start.
func (w *World) SpawnOnlySummary() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	n := 0
	for _, npc := range w.NPCs {
		if npc.SpawnOnly {
			n++
		}
	}
	return fmt.Sprintf("%d NPCs of %d names stand out of the world, there only for the spawns that copy them (npcspawnonly); "+
		"%d rows stand in it all the same (npcstands)", n, len(w.spawnOnly), len(w.spawnStands))
}

// SpawnOnlyNear reports a spawn-only NPC of one of names (trimmed, any case)
// within r of (x, z) in world: where a quest step's lost spawn comes again
// (handlers/questevents.go).
func (w *World) SpawnOnlyNear(world uint8, x, z, r float32, names []string) bool {
	if len(names) == 0 || w.SpatialIndex == nil {
		return false
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	for _, id := range w.SpatialIndex.QueryRadius(x, z, r) {
		npc := w.NPCs[id]
		if npc == nil || !npc.SpawnOnly || npc.World != world {
			continue
		}
		for _, n := range names {
			if strings.EqualFold(strings.TrimSpace(npc.Name), strings.TrimSpace(n)) {
				return true
			}
		}
	}
	return false
}

// NamedStands reports how the creatures rows made of a name (any case) stand: in
// the world, alive or on their respawn, and out of it (SpawnOnly). Neither: none
// has the name.
func (w *World) NamedStands(name string) (in, out bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	w.eachNamedLocked(name, false, func(npc *NPC) {
		if npc.Temporary || npc.Owner != 0 || !sameNPCName(npc.Name, name) {
			return
		}
		if npc.SpawnOnly {
			out = true
		} else {
			in = true
		}
	})
	return in, out
}

// KindStandsNear reports a creature a row made, of that name, standing in the
// world (alive or on its respawn) with its spawn within r of (x, z) and no more
// than up over or under y: one a player there can hunt. One on another floor is
// none of those (Tarlin's guard in his floating tower, 53 over the foot his
// quest's thugs come at), nor one out of the world, nor a spawn's copy
// (handlers/questevents.go's byReachedPlace).
func (w *World) KindStandsNear(name string, world uint8, x, y, z, r, up float32) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	stands := false
	w.eachNamedLocked(name, false, func(npc *NPC) {
		if stands || npc.World != world || npc.Temporary || npc.SpawnOnly || !sameNPCName(npc.Name, name) {
			return
		}
		dx, dy, dz := npc.SpawnX-x, npc.SpawnY-y, npc.SpawnZ-z
		stands = dx*dx+dz*dz <= r*r && dy <= up && -dy <= up
	})
	return stands
}
