package handlers

import (
	"fmt"
	"log"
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
//     best CAMPS for this player (questmarkshunt.go): the spawns within
//     huntCampLink of one another are a camp, and a mark is at a camp's spawn
//     nearest its middle (a real creature's place). A pinned spawn is marked
//     besides;
//   - a reach step: its place.
//
// The marks are at most maxMarkSpots (maxMarkEach where the step wants one
// of each place), the player's world first. And where none is in the player's
// world, a "way" mark goes at the NPC whose trip (waysender.go's wayRoutes: a
// waysender, a dockmaster, a gate; a coachman; a GM's portal, gmportal.go)
// leads toward the step's world (the fewest trips, then the least to walk), so the map of the world
// the player stands in says where to go.

// huntCampLink is how near one another a creature's spawns are one camp.
const huntCampLink = 120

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

// huntCamp is a camp of spawns: the spawn nearest its middle, how many it has,
// the folded names of its creatures, and when the first of them stands again
// (zero: one stands now).
type huntCamp struct {
	at   entity.NPCSpot
	n    int
	of   []string
	back time.Time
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
		for _, i := range m {
			if n := foldName(spots[i].Name); !slices.Contains(c.of, n) {
				c.of = append(c.of, n)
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
	return out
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
	return q.stepSpotsFor(spots, st, serverID, markEye{world: world, x: x, z: z})
}

// stepSpotsFor is stepSpotsLocked for a player of a level and height, where
// those are known: a hunt's marks go by them (questmarkshunt.go). Must be called
// with q.mu held.
func (q *QuestEngine) stepSpotsFor(spots map[string][]entity.NPCSpot, st *database.QuestStep, serverID uint32, eye markEye) (byte, []entity.NPCSpot) {
	var out []entity.NPCSpot
	kind := markStep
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
	case q.carrierHunt(st): // the camps change places: no one of them is the step's (the map marks them all: marksLocked, batcarrier.go)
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
		at := q.huntSpotsLocked(spots, st, names, 0, eye)
		if len(out) == 0 {
			return markHunt, at // best first
		}
		out = append(out, at...)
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
	return kind, placesNearest(out, maxMarkSpots, eye.world, eye.x, eye.z)
}

// placesNearest is the nearest most of spots, one a place, in nearestFirst's
// order: picked one at a time, for a hunt of rats has some 1,500 to pick from and
// each player on one asks every second as it walks.
func placesNearest(spots []entity.NPCSpot, most int, world uint8, x, z float32) []entity.NPCSpot {
	const taken = -1
	dist := make([]float32, len(spots))
	for i, s := range spots {
		if dist[i] = spotDist(s, world, x, z); dist[i] < 0 {
			dist[i] = math.MaxFloat32 // another world's: last, in the order given
		}
	}
	var kept []entity.NPCSpot
	for len(kept) < most {
		best := -1
		for i, d := range dist {
			if d != taken && (best < 0 || d < dist[best]) {
				best = i
			}
		}
		if best < 0 {
			break
		}
		dist[best] = taken
		s := spots[best]
		if !slices.ContainsFunc(kept, func(k entity.NPCSpot) bool {
			return k.World == s.World && math.Hypot(float64(k.X-s.X), float64(k.Z-s.Z)) < 1
		}) {
			kept = append(kept, s)
		}
	}
	return kept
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
	// landX and landZ are where it sets the player down
	landX, landZ float32
	// minLevel is the level it needs (0 none), portal a GM's portal's
	// (gmportal.go)
	minLevel int
	portal   bool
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
			var lx, lz float32
			switch a := spots[foldName(r.Arrive)]; {
			case r.At != nil:
				lands, lx, lz = wayNodeAt(r.At.World, r.At.X, r.At.Z), r.At.X, r.At.Z
			case len(a) > 0:
				lands, lx, lz = wayNodeOf(a[0]), a[0].X, a[0].Z
			default:
				continue
			}
			for _, s := range spots[foldName(n)] {
				if at := wayNodeOf(s); !s.SpawnOnly && at != lands {
					q.hops = append(q.hops, wayHop{from: s, to: lands.world, name: r.To, at: at, lands: lands, landX: lx, landZ: lz, minLevel: r.MinLevel, questOnly: r.QuestOnly, side: r.Side})
				}
			}
		}
	}
	if q.gw != nil {
		for _, t := range q.gw.CoachTrips() {
			at := wayNodeOf(t.From)
			for _, d := range t.Dests {
				if lands := wayNodeAt(d.World, d.X, d.Z); lands != at {
					q.hops = append(q.hops, wayHop{from: t.From, to: d.World, name: d.Name, at: at, lands: lands, landX: d.X, landZ: d.Z, coach: true, ledger: t.Ledger, coachman: d.Coachman})
				}
			}
		}
		for _, r := range q.openPortals() {
			w, x, _, z, ok := q.gw.NPCSpot(entity.EntityID(r.NPCID))
			if !ok || r.World < 0 || r.World > 255 {
				continue
			}
			from := entity.NPCSpot{ID: entity.EntityID(r.NPCID), World: w, X: x, Z: z, Name: r.NPCName}
			at, lands := wayNodeOf(from), wayNodeAt(uint8(r.World), float32(r.X), float32(r.Z))
			if at != lands {
				q.hops = append(q.hops, wayHop{from: from, to: lands.world, name: r.Place, at: at, lands: lands, landX: float32(r.X), landZ: float32(r.Z), minLevel: r.MinLevel, portal: true})
			}
		}
	}
	return q.hops
}

// openPortals is the GMs' portals switched on (gmportal.go): none without a
// database.
func (q *QuestEngine) openPortals() []database.GMPortal {
	if q.db == nil {
		return nil
	}
	rows, err := q.db.EnabledGMPortals()
	if err != nil {
		log.Printf("quest marks: portals: %v", err)
	}
	return rows
}

// wayToLocked is the travel NPC at place from whose trip starts the shortest way
// (the fewest trips, then the least to walk: wayBy) to target's place, for a
// player at (x, z), and the place it goes, by the trips open to anyone, else
// those a quest opens too; false where no trips lead there. allow (nil: every
// trip) keeps the trips the player may take (wayAllowLocked: a coach's signed
// ledgers). Must be called with q.mu held.
func (q *QuestEngine) wayToLocked(spots map[string][]entity.NPCSpot, from wayNode, target entity.NPCSpot, x, z float32, allow func(wayHop) bool) (wayHop, bool) {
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
	if h, ok := wayBy(open, from, target, x, z); ok {
		return h, true
	}
	return wayBy(all, from, target, x, z)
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

// wayBy is wayToLocked over the trips hops. Of the trips that start a way of the
// fewest, the one with the least to walk: to its NPC, and from where it lands to
// target for a trip that ends in target's place. Until 2027-01-01 the walk to the
// NPC alone counted, so of a dockmaster's two stops the first listed was named,
// and an ogre was sent by a coach that stopped 17,000 short.
func wayBy(hops []wayHop, from wayNode, target entity.NPCSpot, x, z float32) (wayHop, bool) {
	to := wayNodeOf(target)
	far := wayFar(hops, to)
	if _, ok := far[from]; !ok || from == to {
		return wayHop{}, false
	}
	var best wayHop
	least, found := 0.0, false
	for _, h := range hops {
		if h.at != from {
			continue
		}
		d, ok := far[h.lands]
		if !ok || d+1 != far[from] {
			continue
		}
		walk := math.Hypot(float64(h.from.X-x), float64(h.from.Z-z))
		if h.lands == to {
			walk += math.Hypot(float64(target.X-h.landX), float64(target.Z-h.landZ))
		}
		if !found || walk < least {
			best, least, found = h, walk, true
		}
	}
	return best, found
}

// wayLine is a way mark's detail: the trip and where it leads ("Ride
// Coachman Ronks's coach to Goldfeather Eyrie" for a coach's).
func wayLine(h wayHop, step string) string {
	who := strings.TrimSpace(h.from.Name)
	s := fmt.Sprintf("Travel with %s to %s", who, h.name)
	switch {
	case h.portal:
		s = fmt.Sprintf("Take the %s to %s", who, h.name)
	case h.coach:
		s = fmt.Sprintf("Ride %s's coach to %s", who, h.name)
	}
	if step = strings.TrimSpace(step); step != "" {
		s += ", for: " + step
	}
	return s
}
