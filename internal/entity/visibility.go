package entity

import (
	"encoding/binary"
	"log"
	"slices"
	"sync/atomic"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
	"github.com/eqoa/server/internal/worlds"
)

const (
	// VisibilityRadius is the query radius for nearby entities, for a client
	// that never asked for another (session.ViewDistance); one that did is
	// looked for to its connection's ViewDistance().
	VisibilityRadius float32 = session.ViewDistance
	// VisibilityTickInterval controls how often (in ticks) the visibility system runs.
	VisibilityTickInterval uint64 = 5
)

// VisibilityState tracks which entity occupies each entity slot past the
// player's own for a session: index i is slot i+1, on state channel
// session.EntityChannel(i+1). A session has its connection's EntitySlots()-1
// of them: 23, channels 1-23, for a client that never asked for more (CLIENT
// keeps 24 entity slots, the object channels 0x00-0x17, and channel 0 is the
// player's own), up to session.MaxEntitySlots-1 for one that did.
type VisibilityState struct {
	ChannelEntity   []EntityID // Entity in each slot
	ChannelObjectID []uint32   // ObjectID assigned to each slot's entity
	nextObjectID    uint32     // Counter for assigning stable object IDs

	// capesSent is the last set of capes in view sent to the client
	// (capes.go: OpcodeCapesInView's body), touched under the world lock;
	// capesDue sends the next one whatever it is (ResendCapes).
	capesSent string
	capesDue  atomic.Bool
	// petDyesSent, petDyesDue: the pet dyes in view as capesSent and
	// capesDue are the capes (petdyes.go: OpcodePetDyes's body; ResendPetDyes)
	petDyesSent string
	petDyesDue  atomic.Bool
	// Last public King buff on this connection's entity channels.
	sacrificeSent icetombSacrificeView
	// Raid marks use this viewer's object IDs, which can change mid-cast.
	raidMarksSent raidMarkView

	// made: its table has been made once (viewTablesLocked), so that one new in
	// the world has not to wait for its turn
	made bool
	// what the channels' pass last laid each slot's channel from
	// (tickpar_passes.go): the slot's entity's kept part, the table and the look
	// then; due: a slot whose table changed, not laid since
	kept       []*chanKept
	laidEntity []EntityID
	laidObject []uint32
	due        []bool
	laidLook   session.ChannelLook
}

// roomForKept fits the channels' pass's memory to the table's slots.
func (vs *VisibilityState) roomForKept() {
	n := len(vs.ChannelEntity)
	if len(vs.kept) == n {
		return
	}
	kept, entity, object, due := vs.kept, vs.laidEntity, vs.laidObject, vs.due
	vs.kept, vs.laidEntity, vs.laidObject, vs.due = make([]*chanKept, n), make([]EntityID, n), make([]uint32, n), make([]bool, n)
	copy(vs.kept, kept)
	copy(vs.laidEntity, entity)
	copy(vs.laidObject, object)
	copy(vs.due, due)
}

// GetOrCreateVisibility retrieves or creates a VisibilityState from a session.
func GetOrCreateVisibility(sess *session.Session) *VisibilityState {
	v := sess.VisibilityState()
	if v != nil {
		if vs, ok := v.(*VisibilityState); ok {
			return vs
		}
	}
	vs := &VisibilityState{
		ChannelEntity:   make([]EntityID, session.RetailEntitySlots-1),
		ChannelObjectID: make([]uint32, session.RetailEntitySlots-1),
		nextObjectID:    100000, // NPC objectIDs start at 100001+ (player IDs are 500000000+)
	}
	sess.SetVisibilityState(vs)
	return vs
}

// fit gives vs the slots conn has in use, past the player's. A slot given up
// (the client asked for fewer) loses its entity: the client dropped it when
// it asked, so the entity is only marked removed on its channel, which is no
// longer sent, and it may come back on a slot still in use.
func (vs *VisibilityState) fit(conn *session.ConnectionData) {
	n := conn.EntitySlots() - 1
	for i := n; i < len(vs.ChannelEntity); i++ {
		if vs.ChannelEntity[i] != 0 {
			if state := conn.GetServerObject(i + 1); state != nil {
				state.MarkRemoved()
			}
		}
	}
	if n <= len(vs.ChannelEntity) {
		vs.ChannelEntity = vs.ChannelEntity[:n]
		vs.ChannelObjectID = vs.ChannelObjectID[:n]
		return
	}
	more := n - len(vs.ChannelEntity)
	vs.ChannelEntity = append(vs.ChannelEntity, make([]EntityID, more)...)
	vs.ChannelObjectID = append(vs.ChannelObjectID, make([]uint32, more)...)
}

// entityDist pairs an entity ID with its distance from the observer.
type entityDist struct {
	ID     EntityID
	DistSq float32
	// pin is the order's: a quest's wall or blocker near the observer, first
	// (viewOrderLocked)
	pin bool
	// keep is the order's next: the observer's fight (keeptarget.go), its
	// pets and its tour, ahead of the nearer crowd
	keep bool
	// on: it has a slot already (viewAssignLocked)
	on bool
	// npc is the NPC of that id, found once; nil for a player, a board's
	// plate and a ghost
	npc *NPC
}

// sortView puts a view's candidates in its order (viewLess).
func sortView(c []entityDist) {
	slices.SortFunc(c, func(a, b entityDist) int {
		if viewLess(&a, &b) {
			return -1
		}
		if viewLess(&b, &a) {
			return 1
		}
		return 0
	})
}

// viewLess is the view's order (viewOrderLocked): a pinned candidate first, then
// a kept one (keeptarget.go), then the nearer, then the lower id, so that no two
// are alike and any way to sort them gives one order.
func viewLess(a, b *entityDist) bool {
	if a.pin != b.pin {
		return a.pin
	}
	if a.keep != b.keep {
		return a.keep
	}
	if a.DistSq != b.DistSq {
		return a.DistSq < b.DistSq
	}
	return a.ID < b.ID
}

// takeNearest puts the first k of c in the view's order at its front, in no
// order there: a crowd's view is cut to its slots, and only what is new to it
// has to be in order (viewAssignLocked).
func takeNearest(c []entityDist, k int) {
	lo, hi := 0, len(c) // the cut lies in c[lo:hi]
	for round := 0; k > lo && k < hi; round++ {
		if hi-lo <= 12 || round == 48 { // few left, or a crowd the pivots halve badly
			sortView(c[lo:hi])
			return
		}
		// the middle one of three as the pivot
		x, y, z := c[lo], c[lo+(hi-lo)/2], c[hi-1]
		if viewLess(&y, &x) {
			x, y = y, x
		}
		if viewLess(&z, &y) {
			if y = z; viewLess(&y, &x) {
				y = x
			}
		}
		i, j := lo, hi-1
		for i <= j {
			for viewLess(&c[i], &y) {
				i++
			}
			for viewLess(&y, &c[j]) {
				j--
			}
			if i <= j {
				c[i], c[j] = c[j], c[i]
				i++
				j--
			}
		}
		switch { // c[lo:j+1] is no later than the pivot, c[i:hi] no earlier
		case k <= j+1:
			hi = j + 1
		case k >= i:
			lo = i
		default:
			return
		}
	}
}

// visibilitySystem is the view's pass and the channels' as the tick runs them,
// every session's turn, on the ticks VisibilityTickInterval apart. Must be
// called with the lock held.
func (w *World) visibilitySystem() {
	if w.TickCount%VisibilityTickInterval != 0 {
		return
	}
	w.viewTablesLocked(func(*Player, *VisibilityState) bool { return true })
	w.entityChannelSyncSystem()
}

// visibilityTurnSystem makes the views whose turn it is this tick, and any not
// made yet. Must be called with the lock held.
func (w *World) visibilityTurnSystem() {
	w.viewTablesLocked(func(p *Player, vis *VisibilityState) bool {
		return w.viewTurnLocked(p, VisibilityTickInterval) || viewSpread && !vis.made
	})
}

// serializeEntityForChannel builds a 162-byte state buffer for an entity, as
// the session sess sees it: its target (bytes 59-62) is the id sess knows
// that target by (putChannelTargetLocked), and a client of the live game's
// look gets the live game's 201 bytes with the player's dyes (livelook.go).
// Must be called with the lock held.
func (w *World) serializeEntityForChannel(sess *session.Session, id EntityID, objectID uint32) []byte {
	return w.serializeEntityForChannelIn(nil, sess, id, objectID)
}

// chanScratch is the two buffers a channel pass makes each record in: the
// disc's look's and the live look's made from it. A record put on its
// channel (SetEntityState) is copied there, so the pass that puts each one
// at once (entityChannelSyncSystem, visibilitySystem's) makes them all in
// these instead of two new buffers a channel a tick (a profile of the Live
// shard, 2026-11-20: thousands of channels a tick).
type chanScratch struct {
	disc, live []byte
}

// buffers is s's two buffers: the disc's look's, EntityStateSize bytes of
// whatever was last made there, and the live look's, empty.
func (s *chanScratch) buffers() (disc, live []byte) {
	if s.disc == nil {
		s.disc, s.live = make([]byte, EntityStateSize), make([]byte, 0, chanScratchSize)
	}
	return s.disc, s.live[:0]
}

// chanScratchSize is the live look's room: its channel, the trims, every
// piece's aura (forViewerAuras's largest).
const chanScratchSize = LiveEntityStateSize + trimBytes + PieceAuraSize*AuraWire

// serializeEntityForChannelIn is serializeEntityForChannel made in s's
// buffers (nil: new ones): what it returns is s's until the next call, to
// be copied before then. The entity's own part is made for this one call
// (fillChanEntryLocked) and the viewer's laid over it (layChannelLocked), as
// entityChannelSyncSystem does with its pass's cache (chancache.go): one
// code path for both.
func (w *World) serializeEntityForChannelIn(s *chanScratch, sess *session.Session, id EntityID, objectID uint32) []byte {
	var e chanEntry
	w.fillChanEntryLocked(&e, id)
	return w.layChannelLocked(&e, s, sess, objectID)
}

// serializeEntityDiscLocked is serializeEntityForChannel's buffer in the
// disc's look, and the player it is (nil for an NPC).
func (w *World) serializeEntityDiscLocked(sess *session.Session, id EntityID, objectID uint32) ([]byte, *Player) {
	return w.serializeEntityDiscIn(nil, sess, id, objectID)
}

// serializeEntityDiscIn is serializeEntityDiscLocked made in to,
// EntityStateSize bytes (nil: a new buffer).
func (w *World) serializeEntityDiscIn(to []byte, sess *session.Session, id EntityID, objectID uint32) ([]byte, *Player) {
	var e chanEntry
	w.fillChanEntryLocked(&e, id)
	return w.layDiscLocked(&e, to, sess, objectID), e.p
}

// putChannelTargetLocked writes an entity's target (bytes 59-62) as the id
// sess, the session the channel is for, knows that target by. A player's
// TargetObjectID is an id in ITS OWN session's table (object ids are per
// session: visibility.go numbers each session's from 100001), so written
// raw it named another entity, or none, to everyone else; an NPC's target
// is its enemy (or the player a dummy fights), where the reference server sends 0.
// CLIENT reads the field into m_p74 and never looks at it; the vanilla
// client's Target of Target shows it. None: 0xFFFFFFFF for a player (as
// the reference server sends), 0 for an NPC. Must be called with the lock held.
func (w *World) putChannelTargetLocked(sess *session.Session, e Entity, buf []byte) {
	_, isPlayer := e.(*Player)
	putChannelTargetOfLocked(w, sess, isPlayer, w.targetOfLocked(e), buf)
}

// putChannelTargetOfLocked is putChannelTargetLocked of an entity (a player's
// when isPlayer) whose target (targetOfLocked's) is t: the pass's cache finds
// t once an entity, not once a viewer (chancache.go). Must be called with the
// lock held.
func putChannelTargetOfLocked(w *World, sess *session.Session, isPlayer bool, t Entity, buf []byte) {
	id := uint32(0)
	if isPlayer {
		id = NoAssist
	}
	if t != nil && sess != nil {
		if seen := w.objectIDSeenByLocked(sess, t.GetEntityID()); seen != 0 {
			id = seen
		}
	}
	binary.LittleEndian.PutUint32(buf[59:63], id)
}

// viewCandidatesLocked is what player's view may hold (the view's pass,
// viewTablesLocked): every NPC and player near it to its connection's
// view distance it may see, each papered board's name plate beside its
// board (after every candidate, in their boards' order), its pets and its
// tour pinned. nearby, cands and plates are buffers to reuse (nil: new);
// they come back with what they hold, cands the candidates. It reads the
// world alone: the split pass runs it for every session at once
// (tickpar_passes.go). Must be called with the lock held.
func (w *World) viewCandidatesLocked(sess *session.Session, player *Player, conn *session.ConnectionData, nearby []EntityID, cands, plates []entityDist) ([]EntityID, []entityDist, []entityDist) {
	now := time.Now()
	viewX, viewZ := w.introViewLocked(player, now)
	nearby = w.SpatialIndex.appendRadius(nearby[:0], viewX, viewZ, float32(conn.ViewDistance()))

	// Filter out self, dead entities (unless recent corpse), and build
	// distance list; and each papered board's name plate beside it
	// (boardplate.go: found here with the board, put after every candidate
	// in the order of their boards)
	candidates, plates := cands[:0], plates[:0]
	blind := player.hasEffect(assassinBlind)
	hidesMercs := w.mercsHidden[player.CharServerID]
	unseen := w.decorUnseen(sess)
	for _, id := range nearby {
		if id == player.ServerID {
			continue
		}
		// Check NPC
		if npc, ok := w.NPCs[id]; ok {
			// The spatial index is keyed on (x, z) ONLY, so it cannot tell
			// two worlds apart. guk's island sits at (750..1700, 750..1250)
			// and Tunaria's NPCs at 13000..25000, so today the radius alone
			// happens to separate them — but that is a coincidence of where
			// the stub world was authored, not a rule, and the next world
			// placed over inhabited coordinates would have its NPCs show up
			// as ghosts in Tunaria. Filter on the world itself.
			if npc.World != player.World {
				continue
			}
			// a GM's /gminvis: what it owns (gmvanish.go)
			if npc.Owner != 0 && w.vanishedFromLocked(id, player) {
				continue
			}
			// an instanced world's other copies (homes.go): another's home, its pets
			if !w.npcSharesLocked(npc, player) {
				continue
			}
			if f := npc.gukProp; f != nil && !w.gukNearLocked(npcSpot(f.boss), playerSpot(player), gukRoomReach) {
				continue // the same room as the callout, even in stacked Guk passages
			}
			// out of every view: the panel remaking it, or spawn-only
			// (spawnonly.go)
			if npc.hiddenAt(now) || (blind && npc.NPCType&0x80 == 0 && npc.Owner == 0) {
				continue
			}
			// another player's mercenary, to a player that hid them (/hide
			// mercs, hidemercs.go): out of its view alone, in the game as
			// ever
			if hidesMercs && w.mercHiddenFromLocked(npc, player) {
				continue
			}
			// a decoration only the clients that draw them are shown
			// (decorlights.go)
			if unseen != nil && unseen[database.NPCClassKey(npc.Name)] {
				continue
			}
			// a quest's wall the player is past: out of its view, so its
			// client walks through (questwalls.go)
			if w.wallPassedLocked(npc, player) {
				continue
			}
			// A corpse is in view while it lies (corpse.go): emptied
			// and closed, or decayed, it leaves every view.
			if npc.Dead && !npc.corpseLies(now, w.corpseDecay) {
				continue
			}
			dx := npc.X - viewX
			dz := npc.Z - viewZ
			candidates = append(candidates, entityDist{ID: id, DistSq: dx*dx + dz*dz, npc: npc})
			if npc.hasPlate() {
				plates = append(plates, plateDist(npc, dx*dx+dz*dz))
				if npc.hasBoardTitle() {
					plates = append(plates, boardTitleDist(npc, dx*dx+dz*dz))
				}
			}
			continue
		}

		// Check other players
		if other, ok := w.Players[id]; ok {
			if !SamePlace(other, player) { // its world, and its instance (homes.go)
				continue
			}
			if other.GMVanished { // a GM's /gminvis (gmvanish.go)
				continue
			}
			dx := other.X - viewX
			dz := other.Z - viewZ
			candidates = append(candidates, entityDist{ID: id, DistSq: dx*dx + dz*dz})
		}
	}

	// each papered board's name plate beside it (boardplate.go)
	candidates = append(candidates, plates...)
	// and the ghosts its account sees (ghost.go)
	candidates = w.ghostCandidatesLocked(player, float32(conn.ViewDistance()), candidates)

	// The player's pet first, wherever it is (pet.go)
	candidates = w.pinPetLocked(player, candidates)
	// a tour's vehicle, its team and its other riders to a rider (npctour.go)
	candidates = w.pinTourLocked(player, candidates)
	return nearby, candidates, plates
}

// viewOrderLocked is the candidates the session's slots hold, in no order: all
// of them, or of a crowd past the slots the first in the view's order (viewLess),
// a quest's wall near the player before anything, the player's fight ahead of the
// crowd (keeptarget.go), then the nearer.
// assistTarget finds the group's main assist's target (nil: targetOfLocked;
// keepFightOfLocked). Must be called with the lock held.
func (w *World) viewOrderLocked(sess *session.Session, player *Player, candidates []entityDist, slots int, assistTarget func(*Player) Entity) []entityDist {
	// Closest first, a quest's wall near the player
	// before everything (questwalls.go), and any other invisible blocker
	// (a trigger's door ward: Tallon's fortress while its sentry lives):
	// a crowd never pushes it out, so CLIENT keeps it solid
	pinWall := func(c *entityDist) bool {
		if c.DistSq > questWallPin*questWallPin {
			return false
		}
		n := c.npc
		if n == nil {
			return false
		}
		if n.gukProp != nil {
			return c.DistSq <= 12*12
		}
		switch n.ModelID {
		case worlds.ShutakiPoisonFog, worlds.ShutakiLightningFog:
			return shutakiHall(player.X, player.Y, player.Z)
		case worlds.ShutakiGreenCap, worlds.ShutakiBlueCap, worlds.ShutakiGreenRing.Ready, worlds.ShutakiBlueRing.Ready,
			worlds.ShutakiGreenRing.Safe, worlds.ShutakiBlueRing.Safe, worlds.ShutakiGreenRing.Unsafe, worlds.ShutakiBlueRing.Unsafe:
			// Keep the cover colors nearest the player legible through the fog.
			return c.DistSq <= 5*5
		case worlds.ShutakiMistAnchor, worlds.BuggupEarth.Lead, worlds.BuggupEarth.Body,
			worlds.BuggupFire.Lead, worlds.BuggupFire.Body, worlds.BuggupAir.Lead, worlds.BuggupAir.Body,
			worlds.BuggupWater.Lead, worlds.BuggupWater.Body:
			// The tiles also cast the impact. If a viewer loses a tile's channel,
			// the warning and every cast from that tile disappear together.
			return c.DistSq <= 9*9 || (n.ModelID != worlds.ShutakiMistAnchor && inBuggupArena(player.X, player.Y, player.Z))
		case int64(BlockerBody), worlds.GukDoorBarrier, worlds.GukThroneBarrier:
			return true
		}
		return w.isQuestWallLocked(n)
	}
	// (each candidate's pin found once, not at each comparison)
	for i := range candidates {
		candidates[i].pin = pinWall(&candidates[i])
	}
	if len(candidates) <= slots {
		return candidates
	}
	// a crowd past the slots: the player's fight ahead of it (keeptarget.go)
	w.keepFightOfLocked(sess, player, candidates, assistTarget)
	takeNearest(candidates, slots)
	return candidates[:slots]
}

// viewAssignLocked lays the view's candidates (viewOrderLocked's) on the
// session's slots: an entity still in view keeps its slot, one gone marks
// its channel removed and frees it, and each new one, in the view's order
// (viewLess), takes the first free slot under a new object id (each a CHANNEL_MAP
// line when logPackets). It returns the entities new to the view. seen is a table
// to reuse; the candidates come back in no order, some of them written over. It
// writes the session's own tables and channels alone (the split pass runs it
// for every session at once when there is no OnEntityEnter and no packet
// log: tickpar_passes.go). Must be called with the lock held.
func (w *World) viewAssignLocked(sess *session.Session, conn *session.ConnectionData, vis *VisibilityState, candidates []entityDist, slots int, logPackets bool, seen *idTable) int {
	seen.empty(len(candidates))
	for i := range candidates {
		candidates[i].on = !seen.put(candidates[i].ID, i) // there twice: once is enough
	}

	// Phase 1: keep the channels of the entities still visible, and
	// deactivate the others'
	for i := 0; i < slots; i++ {
		id := vis.ChannelEntity[i]
		if id == 0 {
			continue
		}
		if at, ok := seen.find(id); ok {
			candidates[at].on = true
			continue
		}
		// The entity's own id and type with the flag cleared, which
		// CLIENT's ChannelEntity reads as "delete it, make nothing";
		// 162 zero bytes would be type 0 (see MarkRemoved).
		if state := conn.GetServerObject(i + 1); state != nil {
			state.MarkRemoved()
		}
		vis.ChannelEntity[i] = 0
		vis.ChannelObjectID[i] = 0
	}

	// Phase 2: the new entities, in the view's order, on the free channels
	fresh := candidates[:0]
	for i := range candidates {
		if !candidates[i].on {
			fresh = append(fresh, candidates[i])
		}
	}
	sortView(fresh)
	newCount, freeIdx := 0, 0
	for _, c := range fresh {
		for freeIdx < slots && vis.ChannelEntity[freeIdx] != 0 {
			freeIdx++
		}
		if freeIdx == slots {
			break
		}
		// Assign a stable object ID
		vis.nextObjectID++
		objectID := vis.nextObjectID

		if logPackets {
			npcName := "???"
			if npc, ok := w.NPCs[c.ID]; ok {
				npcName = npc.Name
			} else if p, ok := w.Players[c.ID]; ok {
				npcName = p.Name
			}
			log.Printf("CHANNEL_MAP: NEW entity=%q objID=%d -> channel=%d (array idx=%d) distSq=%.0f",
				npcName, objectID, session.EntityChannel(freeIdx+1), freeIdx, c.DistSq)
		}

		vis.ChannelEntity[freeIdx] = c.ID
		vis.ChannelObjectID[freeIdx] = objectID
		newCount++

		// Send FullEntityCreate (0x00B3) reliable opcode for PS2 clients
		if w.OnEntityEnter != nil {
			var ent Entity
			if npc, ok := w.NPCs[c.ID]; ok {
				ent = npc
			} else if p, ok := w.Players[c.ID]; ok {
				ent = p
			}
			if ent != nil {
				w.OnEntityEnter(sess, objectID, ent)
			}
		}
	}
	return newCount
}
