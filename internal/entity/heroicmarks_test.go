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
		p.Gear.HeroicRelics = []int{set.RoleFor(class).RelicID}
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
	if got := figures(r.fsess); len(got) != 3 || got[1] != -140 || got[2] != -25 {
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
			c.p.Gear.HeroicRelics = []int{relic}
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
		want        gains // in bonuses; a new heal over time's first tick lands twice (workbook.go)
	}{
		{"a heal", "target", []string{part("hp", 100, "")}, gains{{1, 0, 0}}},
		{"a heal and its ticks", "target", []string{part("hp", 100, ""), part("hp_tick", 100, "")}, gains{{3, 1, 0}}},
		{"two heals on the target, one on the others", "target_aoe",
			[]string{part("hp", 800, "target"), part("hp", 50, "")}, gains{{1, 0, 0}, {1, 0, 0}}},
		{"two ticks on the target, one on the others", "target_aoe",
			[]string{part("hp_tick", 700, "target"), part("hp_tick", 300, "")}, gains{{2, 1, 0}, {2, 1, 0}}},
		{"ticks on the target, a HoT stat on everyone", "target_aoe",
			[]string{part("hp_tick", 500, "target"), part("hot", 200, "")}, gains{{2, 1, 0}, {0, 0, 1}}},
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
			c.p.Effects = []*ActiveEffect{{SpellID: 9402, Name: "Test Proc", Until: c.at(time.Minute),
				ProcSpells: []ProcSpell{{Chance: 100, Effects: own[:1]}}}}
			c.w.procSpellsLocked(c.p, c.sess, c.npc, false, c.t0)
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
				c.p.Gear.HeroicRelics = []int{relic}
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
			c.p.Gear.HeroicRelics = []int{relic}
		}
		pe := NewPotionEffect(9403, "Test Potion", "Self, Increase Hitpoints by 200, Increase HP per tic by 150, 54sec", "", 0, "", 0, 0)
		if why, err := c.w.UsePotion(c.sess, pe, 0, c.t0); why != "" || err != nil {
			t.Fatalf("the potion was not drunk: %q %v", why, err)
		}
		if len(c.p.Effects) != 1 || c.p.Effects[0].HPTick != 150 || c.p.HP != 100+200+150 {
			t.Errorf("a potion, ring %t: %d hit points, effects %+v", ring, c.p.HP, c.p.Effects)
		}
	}
}
