package handlers

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// Where a step's mark goes (the owner, 2026-11-14: "also lets update quest
// helper to be more accurate"; questmarks.go sends the marks, questheadmarks.go
// the "?" over a head). For a player in world at (x, z):
//
//   - a talk, show or give step: its NPC (a pinned spawn alone), the copy a
//     step's spawn event made for this character where it stands now, else
//     the nearest of the name's spawns that stand in the world, else (none
//     standing) the originals a step's spawns come again by (spawnonly.go);
//   - a kill or loot step: the character's own spawned copies of its
//     creatures (the step's Target and Also) where they stand, else their
//     nearest CAMPS, never one stray: the spawns of every name the step counts
//     within huntCampLink of one another are a camp, and a camp of fewer than
//     huntCampFew (or the world's biggest, if smaller) counts only where no
//     bigger one stands within huntCampFar of it (Freeport's lone orc pawns,
//     the only camp of three 11,000 off). A mark is at a camp's spawn nearest its middle
//     (a real creature's place). None in the player's world: the biggest
//     elsewhere. A pinned spawn is marked besides. A camp whose every creature
//     is down for longer than huntGoneFor is passed over while another has one
//     standing, and where the step wants as many as there are places with one
//     such slow creature each, every place is marked (petition 7501: quest
//     100905's three agents, one a place and an hour in coming back; with two
//     of their notes in hand the map showed the two dead ones' places and never
//     the third's);
//   - a reach step: its place.
//
// The marks are the nearest maxMarkSpots (maxMarkEach where the step wants one
// of each place), the player's world first. And where none is in the player's
// world, a "way" mark goes at the nearest NPC whose trip (waysender.go's
// wayRoutes: a waysender, a dockmaster, a gate, a portal) leads toward the
// step's world (the fewest trips, the nearest first), so the map of the world
// the player stands in says where to go.

// huntCampLink is how near one another a creature's spawns are one camp.
const huntCampLink = 120

// huntCampFew is the size of camp a lone spawn or a pair is passed over for.
const huntCampFew = 3

// huntCampFar is how near a camp of huntCampFew must stand to a lone spawn or a
// pair for it to be passed over. With none that near they are what there is to
// hunt there, not strays of a camp: they count.
const huntCampFar = 3000

// huntPlaceReach is how near a hunt step's own place (queststeps x, z) a camp
// must stand to be marked for it.
const huntPlaceReach = 1500

// huntGoneFor is how long a camp's every creature must still be down for
// another to be marked in its place: longer than a camp's usual return, so a
// mark does not come and go as a camp is fought.
const huntGoneFor = 5 * time.Minute

// maxMarkEach is how many places are marked for a step that wants one creature
// of each (oneOfEach).
const maxMarkEach = 6

// huntCamp is a camp of a name's spawns: the spawn nearest its middle, how
// many it has, whether it counts for a mark (countCamps), and when the first of
// its creatures stands again (zero: one stands now).
type huntCamp struct {
	at     entity.NPCSpot
	n      int
	counts bool
	back   time.Time
}

// standingCamps is camps without those that are empty for long at now
// (huntGoneFor); all of them where every one is.
func standingCamps(camps []huntCamp, now time.Time) []huntCamp {
	var out []huntCamp
	for _, c := range camps {
		if c.back.IsZero() || c.back.Sub(now) <= huntGoneFor {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return camps
	}
	return out
}

// oneOfEach is whether a kill or loot step wants a creature of every one of
// camps: at least as many as there are, each a lone spawn that is longer than
// huntGoneFor in coming back (one that is back sooner can be waited for where
// it stands).
func oneOfEach(st *database.QuestStep, camps []huntCamp) bool {
	need := max(st.Count, 1)
	if _, n, ok := st.LootItem(); ok && st.Kind == database.StepLoot {
		need = n
	}
	if len(camps) < 2 || need < len(camps) {
		return false
	}
	for _, c := range camps {
		if c.n != 1 || c.at.Respawn <= huntGoneFor {
			return false
		}
	}
	return true
}

// campsOf is a name's spawns as camps (spawn-only originals with the rest),
// biggest first then by the spawn's id.
func campsOf(spots []entity.NPCSpot) []huntCamp {
	n := len(spots)
	if n == 0 {
		return nil
	}
	parent := make([]int, n)
	for i := range parent {
		parent[i] = i
	}
	var root func(int) int
	root = func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	type cell struct {
		w    uint8
		x, z int
	}
	grid := map[cell][]int{}
	cellOf := func(s entity.NPCSpot) cell {
		return cell{s.World, int(math.Floor(float64(s.X) / huntCampLink)), int(math.Floor(float64(s.Z) / huntCampLink))}
	}
	for i, s := range spots {
		c := cellOf(s)
		for dx := -1; dx <= 1; dx++ {
			for dz := -1; dz <= 1; dz++ {
				for _, j := range grid[cell{c.w, c.x + dx, c.z + dz}] {
					o := spots[j]
					if math.Hypot(float64(o.X-s.X), float64(o.Z-s.Z)) <= huntCampLink {
						parent[root(i)] = root(j)
					}
				}
			}
		}
		grid[c] = append(grid[c], i)
	}
	members := map[int][]int{}
	for i := range spots {
		members[root(i)] = append(members[root(i)], i)
	}
	out := make([]huntCamp, 0, len(members))
	for _, m := range members {
		var cx, cz float64
		for _, i := range m {
			cx += float64(spots[i].X)
			cz += float64(spots[i].Z)
		}
		cx /= float64(len(m))
		cz /= float64(len(m))
		best := m[0]
		bd := math.MaxFloat64
		for _, i := range m {
			d := math.Hypot(float64(spots[i].X)-cx, float64(spots[i].Z)-cz)
			if d < bd || d == bd && spots[i].ID < spots[best].ID {
				best, bd = i, d
			}
		}
		c := huntCamp{at: spots[best], n: len(m), back: spots[m[0]].Back}
		for _, i := range m[1:] {
			if b := spots[i].Back; b.Before(c.back) { // a standing one's is zero: before any
				c.back = b
			}
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].n != out[j].n {
			return out[i].n > out[j].n
		}
		return out[i].at.ID < out[j].at.ID
	})
	countCamps(out)
	return out
}

// countCamps says which camps count for a mark: those of huntCampFew (or as
// big as their world's biggest, if smaller), and the smaller ones with none of
// those within huntCampFar. By the camps' own places, never the player's, so a
// mark does not come and go as the player walks. camps are biggest first.
func countCamps(camps []huntCamp) {
	few := map[uint8]int{} // the size that counts anywhere, by world
	proper := map[uint8][]entity.NPCSpot{}
	for i := range camps {
		c := &camps[i]
		w := c.at.World
		if _, ok := few[w]; !ok {
			few[w] = min(huntCampFew, c.n)
		}
		if c.n >= few[w] {
			c.counts = true
			proper[w] = append(proper[w], c.at)
			continue
		}
		c.counts = true
		for _, p := range proper[w] {
			if math.Hypot(float64(p.X-c.at.X), float64(p.Z-c.at.Z)) <= huntCampFar {
				c.counts = false
				break
			}
		}
	}
}

// spotDist is a spot's distance from (x, z) in world, -1 in another.
func spotDist(s entity.NPCSpot, world uint8, x, z float32) float32 {
	if s.World != world {
		return -1
	}
	return float32(math.Hypot(float64(s.X-x), float64(s.Z-z)))
}

// nearestFirst orders spots the player's world first, nearest first (another
// world's in the order given).
func nearestFirst(spots []entity.NPCSpot, world uint8, x, z float32) {
	sort.SliceStable(spots, func(i, j int) bool {
		di, dj := spotDist(spots[i], world, x, z), spotDist(spots[j], world, x, z)
		if (di < 0) != (dj < 0) {
			return di >= 0
		}
		return di < dj
	})
}

// campsLocked is the camps (campsOf) of the spawns of names together, made
// once a read of the spots. Must be called with q.mu held.
func (q *QuestEngine) campsLocked(spots map[string][]entity.NPCSpot, names []string) []huntCamp {
	keys := make([]string, 0, len(names))
	for _, n := range names {
		keys = append(keys, foldName(n))
	}
	sort.Strings(keys)
	k := strings.Join(keys, "|")
	if q.camps == nil {
		q.camps = map[string][]huntCamp{}
	}
	if c, ok := q.camps[k]; ok {
		return c
	}
	var all []entity.NPCSpot
	seen := map[string]bool{}
	for _, n := range keys {
		if !seen[n] {
			seen[n] = true
			all = append(all, spots[n]...)
		}
	}
	// where a spawn comes back as one of the names, the hunt is there: its
	// hidden spawn-only originals are no place to go (petition 100014: the
	// emeraldine drakes' three drew the mark, away from the six jade drake
	// spots that turn into one)
	if slices.ContainsFunc(all, func(s entity.NPCSpot) bool { return s.Placeholder }) {
		all = slices.DeleteFunc(all, func(s entity.NPCSpot) bool { return s.SpawnOnly && !s.Placeholder })
	}
	c := campsOf(all)
	q.camps[k] = c
	return c
}

// copiesLocked is where the character's own spawned copies (a step's spawn
// event's) of the names stand now. Must be called with q.mu held.
func (q *QuestEngine) copiesLocked(serverID uint32, names []string) []entity.NPCSpot {
	if q.gw == nil || len(q.spawns[serverID]) == 0 {
		return nil
	}
	want := map[string]bool{}
	for _, n := range names {
		want[foldName(n)] = true
	}
	var out []entity.NPCSpot
	for _, s := range q.spawns[serverID] {
		if !want[foldName(s.npc)] {
			continue
		}
		if w, x, _, z, ok := q.gw.NPCSpot(s.id); ok {
			out = append(out, entity.NPCSpot{ID: s.id, World: w, X: x, Z: z, Name: s.npc})
		}
	}
	return out
}

// stepSpotsLocked is where a step's marks go for a player (character
// serverID, 0 for none) in world at (x, z): its kind of mark and the spots,
// at most maxMarkSpots (maxMarkEach: oneOfEach), the player's world first,
// nearest first. Must be called with q.mu held.
func (q *QuestEngine) stepSpotsLocked(spots map[string][]entity.NPCSpot, st *database.QuestStep, serverID uint32, world uint8, x, z float32) (byte, []entity.NPCSpot) {
	var out []entity.NPCSpot
	kind, most := markStep, maxMarkSpots
	switch {
	case database.AtNPC(st.Kind):
		names := st.Targets() // the step's NPC, then its others (Also): either may be the one
		out = q.copiesLocked(serverID, names)
		if len(out) == 0 {
			var standing, orig []entity.NPCSpot
			for i, n := range names {
				for _, s := range spots[foldName(n)] {
					if i == 0 && st.NPCID != 0 && int(s.ID) != st.NPCID {
						continue
					}
					if s.SpawnOnly {
						orig = append(orig, s)
					} else {
						standing = append(standing, s)
					}
				}
			}
			out = standing
			if len(out) == 0 {
				out = orig
			}
		}
	case q.carrierHunt(st): // the camps change places: looked for, never marked (batcarrier.go)
		return markHunt, nil
	case database.Hunts(st.Kind):
		kind = markHunt
		names := st.Targets()
		out = q.copiesLocked(serverID, names)
		if len(out) > 0 {
			break
		}
		if st.NPCID != 0 {
			// a pinned spawn: that one alone, the others counted anywhere
			for _, s := range spots[foldName(st.Target)] {
				if int(s.ID) == st.NPCID {
					out = append(out, s)
				}
			}
			names = names[1:]
		}
		// the step's creatures of every name it counts are one kind: their
		// camps, the nearest that count in the player's world (countCamps)
		camps := q.campsLocked(spots, names)
		if len(camps) == 0 {
			break
		}
		// a step with a place of its own ("the giant widows of central
		// Collonridge Cemetery": queststeps x, z, world): the camps of any
		// size within huntPlaceReach of it, before the camps elsewhere
		// (petition 5099/5104: the mark went to Sslathis's six
		// widows, 20,000 off, for the cemetery's scattered ones)
		if st.X != 0 || st.Z != 0 {
			var at []entity.NPCSpot
			for _, c := range camps {
				if int(c.at.World) == st.World && math.Hypot(float64(c.at.X-st.X), float64(c.at.Z-st.Z)) <= huntPlaceReach {
					at = append(at, c.at)
				}
			}
			if len(at) > 0 {
				out = append(out, at...)
				break
			}
		}
		var near []huntCamp
		for _, c := range camps {
			if c.at.World == world && c.counts {
				near = append(near, c)
			}
		}
		if len(near) == 0 {
			near = camps[:1] // another world's biggest
		}
		if oneOfEach(st, near) {
			most = maxMarkEach
		}
		for _, c := range standingCamps(near, q.spotsAt) {
			out = append(out, c.at)
		}
	case st.Kind == database.StepReach:
		// its place, and its others (QuestStep.Places): the nearest of them
		for _, pl := range st.ReachPlaces() {
			if pl.World >= 0 && pl.World < 256 {
				out = append(out, entity.NPCSpot{World: uint8(pl.World), X: pl.X, Z: pl.Z, Name: st.Journal})
			}
		}
	default:
		return markStep, nil
	}
	nearestFirst(out, world, x, z)
	// one mark a place
	var kept []entity.NPCSpot
	for _, s := range out {
		dup := false
		for _, k := range kept {
			if k.World == s.World && math.Hypot(float64(k.X-s.X), float64(k.Z-s.Z)) < 1 {
				dup = true
				break
			}
		}
		if !dup {
			kept = append(kept, s)
		}
	}
	if len(kept) > most {
		kept = kept[:most]
	}
	return kind, kept
}

// wayNode is a place the ways join: a world, and in a world of races' homes
// (the Homelands: each a zone of its own, the coaches the only road between
// them) the home a place lies in (entity.CoachHomeAt; "" elsewhere).
type wayNode struct {
	world uint8
	home  string
}

// wayNodeAt is the way's place of (x, z) in world.
func wayNodeAt(world uint8, x, z float32) wayNode {
	h, _ := entity.CoachHomeAt(world, x, z)
	return wayNode{world, h}
}

// wayNodeOf is a spot's way place.
func wayNodeOf(s entity.NPCSpot) wayNode { return wayNodeAt(s.World, s.X, s.Z) }

// wayHop is one trip of a travel NPC: where the NPC stands, the world it
// lands in and the place's name.
type wayHop struct {
	from entity.NPCSpot
	to   uint8
	name string
	// at and lands are the places the trip starts and ends (wayNode)
	at, lands wayNode
	// questOnly is a trip only a quest opens (the Plane of Sky's): a way
	// only where no open one leads
	questOnly bool
	// side is the side the trip is for (waysender.go)
	side waySide
	// coach is a coachman's stop (entity.CoachTrips); ledger, one sold only
	// to a traveller who has signed the stop's ledger (its name)
	coach, ledger bool
	// coachman is the coachman of the stop a coach's trip ends at (0 none
	// known): one who would refuse the player is no way for it
	coachman entity.EntityID
}

// wayHopsLocked is every trip of wayRoutes whose NPC stands in the world,
// read with the spots (a vampire's coffin left out: not a way for anyone),
// and every coachman's stop (entity.CoachTrips) that leads to another place
// (wayNode). Must be called with q.mu held.
func (q *QuestEngine) wayHopsLocked(spots map[string][]entity.NPCSpot) []wayHop {
	if q.hops != nil {
		return q.hops
	}
	q.hops = []wayHop{}
	names := make([]string, 0, len(wayRoutes))
	for n := range wayRoutes {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		for _, r := range wayRoutes[n] {
			if r.Vampire {
				continue
			}
			var lands wayNode
			switch a := spots[foldName(r.Arrive)]; {
			case r.At != nil:
				lands = wayNodeAt(r.At.World, r.At.X, r.At.Z)
			case len(a) > 0:
				lands = wayNodeOf(a[0])
			default:
				continue
			}
			for _, s := range spots[foldName(n)] {
				if at := wayNodeOf(s); !s.SpawnOnly && at != lands {
					q.hops = append(q.hops, wayHop{from: s, to: lands.world, name: r.To, at: at, lands: lands, questOnly: r.QuestOnly, side: r.Side})
				}
			}
		}
	}
	if q.gw != nil {
		for _, t := range q.gw.CoachTrips() {
			at := wayNodeOf(t.From)
			for _, d := range t.Dests {
				if lands := wayNodeAt(d.World, d.X, d.Z); lands != at {
					q.hops = append(q.hops, wayHop{from: t.From, to: d.World, name: d.Name, at: at, lands: lands, coach: true, ledger: t.Ledger, coachman: d.Coachman})
				}
			}
		}
	}
	return q.hops
}

// wayToLocked is the travel NPC nearest (x, z) at place from whose trip
// starts the shortest way (the fewest trips) to place to, and the place it
// goes, by the trips open to anyone, else those a quest opens too; false
// where no trips lead there. allow (nil: every trip) keeps the trips the
// player may take (wayAllowLocked: a coach's signed ledgers). Must be called
// with q.mu held.
func (q *QuestEngine) wayToLocked(spots map[string][]entity.NPCSpot, from, to wayNode, x, z float32, allow func(wayHop) bool) (wayHop, bool) {
	var open, all []wayHop
	for _, h := range q.wayHopsLocked(spots) {
		if allow != nil && !allow(h) {
			continue
		}
		all = append(all, h)
		if !h.questOnly {
			open = append(open, h)
		}
	}
	if h, ok := wayBy(open, from, to, x, z); ok {
		return h, true
	}
	return wayBy(all, from, to, x, z)
}

// wayFar is how many trips of hops each place is from place to (a
// breadth-first walk back from it).
func wayFar(hops []wayHop, to wayNode) map[wayNode]int {
	far := map[wayNode]int{to: 0}
	for changed := true; changed; {
		changed = false
		for _, h := range hops {
			if d, ok := far[h.lands]; ok {
				if e, seen := far[h.at]; !seen || d+1 < e {
					far[h.at] = d + 1
					changed = true
				}
			}
		}
	}
	return far
}

// wayBy is wayToLocked over the trips hops.
func wayBy(hops []wayHop, from, to wayNode, x, z float32) (wayHop, bool) {
	far := wayFar(hops, to)
	if _, ok := far[from]; !ok || from == to {
		return wayHop{}, false
	}
	var best wayHop
	found := false
	for _, h := range hops {
		if h.at != from {
			continue
		}
		d, ok := far[h.lands]
		if !ok || d+1 != far[from] {
			continue
		}
		if !found || spotDist(h.from, from.world, x, z) < spotDist(best.from, from.world, x, z) {
			best, found = h, true
		}
	}
	return best, found
}

// wayLine is a way mark's detail: the trip and where it leads ("Ride
// Coachman Ronks's coach to Goldfeather Eyrie" for a coach's).
func wayLine(h wayHop, step string) string {
	who := strings.TrimSpace(h.from.Name)
	s := fmt.Sprintf("Travel with %s to %s", who, h.name)
	if h.coach {
		s = fmt.Sprintf("Ride %s's coach to %s", who, h.name)
	}
	if step = strings.TrimSpace(step); step != "" {
		s += ", for: " + step
	}
	return s
}
