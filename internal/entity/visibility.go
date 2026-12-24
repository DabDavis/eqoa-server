package entity

import (
	"encoding/binary"
	"github.com/eqoa/server/internal/debuglog"
	"log"
	"slices"
	"sync/atomic"
	"time"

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
	// pin is the sort's: a quest's wall or blocker near the observer, first
	// (visibilitySystem)
	pin bool
	// keep is the sort's next: the observer's fight (keeptarget.go), its
	// pets and its tour, ahead of the nearer crowd
	keep bool
}

// sortView sorts a view's candidates (byPinThenDistance).
func sortView(c []entityDist) { slices.SortFunc(c, byPinThenDistance) }

// byPinThenDistance is the view's order (visibilitySystem): a pinned
// candidate first, then a kept one (keeptarget.go), then the nearer. Only its sign below zero is read: it is
// sort.Slice's less as slices.SortFunc asks it.
func byPinThenDistance(a, b entityDist) int {
	if a.pin != b.pin {
		if a.pin {
			return -1
		}
		return 1
	}
	if a.keep != b.keep {
		if a.keep {
			return -1
		}
		return 1
	}
	if a.DistSq < b.DistSq {
		return -1
	}
	if b.DistSq < a.DistSq {
		return 1
	}
	return 0
}

// visibilitySystem assigns nearby entities to each player session's entity
// slots: state channels 1-23, or as many more as its client asked for.
func (w *World) visibilitySystem() {
	w.visibilityPassLocked(nil)
}

// visibilityPassLocked is visibilitySystem, each occupied channel's record
// made with the entities' own parts out of cache when it is not nil: the
// tick's (tickLocked hands it entityChannelSyncSystem's pass's, the systems
// between changing nothing a channel reads: chancache.go's "The view's pass").
// A session's player's own part is made again once the pass has changed that
// session's tables, as whom it targets is read through them (targetOfLocked);
// every other part is the entity's alone, which nothing here changes. Must be
// called with the lock held.
func (w *World) visibilityPassLocked(cache *chanCache) {
	if w.SessionManager == nil {
		return
	}

	if w.TickCount%VisibilityTickInterval != 0 {
		return
	}

	if w.visibilitySplitLocked(cache) { // on the tick's workers (tickpar_passes.go)
		return
	}

	var nearbyIDs []EntityID
	w.SessionManager.ForEach(func(sess *session.Session) bool {
		if !sess.CharacterInWorld() {
			return true
		}

		player := w.sessionPlayerLocked(sess)
		if player == nil {
			return true
		}

		conn := sess.Connection()
		if conn == nil {
			return true
		}

		vis := GetOrCreateVisibility(sess)
		vis.fit(conn)
		slots := len(vis.ChannelEntity)

		var candidates []entityDist
		nearbyIDs, candidates, _ = w.viewCandidatesLocked(player, conn, nearbyIDs, nil, nil)
		candidates = w.viewOrderLocked(sess, player, candidates, slots, nil)
		newCount := w.viewAssignLocked(sess, conn, vis, candidates, slots, debuglog.Packets())

		// this session's tables are as the pass leaves them: its player's
		// target, which is read through them, is found again by the next
		// viewer to see the player (the function's doc)
		if cache != nil {
			cache.forget(player.ServerID)
		}

		// Phase 4: Serialize state for all occupied channels
		var occupiedChannels []int
		for i := 0; i < slots; i++ {
			id := vis.ChannelEntity[i]
			if id == 0 {
				continue
			}
			objectID := vis.ChannelObjectID[i]

			var stateData []byte
			if cache != nil {
				stateData = w.serializeEntityChannelCached(cache, &w.chanScratch, sess, id, objectID)
				if chanViewCheck {
					w.checkViewRecordLocked(sess, id, objectID, stateData)
				}
			} else {
				stateData = w.serializeEntityForChannelIn(&w.chanScratch, sess, id, objectID)
			}
			if stateData != nil {
				SetEntityState(conn.GetServerObject(i+1), stateData)
				if debuglog.Packets() {
					occupiedChannels = append(occupiedChannels, int(session.EntityChannel(i+1))) // for the SUMMARY line alone
				}
			}
		}

		if debuglog.Packets() {
			log.Printf("CHANNEL_MAP: SUMMARY candidates=%d occupied=%d/%d new=%d channels=%v",
				len(candidates), len(occupiedChannels), slots, newCount, occupiedChannels)
		}

		return true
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
	w.fillChanEntryLocked(&e, id, nil)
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
	w.fillChanEntryLocked(&e, id, nil)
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
// visibilityPassLocked): every NPC and player near it to its connection's
// view distance it may see, each papered board's name plate beside its
// board (after every candidate, in their boards' order), its pets and its
// tour pinned. nearby, cands and plates are buffers to reuse (nil: new);
// they come back with what they hold, cands the candidates. It reads the
// world alone: the split pass runs it for every session at once
// (tickpar_passes.go). Must be called with the lock held.
func (w *World) viewCandidatesLocked(player *Player, conn *session.ConnectionData, nearby []EntityID, cands, plates []entityDist) ([]EntityID, []entityDist, []entityDist) {
	now := time.Now()
	viewX, viewZ := w.introViewLocked(player, now)
	nearby = w.SpatialIndex.appendRadius(nearby[:0], viewX, viewZ, float32(conn.ViewDistance()))

	// Filter out self, dead entities (unless recent corpse), and build
	// distance list; and each papered board's name plate beside it
	// (boardplate.go: found here with the board, put after every candidate
	// in the order of their boards)
	candidates, plates := cands[:0], plates[:0]
	blind := player.hasEffect(assassinBlind)
	for _, id := range nearby {
		if id == player.ServerID {
			continue
		}
		// a GM's /gminvis: it and what it owns (gmvanish.go)
		if w.vanishedFromLocked(id, player) {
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
			if w.mercHiddenFromLocked(npc, player) {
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
			candidates = append(candidates, entityDist{ID: id, DistSq: dx*dx + dz*dz})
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

// viewOrderLocked is the candidates in the view's order, cut at the
// session's slots: a quest's wall near the player first, the player's fight
// ahead of a crowd past the slots (keeptarget.go), then the nearer.
// assistTarget finds the group's main assist's target (nil: targetOfLocked;
// keepFightOfLocked). Must be called with the lock held.
func (w *World) viewOrderLocked(sess *session.Session, player *Player, candidates []entityDist, slots int, assistTarget func(*Player) Entity) []entityDist {
	// Sort by distance (closest first), a quest's wall near the player
	// before everything (questwalls.go), and any other invisible blocker
	// (a trigger's door ward: Tallon's fortress while its sentry lives):
	// a crowd never pushes it out, so CLIENT keeps it solid
	pinWall := func(c entityDist) bool {
		if c.DistSq > questWallPin*questWallPin {
			return false
		}
		n, ok := w.NPCs[c.ID]
		if !ok {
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
	// (each candidate's pin found once, not at each comparison; and
	// slices.SortFunc, the same pattern-defeating quicksort as
	// sort.Slice's made from the same template, without its reflection:
	// the same order, a profile of the Live shard's 2026-11-20)
	for i := range candidates {
		candidates[i].pin = pinWall(candidates[i])
	}
	// a crowd past the slots: the player's fight ahead of it (keeptarget.go)
	if len(candidates) > slots {
		w.keepFightOfLocked(sess, player, candidates, assistTarget)
	}
	sortView(candidates)

	// Cap at the session's slots
	if len(candidates) > slots {
		candidates = candidates[:slots]
	}
	return candidates
}

// viewAssignLocked lays the view's candidates (viewOrderLocked's) on the
// session's slots: an entity still in view keeps its slot, one gone marks
// its channel removed and frees it, and each new one takes the first free
// slot under a new object id (each a CHANNEL_MAP line when logPackets). It
// returns the entities new to the view. It
// writes the session's own tables and channels alone (the split pass runs it
// for every session at once when there is no OnEntityEnter and no packet
// log: tickpar_passes.go). Must be called with the lock held.
func (w *World) viewAssignLocked(sess *session.Session, conn *session.ConnectionData, vis *VisibilityState, candidates []entityDist, slots int, logPackets bool) int {
	// Build set of currently visible entity IDs for fast lookup
	visibleSet := make(map[EntityID]bool, len(candidates))
	for _, c := range candidates {
		visibleSet[c.ID] = true
	}

	// Phase 1: Identify channels to keep (entity still visible)
	usedChannels := make(map[EntityID]int) // entity ID -> channel index
	for i := 0; i < slots; i++ {
		id := vis.ChannelEntity[i]
		if id == 0 {
			continue
		}
		if visibleSet[id] {
			usedChannels[id] = i
		}
	}

	// Phase 2: Deactivate channels for entities no longer visible
	for i := 0; i < slots; i++ {
		id := vis.ChannelEntity[i]
		if id == 0 {
			continue
		}
		if _, kept := usedChannels[id]; !kept {
			// The entity's own id and type with the flag cleared, which
			// CLIENT's ChannelEntity reads as "delete it, make nothing";
			// 162 zero bytes would be type 0 (see MarkRemoved).
			if state := conn.GetServerObject(i + 1); state != nil {
				state.MarkRemoved()
			}
			vis.ChannelEntity[i] = 0
			vis.ChannelObjectID[i] = 0
		}
	}

	// Phase 3: Assign new entities to free channels
	newCount := 0
	for _, c := range candidates {
		if _, already := usedChannels[c.ID]; already {
			continue
		}
		// Find a free channel
		freeIdx := -1
		for i := 0; i < slots; i++ {
			if vis.ChannelEntity[i] == 0 {
				freeIdx = i
				break
			}
		}
		if freeIdx < 0 {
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
		usedChannels[c.ID] = freeIdx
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
