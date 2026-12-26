package entity

import (
	"testing"
	"time"
)

// A quest's attacker that waits (Live petition 6368) attacks no one before its
// time, seen or not, then is on its player though he is invisible; one struck
// first fights at once. The controls: one made with no wait attacks at once, and
// one whose player died meanwhile attacks no one.
func TestAQuestsAttackerStandsItsWait(t *testing.T) {
	SetModelRadii(map[uint32]float32{humanBody: humanRadius})
	t.Cleanup(func() { SetModelRadii(nil) })
	const wait = 10 * time.Second
	make1 := func(t *testing.T, wait time.Duration) (*aggroFix, *NPC) {
		f := newAggroFix(t, 10)
		f.p.Facing = 0
		f.npc(2101, "Bloodletter", 11, humanBody, 1300, 1300)
		id, _, ok := f.w.SpawnForQuestAfter("Bloodletter", f.p, true, 0, 1, wait)
		if !ok {
			t.Fatal("no copy")
		}
		return f, f.w.NPCs[id]
	}

	f, c := make1(t, 0)
	if !f.attacks(c) || len(f.w.questWaits) != 0 {
		t.Fatal("the control, no wait: it is not at the player")
	}

	f, c = make1(t, wait)
	c.EventAggro = true // one that attacks any player it sees
	now := time.Now()
	f.w.TickCount = aggroScanTicks + aggroScanPhase
	f.w.aggroSystem(now.Add(wait / 2))
	f.w.questWaitSystem(now.Add(wait / 2))
	if c.CurrentEnemy != 0 {
		t.Fatal("it attacked before its wait was over")
	}
	f.w.questWaitSystem(now.Add(wait + time.Second))
	if c.CurrentEnemy != f.p.ServerID || len(f.w.questWaits) != 0 || !c.questHeld.IsZero() {
		t.Fatalf("its wait over: enemy %d, %d still waiting, held %v", c.CurrentEnemy, len(f.w.questWaits), c.questHeld)
	}

	f, c = make1(t, wait)
	f.w.addThreatLocked(c, f.p.ServerID, 25)
	if c.CurrentEnemy != f.p.ServerID {
		t.Fatal("struck first, it did not fight")
	}
	f.w.questWaitSystem(time.Now())
	if len(f.w.questWaits) != 0 || !c.questHeld.IsZero() || c.Threats[f.p.ServerID] != 25 {
		t.Fatalf("struck first: %d still waiting, held %v, threat %v", len(f.w.questWaits), c.questHeld, c.Threats)
	}

	f, c = make1(t, wait)
	f.p.HP = 0
	f.w.questWaitSystem(time.Now().Add(wait + time.Second))
	if c.CurrentEnemy != 0 || len(f.w.questWaits) != 0 {
		t.Fatalf("its player dead: enemy %d, %d still waiting", c.CurrentEnemy, len(f.w.questWaits))
	}
}
