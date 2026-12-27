package entity

import (
	"fmt"
	"math"
	"math/rand"
	"testing"
)

// updateAsBefore is QuadTree.Update as it was before its same-leaf step:
// Remove and Insert from the top whenever the tree is divided.
func updateAsBefore(qt *QuadTree, id EntityID, oldX, oldY, newX, newY float32) bool {
	if qt.bounds.Contains(oldX, oldY) && qt.bounds.Contains(newX, newY) {
		if qt.divided {
			qt.Remove(id, oldX, oldY)
			return qt.Insert(id, newX, newY)
		}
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

// dumpTree is every node's entries in order, the shape with them.
func dumpTree(qt *QuadTree) string {
	s := fmt.Sprintf("[%v %v", qt.bounds, qt.entries)
	if qt.divided {
		s += dumpTree(qt.northwest) + dumpTree(qt.northeast) + dumpTree(qt.southwest) + dumpTree(qt.southeast)
	}
	return s + "]"
}

// Update's same-leaf step leaves the tree as Remove and Insert did: the same
// nodes, each one's entries in the same order (the order QueryRadius answers
// in, which a view's ties are cut by), over walks, jumps, stacks of entities
// at one spot and steps off the tree's edge.
func TestQuadTreeUpdateAsRemoveInsert(t *testing.T) {
	rnd := rand.New(rand.NewSource(3))
	for round := 0; round < 200; round++ {
		b := Bounds{X: 0, Y: 0, Width: 3200, Height: 3200}
		a, c := NewQuadTree(b), NewQuadTree(b)
		n := 50 + rnd.Intn(400)
		xs, ys := make([]float32, n), make([]float32, n)
		for i := 0; i < n; i++ {
			if i > 0 && rnd.Intn(8) == 0 { // a stack at one spot
				xs[i], ys[i] = xs[i-1], ys[i-1]
			} else {
				xs[i], ys[i] = rnd.Float32()*3200, rnd.Float32()*3200
			}
			a.Insert(EntityID(i+1), xs[i], ys[i])
			c.Insert(EntityID(i+1), xs[i], ys[i])
		}
		for step := 0; step < 3000; step++ {
			i := rnd.Intn(n)
			var nx, ny float32
			switch rnd.Intn(10) {
			case 0: // a jump anywhere, now and then off the edge
				nx, ny = rnd.Float32()*3400-100, rnd.Float32()*3400-100
			case 1: // onto another's spot
				j := rnd.Intn(n)
				nx, ny = xs[j], ys[j]
			default: // a step
				nx, ny = xs[i]+rnd.Float32()*4-2, ys[i]+rnd.Float32()*4-2
			}
			ra := updateAsBefore(a, EntityID(i+1), xs[i], ys[i], nx, ny)
			rc := c.Update(EntityID(i+1), xs[i], ys[i], nx, ny)
			if ra != rc {
				t.Fatalf("round %d step %d: Update %v, before %v", round, step, rc, ra)
			}
			xs[i], ys[i] = nx, ny
		}
		if da, dc := dumpTree(a), dumpTree(c); da != dc {
			t.Fatalf("round %d: the trees differ", round)
		}
	}
}

// A turn's steps found first, all of them in the tree as it stood, and written
// after, one by one (roam.go's split wander), leave the tree Update leaves: over
// leaves that split under a step found before, entries whose place moved since,
// steps out of their leaf, off the edge and in a tree not yet divided.
func TestQuadTreeStepsFoundFirst(t *testing.T) {
	rnd := rand.New(rand.NewSource(5))
	type step struct {
		i      int
		nx, ny float32
		leaf   *QuadTree
		at     int
	}
	found, asked := 0, 0
	for round := 0; round < 300; round++ {
		b := Bounds{X: 0, Y: 0, Width: 3200, Height: 3200}
		a, c := NewQuadTree(b), NewQuadTree(b)
		n := 5 + rnd.Intn(400)
		xs, ys := make([]float32, n), make([]float32, n)
		for i := 0; i < n; i++ {
			if i > 0 && rnd.Intn(3) == 0 { // a camp round one spot, so that leaves split
				xs[i], ys[i] = min(xs[i-1]+rnd.Float32()*20, 3199), min(ys[i-1]+rnd.Float32()*20, 3199)
			} else {
				xs[i], ys[i] = rnd.Float32()*3200, rnd.Float32()*3200
			}
			a.Insert(EntityID(i+1), xs[i], ys[i])
			c.Insert(EntityID(i+1), xs[i], ys[i])
		}
		for turn := 0; turn < 40; turn++ {
			var steps []step
			for _, i := range rnd.Perm(n)[:1+rnd.Intn(n)] {
				s := step{i: i}
				switch rnd.Intn(12) {
				case 0:
					s.nx, s.ny = rnd.Float32()*3400-100, rnd.Float32()*3400-100
				case 1: // all to one place: its leaf splits under steps already found
					s.nx, s.ny = 1600+rnd.Float32()*190, 1600+rnd.Float32()*190
				default:
					s.nx, s.ny = xs[i]+rnd.Float32()*4-2, ys[i]+rnd.Float32()*4-2
				}
				s.leaf, s.at = c.findStep(EntityID(i+1), xs[i], ys[i], s.nx, s.ny)
				steps = append(steps, s)
			}
			for _, s := range steps {
				id := EntityID(s.i + 1)
				a.Update(id, xs[s.i], ys[s.i], s.nx, s.ny)
				if s.leaf != nil && c.updateFound(s.leaf, s.at, id, s.nx, s.ny) {
					found++
				} else {
					c.Update(id, xs[s.i], ys[s.i], s.nx, s.ny)
					asked++
				}
				xs[s.i], ys[s.i] = s.nx, s.ny
			}
			if da, dc := dumpTree(a), dumpTree(c); da != dc {
				t.Fatalf("round %d turn %d: the trees differ", round, turn)
			}
		}
	}
	if found == 0 || asked == 0 {
		t.Fatalf("%d steps written where they were found, %d asked again: both ways are to be tried", found, asked)
	}
}

// The world's leaves halve exactly: a point its leaf's bounds contain is one
// the descent takes to that leaf, on the edges too (findStep asks the bounds
// alone).
func TestQuadTreeLeavesPartitionTheWorld(t *testing.T) {
	qt := NewWorld().SpatialIndex
	rnd := rand.New(rand.NewSource(9))
	for id := EntityID(1); id <= 40000; id++ {
		qt.Insert(id, rnd.Float32()*qt.bounds.Width, rnd.Float32()*qt.bounds.Height)
	}
	var leaves []*QuadTree
	var walk func(n *QuadTree)
	walk = func(n *QuadTree) {
		if !n.divided {
			leaves = append(leaves, n)
			return
		}
		for _, c := range []*QuadTree{n.northwest, n.northeast, n.southwest, n.southeast} {
			walk(c)
		}
	}
	walk(qt)
	if len(leaves) < 1000 {
		t.Fatalf("only %d leaves", len(leaves))
	}
	var area float64
	for _, l := range leaves {
		area += float64(l.bounds.Width) * float64(l.bounds.Height)
		b := l.bounds
		for _, x := range []float32{b.X, math.Nextafter32(b.X, -1), b.X + b.Width/3, math.Nextafter32(b.X+b.Width, 0), b.X + b.Width} {
			for _, y := range []float32{b.Y, math.Nextafter32(b.Y, -1), b.Y + b.Height/3, math.Nextafter32(b.Y+b.Height, 0), b.Y + b.Height} {
				if in, down := b.Contains(x, y), qt.leafOf(x, y) == l; in != down {
					t.Fatalf("(%v, %v): in the leaf %v's bounds %v, taken there %v", x, y, b, in, down)
				}
			}
		}
	}
	if want := float64(qt.bounds.Width) * float64(qt.bounds.Height); area != want {
		t.Fatalf("the leaves cover %v of %v", area, want)
	}
}
