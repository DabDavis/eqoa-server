package entity

import (
	"testing"
	"time"
)

// tauntadd.go for mercenaries: above 0 a merc's taunt adds what a player's of its class adds with
// the same record figure, no raise, margin or hold; at 0 it tops and holds as before. The figures
// are made up.

// mercTauntRig is a merc of class with a taunt of hate alone (200), beside a creature its owner has
// 5,000 hate on.
func mercTauntRig(t *testing.T, class, add int) (*mercRig, *mercState, CastSpell, *NPC) {
	t.Helper()
	r := newMercRig(t)
	fixDice(t)
	taunt := bookSpell(9601, "Test Provoke", 1, 0, 5*time.Second, 0, "Target, Increase Hate by 200")
	if !isTaunt(&taunt) {
		t.Fatal("the rig's taunt is no taunt")
	}
	ms := r.hire(r.kit(class, 0, 0, taunt), MercAssist)
	crab := r.creature("a test crab", 28, 3)
	crab.HP, crab.MaxHP = 1_000_000, 1_000_000
	r.w.mu.Lock()
	r.w.updateAggro(crab, r.p.ServerID, 5000)
	r.w.mu.Unlock()
	setTauntAdd(t, r.w, add)
	return r, ms, taunt, crab
}

func (r *mercRig) mercTaunt(ms *mercState, s CastSpell, t *NPC) {
	r.w.mu.Lock()
	r.w.mercHarmLocked(ms, &s, t, r.at(time.Second))
	r.w.mu.Unlock()
}

// A tank merc and another, at three settings: the hate a player's taunt of the class adds
// (TestTauntAddAddsItsHateAlone's figures), the creature left on the owner, no hold.
func TestTauntAddMercsAddAsAPlayer(t *testing.T) {
	cases := map[int]map[int]int64{100: {13: 290, 0: 305}, 137: {13: 397, 0: 417}, 251: {13: 728, 0: 764}}
	for add, byClass := range cases {
		for class, want := range byClass {
			r, ms, taunt, crab := mercTauntRig(t, class, add)
			r.mercTaunt(ms, taunt, crab)
			m := ms.npc.ServerID
			player := pctOf(pctOf(int64(playerTauntHate(200)), add), playerTauntHatePct(class))
			if got := crab.Threats[m]; got != want || got != player {
				t.Errorf("setting %d, class %d: the merc's hate %d, want %d (a player's: %d)", add, class, got, want, player)
			}
			if crab.CurrentEnemy != r.p.ServerID || crab.taunt != (tauntHold{}) {
				t.Errorf("setting %d, class %d: enemy %d (want the owner %d), hold %+v (want none)", add, class,
					crab.CurrentEnemy, r.p.ServerID, crab.taunt)
			}
		}
	}
	// the control at 0: on top, held
	r, ms, taunt, crab := mercTauntRig(t, 0, 0)
	r.mercTaunt(ms, taunt, crab)
	if m := ms.npc.ServerID; crab.CurrentEnemy != m || crab.taunt.by != m || crab.Threats[m] <= 5000 {
		t.Errorf("at 0: enemy %d, hold %+v, hate %d: want the merc on top, holding", crab.CurrentEnemy, crab.taunt, crab.Threats[m])
	}
}

// A merc's hold from before the setting went above 0 counts no more: one point over it takes the
// creature; and a player's taunt above 0 clears a merc's hold it finds.
func TestTauntAddOldMercHoldCountsNoMore(t *testing.T) {
	r, ms, taunt, crab := mercTauntRig(t, 0, 0)
	m := ms.npc.ServerID
	r.mercTaunt(ms, taunt, crab)
	if crab.taunt.by != m {
		t.Fatalf("at 0 the merc's taunt set no hold: %+v", crab.taunt)
	}
	setTauntAdd(t, r.w, 137)
	r.w.mu.Lock()
	r.w.updateAggro(crab, r.p.ServerID, int(crab.Threats[m]-crab.Threats[r.p.ServerID])+1)
	r.w.mu.Unlock()
	if crab.CurrentEnemy != r.p.ServerID {
		t.Errorf("one over a merc's old hold above 0: enemy %d, want the owner %d", crab.CurrentEnemy, r.p.ServerID)
	}

	r, ms, _, crab = mercTauntRig(t, 0, 137)
	crab.taunt = tauntHold{by: ms.npc.ServerID, until: holdNow().Add(time.Hour)} // one left from before
	r.w.mu.Lock()
	r.w.tauntHateLocked(crab, r.p.ServerID, 100, 105, r.p.Level)
	r.w.mu.Unlock()
	if crab.taunt != (tauntHold{}) {
		t.Errorf("a player's taunt above 0 left the merc's hold %+v", crab.taunt)
	}
}
