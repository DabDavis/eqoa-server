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

const skyTwinsTestHP = 1_000_000

// skyTwinsSide is a pull of the twins by a raider with a pet, a charmed pet
// and a hired mercenary. Every roll of theirs is fixed, so a hit comes to the
// same figure on any creature of the twins' level.
type skyTwinsSide struct {
	*skyTwinsMarks
	p            *Player
	pet, charmed *petState
	merc         *mercState
}

func newSkyTwinsSide(t *testing.T) *skyTwinsSide {
	t.Helper()
	melee := meleeIntn
	t.Cleanup(func() { meleeIntn = melee })
	meleeIntn = func(n int) int { return n / 2 }

	s := &skyTwinsSide{skyTwinsMarks: newSkyTwinsMarks(t)}
	w := s.w
	s.p = s.ps[0]
	s.p.Str, s.p.Dex, s.p.Wis = 300, 300, 300
	s.p.Gear = Gear{WeaponCond: 1, WeaponDamage: 600}
	newPet := func(id EntityID, charm *charmHold) *petState {
		n := &NPC{ServerID: id, Name: "Pet", Level: 60, Owner: s.p.ServerID, World: s.p.World, Instance: s.in.id, Charm: charm}
		w.putNPCLocked(n)
		w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
		return &petState{owner: s.p, npc: n}
	}
	s.pet, s.charmed = newPet(940101, nil), newPet(940102, &charmHold{})
	w.pets = map[EntityID]*petState{s.p.ServerID: s.pet}
	kit := MercKit{Class: 0, Level: 60, Name: "Merc", Base: [7]int{300, 100, 100, 300},
		Gear: Gear{WeaponCond: 1, WeaponDamage: 600}, Bow: MercBow{Damage: 600, Range: 25, Type: 1}}
	s.merc = w.spawnMercLocked(s.p, 1, kit, MercAssist, s.now)
	s.merc.npc.Instance = s.in.id
	return s
}

// move takes n there, and the world's index of where things are with it.
func (s *skyTwinsSide) move(n *NPC, x, z float32) {
	s.w.SpatialIndex.Update(n.ServerID, n.X, n.Z, x, z)
	n.X, n.Z = x, z
}

// apart is skyTwinsApart with the world's index.
func (s *skyTwinsSide) apart(distance float64) {
	twins := []*NPC{s.twin(0), s.twin(1)}
	for _, n := range twins {
		s.w.SpatialIndex.Remove(n.ServerID, n.X, n.Z)
	}
	skyTwinsApart(twins[0], twins[1], distance)
	for _, n := range twins {
		s.w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
	}
}

// stand puts the raider's side in reach of n, at full health.
func (s *skyTwinsSide) stand(n *NPC) {
	x, z := n.X, n.Z+3
	s.w.SpatialIndex.Update(s.p.ServerID, s.p.X, s.p.Z, x, z)
	s.p.X, s.p.Y, s.p.Z = x, n.Y, z
	s.p.HP, s.p.MaxHP, s.p.Power, s.p.MaxPower = skyTwinsTestHP, skyTwinsTestHP, 10_000, 10_000
	for _, m := range []*NPC{s.pet.npc, s.charmed.npc, s.merc.npc} {
		s.move(m, x, z)
		m.Y, m.HP, m.MaxHP = n.Y, skyTwinsTestHP, skyTwinsTestHP
	}
}

// creature is one of the twins' level beside them that is not in their fight.
func (s *skyTwinsSide) creature(id EntityID, tmpl *ClassTemplate) *NPC {
	n := &NPC{ServerID: id, Name: "Veeshan's Bulwark", Level: 65, World: s.p.World, Instance: s.in.id, tmpl: tmpl,
		HP: skyTwinsTestHP, MaxHP: skyTwinsTestHP}
	s.w.putNPCLocked(n)
	s.w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
	return n
}

// spell lands a harmful spell of the raider's, n one of its area's others
// when it is at another creature.
func (s *skyTwinsSide) spell(n, at *NPC, duration time.Duration, e SpellEffect) {
	e.AmountMax = e.Amount
	cs := &castState{targets: []EntityID{at.ServerID}, spell: CastSpell{Name: "Test Spell",
		Def: SpellDef{Harmful: true, Duration: duration, Effects: []SpellEffect{e}}}}
	if at != n {
		cs.others = []EntityID{n.ServerID}
		cs.spell.Area = SpellArea{Centre: AreaOnTarget, Radius: 1000}
	}
	s.w.landLocked(cs, s.p, s.now)
}

func (s *skyTwinsSide) effect(e ActiveEffect) []*ActiveEffect {
	e.SpellID, e.Name, e.Until = 9400, "Test Effect", s.now.Add(time.Minute)
	if e.HPTick != 0 {
		e.NextTick = s.now
	}
	return []*ActiveEffect{&e}
}

func (s *skyTwinsSide) ring(n *NPC, class int, hit func(func(int, string) bool) bool) {
	set := database.HeroicMarksFor(EncounterMythicSkyTwins)
	s.p.Class = class
	heroicBuffs(s.p, set.RoleFor(class).RelicID)
	hit(func(amount int, element string) bool {
		return s.w.heroicDamageLocked(s.ss[0], s.p, n, amount, element, s.now)
	})
}

// gust calls the Ultimate Windblade's Gust on n, which nukes it at once.
func (s *skyTwinsSide) gust(n *NPC) {
	s.t.Helper()
	proc, ok := WeaponProcOf(0, "Ultimate Windblade", "")
	if !ok || proc.Kind != ProcGuardian {
		s.t.Fatalf("the Ultimate Windblade's proc is %+v", proc)
	}
	s.p.Gear.MainProc = &proc
	s.w.weaponProcLocked(s.ss[0], s.p, n, s.now)
}

// charmedTurn is the charmed pet's first turn in a fight with n by its own
// template's skills (charmOwnCasts), and the end of any cast it begins.
func (s *skyTwinsSide) charmedTurn(n *NPC, own database.ClassTemplate, abilities ...templateAbility) {
	s.t.Helper()
	ps := s.charmed
	s.w.templates.byName = map[string]*ClassTemplate{"own": {ClassTemplate: own, abilities: abilities}}
	s.w.templates.use = map[string]string{database.NPCClassKey(ps.npc.Name): "own"}
	if ps.tmpl = s.w.charmTemplateLocked(ps.npc); ps.tmpl == nil {
		s.t.Fatal("the charmed pet has none of its own skills")
	}
	s.w.pets[s.p.ServerID] = ps // the raider's one pet
	ps.target, ps.npc.tfight = n.ServerID, nil
	if ps.npc.RoundTarget != n.ServerID {
		ps.npc.endRound() // its first fight with n: else its round goes on from foe to foe (petFightLocked)
	}
	s.w.petFightLocked(ps, n, 0, s.now)
	s.w.petCastSystemLocked(s.now.Add(time.Minute))
	s.w.pets[s.p.ServerID], ps.tmpl = s.pet, nil
}

// skyTwinsHits are the kinds of damage a creature takes, each through the code
// that works it out and lands it. The melee ones are those that any other
// creature's taken_pct is of.
var skyTwinsHits = []struct {
	name  string
	melee bool
	do    func(*skyTwinsSide, *NPC)
}{
	{"player melee", true, func(s *skyTwinsSide, n *NPC) { s.w.playerHitLocked(s.ss[0], s.p, n, 0x01000001) }},
	{"player bow", true, func(s *skyTwinsSide, n *NPC) {
		s.p.Swing.Kind = swingRange1
		s.w.playerHitLocked(s.ss[0], s.p, n, 0x01000001)
	}},
	{"player bow of two arrows", true, func(s *skyTwinsSide, n *NPC) {
		s.p.Swing.Kind = swingRange4
		s.w.playerHitLocked(s.ss[0], s.p, n, 0x01000001)
	}},
	{"pet melee", true, func(s *skyTwinsSide, n *NPC) { s.w.petHitLocked(s.pet, n, s.now) }},
	{"charmed pet melee", true, func(s *skyTwinsSide, n *NPC) { s.w.petHitLocked(s.charmed, n, s.now) }},
	{"pet taunt", true, func(s *skyTwinsSide, n *NPC) { s.w.petTauntLocked(s.pet, n, s.now) }},
	{"mercenary melee", true, func(s *skyTwinsSide, n *NPC) { s.w.mercMeleeHitLocked(s.merc, n, s.now) }},
	{"mercenary bow", true, func(s *skyTwinsSide, n *NPC) {
		s.merc.shot = &mercShot{target: n.ServerID, lands: s.now}
		s.w.mercShotLandLocked(s.merc, s.now)
	}},
	{"creature melee", true, func(s *skyTwinsSide, n *NPC) {
		s.w.npcHitNPCLocked(&NPC{ServerID: 940110, Name: "Guard", Level: 60, World: n.World, HP: 1, MaxHP: 1}, n, s.now)
	}},

	{"fire spell", false, func(s *skyTwinsSide, n *NPC) {
		s.spell(n, n, 0, SpellEffect{Kind: EffectHP, Amount: -5000, Resist: StatFR})
	}},
	{"cold spell", false, func(s *skyTwinsSide, n *NPC) {
		s.spell(n, n, 0, SpellEffect{Kind: EffectHP, Amount: -5000, Resist: StatCR})
	}},
	{"spell of no resist", false, func(s *skyTwinsSide, n *NPC) {
		s.spell(n, n, 0, SpellEffect{Kind: EffectHP, Amount: -5000})
	}},
	{"area spell at another", false, func(s *skyTwinsSide, n *NPC) {
		s.spell(n, s.creature(940111, nil), 0, SpellEffect{Kind: EffectHP, Amount: -5000, Resist: StatFR})
	}},
	{"life tap", false, func(s *skyTwinsSide, n *NPC) {
		s.spell(n, n, 0, SpellEffect{Kind: EffectHP, Amount: -5000, Drain: DrainCaster})
	}},
	{"damage over time, two ticks", false, func(s *skyTwinsSide, n *NPC) {
		s.spell(n, n, time.Minute, SpellEffect{Kind: EffectHPTick, Amount: -5000, Resist: StatFR})
		s.w.tickNPCEffectLocked(n, n.Effects[0], n.Effects[0].NextTick)
	}},
	{"weapon proc", false, func(s *skyTwinsSide, n *NPC) {
		s.p.Gear.MainProc = &WeaponProc{Item: "Test Blade", Kind: ProcHit, Damage: 5000, Chance: 100}
		s.w.weaponProcLocked(s.ss[0], s.p, n, s.now)
	}},
	{"weapon life tap", false, func(s *skyTwinsSide, n *NPC) {
		s.p.Gear.MainProc = &WeaponProc{Item: "Test Blade", Kind: ProcTap, Damage: 5000, Chance: 100}
		s.w.weaponProcLocked(s.ss[0], s.p, n, s.now)
	}},
	{"weapon damage over time", false, func(s *skyTwinsSide, n *NPC) {
		s.p.Gear.MainProc = &WeaponProc{Item: "Test Blade", Kind: ProcDoT, Damage: 5000, Chance: 100, Duration: time.Minute}
		s.w.weaponProcLocked(s.ss[0], s.p, n, s.now)
	}},
	{"Gust's nuke", false, func(s *skyTwinsSide, n *NPC) {
		s.gust(n)
		s.w.gustLeavingLocked(s.p)
	}},
	{"Gust's four hits", false, func(s *skyTwinsSide, n *NPC) {
		s.gust(n)
		s.fresh(n) // past its nuke
		procIntn = dice(99)
		for i := range gustHits {
			s.w.gustSystem(s.now.Add(time.Duration(i+1) * gustEvery))
		}
		if len(s.w.gusts) != 0 {
			s.t.Error("Gust stays after its hits")
		}
	}},
	{"buff or item proc", false, func(s *skyTwinsSide, n *NPC) {
		s.p.Effects = s.effect(ActiveEffect{Proc: 5000, ProcMax: 5000})
		s.w.playerProcsLocked(s.ss[0], s.p, n, s.now)
	}},
	{"raid ring on an attack", false, func(s *skyTwinsSide, n *NPC) {
		s.ring(n, 1, func(hit func(int, string) bool) bool { return s.p.heroicDamageProcs(false, hit) })
	}},
	{"raid ring on a spell", false, func(s *skyTwinsSide, n *NPC) {
		s.ring(n, 10, func(hit func(int, string) bool) bool { return s.p.heroicDamageProcs(true, hit) })
	}},
	{"player damage shield", false, func(s *skyTwinsSide, n *NPC) {
		s.p.Effects = s.effect(ActiveEffect{Shield: &Shield{Min: 5000, Max: 5000}})
		s.w.playerShieldsLocked(s.ss[0], s.p, n, s.now)
	}},
	{"worn item's answer", false, func(s *skyTwinsSide, n *NPC) {
		s.p.Gear.Shields = []WornShield{{Item: "Test Cloak", Damage: 5000}}
		s.w.playerShieldsLocked(s.ss[0], s.p, n, s.now)
	}},
	{"pet spell", false, func(s *skyTwinsSide, n *NPC) {
		a := &templateAbility{TemplateAbility: database.TemplateAbility{Kind: database.AbilityNuke}}
		s.w.petLandLocked(&petCast{ps: s.pet, a: a, spell: skyTwinsTestNuke(), target: n.ServerID}, s.now)
	}},
	{"pet damage over time", false, func(s *skyTwinsSide, n *NPC) {
		s.w.tickNPCEffectLocked(n, s.effect(ActiveEffect{Caster: s.p.ServerID, pet: s.pet.npc.ServerID, HPTick: -5000})[0], s.now)
	}},
	{"pet proc", false, func(s *skyTwinsSide, n *NPC) {
		s.pet.npc.Effects = s.effect(ActiveEffect{Proc: 5000, ProcMax: 5000})
		s.w.petProcsLocked(s.pet, n, s.now)
	}},
	{"pet damage shield", false, func(s *skyTwinsSide, n *NPC) {
		s.pet.npc.Effects = s.effect(ActiveEffect{Shield: &Shield{Min: 5000, Max: 5000}})
		s.w.petShieldsLocked(s.pet.npc, n, s.now)
	}},
	{"charmed pet's own spell", false, func(s *skyTwinsSide, n *NPC) {
		a := templateAbility{TemplateAbility: database.TemplateAbility{Kind: database.AbilityNuke}}
		a.byClass[s.charmed.npc.Class] = []*CastSpell{skyTwinsTestNuke()}
		s.charmedTurn(n, database.ClassTemplate{}, a)
	}},
	{"charmed pet's own kick", false, func(s *skyTwinsSide, n *NPC) {
		s.charmedTurn(n, database.ClassTemplate{KickDamage: 5000, KickEvery: 10})
	}},
	{"charmed pet's own timed special", false, func(s *skyTwinsSide, n *NPC) {
		s.charmedTurn(n, database.ClassTemplate{SpecialFixed: 5000, SpecialEvery: 30})
	}},
	{"charmed pet's own taunt", false, func(s *skyTwinsSide, n *NPC) {
		s.charmedTurn(n, database.ClassTemplate{}, templateAbility{TemplateAbility: database.TemplateAbility{
			Kind: database.AbilityTaunt, Hits: [][3]float64{{60, 5000, 5000}}}})
	}},
	{"charmed pet's own taunt of a melee hit", true, func(s *skyTwinsSide, n *NPC) {
		s.charmedTurn(n, database.ClassTemplate{}, templateAbility{TemplateAbility: database.TemplateAbility{Kind: database.AbilityTaunt}})
	}},
	{"charmed pet's template proc", false, func(s *skyTwinsSide, n *NPC) {
		s.charmed.tmpl = &petTemplate{tmpl: &ClassTemplate{ClassTemplate: database.ClassTemplate{ProcChance: 100, ProcDamage: 5000}}}
		s.w.petTemplateProcLocked(s.charmed, n, s.now)
		s.charmed.tmpl = nil
	}},
	{"mercenary spell", false, func(s *skyTwinsSide, n *NPC) {
		s.w.mercHarmLocked(s.merc, skyTwinsTestNuke(), n, s.now)
	}},
	{"mercenary damage over time", false, func(s *skyTwinsSide, n *NPC) {
		s.w.tickNPCEffectLocked(n, s.effect(ActiveEffect{merc: s.merc.npc.ServerID, HPTick: -5000})[0], s.now)
	}},
}

func skyTwinsTestNuke() *CastSpell {
	return &CastSpell{Name: "Test Nuke", Def: SpellDef{Harmful: true,
		Effects: []SpellEffect{{Kind: EffectHP, Amount: -5000, AmountMax: -5000}}}}
}

// skyTwinsLanded is a hit on a creature: what it lost, what chat's numbers
// told of it (the damage meter counts those), what went to kill credit, and
// the hate past the damage.
type skyTwinsLanded struct {
	lost, told, credit, hate int
}

// fresh is n at full health in no fight, and chat's numbers so far forgotten.
func (s *skyTwinsSide) fresh(n *NPC) {
	n.HP, n.MaxHP, n.Effects, n.Threats, n.damageBy = skyTwinsTestHP, skyTwinsTestHP, nil, nil, nil
	drain(s.ss[0])
}

func (s *skyTwinsSide) land(n *NPC, do func(*skyTwinsSide, *NPC)) (got skyTwinsLanded) {
	s.t.Helper()
	s.stand(n)
	s.p.Class, s.p.Swing.Kind, s.p.Gear = 0, 0, Gear{WeaponCond: 1, WeaponDamage: 600}
	s.p.Effects, s.pet.npc.Effects = nil, nil
	vs := GetOrCreateVisibility(s.ss[0])
	vs.ChannelEntity[1], vs.ChannelObjectID[1] = n.ServerID, 0x01000001
	proc := procIntn
	procIntn = dice(0, 99) // every proc goes off, and none is resisted
	defer func() { procIntn = proc }()
	s.fresh(n)
	do(s, n)
	got.lost = n.MaxHP - n.HP
	for _, told := range figures(s.ss[0]) {
		got.told -= min(told, 0)
	}
	got.credit = int(n.damageBy[s.p.ServerID])
	for _, hate := range n.Threats {
		got.hate += int(hate)
	}
	got.hate -= got.lost
	return got
}

// skyTwinsPlaces are where the twins' distance changes most, and what each
// takes there of every kind of damage.
var skyTwinsPlaces = []struct {
	name     string
	distance float64
	taken    [2]int // Talon's percent and Bulwark's, whose taken_pct is 60
}{
	{"close", skyTwinsClose, [2]int{130, 78}},
	{"neutral", skyTwinsNeutral, [2]int{100, 60}},
	{"far", skyTwinsFar, [2]int{70, 42}},
}

// skyTwinsShare is n at that many parts of a thousand, rounded once.
func skyTwinsShare(n, share int) int { return (n*share + 500) / 1000 }

// Every kind of damage on a twin takes its distance bonus once and its
// template's taken_pct once, after any resist, both while both live and for
// the survivor. The numbers, credit and hate are what lands. Other creatures,
// the regular Bulwark among them, take their taken_pct of melee and bows alone.
func TestSkyTwinsTakeEveryKindOfDamageOnce(t *testing.T) {
	for _, resists := range []database.ClassTemplate{{}, {ResistKind: "FR:40", TakenResist: "CR:120"}} {
		template := func(taken int) *ClassTemplate {
			d := resists
			d.TakenPct = taken
			return &ClassTemplate{ClassTemplate: d}
		}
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
					twin.tmpl = template([2]int{100, 60}[i])
					plain, regular := s.creature(940120, template(100)), s.creature(940121, template(60))
					for _, hit := range skyTwinsHits {
						what := fmt.Sprintf("%s, %s, %s, resists %q: %s", twin.Name, place.name, state, resists.ResistKind, hit.name)
						base := s.land(plain, hit.do)
						if base.lost < 20 || hit.name != "creature melee" && (base.told != base.lost || base.credit != base.lost) {
							t.Fatalf("%s: the plain hit is %+v", what, base)
						}
						got := s.land(twin, hit.do)
						want := skyTwinsShare(base.lost, 10*place.taken[i])
						// today's (jibrish 2026-12-03, #936 item 13): a charmed pet's taunt of a melee hit rounds once more (58 for 57)
						if hit.name == "charmed pet's own taunt of a melee hit" && got.lost == want+1 {
							want = got.lost
						}
						if got.lost != want {
							t.Errorf("%s: takes %d of %d, want %d", what, got.lost, base.lost, want)
						}
						if hit.name != "creature melee" && (got.told != got.lost || got.credit != got.lost) {
							t.Errorf("%s: %+v, not what it lost", what, got)
						}
						if hit.name == "life tap" || hit.name == "weapon life tap" {
							// Remove the heal's threat so this compares the hit's threat.
							got.hate, base.hate = got.hate-got.lost, base.hate-base.lost
						}
						if hit.name != "pet taunt" && got.hate != base.hate { // which tops the hate list
							t.Errorf("%s: %d more hate than damage, want %d", what, got.hate, base.hate)
						}
						want, off := base.lost, 0
						if hit.melee {
							want, off = skyTwinsShare(base.lost, 600), 1 // rounded at each step
						}
						if hit.name == "charmed pet's own kick" || hit.name == "charmed pet's own timed special" || hit.name == "charmed pet's own taunt" {
							want = skyTwinsCharmedSpecial(want, 5064) // today's (jibrish 2026-12-03, #936 item 13): 5064 of 5106
						}
						if got := s.land(regular, hit.do).lost; got < want-off || got > want+off {
							t.Errorf("%s: a regular creature of taken_pct 60 takes %d, want %d", what, got, want)
						}
					}
				}
			}
		}
	}
}

// Resists cut a twin's hits by as much as any creature's.
func TestSkyTwinsResistsStillCount(t *testing.T) {
	s := newSkyTwinsSide(t)
	s.apart(skyTwinsNeutral)
	s.twin(1).tmpl = &ClassTemplate{ClassTemplate: database.ClassTemplate{TakenPct: 60, ResistKind: "FR:40", TakenResist: "CR:120"}}
	for name, want := range map[string]int{"fire spell": 1800, "cold spell": 3600, "spell of no resist": 3000} {
		for _, hit := range skyTwinsHits {
			if hit.name != name {
				continue
			}
			if got := s.land(s.twin(1), hit.do).lost; got != want {
				t.Errorf("Bulwark takes %d of a %s of 5000, want %d", got, name, want)
			}
		}
	}
}

func TestSkyTwinsSmallHitsAndHitsOfNothing(t *testing.T) {
	s := newSkyTwinsSide(t)
	w, bulwark := s.w, s.twin(1)
	s.apart(skyTwinsFar)
	bulwark.tmpl = &ClassTemplate{ClassTemplate: database.ClassTemplate{TakenPct: 60}}
	for hit, want := range map[int]int{-5: -5, 0: 0, 1: 1, 2: 1, 3: 1, 4: 2, 100: 42} {
		if got := w.npcTakesLocked(bulwark, hit, s.now); got != want {
			t.Errorf("Bulwark takes %d of a hit of %d, want %d", got, hit, want)
		}
	}
	if got := bulwark.meleeTaken(100); got != 100 {
		t.Errorf("meleeTaken took its taken_pct of a hit too: %d", got)
	}
	if got := bulwark.meleeTaken(0); got != 1 {
		t.Errorf("meleeTaken makes %d of a hit of 0, want 1", got)
	}
	if line := w.templateLineLocked(bulwark, s.now); !strings.Contains(line, "damage of every kind taken 60%") {
		t.Errorf("#stats says %q", line)
	}

	bulwark.tmpl.healBelow = 50 // a melee hit heals one under this, and 1 lands
	bulwark.HP = bulwark.MaxHP / 10
	before := bulwark.HP
	if got := w.npcTakesLocked(bulwark, bulwark.meleeTaken(100), s.now); got != 1 || bulwark.HP != before+100 {
		t.Errorf("behind its heal shield it takes %d, its health from %d to %d", got, before, bulwark.HP)
	}
	bulwark.tmpl.healBelow = 0

	bulwark.fight().held = &holdOn{at: s.now, until: s.now.Add(time.Minute)}
	if got := w.npcTakesLocked(bulwark, 100, s.now); got != 0 {
		t.Errorf("held, it takes %d", got)
	}
	bulwark.fight().held = nil

	bulwark.tmpl = nil
	for _, hit := range skyTwinsHits {
		base := s.land(s.creature(940120, nil), hit.do).lost
		if got, want := s.land(bulwark, hit.do).lost, skyTwinsShare(base, 700); got != want {
			t.Errorf("with no template, %s: takes %d, want %d", hit.name, got, want)
		}
	}
}

// Both twins' bonuses raise and cut all they deal, each once, on players, pets
// and mercenaries: a raid that gets its balance wrong has a Talon that hits
// harder, on purpose. The bonuses go over the swing caps, and nothing after
// them cuts a hit again.
func TestSkyTwinsDealEveryKindOfDamageOnce(t *testing.T) {
	const deadOther = -1
	for i := range 2 {
		for _, tc := range []struct {
			name          string
			distance      float64
			health, other int // in hundredths of a percent, deadOther once the other has died
			share         int // in thousandths
		}{
			{"distance alone, close", skyTwinsClose, 8000, 8000, 1300},
			{"nothing", skyTwinsNeutral, 8000, 8000, 1000},
			{"distance alone, far", skyTwinsFar, 8000, 8000, 700},
			{"20 points ahead alone", skyTwinsNeutral, 8000, 6000, 1200},
			{"20 points ahead, close", skyTwinsClose, 8000, 6000, 1560},
			{"20 points ahead, far", skyTwinsFar, 8000, 6000, 840},
			{"20 points behind, close", skyTwinsClose, 6000, 8000, 1300},
			{"0.99 points ahead", skyTwinsNeutral, 8000, 7901, 1000},
			{"1 point ahead, close", skyTwinsClose, 8000, 7900, 1313},
			{"the survivor at 80%, close", skyTwinsClose, 8000, deadOther, 2340},
			{"the survivor at 80%, halfway", skyTwinsNeutral, 8000, deadOther, 1800},
			{"the survivor at 80%, far", skyTwinsFar, 8000, deadOther, 1260},
			{"the survivor at 0.99%, close", skyTwinsClose, 99, deadOther, 1300},
			{"the survivor at 1%, far", skyTwinsFar, 100, deadOther, 707},
		} {
			s := newSkyTwinsSide(t)
			w, now := s.w, s.now
			twin, other := s.twin(i), s.twin(1-i)
			crit := skyTwinsInstalled(t, i).SpecialFixed
			twin.tmpl = &ClassTemplate{ClassTemplate: database.ClassTemplate{MeleePct: 100, TakenPct: 100, SpecialFixed: crit, SpecialEvery: 10},
				areaRampage: &database.TemplateAbility{Kind: database.AbilityRampage, Radius: 10, DamagePct: 100}}
			w.updateAggro(twin, s.p.ServerID, 10)
			s.apart(tc.distance)
			twin.HP = tc.health // of 10000
			if tc.other == deadOther {
				s.kill(other, skyTwinsBolt, "")
				s.move(twin, twin.X+2*skyTwinsFar, twin.Z)
				twin.HP = 5000
			} else {
				other.HP = tc.other
				w.encounterSystem(now)
			}

			breath := &npcCast{npc: twin, tmpl: twin.tmpl, spell: skyTwinsTestBreath(990001, "Breath", StatFR), pct: 100, target: s.p.ServerID}
			melee := func() {
				w.npcAttackPlayer(twin, s.p.ServerID, now)
				for _, n := range []*NPC{s.pet.npc, s.merc.npc} {
					w.npcMeleeOnPetLocked(twin, n, 100, false, now)
				}
			}
			rampage := func() { // through its warning
				w.skyTwinsRampageWarnLocked(twin, s.p.ServerID, now, now.Add(skyTwinsRampageWarn))
				w.skyTwinsRampageStepLocked(s.in.skyTwins, now.Add(skyTwinsRampageWarn))
			}
			swingCap := [2]int{skyTwinsTalonSwingCap, skyTwinsBulwarkSwingCap}[i]
			for _, hit := range []struct {
				name        string
				swing, base int
				do          func()
			}{
				{"melee", 700, 700, melee},
				{"melee over its cap", 5000, swingCap, melee},
				{"crit", 700, crit, func() {
					for _, id := range []EntityID{s.p.ServerID, s.pet.npc.ServerID, s.merc.npc.ServerID} {
						w.critHitLocked(twin, id, now)
					}
					w.critLandSystem(now.Add(critSwing(twin, specialVisual(twin.tmpl))))
				}},
				{"breath", 700, 1200, func() { w.templateLandLocked(breath, now) }},
				{"rampage", 700, 700, rampage},
				{"rampage over its cap", 5000, swingCap, rampage},
			} {
				s.stand(twin)
				s.move(s.charmed.npc, 900, 900) // out of it: one pet is enough
				twin.tmpl.MeleeFixed = hit.swing
				hit.do()
				want := skyTwinsShare(hit.base, tc.share)
				for who, got := range map[string]int{"player": skyTwinsTestHP - s.p.HP, "pet": skyTwinsTestHP - s.pet.npc.HP,
					"mercenary": skyTwinsTestHP - s.merc.npc.HP} {
					if got != want {
						t.Errorf("%s, %s: %s deals a %s %d, want %d", twin.Name, tc.name, hit.name, who, got, want)
					}
				}
			}
		}
	}
}

// The twins' debuffs take stats and no hit points, whatever the bonuses.
func TestSkyTwinsDebuffsOnlyLowerStats(t *testing.T) {
	for i, element := range []Stat{StatFR, StatCR} {
		s := newSkyTwinsSide(t)
		w, twin := s.w, s.twin(i)
		w.updateAggro(twin, s.p.ServerID, 10)
		s.apart(skyTwinsClose)
		twin.HP = 8000
		s.twin(1 - i).HP = 6000
		w.encounterSystem(s.now)
		s.stand(twin)
		s.p.HP /= 2
		hp, most := s.p.HP, s.p.MaxHPNow()
		debuff := &CastSpell{SpellID: 990105, Name: "Searing", resist: element, Def: SpellDef{Harmful: true, Duration: 24 * time.Second}}
		for stat, amount := range map[Stat]int{element: -60, StatSta: -25, StatAgi: -25} {
			debuff.Def.Effects = append(debuff.Def.Effects, SpellEffect{Kind: EffectStat, Stat: stat, Amount: amount, AmountMax: amount, Resist: element})
		}
		was := [3]int{s.p.StatNow(element), s.p.StatNow(StatSta), s.p.StatNow(StatAgi)}
		w.templateLandLocked(&npcCast{npc: twin, tmpl: twin.tmpl, spell: debuff, pct: 100, target: s.p.ServerID, debuff: true}, s.now)
		landed := slices.DeleteFunc(slices.Clone(s.p.Effects), func(e *ActiveEffect) bool { return skyTwinsShowEffect(e.SpellID) }) // the raid's lines aside
		if len(landed) != 1 || landed[0].Caster != twin.ServerID {
			t.Fatalf("%s's debuff did not land: %+v", twin.Name, landed)
		}
		m := landed[0].Mods
		if got := map[Stat]int{StatFR: m.FR, StatCR: m.CR}[element]; got != -60 || m.Sta != -25 || m.Agi != -25 {
			t.Errorf("%s's debuff is %+v, over %v", twin.Name, m, was)
		}
		for d := time.Second; d < 24*time.Second; d += time.Second {
			w.effectSystem(s.now.Add(d))
		}
		if s.p.HP != hp {
			t.Errorf("%s's debuff took %d hit points (of %d, now of %d)", twin.Name, hp-s.p.HP, most, s.p.MaxHPNow())
		}
	}
}

// skyTwinsCharmedSpecial is today's share of a charmed pet's own special (its kick, timed special,
// taunt) on a templated creature: n scaled as 5106 became `of` after main's combat changes of
// 2026-12-01..03 (jibrish, 2026-12-03, board #936 item 13: "accepts the new, harder numbers").
func skyTwinsCharmedSpecial(n, of int) int {
	return int(math.Round(float64(n) * float64(of) / 5106))
}
