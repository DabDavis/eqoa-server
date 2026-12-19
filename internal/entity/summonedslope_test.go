package entity

import (
	"os"
	"testing"
	"time"

	"github.com/eqoa/server/internal/ground"
)

// farPool is water at x past 20000 alone: where a pet was summoned, far off.
type farPool struct{}

func (farPool) Flags(_ uint8, x, _, _ float32) (uint32, bool) {
	if x > 20000 {
		return envWater, true
	}
	return 0, true
}

// bankOverCave is charmBankGround with a cave's floor 20 under its foot, under
// the whole bank (the Plane of Disease's slough has floors under its banks):
// looked for from its target's height, a pet's straight step down the bank
// finds the cave's floor, a fall its guard refuses (petwalk.go), so the bank
// is walked by a way round or not at all.
type bankOverCave struct{ charmBankGround }

func (g bankOverCave) Floor(w uint8, x, y, z float32) (float32, bool) {
	if f, ok := g.charmBankGround.Floor(w, x, y, z); ok {
		return f, true
	}
	if y+2 >= -20 {
		return -20, true
	}
	return y, false
}

// Heirloom petition 4936, Charm's third report (2026-12-19): "Enc pet also
// wont go down slope to attack". A summoned pet's spawn is where it was
// summoned, and the chase's way round keeps a creature spawned in the water
// to its water (movement.go's legRoute): Charm's Storm of Blades, summoned in
// Quintashi's slime, had every leg of its way over the land refused ("finds
// no way ... 8 points tried"), and sent at a guard down the bank it stood
// until Charm went down. A summoned pet's way is the land's wherever it was
// summoned; the control, one summoned on the bank, goes as before.
func TestASummonedPetSummonedInTheWaterGoesDownABank(t *testing.T) {
	for _, inWater := range []bool{true, false} {
		name := "summoned in the water"
		if !inWater {
			name = "the control: summoned on the land"
		}
		t.Run(name, func(t *testing.T) {
			withRoutes(true, func() {
				g := bankOverCave{charmBankGround{x0: 8632}}
				r := newPetRig(t)
				r.w.SetGround(g)
				r.w.SetEnv(farPool{})
				mv := func(id EntityID, x0, z0, x, z float32) { r.w.SpatialIndex.Update(id, x0, z0, x, z) }
				mv(r.p.ServerID, r.p.X, r.p.Z, 8630, 5421.5)
				r.p.X, r.p.Y, r.p.Z = 8630, 10, 5421.5
				pet, _ := r.summon(t, fireElemental(), 0)
				mv(pet.ServerID, pet.X, pet.Z, 8633, 5421.5)
				pet.X, pet.Y, pet.Z = 8633, 10, 5421.5
				if inWater {
					pet.SpawnX, pet.SpawnY, pet.SpawnZ = 20010, 0, 5421.5
				} else {
					pet.SpawnX, pet.SpawnY, pet.SpawnZ = 8633, 10, 5421.5
				}
				crab := r.enemy
				y, _ := g.Floor(2, 8672, 100, 5421.5)
				mv(crab.ServerID, crab.X, crab.Z, 8672, 5421.5)
				crab.X, crab.Y, crab.Z = 8672, y, 5421.5
				crab.HP, crab.MaxHP = 1_000_000, 1_000_000
				pet.HP, pet.MaxHP = 1_000_000, 1_000_000
				r.w.PetCommand(r.sess, petCmdAttack, crabObject, r.at(10*time.Second))
				hit := func() bool { return crab.HP < crab.MaxHP }
				r.walk(pet, 200, hit)
				if !hit() {
					t.Errorf("the pet stands at (%.1f, %.1f), %.1f off its target down the bank, and never hit it",
						pet.X, pet.Y, distXZ(pet.X, pet.Z, crab.X, crab.Z))
				}
			})
		})
	}
}

// The same on the real ground, at Charm's own places: the Storm of Blades on
// the bank at (7120, 57, 7298) of world 2, the plagued fungusman guard at
// (7128, 38, 7256), the pet summoned in the slime at (5064, 50, 8377). Skipped
// without EQOA_GROUND_DIR.
func TestRealASummonedPetSummonedInTheSlimeGoesDownTheBank(t *testing.T) {
	dir := os.Getenv("EQOA_GROUND_DIR")
	if dir == "" {
		t.Skip("EQOA_GROUND_DIR names a baked ground")
	}
	g, err := ground.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	env, err := ground.OpenEnv(dir)
	if err != nil {
		t.Fatal(err)
	}
	was := modelRadii.Load()
	SetModelRadii(map[uint32]float32{0x95b15892: 2.535}) // the Blade Swarm's body
	t.Cleanup(func() { modelRadii.Store(was) })
	withRoutes(true, func() {
		r := newPetRig(t)
		r.w.SetGround(g)
		r.w.SetEnv(env)
		mv := func(id EntityID, x0, z0, x, z float32) { r.w.SpatialIndex.Update(id, x0, z0, x, z) }
		oy, _ := g.Floor(2, 7118, 64, 7311)
		mv(r.p.ServerID, r.p.X, r.p.Z, 7118, 7311)
		r.p.X, r.p.Y, r.p.Z, r.p.World = 7118, oy, 7311, 2
		pet, _ := r.summon(t, fireElemental(), 0)
		pet.ModelID = 0x95b15892
		py, _ := g.Floor(2, 7120, 58, 7298)
		mv(pet.ServerID, pet.X, pet.Z, 7120, 7298)
		pet.X, pet.Y, pet.Z, pet.World = 7120, py, 7298, 2
		pet.SpawnX, pet.SpawnY, pet.SpawnZ = 5064, 50, 8377
		r.w.mu.Lock()
		inWater := r.w.spawnInWaterLocked(pet)
		r.w.mu.Unlock()
		if !inWater {
			t.Fatal("(5064, 50, 8377) is not in the slime on this ground")
		}
		ty, _ := g.Floor(2, 7128, 39, 7256)
		r.enemy.World = 2
		mv(r.enemy.ServerID, r.enemy.X, r.enemy.Z, 7128, 7256)
		r.enemy.X, r.enemy.Y, r.enemy.Z = 7128, ty, 7256
		r.enemy.HP, r.enemy.MaxHP = 1_000_000, 1_000_000
		pet.HP, pet.MaxHP = 1_000_000, 1_000_000
		r.w.PetCommand(r.sess, petCmdAttack, crabObject, r.at(10*time.Second))
		hit := func() bool { return r.enemy.HP < r.enemy.MaxHP }
		r.walk(pet, 300, hit)
		if !hit() {
			t.Errorf("the Storm of Blades stands at (%.1f, %.1f, %.1f), never at the guard %.0f under it", pet.X, pet.Y, pet.Z, py-ty)
		}
	})
}
