package entity

import (
	"math/rand"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/eqoa/server/internal/ground"
)

// Jibrish, 2026-12-27 (petpull.go): a pet sent at a creature in range with no way to it is put at it
// after 5 s and hits it; and whatever the creature then hates, it gets to it and hits it.

type pullRig struct {
	*petRig
	pet   *NPC
	ps    *petState
	ticks int
}

func newPullRig(t *testing.T, g Ground, world uint8, own, foe [3]float32) *pullRig {
	t.Helper()
	r := newPetRig(t)
	r.w.SetGround(g)
	r.w.SpatialIndex.Update(r.p.ServerID, r.p.X, r.p.Z, own[0], own[2])
	r.p.X, r.p.Y, r.p.Z, r.p.World, r.p.HP, r.p.MaxHP = own[0], own[1], own[2], world, 1_000_000, 1_000_000
	pet, _ := r.summon(t, fireElemental(), 0)
	r.w.SpatialIndex.Update(pet.ServerID, pet.X, pet.Z, own[0], own[2])
	pet.X, pet.Y, pet.Z, pet.HP, pet.MaxHP = own[0], own[1], own[2], 1_000_000, 1_000_000
	e := r.enemy
	r.w.SpatialIndex.Update(e.ServerID, e.X, e.Z, foe[0], foe[2])
	e.X, e.Y, e.Z, e.World, e.HP, e.MaxHP = foe[0], foe[1], foe[2], world, 1_000_000, 1_000_000
	e.SpawnX, e.SpawnY, e.SpawnZ = foe[0], foe[1], foe[2]
	p := &pullRig{petRig: r, pet: pet, ps: r.w.pets[r.p.ServerID]}
	p.ps.last = r.at(10 * time.Second)
	return p
}

func (r *pullRig) now() time.Time {
	return r.at(10*time.Second + time.Duration(r.ticks)*100*time.Millisecond)
}

func (r *pullRig) run(d time.Duration, done func() bool) time.Duration {
	at := time.Duration(0)
	for ; at < d && !done(); at += 100 * time.Millisecond {
		r.ticks++
		r.w.TickCount++
		r.w.mu.Lock()
		r.w.aiSystem(r.now())
		r.w.petSystem(r.now())
		r.w.homeSystem(r.now())
		r.w.mu.Unlock()
	}
	return at
}

func (r *pullRig) foeHit() bool   { return r.enemy.HP < r.enemy.MaxHP }
func (r *pullRig) ownerHit() bool { return r.p.HP < r.p.MaxHP }

var (
	pullTop    = [3]float32{farEdge - 6, 10, farEdge}
	pullBottom = [3]float32{farEdge + 10, 0, farEdge}
	noRamp     = farRamp{ledgeGround{rampZ0: 1e6, rampZ1: 1e6 + 1}}
)

// Sent at a creature with no way to it, unseen: at it after 5 s, and hitting.
func TestASentPetWithNoWayIsPutAtItsTarget(t *testing.T) {
	withRoutes(true, func() {
		r := newPullRig(t, noRamp, 0, pullTop, pullBottom)
		r.w.PetCommand(r.sess, petCmdAttack, crabObject, r.now())
		took := r.run(20*time.Second, r.foeHit)
		if !r.foeHit() || took < followStuckWindow || took > followStuckWindow+3*time.Second {
			t.Errorf("hit %v after %v, want just past %v", r.foeHit(), took, followStuckWindow)
		}
	})
}

// However the pet leaves the fight, the creature comes over and hits its owner.
func TestACreaturePulledThroughAWallComesAndHits(t *testing.T) {
	for _, c := range []struct {
		name  string
		leave func(r *pullRig)
	}{
		{"dismissed", func(r *pullRig) { r.w.PetCommand(r.sess, petCmdDismiss, 0, r.now()) }},
		{"killed", func(r *pullRig) {
			r.w.mu.Lock()
			r.pet.HP = 0
			r.w.killNPC(r.pet)
			r.w.dropAggroLocked(r.pet.ServerID)
			r.w.mu.Unlock()
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			withRoutes(true, func() {
				r := newPullRig(t, noRamp, 0, pullTop, pullBottom)
				r.w.PetCommand(r.sess, petCmdAttack, crabObject, r.now())
				r.run(20*time.Second, r.foeHit)
				c.leave(r)
				took := r.run(30*time.Second, r.ownerHit)
				if !r.ownerHit() {
					t.Fatalf("the creature never hit the owner: it is at (%.0f, %.0f, %.0f), enemy %d", r.enemy.X, r.enemy.Y, r.enemy.Z, r.enemy.CurrentEnemy)
				}
				t.Logf("the owner was hit after %v", took)
			})
		})
	}
}

// Backed off, the pet is put by its owner and the creature after it: it hits the pet.
func TestACreatureFollowsABackedOffPetThroughAWall(t *testing.T) {
	withRoutes(true, func() {
		r := newPullRig(t, noRamp, 0, pullTop, pullBottom)
		r.w.PetCommand(r.sess, petCmdAttack, crabObject, r.now())
		r.run(20*time.Second, r.foeHit)
		r.w.PetCommand(r.sess, byte(petPassive), 0, r.now())
		r.run(20*time.Second, func() bool { return r.pet.Y > 5 })
		if r.pet.Y < 5 {
			t.Fatal("the pet never came back to its owner")
		}
		hp := r.pet.HP
		r.run(30*time.Second, func() bool { return r.pet.HP < hp || r.ownerHit() })
		if r.pet.HP == hp && !r.ownerHit() {
			t.Errorf("the creature never hit the pet or its owner: it is at height %.0f, enemy %d", r.enemy.Y, r.enemy.CurrentEnemy)
		}
	})
}

// No pet is put at a creature that cannot come back for it, nor at one out of the range it is sent in,
// its height counted.
func TestNoPetIsPutAtWhatStaysPutOrIsTooFar(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(r *pullRig)
	}{
		{"raid boss", func(r *pullRig) { r.enemy.icetombKing = true }},
		{"siege King or gate", func(r *pullRig) { r.enemy.siege = &npcSiege{} }},
		{"holds its post", func(r *pullRig) { r.w.aggro.holds = map[string]bool{"desert crab": true} }},
		{"too far under", func(r *pullRig) { r.p.Y = 80 }},
	} {
		t.Run(c.name, func(t *testing.T) {
			withRoutes(true, func() {
				r := newPullRig(t, noRamp, 0, pullTop, pullBottom)
				c.set(r)
				if r.w.petMayJumpLocked(r.ps, r.enemy) {
					t.Error("a pet may be put at it")
				}
			})
		})
	}
}

// A pet that chose its fight itself, with no way to it, is put by its owner on another floor than it.
func TestAFightingPetWithNoWayIsPutByItsOwnerOnAnotherFloor(t *testing.T) {
	withRoutes(true, func() {
		r := newPullRig(t, noRamp, 0, pullBottom, [3]float32{farEdge + 40, 0, farEdge})
		// the pet left on the terrace, its foe and its owner below
		r.w.SpatialIndex.Update(r.pet.ServerID, r.pet.X, r.pet.Z, pullTop[0], pullTop[2])
		r.pet.X, r.pet.Y, r.pet.Z = pullTop[0], pullTop[1], pullTop[2]
		r.ps.target = r.enemy.ServerID
		r.enemy.Threats = map[EntityID]int64{r.p.ServerID: 5}
		took := r.run(20*time.Second, func() bool { return r.pet.Y < 5 })
		if r.pet.Y > 5 || took < followStuckWindow || took > followStuckWindow+3*time.Second {
			t.Errorf("the pet is at height %.0f after %v", r.pet.Y, took)
		}
	})
}

// pullSeed is the audit's draw: EQOA_PULL_SEED's, for another by hand.
func pullSeed() int64 {
	n, err := strconv.ParseInt(os.Getenv("EQOA_PULL_SEED"), 10, 64)
	if err != nil {
		return 7376
	}
	return n
}

// The audit on the real ground: hundreds of pulls between places drawn at random round the Odus tower
// and its floors, up to a pet's range apart. Every pet sent must hit, and every creature must then come
// and hit: the owner when the pet is dismissed, either of them when it is called back. Skipped without EQOA_GROUND_DIR.
func TestRealPetPullsAreAnswered(t *testing.T) {
	dir := os.Getenv("EQOA_GROUND_DIR")
	if dir == "" {
		t.Skip("EQOA_GROUND_DIR names a baked ground")
	}
	g, err := ground.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	for _, area := range []struct {
		name           string
		world          uint8
		x0, x1, z0, z1 float32
		ys             []float32
		pulls          int
	}{
		{"odus tower", 2, 7015, 7110, 3310, 3400, []float32{68, 78.2, 89}, 150},
		{"permafrost", 0, 4700, 5100, 4200, 4600, []float32{20, 40, 60, 80, 100, 120}, 150},
	} {
		t.Run(area.name, func(t *testing.T) {
			rng := rand.New(rand.NewSource(pullSeed()))
			w := NewWorld()
			w.SetGround(g)
			spot := func() [3]float32 {
				for i := 0; i < 5000; i++ {
					x, z := area.x0+rng.Float32()*(area.x1-area.x0), area.z0+rng.Float32()*(area.z1-area.z0)
					y := area.ys[rng.Intn(len(area.ys))]
					if f, ok := g.Floor(area.world, x, y, z); ok && absf(f-y) < 10 {
						return [3]float32{x, f, z}
					}
				}
				t.Fatal("no floor here")
				return [3]float32{}
			}
			pulls, walls, noHit, noAnswer, walked := 0, 0, 0, 0, 0
			var worst time.Duration
			for tries := 0; pulls < area.pulls && tries < 20000; tries++ {
				a, b := spot(), spot()
				if d := dist3(a[0], a[1], a[2], b[0], b[1], b[2]); d < 8 || d > petLeash-5 {
					continue
				}
				pulls++
				withRoutes(true, func() {
					r := newPullRig(t, g, area.world, a, b)
					if !r.w.inSightLocked(area.world, a[0], a[1], a[2], b[0], b[1], b[2]) {
						walls++
					}
					r.w.PetCommand(r.sess, petCmdAttack, crabObject, r.now())
					if took := r.run(150*time.Second, r.foeHit); !r.foeHit() {
						noHit++
						t.Logf("NO HIT owner %.1f creature %.1f pet (%.1f %.1f %.1f)", a, b, r.pet.X, r.pet.Y, r.pet.Z)
						return
					} else if took > 8*time.Second {
						walked++
					}
					answered := r.ownerHit
					if pulls%2 == 0 {
						r.w.PetCommand(r.sess, petCmdDismiss, 0, r.now())
					} else { // called back: once it is by its owner, the creature must hit one of the two
						r.w.PetCommand(r.sess, byte(petPassive), 0, r.now())
						back := func() bool { return distXZ(r.pet.X, r.pet.Z, a[0], a[2]) < 12 }
						r.run(60*time.Second, back)
						hp := r.pet.HP
						answered = func() bool { return r.ownerHit() || back() && r.pet.HP < hp }
					}
					took := r.run(120*time.Second, answered)
					worst = max(worst, took)
					if !answered() {
						noAnswer++
						t.Logf("NO ANSWER owner %.1f creature from %.1f now (%.1f %.1f %.1f) enemy %d hp %d", a, b, r.enemy.X, r.enemy.Y, r.enemy.Z, r.enemy.CurrentEnemy, r.enemy.HP)
					}
				})
			}
			t.Logf("%d pulls, %d out of sight, %d a long walk; %d never hit, %d never answered; slowest answer %v", pulls, walls, walked, noHit, noAnswer, worst)
			if noHit > 0 || noAnswer > 0 || pulls < area.pulls {
				t.Errorf("%d pulls: %d pets never hit, %d creatures never answered", pulls, noHit, noAnswer)
			}
		})
	}
}

// A player who runs from a pulled creature over open ground is run after, never jumped at.
func TestAPulledCreatureDoesNotJumpAtAKiter(t *testing.T) {
	withRoutes(true, func() {
		r := newPullRig(t, noRamp, 0, [3]float32{farEdge - 400, 10, farEdge}, [3]float32{farEdge - 410, 10, farEdge})
		r.w.PetCommand(r.sess, petCmdAttack, crabObject, r.now())
		r.run(20*time.Second, r.foeHit)
		r.w.PetCommand(r.sess, petCmdDismiss, 0, r.now())
		for i := 0; i < 250; i++ {
			x := r.p.X + 1.1
			r.w.SpatialIndex.Update(r.p.ServerID, r.p.X, r.p.Z, x, r.p.Z)
			r.p.X, r.p.VelX = x, 11
			was := r.enemy.X
			r.run(100*time.Millisecond, func() bool { return false })
			if r.enemy.X-was > 2 {
				t.Fatalf("the creature went %.1f in a tick", r.enemy.X-was)
			}
		}
		if !r.enemy.petPulled || r.enemy.CurrentEnemy != r.p.ServerID {
			t.Error("the creature was not after the player: the test shows nothing")
		}
	})
}
