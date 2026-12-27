package ground

import "math"

// What a body can be seen past (entity/sight.go): a creature notices a player,
// and an area spell reaches one, only with nothing between them. The walk's
// test (Wall, Crosses) takes a face only from its front, as VICollide stops a
// body, so a house's wall lets a way out of the room pass and the terrain's
// ceilings and floors count only one way; sight goes both ways, so it meets a
// face from either side, as Roof does. Everything the game has collision for
// counts: the terrain's floors, ceilings and steep faces, and anything placed
// on it (a house, a city's wall, a floor above, a rock, a tree's trunk).
// Plants have no collision on the console (the bake leaves the FloraSprites
// out), so a tree's leaves and the grass hide no one, and water is no surface.

// Sees reports the straight line from (x0, y0, z0) to (x1, y1, z1) in world
// meeting nothing of the game's collision; true where the world has neither
// file.
func (g *Ground) Sees(worldN uint8, x0, y0, z0, x1, y1, z1 float32) bool {
	a, b := Vertex{x0, y0, z0}, Vertex{x1, y1, z1}
	return !g.terrainMeets(worldN, a, b) && !g.placedMeets(worldN, a, b)
}

// A long line is followed, not boxed: the box round a line from one end of
// Tunaria to the other holds most of the world, and a resurrection cast on a
// party member who lay thousands of units off looked at all of it, 33 to 104
// ms under the world's lock (2026-12-27, the live server's log). So each grid
// is walked column by column, and in a column only the cells the line itself
// passes over (rows): what it meets is filed in one of them, and nothing
// else can be met.

// sightSlack widens the stretch a line is looked for in: a corner rounded to
// the other side of a cell's edge is still tried. Far more than a float32's
// step at a world's coordinates (0.002 at 25,000).
const sightSlack = 0.05

// rows is the stretch in z, low end first, of the line from a to b over the
// strip x0..x1, widened by sightSlack on every side; ok is false for a line
// with no part over the strip.
func rows(a, b Vertex, x0, x1 float32) (z0, z1 float32, ok bool) {
	ax, az := float64(a.X), float64(a.Z)
	dx, dz := float64(b.X)-ax, float64(b.Z)-az
	lo, hi := float64(x0)-sightSlack, float64(x1)+sightSlack
	from, to := 0.0, 1.0
	if dx == 0 {
		if ax < lo || ax > hi {
			return 0, 0, false
		}
	} else {
		p, q := (lo-ax)/dx, (hi-ax)/dx
		from, to = max(from, min(p, q)), min(to, max(p, q))
		if from > to {
			return 0, 0, false
		}
	}
	p, q := az+from*dz, az+to*dz
	return float32(min(p, q) - sightSlack), float32(max(p, q) + sightSlack), true
}

// overBox reports the line from a to b passing over the box x0..x1, z0..z1,
// its heights aside, sightSlack to spare.
func overBox(a, b Vertex, x0, z0, x1, z1 float32) bool {
	r0, r1, ok := rows(a, b, x0, x1)
	return ok && r0 <= z1 && r1 >= z0
}

// edges is a grid's column cx of nx, each side wide from minX, as the strip
// whose coordinates it holds: the first and the last hold what lies past the
// grid's edge as well (cellX).
func edges(minX, side float32, cx, nx int) (x0, x1 float32) {
	x0, x1 = minX+float32(cx)*side, minX+float32(cx+1)*side
	if cx == 0 {
		x0 = float32(math.Inf(-1))
	}
	if cx == nx-1 {
		x1 = float32(math.Inf(1))
	}
	return x0, x1
}

// along is every zone whose bounds the line from a to b may pass over, each
// once, those near a first (near, for a line and not a box): the cell's own
// list for a line in one cell (not to be changed), else a new one.
func (ix *zoneIndex) along(a, b Vertex) []int32 {
	if ix.nx == 0 {
		return nil
	}
	cx, last, step := ix.cellX(a.X), ix.cellX(b.X), 1
	if cx > last {
		step = -1
	}
	if cx == last && ix.cellZ(a.Z) == ix.cellZ(b.Z) {
		return ix.cells[cx*ix.nz+ix.cellZ(a.Z)]
	}
	var out []int32
	for ; cx != last+step; cx += step {
		x0, x1 := edges(ix.minX, zoneIndexCell, cx, ix.nx)
		r0, r1, ok := rows(a, b, x0, x1)
		if !ok {
			continue
		}
		for cz := ix.cellZ(r0); cz <= ix.cellZ(r1); cz++ {
		next:
			for _, i := range ix.cells[cx*ix.nz+cz] {
				for _, o := range out {
					if o == i {
						continue next
					}
				}
				out = append(out, i)
			}
		}
	}
	return out
}

// terrainMeets is whether the line from a to b meets a triangle of the
// terrain, its floors and ceilings or its steep faces, from either side.
func (g *Ground) terrainMeets(worldN uint8, a, b Vertex) bool {
	w := g.worldAt[worldN]
	if w == nil {
		return false
	}
	lo, hi := lowest(a, b), highest(a, b)
	for _, zi := range w.index.along(a, b) {
		i, e := int(zi), w.entries[zi]
		if e.verts == 0 || hi.X < e.minX || lo.X > e.maxX || hi.Z < e.minZ || lo.Z > e.maxZ ||
			!overBox(a, b, e.minX, e.minZ, e.maxX, e.maxZ) {
			continue
		}
		zg, err := g.zone(w, i)
		if err != nil {
			continue
		}
		if zg.gridMeets(&zg.floors, zg.tri, lo, hi, a, b) || zg.gridMeets(&zg.wallGrid, zg.wall, lo, hi, a, b) {
			return true
		}
	}
	return false
}

// gridMeets is whether the line from a to b, within the box lo..hi, meets a
// triangle of one of the zone's grids.
func (z *zoneGrid) gridMeets(g *triGrid, tri func(int32) tri, lo, hi, a, b Vertex) bool {
	x0, x1, z0, z1 := z.cellX(g, lo.X), z.cellX(g, hi.X), z.cellZ(g, lo.Z), z.cellZ(g, hi.Z)
	for cx := x0; cx <= x1; cx++ {
		c0, c1 := z0, z1
		if x0 != x1 && z0 != z1 { // one row or one column of cells is the line's own already
			from, to := edges(z.minX, g.side, int(cx), int(g.nx))
			r0, r1, ok := rows(a, b, from, to)
			if !ok {
				continue
			}
			c0, c1 = max(z0, z.cellZ(g, r0)), min(z1, z.cellZ(g, r1))
		}
		for cz := c0; cz <= c1; cz++ {
			c := cx*g.nz + cz
			for _, ti := range g.cells[g.offsets[c]:g.offsets[c+1]] {
				t := tri(ti)
				if meets(a, b, t[0], t[1], t[2]) {
					return true
				}
			}
		}
	}
	return false
}

// placedMeets is whether the line from a to b meets a face of anything
// placed on the terrain, from either side.
func (g *Ground) placedMeets(worldN uint8, a, b Vertex) bool {
	w := g.wallsAt[worldN]
	if w == nil {
		return false
	}
	lo, hi := lowest(a, b), highest(a, b)
	for _, zi := range w.index.along(a, b) {
		i, e := int(zi), w.zones[zi]
		if e.count == 0 || !overlaps(lo, hi, e.lo, e.hi) || !overBox(a, b, e.lo.X, e.lo.Z, e.hi.X, e.hi.Z) {
			continue
		}
		z, err := g.wallsZone(w, i)
		if err != nil {
			continue
		}
		x0, x1, z0, z1 := z.span(lo, hi)
		for cx := x0; cx <= x1; cx++ {
			c0, c1 := z0, z1
			if x0 != x1 && z0 != z1 {
				from, to := edges(z.minX, placeCell, int(cx), int(z.nx))
				r0, r1, ok := rows(a, b, from, to)
				if !ok {
					continue
				}
				_, _, n0, n1 := z.span(Vertex{Z: r0}, Vertex{Z: r1})
				c0, c1 = max(z0, n0), min(z1, n1)
			}
			for cz := c0; cz <= c1; cz++ {
				c := cx*z.nz + cz
				for _, k := range z.cells[z.offsets[c]:z.offsets[c+1]] {
					p := &z.places[k]
					if !overlaps(lo, hi, p.lo, p.hi) || !overBox(a, b, p.lo.X, p.lo.Z, p.hi.X, p.hi.Z) {
						continue
					}
					buf, err := w.buffer(p.buf)
					if err != nil {
						continue
					}
					if p.meets(buf, a, b) {
						return true
					}
				}
			}
		}
	}
	return false
}
