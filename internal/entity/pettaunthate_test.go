package entity

import (
	"testing"
	"time"
)

// An enchanter's pet's taunt gives 73.5% of the threat it gave (petition 1928's 70%, then jibrish's 5% more: pettaunthate.go): beside
// a creature a player has 10,000 threat on, another's pet's taunt takes it on top (10,001 and its hit);
// an enchanter's pet's taunt gives 73.5% of that, and the creature stays on the player. A dummy-free rig;
// the hit on fixed dice.
func TestAnEnchantersPetsTauntKeepsItsShare(t *testing.T) {
	old := meleeIntn
	meleeIntn = func(n int) int { return n / 2 }
	t.Cleanup(func() { meleeIntn = old })
	const other EntityID = 7777
	got := map[bool]int64{}
	for _, enchanter := range []bool{false, true} {
		r := newTagRig(t)
		r.npc.HP, r.npc.MaxHP = 1_000_000, 1_000_000
		r.npc.Threats = map[EntityID]int64{other: 10_000}
		r.npc.CurrentEnemy = other
		r.ps.enchanter = enchanter
		r.w.mu.Lock()
		r.w.petTauntLocked(r.ps, r.npc, r.t0)
		r.w.mu.Unlock()
		got[enchanter] = r.npc.Threats[r.pet.ServerID]
		switch {
		case !enchanter && (got[false] <= 10_001 || r.npc.CurrentEnemy != r.pet.ServerID):
			t.Errorf("another's pet's taunt: threat %d, enemy %d: want above 10001 and the pet", got[false], r.npc.CurrentEnemy)
		case enchanter && r.npc.CurrentEnemy != other:
			t.Errorf("an enchanter's pet's taunt at %d took the creature (%d) from the player's 10000", got[true], r.npc.CurrentEnemy)
		}
	}
	if want := (got[false]*735 + 500) / 1000; got[true] != want {
		t.Errorf("an enchanter's pet's taunt gave %d threat, want 73.5%% of %d: %d", got[true], got[false], want)
	}
}

// A templated taunt (an animation's, the "pet animation" row) is cut the same way for an enchanter's
// pet, and left whole for another's (a magician's earth pet: TestTheEarthPetTauntsTanksAndBuffsItself).
func TestAnEnchantersTemplatedPetsTauntIsCut(t *testing.T) {
	old := meleeIntn
	meleeIntn = func(n int) int { return n / 2 }
	t.Cleanup(func() { meleeIntn = old })
	got := map[bool]int64{}
	for _, enchanter := range []bool{false, true} {
		r := newTagRig(t)
		r.npc.HP, r.npc.MaxHP = 1_000_000, 1_000_000
		r.npc.Threats = map[EntityID]int64{7777: 10_000}
		r.ps.enchanter = enchanter
		r.w.mu.Lock()
		r.w.petTemplateTauntLocked(r.ps, &templateAbility{}, r.npc, r.t0) // no figure: a melee hit at 100%
		r.w.mu.Unlock()
		got[enchanter] = r.npc.Threats[r.pet.ServerID]
	}
	if got[false] <= 10_001 || got[true] != (got[false]*735+500)/1000 {
		t.Errorf("a templated taunt: %d for another's pet, %d for an enchanter's: want 73.5%% of the first", got[false], got[true])
	}
}

// Petition 5034: a magician's earth pet's taunt gives 95% of the threat it gave, the
// raise over the top with its margin and the taunt's hit alike (pettaunthate.go); a pet of neither
// mark is left whole, an enchanter's its own 73.5%.
func TestAnEarthPetsTauntGivesNinetyFivePercent(t *testing.T) {
	old := meleeIntn
	meleeIntn = func(n int) int { return n / 2 }
	t.Cleanup(func() { meleeIntn = old })
	got := map[string]int64{}
	for _, kind := range []string{"other", "earth", "enchanter"} {
		r := newTagRig(t)
		r.npc.HP, r.npc.MaxHP = 1_000_000, 1_000_000
		r.npc.Threats = map[EntityID]int64{7777: 10_000}
		r.ps.earth, r.ps.enchanter = kind == "earth", kind == "enchanter"
		r.w.mu.Lock()
		r.w.petTemplateTauntLocked(r.ps, &templateAbility{}, r.npc, r.t0)
		r.w.mu.Unlock()
		got[kind] = r.npc.Threats[r.pet.ServerID]
	}
	if got["other"] <= 10_001 || got["earth"] != pctOf(got["other"], 95) || got["enchanter"] != (got["other"]*735+500)/1000 {
		t.Errorf("a templated taunt: %d whole, %d an earth pet's, %d an enchanter's: want 95%% and 73.5%% of the first",
			got["other"], got["earth"], got["enchanter"])
	}
}

// A magician's earth pets (the "pet earth" template's: Earth Elemental) are marked earth at the
// summoning; a water or air elemental is not, nor the rig's Badi (its own "pet badi" template).
func TestTheMagiciansEarthPetsAreMarkedEarth(t *testing.T) {
	for _, c := range []struct {
		spell CastSpell
		class int
		want  bool
	}{
		{earthElemental, classMagician, true},
		{summonBadi, classMagician, false},
		{waterElemental, classMagician, false},
		{airElemental, classMagician, false},
	} {
		r, _ := newPetTemplateRig(t)
		f := petTemplateFight(t, r, c.spell, c.class, 100*time.Millisecond, false)
		if f.ps == nil || f.ps.earth != c.want {
			t.Errorf("%s by class %d: earth %v, want %v", c.spell.Name, c.class, f.ps != nil && f.ps.earth, c.want)
		}
	}
}

// Slagbreath's and Heirloom's taunt setting (220): a level 21 Clay Golem's taunt gives 361 hate, 5%
// over the 344 it gave at 70%; a level 25 Earthen Golem's 1,230, over 1,172 (jibrish, 2026-12-25).
func TestAnEnchantersPetsTauntIsFivePercentOverSeventy(t *testing.T) {
	for _, c := range []struct {
		level int
		want  int64
	}{{21, 361}, {25, 1230}} {
		r := newTagRig(t)
		setTauntAdd(t, r.w, 220)
		r.npc.HP, r.npc.MaxHP = 1_000_000, 1_000_000
		r.pet.Level, r.ps.enchanter = c.level, true
		a := twoTaunts()[0]
		r.w.mu.Lock()
		r.w.petTemplateTauntLocked(r.ps, &a, r.npc, r.t0)
		r.w.mu.Unlock()
		if got := r.npc.Threats[r.pet.ServerID]; got != c.want {
			t.Errorf("level %d: a taunt's hate %d, want %d", c.level, got, c.want)
		}
	}
}
