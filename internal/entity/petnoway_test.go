package entity

import (
	"testing"
	"time"
)

// Slagbreath petitions 7376 and 7450: aggressive pets that had taken on a phantom on the floor
// under them stood by while a creature beside them beat the group's cleric to death
// (petnoway.go).

// noWayGround is the ledge with no ramp: who stands on the terrace and who stands under it do not
// see each other. Its edge is at x noWayEdge: the spatial index holds no place under 0.
type noWayGround struct{ ledgeGround }

const noWayEdge float32 = 1000

func (g noWayGround) Floor(world uint8, x, y, z float32) (float32, bool) {
	return g.ledgeGround.Floor(world, x-noWayEdge, y, z)
}
func (g noWayGround) Wall(world uint8, x0, y0, z0, x1, y1, z1 float32) bool {
	return g.ledgeGround.Wall(world, x0-noWayEdge, y0, z0, x1-noWayEdge, y1, z1)
}
func (noWayGround) Sees(_ uint8, x0, _, _, x1, _, _ float32) bool {
	return (x0 < noWayEdge) == (x1 < noWayEdge)
}

type noWayRig struct {
	*petRig
	pet, matePet    *NPC
	ps, matePS      *petState
	phantom, spirit *NPC
	ticks           int
}

// newNoWayRig is a pet's owner and a group mate with a pet of its own on the terrace, both pets
// aggressive and at a phantom under it; the spirit stands on the terrace, fighting nobody.
func newNoWayRig(t *testing.T) *noWayRig {
	r, pet := walkRig(t, noWayGround{ledgeGround{rampZ0: 1e6, rampZ1: 1e6 + 1}}, noWayEdge-6, 10, noWayEdge-8, 10)
	r.p.HP, r.p.MaxHP = 1_000_000, 1_000_000
	tr := &noWayRig{petRig: r, pet: pet, ps: r.w.pets[r.p.ServerID]}
	mate := &Player{ServerID: 2001, Name: "Mate", Level: 45, HP: 1_000_000, MaxHP: 1_000_000, Speed: 8.83, X: noWayEdge - 6, Y: 10}
	r.w.Players[mate.ServerID] = mate
	r.w.SpatialIndex.Insert(mate.ServerID, mate.X, mate.Z)
	r.w.groups = map[uint32]*Group{9: {ID: 9, Members: []EntityID{r.p.ServerID, mate.ServerID}}}
	r.p.GroupID, mate.GroupID = 9, 9
	npc := func(id EntityID, name string, x, y, z float32) *NPC {
		n := &NPC{ServerID: id, Name: name, Level: 40, HP: 1_000_000, MaxHP: 1_000_000, Size: 1, X: x, Y: y, Z: z}
		r.w.NPCs[id] = n
		r.w.SpatialIndex.Insert(id, x, z)
		return n
	}
	tr.matePet = npc(4001, "Mate's pet", noWayEdge-9, 10, 2)
	tr.matePet.Owner = mate.ServerID
	tr.matePS = &petState{owner: mate, npc: tr.matePet, stance: petAggressive, last: r.at(10 * time.Second)}
	r.w.pets[mate.ServerID] = tr.matePS
	tr.ps.stance = petAggressive
	tr.phantom = npc(4002, "phantom", noWayEdge+10, 0, 0)
	tr.spirit = npc(4003, "spirit", noWayEdge-14, 10, 0)
	tr.ps.target, tr.matePS.target = tr.phantom.ServerID, tr.phantom.ServerID
	return tr
}

// run ticks the pets alone for d, enemy (0 none) whom the spirit fights all the while, and gives
// back how long the first hit on it took, or d.
func (r *noWayRig) run(d time.Duration, enemy EntityID) time.Duration {
	first := d
	for at := time.Duration(0); at < d; at += 100 * time.Millisecond {
		r.ticks++
		r.w.TickCount++
		r.spirit.CurrentEnemy = enemy
		r.w.mu.Lock()
		r.w.petSystem(r.at(10*time.Second + time.Duration(r.ticks)*100*time.Millisecond))
		r.w.mu.Unlock()
		if first == d && r.spirit.HP < r.spirit.MaxHP {
			first = at
		}
	}
	return first
}

// Both pets caught on the phantom, each a reason for the other to stay on it, turn to the creature
// that fights the group: at once when they had long stood there.
func TestPetsWithNoWayTurnToTheFoeAtHand(t *testing.T) {
	withRoutes(true, func() {
		r := newNoWayRig(t)
		r.run(20*time.Second, 0)
		if r.ps.target != r.phantom.ServerID || r.matePS.target != r.phantom.ServerID {
			t.Fatalf("with no other foe the pets are at %d and %d, want waiting for the phantom", r.ps.target, r.matePS.target)
		}
		if took := r.run(5*time.Second, r.p.ServerID); took > 3*time.Second {
			t.Errorf("the spirit was first hit after %v", took)
		}
		if r.ps.target != r.spirit.ServerID || r.matePS.target != r.spirit.ServerID {
			t.Errorf("the pets are at %d and %d, want the spirit", r.ps.target, r.matePS.target)
		}
		if r.phantom.HP != r.phantom.MaxHP || r.pet.Y != 10 || r.matePet.Y != 10 {
			t.Error("a pet went through the floor")
		}
	})
}

// A pet not yet petNoWayWindow without a way keeps its target, then turns.
func TestAPetWithNoWayWaitsItsWindowFirst(t *testing.T) {
	withRoutes(true, func() {
		r := newNoWayRig(t)
		if took := r.run(12*time.Second, r.p.ServerID); took < petNoWayWindow || took > petNoWayWindow+4*time.Second {
			t.Errorf("the spirit was first hit after %v, the window %v", took, petNoWayWindow)
		}
	})
}

// A second creature under the floor that fights the group is no foe to turn to; nor is any for a
// passive pet, or a neutral one that nothing fights.
func TestAPetWithNoWayTurnsToNothingItShouldNot(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(r *noWayRig)
	}{
		{"another under the floor", func(r *noWayRig) {
			r.w.SpatialIndex.Update(r.spirit.ServerID, r.spirit.X, r.spirit.Z, noWayEdge+8, 0)
			r.spirit.X, r.spirit.Y = noWayEdge+8, 0
		}},
		{"passive", func(r *noWayRig) { r.ps.stance, r.matePS.stance = petPassive, petPassive }},
		{"neutral", func(r *noWayRig) { r.ps.stance, r.matePS.stance = petNeutral, petNeutral }},
	} {
		t.Run(c.name, func(t *testing.T) {
			withRoutes(true, func() {
				r := newNoWayRig(t)
				c.set(r)
				r.run(15*time.Second, r.p.ServerID)
				if r.ps.target != r.phantom.ServerID || r.spirit.HP != r.spirit.MaxHP {
					t.Errorf("the pet is at %d (spirit hit: %v), want waiting for the phantom", r.ps.target, r.spirit.HP != r.spirit.MaxHP)
				}
			})
		})
	}
}

// A pet with a way to its target keeps it, whatever fights the group.
func TestAPetInAFightKeepsIt(t *testing.T) {
	withRoutes(true, func() {
		r := newNoWayRig(t)
		r.w.SpatialIndex.Update(r.phantom.ServerID, r.phantom.X, r.phantom.Z, noWayEdge-12, 6)
		r.phantom.X, r.phantom.Y, r.phantom.Z = noWayEdge-12, 10, 6
		r.run(15*time.Second, r.p.ServerID)
		if r.ps.target != r.phantom.ServerID || r.phantom.HP == r.phantom.MaxHP {
			t.Errorf("the pet is at %d, want at the phantom it fights", r.ps.target)
		}
	})
}
