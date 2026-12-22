package entity

import (
	"fmt"
	"log"
	"time"

	"github.com/eqoa/server/internal/content"
)

// What a locked content pack (package content) does in the World: the gates of
// its kinds level, npc and world. With nothing locked each is one atomic load.

// PlayerTop is the highest level experience takes p to: MaxLevel, or the lowest
// level cap a locked pack sets. Past it a character's experience is its class
// masteries', as it is at MaxLevel (splitXP): masteries are never locked.
func PlayerTop(p *Player) int {
	n, _ := content.LevelCap()
	if n <= 0 || n >= MaxLevel || p != nil && content.Bypassed(p.CharServerID) {
		return MaxLevel
	}
	return n
}

// masteryLevel is the level p's masteries go by (splitXP, gainMastery,
// MasteryCapAt): its own, or MaxLevel at a locked cap, where they are all that is
// left to earn: every point of experience is theirs, to the shard's whole
// MasteryCap, exactly as at 60.
func masteryLevel(p *Player) int {
	if p.Relive == nil && p.Level >= PlayerTop(p) {
		return max(p.Level, MaxLevel)
	}
	return p.Level
}

// worldLockedFor is whether a locked pack closes the world to p.
func worldLockedFor(p *Player, world uint8) bool {
	_, locked := content.LockedFor(p.CharServerID, content.World, int64(world))
	return locked
}

// contentWants is whether a locked pack keeps the NPC out of the world: it names
// the NPC's own npcs row, the row it was copied from (a quest's, a trigger's, an
// instance's or a GM's spawn: row, npcrow.go), or the row of the kind it stands
// as (a camp's spawn, a placeholder's rare: kindRow). A pet goes with its owner.
//
// Whatever puts an NPC in the world or makes one again passes npcChangedLocked,
// and each new life passes respawnNPCLocked; both ask this, so an NPC a pack
// names is in no view by any path. The paths that choose what to spawn ask it
// first (npcByNameForLocked, npcNearestNamedLocked, campRekindLocked,
// rareRekindLocked, a dungeon's instance, a summon), so they choose something else.
func contentWants(npc *NPC) bool {
	if content.Now() == nil || npc.Owner != 0 {
		return false
	}
	return !npc.Temporary && contentRowLocked(npc.ServerID) || contentRowLocked(npc.row()) || contentRowLocked(npc.kindRow)
}

// contentRowLocked is whether a locked pack names the npcs row.
func contentRowLocked(row EntityID) bool {
	if row == 0 {
		return false
	}
	_, locked := content.Locked(content.NPC, int64(row))
	return locked
}

// contentOwnKindLocked makes a spawn standing as a locked kind (a camp's, a
// placeholder's rare) its own row's kind again, when that is open; false for any
// other NPC. Must be called with the lock held.
func (w *World) contentOwnKindLocked(npc *NPC, now time.Time) bool {
	if npc.Temporary || npc.kindRow == 0 || contentRowLocked(npc.ServerID) {
		return false
	}
	own := w.camps.recs[int(npc.ServerID)]
	if r := w.rares[npc.ServerID]; r != nil {
		own = r.own
	}
	if own == nil || contentRowLocked(EntityID(own.rec.ID)) {
		return false
	}
	w.makeKindLocked(npc, own.rec, own, now.Add(NPCRefreshHold))
	return true
}

// applyContentHoldLocked holds an NPC out of every view (hiddenAt), or lets it
// back, as the packs say now. One newly locked goes back on its spawn at once;
// one that fights, is charmed or lies dead is left to it, and settleContentLocked
// or its next life (respawnNPCLocked) holds it: no one's fight or corpse is taken
// from under them. It reports whether the hold changed. Must be called with the
// lock held.
func (w *World) applyContentHoldLocked(npc *NPC, now time.Time) bool {
	want := contentWants(npc)
	if want && npc.contentHeld && w.contentOwnKindLocked(npc, now) {
		delete(w.contentPending, npc.ServerID)
		return true
	}
	if npc.contentHeld == want {
		delete(w.contentPending, npc.ServerID)
		return false
	}
	if want && (npc.Dead || npc.Owner != 0 || npc.Charm != nil || npcInFightLocked(npc, now)) {
		if w.contentPending == nil {
			w.contentPending = map[EntityID]bool{}
		}
		w.contentPending[npc.ServerID] = true
		return false
	}
	delete(w.contentPending, npc.ServerID)
	if want && w.contentOwnKindLocked(npc, now) {
		return true
	}
	npc.contentHeld = want
	if want && npc.Temporary {
		delete(w.affected, npc.ServerID) // a copy: it has no row to go back to
	} else if want {
		// as a spawn-only NPC (spawnonly.go): whole, on its spawn, and with
		// nothing of a fight to go on with out of sight
		w.respawnNPCLocked(npc)
		npc.endDummyFight()
		delete(w.affected, npc.ServerID)
	}
	return true
}

// ApplyContent brings the world to what the packs lock now: every NPC a pack
// names is held or let back in. It reports how many are held, how many changed,
// and how many stay for now, fighting or dead.
func (w *World) ApplyContent() (held, changed, pending int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	now := time.Now()
	for _, npc := range w.NPCs {
		if w.applyContentHoldLocked(npc, now) {
			changed++
		}
		if npc.contentHeld {
			held++
		}
	}
	return held, changed, len(w.contentPending)
}

// SettleContent holds the locked NPCs that were fighting or charmed when their
// pack was locked, once they are not. A dead one stays its corpse until its
// next life, which is held. It reports how many were held now.
func (w *World) SettleContent(now time.Time) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for id := range w.contentPending {
		npc := w.NPCs[id]
		if npc == nil {
			delete(w.contentPending, id)
			continue
		}
		if w.applyContentHoldLocked(npc, now) {
			n++
			log.Printf("Content: %q (npc %d) is out of its fight and out of the world, its pack locked", npc.Name, npc.ServerID)
		}
	}
	return n
}

// ContentHeld is whether the NPC stands out of the world for a locked pack.
func (w *World) ContentHeld(id EntityID) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	npc := w.NPCs[id]
	return npc != nil && npc.contentHeld
}

// PlayersInLockedWorlds is the characters standing in a world a locked pack
// closes to them, for the sweep that sends them home.
func (w *World) PlayersInLockedWorlds() []EntityID {
	if len(content.Now().Refs(content.World)) == 0 {
		return nil
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	var out []EntityID
	for id, p := range w.Players {
		if worldLockedFor(p, p.World) {
			out = append(out, id)
		}
	}
	return out
}

// levelRefusal is why a level past the server's cannot be set, for a message.
func levelRefusal(level int) string {
	if n, title := content.LevelCap(); n > 0 && level > n && n < MaxLevel {
		return fmt.Sprintf("levels past %d are locked (%s)", n, title)
	}
	return fmt.Sprintf("the levels are 1 to %d", MaxLevel)
}

// CheckLevel is nil for a level a player's character may have, else why not.
func CheckLevel(level int) error {
	if level < 1 || level > LevelCap(false) {
		return fmt.Errorf("level %d: %s", level, levelRefusal(level))
	}
	return nil
}
