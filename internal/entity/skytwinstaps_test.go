package entity

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// skyTwinsHurt is what each of the side has left before a tap.
const skyTwinsHurt = 1000

// skyTwinsTappers is the raider's side with a friend in their group, and a
// creature a GM's trigger set on what it taps.
type skyTwinsTappers struct {
	*skyTwinsSide
	mate  *Player
	brute *NPC
	// aside is what a tap did to a creature beside the twin: untold, and
	// metered all the same (dpsUntoldLocked)
	aside int
}

func newSkyTwinsTappers(t *testing.T) *skyTwinsTappers {
	t.Helper()
	s := &skyTwinsTappers{skyTwinsSide: newSkyTwinsSide(t)}
	s.mate = &Player{ServerID: 940130, Name: "Mate", Level: 60, World: s.p.World, Instance: s.in.id}
	s.w.Players[s.mate.ServerID] = s.mate
	g := s.w.formGroupLocked(s.p)
	g.Members = append(g.Members, s.mate.ServerID)
	s.mate.GroupID = g.ID
	s.brute = s.creature(940131, &ClassTemplate{veils: []templateVeil{{pct: 0.5, resist: StatFR, name: "Veil"}}})
	meterClock(t, s.now)
	s.p.dps = &dpsMeter{layout: 3}
	return s
}

// meter is the damage and the healing on the raider's line of their damage
// meter, their pet's and mercenary's with theirs.
func (s *skyTwinsTappers) meter() (damage, heal int) {
	d, _, _ := line(s.w, s.p, s.p)
	h, _, _, _ := healOf(s.w, s.p, s.p)
	return int(d), int(h)
}

// skyTwinsTapMode is what changes a tap before the twins do.
type skyTwinsTapMode int

const (
	tapAsIs skyTwinsTapMode = iota
	tapCut                  // a resist takes 40% of its fire, and the con cut 20%
	tapFormula
	tapModes
)

// mode sets the world for m. It gives the template of what is tapped.
func (s *skyTwinsTappers) mode(m skyTwinsTapMode, taken int) *ClassTemplate {
	s.t.Helper()
	tmpl := &ClassTemplate{ClassTemplate: database.ClassTemplate{TakenPct: taken}}
	switch m {
	case tapCut:
		tmpl.ResistKind = "FR:40"
		s.w.balance = NewBalance([]database.BalanceLevel{{Level: 60, HPPct: 100, DamagePct: 100, ConPct: 100, PetHPPct: 100, PetDamagePct: 100}},
			[]database.BalanceCon{{Diff: 5, DamagePct: 100, TakenPct: 80}})
	case tapFormula:
		writeFormulas(s.t, s.w, "formulas:\n  player: base * 1.5\n  pet: base * 1.5\n  merc: base * 1.5\n")
		s.w.SetDamageFormulaMode(FormulaLive)
	}
	return tmpl
}

// skyTwinsTap is a kind of life tap, through the code that works it out.
type skyTwinsTap struct {
	name      string
	healed    []string // those it heals
	companion string   // the attacking companion, if any
	// dealt and was are its damage and each one's heal on any creature but a
	// twin of the fight, in each mode.
	dealt, was [tapModes]int
	// heal is each one's heal on a twin, of the hits that landed.
	heal func(hits []int) int
	// left says a killing blow heals no more than the hit points left.
	left bool
	do   func(*skyTwinsTappers, *NPC)
	set  bool // a set heal (was), no share of what its hit does
}

func tapAll(hits []int) (n int) {
	for _, hit := range hits {
		n += hit
	}
	return n
}

// tapPart is n of every 5,000 the hits did.
func tapPart(n int) func([]int) int {
	return func(hits []int) int { return int(math.Round(float64(tapAll(hits)) * float64(n) / 5000)) }
}

func fireTap(amount int, to DrainTo) SpellEffect {
	return SpellEffect{Kind: EffectHP, Amount: -amount, AmountMax: -amount, Resist: StatFR, Drain: to}
}

func tapSpell(effects ...SpellEffect) CastSpell {
	return CastSpell{Name: "Test Tap", Range: 100, resist: StatFR, Def: SpellDef{Harmful: true, Effects: effects}}
}

func (s *skyTwinsTappers) cast(n *NPC, spell CastSpell) {
	s.w.landLocked(&castState{targets: []EntityID{n.ServerID}, spell: spell}, s.p, s.now)
}

// drainOverTime lands a drain and the tick after the one at its landing.
func (s *skyTwinsTappers) drainOverTime(n *NPC, to DrainTo) {
	spell := tapSpell(SpellEffect{Kind: EffectHPTick, Amount: -5000, AmountMax: -5000, Resist: StatFR, Drain: to})
	spell.Def.Duration = time.Minute
	s.cast(n, spell)
	for _, e := range n.Effects {
		s.w.tickNPCEffectLocked(n, e, e.NextTick)
	}
}

// steal is a melee hit's proc of n, with its own heal.
func (s *skyTwinsTappers) steal(on *NPC, n int, rules EffectRules) {
	rules.Resist = StatFR
	s.p.Effects = append(s.p.Effects, s.effect(ActiveEffect{Proc: n, ProcMax: n, Rules: rules})...) // beside a relic buff on it
	s.w.playerProcsLocked(s.ss[0], s.p, on, s.now)
}

func (s *skyTwinsTappers) necromancer() {
	s.p.Class, s.pet.tapNext = classNecromancer, time.Time{}
	s.w.petTaps = []PetTap{{Level: 1, Name: "Test Tap", Hit: fireTap(5000, DrainCaster)}}
}

var skyTwinsTapKinds = []skyTwinsTap{
	{name: "spell", healed: []string{"raider"}, dealt: [tapModes]int{5000, 2400, 7500}, was: [tapModes]int{5000, 2400, 5000}, heal: tapAll,
		do: func(s *skyTwinsTappers, n *NPC) { s.cast(n, tapSpell(fireTap(5000, DrainCaster))) }},
	{name: "spell that gives half", healed: []string{"raider"},
		dealt: [tapModes]int{5000, 2400, 7500}, was: [tapModes]int{2500, 1200, 2500}, heal: tapPart(2500),
		do: func(s *skyTwinsTappers, n *NPC) {
			tap := fireTap(5000, DrainCaster)
			tap.DrainPct = 50
			s.cast(n, tapSpell(tap))
		}},
	{name: "group spell", healed: []string{"raider", "mate", "pet"},
		dealt: [tapModes]int{5000, 2400, 7500}, was: [tapModes]int{5000, 2400, 5000}, heal: tapAll,
		do: func(s *skyTwinsTappers, n *NPC) { s.cast(n, tapSpell(fireTap(5000, DrainGroup))) }},
	{name: "strike with a tap in it", healed: []string{"raider"},
		dealt: [tapModes]int{5000, 3360, 7500}, was: [tapModes]int{2000, 960, 2000}, heal: func(hits []int) int { return tapAll(hits[1:]) },
		do: func(s *skyTwinsTappers, n *NPC) {
			s.cast(n, tapSpell(SpellEffect{Kind: EffectHP, Amount: -3000, AmountMax: -3000}, fireTap(2000, DrainCaster)))
		}},
	{name: "two taps in a spell, one for half", healed: []string{"raider"},
		dealt: [tapModes]int{5000, 2400, 7500}, was: [tapModes]int{3500, 1680, 3500},
		heal: func(hits []int) int { return hits[0] + tapAll(hits[1:])/2 + tapAll(hits[1:])%2 },
		do: func(s *skyTwinsTappers, n *NPC) {
			half := fireTap(3000, DrainCaster)
			half.DrainPct = 50
			s.cast(n, tapSpell(fireTap(2000, DrainCaster), half))
		}},
	{name: "area spell at another", healed: []string{"raider"},
		dealt: [tapModes]int{5000, 2400, 7500}, was: [tapModes]int{5000, 2400, 5000}, heal: tapAll,
		do: func(s *skyTwinsTappers, n *NPC) {
			spell := tapSpell(SpellEffect{Kind: EffectHP, Amount: -1, AmountMax: -1})
			spell.Area = SpellArea{Centre: AreaOnTarget, Radius: 1000, Effects: []SpellEffect{fireTap(5000, DrainCaster)}}
			c := s.creature(940111, nil)
			hp := c.HP
			s.w.landLocked(&castState{targets: []EntityID{c.ServerID}, others: []EntityID{n.ServerID}, spell: spell}, s.p, s.now)
			s.aside += hp - c.HP
		}},
	{name: "drain over time", healed: []string{"raider"},
		dealt: [tapModes]int{10000, 4800, 15000}, was: [tapModes]int{10000, 6000, 10000}, heal: tapAll,
		do: func(s *skyTwinsTappers, n *NPC) { s.drainOverTime(n, DrainCaster) }},
	{name: "group drain over time", healed: []string{"raider", "mate", "pet"},
		dealt: [tapModes]int{10000, 4800, 15000}, was: [tapModes]int{10000, 6000, 10000}, heal: tapAll,
		do: func(s *skyTwinsTappers, n *NPC) { s.drainOverTime(n, DrainGroup) }},
	{name: "thrown item", healed: []string{"raider"},
		dealt: [tapModes]int{5000, 2400, 7500}, was: [tapModes]int{5000, 2400, 5000}, heal: tapAll,
		do: func(s *skyTwinsTappers, n *NPC) {
			s.w.throwLocked(s.ss[0], s.p, &PotionEffect{Name: "Test Flask", Def: tapSpell(fireTap(5000, DrainCaster)).Def}, n, s.now)
		}},
	{name: "spell a buff's proc casts", healed: []string{"raider"},
		dealt: [tapModes]int{5000, 2400, 7500}, was: [tapModes]int{5000, 2400, 5000}, heal: tapAll,
		do: func(s *skyTwinsTappers, n *NPC) {
			s.p.Effects = s.effect(ActiveEffect{ProcSpells: []ProcSpell{{Chance: 100, Effects: []SpellEffect{fireTap(5000, DrainCaster)}}}})
			s.w.playerProcsLocked(s.ss[0], s.p, n, s.now)
		}},
	{name: "life steal", set: true, healed: []string{"raider"}, dealt: [tapModes]int{5000, 2400, 7500}, was: [tapModes]int{5000, 5000, 5000}, heal: tapAll,
		do: func(s *skyTwinsTappers, n *NPC) { s.steal(n, 5000, EffectRules{ProcHeal: 5000}) }},
	{name: "life steal of a smaller heal", set: true, healed: []string{"raider"},
		dealt: [tapModes]int{5000, 2400, 7500}, was: [tapModes]int{1120, 1120, 1120}, heal: tapPart(1120),
		do: func(s *skyTwinsTappers, n *NPC) { s.steal(n, 5000, EffectRules{ProcHeal: 1120}) }},
	{name: "group life steal", set: true, healed: []string{"raider", "mate"},
		dealt: [tapModes]int{5000, 2400, 7500}, was: [tapModes]int{5000, 5000, 5000}, heal: tapAll,
		do: func(s *skyTwinsTappers, n *NPC) { s.steal(n, 5000, EffectRules{ProcHeal: 5000, ProcHealGroup: 100}) }},
	{name: "life steal doubled by a debuff", set: true, healed: []string{"raider"},
		dealt: [tapModes]int{5000, 2400, 7500}, was: [tapModes]int{5000, 5000, 5000}, heal: tapAll,
		do: func(s *skyTwinsTappers, n *NPC) {
			n.Effects = s.effect(ActiveEffect{Caster: s.p.ServerID, Rules: EffectRules{Harm: true}})
			s.steal(n, 2500, EffectRules{ProcHeal: 2500, ProcDebuffedPct: 100})
		}},
	{name: "weapon", healed: []string{"raider"}, left: true,
		dealt: [tapModes]int{5000, 4000, 7500}, was: [tapModes]int{5000, 4000, 7500}, heal: tapAll,
		do: func(s *skyTwinsTappers, n *NPC) {
			s.p.Gear.MainProc = &WeaponProc{Item: "Test Blade", Kind: ProcTap, Damage: 5000, Chance: 100}
			s.w.weaponProcLocked(s.ss[0], s.p, n, s.now)
		}},
	{name: "necromancer's pet", companion: "pet", healed: []string{"pet"}, dealt: [tapModes]int{5000, 4000, 7500}, was: [tapModes]int{5000, 5000, 5000}, heal: tapAll,
		do: func(s *skyTwinsTappers, n *NPC) {
			s.necromancer()
			s.w.petTapLocked(s.pet, n, s.now)
		}},
	{name: "necromancer's recorded pet", companion: "pet", healed: []string{"pet"},
		dealt: [tapModes]int{5000, 4000, 7500}, was: [tapModes]int{5000, 5000, 5000}, heal: tapAll,
		do: func(s *skyTwinsTappers, n *NPC) {
			s.necromancer()
			s.w.petRotationTapLocked(s.pet, n, s.now)
		}},
	{name: "pet's own", companion: "pet", healed: []string{"pet"}, dealt: [tapModes]int{5000, 2400, 7500}, was: [tapModes]int{2000, 960, 2000}, heal: tapPart(2000),
		do: func(s *skyTwinsTappers, n *NPC) {
			spell := tapSpell(SpellEffect{Kind: EffectHP, Amount: -3000, AmountMax: -3000}, fireTap(2000, DrainCaster))
			a := &templateAbility{TemplateAbility: database.TemplateAbility{Kind: database.AbilityLifetap}}
			s.w.petLandLocked(&petCast{ps: s.pet, a: a, spell: &spell, target: n.ServerID}, s.now)
		}},
	{name: "charmed pet's own", companion: "charmed pet", healed: []string{"charmed pet"},
		dealt: [tapModes]int{5000, 2400, 7500}, was: [tapModes]int{5000, 2400, 5000}, heal: tapAll,
		do: func(s *skyTwinsTappers, n *NPC) {
			spell := tapSpell(fireTap(5000, DrainCaster))
			a := templateAbility{TemplateAbility: database.TemplateAbility{Kind: database.AbilityLifetap}}
			a.byClass[s.charmed.npc.Class] = []*CastSpell{&spell}
			s.charmedTurn(n, database.ClassTemplate{}, a)
		}},
	{name: "mercenary", companion: "mercenary", healed: []string{"mercenary"}, dealt: [tapModes]int{5000, 2400, 7500}, was: [tapModes]int{5000, 2400, 5000}, heal: tapAll,
		do: func(s *skyTwinsTappers, n *NPC) {
			spell := tapSpell(fireTap(5000, DrainCaster))
			s.w.mercHarmLocked(s.merc, &spell, n, s.now)
		}},
	{name: "mercenary's for half of it to its team", companion: "mercenary", healed: []string{"raider", "mercenary"},
		dealt: [tapModes]int{5000, 2400, 7500}, was: [tapModes]int{2500, 1200, 2500}, heal: tapPart(2500),
		do: func(s *skyTwinsTappers, n *NPC) {
			tap := fireTap(5000, DrainGroup)
			tap.DrainPct = 50
			spell := tapSpell(tap)
			s.w.mercHarmLocked(s.merc, &spell, n, s.now)
		}},
	{name: "creature's", healed: []string{"brute"}, dealt: [tapModes]int{5000, 3000, 5000}, was: [tapModes]int{2000, 1200, 2000}, heal: tapPart(2000),
		do: func(s *skyTwinsTappers, n *NPC) {
			spell := tapSpell(SpellEffect{Kind: EffectHP, Amount: -3000, AmountMax: -3000}, fireTap(2000, DrainCaster))
			s.w.templateLandLocked(&npcCast{npc: s.brute, tmpl: s.brute.tmpl, spell: &spell, pct: 100, target: n.ServerID}, s.now)
		}},
	{name: "creature's veil", healed: []string{"brute"}, dealt: [tapModes]int{5000, 3000, 5000}, was: [tapModes]int{5000, 3000, 5000}, heal: tapAll,
		do: func(s *skyTwinsTappers, n *NPC) { s.w.creatureProcOnNPCLocked(s.brute, n, 1, s.now) }},
}

// skyTwinsTapped is what a tap did: each hit and each heal as the raider was
// told of it (a hit they were not told of, as it landed), what was lost, what
// went to kill credit, each one's heal, the hate past the damage and the
// raider's heal, and what their damage meter counts.
type skyTwinsTapped struct {
	hits, told               []int
	lost, credit             int
	heals                    map[string]int
	hate                     int
	meterDamage, meterHealed int
	aside                    int // the damage metered on a creature beside it
}

// tap lands a tap on n at hp hit points, all of the side hurt.
func (s *skyTwinsTappers) tap(n *NPC, hp int, do func(*skyTwinsTappers, *NPC)) (got skyTwinsTapped) {
	s.t.Helper()
	s.stand(n)
	s.move(s.brute, n.X, n.Z+3)
	s.brute.Y, s.brute.castsAt = n.Y, n.ServerID
	s.mate.X, s.mate.Y, s.mate.Z, s.mate.MaxHP = s.p.X, s.p.Y, s.p.Z, skyTwinsTestHP
	s.merc.body.MaxHP = skyTwinsTestHP
	s.p.Class, s.p.Gear = 0, Gear{WeaponCond: 1, WeaponDamage: 600}
	s.p.Effects, s.pet.npc.Effects = nil, nil
	side := map[string]*int{"raider": &s.p.HP, "mate": &s.mate.HP, "pet": &s.pet.npc.HP, "charmed pet": &s.charmed.npc.HP,
		"mercenary": &s.merc.npc.HP, "brute": &s.brute.HP}
	for _, left := range side {
		*left = skyTwinsHurt
	}
	vs := GetOrCreateVisibility(s.ss[0])
	for i, id := range []EntityID{n.ServerID, s.mate.ServerID, s.pet.npc.ServerID, s.charmed.npc.ServerID, s.merc.npc.ServerID} {
		vs.ChannelEntity[i+1], vs.ChannelObjectID[i+1] = id, uint32(0x01000001+i)
	}
	proc := procIntn
	procIntn = dice(0, 99) // every proc goes off, and none is resisted
	defer func() { procIntn = proc }()
	s.fresh(n)
	n.HP, n.CurrentEnemy = hp, s.p.ServerID
	n.Threats = map[EntityID]int64{s.p.ServerID: 1}
	damage, healed := s.meter()
	s.aside = 0
	do(s, n)
	got.aside = s.aside
	got.meterDamage, got.meterHealed = s.meter()
	got.meterDamage, got.meterHealed = got.meterDamage-damage, got.meterHealed-healed
	got.lost = hp - n.HP
	for _, told := range figures(s.ss[0]) {
		if told > 0 {
			got.told = append(got.told, told)
		} else {
			got.hits = append(got.hits, -told)
		}
	}
	if len(got.hits) == 0 {
		got.hits = []int{got.lost}
	}
	got.heals = map[string]int{}
	for who, left := range side {
		if healed := *left - skyTwinsHurt; healed != 0 {
			got.heals[who] = healed
		}
	}
	got.credit = int(n.damageBy[s.p.ServerID])
	for _, hate := range n.Threats {
		got.hate += int(hate)
	}
	got.hate -= got.lost + got.heals["raider"]
	return got
}

// healedFor is each one it heals with a heal of n each, no one for none.
func (k *skyTwinsTap) healedFor(n int) map[string]int {
	heals := map[string]int{}
	for _, who := range k.healed {
		if n != 0 {
			heals[who] = n
		}
	}
	return heals
}

// heals is what it heals on a twin of hits that landed as these.
func (k *skyTwinsTap) heals(mode skyTwinsTapMode, hits []int) map[string]int {
	if k.set {
		return k.healedFor(k.was[mode])
	}
	return k.healedFor(k.heal(hits))
}

func (k *skyTwinsTap) creatures() bool { return slices.Contains(k.healed, "brute") }

// Every kind of life tap on a twin heals its own share of the damage its hit
// did there, once, with the resists, the con cut and the damage formulas
// before it: both twins, wherever they stand, and the survivor. A life steal's
// set heal is as on any creature. The numbers, credit and hate are what
// landed.
func TestSkyTwinsTapsHealWhatLanded(t *testing.T) {
	for mode := range tapModes {
		for i := range 2 {
			for _, place := range skyTwinsPlaces {
				for _, alone := range []bool{false, true} {
					s := newSkyTwinsTappers(t)
					twin, other := s.twin(i), s.twin(1-i)
					s.w.updateAggro(other, s.p.ServerID, 10)
					s.apart(place.distance)
					state := "both alive"
					if alone {
						s.kill(other, skyTwinsBolt, "")
						s.move(twin, twin.X+2*skyTwinsFar, twin.Z)
						state = "the survivor"
					}
					plain := s.creature(940120, s.mode(mode, 100))
					twin.tmpl = s.mode(mode, [2]int{100, 60}[i])
					for _, kind := range skyTwinsTapKinds {
						what := fmt.Sprintf("%s, %s, %s, mode %d: %s", twin.Name, place.name, state, mode, kind.name)
						base := s.tap(plain, skyTwinsTestHP, kind.do)
						got := s.tap(twin, skyTwinsTestHP, kind.do)
						var want []int
						for _, hit := range base.hits {
							want = append(want, skyTwinsShare(hit, 10*place.taken[i]))
						}
						if !slices.Equal(got.hits, want) || got.lost != tapAll(want) {
							t.Errorf("%s: lands %v and takes %d, want %v", what, got.hits, got.lost, want)
						}
						heals := kind.heals(mode, want)
						if !maps.Equal(got.heals, heals) {
							t.Errorf("%s: heals %v of %v that landed, want %v", what, got.heals, want, heals)
						}
						told := 0
						for _, who := range []string{"raider", "mate", "pet", "charmed pet"} {
							told += heals[who]
						}
						if kind.name == "necromancer's recorded pet" {
							told = 0 // which no one is told of
						}
						if tapAll(got.told) != told {
							t.Errorf("%s: the raider is told of %v healed, want %d", what, got.told, told)
						}
						if !kind.creatures() && (got.credit != got.lost || got.meterDamage-got.aside != got.lost) {
							t.Errorf("%s: credit for %d and %d metered of %d", what, got.credit, got.meterDamage, got.lost)
						}
						if metered := told + heals["mercenary"]; got.meterHealed != metered {
							t.Errorf("%s: %d healing metered, want %d", what, got.meterHealed, metered)
						}
						// Only an attacking companion has joined the raider on the target's hate list.
						hate := base.hate + heals[kind.companion] - base.heals[kind.companion]
						if got.hate != hate {
							t.Errorf("%s: %d threat beyond damage and the raider's heal, want %d", what, got.hate, hate)
						}
					}
				}
			}
		}
	}
}

// The two examples the owner chose from.
func TestSkyTwinsTapExamples(t *testing.T) {
	for _, tc := range []struct {
		twin     int
		distance float64
		want     int
	}{{1, skyTwinsFar, 2100}, {0, skyTwinsClose, 6500}} {
		s := newSkyTwinsTappers(t)
		s.apart(tc.distance)
		twin := s.twin(tc.twin)
		twin.tmpl = s.mode(tapAsIs, [2]int{100, 60}[tc.twin])
		got := s.tap(twin, skyTwinsTestHP, func(s *skyTwinsTappers, n *NPC) { s.cast(n, tapSpell(fireTap(5000, DrainCaster))) })
		if got.lost != tc.want || got.heals["raider"] != tc.want || !slices.Equal(got.hits, []int{tc.want}) || !slices.Equal(got.told, []int{tc.want}) {
			t.Errorf("a tap of 5000 on %s at %g: %+v, want %d dealt and healed", twin.Name, tc.distance, got, tc.want)
		}
		if got.meterDamage != tc.want || got.meterHealed != tc.want {
			t.Errorf("the meter counts %d damage and %d healing, want %d of each", got.meterDamage, got.meterHealed, tc.want)
		}
	}
}

// A tap's killing blow heals its whole hit, as on any creature, after the
// twin's changes: the first twin's distance bonus counts though it ends with
// that death, and the last's is the one it kept. A weapon's tap heals the hit
// points that were left.
func TestSkyTwinsTapsThatKill(t *testing.T) {
	for i := range 2 {
		for _, place := range skyTwinsPlaces {
			for _, last := range []bool{false, true} {
				for _, kind := range skyTwinsTapKinds {
					what := fmt.Sprintf("%s, %s, last %v: %s", [2]string{"Talon", "Bulwark"}[i], place.name, last, kind.name)
					s := newSkyTwinsTappers(t)
					twin, other := s.twin(i), s.twin(1-i)
					s.w.updateAggro(other, s.p.ServerID, 10)
					s.apart(place.distance)
					if last {
						s.kill(other, skyTwinsBolt, "")
						s.move(twin, twin.X+2*skyTwinsFar, twin.Z)
					}
					twin.tmpl = s.mode(tapCut, [2]int{100, 60}[i])
					var want []int
					for _, hit := range s.tap(s.creature(940120, s.mode(tapCut, 100)), skyTwinsTestHP, kind.do).hits {
						want = append(want, skyTwinsShare(hit, 10*place.taken[i]))
					}
					hp := tapAll(want[:len(want)-1]) + 1 // the last of its hits kills
					got := s.tap(twin, hp, kind.do)
					if !twin.Dead || got.lost != hp {
						t.Fatalf("%s: took %d of %d, dead %v", what, got.lost, hp, twin.Dead)
					}
					if !kind.creatures() && (!slices.Equal(got.hits, want) || got.credit != hp || got.meterDamage-got.aside != tapAll(want)) {
						t.Errorf("%s: %+v, want %v told and metered, and credit for %d", what, got, want, hp)
					}
					heals := kind.heals(tapCut, want)
					switch {
					case kind.left:
						heals = kind.healedFor(1)
					case kind.name == "life steal doubled by a debuff": // which ends with the kill
						heals = kind.healedFor(kind.was[tapCut] / 2)
					}
					if !maps.Equal(got.heals, heals) {
						t.Errorf("%s: heals %v of %v that landed, want %v", what, got.heals, want, heals)
					}
				}
			}
		}
	}
}

// One area tap on both twins heals what it did to each. When it kills the
// first it meets, the other takes it at the bonus just locked.
func TestSkyTwinsAreaTapOnBoth(t *testing.T) {
	for _, place := range skyTwinsPlaces {
		for _, kills := range []bool{false, true} {
			for first := range 2 {
				s := newSkyTwinsTappers(t)
				s.apart(place.distance)
				for i := range 2 {
					s.twin(i).tmpl = s.mode(tapAsIs, [2]int{100, 60}[i])
				}
				one, two := s.twin(first), s.twin(1-first)
				s.fresh(two)
				hp := skyTwinsTestHP
				if kills {
					hp = 1
				}
				got := s.tap(one, hp, func(s *skyTwinsTappers, n *NPC) {
					spell := tapSpell(fireTap(5000, DrainCaster))
					spell.Area = SpellArea{Centre: AreaOnTarget, Radius: 1000}
					s.w.landLocked(&castState{targets: []EntityID{n.ServerID}, others: []EntityID{two.ServerID}, spell: spell}, s.p, s.now)
				})
				want := [2]int{50 * place.taken[first], 50 * place.taken[1-first]}
				if one.Dead != kills || got.hits[0] != want[0] || two.MaxHP-two.HP != want[1] || got.heals["raider"] != want[0]+want[1] {
					t.Errorf("%s, %s, kills %v: dead %v, took %v and %d, healed %d; want %v", one.Name, place.name, kills, one.Dead,
						got.hits, two.MaxHP-two.HP, got.heals["raider"], want)
				}
			}
		}
	}
}

// A tap's heal is still its own share of the damage, at least 1 of it, and
// held to the hit points missing, told whole, raised once by a raid ring, and
// hate as any heal's is. One of a hit of nothing is nothing.
func TestSkyTwinsTapsKeepTheHealRules(t *testing.T) {
	spell := func(tap SpellEffect) func(*skyTwinsTappers, *NPC) {
		return func(s *skyTwinsTappers, n *NPC) { s.cast(n, tapSpell(tap)) }
	}
	far := func() (*skyTwinsTappers, *NPC) {
		s := newSkyTwinsTappers(t)
		s.apart(skyTwinsFar)
		bulwark := s.twin(1)
		bulwark.tmpl = s.mode(tapAsIs, 60)
		return s, bulwark
	}

	// a tiny tap does at least 1
	for n, want := range map[int]int{1: 1, 2: 1, 3: 1, 4: 2, 100: 42} {
		s, bulwark := far()
		if got := s.tap(bulwark, skyTwinsTestHP, spell(fireTap(n, DrainCaster))); got.lost != want || got.heals["raider"] != want {
			t.Errorf("a tap of %d: %+v, want %d dealt and healed", n, got, want)
		}
		half := fireTap(n, DrainCaster)
		half.DrainPct = 50
		if got := s.tap(bulwark, skyTwinsTestHP, spell(half)); got.lost != want || got.heals["raider"] != (want+1)/2 {
			t.Errorf("a tap of %d for half: %+v, want %d dealt and %d healed", n, got, want, (want+1)/2)
		}
		tenth := fireTap(n, DrainCaster)
		tenth.DrainPct = 10
		if got := s.tap(bulwark, skyTwinsTestHP, spell(tenth)); got.lost != want || got.heals["raider"] != want/10 {
			t.Errorf("a tap of %d for a tenth: %+v, want %d dealt and %d healed", n, got, want, want/10)
		}
	}

	// one it resists does the least it can, 1000 here of 1000 to 5000
	s, bulwark := far()
	got := s.tap(bulwark, skyTwinsTestHP, func(s *skyTwinsTappers, n *NPC) {
		procIntn = dice(0)
		tap := tapSpell(SpellEffect{Kind: EffectHP, Amount: -5000, AmountMax: -1000, Resist: StatFR, Drain: DrainCaster})
		tap.Def.Workbook = true
		s.cast(n, tap)
	})
	if got.lost != 420 || got.heals["raider"] != 420 {
		t.Errorf("a resisted spell: %+v, want 420 dealt and healed", got)
	}

	// a tap that fills its caster, and one on a caster at full health
	for short, hate := range map[int]int{100: 2100, 0: 2100} {
		s, bulwark := far()
		got := s.tap(bulwark, skyTwinsTestHP, func(s *skyTwinsTappers, n *NPC) {
			s.p.HP = s.p.MaxHPNow() - short
			s.cast(n, tapSpell(fireTap(5000, DrainCaster)))
			if s.p.HP != s.p.MaxHPNow() {
				t.Errorf("short of %d, the raider has %d of %d", short, s.p.HP, s.p.MaxHPNow())
			}
			s.p.HP = skyTwinsHurt
		})
		if !slices.Equal(got.hits, []int{2100}) || !slices.Equal(got.told, []int{2100}) {
			t.Errorf("short of %d, a tap of 2100 is told as %v and %v", short, got.hits, got.told)
		}
		if more := got.hate - 2; more != hate { // the 1 the pull began with, and the spell's 1 past its damage
			t.Errorf("short of %d, the heal is %d hate, want %d", short, more, hate)
		}
		if got.meterHealed != short {
			t.Errorf("short of %d, the meter counts %d healed", short, got.meterHealed)
		}
	}

	// a healer's raid ring
	set := database.HeroicMarksFor(EncounterMythicSkyTwins)
	class := -1
	for c := range 15 {
		if role := set.RoleFor(c); role != nil && role.HealCharismaPct > 0 {
			class = c
		}
	}
	for _, kind := range skyTwinsTapKinds {
		bonus := map[string]int{"spell": 1, "spell that gives half": 1, "group spell": 1, "life steal": 1, "weapon": 1,
			"drain over time": 0, "group drain over time": 0}
		times, ok := bonus[kind.name]
		if !ok {
			continue
		}
		s, bulwark := far()
		ring := 0
		ringed := func(s *skyTwinsTappers, n *NPC) {
			s.p.Class, s.p.Cha = class, 300
			heroicBuffs(s.p, set.RoleFor(class).RelicID)
			ring = heroicHealBonus(s.p)
			kind.do(s, n)
		}
		plain, got := s.tap(bulwark, skyTwinsTestHP, kind.do), s.tap(bulwark, skyTwinsTestHP, ringed)
		if ring <= 0 {
			t.Fatalf("class %d's ring heals %d more", class, ring)
		}
		for _, who := range kind.healed {
			if more := got.heals[who] - plain.heals[who]; more != times*ring || plain.heals[who] == 0 {
				t.Errorf("%s: the ring of %d heals the %s %d more", kind.name, ring, who, more)
			}
		}
	}

	// a twin held at 1 hit point takes nothing, and a tap on it heals nothing,
	// but for a set heal
	for _, kind := range skyTwinsTapKinds {
		s, bulwark := far()
		bulwark.fight().held = &holdOn{at: s.now, until: s.now.AddDate(100, 0, 0)} // whichever clock a hit goes by
		heals := map[string]int{}
		if kind.set {
			heals = kind.heals(tapAsIs, nil)
		}
		if got := s.tap(bulwark, skyTwinsTestHP, kind.do); got.lost != 0 || !maps.Equal(got.heals, heals) || kind.set != (len(got.told) != 0) {
			t.Errorf("%s: held, it takes %d and heals %v, told %v, want %v", kind.name, got.lost, got.heals, got.told, heals)
		}
	}

	// a mercenary's or its pet's cut damage heals as much as it does
	s, bulwark = far()
	s.w.mercDPSReductionPct, s.merc.role = 50, roleCaster
	tap := func(s *skyTwinsTappers, n *NPC) {
		spell := tapSpell(fireTap(5000, DrainCaster))
		s.w.mercHarmLocked(s.merc, &spell, n, s.now)
	}
	if got := s.tap(bulwark, skyTwinsTestHP, tap); got.lost != 1050 || got.heals["mercenary"] != 1050 {
		t.Errorf("a mercenary whose damage is halved: %+v, want 1050 dealt and healed", got)
	}
	if got := s.tap(s.creature(940120, nil), skyTwinsTestHP, tap); got.lost != 2500 || got.heals["mercenary"] != 5000 {
		t.Errorf("a mercenary whose damage is halved, on any other creature: %+v, want 2500 dealt and 5000 healed", got)
	}
}

// Life taps on any other creature heal as they did before the twins' did by
// their damage: a regular one of taken_pct 60, one with a twin's name out of
// the fight, Nagafen before a gate, at one and behind its shield, and a dummy.
func TestSkyTwinsTapsElsewhereAsBefore(t *testing.T) {
	nagafen := func(phase mythicPhase) func(*NPC) {
		return func(n *NPC) { n.mythic = &mythicFight{boss: n.ServerID, phase: phase} }
	}
	for mode := range tapModes {
		for name, on := range map[string]struct {
			taken, hp, most int // of its damage, -1 for all
			set             func(*NPC)
		}{
			"a plain creature":       {taken: 100, hp: skyTwinsTestHP, most: -1, set: func(*NPC) {}},
			"a regular Bulwark":      {taken: 60, hp: skyTwinsTestHP, most: -1, set: func(*NPC) {}},
			"a Mythic one elsewhere": {taken: 60, hp: skyTwinsTestHP, most: -1, set: func(n *NPC) { n.Name = SkyTwinsBulwarkName }},
			"Nagafen":                {taken: 100, hp: skyTwinsTestHP, most: -1, set: nagafen(mythicActive)},
			"Nagafen at a gate":      {taken: 100, hp: skyTwinsTestHP*mythicGates[0]/100 + 1000, most: 1000, set: nagafen(mythicActive)},
			"Nagafen in his shield":  {taken: 100, hp: skyTwinsTestHP, most: 0, set: nagafen(mythicGate)},
		} {
			s := newSkyTwinsTappers(t)
			n := s.creature(940120, s.mode(mode, on.taken))
			on.set(n)
			fileByHand(s.w, n)
			for _, kind := range skyTwinsTapKinds {
				dealt, was := kind.dealt[mode], kind.was[mode]
				if on.most >= 0 {
					dealt = min(dealt, on.most)
				}
				if kind.left {
					was = dealt
				}
				got := s.tap(n, on.hp, kind.do)
				if got.lost != dealt || !maps.Equal(got.heals, kind.healedFor(was)) {
					t.Errorf("%s, mode %d, %s: takes %d and heals %v, want %d and %v", name, mode, kind.name, got.lost, got.heals,
						dealt, kind.healedFor(was))
				}
			}
		}
	}

	// a killing blow heals its whole hit, but for a weapon's, and for the
	// doubling of a debuff that ends with the kill
	for _, kind := range skyTwinsTapKinds {
		s := newSkyTwinsTappers(t)
		n := s.creature(940120, s.mode(tapAsIs, 60))
		hits := s.tap(n, skyTwinsTestHP, kind.do).hits
		want := kind.was[tapAsIs]
		switch {
		case kind.left:
			want = 1
		case kind.name == "life steal doubled by a debuff":
			want /= 2
		}
		hp := tapAll(hits[:len(hits)-1]) + 1
		if got := s.tap(n, hp, kind.do); !n.Dead || !maps.Equal(got.heals, kind.healedFor(want)) {
			t.Errorf("killing any other creature, %s: dead %v, heals %v, want %v", kind.name, n.Dead, got.heals, kind.healedFor(want))
		}
	}

	// a dummy is told the hit, and the heal is as much
	s := newSkyTwinsTappers(t)
	dummy := s.creature(940120, nil)
	dummy.Dummy = TrainingDummy
	if got := s.tap(dummy, skyTwinsTestHP, skyTwinsTapKinds[0].do); got.lost != 0 || got.hits[0] != 5000 || got.heals["raider"] != 5000 {
		t.Errorf("a dummy: %+v", got)
	}
}

// A real pull of Nagafen: a tap heals its whole 5000 on him, at his gate and
// behind his shield, as before.
func TestSkyTwinsTapsOnNagafenAsBefore(t *testing.T) {
	r := newMythic(t, 1)
	inst := r.enter(t, 0)
	b, p := r.boss(t, inst), r.ps[0]
	r.pull(b, p)
	p.MaxHP = skyTwinsTestHP
	tap := func(what string, lost int) {
		t.Helper()
		p.HP, p.X, p.Y, p.Z = skyTwinsHurt, b.X, b.Y, b.Z
		before := b.HP
		r.w.mu.Lock()
		r.w.landLocked(&castState{targets: []EntityID{b.ServerID}, spell: tapSpell(fireTap(5000, DrainCaster))}, p, r.now)
		r.w.mu.Unlock()
		if before-b.HP != lost || p.HP != skyTwinsHurt+5000 {
			t.Errorf("%s: took %d and healed %d, want %d and 5000", what, before-b.HP, p.HP-skyTwinsHurt, lost)
		}
	}
	tap("pulled", 5000)
	b.HP = mythicThreshold(b, 0) + 1000
	tap("at his gate", 1000)
	r.toGate(t, inst, b, 0)
	tap("in his shield", 0)
}

// Taps in a duel heal as before: half their figure, as they do; a life steal's
// heal whole.
func TestSkyTwinsTapsInADuelAsBefore(t *testing.T) {
	d := newDuelists(t)
	duel := d.start(t)
	d.w.mu.Lock()
	defer d.w.mu.Unlock()
	now := d.at(2 * time.Second)
	proc := procIntn
	procIntn = dice(0, 99)
	defer func() { procIntn = proc }()
	d.a.MaxHP, d.b.MaxHP = 20_000, 20_000
	half := fireTap(1000, DrainCaster)
	half.DrainPct = 50
	for _, tc := range []struct {
		name       string
		lost, heal int
		do         func()
	}{
		{"a tap", 500, 500, func() { d.tap(fireTap(1000, DrainCaster), now) }},
		{"a tap that gives half", 500, 250, func() { d.tap(half, now) }},
		{"a life steal", 500, 400, func() {
			d.a.Effects = []*ActiveEffect{{Name: "Test Steal", Proc: 1000, ProcMax: 1000, Until: now.Add(time.Minute), Rules: EffectRules{ProcHeal: 400}}}
			d.w.duelProcsLocked(duel, d.a, duelMark{t: d.b}, now)
			d.a.Effects = nil
		}},
		{"a weapon's tap", 500, 500, func() {
			d.a.Gear.MainProc = &WeaponProc{Item: "Test Blade", Kind: ProcTap, Damage: 1000, Chance: 100}
			d.w.duelProcsLocked(duel, d.a, duelMark{t: d.b}, now)
		}},
	} {
		d.a.HP, d.b.HP = skyTwinsHurt, 15_000
		tc.do()
		if lost, heal := 15_000-d.b.HP, d.a.HP-skyTwinsHurt; lost != tc.lost || heal != tc.heal {
			t.Errorf("%s: took %d and healed %d, want %d and %d", tc.name, lost, heal, tc.lost, tc.heal)
		}
	}
}

// tap lands Alpha's tap on Beta as the duel's.
func (d *duelists) tap(e SpellEffect, now time.Time) {
	spell := tapSpell(e)
	spell.duel = true
	d.w.landLocked(&castState{targets: []EntityID{d.b.ServerID}, spell: spell}, d.a, now)
}
