package entity

import (
	"testing"
)

// A spell that helps, given an area round its caster (a GM's row, as a
// paladin's self buff had on Heirloom on 2026-12-08), passes over its caster's
// foes (area.go's areaFoeLocked): the duel opponent and the opponent's pet, a
// flagged PvP foe and its pet. A friend and a friend's pet in the same area are
// still helped; and with no fight between them the same cast reaches the
// player it passed over (the control).

// mendingHeart is a self heal of 250 a GM's row lays round its caster within 30.
func mendingHeart() CastSpell {
	sp := spellOf(9101, 0, "Mending Heart", "Self, Increase Hitpoints by 250")
	sp.Area = sp.Area.With(AreaRule{Centre: AreaRuleCaster, Radius: 30})
	return sp
}

// areaFoeLayout is the rig's caster, hurt, with a player 10 off and its pet 8
// off, and a friend 12 off and its pet 6 off, every one hurt.
func areaFoeLayout(t *testing.T) (r *areaRig, foe *Player, foePet *NPC, friend *Player, friendPet *NPC) {
	t.Helper()
	r = newAreaRig(t)
	r.p.HP = 1000
	foe = r.player(1002, "Foe", 1010, 1000)
	friend = r.player(1003, "Friend", 1012, 1000)
	foePet = r.petOf(foe, 2001, 1008, 1000)
	friendPet = r.petOf(friend, 2002, 1006, 1000)
	return
}

// startAreaDuel puts a and b in a duel that has begun.
func startAreaDuel(w *World, a, b *Player) {
	w.duels.add(&Duel{ID: 1, A: a.ServerID, B: b.ServerID, Phase: duelOn, World: a.World})
}

func TestAHelpingAreaPassesOverTheDuelOpponent(t *testing.T) {
	r, foe, foePet, friend, friendPet := areaFoeLayout(t)
	startAreaDuel(r.w, r.p, foe)
	r.cast(t, mendingHeart(), 0)
	if r.p.HP != 1250 || friend.HP != 750 || friendPet.HP != 350 {
		t.Errorf("helped: the caster to %d, the friend to %d, its pet to %d; want 1250, 750, 350", r.p.HP, friend.HP, friendPet.HP)
	}
	if foe.HP != 500 || foePet.HP != 100 {
		t.Errorf("the duel opponent healed to %d and its pet to %d; want 500 and 100", foe.HP, foePet.HP)
	}

	// the control: no duel, and the same cast heals that player and its pet
	r, foe, foePet, _, _ = areaFoeLayout(t)
	r.cast(t, mendingHeart(), 0)
	if foe.HP != 750 || foePet.HP != 350 {
		t.Errorf("with no duel the player healed to %d and its pet to %d; want 750 and 350", foe.HP, foePet.HP)
	}
}

func TestAHelpingAreaPassesOverAFlaggedFoe(t *testing.T) {
	r, foe, foePet, friend, _ := areaFoeLayout(t)
	r.w.pvpAllowed = true
	r.p.pvp.on, foe.pvp.on = true, true
	r.cast(t, mendingHeart(), 0)
	if foe.HP != 500 || foePet.HP != 100 {
		t.Errorf("the flagged foe healed to %d and its pet to %d; want 500 and 100", foe.HP, foePet.HP)
	}
	if friend.HP != 750 {
		t.Errorf("the unflagged friend healed to %d, want 750", friend.HP)
	}

	// the control: flagged, but grouped with the caster, it is no foe
	r, foe, _, _, _ = areaFoeLayout(t)
	r.w.pvpAllowed = true
	r.p.pvp.on, foe.pvp.on = true, true
	r.w.groups = map[uint32]*Group{7: {ID: 7, Members: []EntityID{r.p.ServerID, foe.ServerID}}}
	r.p.GroupID, foe.GroupID = 7, 7
	r.cast(t, mendingHeart(), 0)
	if foe.HP != 750 {
		t.Errorf("a flagged group member healed to %d, want 750", foe.HP)
	}
}

// A group's heal passes over a group member its caster duels: the other member
// and its pet are healed, the opponent and its pet not.
func TestAGroupHealPassesOverAGroupMemberInADuel(t *testing.T) {
	r, foe, foePet, friend, friendPet := areaFoeLayout(t)
	r.w.groups = map[uint32]*Group{7: {ID: 7, Members: []EntityID{r.p.ServerID, foe.ServerID, friend.ServerID}}}
	r.p.GroupID, foe.GroupID, friend.GroupID = 7, 7, 7
	startAreaDuel(r.w, r.p, foe)
	heal := 250 + 25 // and 25% of CHA 100
	r.cast(t, tideOfLife(), r.p.ServerID)
	if friend.HP != 500+heal || friendPet.HP != 100+heal {
		t.Errorf("the group member healed to %d and its pet to %d; want %d and %d", friend.HP, friendPet.HP, 500+heal, 100+heal)
	}
	if foe.HP != 500 || foePet.HP != 100 {
		t.Errorf("the member in the duel healed to %d and its pet to %d; want 500 and 100", foe.HP, foePet.HP)
	}
}

// A duel begun while the cast was on its way: the area chose the player as it
// began, and the landing passes over it all the same.
func TestAHelpingAreaPassesOverADuelBegunDuringTheCast(t *testing.T) {
	r, foe, foePet, friend, _ := areaFoeLayout(t)
	sp := mendingHeart()
	r.p.Casting, r.p.Lockouts = nil, nil
	if !r.w.StartCast(r.sess, sp, 0xFFFFFFFF, r.t0) {
		t.Fatal("the heal did not begin")
	}
	startAreaDuel(r.w, r.p, foe)
	r.w.mu.Lock()
	r.w.castSystem(r.t0.Add(sp.CastTime + castLand))
	r.w.mu.Unlock()
	if foe.HP != 500 || foePet.HP != 100 {
		t.Errorf("the opponent healed to %d and its pet to %d; want 500 and 100", foe.HP, foePet.HP)
	}
	if friend.HP != 750 {
		t.Errorf("the friend healed to %d, want 750", friend.HP)
	}
}
