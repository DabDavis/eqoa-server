package entity

import (
	"log"
	"time"
)

// noreprisal.go — a fight a creature cannot answer ends, and it is whole again
// (Live, 2026-12-21: a summoner stood 15.5 off Tallon Zek's sentry behind a
// pillar and sent pet after pet at it; it holds its post, its breath needs
// sight of whom it falls on, and it stood there and took it).
//
// A chase the ground holds gives up at chaseHeld (chase.go), but by the enemy of
// the moment alone. Three fights got past that:
//
//   - a creature that holds its post (npcaggro's holds) is never held by the
//     ground, so it never gave up (#313 had it do so on an enemy hidden from it,
//     which a pet's turn put off, and which a tank at it did not stop). Now, once every player of its fight has been
//     out of its answer for chaseHeld it does (postHeldLocked), whatever it
//     fights meanwhile. Its answer is its reach, or its sight, as far as it casts
//     from afar (answersLocked). Time in its sight takes back only as much time
//     out of it, so a peek does not start the wait again; one in its reach does;
//   - each pet sent at a creature under a ledge began its wait anew. Now what it
//     has been held from the players of a fight adds up (heldTooLongLocked): time
//     on a pet stops the count and does not clear it. A player in its reach
//     clears it, or chaseHeld of running at one unhindered;
//   - one whose enemy paced a ledge ran to and fro under it and was never held.
//     Under or over an enemy it has no way to, it is held, running or not
//     (underEnemyLocked).
//
// A player who runs from a creature on ground it can follow him over is not held
// from it: kiting is as it was. Nor is a creature rooted where it stands.

// fightPlayersLocked calls see for each living player of npc's fight in its
// world: those on its hate list, and the owners of the pets and mercenaries on
// it (one may be seen twice). Must be called with the lock held.
func (w *World) fightPlayersLocked(npc *NPC, see func(*Player)) {
	for id := range npc.Threats {
		p := w.Players[id]
		if p == nil {
			if o := w.NPCs[id]; o != nil && o.Owner != 0 {
				p = w.Players[o.Owner]
			}
		}
		if p != nil && !p.IsDead() && p.World == npc.World {
			see(p)
		}
	}
}

// inReachLocked reports a player where npc's melee reaches him from where it
// stands: near enough, on its floor. Must be called with the lock held.
func (w *World) inReachLocked(npc *NPC, p *Player) bool {
	return distXZ(npc.X, npc.Z, p.X, p.Z) <= npcReach(npc) && !flownOutOfReach(npc, p) &&
		(absf(p.Y-npc.Y) <= npcLevel(npc) || !w.floorKnownLocked(npc.World, p.X, p.Y, p.Z))
}

// answersLocked reports a player in npc's sight (as its casts from afar look:
// templateFarTurnLocked), within the farthest of those casts when it has any.
// One with none answers whoever it sees: a post it holds is a GM's choice, and
// so is that it may be shot at there. Must be called with the lock held.
func (w *World) answersLocked(npc *NPC, p *Player) bool {
	if t := npc.tmpl; t != nil && t.farCasts {
		far := 0.0
		for i := range t.abilities {
			if t.abilities[i].OutOfReach {
				far = max(far, t.abilities[i].RangeOr())
			}
		}
		if dist3(npc.X, npc.Y, npc.Z, p.X, p.Y, p.Z) > float32(far) {
			return false
		}
	}
	return w.inSightLocked(npc.World, npc.X, npc.Y, npc.Z, p.X, p.Y, p.Z)
}

// postHeldLocked reports a creature holding its post that gives up: every
// player of its fight out of its answer for chaseHeld (the file's doc). A fight
// with no player in it is as before. Must be called with the lock held.
func (w *World) postHeldLocked(npc *NPC, dt float32) bool {
	if npc.Owner != 0 || !w.aggro.holdsFor(npc.Name) {
		return false
	}
	players, reached, answered := 0, false, false
	w.fightPlayersLocked(npc, func(p *Player) {
		players++
		reached = reached || w.inReachLocked(npc, p)
		answered = answered || reached || w.answersLocked(npc, p)
	})
	step := time.Duration(dt * float32(time.Second))
	switch {
	case players == 0 || reached:
		npc.chase.unanswered = 0
	case answered:
		npc.chase.unanswered = max(npc.chase.unanswered-step, 0)
	default:
		npc.chase.unanswered += step
	}
	if npc.chase.unanswered < chaseHeld {
		return false
	}
	log.Printf("Chase: %s holds its post with no one it can reach or see for %v: gives up", npc.Name, chaseHeld)
	return true
}

// heldTooLongLocked adds up how long a creature has been held from the players
// it fights, over the whole of its fight, and reports chaseHeld of it. Call it
// after its step at its enemy; wasHeld is whether it was held before that step,
// from its last at last. Must be called with the lock held.
func (w *World) heldTooLongLocked(npc *NPC, inReach, wasHeld bool, last, now time.Time) bool {
	c := &npc.chase
	if w.Players[c.goal] == nil || npc.CurrentEnemy != c.goal || last.IsZero() {
		return false // a pet's or another creature's turn: the count waits
	}
	step := min(max(now.Sub(last), 0), 500*time.Millisecond)
	switch {
	case inReach:
		c.heldFor, c.freeFor = 0, 0
	case !c.heldSince.IsZero():
		c.freeFor = 0
		if wasHeld {
			c.heldFor += step
		}
	default:
		if c.freeFor += step; c.freeFor >= chaseHeld {
			c.heldFor = 0
		}
	}
	return c.heldFor >= chaseHeld
}

// underEnemyLocked reports npc under or over its enemy at (x, y, z), d off, on
// another floor the ground knows, its last search having found no way there.
// Must be called with the lock held.
func (w *World) underEnemyLocked(npc *NPC, x, y, z, d float32, now time.Time) bool {
	return d <= npcReach(npc)+routeLook && absf(y-npc.Y) > routeLevel && now.Before(npc.chase.route.failedUntil) &&
		w.floorKnownLocked(npc.World, x, y, z)
}
