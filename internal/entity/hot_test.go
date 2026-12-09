package entity

import (
	"testing"
	"time"
)

// hotSpell is a heal over time of so much a tick (CHA 60 adds nothing at 0%),
// cast 2 s, landing at cast + castLand.
func hotSpell(id, perTick int, name string) CastSpell {
	sp := minorHeal()
	sp.SpellID, sp.DisplayIndex, sp.Name, sp.Recast = id, id%40, name, 0
	sp.Def = ParseSpellText("Target, Increase HP per tic by " + itoaPad(perTick) + ", 24sec")
	return sp
}

// healed runs the world to d and reports the hit points gained since the
// last call.
func (c *caster) healed(d time.Duration, last *int) int {
	c.tick(d)
	got := c.p.HP - *last
	*last = c.p.HP
	return got
}

// A GM's account (F3 20261025-222354), with the regular tick 2 s before the
// landing: the first tick at once, the next at the regular tick, four in
// all, none after.
func TestHoTFirstTickAtOnceThenTheRegularTick(t *testing.T) {
	c := newCaster(t)
	c.p.HP, c.p.MaxHP = 100, 2000
	land := 2*time.Second + castLand
	c.w.regenAt = c.at(land - 2*time.Second) // the landing is 2 s into a tick
	sp := hotSpell(901, 30, "Mending")
	if !c.w.StartCast(c.sess, sp, c.me, c.at(0)) {
		t.Fatal("not begun")
	}
	last := c.p.HP
	for _, step := range []struct {
		at   time.Duration
		want int
	}{
		{land - time.Millisecond, 0},
		{land, 30}, // at once
		{land + 4*time.Second - time.Millisecond, 0}, // not 6 s after the landing...
		{land + 4*time.Second, 30},                   // ...but at the regular tick
		{land + 10*time.Second, 30},                  // and every regular tick
		{land + 16*time.Second, 30},                  // the fourth
		{land + 22*time.Second, 0},                   // none after: four in all
	} {
		if got := c.healed(step.at, &last); got != step.want {
			t.Fatalf("at %v healed %d, want %d", step.at, got, step.want)
		}
	}
	if len(c.p.Effects) != 1 || c.p.Effects[0].Ticks != 0 {
		t.Fatalf("effects %+v", c.p.Effects)
	}
	c.tick(land + 24*time.Second)
	if len(c.p.Effects) != 0 {
		t.Errorf("not worn off at 24 s: %+v", c.p.Effects)
	}
}

// A weaker heal over a stronger one does nothing.
func TestHoTWeakerOverStrongerDoesNothing(t *testing.T) {
	c := newCaster(t)
	c.p.HP, c.p.MaxHP = 100, 2000
	strong := &ActiveEffect{SpellID: 902, Name: "Big", HPTick: 80, Ticks: 3, HoTSlot: 1,
		Until: c.at(20 * time.Second), NextTick: c.at(5 * time.Second)}
	c.p.Effects = []*ActiveEffect{strong}
	c.w.StartCast(c.sess, hotSpell(903, 30, "Small"), c.me, c.at(0))
	c.tick(3400 * time.Millisecond)
	if c.p.HP != 100 || len(c.p.Effects) != 1 || c.p.Effects[0] != strong {
		t.Fatalf("HP %d, effects %+v", c.p.HP, c.p.Effects)
	}
	c.tick(5 * time.Second) // the stronger one's own tick goes on
	if c.p.HP != 180 {
		t.Errorf("HP %d after the stronger one's tick, want 180", c.p.HP)
	}
}

// A stronger heal over a weaker one of its slot with ticks left: none at once,
// the next regular tick is the stronger's, and it has all four; the weaker stays
// on, held (Heirloom petition 2756), and ends with its time unticked.
func TestHoTStrongerOverWeakerTakesItsNextTick(t *testing.T) {
	c := newCaster(t)
	c.p.HP, c.p.MaxHP = 100, 2000
	c.w.regenAt = c.at(-1 * time.Second) // regular ticks at 5, 11, 17, 23, 29 s
	weak := &ActiveEffect{SpellID: 904, Name: "Small", HPTick: 30, Ticks: 2, HoTSlot: 1,
		Until: c.at(15 * time.Second), NextTick: c.at(5 * time.Second)}
	c.p.Effects = []*ActiveEffect{weak}
	c.p.Buffs = []BuffSlot{{Name: "Small"}}
	c.w.StartCast(c.sess, hotSpell(905, 70, "Big"), c.me, c.at(0))
	last := c.p.HP
	if got := c.healed(3400*time.Millisecond, &last); got != 0 {
		t.Fatalf("healed %d at the landing, want none", got)
	}
	if len(c.p.Effects) != 2 || c.p.Effects[0] != weak || c.p.Effects[1].SpellID != 905 || len(c.p.Buffs) != 2 {
		t.Fatalf("effects %+v, buffs %+v; want the weaker kept and the stronger on", c.p.Effects, c.p.Buffs)
	}
	for _, step := range []struct {
		at   time.Duration
		want int
	}{
		{5 * time.Second, 70}, {11 * time.Second, 70}, {17 * time.Second, 70}, {23 * time.Second, 70},
		{29 * time.Second, 0},
	} {
		if got := c.healed(step.at, &last); got != step.want {
			t.Fatalf("at %v healed %d, want %d", step.at, got, step.want)
		}
	}
}

// Without a regen tick yet the ticks keep the reference server's rhythm (six seconds
// from the landing), and a recast of the same heal replaces it with no tick
// at once.
func TestHoTRecastReplacesWithoutATickAtOnce(t *testing.T) {
	c := newCaster(t)
	c.p.HP, c.p.MaxHP = 100, 2000
	sp := hotSpell(906, 30, "Mending")
	c.w.StartCast(c.sess, sp, c.me, c.at(0))
	last := c.p.HP
	if got := c.healed(3400*time.Millisecond, &last); got != 30 {
		t.Fatalf("first landing healed %d", got)
	}
	c.w.StartCast(c.sess, sp, c.me, c.at(4*time.Second))
	if got := c.healed(7400*time.Millisecond, &last); got != 0 {
		t.Fatalf("the recast's landing healed %d, want none", got)
	}
	if got := c.healed(9400*time.Millisecond, &last); got != 30 {
		t.Fatalf("the next tick healed %d", got)
	}
	if e := c.p.Effects; len(e) != 1 || e[0].Ticks != 3 {
		t.Fatalf("effects %+v, want the recast with three ticks left", e)
	}
}

// A heal over time's ticks left are kept over a logout.
func TestHoTTicksAreKept(t *testing.T) {
	c := newCaster(t)
	c.p.Effects = []*ActiveEffect{{SpellID: 907, Name: "Mending", HPTick: 30, Ticks: 2,
		Until: c.at(20 * time.Second), NextTick: c.at(5 * time.Second)}}
	rows, _ := c.w.SavedEffects(c.p.ServerID, c.at(0))
	c.p.Effects, c.p.Buffs = nil, nil
	if n := c.w.RestoreEffects(c.sess, rows, c.at(time.Minute)); n != 1 || c.p.Effects[0].Ticks != 2 {
		t.Fatalf("restored %d: %+v", n, c.p.Effects)
	}
}

// Courage on a player at full health: the maximum rises by 40 and so do its
// hit points (the heal lands after the raise), for 30 minutes.
func TestCourageHealsWhatItRaises(t *testing.T) {
	c := newCaster(t)
	c.p.HP = c.p.MaxHPNow()
	before := c.p.HP
	sp := strike()
	sp.SpellID, sp.Name = 237, "Courage"
	sp.Def = ParseSpellNamed("Courage", "Target, Increase Maximum HP by 40, Increase AC by 40", "")
	c.land(t, sp, c.me, 0)
	if c.p.MaxHPNow() != before+40 || c.p.HP != before+40 || c.p.Mods.AC != 40 {
		t.Fatalf("max %d, HP %d, AC mod %d; want max and HP %d", c.p.MaxHPNow(), c.p.HP, c.p.Mods.AC, before+40)
	}
	if e := c.p.Effects; len(e) != 1 || !e[0].Until.Equal(c.at(2*time.Second+castLand+30*time.Minute)) {
		t.Fatalf("effects %+v", e)
	}
}

// The regen tick late (Heirloom petition 2221, Marr's Blessing: "double tick
// a lot ... stop ticking a while before it wears off"): it falls every 60th
// world tick, here 6.3 s apart as when world ticks run long, and a heal
// over time's tick due just before it was set from the regenAt before it.
// Every tick at least half a tick after the last, all of them landed, the
// last within a tick of the end. The control: the old rule (next from the
// late regenAt alone) ticks twice within a second.
func TestHoTNoDoubleTickWhenTheRegenTickIsLate(t *testing.T) {
	c := newCaster(t)
	c.p.HP, c.p.MaxHP = 100, 100000
	sp := hotSpell(904, 30, "Blessing")
	sp.Def = ParseSpellText("Target, Increase HP per tic by 30, 2min")
	land := 2*time.Second + castLand
	c.w.regenAt = c.at(land - 2*time.Second)
	if !c.w.StartCast(c.sess, sp, c.me, c.at(0)) {
		t.Fatal("not begun")
	}
	last := c.p.HP
	var heals []time.Duration
	nextRegen := land + 4*time.Second + 300*time.Millisecond // 6.3 s after the last
	for at := 100 * time.Millisecond; at <= land+130*time.Second; at += 100 * time.Millisecond {
		if got := c.healed(at, &last); got > 0 {
			for ; got > 0; got -= 30 {
				heals = append(heals, at)
			}
		}
		if at >= nextRegen { // regenSystem runs after effectSystem
			c.w.regenAt = c.at(at)
			nextRegen = at + 6300*time.Millisecond
		}
	}
	if len(heals) != 20 {
		t.Errorf("%d ticks, want 20: %v", len(heals), heals)
	}
	for i := 1; i < len(heals); i++ {
		if gap := heals[i] - heals[i-1]; gap < 3*time.Second {
			t.Fatalf("ticks %d and %d %v apart: %v", i-1, i, gap, heals)
		}
	}
	if end := land + 2*time.Minute; len(heals) > 0 && heals[len(heals)-1] < end-RegenInterval-time.Second {
		t.Errorf("the last tick at %v, the heal ends at %v", heals[len(heals)-1], end)
	}
}

// Heirloom petition 2756: a weaker heal held under a stronger of its slot ticks
// again once the stronger ends, for what is left of its time; a heal of another
// slot (a group's beside a single target's) ticks beside it all along.
func TestHoTHeldUnderAStrongerComesBack(t *testing.T) {
	c := newCaster(t)
	c.p.HP, c.p.MaxHP = 100, 5000
	c.w.regenAt = c.at(-1 * time.Second) // regular ticks at 5, 11, 17, 23, 29, 35 s
	weak := &ActiveEffect{SpellID: 911, Name: "Long", HPTick: 30, HoTSlot: 1,
		Until: c.at(38 * time.Second), NextTick: c.at(5 * time.Second)}
	group := &ActiveEffect{SpellID: 912, Name: "Group", HPTick: 10, HoTSlot: 3,
		Until: c.at(38 * time.Second), NextTick: c.at(5 * time.Second)}
	c.p.Effects = []*ActiveEffect{weak, group}
	c.p.Buffs = []BuffSlot{{Name: "Long"}, {Name: "Group"}}
	c.w.StartCast(c.sess, hotSpell(913, 70, "Big"), c.me, c.at(0))
	last := c.p.HP
	if got := c.healed(3400*time.Millisecond, &last); got != 0 {
		t.Fatalf("healed %d at the landing, want none (over a heal of its slot)", got)
	}
	if len(c.p.Effects) != 3 {
		t.Fatalf("effects %+v, want all three on", c.p.Effects)
	}
	for _, step := range []struct {
		at   time.Duration
		want int
	}{
		{5 * time.Second, 80}, {11 * time.Second, 80}, {17 * time.Second, 80}, {23 * time.Second, 80}, // Big + Group
		{29 * time.Second, 40}, {35 * time.Second, 40}, // Big over: Long back, Group on
		{41 * time.Second, 0},
	} {
		if got := c.healed(step.at, &last); got != step.want {
			t.Fatalf("at %v healed %d, want %d", step.at, got, step.want)
		}
	}
}

// A heal's slot is the workbook's stack type, else its scope's; it is kept over
// a logout.
func TestHoTSlotOfASpellAndKept(t *testing.T) {
	single := minorHeal()
	group := minorHeal()
	group.Scope = 2
	wb := minorHeal()
	wb.Def.Workbook, wb.Def.Stack = true, 760121
	if a, b, w := hotSlot(&single), hotSlot(&group), hotSlot(&wb); a != 1 || b != 3 || w != 760121 {
		t.Fatalf("slots %d %d %d, want 1 3 760121", a, b, w)
	}
	c := newCaster(t)
	c.p.Effects = []*ActiveEffect{{SpellID: 914, Name: "Group", HPTick: 30, HoTSlot: 3,
		Until: c.at(20 * time.Second), NextTick: c.at(5 * time.Second)}}
	rows, _ := c.w.SavedEffects(c.p.ServerID, c.at(0))
	c.p.Effects, c.p.Buffs = nil, nil
	if n := c.w.RestoreEffects(c.sess, rows, c.at(time.Minute)); n != 1 || c.p.Effects[0].HoTSlot != 3 {
		t.Fatalf("restored %d: %+v", n, c.p.Effects)
	}
}

// wbHotSpell is hotSpell read from the workbook, as the live game's heals are
// (Light Healing, Healing); its first tick lands once, as a line's (jibrish,
// 2026-12-08; the legend's "HoT and PoT tick twice on first effect" had landed
// it twice).
func wbHotSpell(t *testing.T, id, perTick int, name string) CastSpell {
	t.Helper()
	sp := hotSpell(id, perTick, name)
	d, err := ParseSpellJSON(name, "", `{"v":1,"scope":"target","target_type":"Friendly","harmful":false,"duration_s":24,"stack":1,"level":12,"min_level":1,`+
		`"sheet_type":"Dmg/Heal","effects":[{"id":"0226","type":"Dmg/Heal","kind":"hp_tick","amount":`+itoaPad(perTick)+`}]}`)
	if err != nil {
		t.Fatal(err)
	}
	sp.Def = d
	return sp
}

// Live petition 5643 ("all healers heals stack with each other"): a druid's
// and a shaman's heal over time, one landing over the other's, healed more
// than the stronger alone. One landing over a heal ticking in its slot ticks at
// the old one's next regular tick, and that tick had landed twice, so every
// heal cast over another (or a recast) added a whole tick: two healers taking
// turns healed half again as much as one. Only the stronger counts, its first
// tick once.
func TestHoTOverAnotherNeverTicksTwice(t *testing.T) {
	c := newCaster(t)
	c.p.HP, c.p.MaxHP = 100, 5000
	land := 2*time.Second + castLand
	c.w.regenAt = c.at(land - 2*time.Second) // regular ticks at land+4, +10, +16, +22
	if !c.w.StartCast(c.sess, wbHotSpell(t, 921, 30, "Light Mending"), c.me, c.at(0)) {
		t.Fatal("not begun")
	}
	last := c.p.HP
	if got := c.healed(land, &last); got != 30 {
		t.Fatalf("healed %d at the first landing, want 30 (its first tick, once)", got)
	}
	// the other healer's stronger heal, begun at the first's landing, lands
	// 2.5 s later, before the next regular tick
	if !c.w.StartCast(c.sess, wbHotSpell(t, 922, 70, "Mending"), c.me, c.at(land)) {
		t.Fatal("second not begun")
	}
	if got := c.healed(2*land, &last); got != 0 {
		t.Fatalf("healed %d at the second landing, want none (over a heal of its slot)", got)
	}
	for _, step := range []struct {
		at   time.Duration
		want int
	}{
		{land + 4*time.Second, 70}, // the stronger's first: once, not twice
		{land + 10*time.Second, 70}, {land + 16*time.Second, 70}, {land + 22*time.Second, 70},
	} {
		if got := c.healed(step.at, &last); got != step.want {
			t.Fatalf("at %v healed %d, want %d", step.at, got, step.want)
		}
	}
}

// Live petition 5964 (jibrish, 2026-12-08): "if a player happens to land the
// first heal of a heal over time on the target right before the regular tick
// time or on top of it, in which case you see a 'double tick' but in reality
// its the normal progression of the tick heal per tick". A heal landing 1 s
// before the regular tick: its first tick at once, its second at that regular
// tick, then every regular tick, four in all; one landing on the regular tick:
// at once, then six seconds on. Negative control: before, the regular tick 1 s
// after the landing was skipped (no tick within half a tick of the last), the
// second tick 7 s after the landing.
func TestHoTLandingJustBeforeTheRegularTick(t *testing.T) {
	for _, tc := range []struct {
		name   string
		before time.Duration // from the landing to the next regular tick
	}{
		{"1 s before the regular tick", time.Second},
		{"on the regular tick", RegenInterval},
	} {
		c := newCaster(t)
		c.p.HP, c.p.MaxHP = 100, 2000
		land := 2*time.Second + castLand
		c.w.regenAt = c.at(land + tc.before - RegenInterval)
		if !c.w.StartCast(c.sess, hotSpell(941, 30, "Mending"), c.me, c.at(0)) {
			t.Fatal("not begun")
		}
		last := c.p.HP
		second := land + tc.before
		for _, step := range []struct {
			at   time.Duration
			want int
		}{
			{land, 30},                     // at once
			{second - time.Millisecond, 0}, // nothing between
			{second, 30},                   // the regular tick, however near
			{second + 6*time.Second, 30},   // every regular tick
			{second + 12*time.Second, 30},  // the fourth
			{second + 18*time.Second, 0},   // none after: four in all
			{land + 24*time.Second, 0},     // and none at the end
		} {
			if got := c.healed(step.at, &last); got != step.want {
				t.Fatalf("%s: at %v healed %d, want %d", tc.name, step.at, got, step.want)
			}
		}
	}
}

// Live petition 5964 (jibrish, 2026-12-08: "IF not Healing over time effect
// (casted) on a character, the first tick of a heal hits instantly"): a bard's
// Celebration of Health, its own slot (hotOwnSlots), landing on a player who
// has a cleric's heal over time ticking lands no tick at once; its first tick
// is the next regular tick, beside the cleric's, then they tick together.
// Negative control: before, a heal of another slot ticked at once.
func TestHoTOverAnotherSlotHasNoTickAtOnce(t *testing.T) {
	c := newCaster(t)
	c.p.HP, c.p.MaxHP = 100, 5000
	c.w.regenAt = c.at(-1 * time.Second) // regular ticks at 5, 11, 17, 23 s
	cleric := &ActiveEffect{SpellID: 951, Name: "Cleric Mending", HPTick: 50, Ticks: 4, HoTSlot: 1,
		Until: c.at(24 * time.Second), NextTick: c.at(5 * time.Second)}
	c.p.Effects = []*ActiveEffect{cleric}
	c.p.Buffs = []BuffSlot{{Name: "Cleric Mending"}}
	if !c.w.StartCast(c.sess, hotSpell(166, 30, "Celebration of Health"), c.me, c.at(0)) {
		t.Fatal("not begun")
	}
	last := c.p.HP
	if got := c.healed(3400*time.Millisecond, &last); got != 0 {
		t.Fatalf("healed %d at the song's landing, want none (a heal over time is on)", got)
	}
	if len(c.p.Effects) != 2 || c.p.Effects[1].HoTSlot != hotBardSlot {
		t.Fatalf("effects %+v, want the cleric's and the song in the bard's slot", c.p.Effects)
	}
	for _, step := range []struct {
		at   time.Duration
		want int
	}{
		{5 * time.Second, 80}, {11 * time.Second, 80}, {17 * time.Second, 80}, {23 * time.Second, 80}, // both, once each
		{29 * time.Second, 0},
	} {
		if got := c.healed(step.at, &last); got != step.want {
			t.Fatalf("at %v healed %d, want %d", step.at, got, step.want)
		}
	}
}

// Live petition 5964 (its log: a bard "healed Clay Golem for 382", a 191 tick):
// a workbook heal over time landing on a pet with none on ticks once at once,
// as on a player. Negative control: before, the pet's first tick was the
// workbook's two in one figure.
func TestAPetsWorkbookHoTFirstTickOnce(t *testing.T) {
	r := newTagRig(t)
	song := wbSpell(166, 23, 1, "Celebration of Health", `{"v":1,"scope":"target","target_type":"Friendly","duration_s":120,
		"effects":[{"kind":"hp_tick","amount":191}]}`)
	r.pet.MaxHP, r.pet.HP = 5000, 100
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.w.landOnPetLocked(&castState{spell: song, caster: r.p.ServerID, targets: []EntityID{r.pet.ServerID}}, r.p, r.sess, r.pet, r.t0)
	r.w.petEffectsLocked(r.ps, r.t0)
	if r.pet.HP != 100+191 {
		t.Fatalf("the pet's first tick: HP %d, want %d (one tick of 191)", r.pet.HP, 100+191)
	}
	r.w.petEffectsLocked(r.ps, r.t0.Add(effectTick))
	if r.pet.HP != 100+2*191 {
		t.Errorf("the pet's second tick: HP %d, want %d", r.pet.HP, 100+2*191)
	}
}
