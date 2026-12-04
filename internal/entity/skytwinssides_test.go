package entity

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// skyTwinsHalvesRig is a raid of one before the twins' 75%, with the sign for
// marks and a rampage of their own whose clock never comes: only a home twin's
// pulse uses it.
type skyTwinsHalvesRig struct {
	*dungeonsRig
	t   *testing.T
	in  *dungeonInst
	f   *skyTwinsFight
	tw  [2]*NPC
	now time.Time
}

func newSkyTwinsHalves(t *testing.T) *skyTwinsHalvesRig {
	t.Helper()
	r := newSkyTwins(t, 1)
	skyTwinsTestSign(r.w)
	in := enterSkyTwinsFresh(t, r, 0)
	h := &skyTwinsHalvesRig{dungeonsRig: r, t: t, in: in, f: in.skyTwins, now: r.now}
	for i := range 2 {
		h.tw[i] = r.w.skyTwinLocked(h.f, i)
		h.tw[i].tmpl.areaRampage = &database.TemplateAbility{Kind: database.AbilityRampage, Every: 100000, First: 100000, Radius: 10, DamagePct: 100}
	}
	r.w.updateAggro(h.tw[0], r.ps[0].ServerID, 10)
	r.w.updateAggro(h.tw[1], r.ps[0].ServerID, 10)
	return h
}

// run steps the fight for d, a tick each 100 ms.
func (h *skyTwinsHalvesRig) run(d time.Duration) {
	for end := h.now.Add(d); h.now.Before(end); {
		h.now = h.now.Add(100 * time.Millisecond)
		h.w.encounterSystem(h.now)
	}
}

// hit lands n of class on twin i, as a hit does, and reports what it took.
func (h *skyTwinsHalvesRig) hit(i, n int, class hitClass) int {
	took := h.w.npcTakesAsLocked(h.tw[i], n, h.now, class)
	h.tw[i].HP = max(0, h.tw[i].HP-took)
	return took
}

// sideMarks is how many of the sides' marks stand.
func (h *skyTwinsHalvesRig) sideMarks() (red, blue int) {
	for _, n := range h.w.NPCs {
		if n.Temporary && n.Instance == h.in.id && n.ModelID == 0 {
			switch n.Name {
			case "Red Side":
				red++
			case "Blue Side":
				blue++
			}
		}
	}
	return red, blue
}

// told reports whether chat has said a line with all of words since the last look.
func (h *skyTwinsHalvesRig) told(words ...string) bool {
	for _, line := range skyTwinsChat(h.t, h.ss[0]) {
		if !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(line, w) }) {
			return true
		}
	}
	return false
}

// home brings twin i to its 75% and home.
func (h *skyTwinsHalvesRig) home(i int) {
	h.t.Helper()
	n := h.tw[i]
	n.HP = skyTwinsGateHP(n)
	h.run(time.Second)
	if h.f.phase.stage[i] != twinHome {
		h.t.Fatalf("%s is at stage %d, not home", n.Name, h.f.phase.stage[i])
	}
}

// At its 75% a twin takes no more, turns immune, runs home and pulses its ring
// there, on whoever stands in it; the other fights on, and no idle reset comes.
func TestSkyTwinsRunHomeAt75(t *testing.T) {
	h := newSkyTwinsHalves(t)
	w, talon, bulwark, p := h.w, h.tw[0], h.tw[1], h.ps[0]
	x, z := talon.X, talon.Z
	w.SpatialIndex.Update(talon.ServerID, talon.X, talon.Z, talon.X+12, talon.Z)
	talon.X += 12
	h.run(time.Second)
	skyTwinsChat(t, h.ss[0])

	if got := h.hit(0, 1_000_000, hitSpell); got != 2500 || talon.HP != 7500 {
		t.Fatalf("a hit past 75%% took %d to HP %d, want 2500 to 7500", got, talon.HP)
	}
	h.run(100 * time.Millisecond)
	if h.f.phase.stage[0] != twinRuns || !h.told("down to 75%", "immune") {
		t.Fatalf("Talon at 75%% is at stage %d", h.f.phase.stage[0])
	}
	if got := h.hit(0, 100, hitMelee); got != 0 {
		t.Fatalf("Talon on its way home took %d", got)
	}
	if !talon.skyTwinsHolds() || bulwark.skyTwinsHolds() {
		t.Fatal("the twin going home does not hold its fight, or the other does")
	}
	if got := h.hit(1, 100, hitMelee); got == 0 {
		t.Fatal("Bulwark stopped taking hits")
	}
	h.run(10 * time.Second)
	if h.f.phase.stage[0] != twinHome || talon.X != x || talon.Z != z {
		t.Fatalf("Talon is at stage %d at (%v, %v), not home at (%v, %v)", h.f.phase.stage[0], talon.X, talon.Z, x, z)
	}
	if !h.f.active || h.f.evaded {
		t.Fatal("the fight reset while a twin was home")
	}

	// its pulses: a ring of marks, then a hit on whoever is in it, again and again
	skyTwinsStep(w, p, talon.X+4, talon.Y, talon.Z)
	before, pulses := p.HP, 0
	for range 3 {
		h.run(skyTwinsRampageWarn + skyTwinsPulseRest)
		if p.HP < before {
			pulses++
		}
		p.HP = p.MaxHP
		before = p.HP
	}
	if pulses < 2 {
		t.Fatalf("%d pulses hit the raider standing in the ring in %v", pulses, 3*(skyTwinsRampageWarn+skyTwinsPulseRest))
	}
	if h.f.phase.sides {
		t.Fatal("the sides came with one twin still fighting")
	}
}

// Both twins home: the isle splits, both pulse, and 10 s later both come back,
// no longer immune; then a twin on red takes melee 25% more and spells 90%
// less, on blue the other way round.
func TestSkyTwinsSidesAfterBothHome(t *testing.T) {
	h := newSkyTwinsHalves(t)
	w, talon, bulwark := h.w, h.tw[0], h.tw[1]
	h.home(0)
	if red, blue := h.sideMarks(); h.f.phase.sides || red+blue != 0 {
		t.Fatal("the sides came before the second twin's 75%")
	}
	h.home(1)
	if !h.f.phase.sides || !h.told("RED") || h.f.phase.wake.IsZero() {
		t.Fatal("the isle did not split with both twins home")
	}
	if red, blue := h.sideMarks(); red != skyTwinsSideMarks || blue != skyTwinsSideMarks {
		t.Fatalf("%d red and %d blue marks, want %d each", red, blue, skyTwinsSideMarks)
	}
	ph := &h.f.phase
	if ph.sideOf(talon.X, talon.Z) != sideRed || ph.sideOf(bulwark.X, bulwark.Z) != sideBlue {
		t.Fatal("the twins' own spawns are not on red and blue")
	}
	wake := ph.wake
	h.run(wake.Sub(h.now) - 100*time.Millisecond)
	if !talon.skyTwinsHolds() || !bulwark.skyTwinsHolds() || h.hit(0, 100, hitMelee) != 0 {
		t.Fatal("a twin came back before its 10 s")
	}
	h.run(200 * time.Millisecond)
	if talon.skyTwinsHolds() || bulwark.skyTwinsHolds() || ph.stage != [2]skyTwinStage{twinBack, twinBack} || !h.told("return") {
		t.Fatalf("the twins did not come back: %v", ph.stage)
	}
	for i := range 2 {
		if len(ph.pulse[i].marks) != 0 {
			t.Errorf("twin %d's ring still stands", i)
		}
	}

	// each side's shares, both ways round, with the distance bonus beside them
	const hit = 1_000_000
	check := func(name string, i int, class hitClass, share float64) {
		t.Helper()
		n := h.tw[i]
		n.HP = n.MaxHP
		want := int(math.Round(hit * (1 + w.skyTwinsProximityLocked(n)) * share))
		if got := w.npcTakesAsLocked(n, hit, h.now, class); got != want {
			t.Errorf("%s: %s takes %d, want %d", name, n.Name, got, want)
		}
	}
	check("Talon on red, melee", 0, hitMelee, 1.25)
	check("Talon on red, a spell", 0, hitSpell, 0.10)
	check("Bulwark on blue, melee", 1, hitMelee, 0.10)
	check("Bulwark on blue, a spell", 1, hitSpell, 1.25)
	ax, az, bx, bz := talon.X, talon.Z, bulwark.X, bulwark.Z
	h.move(0, bx, bz)
	h.move(1, ax, az)
	check("Talon on blue, melee", 0, hitMelee, 0.10)
	check("Talon on blue, a spell", 0, hitSpell, 1.25)
	check("Bulwark on red, melee", 1, hitMelee, 1.25)
	check("Bulwark on red, a spell", 1, hitSpell, 0.10)
}

func (h *skyTwinsHalvesRig) move(i int, x, z float32) {
	n := h.tw[i]
	h.w.SpatialIndex.Update(n.ServerID, n.X, n.Z, x, z)
	n.X, n.Z = x, z
}

// The stacks' tick: one each on its own colour, two each sharing one, none
// once moved to the other, and no more than 9; each 10% less of every hit.
func TestSkyTwinsStacks(t *testing.T) {
	h := newSkyTwinsHalves(t)
	w, talon, bulwark := h.w, h.tw[0], h.tw[1]
	h.home(0)
	h.home(1)
	h.run(skyTwinsWake + 100*time.Millisecond)
	ph := &h.f.phase
	red := [2]float32{talon.X, talon.Z}
	blue := [2]float32{bulwark.X, bulwark.Z}
	tick := func(want [2]int, says ...string) {
		t.Helper()
		for i := range 2 {
			h.tw[i].CurrentEnemy = h.ps[0].ServerID // the run keeps them where the test put them
		}
		skyTwinsChat(t, h.ss[0])
		h.now = ph.nextStack
		w.skyTwinsStackTickLocked(h.in, h.f, h.now)
		if ph.stacks != want {
			t.Errorf("stacks %v, want %v", ph.stacks, want)
		}
		if len(says) > 0 && !h.told(says...) {
			t.Errorf("chat did not say %q", says)
		}
	}
	tick([2]int{1, 1}, "hardens on red: 1 stack, 10% less")
	// the owner's example: both swapped, both lose them; 30 s on, one each again
	h.move(0, blue[0], blue[1])
	h.move(1, red[0], red[1])
	tick([2]int{0, 0}, "was moved to blue")
	tick([2]int{1, 1})
	// both on red: twice as fast, until one goes back to blue
	h.move(1, red[0]+1, red[1])
	h.move(0, red[0], red[1])
	tick([2]int{0, 3}, "share a colour")
	tick([2]int{2, 5})
	tick([2]int{4, 7})
	tick([2]int{6, 9})
	tick([2]int{8, 9})
	tick([2]int{9, 9})
	// 9 stacks: a tenth of every hit, with the side's share
	n := talon
	n.HP = n.MaxHP
	want := int(math.Round(1_000_000 * (1 + w.skyTwinsProximityLocked(n)) * 1.25 * 0.10))
	if got := w.npcTakesAsLocked(n, 1_000_000, h.now, hitMelee); got != want {
		t.Errorf("Talon at 9 stacks on red takes %d of a melee hit, want %d", got, want)
	}
	h.move(0, blue[0], blue[1])
	tick([2]int{0, 9})
}

// A reset after the isle split puts the fight back at its start: no marks, no
// sides, the twins whole and fighting at their 75% again.
func TestSkyTwinsResetEndsTheHalves(t *testing.T) {
	h := newSkyTwinsHalves(t)
	h.home(0)
	h.home(1)
	h.ps[0].HP = 0
	h.run(100 * time.Millisecond)
	h.ps[0].HP = h.ps[0].MaxHP
	if h.f.phase.sides || h.f.phase.stage != [2]skyTwinStage{} {
		t.Fatalf("the reset left %+v", h.f.phase)
	}
	if red, blue := h.sideMarks(); red+blue != 0 {
		t.Fatalf("%d of the sides' marks left", red+blue)
	}
	for _, n := range h.w.NPCs {
		if n.Temporary && n.Instance == h.in.id && n.ModelID == 0 {
			t.Fatalf("a mark %q is left", n.Name)
		}
	}
	for i, n := range h.tw {
		if n = h.w.skyTwinLocked(h.f, i); n.HP != n.MaxHP || n.skyTwinsHolds() {
			t.Errorf("%s is at %d of %d, holding %v", n.Name, n.HP, n.MaxHP, n.skyTwinsHolds())
		}
	}
}

// Which side a hit is on: a weapon's, an ability's strike of pierce, slash,
// blunt or a bow's, a backstab of no resist are melee; a spell's, a proc's, a
// damage shield's, anything elemental are spells.
func TestSkyTwinsHitClasses(t *testing.T) {
	backstab := &CastSpell{Def: SpellDef{Backstab: true}}
	for _, tc := range []struct {
		name string
		kind numberKind
		fi   dmgIn
		want hitClass
	}{
		{"a fire spell", numberSpell, dmgIn{resist: StatFR}, hitSpell},
		{"a magic spell of no resist", numberSpell, dmgIn{}, hitSpell},
		{"a damage over time", numberDoT, dmgIn{resist: StatPR}, hitSpell},
		{"a slashing art", numberSpell, dmgIn{resist: StatSlash}, hitMelee},
		{"a piercing art", numberSpell, dmgIn{resist: StatPierce}, hitMelee},
		{"a crushing art", numberSpell, dmgIn{resist: StatBlunt}, hitMelee},
		{"a ranged art", numberSpell, dmgIn{resist: StatRanged}, hitMelee},
		{"a backstab of no resist", numberSpell, dmgIn{spell: backstab}, hitMelee},
		{"a bleed", numberDoT, dmgIn{resist: StatSlash}, hitMelee},
		{"a proc of slash", numberProc, dmgIn{resist: StatSlash}, hitSpell},
		{"a damage shield", numberShield, dmgIn{resist: StatFR}, hitSpell},
		{"a pet's slashing art", numberSpell | numberByPet, dmgIn{resist: StatSlash}, hitMelee},
	} {
		if got := spellHitClass(tc.kind, &tc.fi); got != tc.want {
			t.Errorf("%s: class %d, want %d", tc.name, got, tc.want)
		}
	}
	for kind, want := range map[numberKind]hitClass{numberMelee: hitMelee, numberMelee | numberByPet: hitMelee,
		numberMelee | numberByMerc: hitMelee, numberSpell: hitSpell, numberProc | numberByPet: hitSpell, 0: hitSpell} {
		if got := hitClassOf(kind); got != want {
			t.Errorf("kind %#x: class %d, want %d", kind, got, want)
		}
	}
}

// A raid that leaves both twins with no one to fight resets as before, though
// one is home: only the 10 s before their return holds a fight without foes.
// A twin a GM kills at home takes its ring with it.
func TestSkyTwinsHomeTwinStillResets(t *testing.T) {
	h := newSkyTwinsHalves(t)
	h.home(0)
	h.run(skyTwinsWarnFrom + 100*time.Millisecond)
	if len(h.f.phase.pulse[0].marks) != skyTwinsPulseMarks {
		t.Fatalf("Talon's ring has %d marks, want %d", len(h.f.phase.pulse[0].marks), skyTwinsPulseMarks)
	}
	for _, n := range h.tw {
		n.Threats, n.CurrentEnemy = nil, 0
	}
	h.run(skyTwinsIdleGrace + time.Second)
	if h.f.active || h.f.phase.stage[0] != twinFights {
		t.Fatalf("no reset with no one fighting: active %v, stage %v", h.f.active, h.f.phase.stage)
	}

	h = newSkyTwinsHalves(t)
	h.home(0)
	h.run(skyTwinsWarnFrom + 100*time.Millisecond)
	talon := h.tw[0]
	talon.HP = 0
	h.w.killNPC(talon)
	h.run(100 * time.Millisecond)
	if n := len(h.f.phase.pulse[0].marks); n != 0 {
		t.Fatalf("%d of the dead twin's ring marks stand", n)
	}
}

// A strike's resist puts it on melee's side, a pet's and a merc's as a player's.
func TestSkyTwinsResistClass(t *testing.T) {
	for st, want := range map[Stat]hitClass{StatPierce: hitMelee, StatSlash: hitMelee, StatBlunt: hitMelee, StatRanged: hitMelee,
		StatNone: hitSpell, StatFR: hitSpell, StatCR: hitSpell, StatPR: hitSpell, StatMind: hitSpell} {
		if got := resistClass(st); got != want {
			t.Errorf("resist %d: class %d, want %d", st, got, want)
		}
	}
}
