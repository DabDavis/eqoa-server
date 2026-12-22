package entity

import (
	"testing"
	"time"
)

// petformula.go: a file's options: pets: formula has the operator's
// npc_melee and player_melee run on pets; a file without it leaves them as
// they were. The formulas here are made up.

const petFormulasBody = `formulas:
  npc_melee: 'd_level * 1000000 + d_ac * 100 + d_agi + d_cm_defmod * 0.0'
  player_melee: 'weapon_dmg * 1000 + a_str + a_cm_offmod * 100000000'
`

func TestPetsOnTheFormulas(t *testing.T) {
	r, _ := sheetRig(t, sheetFireRow) // level 38, AC 1100, AGI 61, STR 55, OFF MOD 3, weapons 450 and 400
	pet, _ := r.summon(t, fireElemental(), 0)
	ps := r.w.pets[r.p.ServerID]
	now := time.Now()
	taken := func() int {
		pet.MaxHP, pet.HP = 1_000_000_000, 1_000_000_000
		r.w.mu.Lock()
		defer r.w.mu.Unlock()
		r.w.npcMeleeOnPetLocked(r.enemy, pet, 100, false, now)
		return 1_000_000_000 - pet.HP
	}
	dealt := func(hit int) int {
		r.enemy.MaxHP, r.enemy.HP = 1_000_000_000, 1_000_000_000
		pet.RoundHits = hit
		r.w.mu.Lock()
		defer r.w.mu.Unlock()
		r.w.petDamageLocked(ps, r.enemy, 7, now, numberMelee)
		return 1_000_000_000 - r.enemy.HP
	}

	for _, head := range []string{"", "options:\n  pets: builtin\n"} {
		writeFormulas(t, r.w, head+petFormulasBody)
		if n := taken(); n > 5000 {
			t.Errorf("%q: a hit on the pet of %d: want the built-in's", head, n)
		}
		if n := dealt(1); n > 5000 {
			t.Errorf("%q: the pet's hit of %d: want the built-in's", head, n)
		}
	}

	writeFormulas(t, r.w, "options:\n  pets: formula\n"+petFormulasBody)
	if n := taken(); n != 38*1_000_000+1100*100+61 {
		t.Errorf("a hit on the pet: %d, want the formula's on its row's level, AC and AGI", n)
	}
	if n := dealt(1); n != 300_000_000+450*1000+55 {
		t.Errorf("the pet's first hit: %d, want the formula's on its row's weapon, STR and OFF MOD", n)
	}
	if n := dealt(2); n != 300_000_000+400*1000+55 {
		t.Errorf("the pet's second hit: %d, want its second weapon's", n)
	}

	// a pet_melee of the file's own stands before the player's
	writeFormulas(t, r.w, "options:\n  pets: formula\n"+petFormulasBody+"  pet_melee: '77'\n")
	if n := dealt(1); n != 77 {
		t.Errorf("the pet's hit under pet_melee: %d, want 77", n)
	}
}

func TestPetsOptionTakesItsWordsAlone(t *testing.T) {
	if _, errs := compileDamageFormulas([]byte("options:\n  pets: sometimes\nformulas:\n  npc: base\n")); len(errs) == 0 {
		t.Error("pets: sometimes was taken")
	}
}
