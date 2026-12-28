package entity

import (
	"fmt"
	"log"
	"math"
	"math/rand"
	"slices"
	"sort"
	"time"

	"github.com/eqoa/server/internal/database"
)

// arearampage.go — a creature's rampage (database.AbilityRampage). Enrage's
// extra hit on the second of its hate list lives in enrage.go.
//
// When it goes, in its fight while what it fights stands in its reach (a player, or a player's pet
// or mercenary; never a creature a trigger set it on):
//
//   - it hits the one it fights first. Other victims must be within the rampage's radius
//     (default 10 m) of that target, in front of the creature, and in its line of sight
//     (sight.go: npcAreaPlace, as its area spells and a sethp); the players a creature notices
//     (aggro.go) and one in safe mode (/testinvis or a GM's #aggro off) only when it is part of this
//     fight (areaTakesPlayerLocked, safemode.go); none across the water's edge from it, dead, or on the way back from
//     a death. No cap. Never a creature that is not a player's: its own side is not hit;
//   - each of them takes one full melee hit of its, rolled on its own as its rounds' hits are
//     (npcMeleeOnPlayerLocked: the player's AC, AGI and archetype, defence.go; its template's
//     melee_pct; the balance; the mitigation; a pet's own, npcMeleeOnPetLocked), at damage_pct
//     (default 100: the hit as it is). Melee: armour counts, no resist does. CLIENT's NPC melee has
//     no miss (defence.go: "The hits a round lands are always all of them"), so each is a hit,
//     its figure its own; its procs and the target's damage shields answer it as any melee hit;
//   - CLIENT sees it as one swing: a 0x00B1 of its round's swing (its attack animation; fx for
//     another) at the one it fights, the others named (the nearest seven: areaSeenLocked), then
//     each player's 0x00DB of the hit on it, and a line to each player it reaches: "<creature>
//     goes on a RAMPAGE!". Say is its line in /say round it as it goes.
//
// Which creatures of its template rampage at all: those of its level from on (0: any) and of its
// classes (the class each fights as; none named: every class). With crit_pct, each one it reaches
// takes its crit (its template's special at its level, critlevel.go) at that percent, fixed and
// through any armour as its crit lands (templateStrikeLandLocked: the formula's special, a damage
// shield's answer, a death) in place of the melee roll: the era's generic "AoE crit" of the
// warrior creatures from about level 50, the roamer's (database.RoamerRampage, genericcrit.go); a
// template with no special has none to give, and does not rampage so.
//
// When it goes: with every, on a clock of its fight, the first first seconds in and then every
// every seconds, each due time going off at chance percent (0: always), due only while it is at
// what it fights (a due time waits for its next turn in reach, and for a cast's hold to end); with
// no every, chance percent of its melee rounds, rolled as each round begins, the rampage landing
// at the round's first hit (every round: a crit is no round, critround.go; none owed by a round
// that went by out of reach). A creature's add (summon.go) does not rampage, as no add has its
// boss's moments.
//
// A Sky Twin's warning follows the target chosen at its start (skytwinswarn.go).
// Scripted pulses without a target use the creature's position, and honor front if set.

// areaRampageIntn is the rampage's own chance (a test's own).
var areaRampageIntn = rand.Intn

// rampagePct is a melee hit n at pct percent (100: as it is), at least 1.
func rampagePct(n, pct int) int {
	if pct == 100 || pct <= 0 || n <= 0 {
		return n
	}
	return max(1, int(math.Round(float64(n)*float64(pct)/100)))
}

// areaRampageName is what its lines call it.
func areaRampageName(a *database.TemplateAbility) string {
	if a.Name != "" {
		return a.Name
	}
	return database.DefaultRampageName
}

// areaRampageTurnLocked is npc's area rampage at its turn at target, in its reach (the file's doc):
// its clock or its round's chance, and the rampage when it is due. Must be called with the lock
// held.
func (w *World) areaRampageTurnLocked(npc *NPC, target EntityID, now time.Time) {
	t := npc.tmpl
	if t == nil || t.areaRampage == nil || npc.add != nil || npc.Dead || npc.Owner != 0 || npc.Dummy != NotDummy ||
		!npc.rampages() {
		return
	}
	if p := w.Players[target]; p == nil {
		if pet := w.NPCs[target]; pet == nil || pet.Owner == 0 {
			return // a scripted fight with a creature (guards.go): no rampage
		}
	}
	a := t.areaRampage
	f := npc.fight()
	if a.Every > 0 {
		if f.rampNext.IsZero() {
			f.rampNext = now.Add(time.Duration(a.First * float64(time.Second)))
		}
		lands := now.Add(npc.rampageWarning()) // now, but for a Sky Twin (skytwinswarn.go)
		if lands.Before(f.rampNext) || npc.castHeld(now) || !npc.skyTwinsAreaReady(lands, lands) {
			return
		}
		f.rampNext = lands.Add(npc.rampageEvery(a.Every)) // a Sky Twin's its own (skytwinswarn.go)
		if c := a.Chance; c > 0 && c < 100 && areaRampageIntn(100) >= c {
			return
		}
		if npc.skyTwins != nil {
			w.skyTwinsRampageWarnLocked(npc, target, now, lands)
			return
		}
		w.areaRampageLocked(npc, target, now)
		return
	}
	if npc.RoundStart.IsZero() {
		return
	}
	if !npc.RoundStart.Equal(f.rampRound) {
		f.rampRound, f.rampAt = npc.RoundStart, time.Time{}
		if areaRampageIntn(100) < a.Chance {
			_, _, _, hits := npcRound(npc)
			f.rampAt = npc.RoundStart.Add(hits[0])
		}
	}
	if f.rampAt.IsZero() || now.Before(f.rampAt) {
		return
	}
	late := now.Sub(f.rampAt)
	f.rampAt = time.Time{}
	if late > templateSpecialAfter || npc.castHeld(now) {
		return // its round went by out of reach, or casting: the rampage with it
	}
	w.areaRampageLocked(npc, target, now)
}

// rampages reports whether its template's rampage is the creature's: of its level and its class
// (the file's doc), and with a crit to give for a crit's rampage.
func (n *NPC) rampages() bool {
	a := n.tmpl.areaRampage
	switch {
	case n.Level < a.From:
		return false
	case len(a.Classes) > 0 && !slices.Contains(a.Classes, n.Class):
		return false
	case a.CritPct > 0 && !hasSpecial(n.tmpl):
		return false
	}
	return true
}

// areaRampageLocked is one rampage of npc's at target, whom it fights: its swing, its line and a
// melee hit on everyone it reaches, or its crit at crit_pct (the file's doc). It reports how many it
// hit. Must be called with the lock held.
func (w *World) areaRampageLocked(npc *NPC, target EntityID, now time.Time) int {
	a := npc.tmpl.areaRampage
	ps, pets := w.areaRampageReachLocked(npc, target, now)
	if len(ps) == 0 && len(pets) == 0 {
		return 0
	}
	if target == 0 { // an untargeted pulse animates at one of the victims
		if len(ps) > 0 {
			target = ps[0].ServerID
		} else {
			target = pets[0].ServerID
		}
	}
	targets := make([]EntityID, 1, len(ps)+len(pets))
	targets[0] = target
	for _, p := range ps {
		if p.ServerID != target {
			targets = append(targets, p.ServerID)
		}
	}
	for _, n := range pets {
		if n.ServerID != target {
			targets = append(targets, n.ServerID)
		}
	}
	_, delay, fx, _ := npcRound(npc)
	if a.FX != 0 {
		fx = a.FX
	}
	if !npc.castHeld(now) { // a Sky Twin's can land as it casts its debuff: no swing over a cast (npcSwingLocked)
		w.broadcastNPCSwingLocked(npc, target, uint32(delay/time.Millisecond), fx, targets[1:]...)
	}
	if a.Say != "" {
		w.sayNearLocked(npc.Name, npc.World, npc.X, npc.Z, a.Say)
	}
	name := areaRampageName(a)
	line := fmt.Sprintf("%s goes on a %s!", npc.Name, upperASCII(name))
	log.Printf("Template: %s's %s (radius %g): %d players, %d pets and mercenaries", npc.Name, name, a.RadiusOr(), len(ps), len(pets))
	pct := a.DamageOr()
	crit := 0 // a crit's rampage: its crit at crit_pct, the same on everyone
	if a.CritPct > 0 {
		crit = rampagePct(npc.shared(creatureSpecialFigure(npc.tmpl, npc.figureLevel())), a.CritPct)
	}
	hit := 0
	for _, id := range targets {
		if npc.Dead {
			break
		}
		p, pet := w.Players[id], w.NPCs[id]
		switch {
		case p != nil && !p.IsDead():
			if sess := w.findSessionByEntityIDLocked(id); sess != nil {
				w.sendColoredLocked(sess, line, duelOrange)
			}
			if crit > 0 {
				w.templateStrikeLandLocked(npc, id, now, crit, name)
			} else {
				w.npcMeleeOnPlayerLocked(npc, p, pct, true, now)
			}
		case pet != nil && !pet.Dead:
			if crit > 0 {
				w.templateStrikeLandLocked(npc, id, now, crit, name)
			} else {
				w.npcMeleeOnPetLocked(npc, pet, pct, true, now)
			}
		default:
			continue
		}
		hit++
	}
	return hit
}

// upperASCII is s in capitals ("Rampage": "RAMPAGE").
func upperASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'a' <= c && c <= 'z' {
			b[i] = c - 'a' + 'A'
		}
	}
	return string(b)
}

// areaRampageTargetLocked finds the primary victim of an aimed rampage. The
// primary only needs to be a valid combat target at impact. Must be called with the lock held.
func (w *World) areaRampageTargetLocked(npc *NPC, target EntityID, now time.Time) (*Player, *NPC) {
	if p := w.Players[target]; p != nil && w.presentLocked(p) && w.npcSharesLocked(npc, p) && !w.npcHitApartLocked(npc, p.World, p.X, p.Y, p.Z) {
		return p, nil
	}
	if n := w.NPCs[target]; w.areaRampagePetLocked(npc, n, now) {
		return nil, n
	}
	return nil, nil
}

func (w *World) areaRampagePetLocked(npc, pet *NPC, now time.Time) bool {
	return pet != nil && pet != npc && pet.Owner != 0 && !pet.Dead && pet.HP > 0 && !pet.hiddenAt(now) &&
		w.npcsShareLocked(npc, pet) && !w.npcHitApartLocked(npc, pet.World, pet.X, pet.Y, pet.Z)
}

// areaRampageReachLocked returns the players and pets a rampage reaches, each
// list in id order. Must be called with the lock held.
func (w *World) areaRampageReachLocked(npc *NPC, target EntityID, now time.Time) ([]*Player, []*NPC) {
	a := npc.tmpl.areaRampage
	return w.rampageReachLocked(npc, target, a.RadiusOr(), a.Front, now)
}

// rampageReachLocked is areaRampageReachLocked at a radius, for what reaches as a
// rampage does (a were's crit: werecrit.go). Must be called with the lock held.
func (w *World) rampageReachLocked(npc *NPC, target EntityID, radius float64, inFront bool, now time.Time) ([]*Player, []*NPC) {
	var ps []*Player
	var pets []*NPC
	cx, cy, cz := npc.X, npc.Y, npc.Z
	if target != 0 {
		p, pet := w.areaRampageTargetLocked(npc, target, now)
		switch {
		case p != nil:
			ps = append(ps, p)
			cx, cy, cz = p.X, p.Y, p.Z
		case pet != nil:
			pets = append(pets, pet)
			cx, cy, cz = pet.X, pet.Y, pet.Z
		default:
			return nil, nil
		}
		w.faceLocked(npc, target)
	}
	r := float32(radius)
	front := target != 0 || inFront
	place := npcAreaPlace(npc, npc.X, npc.Y, npc.Z, false)
	reaches := func(x, y, z float32) bool {
		return dist3(x, y, z, cx, cy, cz) <= r && (!front || !behind(npc, x, z)) && w.reachesLocked(place, x, y, z)
	}
	if w.SpatialIndex != nil {
		seen := map[EntityID]bool{target: true}
		for _, id := range w.SpatialIndex.QueryRadius(cx, cz, r) {
			if seen[id] {
				continue
			}
			seen[id] = true
			if p := w.Players[id]; p != nil && w.areaTakesPlayerLocked(npc, p) && reaches(p.X, p.Y, p.Z) {
				ps = append(ps, p)
			} else if n := w.NPCs[id]; w.areaRampagePetLocked(npc, n, now) && reaches(n.X, n.Y, n.Z) {
				pets = append(pets, n)
			}
		}
	}
	sortPlayersByID(ps)
	sort.Slice(pets, func(i, j int) bool { return pets[i].ServerID < pets[j].ServerID })
	return ps, pets
}

// areaRampageWords is #stats' words for a template's area rampage: its radius, when it goes and
// its share, and its clock's next on a fight.
func areaRampageWords(npc *NPC, now time.Time) string {
	a := npc.tmpl.areaRampage
	if a == nil || npc.add != nil {
		return ""
	}
	if !npc.rampages() {
		return fmt.Sprintf("no rampage (its template's is from level %d, of classes %v)", a.From, a.Classes)
	}
	s := fmt.Sprintf("rampage within %g of its target, in front of it", a.RadiusOr())
	if a.Every > 0 {
		s += fmt.Sprintf(" every %gs from %gs into a fight", a.Every, a.First)
		if a.Chance > 0 && a.Chance < 100 {
			s += fmt.Sprintf(" at %d%%", a.Chance)
		}
		if f := npc.tfight; f != nil && !f.rampNext.IsZero() && now.Before(f.rampNext) {
			s += fmt.Sprintf(" (next in %.0fs)", f.rampNext.Sub(now).Seconds())
		}
	} else {
		s += fmt.Sprintf(" in %d%% of its rounds", a.Chance)
	}
	if a.CritPct > 0 {
		return s + fmt.Sprintf(", each its crit at %d%%: %d", a.CritPct,
			rampagePct(npc.shared(creatureSpecialFigure(npc.tmpl, npc.figureLevel())), a.CritPct))
	}
	return s + fmt.Sprintf(", each a melee hit at %d%%", a.DamageOr())
}
