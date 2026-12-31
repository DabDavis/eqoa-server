package entity

import (
	"os"
	"testing"
	"time"

	"github.com/eqoa/server/internal/ground"
)

// Slagbreath petitions 7376 and 7450 (petroute.go).

type floorsRig struct {
	*petRig
	ps, matePS   *petState
	below, other *NPC
	ticks        int
	through      int
	longest      int // the most points one tick's searches tried
}

// newFloorsRig is a pet's owner and a group mate with a pet of its own at (ox, oy, oz) in world,
// both pets aggressive, a creature at (bx, by, bz) on another floor and one beside them.
func newFloorsRig(t *testing.T, g Ground, world uint8, ox, oy, oz, bx, by, bz float32) *floorsRig {
	t.Helper()
	r := newPetRig(t)
	r.w.SetGround(g)
	put := func(id EntityID, fx, fz, x, z float32) { r.w.SpatialIndex.Update(id, fx, fz, x, z) }
	put(r.p.ServerID, r.p.X, r.p.Z, ox, oz)
	r.p.X, r.p.Y, r.p.Z, r.p.World, r.p.HP, r.p.MaxHP = ox, oy, oz, world, 1_000_000, 1_000_000
	pet, _ := r.summon(t, fireElemental(), 0)
	put(pet.ServerID, pet.X, pet.Z, ox, oz)
	pet.X, pet.Y, pet.Z, pet.HP, pet.MaxHP = ox, oy, oz, 1_000_000, 1_000_000
	mate := &Player{ServerID: 2001, Name: "Mate", Level: 45, HP: 1_000_000, MaxHP: 1_000_000, Speed: 8.83, X: ox, Y: oy, Z: oz, World: world}
	r.w.Players[mate.ServerID] = mate
	r.w.SpatialIndex.Insert(mate.ServerID, ox, oz)
	r.w.groups = map[uint32]*Group{9: {ID: 9, Members: []EntityID{r.p.ServerID, mate.ServerID}}}
	r.p.GroupID, mate.GroupID = 9, 9
	npc := func(id EntityID, name string, x, y, z float32) *NPC {
		n := &NPC{ServerID: id, Name: name, Level: 40, HP: 1_000_000, MaxHP: 1_000_000, Size: 1, X: x, Y: y, Z: z,
			SpawnX: x, SpawnY: y, SpawnZ: z, World: world}
		r.w.NPCs[id] = n
		r.w.SpatialIndex.Insert(id, x, z)
		return n
	}
	f := &floorsRig{petRig: r, ps: r.w.pets[r.p.ServerID]}
	matePet := npc(4001, "Mate's pet", ox, oy, oz)
	matePet.Owner = mate.ServerID
	f.ps.stance, f.ps.last = petAggressive, r.at(10*time.Second)
	f.matePS = &petState{owner: mate, npc: matePet, stance: petAggressive, last: r.at(10 * time.Second)}
	r.w.pets[mate.ServerID] = f.matePS
	f.below = npc(4002, "phantom", bx, by, bz)
	f.other = npc(4003, "spirit", ox-3, oy, oz)
	return f
}

// run ticks the pets for d or until done, counting each step of a pet that crosses a wall or
// changes floor at once, and gives back how long it took.
func (f *floorsRig) run(d time.Duration, done func() bool) time.Duration {
	at := time.Duration(0)
	for ; at < d && !done(); at += 100 * time.Millisecond {
		f.ticks++
		f.w.TickCount++
		pets := []*NPC{f.ps.npc, f.matePS.npc}
		var was [2][3]float32
		for i, p := range pets {
			was[i] = [3]float32{p.X, p.Y, p.Z}
		}
		f.w.mu.Lock()
		f.w.petSystem(f.at(10*time.Second + time.Duration(f.ticks)*100*time.Millisecond))
		f.w.mu.Unlock()
		if f.w.routeTick == f.w.TickCount {
			f.longest = max(f.longest, f.w.routeSpent)
		}
		wall := f.w.ground.(interface {
			Wall(uint8, float32, float32, float32, float32, float32, float32) bool
		})
		for i, p := range pets {
			x, y, z := was[i][0], was[i][1], was[i][2]
			if dy := p.Y - y; dy < -legDrop-0.5 || dy > routeClimb+0.5 ||
				wall.Wall(p.World, x, y+legKnee, z, p.X, p.Y+legKnee, p.Z) && wall.Wall(p.World, x, y+3, z, p.X, p.Y+3, p.Z) {
				f.through++
			}
		}
	}
	return at
}

// farRamp is the ledge with its only way down 80 along it: more points than a following pet's search
// tries. The spatial index holds no place under 0, so all of it stands at farEdge.
type farRamp struct{ ledgeGround }

const farEdge float32 = 1000

func (g farRamp) Floor(w uint8, x, y, z float32) (float32, bool) {
	return g.ledgeGround.Floor(w, x-farEdge, y, z-farEdge)
}
func (g farRamp) Wall(w uint8, x0, y0, z0, x1, y1, z1 float32) bool {
	return g.ledgeGround.Wall(w, x0-farEdge, y0, z0-farEdge, x1-farEdge, y1, z1-farEdge)
}
func (g farRamp) Sees(_ uint8, x0, _, _, x1, _, _ float32) bool {
	return (x0 < farEdge) == (x1 < farEdge)
}

func rampRig(t *testing.T, z0, z1 float32) *floorsRig {
	return newFloorsRig(t, farRamp{ledgeGround{rampZ0: z0, rampZ1: z1}}, 0, farEdge-6, 10, farEdge, farEdge+10, 0, farEdge)
}

// The first to fight the group is the pets' fight, on the floor below too: they go by the far ramp.
func TestAnAttackingPetFindsAFarWayDown(t *testing.T) {
	withRoutes(true, func() {
		f := rampRig(t, 76, 84)
		n := &NPC{ServerID: 5, Name: "x", Size: 1, Owner: 1, X: farEdge - 6, Y: 10, Z: farEdge}
		if _, _, ok := f.w.planRouteLocked(n, f.below.X, 0, f.below.Z, petRouteNodes); ok {
			t.Fatal("a following pet's search finds this way: the test shows nothing")
		}
		f.below.CurrentEnemy = f.p.ServerID
		took := f.run(60*time.Second, func() bool { return f.below.HP < f.below.MaxHP })
		if f.below.HP == f.below.MaxHP {
			t.Fatalf("never reached (fails %d)", f.ps.npc.way.route.fails)
		}
		if f.through != 0 {
			t.Errorf("%d steps through a wall or a floor", f.through)
		}
		if f.longest > routeTickNodes {
			t.Errorf("%d points in one tick, want %d at most", f.longest, routeTickNodes)
		}
		t.Logf("reached after %v, %d points the longest tick", took, f.longest)
	})
}

// With no way at all the search ends at petDeepNodes at most and the pets stay on their floor.
func TestAnAttackingPetWithNoWayStaysOnItsFloor(t *testing.T) {
	withRoutes(true, func() {
		f := rampRig(t, 1e6, 1e6+1)
		f.below.CurrentEnemy = f.p.ServerID
		f.run(30*time.Second, func() bool { return false })
		if f.ps.npc.Y != 10 || f.matePS.npc.Y != 10 || f.through != 0 || f.below.HP != f.below.MaxHP {
			t.Errorf("pets at %.1f and %.1f, %d steps through", f.ps.npc.Y, f.matePS.npc.Y, f.through)
		}
		if f.ps.npc.way.route.fails == 0 {
			t.Error("the search never ended")
		}
	})
}

// Both pets on a creature below whose fight is over, each the other's reason to stay: they turn back,
// and take what fights the group at once.
func TestPetsTurnBackFromAFightThatIsOver(t *testing.T) {
	withRoutes(true, func() {
		f := rampRig(t, 1e6, 1e6+1)
		f.ps.target, f.matePS.target = f.below.ServerID, f.below.ServerID
		f.run(3*time.Second, func() bool { return false })
		if f.ps.target != 0 || f.matePS.target != 0 {
			t.Fatalf("the pets are at %d and %d still", f.ps.target, f.matePS.target)
		}
		f.other.CurrentEnemy = f.p.ServerID
		if took := f.run(5*time.Second, func() bool { return f.other.HP < f.other.MaxHP }); took > 2*time.Second {
			t.Errorf("the creature on the group was first hit after %v", took)
		}
	})
}

// One its owner sent at a creature that fights nobody goes, and its group's pets with it.
func TestASentPetGoesToACreatureAtRest(t *testing.T) {
	withRoutes(true, func() {
		f := rampRig(t, 76, 84)
		f.ps.target, f.ps.sent = f.below.ServerID, f.below.ServerID
		f.run(2*time.Second, func() bool { return false })
		if f.ps.target != f.below.ServerID || f.matePS.target != f.below.ServerID {
			t.Fatalf("the pets are at %d and %d, want the one sent at", f.ps.target, f.matePS.target)
		}
		f.run(60*time.Second, func() bool { return f.below.HP < f.below.MaxHP })
		if f.below.HP == f.below.MaxHP || f.through != 0 {
			t.Errorf("hit %v, %d steps through", f.below.HP < f.below.MaxHP, f.through)
		}
	})
}

// An order to attack dies with its creature: the same one come back is not what the pet was sent at.
func TestAnOrderToAttackEndsWhenTheCreatureDies(t *testing.T) {
	withRoutes(true, func() {
		f := rampRig(t, 76, 84)
		f.ps.target, f.ps.sent = f.below.ServerID, f.below.ServerID
		f.matePS.sent = f.other.ServerID
		f.w.mu.Lock()
		f.w.killNPC(f.below)
		f.w.mu.Unlock()
		if f.ps.sent != 0 || f.matePS.sent != f.other.ServerID {
			t.Errorf("sent %d and %d, want 0 and %d", f.ps.sent, f.matePS.sent, f.other.ServerID)
		}
	})
}

// A pet walking straight is not one with no way: a search that failed, or is not done, is forgotten.
func TestAStraightStepForgetsAnEarlierFailedSearch(t *testing.T) {
	withRoutes(true, func() {
		f := rampRig(t, 76, 84)
		pet := f.ps.npc
		pet.way = petWay{goal: f.other.ServerID}
		pet.way.route.fails, pet.way.route.search = 2, &routeSearch{}
		from := pet.X
		x, y, z := pet.X-20, pet.Y, pet.Z
		f.w.mu.Lock()
		f.w.movePetLocked(pet, f.other.ServerID, x, z, x, y, z, 8, 0.1, f.at(time.Second), true)
		f.w.mu.Unlock()
		if pet.X == from {
			t.Fatal("it did not step: the test shows nothing")
		}
		if pet.way.route.fails != 0 || pet.way.route.search != nil {
			t.Errorf("still without a way: fails %d, search %v", pet.way.route.fails, pet.way.route.search != nil)
		}
	})
}

// The Odus tower on the real ground: the ticket's own places, down by the stairs and up again, no
// step of either pet through a wall or a floor. Skipped without EQOA_GROUND_DIR.
func TestRealPetsTakeTheOdusTowersStairs(t *testing.T) {
	dir := os.Getenv("EQOA_GROUND_DIR")
	if dir == "" {
		t.Skip("EQOA_GROUND_DIR names a baked ground")
	}
	g, err := ground.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	for _, c := range []struct {
		name             string
		x, y, z, a, b, c float32
	}{
		{"down", 7075.5, 88.875, 3350, 7092.15, 67.62, 3339.1},
		{"up", 7092.15, 67.62, 3339.1, 7075.5, 88.875, 3350},
	} {
		t.Run(c.name, func(t *testing.T) {
			withRoutes(true, func() {
				f := newFloorsRig(t, g, 2, c.x, c.y, c.z, c.a, c.b, c.c)
				f.below.CurrentEnemy = f.p.ServerID
				began := time.Now()
				took := f.run(120*time.Second, func() bool { return f.below.HP < f.below.MaxHP })
				t.Logf("reached %v after %v of the game, %d steps through, %d points the longest tick, %v to run",
					f.below.HP < f.below.MaxHP, took, f.through, f.longest, time.Since(began))
				if f.below.HP == f.below.MaxHP {
					t.Error("the pets never reached it")
				}
				if f.through != 0 {
					t.Errorf("%d steps through a wall or a floor", f.through)
				}
			})
		})
	}
}
