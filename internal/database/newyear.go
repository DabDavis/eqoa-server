package database

import (
	"encoding/json"
	"fmt"
)

// newyearshow: where the New Year's ball drops (handlers/newyear.go; jibrish,
// 2026-12-27: "a NYT style ball drop in freeport"). A row is a show, of a
// season (gmseasons): off, nothing is counted down or drawn. x, y, z is the
// tower's foot; low and high how far over it the ball's middle is at the bottom
// and the top of its pole; radius how near a player hears its countdown; spots
// a JSON list of [x, y, z], where its fireworks go up; signs a JSON list of
// [x, y, z, yaw, width, height], the signs of lamps a client shows its clock on
// (the middle; yaw in degrees, 0 facing +z). The first row whose
// season is on is the show. The tower, the signs and the lights round it are
// lightstrings' rows of the same season.
const newYearSchema = `
	CREATE TABLE IF NOT EXISTS newyearshow (
		id     INTEGER PRIMARY KEY,
		season TEXT NOT NULL DEFAULT 'New Year',
		world  INTEGER NOT NULL DEFAULT 0,
		x      REAL NOT NULL DEFAULT 0,
		y      REAL NOT NULL DEFAULT 0,
		z      REAL NOT NULL DEFAULT 0,
		low    REAL NOT NULL DEFAULT 0,
		high   REAL NOT NULL DEFAULT 0,
		radius REAL NOT NULL DEFAULT 150,
		spots  TEXT NOT NULL DEFAULT '[]',
		signs  TEXT NOT NULL DEFAULT '[]',
		note   TEXT NOT NULL DEFAULT '',
		source TEXT NOT NULL DEFAULT 'gm'
	);`

// NewYearSeason is the whole event's season. NewYearQuestSeason opens Muniel's
// quests and the poppers without the ball drop, its lights, its signs or its
// countdown (jibrish, 2026-12-29: "turn the quest on now and not the
// decorations and count down"): of the event's NPCs it lets in those the quests
// send a player to and the vendors, the rest having only the countdown to tell.
const (
	NewYearSeason      = "New Year"
	NewYearQuestSeason = "New Year Quests"
)

// newYearQuestNPCs is those NPCs, by NPCClassKey.
var newYearQuestNPCs = map[string]bool{NPCClassKey("Fizz Sparkwick"): true, NPCClassKey("Popp Corkwick"): true,
	NPCClassKey("Dazzle Brightfuse"): true, NPCClassKey("Firework Launcher"): true}

func (db *SQLiteDB) ensureNewYear() error {
	if _, err := db.Exec(newYearSchema); err != nil {
		return fmt.Errorf("newyearshow: %w", err)
	}
	return nil
}

// NewYearMaxSpots is the most places a show's fireworks go up from.
const NewYearMaxSpots = 24

// NewYearMaxSigns is the most signs.
const NewYearMaxSigns = 8

// NewYearShow is a row of newyearshow.
type NewYearShow struct {
	World     uint8
	X, Y, Z   float32
	Low, High float32
	Radius    float32
	Spots     [][3]float32
	Signs     [][6]float32
}

// HasNewYearShow is whether the show's data is here (its tool was run).
func (db *SQLiteDB) HasNewYearShow() (ok bool, err error) {
	err = db.QueryRow(`SELECT EXISTS (SELECT 1 FROM newyearshow)`).Scan(&ok)
	return ok, err
}

// NewYearShow is the first show; needSeason leaves out those whose season is
// off (a GM's rehearsal takes one whatever its season). nil: none.
func (db *SQLiteDB) NewYearShow(needSeason bool) (*NewYearShow, error) {
	on, err := db.ActiveSeasons()
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT season, world, x, y, z, low, high, radius, spots, signs FROM newyearshow ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var s NewYearShow
		var season, spots, signs string
		if err := rows.Scan(&season, &s.World, &s.X, &s.Y, &s.Z, &s.Low, &s.High, &s.Radius, &spots, &signs); err != nil {
			return nil, err
		}
		if needSeason && !SeasonHolds(season, on) {
			continue
		}
		if err := json.Unmarshal([]byte(spots), &s.Spots); err != nil {
			return nil, fmt.Errorf("newyearshow: spots: %w", err)
		}
		if err := json.Unmarshal([]byte(signs), &s.Signs); err != nil {
			return nil, fmt.Errorf("newyearshow: signs: %w", err)
		}
		s.Signs = s.Signs[:min(len(s.Signs), NewYearMaxSigns)]
		s.Spots = s.Spots[:min(len(s.Spots), NewYearMaxSpots)]
		return &s, nil
	}
	return nil, rows.Err()
}
