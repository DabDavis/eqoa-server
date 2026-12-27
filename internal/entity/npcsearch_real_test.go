package entity

import (
	"fmt"
	"io"
	"log"
	"maps"
	"math"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// npcsearch_real_test.go: the searches that go by where the NPCs are filed
// (npcfind.go), or by the hate set, against the same questions put to every NPC
// as they were until 2026-12-27, over a real server's NPCs (EQOA_REAL_DB), and
// how long each takes.

func TestRealNPCSearchesAsTheWholeMap(t *testing.T) {
	if os.Getenv("EQOA_REAL_DB") == "" {
		t.Skip("EQOA_REAL_DB names a server database")
	}
	log.SetOutput(io.Discard)
	defer log.SetOutput(os.Stderr)
	db := simRealDB(t)
	w := realCompanionWorld(t)
	w.SetGround(nil)
	if err := w.LoadFactions(db); err != nil {
		t.Fatal(err)
	}
	models, err := database.NewNPCStore(db).PlayerModels()
	if err != nil {
		t.Fatal(err)
	}
	races := map[uint32]int{}
	for m := range models {
		races[m] = int(m % 12) // any race will do: the same for the same body
	}
	w.SetModelRaces(races)
	times, err := db.NPCTimes()
	if err != nil {
		t.Fatal(err)
	}
	rigChecksOff(t)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.syncNPCFindLocked()
	w.eachHaterLocked(func(*NPC) {}) // the start's NPCs let go

	timed := map[string][2]time.Duration{}
	var order []string
	measure := func(what string, was, is func()) {
		if _, ok := timed[what]; !ok {
			order = append(order, what)
		}
		d := timed[what]
		at := time.Now()
		was()
		mid := time.Now()
		is()
		d[0], d[1] = d[0]+mid.Sub(at), d[1]+time.Since(mid)
		timed[what] = d
	}

	// the NPCs of a time of day
	rules := map[string]bool{}
	for k, v := range times {
		rules[k] = v == database.NPCTimeDay
	}
	rules[RowKey(anyRow(w))] = true
	w.times.rules = rules
	var want map[EntityID]bool
	measure("day and night", func() {
		want = map[EntityID]bool{}
		for id, npc := range w.NPCs {
			if day, ok := w.npcTimeOfLocked(npc); ok {
				want[id] = day
			}
		}
	}, func() { w.scanNPCTimesLocked(time.Now()) })
	if !maps.Equal(want, w.times.npcs) || len(want) < 10 {
		t.Errorf("day and night: %d NPCs, every one asked %d", len(w.times.npcs), len(want))
	}

	// a town's own races
	var own map[string]map[int]int
	measure("towns' races", func() {
		own = map[string]map[int]int{}
		for _, n := range w.NPCs {
			r, ok := w.modelRace[uint32(n.ModelID)]
			if !ok || n.Owner != 0 || n.Dummy != NotDummy {
				continue
			}
			if town := DialogTown(w.npcFactionLocked(n)); town != "" {
				if own[town] == nil {
					own[town] = map[int]int{}
				}
				own[town][r]++
			}
		}
	}, func() { w.townRacesLocked() })
	got := w.townRacesLocked()
	if len(got) != len(own) || len(own) < 5 {
		t.Errorf("%d towns, every NPC asked %d", len(got), len(own))
	}
	for town, c := range own {
		total := 0
		for _, k := range c {
			total += k
		}
		for r, k := range c {
			if share := float64(k) / float64(total); share >= TownResidentShare && !got[town][r] {
				t.Errorf("%s: race %d is %.0f%% of it and none of its own", town, r, share*100)
			}
		}
	}

	// bodies: the size each is worn at, and a pet made after one
	bodies := map[uint32]bool{0xDEADBEEF: true}
	for _, n := range w.NPCs {
		bodies[uint32(n.ModelID)] = true
	}
	for model := range bodies {
		var was, is float32
		measure("a body's size", func() { was = bodySizeByAll(w, model) }, func() { is = w.bodySizeLocked(model) })
		if was != is {
			t.Errorf("body %#x: size %v, every NPC asked %v", model, is, was)
		}
		var pw, pi []EntityID
		measure("a pet's body", func() {
			for _, n := range w.NPCs {
				if !n.Temporary && n.Owner == 0 && uint32(n.ModelID) == model {
					pw = append(pw, n.ServerID)
				}
			}
		}, func() {
			w.eachRowWearingLocked(model, func(n *NPC) {
				if !n.Temporary && n.Owner == 0 && uint32(n.ModelID) == model {
					pi = append(pi, n.ServerID)
				}
			})
		})
		if len(pw) != len(pi) || !maps.Equal(idSet(pw), idSet(pi)) {
			t.Errorf("body %#x: worn by %d rows, every NPC asked %d", model, len(pi), len(pw))
		}
	}

	// names: a pet's template, a copy's original, the one nearest a place
	names, seen := []string{"no such creature", ""}, map[string]bool{}
	for _, n := range w.NPCs {
		if k := strings.ToLower(n.Name); !seen[k] && len(names) < 600 {
			seen[k] = true
			names = append(names, n.Name, strings.ToUpper(n.Name), " "+n.Name)
		}
	}
	for _, name := range names {
		var was, is *NPC
		measure("a name", func() { was = npcByNameByAll(w, name) }, func() { is = w.npcByNameLocked(name) })
		if was != is {
			t.Errorf("%q: %v, every NPC asked %v", name, npcSaid(is), npcSaid(was))
		}
		for _, world := range []uint8{0, 1, 14} {
			measure("a name in a world", func() { was = npcByNameForByAll(w, name, world) }, func() { is = w.npcByNameForLocked(name, world) })
			if was != is {
				t.Errorf("%q in world %d: %v, every NPC asked %v", name, world, npcSaid(is), npcSaid(was))
			}
			var near []*NPC
			measure("those of a name near", func() { near = npcsNearByAll(w, name, world, 0, 12000, 16000, 4000) }, func() {
				l := w.npcsNearInLocked(name, world, 0, 12000, 16000, 4000)
				if len(l) != len(near) {
					t.Errorf("%q near in world %d: %d, every NPC asked %d", name, world, len(l), len(near))
				}
			})
		}
	}

	// a player's death with twenty creatures on it, and one who quit in a fight
	p := &Player{ServerID: 990001, Name: "Jedd"}
	n := 0
	for _, npc := range w.NPCs {
		if n++; n <= 20 {
			w.addThreatLocked(npc, p.ServerID, n)
		}
	}
	on := 0
	measure("who fights a player", func() { on = fightingByAll(w, p) }, func() {
		if got := w.fightingLocked(p); got != on || on == 0 {
			t.Errorf("%d fight it, every NPC asked %d", got, on)
		}
	})
	measure("one off every list", func() { dropByAll(w, p.ServerID) }, func() { w.dropAggroLocked(p.ServerID) })
	if left := fightingByAll(w, p); left != 0 {
		t.Errorf("%d fight it still", left)
	}

	out := fmt.Sprintf("%d NPCs, %d bodies, %d names; ms in all, before and now:", len(w.NPCs), len(bodies), len(names))
	for _, what := range order {
		d := timed[what]
		out += fmt.Sprintf("\n%-24s %10.3f %10.3f", what, float64(d[0])/1e6, float64(d[1])/1e6)
	}
	t.Log(out)
}

func anyRow(w *World) EntityID {
	least := EntityID(math.MaxUint32)
	for id, n := range w.NPCs {
		if !n.Temporary && id < least {
			least = id
		}
	}
	return least
}

func idSet(ids []EntityID) map[EntityID]bool {
	m := make(map[EntityID]bool, len(ids))
	for _, id := range ids {
		m[id] = true
	}
	return m
}

func npcSaid(n *NPC) string {
	if n == nil {
		return "none"
	}
	return fmt.Sprintf("%q (%d)", n.Name, n.ServerID)
}

func bodySizeByAll(w *World, model uint32) float32 {
	count := map[float32]int{}
	for _, n := range w.NPCs {
		if n.Temporary || n.Owner != 0 || uint32(n.ModelID) != model || n.Size <= 0 {
			continue
		}
		count[n.Size]++
	}
	best, most := float32(0), 0
	for s, k := range count {
		if k > most || (k == most && s < best) {
			best, most = s, k
		}
	}
	return best
}

func npcByNameByAll(w *World, name string) (best *NPC) {
	for _, npc := range w.NPCs {
		if npc.Temporary || !strings.EqualFold(npc.Name, name) {
			continue
		}
		if best == nil || best.Dead && !npc.Dead || best.Dead == npc.Dead && npc.ServerID < best.ServerID {
			best = npc
		}
	}
	return best
}

func npcByNameForByAll(w *World, name string, world uint8) (best *NPC) {
	rank := func(npc *NPC) (r int) {
		if w.dungeonTemplateLocked(npc) && world != npc.World {
			r += 4
		}
		if npc.World != world {
			r += 2
		}
		if npc.Dead {
			r++
		}
		return r
	}
	for _, npc := range w.NPCs {
		if npc.Temporary || !strings.EqualFold(npc.Name, name) || contentWants(npc) {
			continue
		}
		if r := rank(npc); best == nil || r < rank(best) || r == rank(best) && npc.ServerID < best.ServerID {
			best = npc
		}
	}
	return best
}

func npcsNearByAll(w *World, name string, world uint8, inst uint32, x, z, reach float32) (out []*NPC) {
	for _, n := range w.NPCs {
		if n.Dead || n.SpawnOnly || n.World != world || !strings.EqualFold(strings.TrimSpace(n.Name), name) ||
			inst != 0 && n.Instance != inst {
			continue
		}
		if distXZ(n.X, n.Z, x, z) <= reach {
			out = append(out, n)
		}
	}
	return out
}

// TestRealNPCListsAsTheWholeMap is the same of what players' menus, maps and
// boards ask of the NPCs' names.
func TestRealNPCListsAsTheWholeMap(t *testing.T) {
	if os.Getenv("EQOA_REAL_DB") == "" {
		t.Skip("EQOA_REAL_DB names a server database")
	}
	log.SetOutput(io.Discard)
	defer log.SetOutput(os.Stderr)
	w := realCompanionWorld(t)
	rigChecksOff(t)
	names := map[string]bool{"no such creature": true}
	var some []string
	for _, n := range w.NPCs {
		if k := strings.ToLower(strings.TrimSpace(n.Name)); !names[k] && len(names) < 2000 {
			names[k] = true
			some = append(some, n.Name, strings.ToUpper(n.Name))
		}
	}
	var blockers []*NPC
	for _, n := range w.NPCs {
		if uint32(n.ModelID) == BlockerBody {
			blockers = append(blockers, n)
		}
	}
	sort.Slice(blockers, func(i, j int) bool { return blockers[i].ServerID < blockers[j].ServerID })
	t.Logf("%d blockers", len(blockers))
	blockers = blockers[:min(len(blockers), 600)]
	// the filing unknown, every question goes to the whole map (npcFind.n); known,
	// to the index: one world asked both ways
	ask := func(whole bool) []string {
		var out []string
		at := time.Now()
		said := func(what string, v any) {
			t.Logf("%-24s %8.3f ms", what, float64(time.Since(at))/1e6)
			out = append(out, fmt.Sprintf("%s: %+v", what, v))
			at = time.Now()
		}
		w.NPCSpotsNamed(names) // its first answer's memory apart
		at = time.Now()
		spots := w.NPCSpotsNamed(names)
		t.Logf("%-24s %8.3f ms", "spots asked", float64(time.Since(at))/1e6)
		rows := 0
		for _, s := range spots {
			rows += len(s)
		}
		if len(spots) < 1500 || rows < 10000 {
			t.Fatalf("%d names' spots, %d in all", len(spots), rows)
		}
		said("spots", spots)
		trips := w.CoachTrips()
		sort.Slice(trips, func(i, j int) bool { return trips[i].From.ID < trips[j].From.ID })
		if len(trips) < 10 {
			t.Fatalf("%d coaches", len(trips))
		}
		said("coach trips", trips)
		said("coach menu", w.GetCoachDestinations("Coachman Hugo", 0))
		said("coaches", w.GetCoachDestinationsEveryWorld(""))
		said("warps", w.GetWarpDestinations("", nil))
		said("warps, asked", w.GetWarpDestinations("Harbormaster Thand", nil))
		said("warp points", w.WarpPoints(nil))
		var boss []BossState
		var one []bool
		for _, n := range some[:400] {
			boss = append(boss, w.BossState(n, 0, time.Unix(1_800_000_000, 0)))
			one = append(one, w.NPCIndividualNamed(n))
		}
		said("bosses", boss)
		said("individuals", one)
		w.mu.Lock()
		defer w.mu.Unlock()
		var alive, near, tour []bool
		for _, n := range some[:400] {
			alive = append(alive, w.rareAliveLocked(database.NPCClassKey(n), &NPC{}))
			tour = append(tour, w.tourNPCLocked(&tourDef{}, n) != nil)
		}
		p := &Player{ServerID: 990001}
		blocker := func(x, y, z float32) bool {
			if whole {
				return nearBlockerByAll(w, p, x, y, z)
			}
			return w.nearBlockerLocked(p, x, y, z)
		}
		for x := float32(2000); x < 26000; x += 1500 {
			for z := float32(2000); z < 36000; z += 1500 {
				near = append(near, blocker(x, 60, z))
			}
		}
		for _, n := range blockers {
			p.World = n.World
			near = append(near, blocker(n.X+2, n.Y+1, n.Z), blocker(n.X+7, n.Y+1, n.Z))
		}
		said("rares, tours, blockers", fmt.Sprint(alive, tour, near))
		spot, f, ok := w.homesBoardSpotLocked()
		said("homes' board", fmt.Sprint(spot, f, ok))
		spot, f, ok = w.dungeonWardenSpotLocked()
		said("wardens", fmt.Sprint(spot, f, ok))
		return out
	}
	w.mu.Lock()
	w.syncNPCFindLocked()
	w.mu.Unlock()
	is := ask(false)
	w.find.n = -1
	t.Log("and of the whole map:")
	was := ask(true)
	if len(is) != len(was) {
		t.Fatalf("%d answers and %d", len(is), len(was))
	}
	for i := range is {
		if is[i] != was[i] {
			t.Errorf("not the same: %.300s\nwhole map: %.300s", is[i], was[i])
		}
	}
}

func nearBlockerByAll(w *World, p *Player, x, y, z float32) bool {
	for _, n := range w.NPCs {
		if uint32(n.ModelID) != BlockerBody || !w.npcSharesLocked(n, p) {
			continue
		}
		if dx, dz := n.X-x, n.Z-z; dx*dx+dz*dz < 6*6 && y > n.Y-1 && y < n.Y+8 {
			return true
		}
	}
	return false
}
