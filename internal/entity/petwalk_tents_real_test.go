package entity

import (
	"os"
	"testing"
	"time"

	"github.com/eqoa/server/internal/ground"
)

// The taereg bandits' tents by Klick'Anon on the real ground (Live petition
// 7591): a pet sent from behind a tent at each of the creatures that stand in
// one goes round and fights it, through no wall. Skipped without
// EQOA_GROUND_DIR.
func TestRealPetsGoRoundTheTaeregTents(t *testing.T) {
	dir := os.Getenv("EQOA_GROUND_DIR")
	if dir == "" {
		t.Skip("EQOA_GROUND_DIR names a baked ground")
	}
	g, err := ground.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	inTents := [][2]float32{{21039.6, 7719.0}, {21033.8, 7716.6}, {21040.2, 7711.6}, {21042.5, 7714.4}, {21026.7, 7690.5}}
	from := [][2]float32{{21051, 7730}, {21045, 7724}, {21042, 7721}, {21033, 7720}, {21030, 7723}}
	fought, came := 0, 0
	for _, to := range inTents {
		for _, at := range from {
			withRoutes(true, func() {
				r, pet := walkRig(t, g, at[0], 54.1, at[0], 54.1)
				put := func(x0, z0 *float32, y *float32, id EntityID, x, z float32) {
					r.w.SpatialIndex.Update(id, *x0, *z0, x, z)
					f, ok := g.Floor(0, x, 55, z)
					if !ok {
						t.Fatalf("no floor at %v, %v", x, z)
					}
					*x0, *y, *z0 = x, f, z
				}
				put(&r.p.X, &r.p.Z, &r.p.Y, r.p.ServerID, at[0], at[1])
				put(&pet.X, &pet.Z, &pet.Y, pet.ServerID, at[0], at[1])
				put(&r.enemy.X, &r.enemy.Z, &r.enemy.Y, r.enemy.ServerID, to[0], to[1])
				r.enemy.HP, r.enemy.MaxHP = 1_000_000, 1_000_000
				r.w.PetCommand(r.sess, petCmdAttack, crabObject, r.at(10*time.Second))
				hit := func() bool { return r.enemy.HP < r.enemy.MaxHP }
				p := r.walk(pet, 150, hit)
				came++
				if hit() {
					fought++
				} else {
					t.Logf("from (%.0f, %.0f) to (%.0f, %.0f): stands at (%.1f, %.1f), %.1f off, sees it %v, %d searches failed", at[0], at[1], to[0], to[1],
						pet.X, pet.Z, distXZ(pet.X, pet.Z, to[0], to[1]), r.w.inSightLocked(0, pet.X, pet.Y, pet.Z, r.enemy.X, r.enemy.Y, r.enemy.Z), pet.way.route.fails)
				}
				for i := 1; i < len(p); i++ {
					a, b := p[i-1], p[i]
					// at its knee and at its head, as a leg is held to both (petwalk.go)
					if g.Wall(0, a[0], a[1]+legKnee, a[2], b[0], b[1]+legKnee, b[2]) && g.Wall(0, a[0], a[1]+legHead, a[2], b[0], b[1]+legHead, b[2]) {
						t.Errorf("from (%.0f, %.0f) to (%.0f, %.0f): through a wall at tick %d, %v to %v", at[0], at[1], to[0], to[1], i, a, b)
						break
					}
				}
			})
		}
	}
	t.Logf("%d of %d fought", fought, came)
	if fought < came {
		t.Errorf("%d of %d pets never fought their creature", came-fought, came)
	}
}
