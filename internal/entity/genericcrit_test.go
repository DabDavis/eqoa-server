package entity

import (
	"fmt"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// The fighters' generic crit and rampage (genericcrit.go, critlevel.go) on the template rig: the
// seeded roamer row (from level 10 a Critical Hit, 7.4 a level, every 25-35 s; from level 50 a
// warrior's or a monk's rampage, its crit on those in front of it within 10).

// genericRig is the template rig with the generic crits on and the seeded templates read, the
// Gnoll Necro a necromancer's template of its own; the rest have none.
func genericRig(t *testing.T) *templateRig {
	t.Helper()
	r := newTemplateRig(t)
	r.w.SetGenericCrits(true)
	r.assign("gnoll necro", "necromancer")
	return r
}

// genericFighter is the rig's creature of name at level, its melee of that level, a pool of hit
// points, and its template given again for the level.
func (r *templateRig) genericFighter(name string, level int) *NPC {
	n := r.npc(name)
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	n.Level, n.OffMod, n.WeaponDamage = level, NPCOffMod(level), NPCWeaponDamage(level)
	r.w.applyTemplateLocked(n)
	pool(n, 1_000_000)
	return n
}

// The user, 2026-12-02: "start it at 10 and make sure its scaled softly for low levels but
// eventually meets our higher level crit damage already in". A creature's crit of 7.4 a level is
// its level times that from 20 on, as before, and below 20 that times its level over 20: half at 10,
// with no step at 20. A fixed figure (a GM's) is whole at any level; a pet's specials are as before.
func TestACreaturesCritIsSofterBelowLevelTwenty(t *testing.T) {
	roamer := &ClassTemplate{ClassTemplate: database.ClassTemplate{SpecialDamage: 7.4}}
	for _, c := range []struct{ level, want, before int }{
		{1, 1, 7}, {10, 37, 74}, {12, 53, 89}, {15, 83, 111}, {19, 134, 141}, {20, 148, 148}, {30, 222, 222}, {60, 444, 444},
	} {
		if got := creatureSpecialFigure(roamer, c.level); got != c.want {
			t.Errorf("level %d: %d, want %d", c.level, got, c.want)
		}
		if got := specialFigure(roamer, c.level); got != c.before {
			t.Errorf("level %d before (a pet's): %d, want %d", c.level, got, c.before)
		}
	}
	for l := 2; l <= CritFullLevel; l++ {
		if creatureSpecialFigure(roamer, l) < creatureSpecialFigure(roamer, l-1) {
			t.Errorf("level %d hits for less than level %d", l, l-1)
		}
	}
	fixed := &ClassTemplate{ClassTemplate: database.ClassTemplate{SpecialDamage: 7.4, SpecialFixed: 500}}
	if got := creatureSpecialFigure(fixed, 10); got != 500 {
		t.Errorf("a fixed special at level 10: %d, want its 500", got)
	}
}

// The user, 2026-12-02 (petition 3849's camp of level 28-31 warriors, shadow knights and shamans
// that never crit): "every not caster type mob ... should crit". A creature of a fighting class and
// no template of its own fights by the roamer's crit and rampage at its own class and hit points; a
// creature of its own template keeps it; a caster, an NPC with the NPC bit and anything when the
// switch is off has none. A GM's re-class takes it or leaves it at once.
func TestAFighterOfNoTemplateFightsByTheRoamersCrit(t *testing.T) {
	r := genericRig(t)
	guard := r.npc("Gnoll Guard")
	hp := guard.MaxHP
	if guard.tmpl == nil || !guard.tmpl.generic {
		t.Fatalf("the level 30 warrior of no template: template %v, want the roamer's generic copy", guard.tmpl)
	}
	if guard.Class != 0 || guard.MaxHP != hp || !guard.critRounds() {
		t.Errorf("its class %d, hit points %d (were %d), crit clock %v: want its own and a crit", guard.Class, guard.MaxHP, hp,
			guard.critRounds())
	}
	if guard.tmpl.areaRampage == nil || guard.rampages() {
		t.Errorf("at level 30: a rampage %v that goes %v; want the roamer's, not yet its", guard.tmpl.areaRampage, guard.rampages())
	}
	if necro := r.npc("Gnoll Necro"); necro.tmpl == nil || necro.tmpl.generic || necro.tmpl.Name != "necromancer" {
		t.Errorf("a creature of its own template fights by %v, want its necromancer's", necro.tmpl)
	}

	priest := r.npc("Gnoll Priest")
	if r.w.SetNPCClass(database.NPCClassKey(priest.Name), 9); priest.tmpl != nil {
		t.Errorf("a cleric (a caster) of no template fights by %q, want none", priest.tmpl.Name)
	}
	if r.w.SetNPCClass(database.NPCClassKey(priest.Name), 3); priest.tmpl == nil || !priest.tmpl.generic || priest.Class != 3 {
		t.Errorf("made a shadow knight: template %v, class %d; want the generic crit as a shadow knight", priest.tmpl, priest.Class)
	}

	mage := r.npc("Gnoll Mage")
	r.w.mu.Lock()
	mage.NPCType |= 0x80
	r.w.applyTemplateLocked(mage)
	r.w.mu.Unlock()
	if mage.tmpl != nil {
		t.Errorf("an NPC with the NPC bit fights by %q, want none", mage.tmpl.Name)
	}

	r.w.SetGenericCrits(false)
	if guard.tmpl != nil || priest.tmpl != nil || r.npc("Gnoll Necro").tmpl == nil {
		t.Errorf("switched off: the guard %v, the priest %v, the necro %v; want none, none and its own", guard.tmpl, priest.tmpl,
			r.npc("Gnoll Necro").tmpl)
	}
}

// In a fight, the creature of no template opens with its crit and crits again on the roamer's clock
// (25-35 s), for its figure: 222 at level 30 (a two-hit creature: its crit two red swings, landing
// 2 s in), 83 at level 15 (critlevel.go; the default visual, landing 1.4 s in); at level 9, below the
// roamer's 10, it fights with its melee alone.
func TestAFighterOfNoTemplateCritsInItsFights(t *testing.T) {
	for _, c := range []struct{ level, figure, crits int }{{30, 222, 2}, {15, 83, 2}, {9, 0, 0}} {
		t.Run(fmt.Sprint("level ", c.level), func(t *testing.T) {
			r := genericRig(t)
			guard := r.genericFighter("Gnoll Guard", c.level)
			cr := &critRig{templateRig: r, brute: guard, figure: c.figure}
			p, _ := r.player("Hero", guard.X+1.5, guard.Z)
			r.fight(guard, p.ServerID)
			l := &fightLog{}
			cr.run(0, 40*time.Second, map[*Player]*fightLog{p: l}, nil)
			if len(l.critHits) != c.crits || len(l.crits)+len(l.reds) < c.crits {
				t.Fatalf("its %d at %v (visuals %v, red swings %v): want %d crits", c.figure, l.critHits, l.crits, l.reds, c.crits)
			}
			if c.crits > 0 {
				first, gap := l.critHits[0], l.critHits[1]-l.critHits[0]
				if first > 2100*time.Millisecond || gap < 25*time.Second || gap > 35*time.Second {
					t.Errorf("its crits landed at %v: want the opening's within 2.1 s and the next 25-35 s on", l.critHits)
				}
			}
			if len(l.hits) == 0 {
				t.Errorf("no melee hits")
			}
		})
	}
}

// The user, 2026-12-02: "once mobs are level 50 or 51 and up, the melee versions should rampage aka
// aoe crit, as a second cooldown crit". The roamer's rampage on a level 55 warrior of no template:
// its crit (7.4 a level: 407) on the one it fights and everyone in front of it within 10, fixed;
// none on a player behind it (where a backstab is made from) or 11 off, and a line to each it hit.
func TestTheGenericRampageIsItsCritOnThoseInFront(t *testing.T) {
	r := genericRig(t)
	guard := r.genericFighter("Gnoll Guard", 55)
	if !guard.rampages() {
		t.Fatalf("a level 55 warrior of no template has no rampage")
	}
	tank, tankSess := r.rampagePlayer("Tank", guard.X+1.5, guard.Z)
	side, sideSess := r.rampagePlayer("Side", guard.X+4, guard.Z+6)
	behind, behindSess := r.rampagePlayer("Behind", guard.X-5, guard.Z+1)
	far, _ := r.rampagePlayer("Far", guard.X+11, guard.Z)
	r.fight(guard, tank.ServerID)
	drain(tankSess)
	if n := r.rampageNow(guard, tank.ServerID); n != 2 {
		t.Errorf("it hit %d, want the tank and the one beside it in front", n)
	}
	for _, p := range []*Player{tank, side} {
		if got := p.MaxHP - p.HP; got != 407 {
			t.Errorf("%s took %d, want the crit's 407", p.Name, got)
		}
	}
	for _, p := range []*Player{behind, far} {
		if p.HP != p.MaxHP {
			t.Errorf("%s took %d, want nothing", p.Name, p.MaxHP-p.HP)
		}
	}
	if rampageLines(tankSess) != 1 || rampageLines(sideSess) != 1 || rampageLines(behindSess) != 0 {
		t.Errorf("RAMPAGE lines: want one to each player hit and none behind")
	}
}

// Only a warrior or a monk (the roamer's classes) of level 50 or more rampages: a level 49 warrior,
// a level 55 shadow knight or rogue does not; the roamer's own creatures (fighting as warriors) do
// from 50, on its clock: the first 3 s into the fight, then every 30 s.
func TestTheGenericRampageIsAWarriorsFromFifty(t *testing.T) {
	r := genericRig(t)
	guard := r.genericFighter("Gnoll Guard", 49)
	if guard.rampages() {
		t.Errorf("a level 49 warrior rampages")
	}
	for _, class := range []int{3, 6} {
		r.w.SetNPCClass(database.NPCClassKey(guard.Name), class)
		r.genericFighter("Gnoll Guard", 55)
		if guard.tmpl == nil || guard.rampages() {
			t.Errorf("a level 55 of class %d: template %v, rampages %v; want the crit and no rampage", class, guard.tmpl,
				guard.rampages())
		}
	}
	r.w.SetNPCClass(database.NPCClassKey(guard.Name), 4)
	r.genericFighter("Gnoll Guard", 55)
	if !guard.rampages() {
		t.Errorf("a level 55 monk does not rampage")
	}

	r.assign("gnoll brute", database.RoamerTemplateName)
	brute := r.genericFighter("Gnoll Brute", 52)
	if brute.tmpl == nil || brute.tmpl.generic || !brute.rampages() {
		t.Fatalf("a level 52 roamer: template %v, rampages %v; want the roamer's own and its rampage", brute.tmpl, brute.rampages())
	}
	p, sess := r.rampagePlayer("Tank", brute.X+1.5, brute.Z)
	r.fight(brute, p.ServerID)
	var at []time.Duration
	for d := time.Duration(0); d < 40*time.Second; d += 100 * time.Millisecond {
		p.HP = p.MaxHP
		r.tick(d)
		if rampageLines(sess) > 0 {
			at = append(at, d)
		}
	}
	if got, want := fmt.Sprint(at), ds(3000, 33000); got != want {
		t.Errorf("rampages at %s, want %s", got, want)
	}
}

// A rampage's new fields are a rampage's: front and crit_pct on any other kind, crit_pct beside a
// damage_pct, and out-of-bounds levels, classes and shares are refused; the roamer's own passes.
func TestARampagesCritFieldsAreChecked(t *testing.T) {
	ok := []database.TemplateAbility{database.RoamerRampage}
	if err := database.CheckTemplateAbilities(ok); err != nil {
		t.Errorf("the roamer's rampage: %v", err)
	}
	for _, bad := range []database.TemplateAbility{
		{Kind: database.AbilityNuke, Every: 10, Front: true},
		{Kind: database.AbilityNuke, Every: 10, CritPct: 100},
		{Kind: database.AbilityRampage, Every: 30, CritPct: 100, DamagePct: 100},
		{Kind: database.AbilityRampage, Every: 30, CritPct: 1001},
		{Kind: database.AbilityRampage, Every: 30, From: 101},
		{Kind: database.AbilityRampage, Every: 30, Classes: []int{15}},
	} {
		if err := database.CheckTemplateAbilities([]database.TemplateAbility{bad}); err == nil {
			t.Errorf("%+v passed, want it refused", bad)
		}
	}
}
