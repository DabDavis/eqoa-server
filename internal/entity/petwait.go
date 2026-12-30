package entity

// petwait.go: a defensive pet that waits until someone is hurt
// (world.defensive_pets_wait, off unless set).
//
// SOE's patch note of March 3, 2004: "If the pet is in "defensive" mode, it will attack
// any target that damages someone in the group. If the pet is in "aggressive" mode, it
// will attack any target being attacked by someone in the group." A necromancer's guide
// of the time says the same: "Put pet on DEFENSIVE so he DOES NOT attack until i take
// dmg." Since 2026-11-07 a defensive pet goes in as soon as a group member attacks or a
// creature turns on one, as an aggressive one does, and players' pets ran out to meet
// what was pulled and woke what they passed (Live petitions 7148, 7953, 8143, 8227,
// 8272, 8427).
//
// With the switch on, a defensive pet takes on only what has damaged it, its owner, a
// player of the owner's group or another pet of it, in the fight that creature is in. A
// wizard's guardian, "defensive" by its mastery's own words, waits until it or its master is
// hurt. A pet told to attack goes, one in a fight stays in it, and the other stances are as
// they were. A practice dummy keeps no hate list, so it calls no defensive pet.

// noteHurtLocked keeps that n took hit points from the player or pet id, until its hate
// list ends (addSingleThreatLocked begins a new one). Must be called with the lock held.
func (n *NPC) noteHurtLocked(id EntityID, lost int) {
	if lost <= 0 || n.hurt[id] {
		return
	}
	if n.hurt == nil {
		n.hurt = make(map[EntityID]bool)
	}
	n.hurt[id] = true
}

// npcHurtsPetLocked takes n hit points off a pet for a creature's hit, as damagePlayerFromNPCLocked
// does off a player. Must be called with the lock held.
func (w *World) npcHurtsPetLocked(npc, pet *NPC, n int) {
	before := pet.HP
	pet.HP = w.dpsTakeHPLocked(pet, n)
	npc.noteHurtLocked(pet.ServerID, before-pet.HP)
}

// SetDefensivePetsWait is whether a defensive pet waits until someone is hurt
// (world.defensive_pets_wait).
func (w *World) SetDefensivePetsWait(on bool) {
	w.mu.Lock()
	w.petsWait = on
	w.mu.Unlock()
}

// hurtPetsSideLocked reports a creature that has damaged ps's pet, its owner, or a player
// or pet of the owner's group in the fight it is in. Must be called with the lock held.
func (w *World) hurtPetsSideLocked(ps *petState, npc *NPC) bool {
	if len(npc.hurt) == 0 || len(npc.Threats) == 0 {
		return false
	}
	if npc.hurt[ps.npc.ServerID] || w.hurtPlayersSideLocked(ps.owner.ServerID, npc) {
		return true
	}
	if ps.owner.GroupID == 0 {
		return false
	}
	g := w.groups[ps.owner.GroupID]
	if g == nil {
		return false
	}
	for _, id := range g.Members {
		if w.hurtPlayersSideLocked(id, npc) {
			return true
		}
	}
	return false
}

// hurtPlayersSideLocked is hurtPetsSideLocked of one player and what is out beside him:
// his pet and the animal kept beside it (stackcharm.go). Must be called with the lock held.
func (w *World) hurtPlayersSideLocked(id EntityID, npc *NPC) bool {
	if npc.hurt[id] {
		return true
	}
	for _, ps := range [...]*petState{w.pets[id], w.sidePets[id]} {
		if ps != nil && ps.npc != nil && npc.hurt[ps.npc.ServerID] {
			return true
		}
	}
	return false
}

// petStanceSaysLocked is what a pet put on a stance is told of it. Must be called with the
// lock held.
func (w *World) petStanceSaysLocked(s petStance) string {
	if s == petDefensive && w.petsWait {
		return "Your pet is defensive: it fights what has hurt you, it or your group."
	}
	return petStanceWords[s]
}
