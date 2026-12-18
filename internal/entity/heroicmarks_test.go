package entity

import (
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/ground"
)

func TestHeroicMarksCreditAndMastery(t *testing.T) {
	r := newMythic(t, 2)
	w := r.w
	b := r.boss(t, r.enter(t, 0))
	var got string
	w.OnKill(func(c KillCredit) { got = c.HeroicBoss })
	credit := func(n *NPC) string {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.creditKillLocked(r.ss[0], r.ps[0], n)
		return got
	}
	if credit(b) != "" {
		t.Fatal("marks enabled by default")
	}
	w.heroicMarks = true
	for _, n := range []*NPC{
		{ServerID: mythicTestBoss, Name: "Lord Nagafen", World: 3},
		{ServerID: 1234, Name: MythicGuardName, World: b.World, Instance: b.Instance, mythic: b.mythic},
	} {
		if credit(n) != "" {
			t.Fatalf("%s gave heroic clear credit", n.Name)
		}
	}
	if credit(b) != EncounterMythicNagafen {
		t.Fatal("the instanced boss did not give heroic clear credit")
	}
	set := database.HeroicMarksFor(EncounterMythicNagafen)
	w.SetCMCatalog([]database.CMRankRow{
		{ID: set.Mastery.Base, Name: "God Touched", Mastery: "God Touched", Rank: 1, Cost: 75, Classes: 32767, Races: 2047, Enabled: true},
		{ID: set.Mastery.ID, Name: set.Mastery.Name, Mastery: "God Touched", Rank: 2, Parent: set.Mastery.Base, Cost: 75, Classes: 32767, Races: 2047, Effects: "FR:25", Enabled: true},
	})
	s := r.ss[0]
	p := r.ps[0]
	p.Mastery.Points = 150
	if _, shown := w.CMNodeOf(s, set.Mastery.ID, CMKnows{}); shown {
		t.Fatal("locked rank is shown")
	}
	if res := w.BuyCM(s, set.Mastery.ID, CMKnows{}); res.Refusal == "" {
		t.Fatal("locked rank bought")
	}
	unlocked := CMKnows{HeroicUnlocks: map[string]bool{set.Boss: true}}
	listed := w.CMList(s, unlocked)
	if !slices.ContainsFunc(listed, func(e CMEntry) bool { return e.ID == set.Mastery.ID && e.Cost == 75 && !e.Known }) {
		t.Fatalf("rank II should be visible and require rank I: %+v", listed)
	}
	if res := w.BuyCM(s, set.Mastery.ID, unlocked); res.Refusal == "" {
		t.Fatal("rank II bought before rank I")
	}
	if res := w.BuyCM(s, set.Mastery.Base, CMKnows{}); res.Refusal != "" {
		t.Fatal(res.Refusal)
	}
	if res := w.BuyCM(s, set.Mastery.ID, unlocked); res.Refusal != "" || res.Paid != 75 || res.Mastery.Points != 0 {
		t.Fatalf("rank II purchase: %+v", res)
	}
}

func TestHeroicMarksCombat(t *testing.T) {
	r := newProcRig(t)
	p, npc, w := r.friend, r.npc, r.w
	now := time.Now()
	set := database.HeroicMarksFor(EncounterMythicNagafen)
	defer func(before func(int) int) { procIntn = before }(procIntn)
	setRole := func(class int) {
		p.Class = class
		heroicBuffs(p, set.RoleFor(class).RelicID)
	}
	setRole(0)
	w.heroicTaunts = map[int][]SpellEffect{1608: {{Kind: EffectHate, Amount: 594, Scale: StatStr, ScalePct: 11}}}
	npc.Threats = map[EntityID]int64{p.ServerID: 100, r.p.ServerID: 5_000}
	procIntn = func(int) int { return 25 }
	w.heroicAttackProcsLocked(r.fsess, p, npc, now)
	if npc.Threats[p.ServerID] != 100 {
		t.Fatal("tank proc rolled at 25")
	}
	procIntn = func(int) int { return 24 }
	want := 100 + pctOf(int64(playerTauntHate(594+p.StatNow(StatStr)*11/100)), 105)
	w.heroicAttackProcsLocked(r.fsess, p, npc, now)
	if got := npc.Threats[p.ServerID]; got != want {
		t.Fatalf("tank threat %d, want additive %d", got, want)
	}
	setRole(1)
	hp := npc.HP
	w.heroicAttackProcsLocked(r.fsess, p, npc, now)
	if loss := hp - npc.HP; loss != 25 {
		t.Fatalf("melee fire proc %d, want 25", loss)
	}
	wp, _ := WeaponProcOf(9001, "Selo's Jeweled Rapier", "")
	p.Gear.MainProc = &wp
	figures(r.fsess)
	procIntn = dice(0, 99, 0)
	r.hit()
	if got := figures(r.fsess); len(got) != 3 || got[0] != -140 || got[1] != -25 { // the procs first (roundprocs.go)
		t.Fatalf("auto attack and independent weapon and relic procs: %v", got)
	}
	p.Gear.MainProc = nil
	setRole(10)
	cast := func(roll int) (int, *castState) {
		procIntn = func(int) int { return roll }
		cs := &castState{targets: []EntityID{npc.ServerID}, spell: CastSpell{
			Name: "Test bolt", Def: SpellDef{Harmful: true, Effects: []SpellEffect{{Kind: EffectHP, Amount: -50, AmountMax: -50}}},
		}}
		hp := npc.HP
		w.landLocked(cs, p, now)
		return hp - npc.HP, cs
	}
	control, _ := cast(50)
	hit, cs := cast(49)
	copyForSplash := *cs
	if hit-control != 75 || copyForSplash.takeHeroicSpellRoll() {
		t.Fatalf("spell and relic damage %d, ordinary spell damage %d, want one 75-point proc", hit, control)
	}
	setRole(7)
	p.BaseCha = 600
	p.CMEffects[cmSlotCap+int(StatCha-StatStr)] = 250
	p.RecalcStats(false)
	if p.StatNow(StatCha) != 600 {
		t.Fatalf("healer has %d charisma, fixture requires 600", p.StatNow(StatCha))
	}
	for _, kind := range []EffectKind{EffectHP, EffectHPTick} {
		heal := heroicHealEffects(&castState{}, p, []SpellEffect{{Kind: kind, Amount: 150, Cap: 150}})
		if got := spellAmount(heal[0], p); got != 180 {
			t.Fatalf("heal bonus on %v = %d, want 180 through the original cap", kind, got)
		}
	}
}

// heroicRingCase is the relic buffs on and which of the two bosses' works, by its
// place in the catalog, -1 for neither.
type heroicRingCase struct {
	name  string
	worn  []int
	works int
}

// heroicBuffs leaves on p, of the relics' buffs, those of the relics given by
// pattern, as their Uses put them on (database.installHeroicRelic).
func heroicBuffs(p *Player, relics ...int) {
	keep := p.Effects[:0]
	for _, e := range p.Effects {
		if !heroicRelicBuff(e.SpellID) {
			keep = append(keep, e)
		}
	}
	p.Effects = keep
	for _, id := range relics {
		role, _, ok := database.HeroicRelicOf(id)
		if !ok {
			panic(fmt.Sprintf("no relic %d", id))
		}
		p.Effects = append(p.Effects, &ActiveEffect{SpellID: role.BuffSpell, Name: role.RelicName, Until: time.Now().Add(time.Hour)})
	}
}

// heroicRingCases are a role's relic buffs in either order, alone, with
// another role's, and put on and ended one at a time.
func heroicRingCases(role int) []heroicRingCase {
	fire, storm := database.HeroicMarkSets()[0].Roles, database.HeroicMarkSets()[1].Roles
	f, s := fire[role].RelicID, storm[role].RelicID
	otherF, otherS := fire[(role+1)%len(fire)].RelicID, storm[(role+1)%len(storm)].RelicID
	return []heroicRingCase{
		{"none", nil, -1},
		{"fire alone", []int{f}, 0},
		{"lightning put on beside it", []int{f, s}, 1},
		{"lightning taken off", []int{f}, 0},
		{"both, the other fingers", []int{s, f}, 1},
		{"fire taken off", []int{s}, 1},
		{"fire and another role's lightning", []int{f, otherS}, 0},
		{"another role's lightning and fire", []int{otherS, f}, 0},
		{"lightning and another role's fire", []int{s, otherF}, 1},
		{"another role's two", []int{otherF, otherS}, -1},
		{"none again", nil, -1},
	}
}

// Both bosses' relic buffs on do exactly what the lightning one does alone, for
// every role, and every roll of them is one ring's. The creature takes double
// from lightning, so the figures say which ring worked.
func TestHeroicRingsDoNotStack(t *testing.T) {
	defer func(before func(int) int) { procIntn = before }(procIntn)
	r := newProcRig(t)
	p, npc, w := r.friend, r.npc, r.w
	now := time.Now()
	w.heroicMarks = true
	w.heroicTaunts = map[int][]SpellEffect{1608: {{Kind: EffectHate, Amount: 594}}}
	npc.HP, npc.MaxHP = 1_000_000, 1_000_000
	npc.tmpl = &ClassTemplate{ClassTemplate: database.ClassTemplate{MeleePct: 100, TakenPct: 100, TakenResist: "LR:200"}}
	beside := &NPC{ServerID: 3010, Name: "a second one", Level: npc.Level, HP: 1_000_000, MaxHP: 1_000_000,
		X: npc.X, Y: npc.Y, Z: npc.Z, World: npc.World, tmpl: npc.tmpl}
	w.NPCs[beside.ServerID] = beside
	p.BaseCha = 300
	w.SetGear(p.ServerID, Gear{WeaponCond: 1}, false) // its stats worked out
	rolls := 0
	procIntn = func(int) int { rolls++; return 0 }
	attack := func() { w.playerProcsLocked(r.fsess, p, npc, now) }
	cast := func(kind EffectKind, others ...EntityID) func() {
		return func() {
			def := SpellDef{Harmful: true, Duration: time.Minute,
				Effects: []SpellEffect{{Kind: kind, Amount: -50, AmountMax: -50}}}
			w.landLocked(&castState{targets: []EntityID{npc.ServerID}, others: others, spell: CastSpell{SpellID: 9300,
				Name: "Test Bolt", Def: def, Area: SpellArea{Centre: AreaOnTarget, Radius: 20}}}, p, now)
			npc.Effects, beside.Effects = nil, nil
		}
	}
	lost := func() int { return 2_000_000 - npc.HP - beside.HP }
	hate := func() int { return int(npc.Threats[p.ServerID]) }
	heal := func(kind EffectKind) func() int {
		return func() int {
			return spellAmount(heroicHealEffects(&castState{}, p, []SpellEffect{{Kind: kind, Amount: 100, AmountMax: 100}})[0], p)
		}
	}
	taunt := int(pctOf(int64(playerTauntHate(594)), playerTauntHatePct(0)))
	for _, c := range []struct {
		name       string
		role, of   int // its place in the catalog, one of its classes
		do         func()
		get        func() int
		fire, both int
		rolls      int
	}{
		{"tank attack", 0, 0, attack, hate, taunt, taunt, 1},
		{"melee attack", 1, 1, attack, lost, 25, 50, 1},
		{"caster attack", 3, 10, attack, lost, 0, 0, 0},
		{"caster spell", 3, 10, cast(EffectHP), lost, 75, 150, 1},
		{"caster damage over time", 3, 10, cast(EffectHPTick), lost, 75, 150, 1},
		{"caster area spell", 3, 10, cast(EffectHP, beside.ServerID), lost, 75, 150, 1},
		{"healer heal", 2, 7, nil, heal(EffectHP), 15, 15, 0},
		{"healer heal over time", 2, 7, nil, heal(EffectHPTick), 15, 15, 0},
	} {
		plain := 0
		for _, rings := range heroicRingCases(c.role) {
			p.Class = c.of
			heroicBuffs(p, rings.worn...)
			npc.HP, beside.HP = npc.MaxHP, beside.MaxHP
			npc.Threats, rolls = map[EntityID]int64{p.ServerID: 100, r.p.ServerID: 5_000_000}, 0
			before := 0
			if c.do != nil {
				before = c.get()
				c.do()
			}
			got := c.get() - before
			if rings.name == "none" {
				plain = got
			}
			want, wantRolls := 0, 0
			if rings.works >= 0 {
				want, wantRolls = []int{c.fire, c.both}[rings.works], c.rolls
			}
			if got -= plain; got != want || rolls != wantRolls {
				t.Errorf("%s, %s: the rings did %d in %d rolls, want %d in %d", c.name, rings.name, got, rolls, want, wantRolls)
			}
		}
	}
}

// In a duel too, a hit and a spell proc one ring alone. The opponent resists
// fire and not lightning, so the figures say which.
func TestHeroicRingsDoNotStackInADuel(t *testing.T) {
	defer func(before func(int) int) { procIntn = before }(procIntn)
	figuresOf := func(role, class int, worn []int, cast bool) []int {
		d := newDuelists(t)
		duel := d.start(t)
		d.w.heroicMarks = true
		d.a.Class, d.b.FireR, d.b.LightningR = class, 300, 0
		heroicBuffs(d.a, worn...)
		rolls := 0
		procIntn = func(int) int { rolls++; return 0 }
		figures(d.sa)
		d.w.mu.Lock()
		defer d.w.mu.Unlock()
		if !cast {
			d.w.duelProcsLocked(duel, d.a, duelMark{t: d.b}, d.at(time.Second))
			return append(figures(d.sa), rolls)
		}
		d.w.landLocked(&castState{caster: d.a.ServerID, targets: []EntityID{d.b.ServerID}, spell: CastSpell{SpellID: 9300,
			Name: "Test Bolt", Scope: 1, duel: true, Def: SpellDef{Harmful: true,
				Effects: []SpellEffect{{Kind: EffectHP, Amount: -60, AmountMax: -60}}}}}, d.a, d.at(time.Second))
		out := figures(d.sa)
		if len(out) == 0 {
			t.Fatal("the spell did not land in the duel")
		}
		return append(out[1:], rolls) // past its own figure
	}
	for _, c := range []struct {
		name        string
		role, class int
		cast        bool
	}{{"hit", 1, 1, false}, {"spell", 3, 10, true}} {
		sets := database.HeroicMarkSets()
		var alone [2][]int
		for i := range alone {
			alone[i] = figuresOf(c.role, c.class, []int{sets[i].Roles[c.role].RelicID}, c.cast)
			if len(alone[i]) != 2 || alone[i][1] != 1 {
				t.Fatalf("%s: %s's ring alone: %v, want one figure of one roll", c.name, sets[i].Name, alone[i])
			}
		}
		if alone[1][0] >= alone[0][0] {
			t.Fatalf("%s: lightning %d is not more than resisted fire %d", c.name, -alone[1][0], -alone[0][0])
		}
		for _, rings := range heroicRingCases(c.role) {
			want := []int{0}
			if rings.works >= 0 {
				want = alone[rings.works]
			}
			if got := figuresOf(c.role, c.class, rings.worn, c.cast); !slices.Equal(got, want) {
				t.Errorf("%s, %s: figures and rolls %v, want %v", c.name, rings.name, got, want)
			}
		}
	}
}

// Godborn II needs the twins' unlock and Godborn, nothing of Nagafen's, and
// its stats and caps add to Godborn's.
func TestGodbornII(t *testing.T) {
	db, err := database.NewSQLite(t.TempDir() + "/godborn.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO cmcatalog (id,name,mastery,rank,cost,level,spent,effects) VALUES
		(211,'God Touched','God Touched',1,75,50,500,'FR:25,CR:25,LR:25,AR:25,PR:25,DR:25'),
		(141,'Godborn','Godborn',1,100,50,500,'STR:5,STA:5,AGI:5,DEX:5,WIS:5,INT:5,CHA:5,
			STRMax:25,STAMax:25,AGIMax:25,DEXMax:25,WISMax:25,INTMax:25,CHAMax:25')`); err != nil {
		t.Fatal(err)
	}
	if err := db.InstallHeroicMarks(); err != nil {
		t.Fatal(err)
	}
	r := newDungeons(t, 1)
	w, p, s := r.w, r.ps[0], r.ss[0]
	if _, err := w.LoadCMCatalog(db); err != nil {
		t.Fatal(err)
	}
	nagafen, twins := database.HeroicMarksFor(EncounterMythicNagafen), database.HeroicMarksFor(EncounterMythicSkyTwins)
	base, rankII, touchedII := twins.Mastery.Base, twins.Mastery.ID, nagafen.Mastery.ID
	none := CMKnows{}
	his := CMKnows{HeroicUnlocks: map[string]bool{nagafen.Boss: true}}
	theirs := CMKnows{HeroicUnlocks: map[string]bool{twins.Boss: true}}
	p.BaseStr, p.BaseCha = 400, 300
	p.Mastery.Points, p.Mastery.Spent = 175, 500
	p.RecalcStats(false)
	buy := func(id int, k CMKnows, refusal string) CMResult {
		t.Helper()
		res := w.BuyCM(s, id, k)
		if (refusal == "") != (res.Refusal == "") || !strings.Contains(res.Refusal, refusal) {
			t.Fatalf("buying %d: %q, want %q", id, res.Refusal, refusal)
		}
		return res
	}
	stats := func(bonus, limit int) {
		t.Helper()
		p.RecalcStats(false)
		if got := p.StatCaps(); got != [7]int{limit, limit, limit, limit, limit, limit, limit} || p.TrainerCap() != limit {
			t.Fatalf("caps %v (the trainer's %d), want %d", got, p.TrainerCap(), limit)
		}
		if str, cha := p.StatNow(StatStr), p.StatNow(StatCha); str != min(400+bonus, limit) || cha != 300+bonus {
			t.Fatalf("STR %d and CHA %d, want %d more", str, cha, bonus)
		}
		p.Gear.Str = 200
		p.RecalcStats(false)
		if got := p.StatNow(StatStr); got != limit {
			t.Fatalf("STR with items past the cap is %d, want %d", got, limit)
		}
		p.Gear.Str = 0
		p.RecalcStats(false)
	}
	stats(0, 400)
	buy(rankII, none, "not offered")
	buy(rankII, his, "not offered")
	buy(rankII, theirs, "You must have Godborn first.")
	if res := buy(base, none, ""); res.Paid != 100 {
		t.Fatalf("Godborn cost %d", res.Paid)
	}
	stats(5, 425)
	for _, k := range []CMKnows{none, his} {
		buy(rankII, k, "not offered")
		if _, shown := w.CMNodeOf(s, rankII, k); shown {
			t.Fatalf("Godborn II is shown with %v", k.HeroicUnlocks)
		}
	}
	buy(rankII, theirs, "You need 100 mastery points")
	p.Mastery.Points = 100
	if !slices.ContainsFunc(w.CMList(s, theirs), func(e CMEntry) bool {
		return e.ID == rankII && e.Name == "Godborn II" && e.Parent == base && e.Cost == 100 && e.Known
	}) {
		t.Fatalf("Godborn II is not there to buy: %+v", w.CMList(s, theirs))
	}
	res := buy(rankII, theirs, "")
	if _, touched := p.CMs[nagafen.Mastery.Base]; touched || res.Paid != 100 || res.Mastery.Points != 0 || res.Mastery.Spent != 700 {
		t.Fatalf("Godborn II: %+v, masteries %v", res, p.CMs)
	}
	stats(10, 450)
	buy(rankII, theirs, "You already have that mastery.")

	// the twins' unlock opens nothing of Nagafen's
	p.Mastery.Points = 150
	buy(nagafen.Mastery.Base, none, "")
	buy(touchedII, theirs, "not offered")
	if res := buy(touchedII, his, ""); res.Paid != 75 {
		t.Fatalf("God Touched II cost %d", res.Paid)
	}

	if res := w.RemoveCM(s, base); res.Refusal != "Remove Godborn II before Godborn." {
		t.Fatalf("removing Godborn under Godborn II: %q", res.Refusal)
	}
	if res := w.RemoveCM(s, rankII); res.Refusal != "" {
		t.Fatal(res.Refusal)
	}
	stats(5, 425)
}

func TestHeroicMarksBridgeLanding(t *testing.T) {
	dir := os.Getenv("EQOA_GROUND_DIR")
	if dir == "" {
		t.Skip("EQOA_GROUND_DIR must contain Lavastorm collision and environment")
	}
	g, err := ground.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	e, err := ground.OpenEnv(dir)
	if err != nil {
		t.Fatal(err)
	}
	w := NewWorld()
	w.SetGround(g)
	w.SetEnv(e)
	to := database.HeroicMarksFor(EncounterMythicNagafen).Teleport
	x, y, z := w.gateLandingLocked(database.SpellGate{World: uint8(to.World), X: to.X, Y: to.Y, Z: to.Z})
	if x != to.X || math.Abs(float64(y-to.Y)) > 0.01 || z != to.Z {
		t.Fatalf("bridge port moved to (%f,%f,%f), want (%f,%f,%f)", x, y, z, to.X, to.Y, to.Z)
	}
	for _, dx := range []float32{-6, 0, 6} {
		for _, dz := range []float32{-4, 0, 4} {
			floor, _, _, ok := g.Stand(uint8(to.World), x+dx, y, z+dz)
			flags, env := e.Flags(uint8(to.World), x+dx, y+0.5, z+dz)
			if !ok || math.Abs(float64(floor-y)) > 0.01 || !env || flags&(ground.EnvLava|ground.EnvWater) != 0 {
				t.Fatalf("unsafe bridge at (%g,%g): floor %g, valid %t, environment %t, flags %d", x+dx, z+dz, floor, ok, env, flags)
			}
		}
	}
}

// A healer's relic adds its bonus once a target to what a spell heals now and
// once to each of its ticks, however many parts either has, on the area's
// others as on its target. A HoT stat is a tick in a spell that also heals,
// not in a regeneration buff.
func TestHeroicMarksHealBonusOnce(t *testing.T) {
	relic := database.HeroicMarksFor(EncounterMythicNagafen).RoleFor(7).RelicID
	part := func(kind string, n int, scope string) string {
		if kind == "hot" {
			return fmt.Sprintf(`{"kind":"stat","stat":"hot","amount":%d,"scope":%q}`, n, scope)
		}
		return fmt.Sprintf(`{"kind":%q,"amount":%d,"scope":%q}`, kind, n, scope)
	}
	// gains is what each of two friends has: hit points now, a tick, the HoT stat
	type gains [2][3]int
	var bonus int
	land := func(ring bool, def SpellDef) (out gains) {
		c := newCaster(t)
		c.p.Class, c.p.Level, c.p.Cha = 7, 60, 400
		if ring {
			heroicBuffs(c.p, relic)
			bonus = heroicHealBonus(c.p)
		}
		var to [2]*Player
		for i := range to {
			to[i] = &Player{ServerID: EntityID(1101 + i), Name: "Friend", Level: 60, HP: 100, MaxHP: 50_000, X: 101, Y: 10, Z: 100}
			c.w.Players[to[i].ServerID] = to[i]
		}
		cs := &castState{caster: c.p.ServerID, targets: []EntityID{to[0].ServerID}, spell: CastSpell{SpellID: 9400,
			Name: "Test Heal", Scope: 1, Def: def, Area: ReadSpellArea("Test Heal", "", def)}}
		if cs.spell.Area.Radius > 0 {
			cs.others = []EntityID{to[1].ServerID}
		}
		c.w.mu.Lock()
		defer c.w.mu.Unlock()
		c.w.landLocked(cs, c.p, c.t0)
		for i, p := range to {
			out[i][0] = p.HP - 100
			for _, ae := range p.Effects {
				out[i][1] += ae.HPTick
				out[i][2] += ae.Mods.HoT
			}
		}
		return out
	}
	for _, c := range []struct {
		name, scope string
		parts       []string
		want        gains // in bonuses; a new heal over time's first tick lands once, at once (hot.go)
	}{
		{"a heal", "target", []string{part("hp", 100, "")}, gains{{1, 0, 0}}},
		{"a heal and its ticks", "target", []string{part("hp", 100, ""), part("hp_tick", 100, "")}, gains{{2, 1, 0}}},
		{"two heals on the target, one on the others", "target_aoe",
			[]string{part("hp", 800, "target"), part("hp", 50, "")}, gains{{1, 0, 0}, {1, 0, 0}}},
		{"two ticks on the target, one on the others", "target_aoe",
			[]string{part("hp_tick", 700, "target"), part("hp_tick", 300, "")}, gains{{1, 1, 0}, {1, 1, 0}}},
		{"ticks on the target, a HoT stat on everyone", "target_aoe",
			[]string{part("hp_tick", 500, "target"), part("hot", 200, "")}, gains{{1, 1, 0}, {0, 0, 1}}},
		{"a heal on the target, a HoT stat on everyone", "target_aoe",
			[]string{part("hp", 600, "target"), part("hot", 300, "")}, gains{{1, 0, 1}, {0, 0, 1}}},
		{"a HoT stat before its heal", "target", []string{part("hot", 300, ""), part("hp", 300, "")}, gains{{1, 0, 1}}},
		{"a regeneration buff", "target", []string{part("hot", 50, "")}, gains{}},
		{"a regeneration buff's area", "target_aoe", []string{part("hot", 50, "")}, gains{}},
	} {
		def := SpellDefFrom("Test Heal", "", "", fmt.Sprintf(`{"v":1,"scope":%q,"target_type":"Friendly","harmful":false,
			"duration_s":24,"radius":20,"effects":[%s]}`, c.scope, strings.Join(c.parts, ",")))
		plain, ringed := land(false, def), land(true, def)
		if bonus <= 0 || plain == (gains{}) {
			t.Fatalf("%s: nothing to measure: bonus %d, %v", c.name, bonus, plain)
		}
		for i := range c.want {
			for j, n := range c.want[i] {
				if got := ringed[i][j] - plain[i][j]; got != n*bonus {
					t.Errorf("%s: friend %d, gain %d: %d more with the ring, want %d (%v, %v)",
						c.name, i, j, got, n*bonus, plain, ringed)
				}
			}
		}
	}
}

// The other heals with the bonus take it once each, and an item's none.
func TestHeroicMarksHealBonusElsewhere(t *testing.T) {
	relic := database.HeroicMarksFor(EncounterMythicNagafen).RoleFor(7).RelicID
	two := []SpellEffect{{Kind: EffectHP, Amount: 100, AmountMax: 100}, {Kind: EffectHP, Amount: 50, AmountMax: 50}}
	own := slices.Clone(two)
	for i := range own {
		own[i].Self = true
	}
	cast := func(c *caster, def SpellDef, item bool) *castState {
		return &castState{caster: c.p.ServerID, targets: []EntityID{c.p.ServerID},
			spell: CastSpell{SpellID: 9401, Name: "Test Heal", Def: def, ItemCast: item}}
	}
	for _, tc := range []struct {
		name string
		want int // in bonuses
		do   func(c *caster) int
	}{
		{"its caster's own share", 1, func(c *caster) int {
			c.w.landLocked(cast(c, SpellDef{Effects: own}, false), c.p, c.t0)
			return c.p.HP
		}},
		{"a pet", 1, func(c *caster) int {
			c.npc.Owner, c.npc.HP, c.npc.MaxHP = c.p.ServerID, 100, 50_000
			c.w.landOnPetLocked(cast(c, SpellDef{Effects: two}, false), c.p, c.sess, c.npc, c.t0)
			return c.npc.HP
		}},
		{"a proc's heal of its bearer", 1, func(c *caster) int {
			c.p.Effects = append(c.p.Effects, &ActiveEffect{SpellID: 9402, Name: "Test Proc", Until: c.at(time.Minute),
				ProcSpells: []ProcSpell{{Chance: 100, Effects: own[:1]}}})
			c.w.procSpellsLocked(c.p, c.sess, c.p.Effects, c.npc, false, c.t0)
			return c.p.HP
		}},
		{"an item's cast", 0, func(c *caster) int {
			c.w.landLocked(cast(c, SpellDef{Effects: two}, true), c.p, c.t0)
			return c.p.HP
		}},
	} {
		got := map[bool]int{}
		var bonus int
		for _, ring := range []bool{false, true} {
			c := newCaster(t)
			c.p.Class, c.p.Level, c.p.Cha, c.p.HP, c.p.MaxHP = 7, 60, 400, 100, 50_000
			if ring {
				heroicBuffs(c.p, relic)
				bonus = heroicHealBonus(c.p)
			}
			c.w.mu.Lock()
			got[ring] = tc.do(c)
			c.w.mu.Unlock()
		}
		if bonus <= 0 || got[false] <= 100 || got[true]-got[false] != tc.want*bonus {
			t.Errorf("%s: %d hit points, %d with the ring, want %d more", tc.name, got[false], got[true], tc.want*bonus)
		}
	}
	for _, ring := range []bool{false, true} {
		c := newCaster(t)
		c.p.Class, c.p.Level, c.p.Cha, c.p.HP, c.p.MaxHP = 7, 60, 400, 100, 50_000
		if ring {
			heroicBuffs(c.p, relic)
		}
		pe := NewPotionEffect(9403, "Test Potion", "Self, Increase Hitpoints by 200, Increase HP per tic by 150, 54sec", "", 0, "", 0, 0)
		if why, err := c.w.UsePotion(c.sess, pe, 0, c.t0); why != "" || err != nil {
			t.Fatalf("the potion was not drunk: %q %v", why, err)
		}
		drunk := slices.DeleteFunc(slices.Clone(c.p.Effects), func(e *ActiveEffect) bool { return heroicRelicBuff(e.SpellID) })
		if len(drunk) != 1 || drunk[0].HPTick != 150 || c.p.HP != 100+200+150 {
			t.Errorf("a potion, ring %t: %d hit points, effects %+v", ring, c.p.HP, c.p.Effects)
		}
	}
}
