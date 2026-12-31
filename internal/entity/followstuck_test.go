package entity

import (
	"testing"
	"time"
)

// A pet stuck on its way to its owner is put beside it (followstuck.go;
// petition 2592: a merc's charmed centipede "is getting stuck on rock" on a
// bridge in Lavastorm).

// holdTicks ticks the rig's pets from a to b every 100 ms, putting n back
// where it stood after each (a rock it cannot get round), and reports the
// time it was first seen moved off that place by the server's own put (more
// than 2 from where it was held), 0 for never.
func holdTicks(r *petRig, n *NPC, a, b time.Duration) time.Duration {
	x, z := n.X, n.Z
	for at := a; at <= b; at += 100 * time.Millisecond {
		r.tick(at)
		if distXZ(n.X, n.Z, x, z) > 2 {
			return at
		}
		n.X, n.Z = x, z
		n.stopMoving()
	}
	return 0
}

// A summoned pet that cannot move while its owner stands 30 off is put
// beside its owner once followStuckWindow has gone by, not before.
func TestAStuckPetIsPutBesideItsOwner(t *testing.T) {
	for _, charmed := range []bool{false, true} {
		name := "summoned"
		if charmed {
			name = "charmed"
		}
		t.Run(name, func(t *testing.T) { stuckPetCase(t, charmed) })
	}
}

func stuckPetCase(t *testing.T, charmed bool) {
	r := newPetRig(t)
	pet, _ := r.summon(t, fireElemental(), 0)
	if charmed {
		pet.Charm = &charmHold{world: pet.World} // as a charm's: not carried by the lost rule, it walks below petLost
	}
	r.tick(9500 * time.Millisecond)
	r.w.UpdatePosition(r.p.ServerID, r.p.X+30, r.p.Y, r.p.Z, r.p.Facing)
	start := 9600 * time.Millisecond
	at := holdTicks(r, pet, start, start+10*time.Second)
	if at == 0 {
		t.Fatal("the stuck pet was never put beside its owner")
	}
	if at-start < followStuckWindow {
		t.Errorf("put beside its owner %v after it stuck, before the window of %v", at-start, followStuckWindow)
	}
	if at-start > followStuckWindow+time.Second {
		t.Errorf("put beside its owner only %v after it stuck", at-start)
	}
	if d := distXZ(pet.X, pet.Z, r.p.X, r.p.Z); d > followRadius+0.01 || pet.World != r.p.World {
		t.Errorf("the pet ends %.2f off its owner, world %d", d, pet.World)
	}
}

// A pet following an owner who runs on and on (the gap open the whole way
// while it catches up) is never put anywhere: it walks every step.
func TestAPetMakingProgressIsLeftToWalk(t *testing.T) {
	r := newPetRig(t)
	pet, _ := r.summon(t, fireElemental(), 0)
	r.tick(9500 * time.Millisecond)
	px, pz := pet.X, pet.Z
	jumped := 0
	x0 := r.p.X
	// at the owner's run, 0.88 a 100 ms tick, 80 east, then back west
	at := 9600 * time.Millisecond
	for i := 0; i < 200; i++ {
		step := float32(0.88)
		if i >= 100 {
			step = -0.88
		}
		r.w.UpdatePosition(r.p.ServerID, r.p.X+step, r.p.Y, r.p.Z, r.p.Facing)
		r.tick(at)
		at += 100 * time.Millisecond
		if distXZ(pet.X, pet.Z, px, pz) > 2 {
			jumped++
		}
		px, pz = pet.X, pet.Z
	}
	if jumped != 0 {
		t.Errorf("the pet was put somewhere %d times while it followed", jumped)
	}
	if r.p.X-x0 > 1 || distXZ(pet.X, pet.Z, r.p.X, r.p.Z) > 20 {
		t.Errorf("the owner ends %.1f from his start, the pet %.1f off him", r.p.X-x0, distXZ(pet.X, pet.Z, r.p.X, r.p.Z))
	}
}

// An owner faster than his pet (the gap legitimately growing for seconds
// on end) leaves it to run after him: its own advance is progress.
func TestAPetFallingBehindAFastOwnerIsLeftToRun(t *testing.T) {
	r := newPetRig(t)
	pet, _ := r.summon(t, fireElemental(), 0)
	r.tick(9500 * time.Millisecond)
	px, pz := pet.X, pet.Z
	var most float32
	at := 9600 * time.Millisecond
	for i := 0; i < 80; i++ { // 1.6 a tick, past the pet's catch-up pace
		r.w.UpdatePosition(r.p.ServerID, r.p.X+1.6, r.p.Y, r.p.Z, r.p.Facing)
		r.tick(at)
		at += 100 * time.Millisecond
		if distXZ(pet.X, pet.Z, px, pz) > 2 {
			t.Fatalf("the pet was put somewhere at %v, %.1f off its owner", at, distXZ(pet.X, pet.Z, r.p.X, r.p.Z))
		}
		px, pz = pet.X, pet.Z
		most = max(most, distXZ(pet.X, pet.Z, r.p.X, r.p.Z))
	}
	if most <= followStuckFar+followRadius {
		t.Errorf("the gap grew only to %.1f: the case is not the one meant", most)
	}
}

// A pet fighting stays at its fight, however far from its owner it is held.
func TestAFightingPetIsNotPulledToItsOwner(t *testing.T) {
	r := newPetRig(t)
	r.enemy.HP, r.enemy.MaxHP = 10_000_000, 10_000_000
	pet, _ := r.summon(t, fireElemental(), 0)
	pet.HP, pet.MaxHP = 10_000_000, 10_000_000
	r.tick(9500 * time.Millisecond)
	// the crab 30 off its owner, the pet beside it
	r.w.mu.Lock()
	r.enemy.X = r.p.X + 30
	pet.X, pet.Z = r.enemy.X-2, r.enemy.Z
	r.w.mu.Unlock()
	r.w.PetCommand(r.sess, petCmdAttack, 0x0133E8A0, r.at(9600*time.Millisecond))
	if at := holdTicks(r, pet, 9700*time.Millisecond, 20*time.Second); at != 0 {
		t.Errorf("the fighting pet was put beside its owner at %v", at)
	}
	if r.w.pets[r.p.ServerID].target != r.enemy.ServerID {
		t.Errorf("the pet's target: %d", r.w.pets[r.p.ServerID].target)
	}
}

// A merc's pet stuck far from its merc is put beside its merc (the
// petition's own case); a merc told to stay holds its place, its pet
// beside it, however far its hirer goes within petLost.
func TestAMercsStuckPetAndAMercOnStay(t *testing.T) {
	t.Run("stuck", func(t *testing.T) {
		r := newMercRig(t)
		ms := mercWithPet(t, r, MercAssist)
		pet, m := ms.pet.npc, ms.npc
		r.w.mu.Lock()
		pet.X, pet.Z = m.X+30, m.Z
		// the merc kept from its ease (mercidle.go): at ease it strolls round
		// its hirer at random times, and a stroll toward its held pet closes
		// the gap, which the watch rightly counts as progress and starts
		// again; the window measured here is the pet's alone, its merc
		// standing
		ms.mercIdleNoteBusy(r.at(time.Hour))
		r.w.mu.Unlock()
		x, z := pet.X, pet.Z
		var put time.Duration
		for at := 10100 * time.Millisecond; at <= 20*time.Second; at += 100 * time.Millisecond {
			r.tick(at)
			if distXZ(pet.X, pet.Z, x, z) > 2 {
				put = at - 10100*time.Millisecond
				break
			}
			pet.X, pet.Z = x, z
			pet.stopMoving()
		}
		if put < followStuckWindow || put > followStuckWindow+time.Second {
			t.Fatalf("the merc's stuck pet put beside it after %v (0: never)", put)
		}
		if d := distXZ(pet.X, pet.Z, m.X, m.Z); d > followRadiusOf(pet)+0.01 {
			t.Errorf("the merc's pet ends %.2f off its merc", d)
		}
	})
	t.Run("stay", func(t *testing.T) {
		r := newMercRig(t)
		ms := mercWithPet(t, r, MercAssist)
		pet, m := ms.pet.npc, ms.npc
		if r.w.SetMercStay(r.sess, 0, true) == 0 {
			t.Fatal("no merc told to stay")
		}
		sx, sz := m.X, m.Z
		at := 10100 * time.Millisecond
		for i := 0; i < 50; i++ { // 44 east at the run
			r.w.UpdatePosition(r.p.ServerID, r.p.X+0.88, r.p.Y, r.p.Z, r.p.Facing)
			r.tick(at)
			at += 100 * time.Millisecond
		}
		r.run(at, at+10*time.Second)
		if distXZ(m.X, m.Z, sx, sz) > 1 {
			t.Errorf("the merc on stay moved %.1f off its place", distXZ(m.X, m.Z, sx, sz))
		}
		if d := distXZ(pet.X, pet.Z, m.X, m.Z); d > 8 {
			t.Errorf("the merc's pet is %.1f off its merc on stay (%.1f off the hirer)", d, distXZ(pet.X, pet.Z, r.p.X, r.p.Z))
		}
	})
}

// Heirloom petition 4674: an owner dropped off a ledge to a creature below,
// where his pet had no way down (the Plane of Sky's one-way tube). A pet sent
// at it waits on the ledge for a way (petwalk.go), and with its owner fighting
// down there, beside the creature, it is put beside him after
// followStuckWindow and fights; with its owner still up on the ledge it waits
// there as before (TestPetAttackWaitsForAReachableTarget).
func TestAFightingPetLeftOnALedgeIsPutBesideItsOwner(t *testing.T) {
	cliff := ledgeGround{rampZ0: 1e6, rampZ1: 1e6 + 1}
	for _, down := range []bool{true, false} {
		name := "owner down"
		if !down {
			name = "owner on the ledge"
		}
		t.Run(name, func(t *testing.T) {
			withRoutes(true, func() {
				r, pet := walkRig(t, cliff, -6, 10, -6, 10)
				if down {
					r.w.SpatialIndex.Update(r.p.ServerID, r.p.X, r.p.Z, 12, 0)
					r.p.X, r.p.Y, r.p.Z = 12, 0, 0
				}
				r.w.SpatialIndex.Update(r.enemy.ServerID, r.enemy.X, r.enemy.Z, 10, 0)
				r.enemy.X, r.enemy.Y, r.enemy.Z = 10, 0, 0
				r.enemy.HP, r.enemy.MaxHP = 1_000_000, 1_000_000
				pet.HP, pet.MaxHP = 1_000_000, 1_000_000
				r.w.PetCommand(r.sess, petCmdAttack, crabObject, r.at(10*time.Second))
				r.w.aggro.holds = map[string]bool{"desert crab": true} // no pet is put at one that holds its post (petpull.go)
				hit := func() bool { return r.enemy.HP < r.enemy.MaxHP }
				var downAt int
				for i, p := range r.walk(pet, 200, hit) {
					if downAt == 0 && p[1] < 5 {
						downAt = i
					}
				}
				if !down {
					if downAt != 0 || hit() {
						t.Fatalf("with its owner on the ledge the pet left it (tick %d) or hit (%v)", downAt, hit())
					}
					return
				}
				if downAt == 0 {
					t.Fatal("the pet was never put beside its owner below")
				}
				if secs := time.Duration(downAt) * 100 * time.Millisecond; secs < followStuckWindow || secs > followStuckWindow+3*time.Second {
					t.Errorf("put down after %v, the window %v", secs, followStuckWindow)
				}
				if !hit() {
					t.Error("put beside its owner, the pet never fought")
				}
			})
		})
	}
}

// A pet standing on a ledge right over its owner (near across the ground, on
// another floor, no way down) is put beside him as a far one is.
func TestAPetOnALedgeOverItsOwnerIsPutBesideHim(t *testing.T) {
	withRoutes(true, func() {
		r, pet := walkRig(t, ledgeGround{rampZ0: 1e6, rampZ1: 1e6 + 1}, 2, 0, -2, 10)
		var downAt int
		for i, p := range r.walk(pet, 120, func() bool { return pet.Y < 5 }) {
			if downAt == 0 && p[1] < 5 {
				downAt = i
			}
		}
		if downAt == 0 {
			t.Fatalf("the pet stayed on the ledge at (%.1f, %.1f)", pet.X, pet.Y)
		}
		if secs := time.Duration(downAt) * 100 * time.Millisecond; secs < followStuckWindow {
			t.Errorf("put down after %v, inside the window %v", secs, followStuckWindow)
		}
	})
}

// Heirloom petition 4802: a charmed creature stood behind something through a
// fight on its own floor until its master walked away. With its master in
// sight of the target it is put at it after followStuckWindow and fights; with
// its master on its own side of the wall, the target unseen, it waits.
func TestAFightingPetHeldOnItsTargetsFloorIsPutAtIt(t *testing.T) {
	for _, sees := range []bool{true, false} {
		name := "owner sees the target"
		if !sees {
			name = "owner behind the wall too"
		}
		t.Run(name, func(t *testing.T) {
			withRoutes(true, func() {
				r, pet := walkRig(t, petWallGround{}, -6, 0, -6, 0)
				if sees {
					r.w.SpatialIndex.Update(r.p.ServerID, r.p.X, r.p.Z, 25, 0)
					r.p.X = 25
				}
				r.w.SpatialIndex.Update(r.enemy.ServerID, r.enemy.X, r.enemy.Z, 10, 0)
				r.enemy.X, r.enemy.Y, r.enemy.Z = 10, 0, 0
				r.enemy.HP, r.enemy.MaxHP = 1_000_000, 1_000_000
				pet.HP, pet.MaxHP = 1_000_000, 1_000_000
				r.w.PetCommand(r.sess, petCmdAttack, crabObject, r.at(10*time.Second))
				r.w.aggro.holds = map[string]bool{"desert crab": true} // no pet is put at one that holds its post (petpull.go)
				hit := func() bool { return r.enemy.HP < r.enemy.MaxHP }
				var putAt int
				for i, p := range r.walk(pet, 200, hit) {
					if putAt == 0 && p[0] > 0 {
						putAt = i
						if d := distXZ(p[0], p[2], 10, 0); d > petReach || p[0] < 10 {
							t.Errorf("put at (%.1f, %.1f), want within %.0f of the target on its owner's side", p[0], p[2], petReach)
						}
					}
				}
				if !sees {
					if putAt != 0 || hit() {
						t.Fatalf("the target unseen, the pet crossed the wall (tick %d) or hit (%v)", putAt, hit())
					}
					return
				}
				if secs := time.Duration(putAt) * 100 * time.Millisecond; secs < followStuckWindow || secs > followStuckWindow+3*time.Second {
					t.Errorf("put at its target after %v, the window %v", secs, followStuckWindow)
				}
				if !hit() {
					t.Error("put at its target, the pet never fought")
				}
			})
		})
	}
}

// petCornerGround is a flat floor with a solid box round |x|, |z| < 2.5 (no
// leg crosses its side, from in or out) and a step 3 high across 2 <= x < 3
// inside it, which a pet's straight step toward +x does not climb: a pet in
// the box heading east stops at the step, shut in and its step out refused.
type petCornerGround struct{ ledgeGround }

func (petCornerGround) Floor(_ uint8, x, _, _ float32) (float32, bool) {
	if x >= 2 && x < 3 {
		return 3, true
	}
	return 0, true
}
func (petCornerGround) Wall(_ uint8, x0, _, z0, x1, _, z1 float32) bool {
	in := func(x, z float32) bool { return absf(x) < 2.5 && absf(z) < 2.5 }
	return in(x0, z0) != in(x1, z1)
}

// Sees: the step is low, and hides nothing; west of x = -3 (where the owner
// stands, round the corner) nothing east is seen.
func (petCornerGround) Sees(_ uint8, x0, _, _, x1, _, _ float32) bool {
	return (x0 < -3) == (x1 < -3)
}

// Live petition 6203: an enchanter's Blade Swarm stood caught on a corner of
// the small temple 5 off its target, its owner round the corner out of the
// target's sight, for 30 to 50 s at a time. Within petBoxedReach of a target
// it sees on its floor, with no way to it, it is put at it after
// followStuckWindow and fights; the control, its target past petBoxedReach,
// leaves it waiting as before (and a wall between, in reach, is
// TestPetAttackWaitsForAReachableTarget's "wall in melee range").
func TestAFightingPetBoxedInNearItsTargetIsPutAtIt(t *testing.T) {
	for _, c := range []struct {
		name   string
		enemyX float32
		put    bool
	}{{"5 off", 7, true}, {"past the reach", 12, false}} {
		t.Run(c.name, func(t *testing.T) {
			withRoutes(true, func() {
				r, pet := walkRig(t, petCornerGround{}, -8, 0, 1, 0)
				r.w.SpatialIndex.Update(r.enemy.ServerID, r.enemy.X, r.enemy.Z, c.enemyX, 0)
				r.enemy.X, r.enemy.Y, r.enemy.Z = c.enemyX, 0, 0
				r.enemy.HP, r.enemy.MaxHP = 1_000_000, 1_000_000
				pet.HP, pet.MaxHP = 1_000_000, 1_000_000
				r.w.PetCommand(r.sess, petCmdAttack, crabObject, r.at(10*time.Second))
				r.w.aggro.holds = map[string]bool{"desert crab": true} // no pet is put at one that holds its post (petpull.go)
				hit := func() bool { return r.enemy.HP < r.enemy.MaxHP }
				var putAt int
				for i, p := range r.walk(pet, 150, hit) {
					if putAt == 0 && p[0] > 2.5 {
						putAt = i
					}
				}
				if !c.put {
					if putAt != 0 || hit() {
						t.Fatalf("past the reach, the pet left the box (tick %d) or hit (%v)", putAt, hit())
					}
					return
				}
				if putAt == 0 {
					t.Fatalf("the pet stayed boxed in at (%.1f, %.1f) (fails %d)", pet.X, pet.Z, pet.way.route.fails)
				}
				if secs := time.Duration(putAt) * 100 * time.Millisecond; secs < followStuckWindow || secs > followStuckWindow+3*time.Second {
					t.Errorf("put at its target after %v, the window %v", secs, followStuckWindow)
				}
				if !hit() {
					t.Error("put at its target, the pet never fought")
				}
			})
		})
	}
}
