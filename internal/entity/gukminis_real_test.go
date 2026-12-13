package entity

import (
	"math"
	"os"
	"testing"

	"github.com/eqoa/server/internal/ground"
)

// EQOA_GROUND_DIR is cmd/groundbake's output for world 14. These exercise
// the actual collision and liquid queries, without a server database.
func TestGukMiniRealFloor(t *testing.T) {
	dir := os.Getenv("EQOA_GROUND_DIR")
	if dir == "" {
		t.Skip("set EQOA_GROUND_DIR to baked world 14")
	}
	g, err := ground.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	env, err := ground.OpenEnv(dir)
	if err != nil {
		t.Fatal(err)
	}
	r := fightMini(t, mugwerpRow, 2)
	w := r.w
	w.SetGround(g)
	w.SetEnv(env)
	r.move(r.b, gukSpot{25038.9, 41.2031, 29302.5})
	r.at(0, npcSpot(r.b))
	r.at(1, npcSpot(r.b))
	r.next()
	for key, x := range map[string]float32{"west": 25036, "east": 25042} {
		m := r.f.Marks[key]
		if m == nil || m.Spot.X != x || m.Spot.Z != 29306 || w.waterAtLocked(14, x, m.Spot.Y+.1, 29306) {
			t.Errorf("%s not dry or accessible at %v: %+v", key, x, m)
		}
	}
	a := miniByRow(t, w, r.in, ambassadorRow)
	r.move(a, gukSpot{24635.1, -14, 29005.8})
	left, right, ok := w.gukPairLocked(a, gukSpot{24632, -13.88, 29003}, gukSpot{24637, -14.73, 29003})
	if !ok || left.X != 24632 || right.X != 24637 {
		t.Errorf("seal sites %+v %+v: %v", left, right, ok)
	}
	p := gukSpot{24632, -11, 28976.5}
	s := w.nearGukSpotLocked(p, 0, 2.5)
	if d := s.distance(p); d < 1 || d > 3 || !w.gukNearLocked(p, s, 3) {
		t.Errorf("cure unreachable: %+v", s)
	}
	mask := gukSpot{24931.3, -9, 28939.6}
	if h, ok := w.waterSurfaceLocked(14, mask.X, mask.Y+.1, mask.Z, mask.Y); !ok || w.gukDrawHeightLocked(r.b, mask) < h {
		t.Errorf("mask below slime: %v %v", h, ok)
	}
	if w.gukNearLocked(gukSpot{24748.4, 10, 29344.1}, gukSpot{24740.9, 10, 29343.8}, 10) {
		t.Error("captain reaches through invoker's wall")
	}
	bite := &gukMini{gukPull: &gukPull{Origin: gukSpot{24785, -11, 28772.4}}}
	reachable := 0
	for i := 0; i < 16; i++ {
		bite.Heading = float32(i) * math.Pi / 8
		if site, ok := w.tailRingLocked(bite); ok {
			reachable++
			if absf(site.distance(bite.Origin)-3) > .01 {
				t.Errorf("wrong tail distance: %+v", site)
			}
		}
	}
	t.Logf("tail ring fits at spawn for %d/16 directions", reachable)
	if reachable == 0 {
		t.Fatal("no reachable tail position")
	}
}
