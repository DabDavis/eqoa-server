package entity

import (
	"math/rand"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/incomingmitigation"
)

// withK1000 runs the rest of the test under K1000 and puts the built-in back.
func withK1000(t *testing.T) {
	t.Helper()
	if err := SetNPCMeleeMitigation(NPCMeleeMitigationK1000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { npcMeleeK1000.Store(false) })
}

// k1000Rig is a creature beside a player, a con table that cuts a lower
// creature's hits, and one swing's damage.
func k1000Rig(t *testing.T) (r *templateRig, npc *NPC, p *Player, swing func() int) {
	t.Helper()
	r = newTemplateRig(t)
	npc = r.npc("Gnoll Guard")
	npc.Name = "Toy Golem"
	p, _ = r.player("Hero", npc.X+1, npc.Z)
	p.AC, p.Agi = 0, 0
	fixDice(t)
	return r, npc, p, func() int {
		p.HP, p.MaxHP = 10_000_000, 10_000_000
		r.w.mu.Lock()
		defer r.w.mu.Unlock()
		r.w.npcAttackPlayer(npc, p.ServerID, time.Now())
		return 10_000_000 - p.HP
	}
}

func setLevels(p *Player, npc *NPC, pl, nl int) { p.Level, npc.Level = pl, nl }

// With the built-in in force nothing moves, whatever was in force before:
// the same seed lands the same hits after a switch to K1000 and back.
func TestK1000SwitchesBackToTheSameHits(t *testing.T) {
	r, npc, p, swing := k1000Rig(t)
	old := meleeIntn
	t.Cleanup(func() { meleeIntn = old })
	run := func() (out []int) {
		meleeIntn = rand.New(rand.NewSource(7)).Intn
		for _, l := range [][2]int{{60, 64}, {60, 60}, {60, 55}, {20, 24}} {
			setLevels(p, npc, l[0], l[1])
			for _, ac := range []int{0, 300, 900} {
				p.AC = ac
				for range 10 {
					out = append(out, swing())
				}
			}
		}
		return out
	}
	was := run()
	if err := r.w.SetNPCMeleeMitigation(NPCMeleeMitigationK1000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { npcMeleeK1000.Store(false) })
	k := run()
	if err := r.w.SetNPCMeleeMitigation(NPCMeleeMitigationBuiltin); err != nil {
		t.Fatal(err)
	}
	back := run()
	moved := false
	for i := range was {
		if was[i] != back[i] {
			t.Fatalf("hit %d: %d, was %d", i, back[i], was[i])
		}
		moved = moved || k[i] != was[i]
	}
	if !moved {
		t.Error("K1000 changed no hit: the switch reaches nothing")
	}
}

// Under K1000 a hit is the hit on no AC times the kit's multiplier, once, with
// the built-in figure and with the operator's formula live alike. The formula
// is told no AC.
func TestK1000TakesArmourAndLevelOnce(t *testing.T) {
	r, npc, p, swing := k1000Rig(t)
	withK1000(t)
	for _, f := range []string{"", "base * 3", "1000 - d_ac"} {
		if f != "" {
			writeFormulas(t, r.w, "formulas:\n  npc_melee: '"+f+"'\n")
			r.w.SetDamageFormulaMode(FormulaLive)
		}
		for _, l := range [][2]int{{60, 64}, {60, 60}, {60, 58}, {60, 54}, {60, 50}, {60, 20}} {
			setLevels(p, npc, l[0], l[1])
			// what the hit is before the layer: a boss's share on no AC is 1
			p.AC = 0
			npc.listedRaidBoss = true
			bare := swing()
			npc.listedRaidBoss = false
			for _, ac := range []int{0, 500, 1000, 4000, 7000, 10500, 20000, -500} {
				p.AC = ac
				want := k1000Out(bare, incomingmitigation.Multiplier(p.StatNow(StatAC), l[0], l[1], true))
				if got := swing(); got != want {
					t.Errorf("%q, player %d creature %d AC %d: %d, want %d of %d", f, l[0], l[1], ac, got, want, bare)
				}
				npc.listedRaidBoss = true
				want = k1000Out(bare, incomingmitigation.ArmorMultiplier(p.StatNow(StatAC)))
				if got := swing(); got != want {
					t.Errorf("%q, a raid boss, player %d creature %d AC %d: %d, want %d", f, l[0], l[1], ac, got, want)
				}
				npc.listedRaidBoss = false
			}
		}
		if f == "1000 - d_ac" {
			setLevels(p, npc, 60, 60)
			p.AC = 1000
			if got := swing(); got != 500 {
				t.Errorf("a formula reading d_ac: %d, want 500 (its AC is the layer's)", got)
			}
		}
	}
}

// The con's share below even gives way to K1000's level; above even it stays.
func TestK1000ReplacesTheConBelowEven(t *testing.T) {
	r, npc, p, _ := k1000Rig(t)
	at := func(pl, nl int) int { setLevels(p, npc, pl, nl); return r.w.npcHitPlayerLocked(npc, p, 1000) }
	r.w.balance = NewBalance(nil, []database.BalanceCon{{Diff: -3, DamagePct: 70, TakenPct: 100}, {Diff: 0, DamagePct: 100, TakenPct: 100}, {Diff: 3, DamagePct: 136, TakenPct: 100}})
	low, high := at(60, 57), at(60, 63)
	withK1000(t)
	even := at(57, 57)
	if got := at(60, 57); got == low || got != even {
		t.Errorf("three below: %d (built-in %d), want the even hit's %d", got, low, even)
	}
	if got := at(60, 63); got != high {
		t.Errorf("three above: %d, was %d", got, high)
	}
}

// A dummy's, a fixed melee and a pet's go by nothing of it; a template's least
// hit still stands.
func TestK1000LeavesTheRest(t *testing.T) {
	_, npc, p, swing := k1000Rig(t)
	setLevels(p, npc, 60, 50)
	p.AC = 2000
	type c struct {
		name string
		set  func()
	}
	reset := func() { npc.tmpl, npc.Dummy, npc.Owner = nil, NotDummy, 0 }
	for _, x := range []c{
		{"a dummy", func() { npc.Dummy = TrainingDummy }},
		{"a fixed melee", func() {
			npc.tmpl = &ClassTemplate{ClassTemplate: database.ClassTemplate{MeleePct: 100, MeleeFixed: 250}}
		}},
		{"a fixed melee with a least", func() {
			npc.tmpl = &ClassTemplate{ClassTemplate: database.ClassTemplate{MeleePct: 100, MeleeFixed: 250, MeleeMin: 200}}
		}},
	} {
		reset()
		x.set()
		npcMeleeK1000.Store(false)
		was := swing()
		npcMeleeK1000.Store(true)
		if got := swing(); got != was {
			t.Errorf("%s: %d, was %d", x.name, got, was)
		}
	}
	t.Cleanup(func() { npcMeleeK1000.Store(false) })
	reset()
	npc.Owner = 99
	if npc.k1000Melee() {
		t.Error("a pet's melee goes by K1000")
	}
	reset()
	npc.tmpl = &ClassTemplate{ClassTemplate: database.ClassTemplate{MeleePct: 100, MeleeMin: 777}}
	if got := swing(); got != 777 {
		t.Errorf("the least hit is 777, landed %d", got)
	}
	if npcMeleeRollFor(npc, p).ACSlope == 0 {
		t.Error("a merc's or a pet's roll lost its AC slope")
	}
}

// In shadow the built-in figure lands through the layer, and the formula's is
// recorded as it would land.
func TestK1000InShadow(t *testing.T) {
	r, npc, p, swing := k1000Rig(t)
	withK1000(t)
	setLevels(p, npc, 60, 60)
	p.AC = 0
	bare := swing()
	writeFormulas(t, r.w, "formulas:\n  npc_melee: '1000 - d_ac'\n")
	path := shadowOn(t, r.w, 0)
	p.AC = 1000
	if got := swing(); got != k1000Out(bare, 0.5) {
		t.Errorf("landed %d of %d", got, bare)
	}
	rec := readShadow(t, r.w, path)[0]
	if rec.FormulaAfter != 500 || rec.BuiltinAfter != k1000Out(bare, 0.5) || rec.Mitigated != 0 {
		t.Errorf("the line: %+v", rec)
	}
}

// The stats window's range is the hits'.
func TestK1000StatsAreTheHits(t *testing.T) {
	withK1000(t)
	p := &Player{Level: 60, AC: 1000}
	foe := &NPC{Level: 60}
	_, _, _, _, lo, hi := playerFigures(p)
	share := k1000Share(foe, foe, p)
	if a, b := k1000Out(npcMeleeOn(foe, p, lowDraw), share), k1000Out(npcMeleeOn(foe, p, highDraw), share); a != lo || b != hi {
		t.Errorf("the stats say %d-%d, the hits are %d-%d", lo, hi, a, b)
	}
}

func TestK1000RefusesUnknownNames(t *testing.T) {
	withK1000(t)
	for _, bad := range []string{"", "K1000", "off"} {
		if SetNPCMeleeMitigation(bad) == nil {
			t.Errorf("%q was taken", bad)
		}
	}
	if NPCMeleeMitigation() != NPCMeleeMitigationK1000 {
		t.Error("a refusal changed it")
	}
}
