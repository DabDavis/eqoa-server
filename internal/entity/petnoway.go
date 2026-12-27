package entity

import (
	"log"
	"time"
)

// petnoway.go — a pet with no way to what it fights turns to a foe at hand (Slagbreath petitions
// 7376 and 7450: a cleric beaten to death beside three necromancers, their aggressive pets
// standing round the creature and never touching it).
//
// A pet keeps its target until that is dead or gone (petKeepsFightLocked), and an attacking pet
// with no way to it waits for one (petwalk.go). In the Odus tower all three pets had taken on a
// phantom on the floor under them, 21 down, 16 off across the ground: within petAssist, which has
// no height. They stood on the floor above looking for a way every 16 s, and no other creature
// was looked at while they did, whoever it was killing. Each pet's target is also a reason for
// its group's other pets to join (groupPetsFight), so one pet so caught caught them all, until
// each was sent at something else by hand.
//
// The rule: a pet that has stood petNoWayWindow with no way to its target looks for another as if
// it had none, by its stance, among what it sees from where it stands (a creature under the floor
// it does not see, so it does not go from one it cannot reach to the next). When there is one it
// turns to it. When there is none it waits as before: a pet sent at a creature it cannot get to
// still stands for its way. A merc's pet chooses anew every turn (mercpet.go) and needs no such
// rule.

const (
	// petNoWayWindow is how long a pet stands with no way to its target before another may take it
	petNoWayWindow = followStuckWindow
	// petNoWayStir is how far it may move meanwhile and still be standing
	petNoWayStir float32 = 1
)

// petNoWay is a pet's watch on a target it has no way to.
type petNoWay struct {
	target EntityID
	since  time.Time
	x, z   float32 // where it stood then
}

// watchNoWay keeps the watch after the pet's step toward t: started when a search for its way
// there has failed and it has none, started again when it has moved, ended when it has a way.
func (ps *petState) watchNoWay(t *NPC, now time.Time) {
	pet := ps.npc
	r := &pet.way.route
	if pet.way.goal != t.ServerID || r.fails == 0 || len(r.pts) > 0 {
		ps.noWay = petNoWay{}
		return
	}
	n := &ps.noWay
	if n.target != t.ServerID || distXZ(n.x, n.z, pet.X, pet.Z) > petNoWayStir {
		*n = petNoWay{target: t.ServerID, since: now, x: pet.X, z: pet.Z}
	}
}

// petLeavesNoWayLocked turns a pet that has had no way to t, its target, for petNoWayWindow to
// another foe, when its stance has one for it that it sees (the file's doc). Must be called with
// the lock held.
func (w *World) petLeavesNoWayLocked(ps *petState, t *NPC, now time.Time) {
	n := ps.noWay
	if n.target != t.ServerID || now.Sub(n.since) < petNoWayWindow {
		return
	}
	other := w.petPickLocked(ps, t, now)
	if other == nil {
		return
	}
	pet := ps.npc
	log.Printf("Pet: %s's %q stood %s at (%.0f, %.0f, %.0f) with no way to %q at (%.0f, %.0f, %.0f): turns to %q",
		ps.owner.Name, pet.Name, now.Sub(n.since).Round(time.Second), pet.X, pet.Y, pet.Z, t.Name, t.X, t.Y, t.Z, other.Name)
	ps.target, ps.letGo, ps.noWay = other.ServerID, true, petNoWay{}
}

// petCanTurnToLocked is whether a pet looking for a fight may take npc: any when it has no target
// (stuckOn nil); in place of stuckOn, another that it sees. Must be called with the lock held.
func (w *World) petCanTurnToLocked(pet, npc, stuckOn *NPC) bool {
	return stuckOn == nil || npc != stuckOn && w.seesCreatureFromLocked(pet.World, pet.X, pet.Y, pet.Z, npc)
}
