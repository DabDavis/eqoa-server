package entity

// Everything near any of many players: one walk down the spatial index with all
// of them, rather than a query for each (the wander's look, every ten ticks: a
// town's crowd was gone over once a player in it). A player drops out of the
// list on the way down where its circle does not reach, and one whose circle
// holds a whole node answers for every other of its place from there on, so a
// leaf is left with a player or two to ask of, however many stand about.

// nearPoint is a player as the walk asks of it: where it is, and its place, the
// same for two whose creatures are the same (nearPlaceOf).
type nearPoint struct {
	x, z  float32
	place uint64
	p     *Player
}

// nearPlaceOf numbers a player's place: npcSharesLocked answers any two of one
// number alike.
func nearPlaceOf(p *Player) uint64 {
	if !Instanced(p.World) {
		return uint64(p.World)
	}
	return 1<<40 | uint64(p.instanceKey())<<8 | uint64(p.World)
}

// nearLeaf is a node of the index with entries to ask about: every point of it
// is within the radius of each of whole, one a place, and some of it may be
// within that of each of some. at is its first entry's number among them all.
type nearLeaf struct {
	entries     []qtEntry
	whole, some []nearPoint
	at          int
}

// nearSearch is such a walk: its leaves in the index's own order (radiusMatches'),
// how many entries they have together, and its room kept for the next.
type nearSearch struct {
	r2     float32
	pts    []nearPoint
	leaves []nearLeaf
	total  int
}

// find walks qt for what is within r of the points.
func (s *nearSearch) find(qt *QuadTree, points []nearPoint, r float32) {
	s.r2, s.pts, s.leaves, s.total = r*r, s.pts[:0], s.leaves[:0], 0
	s.walk(qt, nil, points)
}

// forget lets go of the players and the entries it found, its room kept.
func (s *nearSearch) forget() {
	clear(s.pts)
	clear(s.leaves)
	s.pts, s.leaves, s.total = s.pts[:0], s.leaves[:0], 0
}

func (s *nearSearch) walk(qt *QuadTree, whole, some []nearPoint) {
	if !qt.divided && len(qt.entries) == 0 {
		return
	}
	at := len(s.pts)
	s.pts = append(s.pts, whole...)
	for i := range some {
		if q := &some[i]; qt.bounds.farthest2(q.x, q.z) <= s.r2 && !hasPlace(s.pts[at:], q.place) {
			s.pts = append(s.pts, *q)
		}
	}
	whole = s.pts[at:len(s.pts):len(s.pts)]
	mid := len(s.pts)
	for i := range some {
		if q := &some[i]; qt.bounds.nearest2(q.x, q.z) <= s.r2 && !hasPlace(whole, q.place) {
			s.pts = append(s.pts, *q)
		}
	}
	some = s.pts[mid:len(s.pts):len(s.pts)]
	if len(whole)+len(some) == 0 {
		return
	}
	if len(qt.entries) > 0 {
		s.leaves = append(s.leaves, nearLeaf{qt.entries, whole, some, s.total})
		s.total += len(qt.entries)
	}
	if qt.divided {
		s.walk(qt.northwest, whole, some)
		s.walk(qt.northeast, whole, some)
		s.walk(qt.southwest, whole, some)
		s.walk(qt.southeast, whole, some)
	}
}

func hasPlace(pts []nearPoint, place uint64) bool {
	for i := range pts {
		if pts[i].place == place {
			return true
		}
	}
	return false
}

// sharesNearLocked reports a player of the leaf's within the search's radius of
// entry i, npc's, who shares its place. Must be called with the lock held.
func (l *nearLeaf) sharesNearLocked(w *World, i int, npc *NPC, r2 float32) bool {
	for k := range l.whole {
		if w.npcSharesLocked(npc, l.whole[k].p) {
			return true
		}
	}
	e := &l.entries[i]
	for k := range l.some {
		q := &l.some[k]
		if dx, dz := e.X-q.x, e.Y-q.z; dx*dx+dz*dz <= r2 && w.npcSharesLocked(npc, q.p) {
			return true
		}
	}
	return false
}

// nearest2 and farthest2 are the squares of how far (x, y) is from the nearest
// and the farthest point of b.
func (b *Bounds) nearest2(x, y float32) float32 {
	dx, dy := max(b.X-x, x-(b.X+b.Width), 0), max(b.Y-y, y-(b.Y+b.Height), 0)
	return dx*dx + dy*dy
}

func (b *Bounds) farthest2(x, y float32) float32 {
	dx, dy := max(x-b.X, b.X+b.Width-x), max(y-b.Y, b.Y+b.Height-y)
	return dx*dx + dy*dy
}
