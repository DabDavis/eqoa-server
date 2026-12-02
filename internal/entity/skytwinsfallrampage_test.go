package entity

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// skyTwinsEdge is a raid at the small isle's rim. Raider 0 tanks the twin under
// test, with raiders 2 and 3 beside it, and raider 1 tanks the other farther
// round. Raider 4 is at the landing. Raider 2 has a pet and a mercenary. No
// twin's clock comes round, so each rampage and breath is one the test began. A
// rampage hits for ten swings, to be told from one.
type skyTwinsEdge struct {
	*skyTwinsFallRig
	tested    int // the twin
	pet, merc *NPC
	npcs      int // before any mark
	areas     []skyTwinsArea
}

// skyTwinsArea is one breath or rampage of a twin's. Its hits are on each
// raider, then the pet and the mercenary (a breath's only on raiders), and lost
// is what each lost as it landed.
type skyTwinsArea struct {
	twin          int
	rampage       bool
	began, landed time.Time
	hits, lost    [7]int
}

// skyTwinsEdgeAt is where raiders 0 to 3 stand: each one's direction from the
// isle's middle.
var skyTwinsEdgeAt = [4]float64{-0.19, -1.17, -0.13, -0.25}

// skyTwinsRim is the place in that direction from the small isle's middle, that
// far in from its rim.
func skyTwinsRim(dir float64, in float32) (x, z float32) {
	sin, cos := math.Sincos(dir)
	return isleX + (isleR-in)*float32(sin), isleZ + (isleR-in)*float32(cos)
}

func newSkyTwinsEdge(t *testing.T, twin int) *skyTwinsEdge {
	t.Helper()
	e := &skyTwinsEdge{skyTwinsFallRig: newSkyTwinsFall(t, 5, skyTwinsIsle{}), tested: twin}
	w := e.w
	skyTwinsTestSign(w)
	for k := range e.f.bosses {
		tmpl := skyTwinsTraits(t, k, skyTwinsRampager())
		tmpl.areaRampage.Every, tmpl.areaRampage.First, tmpl.areaRampage.DamagePct = 1000, 1000, 1000
		tmpl.abilities = []templateAbility{{TemplateAbility: database.TemplateAbility{Kind: database.AbilityAoE},
			every: time.Hour, first: time.Hour, pinned: skyTwinsTestBreath(990002+k, "Test Breath", StatFR)}}
		e.twin(k).tmpl = tmpl
	}
	for k, dir := range skyTwinsEdgeAt {
		x, z := skyTwinsRim(dir, 0.5)
		e.stand(k, x, z)
	}
	w.mu.Lock()
	owner := e.ps[2]
	g := w.groups[owner.GroupID] // full, with no place for a mercenary
	g.Members = slices.DeleteFunc(g.Members, func(id EntityID) bool { return id == owner.ServerID })
	owner.GroupID = 0
	e.pet = &NPC{ServerID: 940101, Name: "Pet", Level: 60, Owner: owner.ServerID, World: 19, Instance: e.in.id,
		X: owner.X, Y: isleY, Z: owner.Z - 2, HP: skyTwinsTestHP, MaxHP: skyTwinsTestHP}
	w.putNPCLocked(e.pet)
	w.SpatialIndex.Insert(e.pet.ServerID, e.pet.X, e.pet.Z)
	w.pets = map[EntityID]*petState{owner.ServerID: {owner: owner, npc: e.pet, stance: petPassive}}
	kit := MercKit{Class: 0, Level: 60, Name: "Merc", Base: [7]int{300, 100, 100, 300},
		Gear: Gear{WeaponCond: 1, WeaponDamage: 60, MaxHP: skyTwinsTestHP}}
	e.merc = w.spawnMercLocked(owner, 1, kit, MercPassive, e.now).npc
	e.merc.Instance = e.in.id
	e.npcs = len(w.NPCs)
	w.mu.Unlock()
	e.hate(twin, 50_000, 100, 300, 200, 100)
	e.hate(1-twin, 100, 50_000, 300, 200, 100)
	e.run(8*time.Second, e.watch(e.targets(0, 1)))
	x, z := skyTwinsRim(skyTwinsEdgeAt[0], 6)
	e.put(e.twin(twin), x, z)
	return e
}

// put takes a twin there, and the world's index with it.
func (e *skyTwinsEdge) put(n *NPC, x, z float32) {
	e.w.mu.Lock()
	defer e.w.mu.Unlock()
	e.w.SpatialIndex.Update(n.ServerID, n.X, n.Z, x, z)
	n.X, n.Z = x, z
}

// targets is watch's: the tested twin's and the other's.
func (e *skyTwinsEdge) targets(its, others int) (out [2]int) {
	out[e.tested], out[1-e.tested] = its, others
	return out
}

// leap has a raider run off the rim: its next report is the first of its fall.
func (e *skyTwinsEdge) leap(k int) {
	d := e.divers[k]
	d.offAt, d.landing = time.Time{}, time.Time{}
	d.toX, d.toZ = skyTwinsRim(skyTwinsEdgeAt[k], -40)
}

func (e *skyTwinsEdge) health() (hp [7]int) {
	for k, p := range e.ps {
		hp[k] = p.HP
	}
	hp[5], hp[6] = e.pet.HP, e.merc.HP
	return hp
}

// said is how many times chat has told each raider what.
func (e *skyTwinsEdge) said(what string) (n [5]int) {
	for k, d := range e.divers {
		for _, line := range d.lines {
			if strings.Contains(line, what) {
				n[k]++
			}
		}
	}
	return n
}

func (e *skyTwinsEdge) marks() (n int) {
	for _, m := range e.w.NPCs {
		if m.Temporary && m.ModelID == 0 && m.Owner == 0 { // the mercenary is bodiless here too
			n++
		}
	}
	return n
}

// step is a tick. It records each breath and rampage. It checks that a rampage
// hits only as it lands, that a return leaves the fight as it was, and that the
// only marks are those of a warning under way.
func (e *skyTwinsEdge) step() {
	e.t.Helper()
	f, w := e.f, e.w
	var was [5]skyTwinsFallState
	for k, p := range e.ps {
		was[k] = e.state(p)
	}
	const rampages, breaths = "goes on a RAMPAGE!", "Test Breath hits you for "
	hp, cast, coming := e.health(), f.areaCast, f.rampage
	ramped, breathed := e.said(rampages), e.said(breaths)
	e.tick()

	var area *skyTwinsArea // what landed
	if cast != nil && f.areaCast != cast || coming != 0 && f.rampage != coming {
		area = &e.areas[len(e.areas)-1]
		if area.rampage != (coming != 0) || !area.landed.IsZero() {
			e.t.Fatalf("two attacks were on their way at once, the last %+v", *area)
		}
		if f.nextArea.Equal(e.now.Add(skyTwinsAreaGap)) {
			area.landed = e.now
		} else {
			area = nil // called off
		}
	}
	rampage := area != nil && area.rampage
	swing, most := 0, 0
	for k := range f.bosses {
		if n := w.skyTwinLocked(f, k); n != nil && !n.Dead {
			most = max(most, w.skyTwinsMeleeLocked(n, 700))
			if n.ServerID == coming {
				swing = w.skyTwinsMeleeLocked(n, 700)
			}
		}
	}
	rampedNow, breathedNow := e.said(rampages), e.said(breaths)
	for k, left := range e.health() {
		if k >= len(e.ps) && e.ps[2].IsDead() {
			break // its pets have gone too
		}
		lost := hp[k] - left
		if !rampage && lost >= 5*most {
			e.t.Errorf("%d lost %d with no rampage landing", k, lost)
		}
		if area != nil {
			area.lost[k] = lost
		}
		if rampage {
			area.hits[k] = int(math.Round(float64(lost) / float64(10*swing)))
		}
		if k >= len(e.ps) {
			continue
		}
		told := rampedNow[k] - ramped[k]
		if rampage && told != area.hits[k] || !rampage && told != 0 {
			e.t.Errorf("raider %d was told of %d rampages, and lost %d", k, told, lost)
		}
		if told = breathedNow[k] - breathed[k]; told == 0 {
			continue
		}
		if area == nil || rampage {
			e.t.Errorf("a breath hit raider %d %d times with none landing", k, told)
		} else {
			area.hits[k] = told
		}
	}
	if f.areaCast != nil && f.areaCast != cast {
		e.areas = append(e.areas, skyTwinsArea{twin: f.index(f.areaCast.npc), began: e.now})
	}
	if f.rampage != 0 && f.rampage != coming {
		e.areas = append(e.areas, skyTwinsArea{twin: f.index(w.NPCs[f.rampage]), rampage: true, began: e.now})
	}

	for k, d := range e.divers {
		if d.landing.Equal(e.now) {
			e.same(fmt.Sprintf("raider %d's return", k), was[k], e.state(e.ps[k]))
		}
	}
	ring := 0
	if f.rampage != 0 {
		ring = skyTwinsRingMarks
	}
	for _, a := range e.areas {
		if a.rampage && !a.landed.IsZero() && e.now.Before(a.landed.Add(skyTwinsRingTail)) && f.active {
			ring = skyTwinsRingMarks
		}
	}
	if len(f.rampageWarn.marks) != ring || e.marks() != ring+len(f.warn.marks) {
		e.t.Errorf("%d marks stand, %d of them a ring's and %d a breath's, want a ring of %d", e.marks(),
			len(f.rampageWarn.marks), len(f.warn.marks), ring)
	}
}

// play steps through these times, calling do before each.
func (e *skyTwinsEdge) play(from, to time.Duration, do func(at time.Duration)) {
	e.t.Helper()
	for at := from; at <= to; at += 100 * time.Millisecond {
		do(at)
		e.step()
	}
}

// rampage has a twin begin its rampage's warning in its next turn at its enemy.
func (e *skyTwinsEdge) rampage(twin int) { e.twin(twin).fight().rampNext = e.now }

// clean checks that no mark of any kind is left, and nothing is on its way.
func (e *skyTwinsEdge) clean() {
	e.t.Helper()
	f := e.f
	if n := e.marks(); n != 0 || len(f.warn.marks)+len(f.rampageWarn.marks) != 0 || len(e.w.NPCs) > e.npcs {
		e.t.Errorf("%d marks are left (a breath's %v, a ring's %v), and %d creatures of %d", n, f.warn.marks,
			f.rampageWarn.marks, len(e.w.NPCs), e.npcs)
	}
	if f.rampage != 0 || f.areaCast != nil {
		e.t.Errorf("%d is still to rampage, and a breath to land is %v", f.rampage, f.areaCast != nil)
	}
}

// Falls and returns in the three seconds of a twin's rampage warning. It hits
// whoever the server has in its reach as it lands. One still falling is where
// they left the ground. One who is back is at the landing, in the same tick
// too, as returns come first. No return moves threat, a target, the pull or
// the roster, and the ring is gone each time.
func TestSkyTwinsFallsInARampageWarning(t *testing.T) {
	const tick, asItLands = 100 * time.Millisecond, skyTwinsRampageWarn - skyTwinsFallAfter
	type times map[int]time.Duration // a raider's, from the warning's start
	for _, tc := range []struct {
		name        string
		leaps, dies times
		keepsUp     bool   // raider 3 keeps beside the twin
		hits        [7]int // -1 where it depends on how far a pet has followed
	}{
		{"no one falls", nil, nil, false, [7]int{1, 0, 1, 1, 0, 1, 1}},
		{"its tank is falling", times{0: time.Second}, nil, false, [7]int{1, 0, 1, 1, 0, 1, 1}},
		{"a raider beside it is falling", times{2: time.Second}, nil, false, [7]int{1, 0, 1, 1, 0, 1, 1}},
		{"all beside it are falling", times{0: time.Second, 2: 2 * time.Second, 3: 2900 * time.Millisecond}, nil, false, [7]int{1, 0, 1, 1, 0, 1, 1}},
		{"a raider is back a tick after", times{2: asItLands + tick}, nil, false, [7]int{1, 0, 1, 1, 0, 1, 1}},
		{"a raider is back as it lands", times{2: asItLands}, nil, false, [7]int{1, 0, 0, 1, 0, 1, 1}},
		{"a raider is back a tick before", times{2: asItLands - tick}, nil, false, [7]int{1, 0, 0, 1, 0, -1, -1}},
		{"a raider is back long before", times{2: -time.Second}, nil, false, [7]int{1, 0, 0, 1, 0, -1, -1}},
		{"its tank is back a tick after", times{0: asItLands + tick}, nil, false, [7]int{1, 0, 1, 1, 0, 1, 1}},
		{"its tank is back as it lands", times{0: asItLands}, nil, false, [7]int{0, 0, 1, 1, 0, 1, 1}},
		{"its tank is back long before", times{0: -time.Second}, nil, true, [7]int{0, 0, 0, 1, 0, 0, 0}},
		{"the other's tank is falling", times{1: time.Second}, nil, false, [7]int{1, 0, 1, 1, 0, 1, 1}},
		{"the other's tank is back", times{1: -time.Second}, nil, false, [7]int{1, 0, 1, 1, 0, 1, 1}},
		{"both tanks are back", times{0: -time.Second, 1: 0}, nil, true, [7]int{0, 0, 0, 1, 0, 0, 0}},
		{"a raider dies falling", times{2: time.Second}, times{2: 2 * time.Second}, false, [7]int{1, 0, 0, 1, 0, -1, -1}},
		{"its tank dies falling", times{0: time.Second}, times{0: 2 * time.Second}, false, [7]int{0, 0, 1, 1, 0, 1, 1}},
		{"the other's tank dies falling", times{1: time.Second}, times{1: 2 * time.Second}, false, [7]int{1, 0, 1, 1, 0, 1, 1}},
	} {
		for twin, name := range []string{"Talon", "Bulwark"} {
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				e := newSkyTwinsEdge(t, twin)
				e.fallsAndLands(tc.leaps, tc.dies, tc.keepsUp)
				for k, want := range tc.hits {
					if got := e.areas[0].hits[k]; want >= 0 && got != want || got > 1 {
						t.Errorf("it hit %d %d times, want %d (hits %v, lost %v)", k, got, want, e.areas[0].hits, e.areas[0].lost)
					}
				}
			})
		}
	}
}

// fallsAndLands begins a rampage of the tested twin and has raiders leap and
// die at these times from then on. It checks where the server has each faller
// as it lands, each return, and all that a return must leave.
func (e *skyTwinsEdge) fallsAndLands(leaps, dies map[int]time.Duration, keepsUp bool) {
	e.t.Helper()
	n, start, before := e.twin(e.tested), time.Time{}, e.state(e.ps[0])
	var ground [5][3]float32 // where each left it
	e.play(-2*time.Second, 10*time.Second, func(at time.Duration) {
		if !e.f.active || e.f.evaded {
			e.t.Fatalf("the fight had reset by %v", at)
		}
		for k, p := range e.ps {
			if leap, ok := leaps[k]; ok && at == leap {
				ground[k] = [3]float32{p.X, p.Y, p.Z}
				e.leap(k)
			}
			if die, ok := dies[k]; ok && at == die {
				e.kill(k)
			}
			if place := [3]float32{p.X, p.Y, p.Z}; !p.twinsFall.since.IsZero() && place != ground[k] {
				e.t.Fatalf("raider %d falls at %v, and the server moved them from %v to %v", k, at, ground[k], place)
			}
		}
		if at == 0 {
			start = e.now.Add(100 * time.Millisecond)
			e.rampage(e.tested)
		}
		if keepsUp && at < skyTwinsRampageWarn {
			e.divers[3].toX, e.divers[3].toZ = n.X+2, n.Z
		}
	})
	if len(e.areas) != 1 || e.areas[0].twin != e.tested || !e.areas[0].began.Equal(start) ||
		!e.areas[0].landed.Equal(start.Add(skyTwinsRampageWarn)) {
		e.t.Fatalf("the rampages were %+v, want one begun at %v and landed", e.areas, start)
	}
	lines, target := e.said(skyTwinsFallLine), [2]int{0, 1}
	for k, d := range e.divers {
		leap, returns := leaps[k]
		_, died := dies[k]
		want := 0
		if returns && !died {
			want = 1
			if at := d.landing.Sub(start); at != leap+skyTwinsFallAfter {
				e.t.Errorf("raider %d leapt at %v and was returned at %v", k, leap, at)
			}
		}
		if d.teleports != want || lines[k] != want {
			e.t.Errorf("raider %d had %d returns and %d lines, want %d", k, d.teleports, lines[k], want)
		}
		if died && k < 2 {
			target[k] = 2 // the next on its list
		}
	}
	if e.f.defeated[1-e.tested] {
		target[1] = -1
	}
	e.watch(e.targets(target[0], target[1]))()
	if len(dies) == 0 {
		e.same("ten seconds on", before, e.state(e.ps[0]))
	}
	e.clean()
}

// The same with only the survivor left: its rampage has the bonuses it keeps.
func TestSkyTwinsFallsInTheSurvivorsRampageWarning(t *testing.T) {
	for twin, name := range []string{"Talon", "Bulwark"} {
		for _, tc := range []struct {
			name    string
			leaps   map[int]time.Duration
			keepsUp bool
			hits    [7]int
		}{
			{"its tank is falling", map[int]time.Duration{0: time.Second}, false, [7]int{1, 0, 1, 1, 0, 1, 1}},
			{"its tank is back", map[int]time.Duration{0: -time.Second}, true, [7]int{0, 0, 0, 1, 0, 0, 0}},
			{"a raider is back as it lands", map[int]time.Duration{2: 500 * time.Millisecond}, false, [7]int{1, 0, 0, 1, 0, 1, 1}},
			{"the dead twin's tank is falling", map[int]time.Duration{1: time.Second}, false, [7]int{1, 0, 1, 1, 0, 1, 1}},
		} {
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				e := newSkyTwinsEdge(t, twin)
				n, other := e.twin(twin), e.twin(1-twin)
				e.w.mu.Lock()
				n.HP, other.HP = n.MaxHP*8/10, 0
				e.w.killNPC(other)
				e.w.mu.Unlock()
				locked, health := e.f.locked, e.f.healthBonus
				if math.Abs(locked) < 0.01 || health[twin] != 0.8 {
					t.Fatalf("the survivor keeps %.3f for distance and %v for health", locked, health)
				}
				e.fallsAndLands(tc.leaps, nil, tc.keepsUp)
				if e.f.locked != locked || e.f.healthBonus != health {
					t.Errorf("its bonuses went from %.3f and %v to %.3f and %v", locked, health, e.f.locked, e.f.healthBonus)
				}
				hit := 10 * int(math.Round(700*(1+locked)*1.8))
				if got := e.areas[0]; got.hits != tc.hits || got.lost[3] != hit { // raider 3 takes nothing else
					t.Errorf("it hit %v for %v, want %v for %d", got.hits, got.lost, tc.hits, hit)
				}
			})
		}
	}
}

// A return can put a raider in a rampage's reach. Whoever is at the landing as
// it lands is hit there, once, and one still falling far off is not.
func TestSkyTwinsReturnIntoARampage(t *testing.T) {
	for twin, name := range []string{"Talon", "Bulwark"} {
		for leap, hits := range map[time.Duration]int{0: 1, 400 * time.Millisecond: 1, 500 * time.Millisecond: 1, 600 * time.Millisecond: 0} {
			e := newSkyTwinsEdge(t, twin)
			e.stand(0, e.home.X+3, e.home.Z+4)
			e.put(e.twin(twin), e.home.X, e.home.Z+5)
			e.fallsAndLands(map[int]time.Duration{2: leap}, nil, false)
			if got, want := e.areas[0].hits, [7]int{1, 0, hits, 0, 1, 0, 0}; got != want {
				t.Errorf("%s, with a raider who leaps %v into the warning: it hit %v, want %v", name, leap, got, want)
			}
		}
	}
}

// A twin that is rooted can't follow its tank to the rim. A tank kept there out
// of both its melee and its rampage's reach is not hit in the fall.
func TestSkyTwinsRampageMissesAFallerOutOfReach(t *testing.T) {
	for twin, name := range []string{"Talon", "Bulwark"} {
		e := newSkyTwinsEdge(t, twin)
		n, p := e.twin(twin), e.ps[0]
		for k, in := range map[int]float32{0: 4, 3: 15} {
			x, z := skyTwinsRim(skyTwinsEdgeAt[0], in)
			e.stand(k, x, z)
		}
		x, z := skyTwinsRim(skyTwinsEdgeAt[0], 12)
		e.put(n, x, z)
		n.Effects = append(n.Effects, &ActiveEffect{SpellID: 9401, Name: "Root", Root: true, Until: e.now.Add(time.Minute)})
		e.play(0, 5*time.Second, func(at time.Duration) {
			switch at {
			case 0:
				e.rampage(twin)
			case 300 * time.Millisecond:
				e.leap(0)
			case skyTwinsRampageWarn:
				if off := distXZ(p.X, p.Z, n.X, n.Z); p.twinsFall.since.IsZero() || off < 11 || off > 12.5 {
					t.Fatalf("%s's tank has been falling since %v, %.1f from it", name, p.twinsFall.since, off)
				}
			}
		})
		if len(e.areas) != 1 || e.areas[0].landed.IsZero() || e.areas[0].hits[0] != 0 || e.areas[0].hits[3] != 1 {
			t.Errorf("%s's rampages were %+v, want one that hits raider 3 and not its tank", name, e.areas)
		}
		e.watch(e.targets(0, 1))()
		e.clean()
	}
}

// A wipe whose last raider dies falling, in a warning: the rampage is called
// off, the dead are not returned, and the ring is gone at once.
func TestSkyTwinsWipeWithAFallerInARampageWarning(t *testing.T) {
	for twin, name := range []string{"Talon", "Bulwark"} {
		e := newSkyTwinsEdge(t, twin)
		e.play(0, 6*time.Second, func(at time.Duration) {
			switch at {
			case 0:
				e.rampage(twin)
			case 500 * time.Millisecond:
				e.leap(2)
			case time.Second:
				for _, k := range []int{0, 1, 3, 4} {
					e.kill(k)
				}
			case 2 * time.Second:
				if !e.f.active || e.f.rampage == 0 || e.ps[2].twinsFall.since.IsZero() {
					t.Fatalf("%s: with one raider left, falling since %v: active %v, rampaging %d", name,
						e.ps[2].twinsFall.since, e.f.active, e.f.rampage)
				}
				e.kill(2)
			case 2100 * time.Millisecond:
				if e.f.active || e.in.raidPull != nil || e.marks() != 0 {
					t.Fatalf("%s: a tick after the wipe, active %v, a roster of %d and %d marks", name, e.f.active,
						len(e.in.raidPull), e.marks())
				}
			}
		})
		if len(e.areas) != 1 || !e.areas[0].landed.IsZero() || e.said(skyTwinsFallLine) != [5]int{} {
			t.Errorf("%s: after a wipe, %+v, and told of returns %v", name, e.areas, e.said(skyTwinsFallLine))
		}
		e.clean()
	}
}

// A breath lands before the returns of its tick. A target returned in that
// tick or later is hit where they left the ground, with whoever is beside
// them there. One returned a tick earlier is hit at the landing instead.
func TestSkyTwinsFallReturnedAsABreathLands(t *testing.T) {
	const asItLands = 3*time.Second + castLand - skyTwinsFallAfter
	for twin, name := range []string{"Talon", "Bulwark"} {
		for leap, hits := range map[time.Duration][7]int{
			asItLands - 100*time.Millisecond: {1, 0, 0, 0, 1},
			asItLands:                        {1, 0, 1, 1, 0},
			asItLands + 100*time.Millisecond: {1, 0, 1, 1, 0},
		} {
			e := newSkyTwinsEdge(t, twin)
			e.play(0, 8*time.Second, func(at time.Duration) {
				if at == 0 {
					e.twin(twin).fight().next[0] = e.now
				}
				if at == leap {
					e.leap(0)
				}
			})
			if len(e.areas) != 1 || e.areas[0].rampage || e.areas[0].hits != hits {
				t.Errorf("%s, its tank leaping %v into a breath: %+v, want hits %v", name, leap, e.areas, hits)
			}
			if got := e.said(skyTwinsFallLine); got != [5]int{1} {
				t.Errorf("%s, its tank leaping %v into a breath: told of returns %v", name, leap, got)
			}
			e.watch(e.targets(0, 1))()
			e.clean()
		}
	}
}

// A breath and a rampage next to each other, either first and of either twin,
// with a fall and return of each one's target and of another raider. Both land,
// once each and at least 4 seconds apart. Unless the second's twin has to run
// to its returned target, it comes no later than that. The breath hits its
// returned target once. The rampage misses its own, unless the return puts
// them in its reach.
func TestSkyTwinsFallsBetweenABreathAndARampage(t *testing.T) {
	for _, rampageFirst := range []bool{false, true} {
		for twins := range 4 {
			first, second := twins/2, twins%2
			t.Run(fmt.Sprintf("a rampage first %v, twin %d then twin %d", rampageFirst, first, second), func(t *testing.T) {
				e := newSkyTwinsEdge(t, first)
				before := e.state(e.ps[0])
				begin := func(twin int, rampage bool) {
					if rampage {
						e.rampage(twin)
					} else {
						e.twin(twin).fight().next[0] = e.now
					}
				}
				target, leapt := 0, false // the second's
				if second != first {
					target = 1
				}
				e.play(-time.Second, 30*time.Second, func(at time.Duration) {
					switch {
					case at == -time.Second:
						e.leap(0) // the first's target, back halfway into it
					case at == 0:
						begin(first, rampageFirst)
					case at > 0 && len(e.areas) == 1:
						begin(second, !rampageFirst) // as soon as it can
					case len(e.areas) == 2 && !leapt:
						leapt = true
						if e.leap(target); target == 0 { // from the landing: into the air at once
							d := e.divers[0]
							d.x, d.z = d.toX, d.toZ
						}
					}
					if at == 2500*time.Millisecond {
						e.leap(2) // back between the two
					}
				})
				if len(e.areas) != 2 {
					t.Fatalf("%d attacks began, want 2: %+v", len(e.areas), e.areas)
				}
				for k, a := range e.areas {
					if a.twin != []int{first, second}[k] || a.rampage != (rampageFirst == (k == 0)) || a.landed.IsZero() {
						t.Errorf("attack %d was %+v", k, a)
					}
					for who, n := range a.hits {
						if n > 1 {
							t.Errorf("attack %d hit %d %d times", k, who, n)
						}
					}
				}
				a, b := e.areas[0], e.areas[1]
				gap, soonest := b.landed.Sub(a.landed), 4*time.Second
				if rampageFirst {
					soonest += 3*time.Second + castLand
				}
				if gap < soonest || first != second && gap != soonest || b.began.Before(a.landed) {
					t.Errorf("they landed %v apart, the second begun %v after the first landed, want %v apart", gap,
						b.began.Sub(a.landed), soonest)
				}
				want := [2]int{0, 0}
				for k, rampage := range []bool{rampageFirst, !rampageFirst} {
					if !rampage || k == 1 && target == 0 { // a breath, or a rampage beside the landing
						want[k] = 1
					}
				}
				if got := [2]int{a.hits[0], b.hits[target]}; got != want {
					t.Errorf("they hit their targets %v times, want %v", got, want)
				}
				returns := [5]int{1, 0, 1}
				returns[target]++
				if got := e.said(skyTwinsFallLine); got != returns {
					t.Errorf("told of returns %v, want %v", got, returns)
				}
				e.same("after it all", before, e.state(e.ps[0]))
				e.watch(e.targets(0, 1))()
				e.clean()
			})
		}
	}
}
