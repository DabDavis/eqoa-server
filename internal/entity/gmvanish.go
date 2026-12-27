package entity

// gmvanish.go — /gminvis (the owner, 2026-12-22: "a Gm only invisible mode, this
// makes us untargetable, players cant see it, no visible graphic and players run
// through"; handlers/gminvis.go has the command and who may).
//
// Toggle Invis (GMHidden) hides the body alone: the GM keeps its slot in every
// client's view, so it can still be targeted and bumped into. A vanished GM
// (GMVanished) is in no other client's view at all (viewCandidatesLocked): one
// that held it is told it left (MarkRemoved), so there is no body, no name, no
// target and nothing to collide with. Other GMs are clients like any other. What
// it owns (pets, mercenaries, a familiar) goes with it, since a pet at heel would
// show where it stands; its own client sees all as before.
//
// GMVanished always comes with GMHidden, which keeps creatures, the who list and
// the rest of Toggle Invis's rules off it. No action ends it: /gminvis again does,
// or Toggle Invis, or a logout. A restart that keeps the players keeps it
// (keepgm.go).

// ToggleGMVanish turns the player's /gminvis over and reports it now, and whether
// there is such a player. Going on, every creature fighting it forgets it.
func (w *World) ToggleGMVanish(id EntityID) (on, ok bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.Players[id]
	if p == nil {
		return false, false
	}
	on = !p.GMVanished
	p.GMVanished, p.GMHidden = on, on
	if on {
		w.eachHaterLocked(func(npc *NPC) {
			if _, hated := npc.Threats[id]; hated || npc.CurrentEnemy == id {
				w.forgetLocked(npc, p)
			}
		})
	}
	return on, true
}

// vanishedFromLocked reports the player or NPC id out of viewer's view because it
// is, or belongs to, another player who is a vanished GM. Must be called with the
// lock held.
func (w *World) vanishedFromLocked(id EntityID, viewer *Player) bool {
	if n := w.NPCs[id]; n != nil {
		if n.Owner == 0 {
			return false
		}
		id = n.Owner
	}
	p := w.Players[id]
	return p != nil && p.GMVanished && p != viewer
}
