package entity

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/elemental"
)

func TestSkyTwinsInstalledTraits(t *testing.T) {
	for i, speed := range []float64{0, 11.48} {
		got := skyTwinsInstalled(t, i)
		if got.ResistKind != "CR" || got.ResistPct != 30 || got.RunSpeed != speed {
			t.Errorf("twin %d resists %d%% of %q and runs at %v, want 30%% of CR and %v", i, got.ResistPct, got.ResistKind, got.RunSpeed, speed)
		}
	}
}

// skyTwinsResisted are the kinds of damage that a creature's resist lowers, of
// any element. Of the other skyTwinsHits, the raid rings' goes by lightning,
// and the rest by none on any creature: melee, a weapon's own procs, a worn
// item's answers, and pets' own procs and damage shields among them.
var skyTwinsResisted = []struct {
	name string
	do   func(*skyTwinsSide, *NPC, Stat)
}{
	{"spell", func(s *skyTwinsSide, n *NPC, e Stat) {
		s.spell(n, n, 0, SpellEffect{Kind: EffectHP, Amount: -5000, Resist: e})
	}},
	{"area spell at another", func(s *skyTwinsSide, n *NPC, e Stat) {
		s.spell(n, s.creature(940111, nil), 0, SpellEffect{Kind: EffectHP, Amount: -5000, Resist: e})
	}},
	{"life tap", func(s *skyTwinsSide, n *NPC, e Stat) {
		s.spell(n, n, 0, SpellEffect{Kind: EffectHP, Amount: -5000, Resist: e, Drain: DrainCaster})
	}},
	{"damage over time, two ticks", func(s *skyTwinsSide, n *NPC, e Stat) {
		s.spell(n, n, time.Minute, SpellEffect{Kind: EffectHPTick, Amount: -5000, Resist: e})
		s.w.tickNPCEffectLocked(n, n.Effects[0], n.Effects[0].NextTick)
	}},
	{"buff or item proc", func(s *skyTwinsSide, n *NPC, e Stat) {
		s.p.Effects = s.effect(ActiveEffect{Proc: 5000, ProcMax: 5000, Rules: EffectRules{Resist: e}})
		s.w.playerProcsLocked(s.ss[0], s.p, n, s.now)
	}},
	{"player damage shield", func(s *skyTwinsSide, n *NPC, e Stat) {
		s.p.Effects = s.effect(ActiveEffect{Shield: &Shield{Min: 5000, Max: 5000}, Rules: EffectRules{Resist: e}})
		s.w.playerShieldsLocked(s.ss[0], s.p, n, s.now)
	}},
	{"pet spell", func(s *skyTwinsSide, n *NPC, e Stat) {
		a := &templateAbility{TemplateAbility: database.TemplateAbility{Kind: database.AbilityNuke}}
		s.w.petLandLocked(&petCast{ps: s.pet, a: a, spell: skyTwinsNukeOf(e), target: n.ServerID}, s.now)
	}},
	{"pet damage over time", func(s *skyTwinsSide, n *NPC, e Stat) {
		s.w.tickNPCEffectLocked(n, s.effect(ActiveEffect{Caster: s.p.ServerID, pet: s.pet.npc.ServerID, HPTick: -5000,
			Rules: EffectRules{Resist: e}})[0], s.now)
	}},
	{"charmed pet's own spell", func(s *skyTwinsSide, n *NPC, e Stat) {
		a := templateAbility{TemplateAbility: database.TemplateAbility{Kind: database.AbilityNuke}}
		a.byClass[s.charmed.npc.Class] = []*CastSpell{skyTwinsNukeOf(e)}
		s.charmedTurn(n, database.ClassTemplate{}, a)
	}},
	{"charmed pet's template proc", func(s *skyTwinsSide, n *NPC, e Stat) {
		kind := map[Stat]string{StatFR: "FR", StatCR: "CR", StatLR: "LR", StatPR: "PR", StatDR: "DR", StatAR: "AR"}[e]
		s.charmed.tmpl = &petTemplate{tmpl: &ClassTemplate{ClassTemplate: database.ClassTemplate{ProcChance: 100, ProcDamage: 5000, ProcResist: kind}}}
		s.w.petTemplateProcLocked(s.charmed, n, s.now)
		s.charmed.tmpl = nil
	}},
	{"mercenary spell", func(s *skyTwinsSide, n *NPC, e Stat) {
		s.w.mercHarmLocked(s.merc, skyTwinsNukeOf(e), n, s.now)
	}},
	{"mercenary damage over time", func(s *skyTwinsSide, n *NPC, e Stat) {
		s.w.tickNPCEffectLocked(n, s.effect(ActiveEffect{merc: s.merc.npc.ServerID, HPTick: -5000,
			Rules: EffectRules{Resist: e}})[0], s.now)
	}},
}

func skyTwinsNukeOf(e Stat) *CastSpell {
	nuke := skyTwinsTestNuke()
	nuke.resist, nuke.Def.Effects[0].Resist = e, e
	return nuke
}

// Cold damage of every kind that goes by a resist is 30% lower on both twins.
// Then come the distance bonus and Bulwark's taken_pct, for the survivor too.
// All other damage is as it would be without the resist.
func TestSkyTwinsColdResist(t *testing.T) {
	was := CurrentResistModel()
	t.Cleanup(func() { SetResistModel(was) })
	for _, model := range []ResistModel{{Version: ResistModelElemental, Mode: elemental.ModeMagnitudeOnly}, {Version: ResistModelLegacy}} {
		SetResistModel(model)
		for i := range 2 {
			for _, place := range skyTwinsPlaces {
				for _, alone := range []bool{false, true} {
					s := newSkyTwinsSide(t)
					twin, other := s.twin(i), s.twin(1-i)
					s.w.updateAggro(other, s.p.ServerID, 10)
					s.apart(place.distance)
					state := "both alive"
					if alone {
						s.kill(other, skyTwinsBolt, "")
						s.move(twin, twin.X+2*skyTwinsFar, twin.Z)
						state = "the survivor"
					}
					taken := skyTwinsInstalled(t, i).TakenPct
					resists := skyTwinsTraits(t, i, &ClassTemplate{ClassTemplate: database.ClassTemplate{TakenPct: taken}})
					without := &ClassTemplate{ClassTemplate: database.ClassTemplate{TakenPct: taken}}
					plain := s.creature(940120, nil)
					where := fmt.Sprintf("%v, %s, %s, %s", model, twin.Name, place.name, state)

					twin.tmpl = resists
					for _, hit := range skyTwinsResisted {
						for _, e := range []Stat{StatCR, StatFR, StatLR, StatAR, StatPR, StatDR, StatNone} {
							do := func(s *skyTwinsSide, n *NPC) { hit.do(s, n, e) }
							base := s.land(plain, do).lost
							if base < 20 {
								t.Fatalf("%s: %s of %v hits for only %d", where, hit.name, e, base)
							}
							want := base
							if e == StatCR {
								want = skyTwinsShare(base, 700)
							}
							want = skyTwinsShare(want, 10*place.taken[i])
							got := s.land(twin, do)
							// the resist is rounded, and then the rest is, for each hit or tick
							if math.Abs(float64(got.lost-want)) > 1 || got.told != got.lost || got.credit != got.lost {
								t.Errorf("%s: %+v of a %s of %d of %v, want %d lost, told and credited", where, got, hit.name, base, e, want)
							}
						}
					}
					for _, kind := range []ProcKind{ProcHit, ProcTap, ProcDoT} {
						proc := func(s *skyTwinsSide, n *NPC) {
							s.p.Gear.MainProc = &WeaponProc{Item: "Test Blade", Kind: kind, Damage: 5000, Chance: 100,
								Duration: time.Minute, Resist: StatCR}
							s.w.weaponProcLocked(s.ss[0], s.p, n, s.now)
						}
						if got, want := s.land(twin, proc).lost, skyTwinsShare(s.land(plain, proc).lost, 10*place.taken[i]); got != want {
							t.Errorf("%s: takes %d of a weapon's cold proc of kind %v, want %d", where, got, kind, want)
						}
					}
					for _, hit := range skyTwinsHits {
						twin.tmpl = without
						want := s.land(twin, hit.do).lost
						if hit.name == "cold spell" {
							want = skyTwinsShare(5000*7/10, 10*place.taken[i])
						}
						twin.tmpl = resists
						if hit.name == "charmed pet's own kick" {
							want = skyTwinsCharmedSpecial(want, 5000) // today's (jibrish 2026-12-03, #936 item 13): 5000 of 5106
						}
						if got := s.land(twin, hit.do).lost; got != want {
							t.Errorf("%s: takes %d of a %s, want %d", where, got, hit.name, want)
						}
					}
				}
			}
		}
	}
}

// A debuff of a twin's cold resist lowers it, and no further than to nothing.
func TestSkyTwinsColdResistDebuffed(t *testing.T) {
	s := newSkyTwinsSide(t)
	s.apart(skyTwinsNeutral)
	twin := s.twin(0)
	twin.tmpl = skyTwinsTraits(t, 0, &ClassTemplate{ClassTemplate: database.ClassTemplate{TakenPct: 100}})
	last := 0
	for _, off := range []int{0, 40, 1000} {
		got := s.land(twin, func(s *skyTwinsSide, n *NPC) {
			n.Effects = s.effect(ActiveEffect{})
			n.Effects[0].Mods.CR = -off
			s.spell(n, n, 0, SpellEffect{Kind: EffectHP, Amount: -5000, Resist: StatCR})
		}).lost
		if want := map[int]int{0: 3500, 1000: 5000}[off]; got <= last || want != 0 && got != want {
			t.Errorf("with %d less cold resist it takes %d of 5000, after %d (want %d, 0 for any more)", off, got, last, want)
		}
		last = got
	}
}

// skyTwinsRun has twin i's tank run straight away from it, on flat ground with
// no edge, for 3 s at this speed. Raider 2 stands where the tank began. Before
// is done as the run begins, and each after each tick. It reports the farthest
// the twin went in one tick, and how far off its tank was at the end.
func skyTwinsRun(t *testing.T, i int, speed float32, before, each func(*skyTwinsFallRig)) (r *skyTwinsFallRig, step, off float32) {
	t.Helper()
	r = newSkyTwinsFall(t, 3, skyTwinsWide{})
	twin, p := r.twin(i), r.ps[i]
	r.w.mu.Lock()
	skyTwinsTestSign(r.w)
	for _, q := range []*Player{p, r.ps[2]} {
		skyTwinsStep(r.w, q, twin.X, isleY, twin.Z-npcStop(twin))
	}
	skyTwinsStep(r.w, r.ps[1-i], r.twin(1-i).X, isleY, r.twin(1-i).Z+40) // the other tank, nowhere near
	for _, d := range r.divers {                                         // the test moves the tank
		d.gone = true
	}
	r.w.mu.Unlock()
	r.pull()
	r.run(500*time.Millisecond, nil)
	if d := distXZ(twin.X, twin.Z, p.X, p.Z); d > npcReach(twin) {
		t.Fatalf("%s's tank begins %.2f off it, past its reach", twin.Name, d)
	}
	if before != nil {
		before(r)
	}
	for end := r.now.Add(3 * time.Second); r.now.Before(end); {
		r.w.mu.Lock()
		skyTwinsStep(r.w, p, p.X, p.Y, p.Z-speed*0.1)
		p.VelZ = -speed
		r.w.mu.Unlock()
		x, z := twin.X, twin.Z
		r.tick()
		step = max(step, distXZ(x, z, twin.X, twin.Z))
		if each != nil {
			each(r)
		}
	}
	if !r.f.active || r.f.evaded {
		t.Fatalf("%s's run reset the fight", twin.Name)
	}
	return r, step, distXZ(twin.X, twin.Z, p.X, p.Z)
}

const skyTwinsWolf = float32(11.48) // Spirit of the Wolf's pace

// Bulwark runs at 11.48, so a tank at Spirit of the Wolf's pace doesn't get
// away. Talon runs as other creatures do, and is left behind.
func TestSkyTwinsRunSpeed(t *testing.T) {
	for i, want := range []float32{NPCChaseSpeed, skyTwinsWolf} {
		r, step, off := skyTwinsRun(t, i, skyTwinsWolf, nil, nil)
		twin := r.twin(i)
		if math.Abs(float64(step-want*0.1)) > 0.01 {
			t.Errorf("%s runs at %.2f, want %.2f", twin.Name, 10*step, want)
		}
		if inReach := off <= npcReach(twin); inReach != (i == 1) {
			t.Errorf("after 3 s at %.2f, %s's tank is %.2f off it (its reach is %.2f)", skyTwinsWolf, twin.Name, off, npcReach(twin))
		}
		if _, _, off = skyTwinsRun(t, i, RunSpeed, nil, nil); off > npcReach(twin) {
			t.Errorf("after 3 s at the usual run, %s's tank is %.2f off it, past its reach of %.2f", twin.Name, off, npcReach(twin))
		}
	}
}

// A rampage's ring stays round its twin as it runs after its tank. It lands on
// a tank the twin has kept up with, and on no one the twin has left behind.
func TestSkyTwinsRampageOfARunningTwin(t *testing.T) {
	for i := range 2 {
		for _, speed := range []float32{RunSpeed, skyTwinsWolf} {
			var ringed int
			r, _, _ := skyTwinsRun(t, i, speed, func(r *skyTwinsFallRig) {
				r.w.mu.Lock()
				defer r.w.mu.Unlock()
				for k := range 2 {
					r.twin(k).tmpl.areaRampage = &database.TemplateAbility{Kind: database.AbilityRampage, Every: 1000, First: 1000, Radius: 10}
				}
				r.w.skyTwinsRampageWarnLocked(r.twin(i), r.now, r.now.Add(skyTwinsRampageWarn))
			}, func(r *skyTwinsFallRig) {
				if r.f.rampage == 0 {
					return
				}
				ringed++
				var x, z float32
				for _, id := range r.f.rampageWarn.marks {
					x, z = x+r.w.NPCs[id].X, z+r.w.NPCs[id].Z
				}
				twin, n := r.twin(i), float32(len(r.f.rampageWarn.marks))
				if off := distXZ(x/n, z/n, twin.X, twin.Z); n != skyTwinsRingMarks || off > 0.01 {
					t.Errorf("%s's ring of %.0f marks is %.2f off it as it runs", twin.Name, n, off)
				}
			})
			if ringed < 29 || r.f.rampage != 0 {
				t.Fatalf("the rampage was %d ticks on its way, and is %d's now", ringed, r.f.rampage)
			}
			want := [3]bool{}
			want[i] = i == 1 || speed == RunSpeed
			for k, d := range r.divers {
				hit := slices.ContainsFunc(d.lines, func(line string) bool { return strings.Contains(line, "goes on a RAMPAGE!") })
				if hit != want[k] {
					t.Errorf("%s's tank running at %.2f: the rampage hit raider %d: %v, want %v", r.twin(i).Name, speed, k, hit, want[k])
				}
			}
		}
	}
}
