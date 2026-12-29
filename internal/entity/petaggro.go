package entity

import (
	"log"
	"math"
	"time"
)

// petaggro.go: a player's pet draws creatures on sight as its owner does
// (jibrish, 2026-12-28: "if someone is KoS to their master, it is also KoS in
// the same way to their pet"; "exactly the same as a player running by mobs").
// Until then only the owner did, and a pet walked through a camp unseen.
//
// It is the owner's own look (aggro.go) made again from where the pet stands:
// the same radius, line of sight, water's edge, lull and level rules, and whether
// a creature attacks is the owner's standing, level and form (threatensLocked),
// so one that leaves the owner alone leaves the pet alone. Invisibility is each
// one's own (invis.go): a hidden owner's pet in plain sight is noticed, a hidden
// pet is not, but by the creatures that see invisible. What it draws goes for the
// pet, with the threat a player's coming near gives and no more.
//
// The owner's exemptions are the pet's: a GM's #aggro off or Toggle Invis, safe
// mode, dead, loading. A merc's pet draws no one, as its merc doesn't, and a heal
// near a creature draws it to the healed player alone (healAggroLocked).
//
// A pet that never fights (petFights: a contraption, a swamp friend, a wizard's
// plain familiar, a never_attacks row's) draws no one: jibrish, 2026-12-29,
// "non-combat pets shouldn't pull line of sight agro", "Any pet capable of combat
// should". One on passive still can, and does; so does a familiar's guardian.

// A pet whose owner has been away petAwayAfter (attend.go: no walk of a real
// way, no new chat line) draws no one either (jibrish, 2026-12-28): an invisible
// owner's visible pet would else pull a camp to itself for hours, its owner
// earning and never touched. An account a GM exempted there is never away. A
// fight already on goes on, and world.afk_minutes, the count's, is no part of it.

// petAwayAfter is how long its owner is away before a pet draws no one.
const petAwayAfter = 30 * time.Minute

// petLooksLocked adds to looks each pet's of the players already in it, the
// animal kept beside it too (stackcharm.go). Must be called with the lock held.
func (w *World) petLooksLocked(looks []aggroLook, now time.Time) []aggroLook {
	if len(w.pets) == 0 && len(w.sidePets) == 0 {
		return looks
	}
	for _, l := range looks { // the players', as the range was taken before any is added
		if l.p.GMHidden {
			continue
		}
		for _, ps := range [...]*petState{w.pets[l.p.ServerID], w.sidePets[l.p.ServerID]} {
			if ps != nil && ps.owner == l.p && ps.npc != nil && !ps.npc.Dead && ps.npc.petFights() && !w.awayForLocked(l.p, petAwayAfter, now) {
				looks = append(looks, aggroLook{p: l.p, pet: ps.npc})
			}
		}
	}
	return looks
}

// lookDrawsLocked reports a creature the look's player, or its pet, draws on
// sight now. Must be called with the lock held.
func (w *World) lookDrawsLocked(npc *NPC, l *aggroLook, now time.Time) bool {
	pet := l.pet
	if pet == nil {
		return w.drawsLocked(npc, l.p, now, true)
	}
	if pet.Dead || w.NPCs[pet.ServerID] != pet || !w.npcsShareLocked(npc, pet) {
		return false
	}
	if challengeBars(npc, pet.ServerID) {
		// it takes no hate from the pet (a Metal Moogie, metalmoogie.go; another
		// party's creature, reserve.go): it would be drawn anew at every look
		return false
	}
	return w.drawsAtLocked(npc, l.p, pet.invisible(), pet.World, pet.X, pet.Y, pet.Z, now, true)
}

// petDrawLocked sets npc on the pet that drew it, as drawLocked does on a
// player. Must be called with the lock held.
func (w *World) petDrawLocked(npc, pet *NPC, owner *Player) {
	away := math.Sqrt(float64(aggroDist2(npc, pet.X, pet.Y, pet.Z)))
	w.addThreatLocked(npc, pet.ServerID, 1)
	w.companionJoinLocked(npc, pet.ServerID)
	log.Printf("Aggro: %s (level %d) attacks %s, the pet of %s (level %d), from %.1f away",
		npc.Name, npc.Level, pet.Name, owner.Name, owner.Level, away)
}
