package entity

import (
	"fmt"
	"math"
	"sort"
)

// DungeonBossStart is a boss a dungeon's copy holds that comes only later: a GM trigger that starts itself in each
// party's copy once a player stands within Radius of its place (an awaitnear start, handlers' trigger engine; the
// heroic raids', tools/heroic_raids2_20261128.py). Nothing of it stands in the copy when it opens, so the opening
// line said "0 creatures await" and parties that landed outside the radius wandered off and never started it
// (petitions 3813 and 3855; the owner's yes of 2026-12-02: when an instance's boss appears later, the entry line
// says a boss is waiting and where to walk to start it, with no change to the landing or the radius).
type DungeonBossStart struct {
	World   uint8
	X, Y, Z float32
	Radius  float32
}

// dungeonBossWalkMargin is how much farther than the edge of a boss's radius the opening line sends a party (ours):
// a step or two inside it, so a walk that strays a little still starts the fight.
const dungeonBossWalkMargin = 5

// The opening line's words for its bosses that come later (ours).
const (
	dungeonLineBossWalk   = " A boss waits: walk about %d %s from where you land to start the fight."
	dungeonLineBossHere   = " A boss waits, and the fight starts where you land."
	dungeonLineBossesWalk = " %d bosses wait: walk about %d %s from where you land to start the nearest."
	dungeonLineBossesHere = " %d bosses wait, and the nearest's fight starts where you land."
)

// compassWords are the eight compass points by heading, an eighth of a turn each from south toward east (headingTo).
var compassWords = [8]string{"south", "southeast", "east", "northeast", "north", "northwest", "west", "southwest"}

// SetDungeonBossStarts sets the triggers' bosses that come later (the trigger engine, at each read of its table:
// only its enabled triggers). A dungeon's opening line names those whose place stands in its boxes.
func (w *World) SetDungeonBossStarts(starts []DungeonBossStart) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.dungeons.bossStarts = append([]DungeonBossStart(nil), starts...)
}

// dungeonBossLineLocked is what the opening line of dungeon def adds for its bosses that come later: how many, and
// how far and which way from the landing a party walks to start the nearest; "" for none. Must be called with the
// lock held.
func (w *World) dungeonBossLineLocked(def int) string {
	if def < 0 || def >= len(w.dungeons.defs) {
		return ""
	}
	d := &w.dungeons.defs[def]
	e := d.Entrance
	type boss struct {
		walk   float32 // from the landing to the edge of its radius (0 or less: the landing is inside it)
		dx, dz float32
	}
	var bs []boss
	for _, s := range w.dungeons.bossStarts {
		if !d.holds(s.World, s.X, s.Z) {
			continue
		}
		dist := distXZ(e.X, e.Z, s.X, s.Z)
		bs = append(bs, boss{walk: dist - s.Radius, dx: s.X - e.X, dz: s.Z - e.Z})
	}
	if len(bs) == 0 {
		return ""
	}
	sort.SliceStable(bs, func(i, j int) bool { return bs[i].walk < bs[j].walk })
	b := bs[0]
	if b.walk <= 0 {
		if len(bs) == 1 {
			return dungeonLineBossHere
		}
		return fmt.Sprintf(dungeonLineBossesHere, len(bs))
	}
	paces, way := dungeonBossWalk(b.walk), compassWord(b.dx, b.dz)
	if len(bs) == 1 {
		return fmt.Sprintf(dungeonLineBossWalk, paces, way)
	}
	return fmt.Sprintf(dungeonLineBossesWalk, len(bs), paces, way)
}

// dungeonBossWalk is how far the opening line says to walk to come within a boss's radius walk away: past its edge
// by the margin, rounded up to a multiple of 5.
func dungeonBossWalk(walk float32) int {
	return int(math.Ceil(float64(walk+dungeonBossWalkMargin)/5)) * 5
}

// compassWord is the nearest of the eight compass points the way (dx, dz) points: +x east, +z south (the
// world's).
func compassWord(dx, dz float32) string {
	return compassWords[int(math.Round(float64(headingTo(dx, dz))/(math.Pi/4)))%8]
}
