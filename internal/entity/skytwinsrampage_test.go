package entity

import (
	"encoding/binary"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
)

// skyTwinsTestSign puts the raid's sign in its room, for the marks to copy.
func skyTwinsTestSign(w *World) {
	sign := &NPC{ServerID: 930903, Name: SkyTwinsSignName, Level: 65, World: 19, NPCType: 0x180, HP: 1, MaxHP: 1,
		ModelID: 1786918188, Size: 1, X: 5109, Y: 235.871, Z: 5715, SpawnX: 5109, SpawnY: 235.871, SpawnZ: 5715}
	w.putNPCLocked(sign)
	w.SpatialIndex.Insert(sign.ServerID, sign.X, sign.Z)
}

func skyTwinsRampager() *ClassTemplate {
	return &ClassTemplate{ClassTemplate: database.ClassTemplate{MeleeFixed: 700, MeleePct: 100, TakenPct: 100},
		areaRampage: &database.TemplateAbility{Kind: database.AbilityRampage, Every: 32, First: 20, Radius: 10, DamagePct: 100}}
}

// newSkyTwinsRampage is a pull at even health and neutral distance, the raider's
// side in reach of twin i, with the sign placed.
func newSkyTwinsRampage(t *testing.T, i int) (*skyTwinsSide, *NPC) {
	t.Helper()
	s := newSkyTwinsSide(t)
	skyTwinsTestSign(s.w)
	for k := range 2 {
		s.twin(k).tmpl = skyTwinsTraits(t, k, skyTwinsRampager())
	}
	twin := s.twin(i)
	s.w.updateAggro(twin, s.p.ServerID, 10)
	s.apart(skyTwinsNeutral)
	for k := range 2 { // the world's index holds no place below 0, where part of a ring would be
		s.move(s.twin(k), 500, s.twin(k).Z+500)
	}
	s.stand(twin)
	s.move(s.charmed.npc, 900, 900) // out of it: one pet is enough
	s.w.encounterSystem(s.now)      // the pull's own lines
	drain(s.ss[0])
	return s, twin
}

// warn begins n's rampage warning now, and reports when it lands.
func (s *skyTwinsSide) warn(n *NPC, now time.Time) time.Time {
	s.t.Helper()
	n.fight().rampNext = now
	s.w.areaRampageTurnLocked(n, s.p.ServerID, now)
	if f := s.in.skyTwins; f.rampage != n.ServerID || !f.rampageLands.Equal(now.Add(skyTwinsRampageWarn)) {
		s.t.Fatalf("%s did not begin to rampage: %d is, landing %v", n.Name, f.rampage, f.rampageLands)
	}
	return now.Add(skyTwinsRampageWarn)
}

// took is what the player, the pet and the mercenary have taken.
func (s *skyTwinsSide) took() [3]int {
	return [3]int{skyTwinsTestHP - s.p.HP, skyTwinsTestHP - s.pet.npc.HP, skyTwinsTestHP - s.merc.npc.HP}
}

func (s *skyTwinsSide) marks() (out []*NPC) {
	for _, n := range s.w.NPCs {
		if n.Temporary && n.Instance == s.in.id && n.ModelID == 0 && n.Owner == 0 { // the mercenary is bodiless here too
			out = append(out, n)
		}
	}
	return out
}

func (s *skyTwinsSide) movePlayer(p *Player, x, y, z float32) { skyTwinsStep(s.w, p, x, y, z) }

// The warning from its clock to its end: one line, a ring of marks that follows
// the target and casts once, no damage until it lands, and the next one 16 s on.
func TestSkyTwinsRampageWarning(t *testing.T) {
	for i, name := range []string{"Talon", "Bulwark"} {
		t.Run(name, func(t *testing.T) {
			s, twin := newSkyTwinsRampage(t, i)
			w, f, sess := s.w, s.in.skyTwins, s.ss[0]
			turn := func(d time.Duration) { w.areaRampageTurnLocked(twin, s.p.ServerID, s.now.Add(d)) }
			turn(0) // its clock's start
			first := 20*time.Second - skyTwinsRampageWarn
			turn(first - time.Millisecond)
			if f.rampage != 0 || len(s.marks()) != 0 {
				t.Fatal("the warning came before its time")
			}
			turn(first)
			start := s.now.Add(first)
			lands := start.Add(skyTwinsRampageWarn)
			if f.rampage != twin.ServerID || !f.rampageLands.Equal(s.now.Add(20*time.Second)) {
				t.Fatalf("the rampage lands at %v, want 20 s in as before", f.rampageLands.Sub(s.now))
			}
			line := twin.Name + " is about to rampage on " + s.p.Name + ". Spread from the target!"
			if got := skyTwinsChat(t, sess); !slices.Equal(got, []string{line}) {
				t.Fatalf("chat said %q, want %q alone", got, line)
			}
			if got := len(s.marks()); got != skyTwinsRingMarks || w.dungeonAliveLocked(s.in) != 2 {
				t.Fatalf("%d marks and %d creatures to kill, want %d and 2", got, w.dungeonAliveLocked(s.in), skyTwinsRingMarks)
			}
			for _, m := range s.marks() {
				if dungeonKillable(m) || m.tmpl != nil || m.skyTwins != nil || m.NPCType != 0x180 || m.Size != 1 || slices.Contains(s.in.npcs, m.ServerID) {
					t.Fatalf("a mark is more than a mark: %+v", m)
				}
			}
			casts := func() (n int) {
				for _, m := range drain(sess) {
					if opOfMsg(m) == protocol.OpcodeCastingCombat && binary.LittleEndian.Uint32(m[len(m)-4:]) == skyTwinsRingFX {
						// past their going, so that the burst at its end never shows
						want := skyTwinsRampageWarn - skyTwinsWarnFrom + skyTwinsRingTail + skyTwinsRingOver
						if ms := binary.LittleEndian.Uint32(m[len(m)-8:]); ms != uint32(want.Milliseconds()) {
							t.Errorf("a mark's cast lasts %d ms, want %d", ms, want.Milliseconds())
						}
						n++
					}
				}
				return n
			}
			w.encounterSystem(start.Add(skyTwinsWarnFrom - time.Millisecond))
			if n := casts(); n != 0 {
				t.Fatalf("%d casts before the marks are in view", n)
			}
			w.visibilitySystem()
			twin.Facing++
			s.move(twin, twin.X+2, twin.Z)
			s.movePlayer(s.p, s.p.X+1, s.p.Y, s.p.Z+1)
			w.encounterSystem(start.Add(skyTwinsWarnFrom))
			if n := casts(); n != skyTwinsRingMarks {
				t.Fatalf("a raider was sent %d of the ring's %d casts", n, skyTwinsRingMarks)
			}
			turns := map[int]bool{}
			for _, m := range s.marks() {
				if d := distXZ(m.X, m.Z, s.p.X, s.p.Z); math.Abs(float64(d)-10) > 0.01 || m.Y != s.p.Y {
					t.Errorf("a mark stands %.2f from the target and %.2f over it, want a radius of 10", d, m.Y-s.p.Y)
				}
				turns[int(math.Round(float64(headingTo(m.X-s.p.X, m.Z-s.p.Z))*skyTwinsRingMarks/math.Pi))] = true
			}
			if len(turns) != skyTwinsRingMarks {
				t.Errorf("the marks stand at %d places round the target, want %d", len(turns), skyTwinsRingMarks)
			}
			turn(first + time.Second)
			w.encounterSystem(lands.Add(-time.Millisecond))
			if n := casts(); n != 0 {
				t.Errorf("%d casts more than one a mark", n)
			}
			if got := s.took(); got != [3]int{} {
				t.Fatalf("before it lands, it took %v", got)
			}
			hit := w.skyTwinsMeleeLocked(twin, 700) // at the bonus of where it has moved to
			each := [3]int{hit, hit, hit}
			w.encounterSystem(lands)
			if got := s.took(); got != each {
				t.Fatalf("it took %v of the player, pet and mercenary, want %d each", got, hit)
			}
			if got := skyTwinsChat(t, sess); !slices.Equal(got, []string{twin.Name + " goes on a RAMPAGE!"}) {
				t.Errorf("as it landed, chat said %q", got)
			}
			w.encounterSystem(lands.Add(skyTwinsRingTail - time.Millisecond))
			if got := len(s.marks()); got != skyTwinsRingMarks {
				t.Fatalf("%d marks just after it lands, want %d", got, skyTwinsRingMarks)
			}
			w.encounterSystem(lands.Add(skyTwinsRingTail))
			if got := len(s.marks()); got != 0 {
				t.Fatalf("%d marks left", got)
			}
			next := 32 * time.Second / skyTwinsRampageFaster // its template's 32 s, twice as often
			turn(first + next - time.Millisecond)
			if f.rampage != 0 || s.took() != each {
				t.Fatalf("the next came less than %v after it", next)
			}
			turn(first + next)
			if f.rampage == 0 || !f.rampageLands.Equal(lands.Add(next)) {
				t.Fatalf("the next does not land %v after it", next)
			}
		})
	}
}

// skyTwinsFloors is ground with these floors at each place.
type skyTwinsFloors func(x, z float32) []float32

// Floor is the highest no more than a step over y, as the baked ground's is.
func (g skyTwinsFloors) Floor(_ uint8, x, y, z float32) (h float32, ok bool) {
	for _, f := range g(x, z) {
		if f <= y+floorStepUp && (!ok || f > h) {
			h, ok = f, true
		}
	}
	return h, ok
}

// A ring's marks stand on the floor within 4 of the target's height. With
// more separation or no floor, the marks stand at the target's height.
func TestSkyTwinsRingOnUnevenGround(t *testing.T) {
	for _, tc := range []struct {
		name   string
		floors []float32 // east of the target, over its own flat floor
		want   float32
	}{
		{"flat", []float32{0}, 0},
		{"a step up", []float32{1.5}, 1.5},
		{"a step up past a creature's own", []float32{3}, 3},
		{"the highest step up", []float32{4}, 4},
		{"a step up too high", []float32{4.1}, 0},
		{"a step down", []float32{-3}, -3},
		{"the lowest step down", []float32{-4}, -4},
		{"a step down too low", []float32{-4.1}, 0},
		{"no floor, past the rim", nil, 0},
		{"a floor far under the rim", []float32{-19}, 0},
		{"a floor overhead", []float32{0, 6}, 0},
		{"only a floor overhead", []float32{6}, 0},
		{"a ledge over a floor", []float32{-1, 3}, 3},
		{"a floor overhead, over a step down", []float32{-3, 6}, -3},
	} {
		for i := range 2 {
			s, twin := newSkyTwinsRampage(t, i)
			p := s.p
			s.w.SetGround(skyTwinsFloors(func(x, _ float32) (floors []float32) {
				if x <= p.X {
					return []float32{p.Y}
				}
				for _, f := range tc.floors {
					floors = append(floors, p.Y+f)
				}
				return floors
			}))
			check := func(when string) {
				t.Helper()
				east, wrong := 0, ""
				for _, m := range s.marks() {
					want := float32(0)
					if m.X > p.X {
						east++
						want = tc.want
					}
					if d := distXZ(m.X, m.Z, p.X, p.Z); absf(m.Y-p.Y-want) > 0.001 || absf(d-10) > 0.01 {
						wrong = fmt.Sprintf("%.1f from %s and %.2f over them, want %.2f", d, p.Name, m.Y-p.Y, want)
					}
				}
				if wrong != "" {
					t.Errorf("%s, %s: a mark is %s", tc.name, when, wrong)
				}
				if east != skyTwinsRingMarks/2 || len(s.marks()) != skyTwinsRingMarks {
					t.Errorf("%s, %s: %d marks, %d of them on that side", tc.name, when, len(s.marks()), east)
				}
			}
			s.warn(twin, s.now)
			check("as it begins")
			s.movePlayer(p, p.X+6, p.Y+2, p.Z-3)
			s.w.encounterSystem(s.now.Add(time.Second))
			check("after the target has moved")
		}
	}
}

// On the real isle, round each twin as it follows its tank to every spot of the
// raid's layout. A mark inside a rock is hidden. At each place most of a ring is
// on the open floor, and none of it is in the air.
func TestSkyTwinsRingOnBakedGround(t *testing.T) {
	g := openSkyTwinsGround(t)
	_, room := readSkyTwinsRoom(t)
	room.Layout["landing"] = [3]float32{room.Entrance.X, room.Entrance.Y, room.Entrance.Z}
	names := slices.Sorted(maps.Keys(room.Layout))
	for i, name := range []string{"Talon", "Bulwark"} {
		r := newSkyTwinsFall(t, 2, g)
		r.stand(1-i, 5101, 5745)
		r.pull()
		twin := r.twin(i)
		marks, places, hidden, most, deepest := 0, 0, 0, 0, float32(0)
		look := func() {
			places++
			inRock := 0
			for k := range skyTwinsRingMarks {
				x, y, z := r.w.skyTwinsMarkAtLocked(twin, &skyTwinsWarning{ring: 10}, k, r.now)
				marks++
				if _, ok := g.Support(19, x, y, z, 0.05, 0.05); !ok {
					t.Errorf("round %s at (%.1f, %.1f), mark %d is off the floor at (%.1f, %.1f, %.1f)", name, twin.X, twin.Z, k, x, y, z)
				}
				// the first face over a mark is a floor's only from inside it
				over, up := float32(math.Inf(1)), false
				for _, f := range g.Surfaces(19, x, z, y+0.05, y+60) {
					if f.Y < over {
						over, up = f.Y, f.Up
					}
				}
				if up {
					inRock++
					deepest = max(deepest, over-y)
				}
			}
			hidden += inRock
			most = max(most, inRock)
		}
		for _, spot := range names {
			r.stand(i, room.Layout[spot][0], room.Layout[spot][2])
			x, z := float32(math.Inf(1)), float32(0)
			for range 120 {
				r.run(100*time.Millisecond, r.watch([2]int{0, 1}))
				if distXZ(x, z, twin.X, twin.Z) >= 0.8 { // about each tick that it runs
					x, z = twin.X, twin.Z
					look()
				}
			}
		}
		t.Logf("%s: %d marks at %d places; %d are inside a rock, at most %.2f deep and %d of a ring", name, marks, places, hidden, deepest, most)
		if places < 100 || 100*hidden > marks || most > 2 {
			t.Errorf("%s: %d of %d marks at %d places are inside a rock, up to %d of a ring", name, hidden, marks, places, most)
		}
	}
}

// A rampage's splash uses each companion's distance from the target at impact.
func TestSkyTwinsRampageHitsWhoIsThereAtTheEnd(t *testing.T) {
	for i := range 2 {
		for _, who := range []string{"pet", "mercenary"} {
			for _, tc := range []struct {
				name        string
				first, last float32 // from the target
				want        int
			}{
				{"stepped out", 3, 10.1, 0},
				{"stepped out and back", 3, 3, 700},
				{"stepped in", 25, 9.9, 700},
				{"stepped in, not far enough", 25, 10.1, 0},
			} {
				s, twin := newSkyTwinsRampage(t, i)
				companion := s.pet.npc
				if who == "mercenary" {
					companion = s.merc.npc
				}
				put := func(d float32) {
					s.move(companion, s.p.X, s.p.Z+d)
				}
				put(tc.first)
				lands := s.warn(twin, s.now)
				if tc.name == "stepped out and back" {
					put(25)
					s.w.encounterSystem(s.now.Add(time.Second))
				}
				put(tc.last)
				s.w.encounterSystem(lands)
				want := [3]int{700, 700, 700}
				want[slices.Index([]string{"player", "pet", "mercenary"}, who)] = tc.want
				if got := s.took(); got != want {
					t.Errorf("%s, the %s %s (%g off, then %g): took %v, want %v", twin.Name, who, tc.name, tc.first, tc.last, got, want)
				}
			}
		}
	}
}

// What a raid can do to a twin, or it does itself, does not call off its
// rampage. The swing is at one it hits, and none is sent over its own cast.
func TestSkyTwinsRampageIsNotCalledOff(t *testing.T) {
	for _, tc := range []struct {
		name        string
		do          func(*dungeonsRig, *skyTwinsFight, *NPC)
		tank, other int // hit for, at no bonus
		swings      int
	}{
		{"nothing", func(*dungeonsRig, *skyTwinsFight, *NPC) {}, 700, 700, 1},
		{"a taunt", func(r *dungeonsRig, _ *skyTwinsFight, n *NPC) {
			skyTwinsStep(r.w, r.ps[0], n.X+30, n.Y, n.Z)
			r.w.tauntHateLocked(n, r.ps[1].ServerID, 50, 100, 60)
			if n.CurrentEnemy != r.ps[1].ServerID {
				panic("the taunt did not take")
			}
		}, 700, 0, 1},
		{"its tank out of reach", func(r *dungeonsRig, _ *skyTwinsFight, n *NPC) {
			skyTwinsStep(r.w, r.ps[0], n.X+30, n.Y, n.Z)
		}, 700, 0, 1},
		{"its tank dead", func(r *dungeonsRig, _ *skyTwinsFight, n *NPC) {
			r.ps[0].HP = 0
			r.w.aiSystem(r.now.Add(time.Second))
			r.w.aiSystem(r.now.Add(1100 * time.Millisecond))
			if n.tfight != nil || n.CurrentEnemy == r.ps[0].ServerID {
				panic("its fight with the dead tank went on")
			}
		}, 0, 700, 1},
		{"a root", func(r *dungeonsRig, _ *skyTwinsFight, n *NPC) {
			n.Effects = append(n.Effects, &ActiveEffect{SpellID: 9401, Name: "Root", Root: true, Until: r.now.Add(time.Minute)})
		}, 700, 700, 1},
		{"its own debuff's cast", func(r *dungeonsRig, _ *skyTwinsFight, n *NPC) {
			n.fight().busy = r.now.Add(time.Minute)
		}, 700, 700, 0},
		{"everyone moves with the marked target", func(r *dungeonsRig, _ *skyTwinsFight, n *NPC) {
			for _, p := range r.ps {
				skyTwinsStep(r.w, p, n.X+30, n.Y, n.Z)
			}
		}, 700, 700, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newSkyTwins(t, 2)
			r.group(r.ps...)
			skyTwinsTestSign(r.w)
			in := enterSkyTwins(t, r, 0)
			enterSkyTwins(t, r, 1)
			w, f := r.w, in.skyTwins
			w.mu.Lock()
			defer w.mu.Unlock()
			twin, other := w.skyTwinLocked(f, 0), w.skyTwinLocked(f, 1)
			twin.tmpl, other.tmpl = skyTwinsTraits(t, 0, skyTwinsRampager()), skyTwinsTraits(t, 1, skyTwinsRampager())
			for _, n := range []*NPC{twin, other} {
				w.SpatialIndex.Remove(n.ServerID, n.X, n.Z)
			}
			skyTwinsApart(twin, other, skyTwinsNeutral)
			for _, n := range []*NPC{twin, other} {
				w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
			}
			for i, p := range r.ps {
				p.HP, p.MaxHP = skyTwinsTestHP, skyTwinsTestHP
				skyTwinsStep(w, p, twin.X+3, twin.Y, twin.Z+float32(i)*3)
			}
			w.updateAggro(twin, r.ps[0].ServerID, 1000)
			w.updateAggro(other, r.ps[1].ServerID, 1000)
			twin.fight().rampNext = r.now
			w.areaRampageTurnLocked(twin, r.ps[0].ServerID, r.now)
			w.visibilitySystem()
			tc.do(r, f, twin)
			tank := r.ps[0].HP
			drain(r.ss[1])
			lands := r.now.Add(skyTwinsRampageWarn)
			// Bulwark can have walked on, so the distance bonus is as they stand
			wantTank, wantOther := w.skyTwinsMeleeLocked(twin, tc.tank), w.skyTwinsMeleeLocked(twin, tc.other)
			w.skyTwinsStepLocked(in, lands)
			if a, b := tank-r.ps[0].HP, skyTwinsTestHP-r.ps[1].HP; a != wantTank || b != wantOther {
				t.Errorf("it took %d of its tank and %d of the other raider, want %d and %d", a, b, wantTank, wantOther)
			}
			self := w.objectIDSeenByLocked(r.ss[1], twin.ServerID)
			swings := 0
			for _, c := range castsIn(drain(r.ss[1])) {
				if c.caster == self {
					swings++
					if c.target == self {
						t.Error("its swing is at itself")
					}
				}
			}
			if self == 0 || swings != tc.swings {
				t.Errorf("%d swings of the twin (object %d) were seen, want %d", swings, self, tc.swings)
			}
			// it landed, whoever it hit: its slot is kept as after any other
			readyAt := lands.Add(skyTwinsAreaGap)
			if f.rampage != 0 || other.skyTwinsAreaReady(readyAt.Add(-time.Millisecond), readyAt) || !other.skyTwinsAreaReady(readyAt, readyAt) {
				t.Errorf("it left the next free %v after it landed", f.nextArea.Sub(lands))
			}
		})
	}
}

// A twin's death, or the fight's end, calls its rampage off: no damage, no
// marks, and the slot free at once.
func TestSkyTwinsRampageCalledOff(t *testing.T) {
	for i := range 2 {
		for name, end := range map[string]func(*skyTwinsSide, *NPC){
			"its death": func(s *skyTwinsSide, n *NPC) { s.kill(n, skyTwinsBolt, "") },
			"both deaths": func(s *skyTwinsSide, n *NPC) {
				s.kill(s.twin(1-i), skyTwinsBolt, "")
				s.kill(n, skyTwinsBolt, EncounterMythicSkyTwins)
			},
			"a leash reset":        func(s *skyTwinsSide, n *NPC) { s.w.giveUpLocked(n) },
			"the other's reset":    func(s *skyTwinsSide, _ *NPC) { s.w.giveUpLocked(s.twin(1 - i)) },
			"a wipe":               func(s *skyTwinsSide, _ *NPC) { s.p.HP = 0 },
			"the instance closing": func(s *skyTwinsSide, _ *NPC) { s.w.dungeonCloseLocked(s.in, "test", s.now) },
		} {
			t.Run(fmt.Sprintf("%s, twin %d", name, i), func(t *testing.T) {
				s, twin := newSkyTwinsRampage(t, i)
				w, f := s.w, s.in.skyTwins
				lands := s.warn(twin, s.now)
				if len(s.marks()) != skyTwinsRingMarks {
					t.Fatal("no ring to take away")
				}
				end(s, twin)
				if name == "its death" {
					// at once, before the fight's next step: the survivor can go now
					if f.rampage != 0 || len(s.marks()) != 0 || !f.nextArea.IsZero() {
						t.Fatalf("its death left %d, %d marks and the slot to %v", f.rampage, len(s.marks()), f.nextArea)
					}
				}
				w.encounterSystem(s.now.Add(time.Second))
				if f.rampage != 0 || !f.rampageLands.IsZero() || !f.nextArea.IsZero() || len(s.marks()) != 0 {
					t.Fatalf("%d is still to rampage at %v, with %d marks and the slot to %v", f.rampage, f.rampageLands, len(s.marks()), f.nextArea)
				}
				before := s.took()
				for d := time.Duration(0); d <= 2*time.Second; d += 100 * time.Millisecond {
					w.encounterSystem(lands.Add(d))
					w.skyTwinsRampageStepLocked(f, lands.Add(d))
				}
				if got := s.took(); got != before {
					t.Errorf("it landed all the same: the raid had taken %v, now %v", before, got)
				}
				if name == "its death" {
					s.warn(s.twin(1-i), lands.Add(3*time.Second))
				}
			})
		}
	}
}

// One twin's death during the other's warning: the survivor's rampage lands,
// with the bonuses it keeps, and its next one comes as before.
func TestSkyTwinsRampageOfTheSurvivor(t *testing.T) {
	for i := range 2 {
		s, twin := newSkyTwinsRampage(t, i)
		w, f := s.w, s.in.skyTwins
		lands := s.warn(twin, s.now)
		twin.HP = twin.MaxHP * 8 / 10
		s.kill(s.twin(1-i), skyTwinsBolt, "")
		if f.rampage != twin.ServerID || len(s.marks()) != skyTwinsRingMarks {
			t.Fatalf("%s's rampage ended with the other twin", twin.Name)
		}
		w.encounterSystem(lands)
		if got := s.took(); got != [3]int{1260, 1260, 1260} { // 700 * 1.80
			t.Errorf("%s, the survivor, rampaged for %v, want 1260 each", twin.Name, got)
		}
		s.stand(twin)
		w.encounterSystem(s.warn(twin, lands.Add(29*time.Second)))
		if got := s.took(); got != [3]int{1260, 1260, 1260} {
			t.Errorf("%s's next rampage was for %v, want 1260 each", twin.Name, got)
		}
	}
}

// A PS2 shows 23 others, nearest first. In a crowd a ring takes places from
// the farthest raiders while it lasts, and they are back once it is gone. One
// in reach of the twin sees the whole ring, and never loses the twins, its
// own pet or its mercenary.
func TestSkyTwinsRampageRingInACrowd(t *testing.T) {
	s, twin := newSkyTwinsRampage(t, 0)
	w, sess := s.w, s.ss[0]
	var crowd []*NPC
	for k := range 30 { // other raiders' mercenaries, past the ring
		n := &NPC{ServerID: EntityID(940200 + k), Name: "Crowd", Level: 60, Owner: 1, World: s.p.World, Instance: s.in.id,
			HP: 1, MaxHP: 1, X: s.p.X + 15 + float32(k)/10, Y: s.p.Y, Z: s.p.Z}
		w.putNPCLocked(n)
		w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
		crowd = append(crowd, n)
	}
	seen := func(ns []*NPC) (n int) {
		for _, c := range ns {
			if w.objectIDSeenByLocked(sess, c.ServerID) != 0 {
				n++
			}
		}
		return n
	}
	own := []*NPC{s.twin(0), s.twin(1), s.pet.npc, s.merc.npc}
	w.visibilitySystem()
	before := seen(crowd)
	if before == 0 || before == len(crowd) || seen(own) != len(own) {
		t.Fatalf("with no ring, %d of the crowd of %d and %d of its own %d are seen", before, len(crowd), seen(own), len(own))
	}
	lands := s.warn(twin, s.now)
	w.visibilitySystem()
	if got := seen(s.marks()); got != skyTwinsRingMarks || seen(own) != len(own) || before-seen(crowd) != skyTwinsRingMarks {
		t.Errorf("%d marks, %d of its own %d, and %d of the crowd's %d are seen", got, seen(own), len(own), seen(crowd), before)
	}
	t.Logf("in a crowd a ring takes %d of the 23 places from the farthest", before-seen(crowd))
	w.encounterSystem(lands)
	w.encounterSystem(lands.Add(skyTwinsRingTail))
	w.visibilitySystem()
	if seen(crowd) != before || seen(own) != len(own) {
		t.Errorf("after the ring, %d of the crowd's %d and %d of its own %d are seen", seen(crowd), before, seen(own), len(own))
	}
}

// Without the sign's row there are no marks, and all else is the same.
func TestSkyTwinsRampageWithoutTheSign(t *testing.T) {
	s, twin := newSkyTwinsRampage(t, 0)
	s.w.removeNPCLocked(s.w.NPCs[930903])
	lands := s.warn(twin, s.now)
	if got := skyTwinsChat(t, s.ss[0]); len(got) != 1 || !strings.Contains(got[0], "is about to rampage") || len(s.marks()) != 0 {
		t.Fatalf("chat said %q, with %d marks", got, len(s.marks()))
	}
	s.w.encounterSystem(lands.Add(-time.Millisecond))
	if got := s.took(); got != [3]int{} {
		t.Fatalf("before it lands, it took %v", got)
	}
	s.movePlayer(s.p, twin.X, twin.Y, twin.Z+30)
	s.w.encounterSystem(lands)
	if got := s.took(); got != [3]int{700, 0, 0} {
		t.Errorf("it took %v, want 700 on the marked target alone", got)
	}
}

// A breath or rampage of either twin after a breath or rampage of either: the
// second never begins before the first lands, they land skyTwinsAreaGap apart
// or more, and the second waits no longer than it did without a warning.
func TestSkyTwinsRampageSpacing(t *testing.T) {
	const tick = 100 * time.Millisecond
	for _, kinds := range [][2]string{{"breath", "rampage"}, {"rampage", "breath"}, {"rampage", "rampage"}, {"breath", "breath"}} {
		for _, twins := range [][2]int{{0, 0}, {0, 1}, {1, 0}, {1, 1}} {
			s, _ := newSkyTwinsRampage(t, twins[0])
			w, f := s.w, s.in.skyTwins
			for k := range 2 {
				s.twin(k).tmpl.abilities = []templateAbility{{TemplateAbility: database.TemplateAbility{Kind: database.AbilityAoE},
					every: 32 * time.Second, pinned: skyTwinsTestBreath(990002+k, "Breath", StatFR)}}
			}
			try := func(which int, now time.Time) bool {
				n := s.twin(twins[which])
				if kinds[which] == "rampage" {
					n.fight().rampNext = now
					w.areaRampageTurnLocked(n, s.p.ServerID, now)
					return f.rampage == n.ServerID
				}
				n.fight().next[0] = now
				w.templateTurnLocked(n, s.p.ServerID, now)
				return f.areaCast != nil && f.areaCast.npc == n
			}
			if !try(0, s.now) {
				t.Fatalf("%v of twins %v: the first did not begin", kinds, twins)
			}
			var landed []time.Duration
			began := time.Duration(0)
			for d := tick; d < 20*time.Second && len(landed) < 2; d += tick {
				now := s.now.Add(d)
				busy := f.areaCast != nil || f.rampage != 0
				if began == 0 && (len(landed) == 1 || busy) {
					n, cast, ramp := s.twin(twins[1]), f.areaCast, f.rampage
					if try(1, now) && (f.areaCast != cast || f.rampage != ramp || n.ServerID == 0) {
						began = d
						if len(landed) == 0 {
							t.Errorf("%v of twins %v: the second began %v in, before the first landed", kinds, twins, d)
							break
						}
					}
				}
				cast, ramp := f.areaCast, f.rampage
				w.templateSystem(now)
				w.encounterSystem(now)
				if cast != nil && f.areaCast == nil || ramp != 0 && f.rampage == 0 {
					landed = append(landed, d)
				}
			}
			if len(landed) != 2 {
				t.Errorf("%v of twins %v: landed at %v", kinds, twins, landed)
				continue
			}
			want := skyTwinsAreaGap
			if kinds[1] == "breath" { // its cast begins as the gap ends, as ever
				want += 3*time.Second + castLand
			}
			if got := landed[1] - landed[0]; got != want {
				t.Errorf("%v of twins %v: landed %v apart, want %v", kinds, twins, got, want)
			}
		}
	}
}

// Every other creature's rampage comes at once on its clock, a regular twin's
// beside the raid's included: no warning, no marks, and the raid's slot is no
// part of it.
func TestSkyTwinsRampageOfOtherCreatures(t *testing.T) {
	s, twin := newSkyTwinsRampage(t, 0)
	w, f := s.w, s.in.skyTwins
	regular := s.creature(940112, skyTwinsRampager())
	s.move(regular, s.p.X, s.p.Z)
	regular.Y = s.p.Y
	regular.CurrentEnemy = s.p.ServerID
	if regular.rampageWarning() != 0 {
		t.Fatal("a regular twin warns of its rampage")
	}
	turn := func(d time.Duration) { w.areaRampageTurnLocked(regular, s.p.ServerID, s.now.Add(d)) }
	turn(0)
	s.warn(twin, s.now.Add(19*time.Second)) // the raid's slot is taken
	drain(s.ss[0])
	for d := time.Second; d < 20*time.Second; d += 500 * time.Millisecond {
		turn(d)
	}
	if got := s.took(); got != [3]int{} {
		t.Fatalf("before its time, it took %v", got)
	}
	marks := len(s.marks())
	turn(20 * time.Second)
	if got := s.took(); got != [3]int{700, 700, 700} {
		t.Errorf("at its time, it took %v, want 700 each", got)
	}
	if got := skyTwinsChat(t, s.ss[0]); !slices.Equal(got, []string{regular.Name + " goes on a RAMPAGE!"}) {
		t.Errorf("chat said %q", got)
	}
	if f.rampage != twin.ServerID || !f.nextArea.IsZero() || len(s.marks()) != marks {
		t.Error("it touched the raid's slot or ring")
	}
	if got := regular.fight().rampNext; !got.Equal(s.now.Add(52 * time.Second)) {
		t.Errorf("its next is due %v in, want 52 s", got.Sub(s.now))
	}
}

// CLIENT plays 24 effects at once, and one goes on when its mark is gone. With
// the twins' clocks at every offset from each other, their warnings never hold
// over sixteen. Offline, a breath's four were done within four seconds of its
// landing, and a ring's within six.
func TestSkyTwinsWarningsFitTheEffectSlots(t *testing.T) {
	const breathOver, ringOver = 4 * time.Second, 6 * time.Second
	most := 0
	for later := 0.0; later < 32; later++ {
		for _, moves := range []bool{false, true} {
			var holds []struct {
				from, to time.Duration
				n        int
			}
			hold := func(from, to time.Duration, n int) {
				holds = append(holds, struct {
					from, to time.Duration
					n        int
				}{from, to, n})
			}
			lands, _ := skyTwinsPlay(t, 200*time.Second, [2]float64{0, later}, moves)
			for _, l := range lands {
				if l.rampage {
					hold(l.at-skyTwinsRampageWarn+skyTwinsWarnFrom, l.at+ringOver, skyTwinsRingMarks)
				} else {
					hold(l.at-3*time.Second-castLand, l.at+breathOver, 1+len(skyTwinsMouth))
				}
			}
			for _, a := range holds {
				n := 0
				for _, b := range holds {
					if b.from <= a.from && a.from < b.to {
						n += b.n
					}
				}
				most = max(most, n)
			}
		}
	}
	t.Logf("the twins' warnings hold %d of CLIENT's 24 effects at most", most)
	if most > 16 {
		t.Errorf("the twins' warnings hold %d effects, want 16 at most", most)
	}
}

// A rampage reaches its primary through an obstruction. Splash in front
// still needs a clear line from the twin.
func TestSkyTwinsRampageOnATargetItCannotSee(t *testing.T) {
	for i := range 2 {
		r := newSkyTwinsFall(t, 3, skyTwinsIsle{wall: true})
		w, twin := r.w, r.twin(i)
		w.mu.Lock()
		w.SpatialIndex.Update(twin.ServerID, twin.X, twin.Z, twin.X, isleWallZ+3)
		twin.Y, twin.Z = isleY, isleWallZ+3
		twin.tmpl.areaRampage = &database.TemplateAbility{Kind: database.AbilityRampage, Radius: 10}
		for k, p := range r.ps {
			skyTwinsStep(w, p, twin.X+[]float32{4, 4, 6}[k], isleY, isleWallZ+[]float32{-3, -3, 4}[k])
			w.addThreatLocked(twin, p.ServerID, []int{1000, 10, 10}[k])
		}
		lands := r.now.Add(skyTwinsRampageWarn)
		w.skyTwinsRampageWarnLocked(twin, r.ps[0].ServerID, r.now, lands)
		w.skyTwinsRampageStepLocked(r.f, lands)
		for k, p := range r.ps {
			if hit := p.HP < p.MaxHP; hit != (k != 1) {
				t.Errorf("%s's rampage hit raider %d: %v, want %v", twin.Name, k, hit, k != 1)
			}
		}
		w.mu.Unlock()
	}
}
