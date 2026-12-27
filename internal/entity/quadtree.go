package entity

const (
	// MaxEntitiesPerNode before splitting.
	MaxEntitiesPerNode = 16
	// MinNodeSize is the minimum node dimension.
	MinNodeSize = 100.0
)

// Bounds represents a rectangular region.
type Bounds struct {
	X, Y          float32 // Top-left corner
	Width, Height float32
}

// Contains returns whether a point is inside the bounds.
func (b *Bounds) Contains(x, y float32) bool {
	return x >= b.X && x < b.X+b.Width &&
		y >= b.Y && y < b.Y+b.Height
}

// Intersects returns whether two bounds overlap.
func (b *Bounds) Intersects(other *Bounds) bool {
	return !(b.X+b.Width < other.X ||
		other.X+other.Width < b.X ||
		b.Y+b.Height < other.Y ||
		other.Y+other.Height < b.Y)
}

// qtEntry stores an entity alongside its position in the tree.
type qtEntry struct {
	ID   EntityID
	X, Y float32
}

// QuadTree is a spatial index for entities.
// All methods are unsynchronized — call only while holding the world lock.
type QuadTree struct {
	bounds  Bounds
	entries []qtEntry
	divided bool
	changes uint64 // how often anything was put in, taken out or moved (nearbyLocked)

	northwest *QuadTree
	northeast *QuadTree
	southwest *QuadTree
	southeast *QuadTree
}

// NewQuadTree creates a new quadtree with the given bounds.
func NewQuadTree(bounds Bounds) *QuadTree {
	return &QuadTree{
		bounds:  bounds,
		entries: make([]qtEntry, 0, MaxEntitiesPerNode),
	}
}

// Insert adds an entity at the given position.
func (qt *QuadTree) Insert(id EntityID, x, y float32) bool {
	qt.changes++
	if !qt.bounds.Contains(x, y) {
		return false
	}

	if !qt.divided {
		if len(qt.entries) < MaxEntitiesPerNode {
			qt.entries = append(qt.entries, qtEntry{ID: id, X: x, Y: y})
			return true
		}

		if qt.bounds.Width/2 < MinNodeSize {
			qt.entries = append(qt.entries, qtEntry{ID: id, X: x, Y: y})
			return true
		}

		qt.subdivide()
	}

	if qt.northwest.Insert(id, x, y) {
		return true
	}
	if qt.northeast.Insert(id, x, y) {
		return true
	}
	if qt.southwest.Insert(id, x, y) {
		return true
	}
	if qt.southeast.Insert(id, x, y) {
		return true
	}

	return false
}

// subdivide splits this node into four children.
func (qt *QuadTree) subdivide() {
	halfWidth := qt.bounds.Width / 2
	halfHeight := qt.bounds.Height / 2
	x := qt.bounds.X
	y := qt.bounds.Y

	qt.northwest = NewQuadTree(Bounds{X: x, Y: y, Width: halfWidth, Height: halfHeight})
	qt.northeast = NewQuadTree(Bounds{X: x + halfWidth, Y: y, Width: halfWidth, Height: halfHeight})
	qt.southwest = NewQuadTree(Bounds{X: x, Y: y + halfHeight, Width: halfWidth, Height: halfHeight})
	qt.southeast = NewQuadTree(Bounds{X: x + halfWidth, Y: y + halfHeight, Width: halfWidth, Height: halfHeight})

	qt.divided = true

	for _, entry := range qt.entries {
		qt.northwest.Insert(entry.ID, entry.X, entry.Y)
		qt.northeast.Insert(entry.ID, entry.X, entry.Y)
		qt.southwest.Insert(entry.ID, entry.X, entry.Y)
		qt.southeast.Insert(entry.ID, entry.X, entry.Y)
	}
	qt.entries = nil
}

// Remove removes an entity from the quadtree using its last known position.
func (qt *QuadTree) Remove(id EntityID, x, y float32) bool {
	qt.changes++
	if !qt.bounds.Contains(x, y) {
		return false
	}

	for i, entry := range qt.entries {
		if entry.ID == id {
			qt.entries = append(qt.entries[:i], qt.entries[i+1:]...)
			return true
		}
	}

	if qt.divided {
		if qt.northwest.Remove(id, x, y) {
			return true
		}
		if qt.northeast.Remove(id, x, y) {
			return true
		}
		if qt.southwest.Remove(id, x, y) {
			return true
		}
		if qt.southeast.Remove(id, x, y) {
			return true
		}
	}

	return false
}

// Update moves an entity from its old position to a new position.
func (qt *QuadTree) Update(id EntityID, oldX, oldY, newX, newY float32) bool {
	qt.changes++
	if qt.bounds.Contains(oldX, oldY) && qt.bounds.Contains(newX, newY) {
		if qt.divided {
			// a step within one leaf (most of a walk's: a leaf is 100 units
			// at the least): what Remove and Insert would do there, the
			// entry taken out and put at the leaf's end, without the two
			// descents (a profile of the Live shard, 2026-11-20: an eighth
			// of the creatures' wandering)
			if leaf, i := qt.findStep(id, oldX, oldY, newX, newY); leaf != nil {
				leaf.stepEntry(i, newX, newY)
				return true
			}
			qt.Remove(id, oldX, oldY)
			return qt.Insert(id, newX, newY)
		}
		// Same leaf node — just update the stored position.
		for i := range qt.entries {
			if qt.entries[i].ID == id {
				qt.entries[i].X = newX
				qt.entries[i].Y = newY
				return true
			}
		}
		return true
	}

	qt.Remove(id, oldX, oldY)
	return qt.Insert(id, newX, newY)
}

// findStep is where an entity that steps within one leaf is kept: the leaf and
// its entry's place there; nil for a step out of its leaf, one not found where
// it was, and in a tree never divided, whose entries Update moves where they
// stand. It only reads the tree, so that a worker may find a creature's while
// others do (roam.go's roamTurnLocked).
func (qt *QuadTree) findStep(id EntityID, oldX, oldY, newX, newY float32) (*QuadTree, int) {
	if !qt.divided {
		return nil, 0
	}
	// the new place is asked of the leaf alone, not of the tree again: the
	// bounds halve exactly, so no other leaf has a point this one contains
	leaf := qt.leafOf(oldX, oldY)
	if leaf == nil || !leaf.bounds.Contains(newX, newY) {
		return nil, 0
	}
	for i := range leaf.entries {
		if leaf.entries[i].ID == id {
			return leaf, i
		}
	}
	return nil, 0
}

// stepEntry moves a leaf's entry i, taken out and put at the leaf's end.
func (leaf *QuadTree) stepEntry(i int, x, y float32) {
	e := leaf.entries
	id := e[i].ID
	copy(e[i:], e[i+1:])
	e[len(e)-1] = qtEntry{ID: id, X: x, Y: y}
}

// updateFound is Update for an entity findStep found in leaf at i, whatever
// others were moved since; false when it is not to be found there any more (the
// leaf was split): Update is to be asked. An entry moves towards the front as
// those before it are taken out, never back but by its own step.
func (qt *QuadTree) updateFound(leaf *QuadTree, i int, id EntityID, newX, newY float32) bool {
	for i = min(i, len(leaf.entries)-1); i >= 0; i-- {
		if leaf.entries[i].ID == id {
			qt.changes++
			leaf.stepEntry(i, newX, newY)
			return true
		}
	}
	return false
}

// leafOf is the leaf a point is put in (Insert's descent: the first child
// that contains it), nil when none does.
func (qt *QuadTree) leafOf(x, y float32) *QuadTree {
	n := qt
	if !n.bounds.Contains(x, y) {
		return nil
	}
	for n.divided {
		switch {
		case n.northwest.bounds.Contains(x, y):
			n = n.northwest
		case n.northeast.bounds.Contains(x, y):
			n = n.northeast
		case n.southwest.bounds.Contains(x, y):
			n = n.southwest
		case n.southeast.bounds.Contains(x, y):
			n = n.southeast
		default:
			return nil
		}
	}
	return n
}

// Query returns all entity IDs within a rectangular region.
func (qt *QuadTree) Query(bounds Bounds) []EntityID {
	var result []EntityID
	qt.query(bounds, &result)
	return result
}

func (qt *QuadTree) query(bounds Bounds, result *[]EntityID) {
	if !qt.bounds.Intersects(&bounds) {
		return
	}

	for _, entry := range qt.entries {
		if bounds.Contains(entry.X, entry.Y) {
			*result = append(*result, entry.ID)
		}
	}

	if qt.divided {
		qt.northwest.query(bounds, result)
		qt.northeast.query(bounds, result)
		qt.southwest.query(bounds, result)
		qt.southeast.query(bounds, result)
	}
}

// QueryRadius returns all entity IDs within a radius of a point.
func (qt *QuadTree) QueryRadius(x, y, radius float32) []EntityID {
	return qt.appendRadius(nil, x, y, radius)
}

// nearMemo is a QueryRadius and its answer, right until the index changes.
type nearMemo struct {
	of      *QuadTree
	changes uint64
	x, z, r float32
	ids     []EntityID
}

// nearbyLocked is the spatial index's QueryRadius, the last one's answer again
// when it is asked the same with nothing moved since: a merc's turn asks who
// is round its owner up to five times, and its owner's other mercs the same.
// Must be called with the lock held to write; the answer is not to be written
// in (an append copies it).
func (w *World) nearbyLocked(x, z, r float32) []EntityID {
	qt, m := w.SpatialIndex, &w.nearLast
	if m.of != qt || m.changes != qt.changes || m.x != x || m.z != z || m.r != r {
		// a slice of its own: whoever walks the last one may still be at it
		*m = nearMemo{qt, qt.changes, x, z, r, qt.appendRadius(make([]EntityID, 0, len(m.ids)+8), x, z, r)}
	}
	return m.ids[:len(m.ids):len(m.ids)]
}

// appendRadius lets a pass reuse its result buffer across nearby players.
func (qt *QuadTree) appendRadius(dst []EntityID, x, y, radius float32) []EntityID {
	bounds := Bounds{
		X:      x - radius,
		Y:      y - radius,
		Width:  radius * 2,
		Height: radius * 2,
	}

	return qt.radiusMatches(dst, bounds, x, y, radius*radius)
}

func (qt *QuadTree) radiusMatches(dst []EntityID, bounds Bounds, x, y, radiusSq float32) []EntityID {
	if !qt.bounds.Intersects(&bounds) {
		return dst
	}

	for _, entry := range qt.entries {
		dx, dy := entry.X-x, entry.Y-y
		if bounds.Contains(entry.X, entry.Y) && dx*dx+dy*dy <= radiusSq {
			dst = append(dst, entry.ID)
		}
	}

	if qt.divided {
		dst = qt.northwest.radiusMatches(dst, bounds, x, y, radiusSq)
		dst = qt.northeast.radiusMatches(dst, bounds, x, y, radiusSq)
		dst = qt.southwest.radiusMatches(dst, bounds, x, y, radiusSq)
		dst = qt.southeast.radiusMatches(dst, bounds, x, y, radiusSq)
	}
	return dst
}

// Count returns the total number of entities.
func (qt *QuadTree) Count() int {
	count := len(qt.entries)
	if qt.divided {
		count += qt.northwest.Count()
		count += qt.northeast.Count()
		count += qt.southwest.Count()
		count += qt.southeast.Count()
	}
	return count
}

// Clear removes all entities from the quadtree.
func (qt *QuadTree) Clear() {
	qt.entries = qt.entries[:0]
	qt.divided = false
	qt.northwest = nil
	qt.northeast = nil
	qt.southwest = nil
	qt.southeast = nil
}
