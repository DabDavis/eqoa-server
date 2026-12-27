package entity

import (
	"encoding/binary"
	"fmt"
	"sync/atomic"

	"github.com/eqoa/server/internal/session"
)

// chancache.go — an entity's channel made when the entity changes, not once a
// viewer a tick.
//
// entityChannelSyncSystem keeps every occupied channel of every session at what
// its entity is now, each tick, and a creature in a town is on the channels of
// everyone near it. What a channel holds splits in two:
//
//   - the entity's own, the same for everyone: putNPCUpdate's or
//     putPlayerUpdate's bytes (all but the object id, bytes 1-4, which is the
//     viewer's table's), a corpse's bytes 26/27/58, the NPC's dyes, robe and
//     decoration's art, the wearer's dyes and piece auras, and whom the entity
//     targets;
//   - the viewer's: the object id, the target's id in the viewer's table, the
//     look the viewer's client asked for (forViewerAuras) and, of an entity in a
//     duel, a fight between players, a challenge or a pet's art alone, every
//     *ViewLocked.
//
// fillChanEntryLocked makes the first part and layChannelLocked lays the second
// over a copy of it. Until 2026-11-26 both were made for every viewer every
// tick; until 2026-12-27 the first once a pass, but the second, and its put on
// the channel, for every viewer still: 55,000 records a tick at 550 players, a
// third of a core and 9 ms of the tick's own thread, nearly all of them the
// bytes the channel already held (the owner: "optimize the ticks ... for the
// server to hold many more").
//
// So an entity's part is kept (chanKept) and made again each pass beside it:
// when the two differ it is the new one, under a version no other part ever had.
// A record that is the entity's part, the object id and the target's id alone
// (chanEntry.plain) goes on its channel under that version
// (session.StateUpdateData.PutLaid), and a channel that still holds the version
// is left alone, unless its viewer's table or look has changed since
// (tickpar_passes.go). Anything else that writes a channel takes the version off it.
// One record in 128 is laid again every tick whatever its version, so that a
// change this forgot would show for seconds, not for good; chanViewCheck, on in
// this package's tests, holds every channel to a record made afresh at every
// pass's end, chancache_test.go to a verbatim copy of the serializer before any
// of this (chanlegacy_test.go), and TestTickRigChannels does on a real database.

// chanEntry is one entity's part of its channels (the doc above).
type chanEntry struct {
	kind   chanKind
	plain  bool // no viewer has a write of its own on it (plainLocked)
	arted  bool // chanNPC: a decoration, whose art is art to a client that draws decorations (decorlights.go)
	art    uint32
	board  *NPC     // chanPlate: the board whose plate it is
	plate  EntityID // and the plate's own id, its name's or its title's
	npc    *NPC     // chanNPC: the NPC; chanPlate: w.NPCs[id], nil when none
	p      *Player  // chanPlayer
	base   [EntityStateSize]byte
	dyes   *Dyes
	auras  *PieceAuras
	target Entity // targetOfLocked's
}

type chanKind uint8

const (
	chanNone   chanKind = iota // neither a plate, an NPC nor a player: no channel
	chanPlate                  // a board's name plate (boardplate.go)
	chanNPC                    // an NPC
	chanPlayer                 // a player
)

// is reports e and o the same part: a viewer's record of either is the same.
func (e *chanEntry) is(o *chanEntry) bool {
	return e.kind == o.kind && e.plain == o.plain && e.arted == o.arted && e.art == o.art && e.board == o.board && e.plate == o.plate &&
		e.npc == o.npc && e.p == o.p && e.target == o.target && e.base == o.base &&
		(e.dyes == nil) == (o.dyes == nil) && (e.dyes == nil || *e.dyes == *o.dyes) &&
		(e.auras == nil) == (o.auras == nil) && (e.auras == nil || *e.auras == *o.auras)
}

// chanKept is an entity's part kept from pass to pass (the file's doc).
type chanKept struct {
	id    EntityID
	gone  bool          // swept from the cache: found anew by a slot that still has it
	aims  bool          // e.target is somebody
	pass  atomic.Uint64 // the last pass with the entity on a channel (claim)
	ver   uint64        // the part's own number: another at each change, none ever twice; 0 before the first
	e     chanEntry     // its dyes and auras are the two below, not the entity's own, which change under it
	dyes  Dyes
	auras PieceAuras
	hat   []byte // a plain part whole in today's client's look (hatAuraChannel): a copy for each viewer, not a making
}

// claim reports the pass's first use of k: whoever has it makes the part anew.
func (k *chanKept) claim(pass uint64) bool {
	last := k.pass.Load()
	return last != pass && k.pass.CompareAndSwap(last, pass)
}

// renewLocked makes k's part anew, in to, and takes it with a version of its
// own when it is not what k has. Must be called with the lock held.
func (w *World) renewLocked(k *chanKept, to *chanEntry) {
	*to = chanEntry{}
	w.fillChanEntryLocked(to, k.id)
	if k.ver != 0 && k.e.is(to) {
		return
	}
	k.e = *to
	if to.dyes != nil {
		k.dyes = *to.dyes
		k.e.dyes = &k.dyes
	}
	if to.auras != nil {
		k.auras = *to.auras
		k.e.auras = &k.auras
	}
	k.aims = to.target != nil
	k.hat = k.hat[:0]
	if to.plain {
		k.hat = hatAuraChannel(k.hat, k.e.base[:], k.e.dyes, k.e.auras)
	}
	k.ver = w.chanCache.vers.Add(1)
}

// layKeptLocked is k's entity's channel as sess sees it under objectID, look
// what sess's client asked for: layChannelLocked's, a plain part's in today's
// client's look copied from the one k has. What it returns is s's until the
// next call. Must be called with the lock held.
func (w *World) layKeptLocked(k *chanKept, s *chanScratch, sess *session.Session, look session.ChannelLook, objectID uint32) []byte {
	e := &k.e
	if len(k.hat) == 0 || !look.Hat() {
		return w.layChannelLocked(e, s, sess, objectID)
	}
	if s.disc == nil {
		s.disc, s.live = make([]byte, EntityStateSize), make([]byte, 0, chanScratchSize)
	}
	buf := append(s.live[:0], k.hat...) // what a viewer changes is before byte 99, the live look's as the disc's (liveChannel)
	binary.LittleEndian.PutUint32(buf[1:5], objectID)
	if e.arted && look.Decor != 0 {
		binary.LittleEndian.PutUint32(buf[28:32], e.art)
	}
	putChannelTargetOfLocked(w, sess, e.kind == chanPlayer, e.target, buf)
	return buf
}

// chanCache is every kept part, by entity (the file's doc).
type chanCache struct {
	at   map[EntityID]*chanKept
	pass uint64        // the pass running, or the last one
	laid int           // the channels that pass laid, of all on
	vers atomic.Uint64 // the last version given
}

// chanSweepEvery is how many passes apart the parts of entities on nobody's
// channels are let go.
const chanSweepEvery = 512

// keptOf is id's kept part, made (with no version yet) when there is none.
func (c *chanCache) keptOf(id EntityID) *chanKept {
	if k := c.at[id]; k != nil {
		return k
	}
	if c.at == nil {
		c.at = make(map[EntityID]*chanKept)
	}
	k := &chanKept{id: id}
	c.at[id] = k
	return k
}

// sweep lets go of the parts no pass has used since the last sweep.
func (c *chanCache) sweep() {
	for id, k := range c.at {
		if k.pass.Load()+chanSweepEvery <= c.pass {
			k.gone = true
			delete(c.at, id)
		}
	}
}

// chanViewCheck has every pass check each channel against a record made
// afresh, and a plain part against what its viewers would write (this
// package's tests: main_test.go), and panic on a byte apart.
var chanViewCheck = false

// fillChanEntryLocked makes id's entry: every read of the entity alone its
// channel takes (the file's doc), as the serializer made them before the
// cache (ca939510's serializeEntityDiscIn and serializeEntityForChannelIn,
// kept as chanlegacy_test.go's oracle). Must be called with the lock held.
func (w *World) fillChanEntryLocked(e *chanEntry, id EntityID) {
	if board := w.plateBoardLocked(id); board != nil {
		e.kind, e.board, e.plate = chanPlate, board, id
		if n, ok := w.NPCs[id]; ok { // the old path looked for an NPC of any id, a plate's too
			e.npc = n
			if n.WornMask != 0 {
				e.auras = w.NPCPieceAurasOf(n)
			}
			e.dyes = w.npcDyesLocked(n)
		}
		return
	}
	if g := w.ghosts[id]; g != nil { // in no world, seen by a few (ghost.go)
		e.kind, e.npc = chanNPC, g.npc
		putGhost(e.base[:], g)
		robe := ""
		if !g.Mark {
			e.dyes, robe = w.npcDyesLocked(g.npc), g.npc.classKey()
		}
		w.entryLookLocked(e, robe)
		return
	}
	if npc, ok := w.NPCs[id]; ok {
		e.kind, e.npc = chanNPC, npc
		buf := putNPCUpdate(e.base[:], 0, npc)
		if npc.Dead {
			buf[58] = 0x0e // AnimationState.Die
			// a corpse, as the reference server turns a kill's channel: byte 26 (CLIENT's
			// VIEntity +0x18: 1 selectable, 2 a corpse) 3, health 0. The corpse
			// bit is what makes CLIENT's attack button ask for the loot
			// (ToggleAutoAttack's 0x0015, handlers/loot.go); without it a
			// creature the game shows as attackable could not be looted at all
			// (InteractWithTarget sends nothing for one: F3 20261026-042112)
			buf[26] = 3
			buf[27] = 0
		}
		e.dyes = w.npcDyesLocked(npc)
		e.target = w.targetOfLocked(npc)
		// a recipe's actor (dungeonLook: the Icetomb King's crown and axe,
		// the Queen's cloth and her ward) shows its auras with no worn records
		if npc.WornMask != 0 || npc.hoptorGuard() || npc.dungeonLook != nil {
			e.auras = w.NPCPieceAurasOf(npc)
		}
		w.entryLookLocked(e, npc.classKey())
		return
	}
	if p, ok := w.Players[id]; ok {
		e.kind, e.p = chanPlayer, p
		putPlayerUpdate(e.base[:], 0, p)
		e.target = w.targetOfLocked(p)
		e.dyes, e.auras = p.LookDyes(), w.PieceAurasOf(p)
		e.plain = w.plainLocked(e)
	}
}

// entryLookLocked puts on an NPC's part what is alike for every viewer though
// it is not the NPC's own bytes: its dyes' nearest tints (npcdyes.go,
// mercdyes.go), the robe robe's dyes put on, a decoration not to be selected
// (its art is the viewer's: layDiscLocked), and an NPC never to be (npctitle.go's
// noselect). None of the bytes is one a viewer writes. Must be called with the
// lock held.
func (w *World) entryLookLocked(e *chanEntry, robe string) {
	npc, buf := e.npc, e.base[:]
	if art := w.decorLights.art.Load(); art != nil && len(*art) != 0 {
		if a, ok := (*art)[npc.classKey()]; ok {
			buf[26] &^= 1
			e.arted, e.art = true, a.Model
		}
	}
	putNPCDyeTints(e.dyes, buf)
	putNPCDyeRobeKey(robe, buf)
	if npc.NoSelect && !npc.Dead {
		buf[26] &^= 1 // no Tab, no click, no target box
	}
	e.plain = w.plainLocked(e)
}

// plainLocked reports that no viewer's *ViewLocked writes on e's entity
// (writeViewerLocked): it is no pet's of an owner who duels or fights players,
// no challenge's or siege's, no pet with an art of its own; no player who duels,
// fights players or waits to rise. Must be called with the lock held.
func (w *World) plainLocked(e *chanEntry) bool {
	duels := func(id EntityID) bool { return len(w.duels.of) != 0 && w.duelOnLocked(id) != nil }
	switch e.kind {
	case chanNPC:
		n := e.npc
		if n.siege != nil || n.challenge != nil || n.Art != 0 {
			return false
		}
		if n.Owner == 0 {
			return true
		}
		o := w.Players[n.Owner]
		return !duels(n.Owner) && (o == nil || !o.pvpLive())
	case chanPlayer:
		return !e.p.respawnPending() && !e.p.pvpLive() && !duels(e.p.ServerID)
	}
	return false
}

// writeViewerLocked is every write on buf, e's entity's record to sess, that is
// one viewer's and not another's. Must be called with the lock held.
func (w *World) writeViewerLocked(e *chanEntry, sess *session.Session, buf []byte) {
	if npc := e.npc; e.kind == chanNPC {
		w.duelViewPetLocked(sess, npc, buf)   // a duel opponent's pet as a creature (duel.go)
		w.pvpViewPetLocked(sess, npc, buf)    // a foe's pet, to be swung at (pvp.go)
		w.challengeViewLocked(sess, npc, buf) // a Metal Moogie not one's own to fight (metalmoogie.go)
		w.petArtViewLocked(sess, npc, buf)    // a pet's art (a rank's PetArt), to a client that draws it (decorlights.go)
		return
	}
	// // NOTHING IS OVERRIDDEN HERE. SerializePlayerUpdate already writes the
	// player's NPCType — 145 = class, 146 = 0x00 — and that is what retail
	// sends for every player in pcaps/ps2_sandstorm.pcap.
	//
	// Two writes used to follow, labelled "NPCType 0x0080 (player bit
	// set)", and both were the bugs statesync.go's own comments record as
	// fixed:
	//
	//   PutUint16(buf[146:148], 0x0080)  set byte 146 to 0x80, which is the
	//     NPC bit — the exact mistake that had the client running the NPC
	//     appearance path for players and the player path for NPCs.
	//   PutUint16(buf[185:187], 0x0080)  wrote into the "C# tail" no real
	//     server sends, at offsets that are live fields in the client's own
	//     entity struct. Once the buffer shrank from 201 to its true wire
	//     size of 162 this was simply out of range, and it PANICKED the
	//     tick goroutine the first time a second player came into view:
	//     slice bounds [:187] with capacity 162.
	//
	// A player is distinguished from an NPC by the high half being ZERO,
	// which is what the serializer already does, so there is nothing for
	// the visibility path to add.
	w.duelViewLocked(sess, e.p.ServerID, buf) // a duel opponent as a creature (duel.go)
	w.pvpViewLocked(sess, e.p, buf)           // a foe, to be swung at (pvp.go)
	w.ctfViewLocked(sess, e.p, buf)           // the arena's teams by their names' colours (ctf.go)
}

// layChannelLocked is the channel of e's entity as sess sees it under
// objectID, made in s's buffers (nil: new ones; what it returns is s's until
// the next call): the disc's look (layDiscLocked) in the look sess's client
// asked for (forViewerAuras). Must be called with the lock held.
func (w *World) layChannelLocked(e *chanEntry, s *chanScratch, sess *session.Session, objectID uint32) []byte {
	var disc, live []byte
	if s != nil {
		if s.disc == nil {
			s.disc, s.live = make([]byte, EntityStateSize), make([]byte, 0, chanScratchSize)
		}
		disc, live = s.disc, s.live
	}
	buf := w.layDiscLocked(e, disc, sess, objectID)
	if buf == nil {
		return nil
	}
	return forViewerAuras(live, sess, buf, e.dyes, e.auras)
}

// layDiscLocked is the channel in the disc's look of e's entity as sess sees
// it under objectID, made in to (EntityStateSize bytes; nil: a new buffer;
// a plate's is a new one), nil for no entity: e's part with its viewer's own
// laid over it. Must be called with the lock held.
func (w *World) layDiscLocked(e *chanEntry, to []byte, sess *session.Session, objectID uint32) []byte {
	switch e.kind {
	case chanNone:
		return nil
	case chanPlate:
		return serializePlateID(e.plate, objectID, e.board) // a board's name plate, from its board as it stands (boardplate.go)
	}
	if to == nil {
		to = make([]byte, EntityStateSize)
	}
	buf := to[:EntityStateSize]
	copy(buf, e.base[:])
	binary.LittleEndian.PutUint32(buf[1:5], objectID)
	if e.arted && sess != nil && sess.DecorLightsLayout() != 0 {
		binary.LittleEndian.PutUint32(buf[28:32], e.art) // a decoration's art, to a client that draws decorations (decorlights.go)
	}
	if !e.plain {
		w.writeViewerLocked(e, sess, buf)
	} else if chanViewCheck {
		is := string(buf)
		if w.writeViewerLocked(e, sess, buf); string(buf) != is {
			panic(fmt.Sprintf("chancache: a viewer writes on a part taken for plain: %x, was %x", buf, is))
		}
	}
	putChannelTargetOfLocked(w, sess, e.kind == chanPlayer, e.target, buf)
	return buf
}
