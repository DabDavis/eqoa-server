package entity

import (
	"testing"
	"time"
)

// petThreat is the creature's hate for the pet.
func (r *tagRig) petThreat() int64 { return r.npc.Threats[r.pet.ServerID] }

// Innoruuk's Aura, the Chosen's "Targetable Taunting DS (useable on pets as
// well)": a friend's buff whose defensive proc moves hate. On a pet, a
// creature's hit on the pet raises the creature's hate for the pet by the
// proc's figure, as it does for a player who bears it. The control: the same
// hit with no aura moves no hate by a proc.
func TestADefensiveHateProcFiresOnAPet(t *testing.T) {
	noResist(t)
	aura := func() *ActiveEffect {
		return &ActiveEffect{SpellID: 901844, Name: "Innoruuk's Aura", Until: time.Now().Add(time.Hour),
			ProcSpells: []ProcSpell{{Defense: true, Chance: 100, Effects: []SpellEffect{{Kind: EffectHate, Amount: 30, AmountMax: 30}}}}}
	}
	melee := false
	run := func(with bool) int64 {
		r := newTagRig(t)
		r.npc.Threats = map[EntityID]int64{r.pet.ServerID: 100}
		if with {
			ae := aura()
			ae.Caster = r.p.ServerID
			r.pet.Effects = append(r.pet.Effects, ae)
		}
		r.w.mu.Lock()
		defer r.w.mu.Unlock()
		if melee {
			// the creature's own melee hit on the pet, the whole path
			r.pet.HP, r.pet.MaxHP = 100000, 100000
			r.w.npcMeleeOnPetLocked(r.npc, r.pet, 100, false, time.Now())
		} else {
			r.w.bearerDefenceProcsLocked(r.pet, r.npc, time.Now())
		}
		return r.petThreat()
	}
	for _, m := range []bool{false, true} {
		melee = m
		if plain, aura := run(false), run(true); plain != 100 || aura != 130 {
			t.Errorf("melee %v: the creature's hate for the pet: %d without the aura, %d with it, want 100 and 130", m, plain, aura)
		}
	}
}

// Spirit Shield's heal when hit (a defensive proc heal) heals a pet that bears
// it, as it heals a player, told to its owner as its pet's heal.
func TestADefensiveProcHealFiresOnAPet(t *testing.T) {
	noResist(t)
	r := newTagRig(t)
	r.pet.HP, r.pet.MaxHP = 400, 800
	r.pet.Effects = append(r.pet.Effects, &ActiveEffect{SpellID: 701228, Name: "Spirit Shield", Caster: r.p.ServerID,
		Until: time.Now().Add(time.Hour), Rules: EffectRules{ProcHeal: 52, ProcHealDef: true, ProcHealChance: 100}})
	r.w.mu.Lock()
	r.w.bearerDefenceProcsLocked(r.pet, r.npc, time.Now())
	r.w.mu.Unlock()
	if r.pet.HP != 452 {
		t.Errorf("the pet's HP after the hit: %d, want 452 (the shield's 52)", r.pet.HP)
	}
	if figs := figures(r.sess); len(figs) != 1 || figs[0] != 52 {
		t.Errorf("the owner was told %v, want the pet's heal of 52", figs)
	}
}

// A pet's own hits set off its buff's offensive heal and spell procs: a life
// steal's heal (its tap) heals the pet with its hit, and an offensive hate proc
// (a spell proc) moves the creature's hate for the pet. The control: the same
// hit with neither buff.
func TestAPetsOffensiveHealAndSpellProcsFire(t *testing.T) {
	noResist(t)
	defer func(f func(int) int) { meleeIntn = f }(meleeIntn)
	meleeIntn = func(n int) int { return n - 1 }
	run := func(corrupt, visage bool) (hp int, threat int64) {
		r := newTagRig(t)
		r.npc.Threats = map[EntityID]int64{}
		r.pet.HP, r.pet.MaxHP = 400, 800
		until := time.Now().Add(time.Hour)
		if corrupt {
			r.pet.Effects = append(r.pet.Effects, &ActiveEffect{SpellID: 701121, Name: "Corrupt", Caster: r.p.ServerID, Until: until,
				Proc: 30, ProcMax: 30, Rules: EffectRules{ProcChance: 100, ProcHeal: 30, ProcStacks: true}})
		}
		if visage {
			r.pet.Effects = append(r.pet.Effects, &ActiveEffect{SpellID: 9801, Name: "Visage of Testing", Caster: r.p.ServerID, Until: until,
				Rules:      EffectRules{ProcStacks: true},
				ProcSpells: []ProcSpell{{Chance: 100, Effects: []SpellEffect{{Kind: EffectHate, Amount: 40, AmountMax: 40}}}}})
		}
		r.w.mu.Lock()
		defer r.w.mu.Unlock()
		r.w.petHitAsItsRoundLocked(r.ps, r.npc, time.Now())
		return r.pet.HP, r.petThreat()
	}
	plainHP, plainThreat := run(false, false)
	hp, tapThreat := run(true, false)
	_, bothThreat := run(true, true)
	if plainHP != 400 || hp != 430 {
		t.Errorf("the pet's HP after its hit: %d bare, %d with the life steal, want 400 and 430", plainHP, hp)
	}
	if tapThreat <= plainThreat {
		t.Errorf("the life steal's hit moved no hate: %d bare, %d", plainThreat, tapThreat)
	}
	// the hate proc's 40 on top, the pet's own (updateAggro: its rules, the
	// pet's share of hate, as for any of its hate)
	if bothThreat-tapThreat != 40 {
		t.Errorf("the hate proc's hate for the pet: %d without it, %d with it, want 40 more", tapThreat, bothThreat)
	}
}

// A merc's own hits fire its buffs' offensive procs too (it fired none): a
// damage proc on a merc takes its figure off the creature.
func TestAMercsBuffProcsFire(t *testing.T) {
	noResist(t)
	r := newTagRig(t)
	ms := &mercState{owner: r.p, npc: r.pet, body: &Player{ServerID: r.pet.ServerID, Name: "Merc", Level: 20, Int: 100}}
	r.pet.Owner = 0
	r.pet.merc = ms
	delete(r.w.pets, r.p.ServerID)
	r.pet.Effects = append(r.pet.Effects, &ActiveEffect{SpellID: 701218, Name: "Rune of Animation", Caster: r.p.ServerID,
		Until: time.Now().Add(time.Hour), Proc: 600, ProcMax: 600, Rules: EffectRules{ProcChance: 100}})
	b := r.w.procBearerOfLocked(r.pet)
	if b == nil || b.figure != ms.body {
		t.Fatalf("the merc's bearer: %+v", b)
	}
	before := r.npc.HP
	r.w.mu.Lock()
	r.w.bearerProcsLocked(b, r.npc, time.Now())
	r.w.mu.Unlock()
	if took := before - r.npc.HP; took != 600 {
		t.Errorf("the merc's rune took %d off the creature, want 600", took)
	}
}
