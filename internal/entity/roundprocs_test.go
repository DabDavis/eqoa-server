package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/session"
)

// roundprocs.go: a round's procs, every hit's, roll as the round begins (the
// owner, 2026-12-18: "the procs per round should all be calculated at the
// beginning of the round before quad damage").

// procCounter makes procIntn answer always and counts its rolls.
func procCounter(t *testing.T, answer int) *int {
	t.Helper()
	old := procIntn
	n := new(int)
	procIntn = func(int) int { *n++; return answer }
	t.Cleanup(func() { procIntn = old })
	return n
}

// roundProcFight is attack_test.go's fight with a weapon proc in each hand:
// the main hand's 140, the off hand's 77 (no other figure makes these), an
// Attack4 round (four hits: 0.5, 1, 1.7, 2.4 s).
func roundProcFight(t *testing.T) *fight {
	t.Helper()
	f := newFight(t)
	main, ok := WeaponProcOf(9001, "Selo's Jeweled Rapier", "")
	if !ok || main.Damage != 140 {
		t.Fatalf("the rapier's proc: %+v", main)
	}
	off := main
	off.Item, off.Damage, off.DamageTo = "Test Offhand", 77, 77
	f.p.Gear.MainProc, f.p.Gear.OffProc, f.p.Gear.OffArmed = &main, &off, true
	f.w.EngageAttack(f.sess, f.npcID, swing6s, f.t0)
	f.p.AutoAttack = true
	return f
}

// procFigures is the 140s and 77s among the figures, in order.
func procFigures(d [][3]int64) []int64 {
	var out []int64
	for _, x := range d {
		if x[1] == -140 || x[1] == -77 {
			out = append(out, x[1])
		}
	}
	return out
}

// A quad round with every proc made: its four hits' procs land as the round
// begins, before its first hit's damage, a hand's after a hand's (main, off,
// main, off); its hits then land their damage alone, rolling no proc. The
// next round does the same.
func TestARoundsProcsLandAtItsStart(t *testing.T) {
	rolls := procCounter(t, 0)
	f := roundProcFight(t)
	f.tick(250 * time.Millisecond) // the round begins (its button read)
	d := f.damage(t)
	if got := procFigures(d); len(d) != 4 || len(got) != 4 || got[0] != -140 || got[1] != -77 || got[2] != -140 || got[3] != -77 {
		t.Fatalf("as the round begins: figures %v, want the four hits' procs (main, off, main, off) and no melee", d)
	}
	hp := f.npc.HP
	if hp != f.npc.MaxHP-2*140-2*77 {
		t.Errorf("the creature's HP after the procs: %d, want %d", hp, f.npc.MaxHP-2*140-2*77)
	}
	before := *rolls
	for _, at := range []time.Duration{500, 1000, 1700, 2400} {
		f.tick(at * time.Millisecond)
	}
	d = f.damage(t)
	if len(d) != 8 || len(procFigures(d)) != 4 || *rolls != before {
		t.Errorf("after the round's hits: figures %v (%d proc rolls during them), want four melee figures and no proc", d, *rolls-before)
	}
	for _, x := range d[4:] {
		if x[1] >= 0 || x[0] != int64(f.me) {
			t.Errorf("a hit's figure %v", x)
		}
	}
	f.tick(6 * time.Second) // the next round
	if got := procFigures(f.damage(t)); len(got) != 8 {
		t.Errorf("the next round's start: %d proc figures in all, want 8", len(got))
	}
}

// Dual wielding keeps each hit's own hand: hits 1 and 3 the main hand's proc,
// 2 and 4 the off hand's. The control: a two-handed weapon is one hand's,
// four main-hand procs.
func TestARoundsProcsKeepTheirHands(t *testing.T) {
	procCounter(t, 0)
	for _, c := range []struct {
		two  bool
		want []int64
	}{{false, []int64{-140, -77, -140, -77}}, {true, []int64{-140, -140, -140, -140}}} {
		f := roundProcFight(t)
		f.p.Gear.WeaponTwoHanded = c.two
		f.tick(250 * time.Millisecond)
		got := procFigures(f.damage(t))
		if len(got) != len(c.want) {
			t.Fatalf("two-handed %v: procs %v, want %v", c.two, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("two-handed %v: procs %v, want %v", c.two, got, c.want)
				break
			}
		}
		if f.p.RoundHits != 0 {
			t.Errorf("two-handed %v: RoundHits %d after the round's procs, want 0 (no hit landed yet)", c.two, f.p.RoundHits)
		}
	}
}

// A round whose procs kill the creature lands none of its hits: the kill is
// the player's (XP), the fight over, and no melee figure follows.
func TestARoundsProcsKillBeforeItsHits(t *testing.T) {
	procCounter(t, 0)
	f := roundProcFight(t)
	f.npc.HP = 200 // the main hand's 140, then the off hand's 77 kills
	f.tick(250 * time.Millisecond)
	if !f.npc.Dead || f.p.AttackTarget != 0 || f.p.TotalXP == 0 {
		t.Fatalf("dead %v, engaged %v, XP %d", f.npc.Dead, f.p.AttackTarget != 0, f.p.TotalXP)
	}
	for _, at := range []time.Duration{500, 1000, 1700, 2400} {
		f.tick(at * time.Millisecond)
	}
	if d := f.damage(t); len(d) != 2 || d[0][1] != -140 || d[1][1] != -77 {
		t.Errorf("figures %v, want the two procs that killed and no hit on the corpse", d)
	}
}

// A round out of reach as it begins rolls no procs; its hits, back in reach,
// land their damage alone. The control: the same round in reach rolls them.
func TestARoundOutOfReachAtItsStartRollsNoProcs(t *testing.T) {
	rolls := procCounter(t, 0)
	f := roundProcFight(t)
	f.npc.X = 160
	f.tick(250 * time.Millisecond)
	if d := f.damage(t); len(d) != 0 || *rolls != 0 {
		t.Fatalf("out of reach at its start: figures %v, %d proc rolls", d, *rolls)
	}
	f.npc.X = 102
	for _, at := range []time.Duration{500, 1000, 1700, 2400} {
		f.tick(at * time.Millisecond)
	}
	if d := f.damage(t); len(d) != 4 || len(procFigures(d)) != 0 || *rolls != 0 {
		t.Errorf("its hits back in reach: figures %v, %d proc rolls; want four melee figures and none", d, *rolls)
	}
	f.tick(6 * time.Second) // the control: the next round, in reach
	if got := procFigures(f.damage(t)); len(got) != 4 {
		t.Errorf("the control, a round in reach: %d procs, want 4", len(got))
	}
}

// A bow's round whose shot is short of power rolls no procs as it begins, and
// the asking spends nothing (hitHeldLocked); the control: with the power, its
// shot's proc lands as the round begins, the power still whole until the shot
// itself (0.5 s in) takes its share.
func TestARoundsProcsWaitForAShotsPower(t *testing.T) {
	rolls := procCounter(t, 0)
	for _, power := range []int{0, 1000} {
		f := roundProcFight(t)
		f.p.Gear.WeaponSlot, f.p.Gear.OffArmed = 18, false
		bow := Swing{Kind: 8, Delay: 3500 * time.Millisecond, Reach: 30}
		f.p.Swing = bow
		f.p.Power, f.p.MaxPower = power, 1000
		if f.w.shotPayableLocked(f.p) != (power > 0) || f.p.Power != power {
			t.Fatalf("power %d: payable %v, power left %d", power, f.w.shotPayableLocked(f.p), f.p.Power)
		}
		*rolls = 0
		f.tick(250 * time.Millisecond)
		got := procFigures(f.damage(t))
		switch {
		case power == 0 && (len(got) != 0 || *rolls != 0 || f.p.Power != 0):
			t.Errorf("no power: procs %v, %d proc rolls, power %d", got, *rolls, f.p.Power)
		case power > 0 && (len(got) != 1 || got[0] != -140 || f.p.Power != power):
			t.Errorf("the control, power %d: procs %v, power %d before the shot", power, got, f.p.Power)
		}
		if power > 0 {
			f.tick(500 * time.Millisecond)
			if f.p.Power >= power {
				t.Errorf("the control: the shot took no power (%d)", f.p.Power)
			}
		}
	}
}

// petProcRig is numbertags_test.go's rig, its pet swinging an Attack4 round at
// the creature with a proc buff of 50 a hit on it.
func petProcRig(t *testing.T) *tagRig {
	t.Helper()
	r := newTagRig(t)
	r.pet.SwingFixed, r.pet.SwingKind = true, 5
	r.pet.HP, r.pet.MaxHP = 800, 800
	r.npc.HP, r.npc.MaxHP = 100000, 100000
	r.ps.target = r.npc.ServerID
	r.pet.Effects = append(r.pet.Effects, &ActiveEffect{SpellID: 9802, Name: "Test Rune", Caster: r.p.ServerID,
		Until: r.later, Proc: 50, ProcMax: 50, Rules: EffectRules{ProcChance: 100}})
	return r
}

// A pet's round rolls its four hits' procs as it begins, before its first hit
// (which a creature's round lands with its swing); its hits roll none. A round
// whose procs kill lands no hit, not even the first.
func TestAPetsRoundProcsLandAtItsStart(t *testing.T) {
	rolls := procCounter(t, 99) // every chance made (under 100), never resisted
	r := petProcRig(t)
	now := r.t0.Add(time.Minute)
	fightAt := func(d time.Duration) {
		r.w.mu.Lock()
		r.w.petFightLocked(r.ps, r.npc, 0.05, now.Add(d))
		r.w.mu.Unlock()
	}
	fightAt(0)
	if r.pet.RoundStart.IsZero() {
		t.Fatal("the pet began no round")
	}
	// a creature's round lands its first hit with its swing (npcSwingHits: 0, 1, 2, 3 s), after the procs
	if took := r.npc.MaxHP - r.npc.HP; took <= 4*50 || r.pet.RoundHits != 1 {
		t.Fatalf("as the pet's round begins: the creature lost %d (want the four procs' 200 and a hit), %d hits landed", took, r.pet.RoundHits)
	}
	before, hp := *rolls, r.npc.HP
	for _, at := range []time.Duration{1000, 2000, 3000} {
		fightAt(at * time.Millisecond)
	}
	if r.pet.RoundHits != 4 || r.npc.HP >= hp || *rolls != before {
		t.Errorf("the pet's hits: %d landed, HP %d -> %d, %d proc rolls during them (want none)", r.pet.RoundHits, hp, r.npc.HP, *rolls-before)
	}

	k := petProcRig(t)
	k.npc.HP = 120 // the third proc kills
	k.w.mu.Lock()
	k.w.petFightLocked(k.ps, k.npc, 0.05, now)
	k.w.mu.Unlock()
	// its first hit is due with the swing (at 0): none lands on the corpse; a dead target's
	// fight ends in the turn's own choosing (petChooseTargetLocked, mercChooseTargetLocked)
	if !k.npc.Dead || k.pet.RoundHits != 0 {
		t.Errorf("a pet's round whose procs kill: dead %v, %d hits landed (want none)", k.npc.Dead, k.pet.RoundHits)
	}
}

// mercProcRig is the same rig with the pet a merc's body instead.
func mercProcRig(t *testing.T) (*tagRig, *mercState) {
	t.Helper()
	r := petProcRig(t)
	ms := &mercState{owner: r.p, npc: r.pet, body: &Player{ServerID: r.pet.ServerID, Name: "Merc", Level: 20, Int: 100, Str: 100, Dex: 100}}
	r.pet.Owner = 0
	r.pet.merc = ms
	delete(r.w.pets, r.p.ServerID)
	return r, ms
}

// A merc's round rolls its hits' procs as it begins (bearerProcsLocked's),
// before its hits; its hits roll none. Out of its hits' reach as it begins,
// none rolls. A round whose procs kill lands no hit.
func TestAMercsRoundProcsLandAtItsStart(t *testing.T) {
	rolls := procCounter(t, 99)
	r, ms := mercProcRig(t)
	now := r.t0.Add(time.Minute)
	melee := func(d time.Duration) {
		r.w.mu.Lock()
		r.w.mercMeleeLocked(ms, r.npc, 0, now.Add(d))
		r.w.mu.Unlock()
	}
	melee(0)
	if r.pet.RoundStart.IsZero() {
		t.Fatal("the merc began no round")
	}
	// a creature's round lands its first hit with its swing (npcSwingHits: 0, 1, 2, 3 s), after the procs
	if took := r.npc.MaxHP - r.npc.HP; took <= 4*50 || r.pet.RoundHits != 1 {
		t.Fatalf("as the merc's round begins: the creature lost %d (want the four procs' 200 and a hit), %d hits landed", took, r.pet.RoundHits)
	}
	before, hp := *rolls, r.npc.HP
	for _, at := range []time.Duration{1000, 2000, 3000} {
		melee(at * time.Millisecond)
	}
	if r.pet.RoundHits != 4 || r.npc.HP >= hp || *rolls != before {
		t.Errorf("the merc's hits: %d, HP %d -> %d, %d proc rolls during them (want none)", r.pet.RoundHits, hp, r.npc.HP, *rolls-before)
	}

	k, kms := mercProcRig(t)
	k.npc.HP = 120
	k.w.mu.Lock()
	k.w.mercMeleeLocked(kms, k.npc, 0, now)
	k.w.mu.Unlock()
	if !k.npc.Dead || k.pet.RoundHits != 0 {
		t.Errorf("a merc's round whose procs kill: dead %v, %d hits landed (want none)", k.npc.Dead, k.pet.RoundHits)
	}

	// out of reach as its round begins: no procs (the round's own test, called alone)
	o, oms := mercProcRig(t)
	o.npc.X = o.pet.X + 40
	o.w.mu.Lock()
	killed := o.w.mercRoundProcsLocked(oms, o.npc, 4, now)
	o.w.mu.Unlock()
	if killed || o.npc.HP != o.npc.MaxHP {
		t.Errorf("a merc out of reach: killed %v, the creature lost %d", killed, o.npc.MaxHP-o.npc.HP)
	}
}

// hitAsItsRoundLocked is one player hit as its round now lands it, for the
// tests of a hit's procs: the hit's procs first, as its round's start rolls
// them (playerProcsLocked, RoundHits its number), then its damage
// (playerHitLocked) when the procs left the creature standing. It reports a
// kill.
func (w *World) hitAsItsRoundLocked(sess *session.Session, p *Player, npc *NPC, objectID uint32) bool {
	if !w.hitHeldLocked(p, npc) && (w.playerProcsLocked(sess, p, npc, time.Now()) || npc.Dead) {
		return true
	}
	return w.playerHitLocked(sess, p, npc, objectID)
}

// petHitAsItsRoundLocked is hitAsItsRoundLocked for a pet's hit: its procs
// (petRoundProcsLocked, one hit's), then the hit (petHitLocked).
func (w *World) petHitAsItsRoundLocked(ps *petState, t *NPC, now time.Time) bool {
	if w.petRoundProcsLocked(ps, t, 1, now) {
		return true
	}
	return w.petHitLocked(ps, t, now)
}
