package entity

import (
	"cmp"
	"slices"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
)

// ghost.go — ghosts: creatures some accounts are shown and nobody can touch, a
// tester's suggestions until a GM decides them (handlers/testersuggest.go;
// jibrish, 2026-12-01: "a ghost version ... they can see it placed, target it,
// but cant interact with it otherwise / no combat").
//
// A ghost is no NPC of the world, as a board's name plate is none
// (boardplate.go): never in World.NPCs or the spatial index, so no system
// (aggro, movement, respawns, quests, loot, the GM panel) ever sees it. The
// view alone adds it, to the accounts that see it. Its client can target it
// (byte 26), and every request that names it (attack, cast, talk, trade, loot,
// a pet's order) finds nothing, as entitySeenByLocked looks in World.NPCs and
// World.Players alone; only its target box is answered (GhostTarget, with a
// chat line saying whose it is: handlers' target.go). To its
// client it is an NPC nobody may fight (NPCType's 0x80, byte 143 clear).

// ghostIDBase puts a ghost's entity id under the plates' and their titles', far
// past every NPC row and allocated id (an entity id, never sent).
const ghostIDBase EntityID = 0x6D000000

// ghostMarkSize is a mark's body's size: its name humanPlate times this over its
// spot, clear of most creatures' own.
const ghostMarkSize float32 = 1.8

// Ghost is one to show: its ID (kept while it is the same ghost, under 1<<24),
// the row it looks like, at its place and under its name to show, its class,
// whether only its name is shown (Mark), the line of its target box, and the
// accounts that see it.
type Ghost struct {
	ID     uint32
	Rec    database.NPCRecord
	Class  int
	Mark   bool
	Line   string
	SeenBy []int
}

type ghostNPC struct {
	Ghost
	npc *NPC
}

// SetGhosts makes ghosts all there are. One whose record is as it was keeps its
// body (the weapons a spawn rolls: heldgear.go).
func (w *World) SetGhosts(ghosts []Ghost) {
	w.mu.Lock()
	defer w.mu.Unlock()
	made := make([]*ghostNPC, 0, len(ghosts))
	byID := make(map[EntityID]*ghostNPC, len(ghosts))
	for _, g := range ghosts {
		id := ghostIDBase + EntityID(g.ID)
		if g.ID >= 1<<24 || byID[id] != nil {
			continue
		}
		n := &ghostNPC{Ghost: g}
		if old := w.ghosts[id]; old != nil && old.Rec == g.Rec && old.Class == g.Class && old.Mark == g.Mark {
			n.npc = old.npc
		} else {
			n.npc = NPCFromRecord(&g.Rec, g.Class, w.rangedModels)
			n.npc.ServerID = id
			n.npc.NPCType |= 0x80 // nobody may fight it
			if g.Mark {
				n.npc.ModelID, n.npc.Size, n.npc.Race = bodyHumanMale, ghostMarkSize, "0"
			}
		}
		made = append(made, n)
		byID[id] = n
	}
	slices.SortFunc(made, func(a, b *ghostNPC) int { return cmp.Compare(a.ID, b.ID) })
	w.ghosts, w.ghostList = byID, made
}

// seenBy reports whether player is shown g: its account sees it, in its world,
// and not from inside an instance.
func (g *ghostNPC) seenBy(player *Player) bool {
	return g.npc.World == player.World && player.Instance == 0 && slices.Contains(g.SeenBy, player.AccountID)
}

// ghostCandidatesLocked is cands with the ghosts player sees within dist of it.
// Must be called with the lock held.
func (w *World) ghostCandidatesLocked(player *Player, dist float32, cands []entityDist) []entityDist {
	for _, g := range w.ghostList {
		dx, dz := g.npc.X-player.X, g.npc.Z-player.Z
		if d := dx*dx + dz*dz; d <= dist*dist && g.seenBy(player) {
			cands = append(cands, entityDist{ID: g.npc.ServerID, DistSq: d})
		}
	}
	return cands
}

// putGhost writes g's channel into buf, EntityStateSize bytes of zeros.
func putGhost(buf []byte, g *ghostNPC) {
	putNPCUpdate(buf, 0, g.npc)
	buf[26] = 1  // selectable
	buf[143] = 0 // never a fight's
	if g.Mark {
		buf[58] = plateLoco // holding still, as a board's plate
		buf[154] = 1        // skins hidden: the name alone shows
		for i := 67; i < 79; i++ {
			buf[i] = 0 // nothing held
		}
	}
}

// GhostTarget is the ghost sess's client calls objectID, when it is shown one by
// that id: its Ghost.ID, level and target box line.
func (w *World) GhostTarget(sess *session.Session, objectID uint32) (id uint32, level int, line string, ok bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || objectID == 0 || objectID == NoAssist {
		return 0, 0, "", false
	}
	vs, _ := sess.VisibilityState().(*VisibilityState)
	if vs == nil {
		return 0, 0, "", false
	}
	for i, o := range vs.ChannelObjectID {
		if o != objectID {
			continue
		}
		if g := w.ghosts[vs.ChannelEntity[i]]; g != nil && g.seenBy(p) {
			return g.ID, g.npc.Level, g.Line, true
		}
	}
	return 0, 0, "", false
}
