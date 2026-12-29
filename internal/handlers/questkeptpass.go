package handlers

import (
	"time"

	"github.com/eqoa/server/internal/content"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// questkeptpass.go — a character's marks, pointers and head marks worked out
// again only when something they are made from changed.
//
// Every second the worker made each character's three sets anew and compared
// them with the last sent, almost always the same: a sixth of all the server's
// processor time with 704 players on the production server (2026-12-29, 12.6 s
// of 76 s in half a minute), three in four of whom stood where they had stood.
// What a set is made from is counted already (a character's quests: movesOf;
// everybody's: gen; its pack: database.InventoryVersion; the content packs:
// content.Gen) or is a number at hand (its level, class, race, tunar), and the
// World says in one look where it stands and whether a standing may have moved
// (entity.QuestFace). While all of that is as it was, so is the set.
//
// What moves with time alone (a day's quests at midnight, a season, a fever's
// marker, a coach learned, the spots of the creatures, read every half minute)
// is seen when the kept set is keptPassAge old.

// keptPassAge is how long a kept set stands at most with nothing it is made
// from changed, keptPassMove how far its character may have gone since (some
// two seconds' run: the marks are ordered, and a creature's nearest camps
// picked, by how far they are).
const (
	keptPassAge  = 10 * time.Second
	keptPassMove = 15
)

// passKey is what a character's sets are made from, each as a number that
// changes with it.
type passKey struct {
	cat                             uintptr
	gen, moves, content             uint64
	pack, standings                 uint64
	level, class, race, wire, tunar int
	mode                            int32 // the head marks' (quests.markers)
	filter                          uint8 // the map's
}

// keptPass is a set worked out: from what, when and where its character stood.
// The zero one is none.
type keptPass struct {
	key  passKey
	at   time.Time
	face entity.QuestFace
}

// passNowLocked is what a set of the character's made now is made from; false
// when none made now may be kept: it is not in the world, or its pack was
// written a moment ago (its rows may still be read as they were: Settled) or
// is not watched. Must be called with q.mu held.
func (q *QuestEngine) passNowLocked(p *entity.Player, c *questChar, now time.Time) (keptPass, bool) {
	if q.gw == nil || p == nil || q.noKeptPass {
		return keptPass{}, false
	}
	pack, ok := database.InventoryVersion(c.serverID)
	if !ok || !pack.Settled(now) {
		return keptPass{}, false
	}
	face, ok := q.gw.QuestFace(p, q.cat.asked)
	if !ok {
		return keptPass{}, false
	}
	return keptPass{at: now, face: face, key: passKey{
		cat: q.catIdentity(), gen: q.gen.Load(), moves: q.movesOf(c.serverID), content: content.Gen(),
		pack: pack.Seq, standings: face.Standings,
		level: p.Level, class: p.Class, race: p.Race, wire: entity.WireRace(p.Race), tunar: p.Tunar,
		mode: questHeadMode.Load(), filter: c.marksFilter,
	}}, true
}

// stands is whether the set is still the character's, by what one made now
// would be made from: the same, no older than age, and (move not negative) its
// character no further than move from where it stood.
func (k *keptPass) stands(now keptPass, age time.Duration, move float32) bool {
	if k.at.IsZero() || k.key != now.key {
		return false
	}
	if d := now.at.Sub(k.at); d < 0 || d >= age {
		return false
	}
	if move < 0 {
		return true
	}
	dx, dz := now.face.X-k.face.X, now.face.Z-k.face.Z
	return now.face.World == k.face.World && dx*dx+dz*dz <= move*move
}
