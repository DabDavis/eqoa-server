package entity

import (
	"testing"
	"time"
)

// secondFoe puts another creature beside the fight's, in the player's view, and
// returns it with its object id.
func (f *fight) secondFoe() (*NPC, uint32) {
	n := &NPC{ServerID: 2003, Name: "Eel", Level: 15, HP: 100000, MaxHP: 100000, X: 100, Y: 10, Z: 102}
	f.w.NPCs[n.ServerID] = n
	vs := GetOrCreateVisibility(f.sess)
	vs.ChannelEntity[1], vs.ChannelObjectID[1] = n.ServerID, 0x0131_3012
	return n, 0x0131_3012
}

// hitsOn counts the hits told on an object.
func (f *fight) hitsOn(t *testing.T, id uint32) (n int) {
	for _, d := range f.damage(t) {
		if d[2] == int64(id) {
			n++
		}
	}
	return n
}

// A round in hand lands whole on the creature it was swung at when its player
// names another target after its first hit (Live petition 8371; a guide of 2006:
// "the damage still hits the previous mob even when you are targeting the new
// one"), or none; the fight is over with its last hit, the round that comes next,
// with the client's swing timer, is the new target's, and the old one is struck no
// more. Until 2026-12-30 the hits left went with the target.
func TestARoundInHandLandsWhereItWasSwung(t *testing.T) {
	for _, next := range []string{"another creature", "no target"} {
		f := newFight(t)
		eel, eelID := f.secondFoe()
		f.w.SetTarget(f.p.ServerID, f.npcID)
		f.p.AutoAttack = true
		f.w.EngageAttack(f.sess, f.npcID, swing6s, f.t0)
		f.tick(300 * time.Millisecond)
		f.tick(600 * time.Millisecond)
		if n := f.hitsOn(t, f.npcID); n != 1 {
			t.Fatalf("%s: %d hits 0.6 s into the round, want 1", next, n)
		}
		id := eelID
		if next == "no target" {
			id = noTargetObject
		}
		f.w.StopAttackOnRetarget(f.sess, id)
		f.w.SetTarget(f.p.ServerID, id)
		if f.p.AutoAttack {
			t.Errorf("%s: the button left up", next)
		}
		for at := 700 * time.Millisecond; at <= 3*time.Second; at += 100 * time.Millisecond {
			f.tick(at)
			if want := at < 2400*time.Millisecond; f.p.Attacking() != want || (f.p.AttackTarget != 0) != want {
				t.Fatalf("%s: at %v attacking %v, its target %d", next, at, f.p.Attacking(), f.p.AttackTarget)
			}
		}
		if n := f.hitsOn(t, f.npcID); n != 4 || eel.HP != eel.MaxHP {
			t.Fatalf("%s: %d hits on the creature it was swung at, want the quad's 4; the other's health %d", next, n, eel.HP)
		}
		if next == "no target" {
			f.tick(12 * time.Second)
			if n := f.hitsOn(t, f.npcID); n != 4 {
				t.Errorf("%d hits with nothing targeted, want 4", n)
			}
			continue
		}
		// the button pressed on the new target within the swing: no 0x000F, its round on the timer's end
		f.p.AutoAttack, f.p.buttonUpAt = true, f.t0.Add(time.Second)
		for at := 3 * time.Second; at < 6*time.Second; at += 100 * time.Millisecond {
			f.tick(at)
		}
		if eel.HP != eel.MaxHP {
			t.Fatal("the new target struck before the swing timer ran out")
		}
		for at := 6 * time.Second; at <= 9*time.Second; at += 100 * time.Millisecond {
			f.tick(at)
		}
		if a, b := f.hitsOn(t, f.npcID), f.hitsOn(t, eelID); a != 4 || b != 4 {
			t.Errorf("%d hits on the old target and %d on the new after the next round, want 4 and 4", a, b)
		}
	}
}

// What a player leaves is only a round begun: a press whose button is not read
// yet, or a fight between its rounds, ends with the target as before; a target
// that dies, or that the player leaves out of reach, takes no more; the old target
// named again goes on from the client's timer, no hit twice; and a quick press
// (0x000F) on the new one takes the round it left with it, so no client strikes two
// creatures at once.
func TestOnlyARoundBegunIsLeft(t *testing.T) {
	start := func() (*fight, *NPC, uint32) {
		f := newFight(t)
		eel, id := f.secondFoe()
		f.w.SetTarget(f.p.ServerID, f.npcID)
		f.p.AutoAttack = true
		f.w.EngageAttack(f.sess, f.npcID, swing6s, f.t0)
		return f, eel, id
	}
	run := func(f *fight, from, to time.Duration) {
		for at := from; at <= to; at += 100 * time.Millisecond {
			f.tick(at)
		}
	}

	f, _, id := start() // the button not read yet
	f.w.StopAttackOnRetarget(f.sess, id)
	if f.p.AttackTarget != 0 {
		t.Error("a press with no round begun kept its fight")
	}
	run(f, 0, 4*time.Second)
	if n := f.hitsOn(t, f.npcID); n != 0 {
		t.Errorf("%d hits of a round that never began", n)
	}

	f, _, id = start() // between two rounds
	run(f, 300*time.Millisecond, 3*time.Second)
	f.w.StopAttackOnRetarget(f.sess, id)
	if f.p.AttackTarget != 0 || f.hitsOn(t, f.npcID) != 4 {
		t.Errorf("a fight between rounds: target %d, %d hits", f.p.AttackTarget, f.hitsOn(t, f.npcID))
	}

	f, _, id = start() // it falls to someone else
	run(f, 300*time.Millisecond, 600*time.Millisecond)
	f.w.StopAttackOnRetarget(f.sess, id)
	f.npc.Dead = true
	run(f, 700*time.Millisecond, 3*time.Second)
	if n := f.hitsOn(t, f.npcID); n != 1 || f.p.AttackTarget != 0 {
		t.Errorf("a corpse was struck: %d hits, target %d", n, f.p.AttackTarget)
	}

	f, _, id = start() // left out of reach after the second hit, back too late
	run(f, 300*time.Millisecond, 600*time.Millisecond)
	f.w.StopAttackOnRetarget(f.sess, id)
	run(f, 700*time.Millisecond, 1100*time.Millisecond)
	f.p.X = 60
	run(f, 1200*time.Millisecond, 3*time.Second)
	f.p.X = 100
	run(f, 3100*time.Millisecond, 5*time.Second)
	if n := f.hitsOn(t, f.npcID); n != 2 || f.p.AttackTarget != 0 {
		t.Errorf("%d hits with the player gone after two, target %d", n, f.p.AttackTarget)
	}

	f, _, id = start() // the old target again, the button pressed again
	run(f, 300*time.Millisecond, 600*time.Millisecond)
	f.w.StopAttackOnRetarget(f.sess, id)
	f.w.SetTarget(f.p.ServerID, id)
	run(f, 700*time.Millisecond, 900*time.Millisecond)
	f.w.StopAttackOnRetarget(f.sess, f.npcID)
	f.w.SetTarget(f.p.ServerID, f.npcID)
	f.p.AutoAttack, f.p.buttonUpAt = true, f.t0.Add(900*time.Millisecond)
	run(f, time.Second, 5900*time.Millisecond)
	if n := f.hitsOn(t, f.npcID); n != 4 {
		t.Errorf("%d hits before the timer ran out, want the round's 4", n)
	}
	run(f, 6*time.Second, 9*time.Second)
	if n := f.hitsOn(t, f.npcID); n != 8 {
		t.Errorf("%d hits after the next round, want 8", n)
	}

	f, eel, id := start() // a client that presses sooner than the game's
	run(f, 300*time.Millisecond, 600*time.Millisecond)
	f.w.StopAttackOnRetarget(f.sess, id)
	f.w.SetTarget(f.p.ServerID, id)
	f.p.AutoAttack = true
	f.w.EngageAttack(f.sess, id, swing6s, f.t0.Add(700*time.Millisecond))
	run(f, 800*time.Millisecond, 5400*time.Millisecond)
	if n := f.hitsOn(t, f.npcID); n != 1 || eel.HP != eel.MaxHP {
		t.Errorf("a quick press: %d hits on the old target, the new one's health %d", n, eel.HP)
	}
}
