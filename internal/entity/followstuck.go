package entity

import (
	"log"
	"time"
)

// followstuck.go — a pet stuck on its way to whom it follows is put beside it
// (petition 2592: a merc's charmed lava centipede in Lavastorm, following its
// master over a bridge, "is getting stuck on rock").
//
// A summoned pet farther than petLost from its owner, or in another world, is
// put beside it at once (pet.go); a charmed one past petLost runs to its master
// through anything (charm.go's run). Inside petLost every pet walks
// (followslot.go, round what stands between: petwalk.go), and a pet whose way
// the walk cannot find (a placed rock, a wall, a ledge) stood behind it for as
// long as its owner stayed within petLost.
//
// The rule (followUnstuckLocked), for a player's class pet or charmed creature
// (petSystem), a stacking charm's animal (stackcharm.go) and a merc's pet,
// summoned or charmed (mercpet.go), each in its follow turn alone:
//   - only while it follows: not fighting, not in a duel's or a PvP fight, not
//     casting its template's heals and buffs, not on a charm's run, not standing
//     with its merc stood down. Any of those, and its watch lapses (a turn not
//     seen for followStuckLapse starts it again), so the window counts only
//     unbroken following;
//   - only with whom it follows within reach: in its world and within petLost
//     (past that the lost rule or the charm's run has it);
//   - only far from where it heads: more than followStuckFar (12) off its slot
//     (its owner's place when it has none). A follower near its slot stands by
//     design (followHolds, its owner walking up to it), and 12 is past every
//     slot's radius (3.5 to 6.5) and followWalkFar (8), the farthest a follower
//     walks back at a walk, so a pet that far off is one that should be moving;
//   - no progress for followStuckWindow (5 s): progress is either its own
//     advance toward whom it follows (how much nearer to where its owner stands
//     NOW it is than the place it stood at the window's start: a measure its
//     owner's own movement does not touch, so an owner running away, the gap
//     growing, does not count against a pet that runs after him), or the gap
//     itself closed (its owner coming back to a pet waiting ahead of its slot),
//     each by followStuckProgress (1) at least. Either restarts the window.
//     A pet that follows advances 3 or more a second (its walk), 15 or more in
//     a window; one sliding along a wall or stepping back and forth behind a
//     rock does not.
//
// Then it is put beside its owner as the lost rule puts it
// (followPlaceLocked(pet, owner, slot): its slot, else one turned round its
// owner it can walk to, else its owner's place), stopped, its way forgotten,
// the spatial index told, and the server's log says so once.
//
// Nothing else is changed: a pet with no stay of its own (the 0x0041 commands
// are stances, dismiss, back off and attack) follows; a merc told to stay
// (/merc stay) holds its place by mercHomeLocked and is no pet here, and its pet
// follows it, not the hirer; a back off (heldUntil) holds only its fights. The
// watch is the NPC's own, in memory: a keep restart makes a pet again
// (keeppet.go) with a fresh one.

const (
	// followStuckFar is how far off its slot a following pet must be to be
	// watched
	followStuckFar float32 = 12
	// followStuckProgress is the least advance (or closing of the gap) that
	// counts as progress
	followStuckProgress float32 = 1
	// followStuckWindow is how long a far pet may go without progress
	followStuckWindow = 5 * time.Second
	// followStuckLapse is the longest between two follow turns of one watch:
	// a fight, a cast, a run between starts the watch again
	followStuckLapse = time.Second
	// followStuckLevel is how far over or under whom it follows a pet near its
	// slot across the ground must stand to be watched: past a step, a stair's
	// turn (routeLevel is 4), on another floor
	followStuckLevel float32 = 8
	// petBoxedReach is how near a target it sees itself a fighting pet with no
	// way to it is put at it without its owner's sight of it (fightUnstuckLocked)
	petBoxedReach = 2 * petReach
)

// followStuck is a pet's watch on its way to whom it follows.
type followStuck struct {
	anchor *Player
	seen   time.Time // its last follow turn
	since  time.Time // the window's start
	x, z   float32   // where it stood then
	gap    float32   // how far off its anchor then
}

// petFollowSlotLocked is a pet's follow turn: put beside a when stuck
// (followUnstuckLocked), else to its slot s round a (followLocked). Must be
// called with the lock held.
func (w *World) petFollowSlotLocked(n *NPC, a *Player, s followSlot, dt float32, now time.Time) {
	if w.followUnstuckLocked(n, a, s, now) {
		return
	}
	w.followLocked(n, a, s, dt, now)
}

// followUnstuckLocked puts n beside a when it has been stuck on its way to its
// slot s round a (the file's doc), and reports whether it did. It looks at n
// where it stands before its step, so a pet held in place is seen as held.
// Must be called with the lock held.
func (w *World) followUnstuckLocked(n *NPC, a *Player, s followSlot, now time.Time) bool {
	st := &n.fstuck
	gap := distXZ(n.X, n.Z, a.X, a.Z)
	tx, tz := a.X, a.Z
	if followSlots {
		w.followFrameLocked(a, now)
		if sx, sz, ok := w.followSlotLocked(n, a, s); ok {
			tx, tz = sx, sz
		}
	}
	restart := func() {
		*st = followStuck{anchor: a, seen: now, since: now, x: n.X, z: n.Z, gap: gap}
	}
	// near its slot across the ground but on another floor (a ledge over its
	// owner, who dropped down a hole it cannot: Heirloom petition 4674) is far too
	near := distXZ(n.X, n.Z, tx, tz) <= followStuckFar && absf(n.Y-a.Y) <= followStuckLevel
	if n.World != a.World || gap > petLost || near {
		*st = followStuck{} // not watched: its window starts at its next far turn
		return false
	}
	if st.anchor != a || now.Sub(st.seen) > followStuckLapse {
		restart()
		return false
	}
	st.seen = now
	if distXZ(st.x, st.z, a.X, a.Z)-gap >= followStuckProgress || st.gap-gap >= followStuckProgress {
		restart() // it got on
		return false
	}
	if now.Sub(st.since) < followStuckWindow {
		return false
	}
	oldX, oldZ := n.X, n.Z
	n.X, n.Y, n.Z = w.followPlaceLocked(n, a, s)
	n.stopMoving()
	n.way = petWay{}
	if w.SpatialIndex != nil {
		w.SpatialIndex.Update(n.ServerID, oldX, oldZ, n.X, n.Z)
	}
	log.Printf("Pet: %q stuck %.1f off %s for %s at (%.0f, %.0f) in world %d: put beside it",
		n.Name, gap, a.Name, now.Sub(st.since).Round(time.Second), oldX, oldZ, n.World)
	*st = followStuck{}
	return true
}

// fightUnstuckLocked puts a fighting pet beside whom it follows when it has
// stood followStuckWindow with no way to its target and its owner is on another
// floor than it (Jibrish, 2026-12-27; until then only an owner on the target's
// floor), and one its owner sent at its target (petpull.go). It began with (Heirloom petition 4674: Cucumber dropped down
// the Plane of Sky's one-way tube to Ghizilanve, his mercs went with him, and
// their pets stood on the ledge above for the whole fight, "stuck up above").
// An attacking pet with no way waits for one (petwalk.go), and the follow
// watch above sees only a following pet, so nothing ended that wait. One not
// sent whose owner stands on its own floor keeps waiting, as before.
//
// On its target's own floor, held by something it finds no way round, it is put
// at its target once its owner sees that target (Heirloom petition 4802: a
// charmed lava centipede stood behind a rock through a fight until its master
// walked away). A target its owner cannot see leaves it waiting, so no pet is
// put through a wall at what its owner could not fight either. Must be called
// with the lock held.
func (w *World) fightUnstuckLocked(ps *petState, t *NPC, now time.Time) {
	pet := ps.npc
	a, s := ps.owner, slotPet
	if ms := ps.merc; ms != nil && ms.body != nil {
		a, s = ms.body, slotMercPet // a merc's pet follows its merc (mercpet.go)
	} else if w.sidePets[ps.owner.ServerID] == ps {
		s = slotSidePet // stackcharm.go
	}
	r := &pet.way.route
	noWay := a != nil && a.World == pet.World && pet.way.goal == t.ServerID && (r.fails > 0 || r.search != nil) && len(r.pts) == 0
	stalled := noWay || pet.pullStuck.stands(pet, t.ServerID, now) // petpull.go
	otherFloor := stalled && a != nil && a.World == pet.World && absf(a.Y-pet.Y) > routeLevel
	sent := stalled && ps.sent == t.ServerID && w.petMayJumpLocked(ps, t) // petpull.go: put at what it was sent at
	held := noWay && absf(t.Y-pet.Y) <= routeLevel && w.seesCreatureFromLocked(a.World, a.X, a.Y, a.Z, t)
	// caught on a corner a few steps from a target on its floor that it sees
	// itself, with no way to it (Live petition 6203: an enchanter's Blade Swarm
	// stood 5 off a child of Xrag in the small temple for 30 to 50 s at a time,
	// its route searched ten times a second, its owner round the corner and out
	// of the target's sight): put at it as one held; its own sight keeps it from
	// being put through a wall
	held = held || (noWay && absf(t.Y-pet.Y) <= routeLevel && distXZ(pet.X, pet.Z, t.X, t.Z) <= petBoxedReach &&
		w.seesCreatureFromLocked(pet.World, pet.X, pet.Y, pet.Z, t))
	if !otherFloor && !held && !sent {
		pet.fightStuck = time.Time{}
		return
	}
	if pet.fightStuck.IsZero() {
		pet.fightStuck = now
		return
	}
	if now.Sub(pet.fightStuck) < followStuckWindow {
		return
	}
	oldX, oldY, oldZ := pet.X, pet.Y, pet.Z
	again := sent && pet.pullStuck.put // the place beside it did not do
	pet.pullStuck.put = pet.pullStuck.put || sent
	if sent && (!held || again) {
		if again {
			pet.X, pet.Y, pet.Z = t.X, t.Y, t.Z
		} else {
			pet.X, pet.Y, pet.Z = w.placeAtLocked(t.World, t.X, t.Y, t.Z, pet.X, pet.Z, petReach-1)
		}
	} else if held {
		// within its reach of the target, on its owner's side of it
		pet.X, pet.Y, pet.Z = t.X, t.Y, t.Z
		if d := distXZ(a.X, a.Z, t.X, t.Z); d > petReach {
			x, z := t.X+(a.X-t.X)/d*(petReach-1), t.Z+(a.Z-t.Z)/d*(petReach-1)
			if y, ok := w.creaturePetFloorNearLocked(t.World, x, t.Y, z); ok && absf(y-t.Y) <= routeLevel {
				pet.X, pet.Y, pet.Z = x, y, z
			}
		}
	} else {
		pet.X, pet.Y, pet.Z = w.followPlaceLocked(pet, a, s)
	}
	toward := a.Y
	if held || sent {
		toward = t.Y
	}
	w.petPlacedLocked(pet, toward) // the water where it is put, not where it was
	pet.stopMoving()
	pet.way = petWay{}
	if w.SpatialIndex != nil {
		w.SpatialIndex.Update(pet.ServerID, oldX, oldZ, pet.X, pet.Z)
	}
	if held || sent {
		log.Printf("Pet: %q fighting %q stood %s at (%.0f, %.0f, %.0f), %.0f off it with no way round: put at it",
			pet.Name, t.Name, now.Sub(pet.fightStuck).Round(time.Second), oldX, oldY, oldZ, distXZ(oldX, oldZ, t.X, t.Z))
		pet.fightStuck = time.Time{}
		return
	}
	log.Printf("Pet: %q fighting %q stood %s at (%.0f, %.0f, %.0f), %.0f over or under it, with no way to it and %s on another floor: put beside %s",
		pet.Name, t.Name, now.Sub(pet.fightStuck).Round(time.Second), oldX, oldY, oldZ, absf(t.Y-oldY), a.Name, a.Name)
	pet.fightStuck = time.Time{}
}
