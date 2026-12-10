package ground

import "fmt"

// PreviewTriangles reads terrain and placed collision in a bounded region for offline
// camera authoring. It never runs on a game tick or changes the world's collision.
func (g *Ground) PreviewTriangles(worldN uint8, lo, hi Vertex, limit int) ([][3]Vertex, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	var mesh [][3]Vertex
	add := func(a, b, c Vertex) bool {
		if overlaps(lo, hi, lowest(a, lowest(b, c)), highest(a, highest(b, c))) {
			mesh = append(mesh, [3]Vertex{a, b, c})
		}
		return len(mesh) <= limit
	}
	tooLarge := fmt.Errorf("camera preview exceeds %d triangles; use the editor without -ground for this route", limit)
	if w := g.worldAt[worldN]; w != nil {
		for _, i := range w.terrainIndexLocked().near(lo.X, lo.Z, hi.X, hi.Z) {
			z, err := g.zoneLocked(w, int(i))
			if err != nil {
				return nil, err
			}
			for j := range z.tris {
				t := z.tri(int32(j))
				if !add(t[0], t[1], t[2]) {
					return nil, tooLarge
				}
			}
			for j := range z.walls {
				t := z.wall(int32(j))
				if !add(t[0], t[1], t[2]) {
					return nil, tooLarge
				}
			}
		}
	}
	if w := g.wallsAt[worldN]; w != nil {
		for _, i := range w.wallsIndexLocked().near(lo.X, lo.Z, hi.X, hi.Z) {
			zone, err := g.wallZoneLocked(w, int(i))
			if err != nil {
				return nil, err
			}
			for _, p := range zone.places {
				if !overlaps(lo, hi, p.lo, p.hi) {
					continue
				}
				m, ok := inverse(&p.inv)
				if !ok {
					continue
				}
				buf, err := w.buffer(p.buf)
				if err != nil {
					return nil, err
				}
				for _, s := range buf.strips {
					a, b := placedBounds(&m, s.lo, s.hi)
					if !overlaps(lo, hi, a, b) {
						continue
					}
					verts := buf.verts[s.first : s.first+s.n]
					for j := 0; j+2 < len(verts); j++ {
						a, b, c := stripTri(verts, j)
						if !add(apply(&m, a), apply(&m, b), apply(&m, c)) {
							return nil, tooLarge
						}
					}
				}
			}
		}
	}
	return mesh, nil
}
