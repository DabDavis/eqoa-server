package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// tauntadd.go's rules: the setting above 0, each beside the rule at 0. Every figure, player,
// creature and spell here is made up.

// testTaunt is a taunt of hate alone, 200 at any STR (playerTauntHate: 290).
func testTaunt() CastSpell {
	s := spellOf(9501, 1, "Test Taunt", "Target, Increase Hate by 200")
	s.CastTime, s.Recast = 0, 5*time.Second
	return s
}

// testTauntHate is testTaunt's hate after tauntEffectPct.
const testTauntHate = 290

// setTauntAdd sets the rig's world's setting, failing the test on a refusal.
func setTauntAdd(t *testing.T, w *World, pct int) {
	t.Helper()
	if err := w.SetPlayerTauntAddPct(pct); err != nil {
		t.Fatal(err)
	}
}

// addRig is the area rig's caster (1001, made level 60 so that the floor of the rule at 0 would
// count) beside a creature another player (1002) has 5,000 hate on.
func addRig(t *testing.T, class, add int) (*areaRig, *NPC, EntityID) {
	t.Helper()
	r := newAreaRig(t)
	r.p.Class, r.p.Level = class, 60
	npc := r.creature(2001, "Test Brute", 1010, 1000)
	npc.HP, npc.MaxHP = 1_000_000, 1_000_000
	const other EntityID = 1002
	r.player(other, "Other", 1005, 1005)
	r.w.mu.Lock()
	r.w.updateAggro(npc, other, 5000)
	r.w.mu.Unlock()
	setTauntAdd(t, r.w, add)
	return r, npc, other
}

// The setting is 0 unset; 0 and 100 to 300 are taken, anything else refused with the value kept.
func TestTauntAddSettingRange(t *testing.T) {
	w := NewWorld()
	if got := w.PlayerTauntAddPct(); got != 0 {
		t.Fatalf("a new world's setting is %d, want 0", got)
	}
	for _, ok := range []int{0, 100, 101, 199, 300} {
		if err := w.SetPlayerTauntAddPct(ok); err != nil || w.PlayerTauntAddPct() != ok {
			t.Errorf("%d refused (%v) or not kept (%d)", ok, err, w.PlayerTauntAddPct())
		}
	}
	setTauntAdd(t, w, 150)
	for _, bad := range []int{-1, 1, 50, 99, 301, 1000} {
		if err := w.SetPlayerTauntAddPct(bad); err == nil || w.PlayerTauntAddPct() != 150 {
			t.Errorf("%d taken (%v), the value now %d", bad, err, w.PlayerTauntAddPct())
		}
		if CheckPlayerTauntAddPct(bad) == nil {
			t.Errorf("CheckPlayerTauntAddPct(%d) took it", bad)
		}
	}
}

// Above 0 a player's taunt adds its hate at the setting's percent, then the tank's share, rounded at
// each: no raise to the top, no floor, no hold, no lead needed; the creature stays on the one with
// more. At 100 it is the taunt's own hate without the raise and floor. The control at 0: the taunter
// on top, holding it.
func TestTauntAddAddsItsHateAlone(t *testing.T) {
	cases := map[int]map[int]int64{ // setting -> class -> the taunt's hate (the landing's 1 apart)
		100: {13: 290, 0: 305}, // 290; 290 x 1.05 = 304.5
		137: {13: 397, 0: 417}, // 397.3; 397 x 1.05 = 416.85
		251: {13: 728, 0: 764}, // 727.9; 728 x 1.05 = 764.4
	}
	for add, byClass := range cases {
		for class, hate := range byClass {
			r, npc, other := addRig(t, class, add)
			me := r.p.ServerID
			r.cast(t, testTaunt(), npc.ServerID)
			if got := npc.Threats[me]; got != hate+1 {
				t.Errorf("setting %d, class %d: the taunter's hate %d, want %d and the landing's 1", add, class, got, hate)
			}
			if npc.CurrentEnemy != other || npc.taunt != (tauntHold{}) {
				t.Errorf("setting %d, class %d: enemy %d (want %d, who has more), hold %+v (want none)", add, class,
					npc.CurrentEnemy, other, npc.taunt)
			}
			if add == 100 {
				if today := pctOf(int64(playerTauntHate(200)), playerTauntHatePct(class)); hate != today {
					t.Errorf("at 100, class %d: %d, want the taunt's own %d", class, hate, today)
				}
			}
		}
	}
	r, npc, _ := addRig(t, 13, 0)
	r.cast(t, testTaunt(), npc.ServerID)
	if me := r.p.ServerID; npc.CurrentEnemy != me || npc.taunt.by != me || npc.Threats[me] <= 5000 {
		t.Errorf("the control at 0: enemy %d, hold %+v, hate %d: want the taunter on top, holding", npc.CurrentEnemy, npc.taunt,
			npc.Threats[me])
	}
}

// The two roundings, in order: the setting's on the taunt's hate, then the tank's share on that.
func TestTauntAddRoundsTwice(t *testing.T) {
	for _, c := range []struct {
		hate, add, pct int
		want           int64
	}{
		{10, 105, 105, 12}, // 10.5 -> 11, 11.55 -> 12 (once: 11.025 -> 11)
		{10, 150, 105, 16}, // 15, 15.75 -> 16
		{33, 101, 100, 33}, // 33.33 -> 33
		{7, 107, 105, 7},   // 7.49 -> 7, 7.35 -> 7
	} {
		r, npc, _ := addRig(t, 0, c.add)
		r.w.mu.Lock()
		r.w.tauntHateLocked(npc, r.p.ServerID, c.hate, c.pct, r.p.Level)
		r.w.mu.Unlock()
		if got := npc.Threats[r.p.ServerID]; got != c.want {
			t.Errorf("hate %d at %d then %d: %d, want %d", c.hate, c.add, c.pct, got, c.want)
		}
	}
}

// A shout adds the same to each creature it reaches as a taunt at one, and turns none from the one
// with more.
func TestTauntAddShoutAddsToEach(t *testing.T) {
	const add = 137
	single := func() int64 {
		r, npc, _ := addRig(t, 13, add)
		r.cast(t, tauntingShout(), npc.ServerID)
		return npc.Threats[r.p.ServerID]
	}()
	r, first, other := addRig(t, 13, add)
	npcs := []*NPC{first}
	for i, x := range []float32{1006, 1004} {
		n := r.creature(EntityID(2002+i), "Test Brute", x, 1002)
		n.HP, n.MaxHP = 1_000_000, 1_000_000
		r.w.mu.Lock()
		r.w.updateAggro(n, other, 5000+i)
		r.w.mu.Unlock()
		npcs = append(npcs, n)
	}
	r.cast(t, tauntingShout(), first.ServerID)
	for i, n := range npcs {
		if got := n.Threats[r.p.ServerID]; got != single || n.CurrentEnemy != other {
			t.Errorf("creature %d: the shouter's hate %d (want %d, a taunt's at one), enemy %d (want %d)", i, got, single,
				n.CurrentEnemy, other)
		}
	}
	if single <= 1 {
		t.Fatalf("the shout at one creature added %d", single)
	}
}

// Above 0 the creature fights the highest hate: one point more takes it; a tie keeps its enemy while
// it stands, else goes to the lowest id; a preferred foe comes first whatever the hate.
func TestTauntAddHighestHateAndTies(t *testing.T) {
	r, npc, other := addRig(t, 13, 100)
	me := r.p.ServerID
	r.w.mu.Lock()
	r.w.addThreatLocked(npc, other, testTauntHate-5000+1) // the other at the taunt's hate and its landing's 1
	r.w.mu.Unlock()
	r.cast(t, testTaunt(), npc.ServerID)
	if npc.Threats[me] != npc.Threats[other] || npc.CurrentEnemy != other {
		t.Fatalf("a tie (%d against %d): enemy %d, want the one it fought, %d", npc.Threats[me], npc.Threats[other],
			npc.CurrentEnemy, other)
	}
	r.w.mu.Lock()
	r.w.updateAggro(npc, me, 1)
	r.w.mu.Unlock()
	if npc.CurrentEnemy != me {
		t.Errorf("one point more: enemy %d, want the taunter %d", npc.CurrentEnemy, me)
	}

	// three at 500: its enemy (1003) dead, the lowest id of the rest standing
	r, npc, _ = addRig(t, 13, 137)
	r.player(1003, "Third", 1004, 1004)
	npc.Threats = nil
	r.w.mu.Lock()
	r.w.updateAggro(npc, 1003, 500)
	r.w.updateAggro(npc, 1002, 500)
	r.w.mu.Unlock()
	if npc.CurrentEnemy != 1003 {
		t.Fatalf("a tie with its enemy standing: %d, want 1003", npc.CurrentEnemy)
	}
	r.w.Players[1003].HP = 0
	r.w.mu.Lock()
	r.w.updateAggro(npc, me, 500)
	r.w.mu.Unlock()
	if npc.CurrentEnemy != me {
		t.Errorf("a tie, its enemy dead: %d, want the lowest id %d", npc.CurrentEnemy, me)
	}

	// a preferred foe first
	r, npc, other = addRig(t, 13, 251)
	npc.tmpl = &ClassTemplate{prefer: []string{"other"}}
	r.cast(t, testTaunt(), npc.ServerID)
	r.w.mu.Lock()
	r.w.updateAggro(npc, me, 50_000)
	r.w.mu.Unlock()
	if npc.CurrentEnemy != other {
		t.Errorf("a preferred foe below the taunter: enemy %d, want the preferred %d", npc.CurrentEnemy, other)
	}
}

// A resisted taunt gives 1 above 0 as at 0; a negative hate takes away as at 0.
func TestTauntAddResistedAndNegative(t *testing.T) {
	defer func(f func(int) int) { procIntn = f }(procIntn)
	for _, add := range []int{0, 137} {
		r, npc, other := addRig(t, 13, add)
		npc.Level = 65
		procIntn = dice(0)
		s := testTaunt()
		s.Def = SpellDef{Harmful: true, Target: TargetSingle, Workbook: true,
			Effects: []SpellEffect{{Kind: EffectHate, Amount: 200, AmountMax: 200, Resist: StatAR, ID: "0001"}}}
		r.cast(t, s, npc.ServerID)
		if got := npc.Threats[r.p.ServerID]; got != 1 || npc.CurrentEnemy != other {
			t.Errorf("setting %d, resisted: hate %d (want 1), enemy %d (want %d)", add, got, npc.CurrentEnemy, other)
		}
		r.w.mu.Lock()
		r.w.updateAggro(npc, r.p.ServerID, 300)
		r.w.tauntHateLocked(npc, r.p.ServerID, -50, 105, r.p.Level)
		r.w.mu.Unlock()
		if got := npc.Threats[r.p.ServerID]; got != 251 {
			t.Errorf("setting %d, a negative hate of 50 on 301: %d, want 251", add, got)
		}
	}
}

// What is not a taunt is the same at every setting: a hit with hate, a heal's hate, a hate cutter, an
// offensive proc's taunt and a heroic relic's taunt proc.
func TestTauntAddLeavesOtherHateAlone(t *testing.T) {
	defer func(f func(int) int) { procIntn = f }(procIntn)
	results := map[int][5]int64{}
	for _, add := range []int{0, 100, 137, 251} {
		var got [5]int64
		// a hit with hate (no taunt: its damage outweighs its hate)
		r, npc, _ := addRig(t, 0, add)
		noResist(t)
		blow := spellOf(9502, 1, "Test Blow", "Target, Increase Hate by 100, Decrease Hitpoints by 300")
		blow.CastTime = 0
		r.cast(t, blow, npc.ServerID)
		got[0] = npc.Threats[r.p.ServerID]
		// a heal's hate on a creature fighting the one healed
		r, npc, other := addRig(t, 13, add)
		r.w.mu.Lock()
		r.w.healHateLocked(r.p.ServerID, r.w.Players[other].ServerID, 400)
		r.w.mu.Unlock()
		got[1] = npc.Threats[r.p.ServerID]
		// a hate cutter
		r, npc, _ = addRig(t, 6, add)
		r.w.mu.Lock()
		r.w.updateAggro(npc, r.p.ServerID, 3000)
		r.w.mu.Unlock()
		cut := spellOf(9503, 1, "Test Cut", "Target, Decrease Hate by 445")
		cut.CastTime = 0
		r.cast(t, cut, npc.ServerID)
		got[2] = npc.Threats[r.p.ServerID]
		// an offensive proc's taunt (added as a hit's hate)
		r, npc, _ = addRig(t, 0, add)
		proc := testTaunt()
		proc.figures = figuresProc
		r.w.mu.Lock()
		r.w.landOnNPCLocked(&castState{spell: proc, caster: r.p.ServerID}, r.p, r.sess, npc, r.t0)
		r.w.mu.Unlock()
		got[3] = npc.Threats[r.p.ServerID]
		// a heroic relic's taunt proc
		pr := newProcRig(t)
		setTauntAdd(t, pr.w, add)
		set := database.HeroicMarksFor(EncounterMythicNagafen)
		pr.friend.Class = 0
		heroicBuffs(pr.friend, set.RoleFor(0).RelicID)
		pr.w.heroicTaunts = map[int][]SpellEffect{1608: {{Kind: EffectHate, Amount: 321, Scale: StatStr, ScalePct: 7}}}
		pr.npc.Threats = map[EntityID]int64{pr.friend.ServerID: 100, pr.p.ServerID: 5_000}
		procIntn = func(int) int { return 0 }
		pr.w.mu.Lock()
		pr.w.heroicAttackProcsLocked(pr.fsess, pr.friend, pr.npc, time.Now())
		pr.w.mu.Unlock()
		got[4] = pr.npc.Threats[pr.friend.ServerID]
		results[add] = got
	}
	for add, got := range results {
		if got != results[0] {
			t.Errorf("setting %d: %v, want the same as at 0: %v (hit, heal, cutter, proc, relic)", add, got, results[0])
		}
	}
	if r := results[0]; r[0] <= 1 || r[1] <= 0 || r[2] >= 3000 || r[3] <= 1 || r[4] <= 100 {
		t.Errorf("the control at 0 did nothing: %v", r)
	}
}

// Changing the setting mid-fight keeps every hate and works at once; an old taunt's hold and lead do
// not count after it, nor come back when it is set to 0 again.
func TestTauntAddChangeMidFight(t *testing.T) {
	r, npc, other := addRig(t, 0, 0)
	me := r.p.ServerID
	r.cast(t, testTaunt(), npc.ServerID) // at 0: on top, held
	if npc.CurrentEnemy != me || npc.taunt.by != me {
		t.Fatalf("at 0 the taunt did not take and hold: %d %+v", npc.CurrentEnemy, npc.taunt)
	}
	before := map[EntityID]int64{me: npc.Threats[me], other: npc.Threats[other]}
	setTauntAdd(t, r.w, 137)
	if npc.Threats[me] != before[me] || npc.Threats[other] != before[other] {
		t.Fatalf("the change took hate: %v, before %v", npc.Threats, before)
	}
	r.w.mu.Lock()
	r.w.updateAggro(npc, other, int(npc.Threats[me]-npc.Threats[other])+1) // one over the held taunter
	r.w.mu.Unlock()
	if npc.CurrentEnemy != other {
		t.Errorf("above 0, one over an old hold: enemy %d, want %d", npc.CurrentEnemy, other)
	}
	r.p.artReady = time.Time{}
	r.cast(t, testTaunt(), npc.ServerID)
	if got, want := npc.Threats[me], before[me]+417+1; got != want { // a warrior's: 397, then 105%
		t.Errorf("the next taunt at 137: %d, want %d", got, want)
	}

	// back to 0 within the old hold's time: it does not come back
	r, npc, other = addRig(t, 0, 0)
	r.cast(t, testTaunt(), npc.ServerID)
	setTauntAdd(t, r.w, 137)
	setTauntAdd(t, r.w, 0)
	r.w.mu.Lock()
	r.w.updateAggro(npc, other, int(npc.Threats[me]-npc.Threats[other])*2) // past the old 10% lead as well
	r.w.mu.Unlock()
	if npc.CurrentEnemy != other || npc.taunt != (tauntHold{}) {
		t.Errorf("back at 0: enemy %d (want %d), hold %+v (want none)", npc.CurrentEnemy, other, npc.taunt)
	}
}

// petTauntSteps are the pets' figures by level (tauntadd.go): its own, and a second taunt's.
var petTauntSteps = []struct{ level, own, second int }{
	{1, 154, 154}, {23, 154, 154}, {24, 525, 154}, {33, 525, 154}, {34, 642, 525}, {43, 642, 525},
	{44, 790, 642}, {54, 790, 642}, {55, 1002, 790}, {60, 1002, 790},
}

// twoTaunts are a pet's two taunts of hate alone, every 12 s and every 30 s.
func twoTaunts() []templateAbility {
	one := database.TemplateAbility{Kind: database.AbilityTaunt, Hits: [][3]float64{{1, 0, 0}}}
	return []templateAbility{{TemplateAbility: one, every: 12 * time.Second}, {TemplateAbility: one, every: 30 * time.Second}}
}

// A pet's taunt above 0 adds its level's figure (its second taunt the step below) as a player's
// taunt's hate at the setting, no tank's share, then its cut as before (an earth pet's
// 95%; an enchanter's has none); no raise, margin or turn: a pet still behind does not take the creature.
func TestTauntAddPetsAddTheirStep(t *testing.T) {
	for _, add := range []int{100, 137, 251} {
		for _, s := range petTauntSteps {
			for _, kind := range []string{"other", "earth", "enchanter"} {
				for i, amount := range []int{s.own, s.second} {
					r := newTagRig(t)
					setTauntAdd(t, r.w, add)
					r.npc.HP, r.npc.MaxHP = 1_000_000, 1_000_000
					r.npc.Threats = map[EntityID]int64{7777: 1_000_000}
					r.npc.CurrentEnemy = 7777
					r.pet.Level = s.level
					r.ps.earth, r.ps.enchanter = kind == "earth", kind == "enchanter"
					r.ps.tmpl = &petTemplate{tmpl: &ClassTemplate{abilities: twoTaunts()}}
					r.w.mu.Lock()
					cast := r.w.petCastLocked(r.ps, i, r.npc, r.t0)
					r.w.mu.Unlock()
					want := petTauntHateKept(pctOf(int64(playerTauntHate(amount)), add), petTauntHatePermille(r.ps))
					if got := r.npc.Threats[r.pet.ServerID]; !cast || got != want || r.npc.CurrentEnemy != 7777 {
						t.Errorf("setting %d, level %d, %s pet, taunt %d: cast %v, hate %d (want %d), enemy %d (want 7777)",
							add, s.level, kind, i+1, cast, got, want, r.npc.CurrentEnemy)
					}
				}
			}
		}
	}
}

// The second taunt's step: the one listed second, never below the first step; Taunt's step stays.
func TestTauntAddPetSecondTauntStep(t *testing.T) {
	for _, s := range petTauntSteps {
		if got := petTauntAddAmount(s.level, false); got != s.own {
			t.Errorf("level %d: %d, want %d", s.level, got, s.own)
		}
		if got := petTauntAddAmount(s.level, true); got != s.second {
			t.Errorf("level %d, a second taunt: %d, want %d", s.level, got, s.second)
		}
	}
	ps := &petState{tmpl: &petTemplate{tmpl: &ClassTemplate{abilities: twoTaunts()}}}
	ab := ps.petAbilities()
	if ps.secondTaunt(&ab[0]) || !ps.secondTaunt(&ab[1]) || ab[0].every != 12*time.Second || ab[1].every != 30*time.Second {
		t.Errorf("the 12 s taunt is the first (its own step), the 30 s one the second")
	}
	nuke := templateAbility{TemplateAbility: database.TemplateAbility{Kind: database.AbilityNuke}}
	ps.tmpl.tmpl.abilities = append([]templateAbility{nuke}, twoTaunts()[0])
	ab = ps.petAbilities()
	if ps.secondTaunt(&ab[1]) {
		t.Error("a pet's only taunt after a nuke counted as its second")
	}
}

// One more hate than the creature's enemy takes it for a pet as for anyone: behind, its taunt leaves
// the creature; a point over, it fights the pet.
func TestTauntAddPetTakesByOneMore(t *testing.T) {
	r := newTagRig(t)
	setTauntAdd(t, r.w, 100)
	r.npc.HP, r.npc.MaxHP = 1_000_000, 1_000_000
	r.pet.Level = 30
	hate := int64(playerTauntHate(525))
	other := r.friend.ServerID // a player standing beside it
	r.npc.Threats = map[EntityID]int64{other: hate}
	r.npc.CurrentEnemy = other
	r.ps.tmpl = &petTemplate{tmpl: &ClassTemplate{abilities: twoTaunts()}}
	r.w.mu.Lock()
	r.w.petCastLocked(r.ps, 0, r.npc, r.t0)
	r.w.mu.Unlock()
	if r.npc.Threats[r.pet.ServerID] != hate || r.npc.CurrentEnemy != other {
		t.Fatalf("a tie: pet %d against %d, enemy %d, want %d kept", r.npc.Threats[r.pet.ServerID], hate, r.npc.CurrentEnemy, other)
	}
	r.w.mu.Lock()
	r.w.addThreatLocked(r.npc, r.pet.ServerID, 1)
	r.w.mu.Unlock()
	if r.npc.CurrentEnemy != r.pet.ServerID {
		t.Errorf("a point over: enemy %d, want the pet", r.npc.CurrentEnemy)
	}
}

// What is not the taunt's hate is the same at every setting: the round taunt's hit, a dummy's own
// hate, a challenge, and a grouped tank spared.
func TestTauntAddPetHitsDummiesChallengesAndTanks(t *testing.T) {
	old := meleeIntn
	meleeIntn = func(n int) int { return n / 2 }
	t.Cleanup(func() { meleeIntn = old })
	type out struct {
		hit                int
		dummyThreats       int
		challenge, spared  int64
		challengeEnemy     EntityID
		spareCast, tankSet bool
	}
	got := map[int]out{}
	for _, add := range []int{0, 100, 137, 251} {
		var o out
		r := newTagRig(t)
		setTauntAdd(t, r.w, add)
		r.npc.HP, r.npc.MaxHP = 1_000_000, 1_000_000
		r.w.mu.Lock()
		r.w.petTauntLocked(r.ps, r.npc, r.t0) // the round taunt: a hit
		r.w.mu.Unlock()
		o.hit = r.npc.MaxHP - r.npc.HP

		r = newTagRig(t)
		setTauntAdd(t, r.w, add)
		r.npc.Dummy = RegularDummy
		r.ps.tmpl = &petTemplate{tmpl: &ClassTemplate{abilities: twoTaunts()}}
		r.w.mu.Lock()
		r.w.petCastLocked(r.ps, 0, r.npc, r.t0)
		r.w.mu.Unlock()
		o.dummyThreats = len(r.npc.Threats)

		r = newTagRig(t)
		setTauntAdd(t, r.w, add)
		r.npc.challenge = &npcChallenge{}
		r.npc.Threats = map[EntityID]int64{7777: 10}
		r.npc.CurrentEnemy = 7777
		r.ps.tmpl = &petTemplate{tmpl: &ClassTemplate{abilities: twoTaunts()}}
		r.w.mu.Lock()
		r.w.petCastLocked(r.ps, 0, r.npc, r.t0)
		r.w.mu.Unlock()
		o.challenge, o.challengeEnemy = r.npc.Threats[r.pet.ServerID], r.npc.CurrentEnemy

		r = newTagRig(t)
		setTauntAdd(t, r.w, add)
		r.p.GroupID = 77
		r.friend.GroupID = 77
		r.npc.Threats = map[EntityID]int64{r.friend.ServerID: 10}
		r.npc.CurrentEnemy = r.friend.ServerID
		r.ps.tmpl = &petTemplate{tmpl: &ClassTemplate{abilities: twoTaunts()}}
		r.w.mu.Lock()
		o.spareCast = r.w.petCastLocked(r.ps, 0, r.npc, r.t0)
		r.w.mu.Unlock()
		o.spared, o.tankSet = r.npc.Threats[r.pet.ServerID], r.npc.CurrentEnemy == r.friend.ServerID
		got[add] = o
	}
	for add, o := range got {
		if o != got[0] {
			t.Errorf("setting %d: %+v, want as at 0: %+v", add, o, got[0])
		}
	}
	if o := got[0]; o.hit <= 0 || o.spareCast || !o.tankSet {
		t.Errorf("the control at 0: %+v", o)
	}
}

// When and whether a pet taunts is the same above 0: an earth pet taunts at the same moments, and a
// pet with no taunt (a water elemental) never does.
func TestTauntAddPetPaceAndNoTaunt(t *testing.T) {
	old := meleeIntn
	meleeIntn = func(n int) int { return n / 2 }
	t.Cleanup(func() { meleeIntn = old })
	taunts := func(spell CastSpell, add int) []int {
		r, _ := newPetTemplateRig(t)
		setTauntAdd(t, r.w, add)
		f := petTemplateFight(t, r, spell, classMagician, 40*time.Second, false)
		var at []int
		for _, c := range f.casts {
			if c.fx == petTauntFX {
				at = append(at, c.at)
			}
		}
		return at
	}
	for _, add := range []int{100, 251} {
		zero, now := taunts(earthElemental, 0), taunts(earthElemental, add)
		if len(zero) == 0 || len(zero) != len(now) {
			t.Errorf("setting %d: an earth pet taunted at %v, at 0 at %v", add, now, zero)
			continue
		}
		for i := range zero {
			if zero[i] != now[i] {
				t.Errorf("setting %d: taunt %d at %d ms, at 0 at %d", add, i, now[i], zero[i])
			}
		}
		if got := taunts(waterElemental, add); len(got) != 0 {
			t.Errorf("setting %d: a pet with no taunt taunted at %v", add, got)
		}
	}
}
