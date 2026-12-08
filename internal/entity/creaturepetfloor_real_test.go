package entity

import (
	"os"
	"testing"
	"time"

	"github.com/eqoa/server/internal/ground"
)

// Heirloom petition 4284 on the real ground (EQOA_GROUND_DIR): a creature set down beside an owner standing on
// something placed on the terrain stands on that, not on the terrain under it. Ambassador Do`Nerua's tower floor
// (Stand 57.37, the terrain's Floor 54.16) and a spiritfeather aviak's tree platform (166.74 over 149.41). The
// control: a froglok yun shaman on the terrain keeps the terrain's floor.
func TestRealPetsStandOnTheirOwnersPlacedFloor(t *testing.T) {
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
		name          string
		x, y, z, want float32
	}{
		{"Ambassador Do`Nerua on his tower's floor", 13563.2, 57.4, 14750.8, 57.37},
		{"a spiritfeather aviak on its platform", 15169, 166.6, 7146, 166.74},
		{"the control: a froglok yun shaman on the terrain", 24636, -16, 28952, -16},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, owner, _, _ := creaturePetsWorld(t)
			w.mu.Lock()
			owner.X, owner.Y, owner.Z = c.x, c.y, c.z
			owner.SpawnX, owner.SpawnY, owner.SpawnZ = c.x, c.y, c.z
			w.mu.Unlock()
			w.SpatialIndex.Insert(owner.ServerID, owner.X, owner.Z)
			w.SetGround(g)
			w.sweepCreaturePets(time.Now())
			pets := w.creaturePetsOf(owner)
			if len(pets) != 1 {
				t.Fatalf("pets: %d", len(pets))
			}
			p := pets[0]
			if p.Y < c.want-0.5 || p.Y > c.want+0.5 {
				t.Errorf("its pet stands at %.2f (%.2f off it), want its owner's floor %.2f", p.Y, distXZ(p.X, p.Z, owner.X, owner.Z), c.want)
			}
		})
	}
}
