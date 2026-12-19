package entity

import (
	"math"
	"testing"
	"time"
)

// charmBankGround is a bank falling 10 over 40 east of x0 (a heightfield, as
// ledgeGround's: a floor no more than 2 over the height asked from).
type charmBankGround struct{ x0 float32 }

func (g charmBankGround) Floor(_ uint8, x, y, z float32) (float32, bool) {
	s := float32(10)
	if d := x - g.x0; d > 40 {
		s = 0
	} else if d > 0 {
		s = 10 - d/4
	}
	if s > y+2 {
		return y, false
	}
	return s, true
}

// Heirloom petition 4936 (2026-12-19): "Charmed pet does not move when sent
// to attack", "It does not happen on every mob. It is random". A charmed
// toxic breath on the bank of the Plane of Disease's slough was sent at a
// scout 14 under it, 40 off: a pet steps from its target's height
// (petStepLocked), and a charmed creature is grounded as a creature
// (groundnpc.go), so under the bank it found no floor, the ground over it,
// and every step was refused as one into the ground. It stood until the scout
// came up to it. A charmed creature now walks down the bank to its target;
// the control: one on the level goes as it did.
func TestACharmedPetSentDownABankGoesToItsTarget(t *testing.T) {
	for _, c := range []struct {
		name   string
		ground charmBankGround
	}{
		{"down a bank", charmBankGround{x0: 8632}},
		{"the control: on the level", charmBankGround{x0: 9000}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, flesh, fleshID := charmRig(t)
			r.w.SetGround(c.ground)
			mv := func(n *NPC, x, y, z float32) {
				r.w.SpatialIndex.Update(n.ServerID, n.X, n.Z, x, z)
				n.X, n.Y, n.Z = x, y, z
			}
			r.p.X, r.p.Y, r.p.Z = 8630, 10, 5421.5
			mv(flesh, 8633, 10, 5421.5)
			flesh.SpawnX, flesh.SpawnY, flesh.SpawnZ = 8633, 10, 5421.5
			flesh.HP, flesh.MaxHP = 1_000_000, 1_000_000
			r.w.mu.Lock()
			r.w.wakeNPCLocked(flesh)
			r.w.mu.Unlock()
			for i := 0; ; i++ {
				if began, _ := castCharm(t, r, captivation(), fleshID, time.Duration(i)*10*time.Second); !began {
					t.Fatal("the charm did not begin")
				}
				if ps := r.w.petStateLocked(r.p); ps != nil && ps.npc == flesh {
					break
				}
				if i == 20 {
					t.Fatal("never charmed")
				}
			}
			crab := r.enemy
			crab.HP, crab.MaxHP = 1_000_000, 1_000_000
			y, _ := c.ground.Floor(2, 8672, 100, 5421.5)
			mv(crab, 8672, y, 5421.5)
			r.w.PetCommand(r.sess, petCmdAttack, crabID, r.at(10*time.Second))
			r.walk(flesh, 100, func() bool { return distXZ(flesh.X, flesh.Z, crab.X, crab.Z) <= petReach })
			if d := distXZ(flesh.X, flesh.Z, crab.X, crab.Z); d > petReach {
				t.Errorf("the charmed creature stands %.1f off its target at (%.1f, %.1f), sent from 39 off", d, flesh.X, flesh.Y)
			}
		})
	}
}

// Heirloom petition 4936, Charm's second report (2026-12-19): "the TB sent on
// mob in water will make mob go to top of water instead of the TB going
// straight to the mob". A charmed creature of the land swam at the surface
// whatever its target's depth (petSwimLocked dived only a summoned pet,
// petition 1842), so it hung over Quintashi's Handmaiden, deep in the water,
// and the handmaiden came up to it. It now swims down to its target as a
// player's pet does; the control: a target at the surface, it stays there.
func TestACharmedPetSwimsDownToItsTarget(t *testing.T) {
	for _, c := range []struct {
		name    string
		targetY float32
	}{
		{"its target at the bed", 51},
		{"the control: its target at the surface", 57 - swimDepth},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, flesh, fleshID := charmRig(t)
			r.w.SetGround(bridgeGround{})
			r.w.SetEnv(riverWater{})
			mv := func(n *NPC, x, y, z float32) {
				r.w.SpatialIndex.Update(n.ServerID, n.X, n.Z, x, z)
				n.X, n.Y, n.Z = x, y, z
			}
			r.p.X, r.p.Y, r.p.Z = 8620, 60, 5421.5
			mv(flesh, 8622, 60, 5421.5)
			flesh.SpawnX, flesh.SpawnY, flesh.SpawnZ = 8622, 60, 5421.5
			flesh.HP, flesh.MaxHP = 1_000_000, 1_000_000
			r.w.mu.Lock()
			r.w.wakeNPCLocked(flesh)
			r.w.mu.Unlock()
			for i := 0; ; i++ {
				if began, _ := castCharm(t, r, captivation(), fleshID, time.Duration(i)*10*time.Second); !began {
					t.Fatal("the charm did not begin")
				}
				if ps := r.w.petStateLocked(r.p); ps != nil && ps.npc == flesh {
					break
				}
				if i == 20 {
					t.Fatal("never charmed")
				}
			}
			// it swims at the surface beside its owner, out in the river
			mv(flesh, 8640, 57-swimDepth, 5421.5)
			r.p.X, r.p.Y = 8638, 57-swimDepth
			crab := r.enemy
			crab.HP, crab.MaxHP = 1_000_000, 1_000_000
			mv(crab, 8655, c.targetY, 5421.5)
			r.w.PetCommand(r.sess, petCmdAttack, crabID, r.at(10*time.Second))
			// the pet alone moves: its target held where it is
			for i := 1; i <= 100; i++ {
				r.w.TickCount++
				r.w.mu.Lock()
				r.w.petSystem(r.at(10*time.Second + time.Duration(i)*100*time.Millisecond))
				r.w.mu.Unlock()
				crab.X, crab.Y, crab.Z = 8655, c.targetY, 5421.5
			}
			if d := distXZ(flesh.X, flesh.Z, crab.X, crab.Z); d > petReach+0.5 {
				t.Fatalf("the charmed creature stands %.1f off its target", d)
			}
			if !flesh.swimming || math.Abs(float64(flesh.Y-c.targetY)) > 0.06 {
				t.Errorf("the charmed creature at y %.2f swimming %v, its target at %.2f", flesh.Y, flesh.swimming, c.targetY)
			}
		})
	}
}
