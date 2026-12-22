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

// A pet's hit in a duel is the same formula's, on a creature of its foe's
// level, and the duel halves it after; without the option it is the built-in's.
func TestPetsOnTheFormulasInADuel(t *testing.T) {
	for _, c := range []struct {
		head string
		on   bool
	}{{"", false}, {"options:\n  pets: builtin\n", false}, {"options:\n  pets: formula\n", true}} {
		d := newDuelists(t)
		duel := d.start(t)
		writeFormulas(t, d.w, c.head+"formulas:\n  player_melee: 'd_kind == \"creature\" && raw == base ? a_level * 1000 + d_level * 2 : 1'\n")
		pet := &NPC{ServerID: 4004, Name: "Pet", Level: 30, HP: 400, MaxHP: 400, Owner: d.a.ServerID, X: 101, Y: 10, Z: 101}
		d.w.NPCs[pet.ServerID] = pet
		if d.w.pets == nil {
			d.w.pets = make(map[EntityID]*petState)
		}
		ps := &petState{owner: d.a, npc: pet, stance: petDefensive, last: d.at(time.Second)}
		d.w.pets[d.a.ServerID] = ps
		d.w.mu.Lock()
		d.b.MaxHP, d.b.HP = 1_000_000, 1_000_000
		d.w.duelHurtLocked(duel, d.b, d.b.ServerID, d.a, 10, d.at(2*time.Second), numberMelee)
		for x := 2 * time.Second; x < 9*time.Second && d.b.HP == 1_000_000; x += 100 * time.Millisecond {
			d.w.duelPetLocked(ps, 0.1, d.at(x))
		}
		hit, want := 1_000_000-d.b.HP, duelHalf(30*1000+d.b.Level*2)
		d.w.mu.Unlock()
		if hit <= 0 || (hit == want) != c.on {
			t.Errorf("%q: the pet took %d off its owner's opponent; the formula's is %d, wanted %v", c.head, hit, want, c.on)
		}
	}
}
