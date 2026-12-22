package entity

// merccall.go — what a merc may take on: only what its owner called it to
// (GM ticket 1959, approved by the owner 2026-11-13: "Mercenaries
// should not attack unless the player does a hostile action, or performs a
// heal on someone in combat (So healer mercs engage when the player heals
// someone). Hostile behavior should be removed for mercenaries and mercenary
// pets, but not regular player pets.").
//
// An owner calls his mercs onto a creature by:
//   - a hostile act on it: his auto-attack on it, a hit, a ranged shot, a
//     harmful spell or art landing or resisted (updateAggro with him the
//     attacker: a charm, a taunt, a pickpocket caught too);
//   - a heal or a beneficial spell landing on one (a player, a merc, a pet)
//     a creature is fighting: that creature (landOnPlayerLocked,
//     landOnPetLocked).
//
// A call holds until the creature dies, or its fight is over (no enemy, no
// hate left: it went home). No merc fights on its own any more for its
// owner's group or raid, for a creature with its owner on its hate list (one
// that aggroed on him), nor by its stance: aggressive is assist now.
//
// Self-defence (the decision taken with 1959): a merc fights back what is
// fighting IT (the creature's enemy the merc itself), and its pet what is
// fighting the pet or its merc; never on another's behalf, its owner's
// included, until its owner acts.
//
// Its heals (mercHealTurnLocked) wait the same way: while a creature fights
// one of its own team (its owner, itself, its owner's mercs) the merc heals
// only once its owner has a called fight (mercFightCalledLocked) or the merc
// itself is fought; out of a fight it tops them up as before, which angers
// no one.
//
// An aggressive merc (GM ticket 2025, approved by the owner: "Mercenaries
// should assist group members when they commit an action if on the right stance,
// such as aggressive. If a group member needs heals, they should help heal them.
// If they attack, they should to. Same with when the player does") answers its
// owner's group mates' calls as its owner's: the other players of the group it is
// in (mercGroupMatesLocked), in a raid those of its owner's group number alone
// (raidsubgroups.go; the owner's rule of 2026-11-13, "not the whole raid", kept),
// in its world, none in a fight that is its own (ownfight.go: a duel, Mr. Moogie's
// challenge, the PvP flag). A mate's auto-attack's target, a creature a mate did a
// hostile act on, one fighting someone a mate healed or helped: it takes them on
// (mercCalledForLocked); and its heals reach the mates and their mercs
// (mercHealTeamLocked). Passive and assist keep the owner's call and the owner's
// own heals alone. Nothing it takes on is uncalled: no group mate's call, no
// fight of the merc's.
//
// Its buffs reach further than its heals (a GM's request, 2026-11-28: "Mercs
// should buff the group (NOT raid group) on defensive and aggressive. Other
// players in the normal group should receive these buffs and other mercs"): on
// assist or aggressive a merc in a plain group keeps its buffs, one target's,
// its group's and its songs, on the whole of it, the other players and their
// mercs as its owner's own (mercBuffTeamLocked). Until then its single-target
// buffs were its owner's own on any stance, and its group's reached the mates
// on aggressive alone, never cast for one who lacked them. A raid (a raised
// flag, or past GroupWindowSize: raidingLocked) is as it was, the owner's rule
// of 2026-11-13: its buffs its owner's own, but an aggressive one's group buffs
// and songs, which land where its heals do, on its owner's group number
// (petition 2805). Passive keeps every buff its owner's own.

// mercCallLocked records p's call onto npc for his mercs, when he has any.
// Must be called with the lock held.
func (w *World) mercCallLocked(p *Player, npc *NPC) {
	if p == nil || npc == nil || npc.Dead || npc.gukProp != nil || npc.Owner != 0 || npc.isMerc() || !w.mercCallsHeardLocked(p) {
		return
	}
	if w.mercCalls == nil {
		w.mercCalls = map[EntityID]map[EntityID]bool{}
	}
	calls := w.mercCalls[p.ServerID]
	if calls == nil {
		calls = map[EntityID]bool{}
		w.mercCalls[p.ServerID] = calls
	}
	calls[npc.ServerID] = true
}

// mercCallsHeardLocked reports a merc that may answer p's calls: his own, or
// one in his group (an aggressive one answers a group mate's: the file's doc).
// Must be called with the lock held.
func (w *World) mercCallsHeardLocked(p *Player) bool {
	if len(w.mercs[p.ServerID]) > 0 {
		return true
	}
	g := w.groups[p.GroupID]
	if p.GroupID == 0 || g == nil {
		return false
	}
	for _, id := range g.Members {
		if w.NPCs[id].isMerc() {
			return true
		}
	}
	return false
}

// mercCallHelpLocked is p's heal or beneficial spell landing on id: each
// creature fighting id (its enemy, or id on its hate list, in a fight and not
// on its way home) within healHateReach of where id stands is called. Must be
// called with the lock held.
func (w *World) mercCallHelpLocked(p *Player, id EntityID, world uint8, x, z float32) {
	if p == nil || !w.mercCallsHeardLocked(p) || w.SpatialIndex == nil {
		return
	}
	for _, nid := range w.SpatialIndex.QueryRadius(x, z, healHateReach) {
		npc := w.NPCs[nid]
		if npc == nil || npc.Dead || npc.World != world || npc.CurrentEnemy == 0 || npc.chase.returning {
			continue
		}
		if _, hates := npc.Threats[id]; hates || npc.CurrentEnemy == id {
			w.mercCallLocked(p, npc)
		}
	}
}

// mercCalledLocked reports npc called by the owner (the file's doc); a call
// whose creature died or whose fight is over is let go. Must be called with
// the lock held.
func (w *World) mercCalledLocked(owner *Player, npc *NPC) bool {
	if owner == nil || npc == nil {
		return false
	}
	calls := w.mercCalls[owner.ServerID]
	if !calls[npc.ServerID] {
		return false
	}
	if npc.Dead || npc.chase.returning || npc.CurrentEnemy == 0 && len(npc.Threats) == 0 &&
		!w.icetombIgnoresThreatLocked(npc) {
		delete(calls, npc.ServerID)
		if len(calls) == 0 {
			delete(w.mercCalls, owner.ServerID)
		}
		return false
	}
	return true
}

// mercForgetCallsLocked lets go of every call onto the creature (its death).
// Must be called with the lock held.
func (w *World) mercForgetCallsLocked(id EntityID) {
	for o, calls := range w.mercCalls {
		delete(calls, id)
		if len(calls) == 0 {
			delete(w.mercCalls, o)
		}
	}
}

// mercFightCalledLocked reports its owner's fight one the merc is in: its
// owner's auto-attack on, or a call onto, a creature still fighting. Must be
// called with the lock held.
func (w *World) mercFightCalledLocked(ms *mercState) bool {
	o := ms.owner
	if o.Attacking() {
		if t := w.NPCs[o.AttackTarget]; t != nil && w.attackEngagedLocked(o, t) {
			return true
		}
	}
	for _, p := range append([]*Player{o}, w.mercGroupMatesLocked(ms)...) {
		if p != o && p.Attacking() {
			if t := w.NPCs[p.AttackTarget]; t != nil && w.attackEngagedLocked(p, t) {
				return true
			}
		}
		for id := range w.mercCalls[p.ServerID] {
			if w.mercCalledLocked(p, w.NPCs[id]) {
				return true
			}
		}
	}
	return false
}

// mercGroupMatesLocked is the other players whose calls an aggressive merc
// answers (the file's doc): mercGroupPlayersLocked; none for a merc of another
// stance. Must be called with the lock held.
func (w *World) mercGroupMatesLocked(ms *mercState) []*Player {
	if ms.stance != MercAggressive {
		return nil
	}
	return w.mercGroupPlayersLocked(ms)
}

// mercGroupPlayersLocked is the other players of the group the merc is in, in
// a raid those of its owner's group number, where it stands (its world, and an
// instanced world's instance: two homes are one world), none in a fight of its
// own; none for a merc out of its owner's group. Must be called with the lock
// held.
func (w *World) mercGroupPlayersLocked(ms *mercState) []*Player {
	o := ms.owner
	if o == nil || !w.mercInOwnGroupLocked(ms) {
		return nil
	}
	g := w.groups[o.GroupID]
	var subs map[EntityID]uint8
	if g.isRaid() || g.flagged {
		subs = w.subgroupsLocked(g)
	}
	var out []*Player
	for _, id := range g.Members {
		p := w.Players[id]
		if p == nil || p == o || !w.npcSharesLocked(ms.npc, p) || w.ownFightLocked(p) {
			continue
		}
		if subs != nil && subs[id] != subs[o.ServerID] {
			continue
		}
		out = append(out, p)
	}
	return out
}

// mercCalledForLocked reports npc one the merc may take on by a call: its
// owner's, or a group mate's (mates, mercGroupMatesLocked: his auto-attack on
// it or his call). Must be called with the lock held.
func (w *World) mercCalledForLocked(ms *mercState, mates []*Player, npc *NPC) bool {
	if w.mercCalledLocked(ms.owner, npc) {
		return true
	}
	for _, p := range mates {
		if p.Attacking() && p.AttackTarget == npc.ServerID && w.attackEngagedLocked(p, npc) || w.mercCalledLocked(p, npc) {
			return true
		}
	}
	return false
}

// mercCallMaps is the calls of the merc's owner and of its group mates, those
// who have any; mercNoCall reports id on none of them, nor under a mate's
// auto-attack: mercCalledForLocked says no of it, and lets go of no call that
// is over. It is asked of every creature round the merc, before the tests that
// cost more.
func (w *World) mercCallMaps(ms *mercState, mates []*Player) (calls []map[EntityID]bool) {
	if c := w.mercCalls[ms.owner.ServerID]; len(c) > 0 {
		calls = append(calls, c)
	}
	for _, p := range mates {
		if c := w.mercCalls[p.ServerID]; len(c) > 0 {
			calls = append(calls, c)
		}
	}
	return calls
}

func mercNoCall(calls []map[EntityID]bool, mates []*Player, id EntityID) bool {
	for _, c := range calls {
		if c[id] {
			return false
		}
	}
	for _, p := range mates {
		if p.AttackTarget == id {
			return false
		}
	}
	return true
}

// mercHealTeamLocked is whom the merc's heals and power gifts reach: its own
// team, and for an aggressive merc its group mates (mercGroupMatesLocked) and
// their mercs. Must be called with the lock held.
func (w *World) mercHealTeamLocked(ms *mercState) []mercMate {
	return w.mercTeamWithLocked(ms, w.mercGroupMatesLocked(ms))
}

// mercBuffsGroupLocked reports a merc that keeps its buffs on its whole group
// (the file's doc): on assist or aggressive, in its owner's group, that group
// no raid. Must be called with the lock held.
func (w *World) mercBuffsGroupLocked(ms *mercState) bool {
	return ms.owner != nil && ms.stance != MercPassive && w.mercInOwnGroupLocked(ms) && !raidingLocked(w.groups[ms.owner.GroupID])
}

// mercBuffTeamLocked is whom the merc keeps its buffs on (the file's doc): its
// own team, and where it buffs its whole group (mercBuffsGroupLocked) the
// other players and their mercs. Must be called with the lock held.
func (w *World) mercBuffTeamLocked(ms *mercState) []mercMate {
	if !w.mercBuffsGroupLocked(ms) {
		return w.mercOwnTeamLocked(ms)
	}
	return w.mercTeamWithLocked(ms, w.mercGroupPlayersLocked(ms))
}

// mercSpellTeamLocked is whom a beneficial spell of the merc's may land on: a
// heal's or a power gift's mercHealTeamLocked, a buff's mercBuffTeamLocked;
// a group's buff or song (group) in a raid its heals' (the file's doc). Must be
// called with the lock held.
func (w *World) mercSpellTeamLocked(ms *mercState, s *CastSpell, group bool) []mercMate {
	if mercHeals(s) || group && !w.mercBuffsGroupLocked(ms) {
		return w.mercHealTeamLocked(ms)
	}
	return w.mercBuffTeamLocked(ms)
}

// mercTeamHas reports id one of team.
func mercTeamHas(team []mercMate, id EntityID) bool {
	for _, mm := range team {
		if mm.id() == id {
			return true
		}
	}
	return false
}

// mercTeamWithLocked is the merc's own team (mercOwnTeamLocked) with mates,
// those alive, and their mercs in its group, where it stands. Must be called
// with the lock held.
func (w *World) mercTeamWithLocked(ms *mercState, mates []*Player) []mercMate {
	out := w.mercOwnTeamLocked(ms)
	if len(mates) == 0 {
		return out
	}
	m := ms.npc
	mine := map[*Player]bool{}
	for _, p := range mates {
		mine[p] = true
		if !p.IsDead() && !p.respawnPending() {
			out = append(out, mercMate{p: p})
		}
	}
	for _, id := range w.groups[ms.owner.GroupID].Members {
		if n := w.NPCs[id]; n.isMerc() && n != m && !n.Dead && w.npcsShareLocked(n, m) && n.merc != nil && mine[n.merc.owner] {
			out = append(out, mercMate{n: n})
		}
	}
	return out
}

// mercHealHeldLocked reports the merc's heals held (the file's doc): a
// creature fighting one of its own team while its owner has no called fight
// and the merc itself is not fought. Must be called with the lock held.
func (w *World) mercHealHeldLocked(ms *mercState) bool {
	m := ms.npc
	team := map[EntityID]bool{}
	for _, mm := range w.mercHealTeamLocked(ms) {
		team[mm.id()] = true
	}
	fought := false
	for _, id := range w.mercAroundLocked(ms, petAssist) { // round its camp too (merccamp.go)
		npc := w.NPCs[id]
		if npc == nil || npc.Dead || npc.CurrentEnemy == 0 || npc.Owner != 0 {
			continue
		}
		if npc.CurrentEnemy == m.ServerID {
			return false // it is fought itself: it may heal (self-defence)
		}
		if team[npc.CurrentEnemy] {
			fought = true
		}
	}
	return fought && !w.mercFightCalledLocked(ms)
}
