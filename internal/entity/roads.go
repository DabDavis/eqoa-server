package entity

import (
	"fmt"
	"log"

	"github.com/eqoa/server/internal/database"
)

// roads.go — wildlife usually keeps off the drawn roads (table roads, database/roads.go; the owner,
// 2026-12-25: "the actual drawn roads on the map they should *usually* avoid", and "be wary of not
// isolating huge sections of the map with no wild life due to roads splicing it").
//
// A wander leg of a wild creature (wildlife.go) neither ends on a road nor runs along one. It may
// cross: a leg with both ends off the road is taken unless more of it lies on the road than a slant
// across takes (roadCrossMost), so a road parts no creature from the other side of its ground. One
// standing on a road (its spawn, a fight's end) may take any leg that ends off it. No spawn is moved.
// Usually: a creature that finds no leg so (its whole ground is road) takes one as if there were no
// roads (roam.go's roamPointLocked) rather than stand. A fight's chase, the walk home after one, a GM's
// path and creatures that are not wildlife are as before, and so is everything in a world with no roads.

const (
	// roadEdge is how far past a road's painted edge still counts as on it: a body's half width.
	roadEdge float32 = 3
	// roadCrossMost is the most of a leg that may lie on a road, in its widths: a slant of about 45
	// degrees across, and a little over.
	roadCrossMost float32 = 1.6
	// roadSample is how far apart a leg is asked whether it is on a road.
	roadSample float32 = 2
	// roadCell is the side of the squares the roads' pieces are found by.
	roadCell float32 = 64
)

// roadPiece is one straight piece of a road: its ends, and half its width with roadEdge.
type roadPiece struct{ ax, az, bx, bz, half float32 }

type roadSquare struct{ x, z int32 }

// roadState is the roads by world and square, each piece in every square its ground reaches.
type roadState struct {
	byWorld map[uint8]map[roadSquare][]roadPiece
	n       int
}

func roadSquareOf(x, z float32) roadSquare {
	return roadSquare{floorDiv(x, roadCell), floorDiv(z, roadCell)}
}

func floorDiv(v, by float32) int32 {
	q := int32(v / by)
	if float32(q)*by > v {
		q--
	}
	return q
}

// SetRoads sets the roads (table roads).
func (w *World) SetRoads(rs []database.Road) {
	by := make(map[uint8]map[roadSquare][]roadPiece)
	for _, r := range rs {
		m := by[r.World]
		if m == nil {
			m = make(map[roadSquare][]roadPiece)
			by[r.World] = m
		}
		for i := 1; i < len(r.Points); i++ {
			a, b := r.Points[i-1], r.Points[i]
			p := roadPiece{a[0], a[1], b[0], b[1], r.Width/2 + roadEdge}
			lo := roadSquareOf(min(a[0], b[0])-p.half, min(a[1], b[1])-p.half)
			hi := roadSquareOf(max(a[0], b[0])+p.half, max(a[1], b[1])+p.half)
			// only the squares it reaches: a long slant's box is mostly not road
			reach := p.half + roadCell*0.7072
			for x := lo.x; x <= hi.x; x++ {
				for z := lo.z; z <= hi.z; z++ {
					cx, cz := (float32(x)+0.5)*roadCell, (float32(z)+0.5)*roadCell
					if segmentDist(p.ax, p.az, p.bx, p.bz, cx, cz) <= reach {
						m[roadSquare{x, z}] = append(m[roadSquare{x, z}], p)
					}
				}
			}
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.roads = roadState{byWorld: by, n: len(rs)}
}

// LoadRoads reads table roads into the world: at the start and after a GM's edit. Call it without the
// database held. A row the world cannot use is logged and left out. It reports how many it read.
func (w *World) LoadRoads(db *database.SQLiteDB) (int, error) {
	rs, bad, err := db.Roads()
	if err != nil {
		return 0, fmt.Errorf("roads: %w", err)
	}
	for _, b := range bad {
		log.Printf("WARNING: roads %s: left out", b)
	}
	w.SetRoads(rs)
	return len(rs), nil
}

// RoadSummary says what the roads are, for the log at the start.
func (w *World) RoadSummary() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.roads.n == 0 {
		return "roads: none in table roads (wildlife wanders over them)"
	}
	return fmt.Sprintf("roads: %d in table roads, in %d worlds (wildlife usually keeps off them)", w.roads.n, len(w.roads.byWorld))
}

// roadHalfAt is half the width, edge and all, of the widest road (x, z) lies on, 0 for none.
func roadHalfAt(m map[roadSquare][]roadPiece, x, z float32) float32 {
	var half float32
	for _, p := range m[roadSquareOf(x, z)] {
		if p.half > half && segmentDist(p.ax, p.az, p.bx, p.bz, x, z) <= p.half {
			half = p.half
		}
	}
	return half
}

// legOnRoadLocked reports a wander leg from where npc stands to (x, z) that a wild creature usually
// does not take (the file's doc). Must be called with the lock held.
func (w *World) legOnRoadLocked(npc *NPC, x, z float32) bool {
	m := w.roads.byWorld[npc.World]
	if len(m) == 0 {
		return false
	}
	if _, wild := w.wildlifeLocked(npc); !wild {
		return false
	}
	if roadHalfAt(m, x, z) > 0 {
		return true // it would stop on it
	}
	if roadHalfAt(m, npc.X, npc.Z) > 0 {
		return false // it walks off it
	}
	d := distXZ(npc.X, npc.Z, x, z)
	n := int(d/roadSample) + 1
	step := d / float32(n)
	var on, widest float32
	for i := 1; i < n; i++ {
		f := float32(i) / float32(n)
		if h := roadHalfAt(m, npc.X+(x-npc.X)*f, npc.Z+(z-npc.Z)*f); h > 0 {
			on += step
			widest = max(widest, h)
		}
	}
	return on > 2*widest*roadCrossMost // along it, not across
}
