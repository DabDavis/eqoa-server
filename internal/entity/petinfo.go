package entity

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
)

// petInfoWidth is how long a line of /pet info's abilities grows before the
// next one begins (CLIENT shows 217 characters of a chat line).
const petInfoWidth = 200

// PetInfo is "/pet info" (petition 8896; the owner, 2027-01-01): the lines
// that tell a player its pet's name, level, hit points and power, and what it
// can do with how long until each is up again. nil with no pet.
func (w *World) PetInfo(sess *session.Session, now time.Time) []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	ps := w.petStateLocked(w.sessionPlayerLocked(sess))
	if ps == nil {
		return nil
	}
	pet := ps.npc
	head := fmt.Sprintf("%s: level %d, %d/%d HP", pet.Name, pet.Level, pet.HP, pet.MaxHP)
	if pet.MaxPower > 0 {
		head += fmt.Sprintf(", %d/%d power", pet.Power, pet.MaxPower)
	}
	lines := []string{head + "."}
	line := ""
	for _, a := range w.petInfoAbilitiesLocked(ps, now) {
		switch {
		case line == "":
			line = "Abilities: " + a
		case len(line)+len(a)+3 > petInfoWidth:
			lines = append(lines, line+",")
			line = a
		default:
			line += ", " + a
		}
	}
	if line == "" {
		return append(lines, "No abilities but its blows.")
	}
	return append(lines, line+".")
}

// petInfoAbilitiesLocked is each of the pet's abilities as /pet info words
// it, from the three places a pet has them: its template's or pet stats
// row's (pettemplate.go), a recorded necromancer pet's round
// (petrotation.go), and pet.go's own life tap and taunt. Must be called with
// the lock held.
func (w *World) petInfoAbilitiesLocked(ps *petState, now time.Time) []string {
	pet := ps.npc
	var out []string
	seen := map[string]bool{}
	add := func(name, when string) {
		if name = strings.TrimSpace(name); name == "" || seen[name+" "+when] {
			return
		}
		seen[name+" "+when] = true
		out = append(out, name+" "+when)
	}
	f := pet.tfight // its clocks, if its first turn has set them
	abilities := ps.petAbilities()
	for i := range abilities {
		a := &abilities[i]
		// a follow-up goes with the cast before it; a strip is a creature's,
		// and a charmed creature's debuff it casts only as a creature
		if a.Chain || pet.Level < a.From || a.Kind == database.AbilityStrip ||
			a.Kind == database.AbilityDebuff && pet.Charm != nil {
			continue
		}
		name := "Taunt"
		if a.Kind != database.AbilityTaunt {
			s := a.spellFor(petSpellClass(a, pet), pet.Level)
			if s == nil {
				continue // it has no spell for it at its level yet
			}
			name = s.Name
		}
		var left time.Duration
		if f != nil && f.on {
			left = f.next[i].Sub(now)
		}
		add(name, petInfoWhen(left))
	}
	if ps.kind != petKindOurs && pet.sheet == nil { // a recorded round
		if tap := w.petTapForLocked(pet.Level); tap != nil {
			when := "every few swings"
			if ps.tapIn > 0 {
				when = fmt.Sprintf("in %d swings", ps.tapIn)
				if ps.tapIn == 1 {
					when = "on its next swing"
				}
			}
			add(tap.Name, when)
		}
		if ps.kind == petKindSpectre {
			add("Instant strike", "in a long fight")
		}
	} else if pet.sheet == nil && pet.Charm == nil && ps.owner.Class == classNecromancer && pet.Level >= petTapLevel && !ps.ownsTap() {
		if tap := w.petTapForLocked(pet.Level); tap != nil {
			add(tap.Name, petInfoWhen(ps.tapNext.Sub(now)))
		}
	}
	if ps.taunts {
		add("Taunt", fmt.Sprintf("every %d rounds", petTauntEvery))
	}
	return out
}

// petInfoWhen is a cooldown's words: "ready", else what is left of it.
func petInfoWhen(left time.Duration) string {
	if left <= 0 {
		return "ready"
	}
	s := int(math.Ceil(left.Seconds()))
	if s < 60 {
		return fmt.Sprintf("in %ds", s)
	}
	return fmt.Sprintf("in %dm %02ds", s/60, s%60)
}
