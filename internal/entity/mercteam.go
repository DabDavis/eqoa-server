package entity

import "github.com/eqoa/server/internal/session"

// mercteam.go — when a saved team of mercenaries may be called at the board
// (handlers/mercteam.go). The call itself is HireMercAt's, a place at a time,
// so a merc coming keeps the group place of the one it stands in for.

// mercTeamFightLine refuses a team in a fight (ours): its mercs come with
// full hit points and power and every ability ready.
const mercTeamFightLine = "Your mercenaries cannot change in a fight."

// mercTeamArenaLine refuses one where no merc goes (ctfaway.go; ours).
const mercTeamArenaLine = "Your mercenaries cannot change while they wait outside the arena."

// MercTeamRefusal is why the session's player may not call a saved team now,
// "" when it may: HireMercAt's refusals (in no world, dead, Hardcore, in the
// arena), each before anything is changed, and a fight of the player's or of
// any of its mercs'.
func (w *World) MercTeamRefusal(sess *session.Session) string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.sessionPlayerLocked(sess)
	switch {
	case p == nil || !sess.CharacterInWorld():
		return "You must be in the world to hire a mercenary."
	case p.IsDead() || p.respawnPending():
		return "The dead hire no one."
	case p.HardcoreBound():
		return hcMercWords
	case w.ctfKeepsOutLocked(p):
		return mercTeamArenaLine
	case w.mercsWaitOutsideLocked(p):
		return "Your mercenaries wait outside Icetomb. You can call a team when you leave."
	case p.Attacking() || w.fightingLocked(p) > 0 || w.mercsFoughtLocked(p):
		return mercTeamFightLine
	}
	return ""
}

// mercsFoughtLocked reports a creature fighting any of p's mercs out: its
// threat on one, or one its enemy. Must be called with the lock held.
func (w *World) mercsFoughtLocked(p *Player) bool {
	mine := map[EntityID]bool{}
	for _, ms := range w.mercsOfLocked(p) {
		mine[ms.npc.ServerID] = true
	}
	if len(mine) == 0 {
		return false
	}
	for _, npc := range w.NPCs {
		if npc.Dead || npc.Dummy != NotDummy {
			continue
		}
		if mine[npc.CurrentEnemy] {
			return true
		}
		for id := range mine {
			if _, hates := npc.Threats[id]; hates {
				return true
			}
		}
	}
	return false
}
