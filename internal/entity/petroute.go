package entity

import (
	"log"
	"time"
)

// petroute.go — an attacking pet finds its way between floors (Slagbreath petitions 7376 and 7450:
// a cleric beaten to death beside three necromancers whose aggressive pets stood and did nothing).
//
// In the Odus tower the three pets had taken on a phantom two floors under them. A way there
// exists, 386 long by the stairs, and a search of the ground finds it in 1,754 points (4,289 the
// other way); a pet's gave up at petRouteNodes (800), said "finds no way" every 16 s, and the pets
// stood on the floor above. The phantom had long gone back to its place, whole and fighting nobody,
// and they were on it still, so nothing else that fought the group was looked at; and each pet's
// hold was a reason for the other two to stay (groupPetsFight).
//
// Two rules:
//   - an attacking pet's search goes on where it stopped, at most petDeepTick points a tick and of
//     the tick's share (routeTickNodes), to petDeepNodes in all, the pet standing the while. Its
//     legs are the ones every route's are (routeLegLocked: a floor all the way, no wall across it),
//     so a longer search is a longer walk and never a way through anything. A following pet's
//     search is as it was: when it finds none it is put by its owner.
//   - a pet still on its way to a creature whose fight is over (petFightOverLocked) turns back,
//     unless its owner sent it; and such a hold is no reason for the group's other pets to go.

const (
	petDeepNodes = 8000
	petDeepTick  = petRouteNodes
)

// routeSearch is a search of the ground that goes on over the ticks: its points, the cells reached,
// what waits, and how many points it has tried.
type routeSearch struct {
	nodes []routeNode
	taken map[routeKey]bool
	q     routeQueue
	tried int
}

// deepRouteLocked is routeWayLocked's search for an attacking pet, a tick's part of it (the file's
// doc). Must be called with the lock held.
func (w *World) deepRouteLocked(npc *NPC, r *chaseRoute, tx, ty, tz float32, now time.Time) routeDecision {
	s := r.search
	if s == nil || distXZ(s.nodes[0].x, s.nodes[0].z, npc.X, npc.Z) > 0.1 {
		s = &routeSearch{} // from where it stands now
	}
	limit := min(petDeepTick, w.routeLeft(), petDeepNodes-s.tried)
	if limit <= 0 {
		return routeWait // the tick's searches are spent
	}
	pts, tried, ok := w.searchRouteLocked(s, npc, tx, ty, tz, limit)
	w.routeSpent += tried
	s.tried += tried
	if !ok && s.q.Len() > 0 && s.tried < petDeepNodes {
		r.search = s
		return routeWait
	}
	r.search = nil
	if !ok || len(pts) == 0 || w.routeLosesPetLocked(npc, pts) {
		r.shut = s.q.Len() == 0 && s.tried <= len(routeDirs)+1 // as routeWayLocked's
		r.failedUntil = now.Add(routeAgain << min(r.fails, 3))
		r.fails++
		log.Printf("Chase: %s finds no way to (%.0f, %.0f, %.0f) from (%.0f, %.0f, %.0f) (%d points tried, a pet's)", npc.Name,
			tx, ty, tz, npc.X, npc.Y, npc.Z, s.tried)
		return routeUnavailable
	}
	r.pts, r.goalX, r.goalY, r.goalZ, r.fails, r.shut = pts, tx, ty, tz, 0, false
	log.Printf("Chase: %s goes round to (%.0f, %.0f, %.0f) from (%.0f, %.0f, %.0f): %d points (%d tried, a pet's)", npc.Name,
		tx, ty, tz, npc.X, npc.Y, npc.Z, len(pts), s.tried)
	return routeFollow
}

// routeLosesPetLocked is whether a pet's way leads farther from its owner than the pet break distance
// (petLost), where it would be put back beside him and set off again for ever: no way to it. Must be
// called with the lock held.
func (w *World) routeLosesPetLocked(npc *NPC, pts []routePoint) bool {
	o := w.petMasterLocked(npc) // a merc's pet is leashed to its merc
	if o == nil {
		return false
	}
	for _, p := range pts {
		if distXZ(p.x, p.z, o.X, o.Z) > petLost-petReach {
			return true
		}
	}
	return false
}

// petFightOverLocked is whether npc's fight is over for the pet: it stands whole, neither chasing
// nor on its way home, with nobody on its hate list and none of the pet's group swinging at it.
// Must be called with the lock held.
func (w *World) petFightOverLocked(ps *petState, npc *NPC) bool {
	owner := ps.owner
	return npc.CurrentEnemy == 0 && len(npc.Threats) == 0 && npc.HP >= npc.MaxHP && !npc.chase.on && !npc.chase.returning &&
		!(owner.Attacking() && owner.AttackTarget == npc.ServerID) && !w.petAssistsDamageLocked(ps, owner, npc) &&
		!w.petAssistsGroupMateLocked(ps, npc)
}

// petSentDiesLocked ends every order to attack a creature that has died: the same creature come back
// is not what a pet was sent at. Must be called with the lock held.
func (w *World) petSentDiesLocked(id EntityID) {
	for _, pets := range []map[EntityID]*petState{w.pets, w.sidePets} {
		for _, ps := range pets {
			if ps.sent == id {
				ps.sent = 0
			}
		}
	}
}

// petTurnsBackLocked is whether a pet on its way to t lets it go, t's fight being over. One its owner
// sent goes on, and so does one that has come to it, and one taken from the owner's press whose fight
// has not begun (a single press at a creature out of reach: the swing lapses long before the pet is
// there). Must be called with the lock held.
func (w *World) petTurnsBackLocked(ps *petState, t *NPC) bool {
	pet := ps.npc
	if ps.pressed == t.ServerID {
		if t.CurrentEnemy == 0 && len(t.Threats) == 0 && t.HP >= t.MaxHP && !t.chase.on && !t.chase.returning {
			return false
		}
		ps.pressed = 0 // in a fight now: turned back from once that is over
	}
	return ps.sent != t.ServerID && (distXZ(pet.X, pet.Z, t.X, t.Z) > petReach || absf(pet.Y-t.Y) > routeLevel) &&
		w.petFightOverLocked(ps, t)
}
