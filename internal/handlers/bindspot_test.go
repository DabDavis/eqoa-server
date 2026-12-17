package handlers

import (
	"math"
	"testing"

	"github.com/eqoa/server/internal/entity"
)

// ledge is a platform at 62 up to x = 101.2, the ground at 54 past it.
type ledge struct{}

func (ledge) Floor(_ uint8, x, y, z float32) (float32, bool) { return 54, true }
func (ledge) Stand(_ uint8, x, y, z float32) (float32, bool, bool, bool) {
	if x <= 101.2 {
		return 62, true, false, true
	}
	return 54, false, false, true
}

// A bind point lies on its spiritmaster's own floor (petition 4847): nearer
// him where the spot in front is past his platform's edge; as ever where it
// is not, and where no floors are known.
func TestABindPointIsOnItsSpiritmastersFloor(t *testing.T) {
	for _, c := range []struct {
		name   string
		x      float32
		ground bool
		want   float32
	}{
		{"past the edge", 100, true, 100.75},
		{"well inside", 90, true, 93},
		{"no floors known", 100, false, 103},
	} {
		w := entity.NewWorld()
		if c.ground {
			w.SetGround(ledge{})
		}
		b := bindSpot(w, &entity.NPC{Name: "Spiritmaster Zarg", World: 1, SpawnX: c.x, SpawnY: 62, SpawnZ: 50, SpawnFacing: math.Pi / 2})
		if math.Abs(float64(b.X-c.want)) > 0.01 || b.Y != 62 || math.Abs(float64(b.Z-50)) > 0.01 {
			t.Errorf("%s: bound at (%.2f, %.2f, %.2f), want x %.2f", c.name, b.X, b.Y, b.Z, c.want)
		}
	}
}
