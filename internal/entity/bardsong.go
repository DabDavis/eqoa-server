package entity

// bardsong.go — a bard's songs are for people, not pets (Heirloom petition 4678,
// 2026-12-15, the owner's yes: "BRD spells hit group pets. Should not, its game
// breaking for AC debuff, STR/DEX buff, and heals to hit pets").
//
// A song that lands on a group or an area passes over every pet in it, its own
// singer's included: a class pet, a side pet, a charmed creature, a merc's pet.
// A mercenary is a member of its group and still takes it. A spell a bard aims
// at one pet by hand still lands on it, and another class's group spells reach
// pets as they did.

// songPassesPet reports a bard's group or area help that goes past the pet npc.
func songPassesPet(cs *castState, caster *Player, npc *NPC) bool {
	if caster == nil || caster.Class != classBard || npc == nil || npc.Owner == 0 || npc.isMerc() || cs.spell.Def.Harmful {
		return false
	}
	return cs.spell.Scope == 2 || cs.spell.Area.Centre != AreaNone
}

// songNeedsNoSight reports a bard's own song for its group that reaches every
// member within its radius, seen or not: any helpful group spell of a bard's
// that heals no hit points (the power songs, the Anthems, the speed songs).
// Slagbreath petition 7735: "bard power epic was not los was a set range for
// group all buff were that way for bards". Players of the time name only its
// range as what keeps a song off a group member (Allakhazam's EQOA forum,
// December 2004: such buffs "cannot be avoided unless you go out of range").
// A song that heals still needs its singer's sight, as every heal does (the
// owner, 2026-11-18), and so does a group spell an item casts.
func songNeedsNoSight(p *Player, s *CastSpell) bool {
	return p != nil && p.Class == classBard && !s.ItemCast && !s.Def.Harmful &&
		s.Def.Resurrects() == 0 && !healsTarget(s.Def.Effects)
}
