package ground

import (
	"math"
	"math/rand"
	"os"
	"testing"
	"time"
)

// Sight meets the game's collision from either side: a wall of the terrain, a
// box placed on it (a house, a rock), the terrain's floor from above and from
// beneath and a ceiling. The walk's test (Wall) lets the same lines through a
// wall's back and a floor's underside, the control that sight is not the walk.
func TestSightMeetsCollisionFromEitherSide(t *testing.T) {
	dir := t.TempDir()
	flat := func(float32, float32) float32 { return 50 }
	over := func(float32, float32) float32 { return 70 }
	wall := []Vertex{{2025, 49, 2010}, {2025, 60, 2010}, {2025, 49, 2040}, {2025, 60, 2040}}
	writeWorld(t, dir, 0, []Zone{{Strips: [][]Vertex{quad(2000, 2000, 2100, 2100, flat), wall, quad(2060, 2060, 2080, 2080, over)}}})
	writeWorld(t, dir, 2, []Zone{{Strips: [][]Vertex{quad(0, 0, 100, 100, flat)}}})
	writeWalls(t, dir, 0, []Buffer{box()}, []WallZone{{Placements: []Placement{placedAt(0, 2, 0, 2010, 52, 2070)}}})
	g, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	for _, c := range []struct {
		what                   string
		world                  uint8
		x0, y0, z0, x1, y1, z1 float32
		sees                   bool
	}{
		{"in the open", 0, 2004, 51, 2005, 2090, 51, 2005, true},
		{"through the wall's face", 0, 2020, 51, 2020, 2030, 51, 2020, false},
		{"through the wall from behind", 0, 2030, 51, 2020, 2020, 51, 2020, false},
		{"past the wall's end", 0, 2020, 51, 2005, 2030, 51, 2005, true},
		{"over the wall's top", 0, 2020, 61, 2020, 2030, 61, 2020, true},
		{"short of the wall", 0, 2020, 51, 2020, 2024, 51, 2020, true},
		{"through the box", 0, 2005, 52, 2070, 2015, 52, 2070, false},
		{"through the box the other way", 0, 2015, 52, 2070, 2005, 52, 2070, false},
		{"past the box", 0, 2005, 52, 2075, 2015, 52, 2075, true},
		{"over the box", 0, 2005, 56, 2070, 2015, 56, 2070, true},
		{"down through the floor", 0, 2010, 55, 2015, 2010, 45, 2015, false},
		{"up through the floor", 0, 2010, 45, 2015, 2010, 55, 2015, false},
		{"up through a ceiling", 0, 2070, 60, 2070, 2070, 80, 2070, false},
		{"down through a ceiling", 0, 2070, 80, 2070, 2070, 60, 2070, false},
		{"beneath the ceiling", 0, 2065, 60, 2065, 2075, 60, 2075, true},
		{"a world with no walls file", 2, 10, 51, 10, 90, 51, 90, true},
		{"a world with no ground file", 9, 10, 51, 10, 90, 51, 90, true},
	} {
		if got := g.Sees(c.world, c.x0, c.y0, c.z0, c.x1, c.y1, c.z1); got != c.sees {
			t.Errorf("%s: sees %v, want %v", c.what, got, c.sees)
		}
	}
	if g.Wall(0, 2030, 51, 2020, 2020, 51, 2020) {
		t.Error("the control: the walk's test lets a way through a wall's back pass")
	}
}

// boxSees is Sees looking at everything filed in the box round the line, as
// it did until 2026-12-27: the answer Sees has to give.
func boxSees(g *Ground, worldN uint8, a, b Vertex) bool {
	lo, hi := lowest(a, b), highest(a, b)
	if w := g.worldAt[worldN]; w != nil {
		for _, zi := range w.index.near(lo.X, lo.Z, hi.X, hi.Z) {
			i, e := int(zi), w.entries[zi]
			if e.verts == 0 || hi.X < e.minX || lo.X > e.maxX || hi.Z < e.minZ || lo.Z > e.maxZ {
				continue
			}
			z, err := g.zone(w, i)
			if err != nil {
				continue
			}
			for _, part := range []struct {
				g   *triGrid
				tri func(int32) tri
			}{{&z.floors, z.tri}, {&z.wallGrid, z.wall}} {
				for cx := z.cellX(part.g, lo.X); cx <= z.cellX(part.g, hi.X); cx++ {
					for cz := z.cellZ(part.g, lo.Z); cz <= z.cellZ(part.g, hi.Z); cz++ {
						c := cx*part.g.nz + cz
						for _, ti := range part.g.cells[part.g.offsets[c]:part.g.offsets[c+1]] {
							if t := part.tri(ti); meets(a, b, t[0], t[1], t[2]) {
								return false
							}
						}
					}
				}
			}
		}
	}
	if w := g.wallsAt[worldN]; w != nil {
		for _, zi := range w.index.near(lo.X, lo.Z, hi.X, hi.Z) {
			i, e := int(zi), w.zones[zi]
			if e.count == 0 || !overlaps(lo, hi, e.lo, e.hi) {
				continue
			}
			z, err := g.wallsZone(w, i)
			if err != nil {
				continue
			}
			x0, x1, z0, z1 := z.span(lo, hi)
			for cx := x0; cx <= x1; cx++ {
				for cz := z0; cz <= z1; cz++ {
					c := cx*z.nz + cz
					for _, k := range z.cells[z.offsets[c]:z.offsets[c+1]] {
						p := &z.places[k]
						if !overlaps(lo, hi, p.lo, p.hi) {
							continue
						}
						if buf, err := w.buffer(p.buf); err == nil && p.meets(buf, a, b) {
							return false
						}
					}
				}
			}
		}
	}
	return true
}

// Sight follows its line through the cells of the ground, whichever way it
// runs, and finds what a look at the whole box round it finds: hills, steep
// faces and boxes over four zones, lines of every length, some along an axis,
// some from a cell's very edge, some from beyond the world.
func TestSightFindsAlongItsLineWhatItsBoxHolds(t *testing.T) {
	r := rand.New(rand.NewSource(1227))
	dir := t.TempDir()
	const half = 200 // a zone's side
	hill := func(x, z float32) float32 {
		return 50 + 9*float32(math.Sin(float64(x)/23)) + 9*float32(math.Cos(float64(z)/31))
	}
	var zones []Zone
	var walls []WallZone
	for q := 0; q < 4; q++ {
		x0, z0 := float32(2000+half*(q%2)), float32(2000+half*(q/2))
		var strips [][]Vertex
		for x := x0; x < x0+half; x += 10 {
			for z := z0; z < z0+half; z += 10 {
				strips = append(strips, quad(x, z, x+10, z+10, hill))
			}
		}
		var placed []Placement
		for n := 0; n < 14; n++ {
			x, z := x0+20+r.Float32()*(half-40), z0+20+r.Float32()*(half-40)
			if n%3 == 0 { // a steep face of the terrain
				dx, dz := r.Float32()*24-12, r.Float32()*24-12
				strips = append(strips, []Vertex{{x, 40, z}, {x, 75, z}, {x + dx, 40, z + dz}, {x + dx, 75, z + dz}})
			} else {
				placed = append(placed, placedAt(0, 1+r.Float32()*5, r.Float32()*3, x, hill(x, z)+1, z))
			}
		}
		zones = append(zones, Zone{Strips: strips})
		walls = append(walls, WallZone{Placements: placed})
	}
	writeWorld(t, dir, 0, zones)
	writeWalls(t, dir, 0, []Buffer{box()}, walls)
	g, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	place := func() Vertex {
		x, z := 1950+r.Float32()*500, 1950+r.Float32()*500 // the world is 2000 to 2400: some lie past it
		switch r.Intn(6) {
		case 0: // a cell's edge
			x = float32(int(x/8) * 8)
		case 1:
			z = float32(int(z/8) * 8)
		}
		return Vertex{x, hill(x, z) + 0.3 + r.Float32()*9, z}
	}
	seen, hidden := 0, 0
	for n := 0; n < 30000; n++ {
		a, b := place(), place()
		switch n % 5 {
		case 0: // near
			b.X, b.Z = a.X+r.Float32()*30-15, a.Z+r.Float32()*30-15
		case 1: // along an axis
			b.X = a.X
		case 2:
			b.Z = a.Z
		}
		want := boxSees(g, 0, a, b)
		if got := g.Sees(0, a.X, a.Y, a.Z, b.X, b.Y, b.Z); got != want {
			t.Fatalf("line %d, %v to %v: sees %v, its box says %v", n, a, b, got, want)
		}
		if want {
			seen++
		} else {
			hidden++
		}
	}
	if seen < 3000 || hidden < 3000 { // the control: both answers were asked for
		t.Fatalf("%d seen and %d hidden: the lines prove nothing", seen, hidden)
	}
}

// The same on a real baked world (EQOA_GROUND_DIR, world 0), with what each
// way costs. Skipped without a baked ground: none is in this repository.
func TestSightOnARealWorld(t *testing.T) {
	dir := os.Getenv("EQOA_GROUND_DIR")
	if dir == "" {
		t.Skip("EQOA_GROUND_DIR names a baked ground")
	}
	g, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	r := rand.New(rand.NewSource(1227))
	w := g.worldAt[0]
	place := func(near *Vertex, within float32) Vertex {
		for {
			var x, z float32
			if near != nil {
				x, z = near.X+(r.Float32()*2-1)*within, near.Z+(r.Float32()*2-1)*within
			} else {
				e := w.entries[r.Intn(len(w.entries))]
				x, z = e.minX+r.Float32()*(e.maxX-e.minX), e.minZ+r.Float32()*(e.maxZ-e.minZ)
			}
			if s := g.Surfaces(0, x, z, -500, 2000); len(s) > 0 {
				return Vertex{x, s[r.Intn(len(s))].Y + 1.7, z}
			}
		}
	}
	for _, c := range []struct {
		name   string
		within float32
		lines  int
	}{{"to 20 off", 20, 40000}, {"to 60 off", 60, 20000}, {"to 500 off", 500, 3000}, {"anywhere", 0, 60}} {
		var old, now, worstOld, worst time.Duration
		seen := 0
		for n := 0; n < c.lines; n++ {
			a := place(nil, 0)
			var b Vertex
			if c.within > 0 {
				b = place(&a, c.within)
			} else {
				b = place(nil, 0)
			}
			s0 := time.Now()
			got := g.Sees(0, a.X, a.Y, a.Z, b.X, b.Y, b.Z)
			s1 := time.Now()
			want := boxSees(g, 0, a, b)
			d0, d1 := s1.Sub(s0), time.Since(s1)
			now, old, worst, worstOld = now+d0, old+d1, max(worst, d0), max(worstOld, d1)
			if got != want {
				t.Errorf("%s: %v to %v: sees %v, its box says %v", c.name, a, b, got, want)
			}
			if got {
				seen++
			}
		}
		n := time.Duration(c.lines)
		t.Logf("%-10s %6d lines, %5d seen: the line %v each (%v at most), its box %v (%v)", c.name, c.lines, seen, now/n, worst, old/n, worstOld)
	}
}
