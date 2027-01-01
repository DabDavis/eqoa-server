package entity

import (
	"testing"
	"time"
)

// Petition 1496 (a magician, in Permafrost): "pets in general don't
// respect walls/barriers/floors/ceilings etc. They just take the quickest line
// to target". On the chase routes' own ground (chaseroute_test.go's terrace
// over a field, a cliff between them but for a ramp): a pet following its
// owner and one sent at a creature go by the ramp, never off the ledge nor up
// through the cliff; so does a mercenary; a pet 3 from its owner across the
// ground but on the floor under it goes up to it. The controls: with the
// routes off, each takes the straight line through the cliff, as before; with
// no ramp at all the pet still comes (straight, as before); and a familiar,
// never owned, follows as it did.

// walkRig is the pet rig on the ledge's ground: its owner at (ox, oy, 0), its
// pet summoned and put at (px, py, 0).
func walkRig(t *testing.T, g Ground, ox, oy, px, py float32) (*petRig, *NPC) {
	t.Helper()
	r := newPetRig(t)
	r.w.SetGround(g)
	move := func(id EntityID, x0, z0, x, z float32) { r.w.SpatialIndex.Update(id, x0, z0, x, z) }
	move(r.p.ServerID, r.p.X, r.p.Z, ox, 0)
	r.p.X, r.p.Y, r.p.Z, r.p.World = ox, oy, 0, 0
	pet, _ := r.summon(t, fireElemental(), 0)
	move(pet.ServerID, pet.X, pet.Z, px, 0)
	pet.X, pet.Y, pet.Z = px, py, 0
	r.enemy.World = 0
	move(r.enemy.ServerID, r.enemy.X, r.enemy.Z, 500, 500)
	r.enemy.X, r.enemy.Y, r.enemy.Z = 500, 0, 500
	return r, pet
}

// walk ticks the rig's pets from 10 s on, a tenth of a second at a time, until
// done says so or ticks pass, and gives back where n stood, a tick apart.
func (r *petRig) walk(n *NPC, ticks int, done func() bool) [][3]float32 {
	at := [][3]float32{{n.X, n.Y, n.Z}}
	for i := 1; i <= ticks; i++ {
		r.w.TickCount++
		now := r.at(10*time.Second + time.Duration(i)*100*time.Millisecond)
		r.w.mu.Lock()
		r.w.aiSystem(now)
		r.w.petSystem(now)
		r.w.mercSystem(now)
		r.w.familiarSystem(now)
		r.w.mu.Unlock()
		at = append(at, [3]float32{n.X, n.Y, n.Z})
		if done() {
			break
		}
	}
	return at
}

func onRamp(at [][3]float32) bool {
	for _, p := range at {
		if p[0] > 1 && p[0] < 19 && p[2] >= 16 && p[2] <= 24 && p[1] > 0.5 && p[1] < 9.5 {
			return true
		}
	}
	return false
}

func withRoutes(routes bool, f func()) {
	was := chaseRoutes
	chaseRoutes = routes
	defer func() { chaseRoutes = was }()
	f()
}

func TestAPetFollowsItsOwnerRoundALedgeByTheRamp(t *testing.T) {
	ramp := ledgeGround{rampZ0: 16, rampZ1: 24}
	for _, c := range []struct {
		what           string
		ox, oy, px, py float32
	}{{"down", 12, 0, -6, 10}, {"up", -12, 10, 8, 0}} {
		for _, routes := range []bool{true, false} {
			withRoutes(routes, func() {
				r, pet := walkRig(t, ramp, c.ox, c.oy, c.px, c.py)
				at := r.walk(pet, 600, func() bool {
					return distXZ(pet.X, pet.Z, r.p.X, r.p.Z) <= petFollowStart && absf(pet.Y-r.p.Y) <= 1 && pet.Loco == LocoStand
				})
				last := at[len(at)-1]
				arrived := distXZ(last[0], last[2], r.p.X, r.p.Z) <= petFollowStart && absf(last[1]-r.p.Y) <= 1
				i, bad := fallsOrClimbs(at)
				switch {
				case routes && !arrived:
					t.Errorf("%s: the pet never came to its owner: at %v after %d ticks", c.what, last, len(at)-1)
				case routes && bad:
					t.Errorf("%s: tick %d took the pet from %v to %v", c.what, i, at[i-1], at[i])
				case routes && !onRamp(at):
					t.Errorf("%s: the pet was never on the ramp", c.what)
				case !routes && !bad:
					t.Errorf("%s, the control: with the routes off the pet never went through the cliff", c.what)
				}
			})
		}
	}
}

func TestAPetSentAtACreatureGoesRoundByTheRamp(t *testing.T) {
	ramp := ledgeGround{rampZ0: 16, rampZ1: 24}
	for _, routes := range []bool{true, false} {
		withRoutes(routes, func() {
			r, pet := walkRig(t, ramp, -8, 10, -6, 10)
			r.w.SpatialIndex.Update(r.enemy.ServerID, r.enemy.X, r.enemy.Z, 10, 0)
			r.enemy.X, r.enemy.Y, r.enemy.Z = 10, 0, 0
			r.enemy.HP, r.enemy.MaxHP = 1_000_000, 1_000_000
			r.w.PetCommand(r.sess, petCmdAttack, crabObject, r.at(10*time.Second))
			at := r.walk(pet, 600, func() bool { return r.enemy.HP < r.enemy.MaxHP })
			i, bad := fallsOrClimbs(at)
			switch {
			case r.enemy.HP == r.enemy.MaxHP:
				t.Errorf("routes %v: the pet never hit the crab below: at %v", routes, at[len(at)-1])
			case routes && (bad || !onRamp(at)):
				t.Errorf("the pet's way to the crab: on the ramp %v, tick %d from %v to %v", onRamp(at), i, at[max(i-1, 0)], at[i])
			case !routes && !bad:
				t.Error("the control: with the routes off the pet never went off the ledge")
			}
		})
	}
}

// A pet beside its owner across the ground but on the floor under it does not
// stand there, nor fight a creature over it from there: it goes up to it. The
// control: with the routes off it stands under its owner until the stuck
// watch puts it beside him (followstuck.go, petition 4674).
func TestAPetUnderItsOwnersFloorGoesUpToIt(t *testing.T) {
	ramp := ledgeGround{rampZ0: 16, rampZ1: 24}
	for _, routes := range []bool{true, false} {
		withRoutes(routes, func() {
			r, pet := walkRig(t, ramp, -1.5, 10, 1.5, 0)
			at := r.walk(pet, 600, func() bool { return absf(pet.Y-r.p.Y) <= 1 && distXZ(pet.X, pet.Z, r.p.X, r.p.Z) <= petFollowStart })
			up := absf(pet.Y-r.p.Y) <= 1
			i, bad := fallsOrClimbs(at)
			switch {
			case routes && (!up || bad || !onRamp(at)):
				t.Errorf("the pet under its owner's floor: up %v, on the ramp %v, tick %d from %v to %v", up, onRamp(at), i, at[max(i-1, 0)], at[i])
			case !routes && (!up || time.Duration(len(at)-1)*100*time.Millisecond < followStuckWindow):
				// with no way looked for it stands under its owner; since petition
				// 4674 not for ever: after followStuckWindow it is put beside him
				t.Errorf("the control: with the routes off, up %v after %d ticks (the window %v)", up, len(at)-1, followStuckWindow)
			}
		})
	}
	// its target over it: no fight through the floor
	r, pet := walkRig(t, ramp, 3, 0, 1.5, 0)
	r.w.SpatialIndex.Update(r.enemy.ServerID, r.enemy.X, r.enemy.Z, -1.5, 0)
	r.enemy.X, r.enemy.Y, r.enemy.Z = -1.5, 10, 0
	r.enemy.HP, r.enemy.MaxHP = 1_000_000, 1_000_000
	r.w.PetCommand(r.sess, petCmdAttack, crabObject, r.at(10*time.Second))
	below := true
	at := r.walk(pet, 600, func() bool {
		if r.enemy.HP < r.enemy.MaxHP {
			below = below && absf(pet.Y-r.enemy.Y) > routeLevel
			return true
		}
		return false
	})
	if r.enemy.HP == r.enemy.MaxHP || below {
		t.Errorf("the pet under its target: hit it %v, from the floor below %v (at %v)", r.enemy.HP < r.enemy.MaxHP, below, at[len(at)-1])
	}
}

// With no way round (the terrace with no ramp) the pet still comes to its
// owner, straight, as it always did; and it looks for a way again only after
// the chase's wait.
func TestAPetWithNoWayRoundGoesStraight(t *testing.T) {
	r, pet := walkRig(t, ledgeGround{rampZ0: 1e6, rampZ1: 1e6 + 1}, 12, 0, -6, 10)
	at := r.walk(pet, 300, func() bool { return distXZ(pet.X, pet.Z, r.p.X, r.p.Z) <= petFollowStart && pet.Loco == LocoStand })
	last := at[len(at)-1]
	if distXZ(last[0], last[2], r.p.X, r.p.Z) > petFollowStart || absf(last[1]-r.p.Y) > 1 {
		t.Fatalf("with no way round the pet never came to its owner: at %v after %d ticks", last, len(at)-1)
	}
	if pet.way.route.failedUntil.IsZero() {
		t.Error("no search was made")
	}
	// the control: on flat ground it never searches
	f, fp := walkRig(t, ledgeGround{rampZ0: 1e6, rampZ1: 1e6 + 1}, 60, 0, 30, 0)
	f.walk(fp, 100, func() bool { return distXZ(fp.X, fp.Z, f.p.X, f.p.Z) <= petFollowStart })
	if !fp.way.route.failedUntil.IsZero() || len(fp.way.route.pts) != 0 || distXZ(fp.X, fp.Z, f.p.X, f.p.Z) > petFollowStart {
		t.Errorf("the control on flat ground: searched %v, %.1f from its owner", !fp.way.route.failedUntil.IsZero(), distXZ(fp.X, fp.Z, f.p.X, f.p.Z))
	}
}

// A mercenary follows its owner round the ledge as a pet does; a familiar,
// never owned, takes the straight line as before.
func TestAMercFollowsRoundALedgeAndAFamiliarAsBefore(t *testing.T) {
	r := newMercRig(t)
	r.w.SetGround(ledgeGround{rampZ0: 16, rampZ1: 24})
	r.w.SpatialIndex.Update(r.p.ServerID, r.p.X, r.p.Z, 12, 0)
	r.p.X, r.p.Y, r.p.Z = 12, 0, 0
	ms := r.hire(r.kit(0, 0, 0), MercPassive)
	fs := r.callFamiliar(0)
	place := func(n *NPC) {
		r.w.SpatialIndex.Update(n.ServerID, n.X, n.Z, -6, 0)
		n.X, n.Y, n.Z = -6, 10, 0
	}
	place(ms.npc)
	place(fs.npc)
	merc, fam := [][3]float32{{-6, 10, 0}}, [][3]float32{{-6, 10, 0}}
	for i := 1; i <= 600; i++ {
		r.w.TickCount++
		r.tick(10*time.Second + time.Duration(i)*100*time.Millisecond)
		merc = append(merc, [3]float32{ms.npc.X, ms.npc.Y, ms.npc.Z})
		fam = append(fam, [3]float32{fs.npc.X, fs.npc.Y, fs.npc.Z})
	}
	if d := distXZ(ms.npc.X, ms.npc.Z, r.p.X, r.p.Z); d > mercStrollFar+followArrive || // at ease it strolls round its owner (mercidle.go)
		absf(ms.npc.Y-r.p.Y) > 1 {
		t.Fatalf("the merc never came to its owner: %.1f off at height %.1f", d, ms.npc.Y)
	}
	if i, bad := fallsOrClimbs(merc); bad || !onRamp(merc) {
		t.Errorf("the merc's way: on the ramp %v, tick %d from %v to %v", onRamp(merc), i, merc[max(i-1, 0)], merc[i])
	}
	if _, bad := fallsOrClimbs(fam); !bad || onRamp(fam) {
		t.Errorf("the familiar, never owned: fell off the ledge %v, on the ramp %v; want its straight line as before", bad, onRamp(fam))
	}
}

type petWallGround struct{ ledgeGround }

// A flat floor divided into two rooms by a solid wall at x=0.
func (petWallGround) Floor(uint8, float32, float32, float32) (float32, bool) { return 0, true }
func (petWallGround) Wall(_ uint8, x0, _, _, x1, _, _ float32) bool {
	return (x0 < 0) != (x1 < 0)
}

func (g petWallGround) Sees(world uint8, x0, y0, z0, x1, y1, z1 float32) bool {
	return !g.Wall(world, x0, y0, z0, x1, y1, z1)
}

func TestPetAttackWaitsForAReachableTarget(t *testing.T) {
	cliff := ledgeGround{rampZ0: 1e6, rampZ1: 1e6 + 1}
	for _, c := range []struct {
		name               string
		ground             Ground
		petX, petY, enemyX float32
	}{
		{"cliff", cliff, -6, 10, 10},
		{"floor in melee range", cliff, -1, 10, 1},
		{"wall", petWallGround{}, -6, 0, 10},
		{"wall in melee range", petWallGround{}, -1, 0, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			withRoutes(true, func() {
				r, pet := walkRig(t, c.ground, c.petX, c.petY, c.petX, c.petY)
				moveEnemy := func(x, y float32) {
					r.w.SpatialIndex.Update(r.enemy.ServerID, r.enemy.X, r.enemy.Z, x, 0)
					r.enemy.X, r.enemy.Y, r.enemy.Z = x, y, 0
				}
				moveEnemy(c.enemyX, 0)
				r.enemy.HP, r.enemy.MaxHP = 1_000_000, 1_000_000
				r.w.PetCommand(r.sess, petCmdAttack, crabObject, r.at(10*time.Second))
				r.w.aggro.holds = map[string]bool{"desert crab": true} // no pet is put at one that holds its post (petpull.go)
				hit := func() bool { return r.enemy.HP < r.enemy.MaxHP }
				for _, p := range r.walk(pet, 150, hit) {
					if p[0] >= 0 || p[1] != c.petY {
						t.Fatalf("pet crossed the barrier at %v", p)
					}
				}
				if hit() || pet.way.route.failedUntil.IsZero() {
					t.Fatalf("unreachable enemy: hit=%v, last route deadline=%v", hit(), pet.way.route.failedUntil)
				}
				// The same enemy comes into the pet's room during the retry delay.
				moveEnemy(pet.X-8, pet.Y)
				for i := 1; i <= 50 && !hit(); i++ {
					r.w.TickCount++
					r.w.petSystem(r.at(25*time.Second + time.Duration(i)*100*time.Millisecond))
				}
				if !hit() {
					t.Error("pet never reached the enemy on its own side")
				}
			})
		})
	}
}

// petBoxGround is a flat floor with a solid box round |x|, |z| < 1.5: every leg
// that crosses its side is refused, from in or out.
type petBoxGround struct{ ledgeGround }

func (petBoxGround) Floor(uint8, float32, float32, float32) (float32, bool) { return 0, true }
func (petBoxGround) Wall(_ uint8, x0, _, z0, x1, _, z1 float32) bool {
	in := func(x, z float32) bool { return absf(x) < 1.5 && absf(z) < 1.5 }
	return in(x0, z0) != in(x1, z1)
}

func (g petBoxGround) Sees(world uint8, x0, y0, z0, x1, y1, z1 float32) bool {
	return !g.Wall(world, x0, y0, z0, x1, y1, z1)
}

// Live petition 6083: a pet its straight step had walked into a wall, shut in
// where it stood (no leg out of its place), never came out to fight while its
// owner was beaten; the wait for a way is for an enemy past a wall, not for a
// pet inside one.
func TestAnAttackingPetShutInAWallStepsOut(t *testing.T) {
	withRoutes(true, func() {
		r, pet := walkRig(t, petBoxGround{}, 12, 0, 0, 0)
		r.w.SpatialIndex.Update(r.enemy.ServerID, r.enemy.X, r.enemy.Z, 12, 0)
		r.enemy.X, r.enemy.Y, r.enemy.Z = 12, 0, 0
		r.enemy.HP, r.enemy.MaxHP = 1_000_000, 1_000_000
		r.w.PetCommand(r.sess, petCmdAttack, crabObject, r.at(10*time.Second))
		hit := func() bool { return r.enemy.HP < r.enemy.MaxHP }
		r.walk(pet, 150, hit)
		if !hit() {
			t.Fatalf("pet shut in the box at (%.1f, %.1f) never reached its enemy (shut %v)", pet.X, pet.Z, pet.way.route.shut)
		}
	})
}

// petTentGround is a flat floor with a tent on it: its back a wall at x=0, its
// sides at z=5 and z=-5 to its open front at x=8.
type petTentGround struct{ ledgeGround }

func (petTentGround) Floor(uint8, float32, float32, float32) (float32, bool) { return 0, true }
func (petTentGround) Wall(_ uint8, x0, _, z0, x1, _, z1 float32) bool {
	// where the line crosses a side's plane, on the side
	cross := func(a0, a1, b0, b1, at, from, to float32) bool {
		if (a0 < at) == (a1 < at) {
			return false
		}
		b := b0 + (b1-b0)*(at-a0)/(a1-a0)
		return b >= from && b <= to
	}
	return cross(x0, x1, z0, z1, 0, -5, 5) || cross(z0, z1, x0, x1, 5, 0, 8) || cross(z0, z1, x0, x1, -5, 0, 8)
}

func (g petTentGround) Sees(world uint8, x0, y0, z0, x1, y1, z1 float32) bool {
	return !g.Wall(world, x0, y0, z0, x1, y1, z1)
}

// Live petition 7591: a pet sent from behind a tent at a creature inside it ran
// to the cloth at its back, within its reach of the creature through it, and
// stood there. It goes round by the open front, through nothing, from afar and
// from the very cloth, and fights it there.
func TestAPetSentIntoATentGoesRoundToItsFront(t *testing.T) {
	for _, from := range []float32{-12, -1.5} {
		withRoutes(true, func() {
			g := petTentGround{}
			r, pet := walkRig(t, g, -12, 0, from, 0)
			r.w.SpatialIndex.Update(r.enemy.ServerID, r.enemy.X, r.enemy.Z, 1.5, 0)
			r.enemy.X, r.enemy.Y, r.enemy.Z = 1.5, 0, 0
			r.enemy.HP, r.enemy.MaxHP = 1_000_000, 1_000_000
			r.w.PetCommand(r.sess, petCmdAttack, crabObject, r.at(10*time.Second))
			hit := func() bool { return r.enemy.HP < r.enemy.MaxHP }
			at := r.walk(pet, 150, hit)
			for i := 1; i < len(at); i++ {
				if g.Wall(0, at[i-1][0], 0, at[i-1][2], at[i][0], 0, at[i][2]) {
					t.Fatalf("from %v: through the tent's cloth at tick %d, %v to %v", from, i, at[i-1], at[i])
				}
			}
			if !hit() {
				t.Fatalf("from %v: the pet never fought its creature: it stands at (%.1f, %.1f), %d searches failed", from, pet.X, pet.Z, pet.way.route.fails)
			}
		})
	}
}

// Petition 8834: a pet following its owner from behind a wall, within its own
// body's reach of them (4.5 for a man-size one, 7.5 for a wide one), was taken
// to have arrived there: an empty route, counted as no way, and its step went
// straight through the wall. It goes round by the open front.
func TestAFollowingPetWithinReachBehindAWallGoesRound(t *testing.T) {
	const wide = 0x6E5E0E2A
	SetModelRadii(map[uint32]float32{wide: 3.256})
	t.Cleanup(func() { SetModelRadii(nil) })
	for _, c := range []struct {
		name        string
		ownerX, atX float32 // the owner inside the tent, the pet behind its back
		model       int64   // 0: the summoned body's own
	}{
		{"man-size, from afar", 1.5, -8, 0},
		{"wide, within its reach", 3, -3, wide},
	} {
		t.Run(c.name, func(t *testing.T) {
			withRoutes(true, func() {
				g := petTentGround{}
				r, pet := walkRig(t, g, c.ownerX, 0, c.atX, 0)
				if c.model != 0 {
					pet.ModelID, pet.Size = c.model, 1.3
					if npcReach(pet) < c.ownerX-c.atX {
						t.Fatalf("reach %v: not a wide body", npcReach(pet))
					}
				}
				in := func() bool { return pet.X > 0 && absf(pet.Z) < 5 && !pet.moving() }
				at := r.walk(pet, 150, in)
				for i := 1; i < len(at); i++ {
					if g.Wall(0, at[i-1][0], 0, at[i-1][2], at[i][0], 0, at[i][2]) {
						t.Fatalf("through the tent's cloth at tick %d, %v to %v", i, at[i-1], at[i])
					}
				}
				if !in() {
					t.Fatalf("the pet never came in to its owner: it stands at (%.1f, %.1f)", pet.X, pet.Z)
				}
			})
		})
	}
}

// petFencedBoxGround is petBoxGround with a fence at x=5 from z=-12 to 12: the
// box's side no leg crosses, the fence passed round its ends.
type petFencedBoxGround struct{ petBoxGround }

func (g petFencedBoxGround) Wall(world uint8, x0, y0, z0, x1, y1, z1 float32) bool {
	if (x0 < 5) != (x1 < 5) {
		if z := z0 + (z1-z0)*(5-x0)/(x1-x0); z >= -12 && z <= 12 {
			return true
		}
	}
	return g.petBoxGround.Wall(world, x0, y0, z0, x1, y1, z1)
}

// With no clear leg to its owner from anywhere (here one in a box), a follower
// far off still goes round to within its reach of them, never straight through
// what is between (petition 8834's rule, not lost by the clear leg asked).
func TestAFollowingPetGoesRoundToNearAnOwnerNoLegReaches(t *testing.T) {
	withRoutes(true, func() {
		g := petFencedBoxGround{}
		r, pet := walkRig(t, g, 0, 0, 10, 0)
		at := r.walk(pet, 150, func() bool { return false })
		for i := 1; i < len(at); i++ {
			if g.Wall(0, at[i-1][0], 0, at[i-1][2], at[i][0], 0, at[i][2]) {
				t.Fatalf("through the fence or the box at tick %d, %v to %v", i, at[i-1], at[i])
			}
		}
		if d := distXZ(pet.X, pet.Z, 0, 0); d > petReach || pet.moving() {
			t.Fatalf("the pet stands %.1f off its owner at (%.1f, %.1f), moving %v", d, pet.X, pet.Z, pet.moving())
		}
	})
}
