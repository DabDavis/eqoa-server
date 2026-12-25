package database

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

// roads: the roads drawn on the map, which wildlife usually keeps off as it wanders (entity/roads.go;
// the owner, 2026-12-25). One row a road: the line along its middle, points a JSON list of [x, z] in
// world, and its width across. A shard with no rows has wildlife wander as before. source is gm, or a
// tool's.
const roadSchema = `
	CREATE TABLE IF NOT EXISTS roads (
		id     INTEGER PRIMARY KEY,
		name   TEXT NOT NULL DEFAULT '',
		world  INTEGER NOT NULL DEFAULT 0,
		width  REAL NOT NULL DEFAULT 16,
		points TEXT NOT NULL DEFAULT '[]',
		note   TEXT NOT NULL DEFAULT '',
		source TEXT NOT NULL DEFAULT 'gm'
	);`

// Road is one row of roads.
type Road struct {
	ID           int64
	Name         string
	World        uint8
	Width        float32
	Points       [][2]float32
	Note, Source string
}

// The narrowest and widest a road may be, and the most points its line may have.
const (
	RoadWidthMin  = 2
	RoadWidthMax  = 200
	RoadPointsMax = 2000
)

// ParseRoad is a road of a row's world, width and points, or why the world cannot use it: a world of
// the client's table (0-29), a width of RoadWidthMin to RoadWidthMax, and 2 to RoadPointsMax points
// within 200000 of the world's middle.
func ParseRoad(world int, width float64, points string) (Road, error) {
	r := Road{Width: float32(width)}
	if world < 0 || world > 29 {
		return r, fmt.Errorf("world %d: 0 to 29", world)
	}
	r.World = uint8(world)
	if !(width >= RoadWidthMin && width <= RoadWidthMax) {
		return r, fmt.Errorf("width %.1f: %d to %d", width, RoadWidthMin, RoadWidthMax)
	}
	var ps [][]float64
	if err := json.Unmarshal([]byte(points), &ps); err != nil {
		return r, fmt.Errorf("points are a JSON list of [x, z]: %v", err)
	}
	if len(ps) < 2 || len(ps) > RoadPointsMax {
		return r, fmt.Errorf("%d points: 2 to %d", len(ps), RoadPointsMax)
	}
	for i, p := range ps {
		if len(p) != 2 {
			return r, fmt.Errorf("point %d has %d numbers: [x, z]", i+1, len(p))
		}
		if math.Abs(p[0]) > hazardFar || math.Abs(p[1]) > hazardFar {
			return r, fmt.Errorf("point %d is no place (%v)", i+1, p)
		}
		r.Points = append(r.Points, [2]float32{float32(p[0]), float32(p[1])})
	}
	return r, nil
}

// ensureRoads makes table roads (initSchema).
func (db *SQLiteDB) ensureRoads() error {
	if _, err := db.Exec(roadSchema); err != nil {
		return fmt.Errorf("roads: %w", err)
	}
	return nil
}

// Roads is every row of roads the world can use, in id order; a row ParseRoad refuses is left out
// and named in bad.
func (db *SQLiteDB) Roads() (out []Road, bad []string, err error) {
	rows, err := db.Query(`SELECT id, name, world, width, points, note, source FROM roads ORDER BY id`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var world int
		var width float64
		var name, points, note, source string
		if err := rows.Scan(&id, &name, &world, &width, &points, &note, &source); err != nil {
			return nil, nil, err
		}
		name = strings.TrimSpace(name)
		r, err := ParseRoad(world, width, points)
		if err != nil {
			bad = append(bad, fmt.Sprintf("%d %q: %v", id, name, err))
			continue
		}
		r.ID, r.Name, r.Note, r.Source = id, name, note, source
		out = append(out, r)
	}
	return out, bad, rows.Err()
}
