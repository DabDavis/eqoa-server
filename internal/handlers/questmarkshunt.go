package handlers

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// questmarkshunt.go - which of a creature's camps a hunt's mark goes to, for one
// player (2027-01-01: an audit of every race and class's quests found 205 steps
// marked at a wrong or needless camp). Until then it was the nearest two camps of
// three or more, whatever their level: a level 4 dwarf after grass snakes was sent
// 1,200 off to level 9 ones past the level 1 snakes by the gate, which stand
// alone. Now each camp has a cost, its distance and:
//
//   - huntLone or huntPair more for a lone creature or a pair: a proper camp a
//     little farther off is the better hunt, one far off is not;
//   - huntOther more where none of the creature the step names first is in it,
//     only others the step counts as well;
//   - huntClimb for each unit it stands above or below the player past
//     huntLevelGround: a mark is a place on a flat map, and says nothing of a
//     cliff.
//
// The camps of creatures the player can take come first (huntOver: two levels
// above it at most, else five), unless they are far farther off than the best of
// all (huntEasyFar). A step with a place of its own (queststeps x, z) goes by the
// distance from that place, not from the player. A second camp is marked only
// where it is not much farther than the first (huntSecondFar), and no stray
// beside a proper camp; but a creature that stands alone in three places or fewer
// (a named one) has each marked, for any may be the one meant.

const (
	huntLone        = 1200
	huntPair        = 600
	huntOther       = 500
	huntClimb       = 8
	huntLevelGround = 40
	huntEasyFar     = 3000
	huntSecondFar   = 2000
	// huntPlaceSecond is huntSecondFar for a step with a place of its own.
	huntPlaceSecond = 600
	// huntFewPlaces is how many places a lone creature may stand in and have
	// each marked as far as maxMarkSpots goes.
	huntFewPlaces = 3
	// huntDeadly is how many levels above the player the best camp must be for
	// an easier one to be marked though twice huntEasyFar farther.
	huntDeadly = 8
)

// huntOver is how far above the player's level a camp's creatures may be for it
// to come before the rest, the first tried first.
var huntOver = [...]int{2, 5}

// markEye is who a step's marks are for: the place, and the level and height
// where they are known (level 0, high false: not asked).
type markEye struct {
	level   int
	world   uint8
	x, y, z float32
	high    bool
}

// campKey is a set of camps: of creatures by name (the step's own, in order), or
// of those that drop an item; of level upTo at most (0 any).
type campKey struct {
	names      string
	item, upTo int
}

// campSet is a campKey's camps, and the levels of the creatures in them, lowest
// first.
type campSet struct {
	camps  []huntCamp
	levels []int
}

// campsLocked is the camps (campsOf) of the spawns of names together, or of those
// of them that drop item (0: all), of level upTo at most (0 any), made once a read
// of the spots. Must be called with q.mu held.
func (q *QuestEngine) campsLocked(spots map[string][]entity.NPCSpot, names []string, item, upTo int) campSet {
	k := campKey{item: item, upTo: upTo}
	if item == 0 {
		k.names = strings.Join(names, "|")
	}
	if c, ok := q.camps[k]; ok {
		return c
	}
	var all []entity.NPCSpot
	var set campSet
	// where a spawn comes back as one of the names, the hunt is there: its
	// hidden spawn-only originals are no place to go (petition 100014: the
	// emeraldine drakes' three drew the mark, away from the six jade drake
	// spots that turn into one)
	holders := slices.ContainsFunc(names, func(n string) bool {
		return slices.ContainsFunc(spots[foldName(n)], func(s entity.NPCSpot) bool { return s.Placeholder })
	})
	seen := map[string]bool{}
	for _, n := range names {
		n = foldName(n)
		if seen[n] {
			continue
		}
		seen[n] = true
		at := q.dropLevels[item][n]
		for _, s := range spots[n] {
			if holders && s.SpawnOnly && !s.Placeholder {
				continue
			}
			// a level not known is let by where a level is asked for a
			// placeholder alone: the creature itself may be all there is
			if upTo > 0 && (s.Level == 0 && !s.Placeholder || s.Level > upTo) || item != 0 && s.Level != 0 && !dropsAt(at, s) {
				continue
			}
			all = append(all, s)
			if s.Level > 0 && !slices.Contains(set.levels, s.Level) {
				set.levels = append(set.levels, s.Level)
			}
		}
	}
	slices.Sort(set.levels)
	set.camps = campsOf(all)
	if q.camps == nil {
		q.camps = map[campKey]campSet{}
	}
	q.camps[k] = set
	return set
}

// huntSpotsLocked is where a hunt of names (those that drop item, where it is not
// 0) is marked for eye, the best first: see the file's doc. Must be called with
// q.mu held.
func (q *QuestEngine) huntSpotsLocked(spots map[string][]entity.NPCSpot, st *database.QuestStep, names []string, item int, eye markEye) []entity.NPCSpot {
	set := q.campsLocked(spots, names, item, 0)
	if len(set.camps) == 0 {
		return nil
	}
	first := "" // the creature the step names: an item's droppers are all alike
	if item == 0 && len(names) > 1 {
		first = foldName(names[0])
	}
	all, cost := huntBest(st, set.camps, first, eye, q.spotsAt)
	if eye.level <= 0 {
		return all
	}
	for _, over := range huntOver {
		top := 0 // the highest level there is within it
		for _, l := range set.levels {
			if l <= eye.level+over {
				top = l
			}
		}
		if top == 0 {
			continue
		}
		if top == set.levels[len(set.levels)-1] {
			return all // every one of them
		}
		easy, c := huntBest(st, q.campsLocked(spots, names, item, top).camps, first, eye, q.spotsAt)
		far := float64(huntEasyFar)
		if all[0].Level > eye.level+huntDeadly {
			far *= 2
		}
		switch {
		case len(easy) == 0:
		case cost < 0 && c < 0: // none in the player's world either way
			return easy
		case c >= 0 && (cost < 0 || c <= cost+far):
			return easy
		}
	}
	return all
}

// huntBest is the camps to mark of camps (biggest first) for eye, the best first,
// and the best's cost (-1: in another world, its biggest camp). first is the
// creature the step names first ("": any is as good).
func huntBest(st *database.QuestStep, camps []huntCamp, first string, eye markEye, now time.Time) ([]entity.NPCSpot, float64) {
	if len(camps) == 0 {
		return nil, -1
	}
	price := func(c *huntCamp, x, z float32, place bool) float64 {
		dx, dz := float64(c.at.X-x), float64(c.at.Z-z)
		cost := math.Sqrt(dx*dx + dz*dz)
		if first != "" && !slices.Contains(c.of, first) {
			cost += huntOther
		}
		if place {
			return cost
		}
		switch c.n {
		case 1:
			cost += huntLone
		case 2:
			cost += huntPair
		}
		if eye.high && c.at.Y != 0 {
			cost += huntClimb * max(0, math.Abs(float64(c.at.Y-eye.y))-huntLevelGround)
		}
		return cost
	}
	// a step with a place of its own ("the giant widows of central Collonridge
	// Cemetery"): the camps of any size within huntPlaceReach of it, before the
	// camps elsewhere (petition 5099/5104: the mark went to Sslathis's six
	// widows, 20,000 off, for the cemetery's scattered ones)
	if st.X != 0 || st.Z != 0 {
		var there []huntCamp
		for _, c := range camps {
			if int(c.at.World) == st.World && math.Hypot(float64(c.at.X-st.X), float64(c.at.Z-st.Z)) <= huntPlaceReach {
				there = append(there, c)
			}
		}
		if len(there) > 0 {
			there = standingCamps(there, now)
			slices.SortStableFunc(there, func(a, b huntCamp) int {
				return cmp.Compare(price(&a, st.X, st.Z, true), price(&b, st.X, st.Z, true))
			})
			out := []entity.NPCSpot{there[0].at}
			if len(there) > 1 && price(&there[1], st.X, st.Z, true) <= price(&there[0], st.X, st.Z, true)+huntPlaceSecond {
				out = append(out, there[1].at)
			}
			cost := float64(-1)
			if int(eye.world) == st.World {
				cost = math.Hypot(float64(out[0].X-eye.x), float64(out[0].Z-eye.z))
			}
			return out, cost
		}
	}
	near, lone, standing := 0, true, false
	gone := func(c *huntCamp) bool { return !c.back.IsZero() && c.back.Sub(now) > huntGoneFor }
	for i := range camps {
		if c := &camps[i]; c.at.World == eye.world {
			near++
			lone = lone && c.n == 1
			standing = standing || !gone(c)
		}
	}
	if near == 0 {
		return []entity.NPCSpot{camps[0].at}, -1 // another world's biggest
	}
	most, each := maxMarkSpots, false
	if lone {
		var all []huntCamp
		for _, c := range camps {
			if c.at.World == eye.world {
				all = append(all, c)
			}
		}
		if each = oneOfEach(st, all); each {
			most = maxMarkEach
		}
	}
	few := lone && near <= huntFewPlaces
	// picked one at a time, for a hunt of rats has some 1,500 camps to pick from
	// and each player on one asks every second as it walks
	var out []entity.NPCSpot
	var best *huntCamp
	var least float64
	for len(out) < most {
		var next *huntCamp
		cost := 0.0
		for i := range camps {
			c := &camps[i]
			if c.at.World != eye.world || standing && gone(c) {
				continue
			}
			if best != nil && !each && !few && (best.n >= 3 && c.n < 3 || spotDist(c.at, eye.world, eye.x, eye.z) > spotDist(best.at, eye.world, eye.x, eye.z)+huntSecondFar) {
				continue
			}
			p := price(c, eye.x, eye.z, false)
			if next != nil && p >= cost || slices.ContainsFunc(out, func(k entity.NPCSpot) bool { return math.Hypot(float64(k.X-c.at.X), float64(k.Z-c.at.Z)) < 1 }) {
				continue
			}
			next, cost = c, p
		}
		if next == nil {
			break
		}
		if best == nil {
			best, least = next, cost
		}
		out = append(out, next.at)
	}
	return out, least
}
