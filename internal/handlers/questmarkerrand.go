package handlers

import (
	"maps"
	"math"
	"slices"
	"sync/atomic"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// The way marks (questmarkspots.go) go only where a step's target is in
// another world or home, so a step a waysender sends the player to within the
// same land marked the target alone: Farmer Hops's seed marked Bebbin
// Mossfoot outside Rivervale and not Waysender Naelarie in Qeynos, whose trip
// the step's errand opens (Live petition 7034: "no marker for waysender").
// Such a step is marked at the waysender too while riding is far shorter than
// the road.

// wayNamesKept is wayNames'.
var wayNamesKept atomic.Pointer[[]string]

// wayNames is wayRoutes' names in order, sorted once: a marks pass goes through
// them for every step under way, every second for every player.
func wayNames() []string {
	if k := wayNamesKept.Load(); k != nil && len(*k) == len(wayRoutes) {
		return *k
	}
	names := slices.Sorted(maps.Keys(wayRoutes))
	wayNamesKept.Store(&names)
	return names
}

// errandWayLocked is the travel NPC in the player's place whose trip the
// step's errand opens (waysendererrands.go) and that makes the shortest way to
// target: the walk to the NPC and the walk on from where its trip lands,
// together shorter than the road by coachStopGain or more. Must be called with
// q.mu held.
func (q *QuestEngine) errandWayLocked(spots map[string][]entity.NPCSpot, p *entity.Player, quest int, st *database.QuestStep,
	world uint8, x, z float32, target entity.NPCSpot) (wayHop, bool) {
	walk := func(ax, az, bx, bz float32) float64 { return math.Hypot(float64(ax-bx), float64(az-bz)) }
	here, targets := wayNodeAt(world, x, z), st.Targets()
	seeks := func(e wayErrand) bool { return e.seeks(quest, targets) }
	var best wayHop
	shortest, found := walk(x, z, target.X, target.Z)-coachStopGain, false
	for _, npc := range wayNames() {
		for _, r := range wayRoutes[npc] {
			if r.Vampire || p.Level < r.MinLevel || !slices.ContainsFunc(r.Errands, seeks) {
				continue
			}
			if q.gw != nil && !r.Side.takes(q.gw.EvilSide(p)) {
				continue
			}
			var land wayPlace
			if r.At != nil {
				land = *r.At
			} else if a := spots[foldName(r.Arrive)]; len(a) > 0 {
				land = wayPlace{World: a[0].World, X: a[0].X, Z: a[0].Z}
			} else {
				continue
			}
			if wayNodeAt(land.World, land.X, land.Z) != here {
				continue
			}
			on := walk(land.X, land.Z, target.X, target.Z)
			for _, s := range spots[foldName(npc)] {
				if via := walk(x, z, s.X, s.Z) + on; !s.SpawnOnly && wayNodeOf(s) == here && via <= shortest {
					best, shortest, found = wayHop{from: s, to: land.World, name: r.To}, via, true
				}
			}
		}
	}
	return best, found
}
