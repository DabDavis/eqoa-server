package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// A petstats row that never attacks (never_attacks 1): its pet, of a type
// that fights (melee), refuses an attack command, starts no fight, and leaves
// alone a creature on it or on its master, in every stance; its type stays
// melee (its defence a melee player's). The control: the same row without the
// flag takes the command.
func TestAPetThatNeverAttacks(t *testing.T) {
	for _, never := range []bool{true, false} {
		r := newPetRig(t)
		pet, _ := r.summon(t, fireElemental(), 0)
		pet.sheet = &petSheet{PetStats: database.PetStats{Name: "Test Servant", Type: database.PetTypeMelee, NeverAttacks: never},
			arch: petSheetArch(database.PetTypeMelee)}
		ps := r.w.pets[r.p.ServerID]
		ps.stance = petAggressive
		r.enemy.HP, r.enemy.MaxHP = 1_000_000, 1_000_000
		r.w.PetCommand(r.sess, petCmdAttack, 0x0133E8A0, r.at(10*time.Second))
		r.w.mu.Lock()
		if never {
			if ps.target != 0 || pet.CurrentEnemy != 0 {
				t.Errorf("told to attack, it took %d (enemy %d)", ps.target, pet.CurrentEnemy)
			}
			r.enemy.CurrentEnemy, r.enemy.Threats = r.p.ServerID, map[EntityID]int64{r.p.ServerID: 10}
			r.w.petChooseTargetLocked(ps, r.at(12*time.Second))
			if ps.target != 0 {
				t.Errorf("a creature on its master: it took %d", ps.target)
			}
			r.enemy.CurrentEnemy, r.enemy.Threats = pet.ServerID, map[EntityID]int64{pet.ServerID: 10}
			r.w.petChooseTargetLocked(ps, r.at(13*time.Second))
			if ps.target != 0 {
				t.Errorf("a creature on it: it took %d", ps.target)
			}
			if pet.sheet.arch != archMelee {
				t.Errorf("its archetype %v, want melee's", pet.sheet.arch)
			}
		} else if ps.target != r.enemy.ServerID {
			t.Errorf("the control: told to attack, target %d, want %d", ps.target, r.enemy.ServerID)
		}
		r.w.mu.Unlock()
	}
}
