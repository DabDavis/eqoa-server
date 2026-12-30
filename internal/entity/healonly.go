package entity

// healonly.go keeps a heal apart from an attack on a creature's hate list.
//
// A heal puts its caster on the list of every creature fighting the one healed
// (healHateLocked), and a pet took everyone there for an attacker: a ranger who
// healed another group's tank sent the pets of its own group into that group's
// fight (Live petition 7810). SOE's patch note of March 3, 2004 has a defensive
// pet "attack any target that damages someone in the group" and an aggressive
// one "any target being attacked by someone in the group"; the owner, 2026-11-07:
// "if a group member(or their pets) attacks or is attacked". Healing a stranger is
// neither. The healer's hate itself stays as it is, and a creature that turns on
// the healer is fought as before (fightsGroupMate).

// newHateList begins a creature's hate list, with room for n: the marks kept beside one
// (whose place on it is a heal's alone, whom the creature has damaged) are the old list's.
func (n *NPC) newHateList(room int) {
	n.Threats = make(map[EntityID]int64, room)
	n.healOnly, n.hurt = nil, nil // petwait.go
}

// struckBy reports a player or creature on n's hate list for more than healing
// what n fights: a hit, a taunt, a harmful spell.
func (n *NPC) struckBy(id EntityID) bool {
	_, listed := n.Threats[id]
	return listed && !n.healOnly[id]
}

// noteHealOnly keeps id as on n's hate list for its heals alone, until it does
// anything else to n (addSingleThreatLocked). Nothing when id is not on the list.
func (n *NPC) noteHealOnly(id EntityID) {
	if _, listed := n.Threats[id]; !listed {
		return
	}
	if n.healOnly == nil {
		n.healOnly = make(map[EntityID]bool)
	}
	n.healOnly[id] = true
}
