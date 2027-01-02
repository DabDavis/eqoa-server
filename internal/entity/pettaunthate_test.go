package entity

import (
	"testing"
	"time"
)

// An enchanter's pet's taunt keeps all its threat (jibrish, 2027-01-02; it kept 70%, then 73.5%: pettaunthate.go):
// beside a creature a player has 10,000 threat on, it takes it as any other pet's does, by both paths of a taunt.
func TestAnEnchantersPetsTauntKeepsAllItsThreat(t *testing.T) {
	old := meleeIntn
	meleeIntn = func(n int) int { return n / 2 }
	t.Cleanup(func() { meleeIntn = old })
	const other EntityID = 7777
	for _, templated := range []bool{false, true} {
		got := map[bool]int64{}
		for _, enchanter := range []bool{false, true} {
			r := newTagRig(t)
			r.npc.HP, r.npc.MaxHP = 1_000_000, 1_000_000
			r.npc.Threats = map[EntityID]int64{other: 10_000}
			r.npc.CurrentEnemy = other
			r.ps.enchanter = enchanter
			r.w.mu.Lock()
			if templated {
				r.w.petTemplateTauntLocked(r.ps, &templateAbility{}, r.npc, r.t0)
			} else {
				r.w.petTauntLocked(r.ps, r.npc, r.t0)
			}
			r.w.mu.Unlock()
			got[enchanter] = r.npc.Threats[r.pet.ServerID]
			if got[enchanter] <= 10_001 || r.npc.CurrentEnemy != r.pet.ServerID {
				t.Errorf("templated %v, enchanter's %v: threat %d, enemy %d: want above 10001 and the pet", templated, enchanter,
					got[enchanter], r.npc.CurrentEnemy)
			}
		}
		if got[true] != got[false] {
			t.Errorf("templated %v: an enchanter's pet's taunt gave %d threat, another's %d: want the same", templated, got[true], got[false])
		}
	}
}

// Petition 5034: a magician's earth pet's taunt gives 95% of the threat it gave, the
// raise over the top with its margin and the taunt's hit alike (pettaunthate.go); a pet of neither
// mark is left whole, an enchanter's too.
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
	if got["other"] <= 10_001 || got["earth"] != pctOf(got["other"], 95) || got["enchanter"] != got["other"] {
		t.Errorf("a templated taunt: %d whole, %d an earth pet's, %d an enchanter's: want 95%% of the first and all of it",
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

// Slagbreath's and Heirloom's taunt setting (220): what an enchanter's pet's taunts give, all of it: a Clay Golem's
// (level 21), an Earthen Golem's, a Blade Swarm's, and the Grand Animation's two.
func TestAnEnchantersPetsTauntFigures(t *testing.T) {
	for _, c := range []struct {
		level, taunt int
		want         int64
	}{{21, 0, 491}, {25, 0, 1674}, {43, 0, 2048}, {54, 0, 2521}, {54, 1, 2048}} {
		r := newTagRig(t)
		setTauntAdd(t, r.w, 220)
		r.npc.HP, r.npc.MaxHP = 1_000_000, 1_000_000
		r.pet.Level, r.ps.enchanter = c.level, true
		r.ps.tmpl = &petTemplate{tmpl: &ClassTemplate{abilities: twoTaunts()}}
		r.w.mu.Lock()
		r.w.petCastLocked(r.ps, c.taunt, r.npc, r.t0)
		r.w.mu.Unlock()
		if got := r.npc.Threats[r.pet.ServerID]; got != c.want {
			t.Errorf("level %d, taunt %d: hate %d, want %d", c.level, c.taunt+1, got, c.want)
		}
	}
}
