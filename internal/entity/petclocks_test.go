package entity

import (
	"testing"
	"time"
)

// A pet's abilities keep their cooldowns from foe to foe (jibrish, 2026-12-25:
// "pet abilities should keep their cool downs normally no per mob reset"): its
// nuke, cast at one creature, is not cast at the next until its every is over,
// nor at the first again, and what is not down is cast at the new one at once.
func TestAPetsAbilitiesKeepTheirCooldownsFromFoeToFoe(t *testing.T) {
	r := ghilanRig(t)
	pet, _ := r.summon(t, summonGhilanNoble, 0)
	ps := r.w.pets[r.p.ServerID]
	nuke := -1
	for i := range ps.petAbilities() {
		a := &ps.petAbilities()[i]
		a.first = time.Hour // the rest of her kit not due
		if s := a.spellFor(petSpellClass(a, pet), pet.Level); s != nil && s.SpellID == 902166 {
			nuke, a.first, a.every = i, 0, time.Minute
		}
	}
	if nuke < 0 {
		t.Fatal("she has no nuke")
	}
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	pet.tfight = nil // its clocks begin here
	other := *r.enemy
	other.ServerID = r.enemy.ServerID + 50000
	r.w.NPCs[other.ServerID] = &other
	casts := func(foe *NPC, at time.Duration) bool {
		ps.target = foe.ServerID
		r.w.petCasts = nil
		r.w.petTemplateTurnLocked(ps, foe, r.at(at))
		return len(r.w.petCasts) == 1 && r.w.petCasts[0].a == &ps.petAbilities()[nuke] && r.w.petCasts[0].target == foe.ServerID
	}
	for _, c := range []struct {
		foe  *NPC
		at   time.Duration
		want bool
	}{
		{r.enemy, 100 * time.Second, true},
		{&other, 120 * time.Second, false}, // a new foe, 20 s into its minute
		{r.enemy, 140 * time.Second, false},
		{&other, 159 * time.Second, false},
		{&other, 160 * time.Second, true}, // its minute over
		{r.enemy, 200 * time.Second, false},
		{r.enemy, 230 * time.Second, true},
	} {
		if got := casts(c.foe, c.at); got != c.want {
			t.Errorf("at %v, foe %d: cast %v, want %v", c.at, c.foe.ServerID, got, c.want)
		}
	}
}
