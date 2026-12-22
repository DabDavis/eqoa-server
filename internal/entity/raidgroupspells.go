package entity

// raidgroupspells.go — whom a group spell reaches in a raid (the owner, 2026-12-22, of
// one server: "make sure group buffs are not firing off on the entire raid group in a
// raid, only their 4 man group"; asked which of the group's spells, "All group spells").
//
// A raid is one Group (raid.go), so a group spell reaches every member of it in range.
// With world.raid_group_spells_of_four on, one cast in a raid (raidingLocked: a raised
// flag, or past four) reaches its caster's own group number alone (raidsubgroups.go), with
// their pets and their mercs: buffs, songs, heals, power, cures, a group's share of a
// drain or a song, a totem's group pulse, and the group heals of procs and worn items. An
// area that is its target's group (SpellArea.GroupOfTarget) reaches the target's number.
// A member moved to another group is reached with that one from the next cast or pulse;
// an effect already on it runs its time.
//
// Still the whole raid's, on or off: group gates and evacuations (gates.go), Call of the
// Hero (callhero.go) and group resurrections (resurrect.go). A pet's and a merc's own
// spells keep to the group number on every server (petgroupheal.go, merccall.go).
//
// Off, the default, a group spell reaches the whole raid.

// SetRaidGroupSpellsOfFour sets whether a group spell in a raid reaches its caster's
// group number alone (the file's doc).
func (w *World) SetRaidGroupSpellsOfFour(on bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.raidSpellsOfFour = on
}

// spellGroupHasLocked is the test of whom p's group spells reach among its group's
// members, players and mercs (a merc by its owner's number); nil when they reach all of
// them. Must be called with the lock held.
func (w *World) spellGroupHasLocked(p *Player) func(id EntityID) bool {
	g := w.groups[p.GroupID]
	if !w.raidSpellsOfFour || p.GroupID == 0 || !raidingLocked(g) {
		return nil
	}
	subs := w.subgroupsLocked(g)
	own := subs[p.ServerID]
	return func(id EntityID) bool {
		if n := w.NPCs[id]; n.isMerc() {
			if n.merc.owner == nil {
				return false
			}
			id = n.merc.owner.ServerID
		}
		return id == p.ServerID || own != 0 && subs[id] == own
	}
}

// spellGroupLocked is the players of p's group its group spells reach, itself among
// them; none out of a group. Must be called with the lock held.
func (w *World) spellGroupLocked(p *Player) []*Player {
	members := w.groupMembersLocked(p)
	has := w.spellGroupHasLocked(p)
	if has == nil {
		return members
	}
	var out []*Player
	for _, m := range members {
		if has(m.ServerID) {
			out = append(out, m)
		}
	}
	return out
}
