package entity

import (
	"bytes"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// The live game's charm rules as eqoa.fandom.com has them (charm.go's doc;
// the user, 2026-11-02, picked each).

// The caps: SOE's notes for Allure and Entrancing Allure (53, over Entrancing
// Allure's words' 54), a charm's words (Binding Grasp's 58, the bard's 54),
// read on the workbook's path too (until 2026-11-02 Binding Grasp took up to
// 60), else two under its level, three for a druid's animal charm.
func TestTheCharmCaps(t *testing.T) {
	grasp := `{"v":1,"scope":"target","target_type":"Enemy","harmful":true,"duration_s":18000,"level":60,` +
		`"sheet_type":"Charm","effects":[{"id":"02EB","type":"Charm","kind":"charm","scale":"cha","scale_pct":100}]}`
	animal := `{"v":1,"scope":"target","target_type":"Enemy - Animal","harmful":true,"duration_s":120,"level":30,` +
		`"sheet_type":"Charm","effects":[{"id":"01A8","type":"Charm","kind":"charm","scale":"cha","scale_pct":25,"resist":"ar"}]}`
	allure := `{"v":1,"scope":"target","target_type":"Enemy","harmful":true,"duration_s":360,"level":55,` +
		`"sheet_type":"Charm","effects":[{"id":"02DF","type":"Charm","kind":"charm","scale":"cha","scale_pct":25,"resist":"ar"}]}`
	for _, c := range []struct {
		name          string
		level         int
		line, desc, j string
		want          int
	}{
		{"Binding Grasp", 60, "Target, Charm ; Increase 100% based on CHA, 300min",
			"Target, Charm ; Increase 25% based on CHA, 3600sec, Charms up to level 58 mobs", grasp, 58},
		{"Entrancing Song", 51, "Target, Charm ; Increase 25% based on CHA, 30min", "Charm up to level 54. Duration: 45 min", "", 54},
		{"Entrancing Allure", 55, "Target, Charm ; Increase 25% based on CHA, 6min",
			"Target, Charm ; Increase 25% based on CHA, 360sec, Charms up to level 54 mobs", allure, 53},
		{"Allure", 55, "Target, Charm ; Increase 25% based on CHA, 3min", "Target, Charm ; Increase 25% based on CHA, 3min", "", 53},
		{"Entrancing Captivation", 39, "Target, Charm ; Increase 25% based on CHA, 6min", "Charms an enemy to aid you.", "", 37},
		{"Entice", 4, "Target, Charm ; Increase 25% based on CHA, 2min", "", "", 2},
		{"Charm Animal", 30, "Target, Charm ; Increase 25% based on CHA, 2min", "Charm ; Increase 25% based on CHA, 2min", animal, 27},
	} {
		s := CastSpell{Name: c.name, Level: c.level, Def: SpellDefFrom(c.name, c.line, c.desc, c.j)}
		if !s.Def.Charms() {
			t.Fatalf("%s: not read as a charm", c.name)
		}
		if got := charmMaxLevel(&s); got != c.want {
			t.Errorf("%s (level %d): cap %d, want %d", c.name, c.level, got, c.want)
		}
	}
}

// The CHA share of the time: "25% of your CHA is added to the duration of
// the spell, meaning that 600 CHA would add an extra 150 seconds".
func TestACharmsTimeTakesItsCastersCHA(t *testing.T) {
	s := entrancing("Captivate", 39, "Target, Charm ; Increase 25% based on CHA, 3min")
	for _, c := range []struct {
		cha  int
		want time.Duration
	}{{0, 3 * time.Minute}, {600, 3*time.Minute + 150*time.Second}, {150, 3*time.Minute + 37500*time.Millisecond}} {
		if got := charmDuration(&s, c.cha); got != c.want {
			t.Errorf("CHA %d: %v, want %v", c.cha, got, c.want)
		}
	}
	if got := charmDuration(&CastSpell{Def: ParseSpell("Target, Charm ; Increase 25% based on CHA", "")}, 600); got != 0 {
		t.Errorf("a charm of no time held %v, want 0 (until it is let go)", got)
	}
}

// npccharm's rows: an uncharmable name refused at the start in red with
// nothing taken (the control: its level alone lets it); a resist of 100 never
// charmed, the creature at its caster; a resist of 50 by the dice.
func TestTheCharmRules(t *testing.T) {
	defer func(f func(int) int) { charmIntn = f }(charmIntn)
	charmIntn = dice(99)

	r, _, _ := charmRig(t)
	r.w.SetCharmRules(map[string]database.CharmRule{"desert crab": {Charmable: false}})
	power := r.p.Power
	began, msgs := castCharm(t, r, captivation(), crabID, 0)
	if began || len(msgs) != 1 || !bytes.Equal(msgs[0], redLine(charmCannot)) || r.p.Power != power || len(r.p.Lockouts) != 0 {
		t.Errorf("an uncharmable crab: began %v, sent %x, power %d (was %d)", began, msgs, r.p.Power, power)
	}
	r.w.SetCharmRules(nil)
	if began, _ := castCharm(t, r, captivation(), crabID, time.Minute); !began || r.enemy.Owner != r.p.ServerID {
		t.Errorf("the control, no rule: began %v, owner %d", began, r.enemy.Owner)
	}

	r2, _, _ := charmRig(t)
	r2.w.SetCharmRules(map[string]database.CharmRule{"desert crab": {Charmable: true, ResistPct: 100}})
	if began, _ := castCharm(t, r2, captivation(), crabID, 0); !began || r2.enemy.Owner != 0 || r2.enemy.CurrentEnemy != r2.p.ServerID {
		t.Errorf("resist 100: began %v, owner %d, enemy %d", began, r2.enemy.Owner, r2.enemy.CurrentEnemy)
	}

	for _, c := range []struct {
		roll int
		took bool
	}{{49, false}, {50, true}} {
		charmIntn = dice(c.roll)
		r3, _, _ := charmRig(t)
		r3.w.SetCharmRules(map[string]database.CharmRule{"desert crab": {Charmable: true, ResistPct: 50}})
		castCharm(t, r3, captivation(), crabID, 0)
		if took := r3.enemy.Owner == r3.p.ServerID; took != c.took {
			t.Errorf("resist 50, a roll of %d: charmed %v, want %v", c.roll, took, c.took)
		}
	}
}

// A charmed creature fights by its npccharm row's template: its nuke cast at
// what it fights (a class's spell of its level, as a summoned pet's), its
// spell's power spent from its own pool; with too little left it melees;
// power its master gives it (an enchanter's Power Boon) lets it cast again;
// an ability marked free costs nothing.
func TestACharmedCreatureFightsByItsTemplate(t *testing.T) {
	defer func(f func(int) int) { charmIntn = f }(charmIntn)
	charmIntn = dice(99)
	r, _, _ := charmRig(t)
	nuke := &CastSpell{SpellID: 777, Level: 30, Scope: 1, Name: "Burst of Flame", CastTime: time.Second, PowerCost: 300,
		Def: ParseSpellText("Target, Decrease Hitpoints by 200")}
	tmpl := &ClassTemplate{ClassTemplate: database.ClassTemplate{Name: "charm test", Class: -1, HPPct: 100, TakenPct: 100, MeleePct: 100}}
	a := templateAbility{TemplateAbility: database.TemplateAbility{Kind: database.AbilityNuke, Every: 6}, every: 6 * time.Second}
	a.byClass[r.enemy.Class] = []*CastSpell{nuke}
	tmpl.abilities = []templateAbility{a}
	r.w.templates.byName = map[string]*ClassTemplate{"charm test": tmpl}
	r.w.SetCharmRules(map[string]database.CharmRule{"desert crab": {Charmable: true, Template: "charm test"}})
	if began, _ := castCharm(t, r, captivation(), crabID, 0); !began || r.enemy.Owner != r.p.ServerID {
		t.Fatalf("not charmed")
	}
	crab := r.enemy
	ps := r.w.pets[r.p.ServerID]
	if ps.tmpl == nil || ps.tmpl.tmpl != tmpl || crab.Level != 34 || crab.MaxHP != 2040 {
		t.Fatalf("its template %v; level %d, max HP %d (its own kept)", ps.tmpl, crab.Level, crab.MaxHP)
	}
	foe := &NPC{ServerID: 3400, Name: "sand giant", Level: 33, HP: 5000, MaxHP: 5000, ModelID: 0x55432169, Size: 1,
		X: crab.X + 2, Y: crab.Y, Z: crab.Z, World: 2}
	r.w.NPCs[foe.ServerID] = foe
	r.w.SpatialIndex.Insert(foe.ServerID, foe.X, foe.Z)

	cast := func(at time.Duration) bool {
		t.Helper()
		r.w.mu.Lock()
		defer r.w.mu.Unlock()
		ps.target = foe.ServerID
		n := len(r.w.petCasts)
		r.w.petTemplateTurnLocked(ps, foe, r.at(at))
		return len(r.w.petCasts) > n
	}
	full := crab.Power
	if full != CalculateMaxPower(34, classWarrior, 0, 0, 0, 0, 0, 0, 0) || !cast(10*time.Second) || crab.Power != full-300 {
		t.Fatalf("its first nuke: power %d of %d", crab.Power, full)
	}
	crab.Power = 299
	if cast(20 * time.Second) {
		t.Errorf("cast with 299 power of the 300 it costs")
	}
	boon := CastSpell{SpellID: 900, DisplayIndex: 12, Level: 20, Scope: 1, Name: "Power Boon", CastTime: time.Second, Recast: time.Second,
		PowerCost: 100, Range: 30, Def: ParseSpellText("Target, Increase Power by 100")}
	petID := uint32(crabID)
	if !r.w.StartCast(r.sess, boon, petID, r.at(30*time.Second)) {
		t.Fatal("Power Boon at the pet did not begin")
	}
	r.w.mu.Lock()
	r.w.castSystem(r.at(30*time.Second + boon.CastTime + castLand))
	r.w.mu.Unlock()
	if crab.Power != 399 {
		t.Fatalf("Power Boon on the pet: power %d, want 399", crab.Power)
	}
	if !cast(40*time.Second) || crab.Power != 99 {
		t.Errorf("after its master's power: cast with power left %d", crab.Power)
	}
	tmpl.abilities[0].Free = true
	if !cast(50*time.Second) || crab.Power != 99 {
		t.Errorf("a free ability: power %d, want 99 kept", crab.Power)
	}
}

// The charm templates' new pet abilities: a timed special (a rhino's crit)
// on its template's clock as one of its hits, from special_from; and an area
// spell round its target landing on every creature there it may fight.
func TestACharmTemplatesSpecialAndArea(t *testing.T) {
	defer func(f, g func(int) int) { charmIntn, templateIntn = f, g }(charmIntn, templateIntn)
	charmIntn = dice(99)
	r, _, _ := charmRig(t)
	tmpl := &ClassTemplate{ClassTemplate: database.ClassTemplate{Name: "charm rhino", Class: -1, HPPct: 100, TakenPct: 100,
		MeleePct: 100, Special: "Critical Hit", SpecialDamage: 10, SpecialEvery: 30, SpecialFirst: 5}}
	r.w.templates.byName = map[string]*ClassTemplate{"charm rhino": tmpl}
	r.w.SetCharmRules(map[string]database.CharmRule{"desert crab": {Charmable: true, Template: "charm rhino"}})
	castCharm(t, r, captivation(), crabID, 0)
	ps := r.w.pets[r.p.ServerID]
	if ps == nil || ps.tmpl == nil {
		t.Fatal("not charmed by its template")
	}
	foe := &NPC{ServerID: 3400, Name: "sand giant", Level: 33, HP: 5000, MaxHP: 5000, ModelID: 0x55432169, Size: 1,
		X: r.enemy.X + 2, Y: r.enemy.Y, Z: r.enemy.Z, World: 2}
	r.w.NPCs[foe.ServerID] = foe
	special := func(at time.Duration) bool {
		r.w.mu.Lock()
		defer r.w.mu.Unlock()
		hp := foe.HP
		r.w.petTemplateSpecialLocked(ps, foe, r.at(at))
		return foe.HP < hp
	}
	landed := 0
	for d := 10 * time.Second; d <= 10*time.Second+66*time.Second; d += 100 * time.Millisecond {
		if special(d) {
			landed++
		}
	}
	// at 5 s, 35 s and 65 s of its time at its foe
	if landed != 3 {
		t.Errorf("its crit landed %d times in 66 s at its foe, want 3", landed)
	}
	tmpl.SpecialFrom = 35 // above the crab's 34
	ps.npc.endTemplateFight()
	for d := 2 * time.Minute; d <= 3*time.Minute; d += 100 * time.Millisecond {
		if special(d) {
			t.Fatalf("a crit below its template's special_from")
		}
	}

	// an area spell round its target: the foe and a second creature beside it
	other := &NPC{ServerID: 3401, Name: "sand giant", Level: 33, HP: 5000, MaxHP: 5000, ModelID: 0x55432169, Size: 1,
		X: foe.X + 3, Y: foe.Y, Z: foe.Z, World: 2}
	r.w.NPCs[other.ServerID] = other
	r.w.SpatialIndex.Insert(foe.ServerID, foe.X, foe.Z)
	r.w.SpatialIndex.Insert(other.ServerID, other.X, other.Z)
	quake := &CastSpell{SpellID: 778, Level: 30, Scope: 1, Name: "Tremor", CastTime: time.Second, PowerCost: 100,
		Def: ParseSpellText("Target, Decrease Hitpoints by 300")}
	quake.Area = SpellArea{Centre: AreaOnTarget, Radius: 10}
	a := templateAbility{TemplateAbility: database.TemplateAbility{Kind: database.AbilityAoE, Every: 15}, every: 15 * time.Second}
	a.byClass[ps.npc.Class] = []*CastSpell{quake}
	tmpl.abilities = []templateAbility{a}
	tmpl.SpecialDamage = 0
	ps.npc.endTemplateFight()
	fh, oh := foe.HP, other.HP
	r.w.mu.Lock()
	ps.target = foe.ServerID
	if !r.w.petCastLocked(ps, 0, foe, r.at(5*time.Minute)) {
		r.w.mu.Unlock()
		t.Fatal("the area spell was not cast")
	}
	r.w.petCastSystemLocked(r.at(5*time.Minute + quake.CastTime + castLand))
	r.w.mu.Unlock()
	if foe.HP >= fh || other.HP >= oh {
		t.Errorf("the area spell: foe %d -> %d, the one beside it %d -> %d", fh, foe.HP, oh, other.HP)
	}
}

// Heirloom petitions 3237/3239 (Kalamer): a toxic breath, charmed, "acts how
// it should till you charm it", and "you could clear kobold slayer camps with
// this mob on live n it is half dead after tanking 2 phantoms". A creature
// whose npccharm row names its own template is charmed as itself: its
// template's resists kept (its 90% PR takes 1,000 down to 100), a creature's
// melee on it at its template's melee resists (10% of slash, pierce and blunt:
// 500 lands 50), and its fixed nuke of its own name (no book's spell) lands
// its 1,000 as a pet's cast. The controls: charmed by another template, none
// of its own defences is kept; and with no template's melee resists a hit
// lands whole.
func TestACharmedCreatureByItsOwnTemplateKeepsItsDefences(t *testing.T) {
	defer withResistModel(ResistModel{Version: ResistModelElemental})()
	defer func(f func(int) int) { charmIntn = f }(charmIntn)
	charmIntn = dice(99)
	r, _, _ := charmRig(t)
	own := &ClassTemplate{ClassTemplate: database.ClassTemplate{Name: "toxic", Class: -1, HPPct: 100, TakenPct: 100, MeleePct: 100,
		ResistKind: "FR,CR,LR,AR,PR,DR", ResistPct: 90}}
	own.kindTaken = map[Stat]int{StatSlash: 10, StatPierce: 10, StatBlunt: 10}
	fixed := database.TemplateAbility{Kind: database.AbilityNuke, Name: "Toxic Breath", Damage: 1000, Resist: "PR", Every: 20}
	own.abilities = []templateAbility{{TemplateAbility: fixed, every: 20 * time.Second, pinned: fixedHitSpell(fixed)}}
	other := &ClassTemplate{ClassTemplate: database.ClassTemplate{Name: "charm other", Class: -1, HPPct: 100, TakenPct: 100, MeleePct: 100}}
	r.w.templates.byName = map[string]*ClassTemplate{"toxic": own, "charm other": other}
	r.w.templates.use = map[string]string{"desert crab": "toxic"}
	r.w.SetCharmRules(map[string]database.CharmRule{"desert crab": {Charmable: true, Template: "toxic"}})
	if began, _ := castCharm(t, r, captivation(), crabID, 0); !began || r.enemy.Owner != r.p.ServerID {
		t.Fatalf("not charmed")
	}
	crab := r.enemy
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	ps := r.w.pets[r.p.ServerID]
	if ps.tmpl == nil || ps.tmpl.tmpl != own || crab.charmKinds() != own {
		t.Fatalf("charmed by its own template: pet template %v, resists kept %v", ps.tmpl, crab.charmKinds())
	}
	if got, _ := crab.petElementalHit(StatPR, 1000, r.at(time.Second), 1); got != 100 {
		t.Errorf("1,000 poison on it charmed: took %d, want 100 (its 90%%)", got)
	}
	if got := r.w.petTakenLocked(crab, 500); got != 50 {
		t.Errorf("a creature's 500 melee on it charmed: took %d, want 50 (its 10%% of each melee kind)", got)
	}
	foe := &NPC{ServerID: 3400, Name: "sand giant", Level: 33, HP: 50000, MaxHP: 50000, ModelID: 0x55432169, Size: 1,
		X: crab.X + 2, Y: crab.Y, Z: crab.Z, World: 2}
	r.w.NPCs[foe.ServerID] = foe
	ps.target = foe.ServerID
	a := &ps.tmpl.tmpl.abilities[0]
	r.w.petLandLocked(&petCast{ps: ps, tmpl: ps.tmpl, a: a, spell: a.pinned, target: foe.ServerID}, r.at(2*time.Second))
	if foe.HP == foe.MaxHP {
		t.Errorf("its fixed Toxic Breath as a pet landed nothing")
	}

	// the controls
	r.w.charmRules["desert crab"] = database.CharmRule{Charmable: true, Template: "charm other"}
	crab.Charm.kinds = r.w.charmKindsLocked(crab)
	ps.tmpl = r.w.charmTemplateLocked(crab)
	if crab.charmKinds() != nil {
		t.Errorf("charmed by another template: its own resists kept")
	}
	if got := r.w.petTakenLocked(crab, 500); got != 500 {
		t.Errorf("charmed by a template of no melee resists: took %d of 500", got)
	}
}

// A charmed caster of no charm template casts its own template's spells as a pet (Heirloom petition
// 3556, Lany: "Charmed casters are not casting spells"): a shaman-like crab's nuke and damage over
// time at what it fights, its crit, proc and 300% melee left out (an enemy's), its melee 100%. The
// controls: a creature whose own template casts nothing (a crit alone) fights by none, as before;
// and an npccharm template still wins over its own.
func TestACharmedCasterCastsItsOwnTemplatesSpells(t *testing.T) {
	defer func(f func(int) int) { charmIntn = f }(charmIntn)
	charmIntn = dice(99)
	r, _, _ := charmRig(t)
	nuke := &CastSpell{SpellID: 777, Level: 30, Scope: 1, Name: "Burst of Flame", CastTime: time.Second, PowerCost: 50,
		Def: ParseSpellText("Target, Decrease Hitpoints by 200")}
	dot := &CastSpell{SpellID: 778, Level: 30, Scope: 1, Name: "Tainted Breath", CastTime: time.Second, PowerCost: 50,
		Def: ParseSpellText("Target, Decrease Hitpoints by 20 per tick, 24s")}
	na := templateAbility{TemplateAbility: database.TemplateAbility{Kind: database.AbilityNuke, Every: 12, First: 3}, every: 12 * time.Second}
	na.byClass[r.enemy.Class] = []*CastSpell{nuke}
	da := templateAbility{TemplateAbility: database.TemplateAbility{Kind: database.AbilityDoT, Every: 24, First: 6}, every: 24 * time.Second}
	da.byClass[r.enemy.Class] = []*CastSpell{dot}
	crit := templateAbility{TemplateAbility: database.TemplateAbility{Kind: database.AbilityProc, Every: 30}}
	shaman := &ClassTemplate{ClassTemplate: database.ClassTemplate{Name: "shaman", Class: -1, HPPct: 100, TakenPct: 100, MeleePct: 300},
		abilities: []templateAbility{na, crit, da}}
	r.w.templates.byName = map[string]*ClassTemplate{"shaman": shaman}
	r.w.templates.use = map[string]string{"desert crab": "shaman"}
	if began, _ := castCharm(t, r, captivation(), crabID, 0); !began || r.enemy.Owner != r.p.ServerID {
		t.Fatalf("not charmed")
	}
	crab := r.enemy
	ps := r.w.pets[r.p.ServerID]
	if ps.tmpl == nil || ps.tmpl.tmpl == shaman || ps.tmpl.tmpl.MeleePct != 100 || ps.tmpl.tmpl.TakenPct != 100 {
		t.Fatalf("its pet template %+v", ps.tmpl)
	}
	kinds := []string{}
	for _, a := range ps.petAbilities() {
		kinds = append(kinds, a.Kind)
	}
	if len(kinds) != 2 || kinds[0] != database.AbilityNuke || kinds[1] != database.AbilityDoT {
		t.Fatalf("its pet abilities %v, want its nuke and its damage over time", kinds)
	}
	foe := &NPC{ServerID: 3400, Name: "sand giant", Level: 33, HP: 5000, MaxHP: 5000, ModelID: 0x55432169, Size: 1,
		X: crab.X + 2, Y: crab.Y, Z: crab.Z, World: 2}
	r.w.NPCs[foe.ServerID] = foe
	r.w.SpatialIndex.Insert(foe.ServerID, foe.X, foe.Z)
	r.w.mu.Lock()
	ps.target = foe.ServerID
	n := len(r.w.petCasts)
	r.w.petTemplateTurnLocked(ps, foe, r.at(10*time.Second))
	cast := len(r.w.petCasts) > n
	r.w.mu.Unlock()
	if !cast {
		t.Fatal("the charmed caster cast nothing at what it fights")
	}
	// the controls
	if got := charmOwnCasts(&ClassTemplate{ClassTemplate: database.ClassTemplate{Name: "brute"}, abilities: []templateAbility{crit}}); got != nil {
		t.Errorf("a template of no spells gave %+v", got)
	}
	other := &ClassTemplate{ClassTemplate: database.ClassTemplate{Name: "charm other", Class: -1, HPPct: 100, TakenPct: 100, MeleePct: 100}}
	r.w.templates.byName["charm other"] = other
	r.w.SetCharmRules(map[string]database.CharmRule{"desert crab": {Charmable: true, Template: "charm other"}})
	r.w.mu.Lock()
	got := r.w.charmTemplateLocked(crab)
	r.w.mu.Unlock()
	if got == nil || got.tmpl != other {
		t.Errorf("an npccharm template lost to its own: %+v", got)
	}
}

// A charmed melee creature of no charm template uses its own template's melee skills as a pet
// (Heirloom petition 3556, Lany: "check that melee charms are using their skills too"): a
// roamer-like crab's timed Critical Hit (every 30 s, 5 s in) and its kick (every 10 s, 2 s in)
// land on what it fights; its per-round crit chance and 400% melee stay an enemy's. The control: a
// template of a per-round crit chance alone gives the pet nothing.
func TestACharmedMeleeCreatureUsesItsOwnSkills(t *testing.T) {
	defer func(f, g func(int) int) { charmIntn, templateIntn = f, g }(charmIntn, templateIntn)
	charmIntn = dice(99)
	r, _, _ := charmRig(t)
	roamer := &ClassTemplate{ClassTemplate: database.ClassTemplate{Name: "roamer", Class: -1, HPPct: 100, TakenPct: 100, MeleePct: 400,
		Special: "Critical Hit", SpecialDamage: 10, SpecialEvery: 30, SpecialFirst: 5, SpecialChance: 20,
		KickDamage: 150, KickEvery: 10, KickFirst: 2}}
	r.w.templates.byName = map[string]*ClassTemplate{"roamer": roamer}
	r.w.templates.use = map[string]string{"desert crab": "roamer"}
	if began, _ := castCharm(t, r, captivation(), crabID, 0); !began || r.enemy.Owner != r.p.ServerID {
		t.Fatalf("not charmed")
	}
	ps := r.w.pets[r.p.ServerID]
	if ps.tmpl == nil || ps.tmpl.tmpl == roamer {
		t.Fatalf("its pet template %+v, want its own skills' copy", ps.tmpl)
	}
	if tm := ps.tmpl.tmpl; tm.MeleePct != 100 || tm.SpecialChance != 0 || tm.SpecialEvery != 30 || tm.KickDamage != 150 {
		t.Fatalf("its copy: melee %d%%, crit chance %d, special every %v, kick %d", tm.MeleePct, tm.SpecialChance, tm.SpecialEvery, tm.KickDamage)
	}
	foe := &NPC{ServerID: 3400, Name: "sand giant", Level: 33, HP: 50000, MaxHP: 50000, ModelID: 0x55432169, Size: 1,
		X: r.enemy.X + 2, Y: r.enemy.Y, Z: r.enemy.Z, World: 2}
	r.w.NPCs[foe.ServerID] = foe
	crits, kicks := 0, 0
	for d := 10 * time.Second; d <= 10*time.Second+36*time.Second; d += 100 * time.Millisecond {
		r.w.mu.Lock()
		hp := foe.HP
		r.w.petTemplateSpecialLocked(ps, foe, r.at(d))
		if foe.HP < hp {
			crits++
		}
		hp = foe.HP
		r.w.petTemplateKickLocked(ps, foe, r.at(d))
		if foe.HP < hp {
			kicks++
		}
		r.w.mu.Unlock()
	}
	// crits at 5 s and 35 s of its time at its foe; kicks at 2, 12, 22, 32 s
	if crits != 2 || kicks != 4 {
		t.Errorf("in 36 s at its foe: %d crits (want 2), %d kicks (want 4)", crits, kicks)
	}
	if got := charmOwnCasts(&ClassTemplate{ClassTemplate: database.ClassTemplate{Name: "chancer", Special: "Critical Hit",
		SpecialDamage: 10, SpecialChance: 20}}); got != nil {
		t.Errorf("a per-round crit chance alone gave %+v", got.ClassTemplate)
	}
}

// A GM's template reload while a creature is charmed leaves it its own template and its hit points
// (Live 6346: a template edit at 17:35 gave Arryl's charmed charging rhinoceros none, its 200,000 hit
// points fell to its base 12,210 and the kobold slayers it tanked killed it). The control: let go, it
// fights by its template as a creature again.
func TestACharmedCreatureKeepsItsTemplateThroughAReload(t *testing.T) {
	defer func(f func(int) int) { charmIntn = f }(charmIntn)
	charmIntn = dice(99)
	r, _, _ := charmRig(t)
	big := &ClassTemplate{ClassTemplate: database.ClassTemplate{Name: "big crab", Class: -1, HPPct: 1000, TakenPct: 100, MeleePct: 100}}
	r.w.templates.byName = map[string]*ClassTemplate{"big crab": big}
	r.w.templates.use = map[string]string{"desert crab": "big crab"}
	r.w.SetCharmRules(map[string]database.CharmRule{"desert crab": {Charmable: true}})
	crab := r.enemy
	r.w.mu.Lock()
	r.w.applyTemplateLocked(crab)
	r.w.mu.Unlock()
	want := crab.MaxHP
	if crab.tmpl != big || want <= 0 {
		t.Fatalf("the crab's own template not applied: %v, max HP %d", crab.tmpl, want)
	}
	if began, _ := castCharm(t, r, captivation(), crabID, 0); !began || crab.Owner != r.p.ServerID {
		t.Fatalf("not charmed")
	}
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.w.applyTemplateLocked(crab) // a GM's reload
	if crab.tmpl != big || crab.MaxHP != want {
		t.Errorf("charmed through a reload: template %v, max HP %d, want %v and %d", crab.tmpl, crab.MaxHP, big, want)
	}
	// a GM's fix to the template reaches the charmed one too: nothing is frozen
	smaller := &ClassTemplate{ClassTemplate: big.ClassTemplate}
	smaller.HPPct = 500
	r.w.templates.byName["big crab"] = smaller
	r.w.applyTemplateLocked(crab)
	if crab.tmpl != smaller || crab.MaxHP != want/2 {
		t.Errorf("charmed through a GM's edit to 500%%: template %v, max HP %d, want %d", crab.tmpl, crab.MaxHP, want/2)
	}
	r.w.templates.byName["big crab"] = big
	r.w.applyTemplateLocked(crab)
	r.w.unCharmLocked(crab)
	if crab.tmpl != big || crab.MaxHP != want {
		t.Errorf("let go: template %v, max HP %d, want %v and %d", crab.tmpl, crab.MaxHP, big, want)
	}
}

// A charmed creature whose template has special_away crits at once, then whenever its crit is up:
// time away from a foe counts, and a new foe waits for the same clock.
func TestACharmedCreaturesCritClockRunsAway(t *testing.T) {
	defer func(f, g func(int) int) { charmIntn, templateIntn = f, g }(charmIntn, templateIntn)
	charmIntn = dice(99)
	r, _, _ := charmRig(t)
	tmpl := &ClassTemplate{ClassTemplate: database.ClassTemplate{Name: "charm rhino", Class: -1, HPPct: 100, TakenPct: 100,
		MeleePct: 100, Special: "Critical Hit", SpecialDamage: 10, SpecialEvery: 30, SpecialFirst: 10, SpecialAway: 1}}
	r.w.templates.byName = map[string]*ClassTemplate{"charm rhino": tmpl}
	r.w.SetCharmRules(map[string]database.CharmRule{"desert crab": {Charmable: true, Template: "charm rhino"}})
	castCharm(t, r, captivation(), crabID, 0)
	ps := r.w.pets[r.p.ServerID]
	if ps == nil || ps.tmpl == nil {
		t.Fatal("not charmed by its template")
	}
	var foes []*NPC
	for i := range 2 {
		foe := &NPC{ServerID: EntityID(3400 + i), Name: "sand giant", Level: 33, HP: 5000, MaxHP: 5000, ModelID: 0x55432169, Size: 1,
			X: r.enemy.X + 2, Y: r.enemy.Y, Z: r.enemy.Z, World: 2}
		r.w.NPCs[foe.ServerID] = foe
		foes = append(foes, foe)
	}
	for _, c := range []struct {
		at   time.Duration
		foe  int
		crit bool
	}{
		{10 * time.Second, 0, true},   // at once
		{12 * time.Second, 1, false},  // a new foe: not up
		{39 * time.Second, 1, false},  // 27 s away: not up
		{41 * time.Second, 1, true},   // up, most of it away
		{100 * time.Second, 0, true},  // up since 71 s
		{101 * time.Second, 0, false}, // one, not two saved up
	} {
		r.w.mu.Lock()
		hp := foes[c.foe].HP
		r.w.petTemplateSpecialLocked(ps, foes[c.foe], r.at(c.at))
		if got := foes[c.foe].HP < hp; got != c.crit {
			t.Errorf("at %v on foe %d: crit %v, want %v", c.at, c.foe, got, c.crit)
		}
		r.w.mu.Unlock()
	}
}
