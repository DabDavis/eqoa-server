package entity

import (
	"testing"
	"time"
)

// rangePress is a rig whose owner presses attack once on a creature dist
// away (out of melee reach), the button held for hold, then up: the client's
// own swing timer meanwhile, a 0x00D8 every 2 s while the button is down
// (AutoAttackTick). It runs from the press for d and reports, every tick,
// the pet's and the merc's targets as seen through look.
type rangePress struct {
	r     *mercRig
	ms    *mercState
	c     *NPC
	press time.Duration
	hold  time.Duration
	next  time.Duration
}

const rangeObject uint32 = 0x0131_3011

func newRangePress(t *testing.T, stance MercStance, dist float32, hold time.Duration) *rangePress {
	t.Helper()
	r := newMercRig(t)
	ms := mercWithPet(t, r, stance)
	c := r.creature("crab", 28, dist)
	c.HP, c.MaxHP = 1_000_000, 1_000_000
	vs := GetOrCreateVisibility(r.sess)
	vs.ChannelEntity[0] = c.ServerID
	vs.ChannelObjectID[0] = rangeObject
	rp := &rangePress{r: r, ms: ms, c: c, press: 10 * time.Second, hold: hold}
	rp.next = rp.press
	r.w.mu.Lock()
	r.p.AutoAttack, r.p.TargetObjectID = true, rangeObject
	r.w.mu.Unlock()
	if !r.w.EngageAttack(r.sess, rangeObject, Swing{Kind: 0, Delay: 3 * time.Second, Reach: 4.5}, r.at(rp.press)) {
		t.Fatal("the press engaged nothing")
	}
	return rp
}

// run ticks from the press's last tick to the press plus d, every 100 ms,
// calling look after each.
func (rp *rangePress) run(from, to time.Duration, look func(d time.Duration)) {
	r := rp.r
	for d := rp.press + from; d <= rp.press+to; d += 100 * time.Millisecond {
		if d >= rp.next && d-rp.press < rp.hold {
			if !inReach(r.p, rp.c) {
				r.w.SwingOutOfReach(r.sess, r.at(d))
				rp.next = d + 2*time.Second
			} else {
				rp.next = d + 3*time.Second
			}
		}
		r.w.mu.Lock()
		if d-rp.press >= rp.hold {
			r.p.AutoAttack = false // the button up
		}
		r.w.attackSystem(r.at(d))
		r.w.mu.Unlock()
		r.tick(d)
		if look != nil {
			look(d - rp.press)
		}
	}
}

// A press from out of reach sends the merc's pet, however short the press
// (Heirloom petition 3617: "melee auto attacking at range sends mercenary
// pets to attack inconsistently"): with the button let go at once (a tap) or
// after 1.5 s, before the pet's wait at a fight's start is over or before it
// gets there, the pet still goes all the way and strikes, and keeps at it, at
// 20 and at 45 away. Until the fix it turned back as the button went up. The
// controls: the button kept down (a toggled auto-attack), as before; and a new
// target before the pet gets there (the engagement ends) calls the pet back
// with nothing struck.
func TestMercPetGoesOnAPressFromRange(t *testing.T) {
	for _, dist := range []float32{20, 45} {
		for _, hold := range []time.Duration{200 * time.Millisecond, 1500 * time.Millisecond, time.Hour} {
			rp := newRangePress(t, MercAssist, dist, hold)
			pet := rp.ms.pet.npc
			rp.run(0, 20*time.Second, nil)
			if rp.ms.pet.target != rp.c.ServerID || rp.c.Threats[pet.ServerID] <= 0 {
				t.Errorf("dist %v, button held %v: the pet's target %d (want %d), its threat on the crab %d", dist, hold,
					rp.ms.pet.target, rp.c.ServerID, rp.c.Threats[pet.ServerID])
			}
		}
	}

	// the control: a new target before the pet gets there
	rp := newRangePress(t, MercAssist, 45, 200*time.Millisecond)
	rp.run(0, 2*time.Second, nil)
	if rp.ms.pet.target != rp.c.ServerID {
		t.Fatalf("2 s after the press the pet's target %d, want %d", rp.ms.pet.target, rp.c.ServerID)
	}
	rp.r.w.StopAttackOnRetarget(rp.r.sess, noTargetObject)
	rp.run(2100*time.Millisecond, 20*time.Second, nil)
	if rp.ms.pet.target != 0 || rp.c.Threats[rp.ms.pet.npc.ServerID] > 0 {
		t.Errorf("after a new target the pet's target %d, its threat on the crab %d; want none", rp.ms.pet.target,
			rp.c.Threats[rp.ms.pet.npc.ServerID])
	}
}

// A merc joins its own pet's fight (Heirloom petition 3617: "merc pets do
// not trigger mercs to attack"): its hirer's press from out of reach sends
// the pet (its hirer never reaching, so never calling the merc himself), and
// once the pet has struck the merc takes on the same creature and keeps it,
// though it is past petAssist from its hirer; the pet keeps fighting while it
// does (no stand at the merc's wait). Until the fix the merc never joined. The
// controls: no strike yet, no merc (the pet on its way); a passive merc's pet
// goes nowhere on the press, nor its merc; a pet only following starts
// nothing, nor its merc.
func TestMercJoinsItsPetsFight(t *testing.T) {
	for _, hold := range []time.Duration{200 * time.Millisecond, time.Hour} {
		rp := newRangePress(t, MercAssist, 45, hold)
		pet := rp.ms.pet.npc
		joined, early, petLeft := time.Duration(-1), false, false
		struck := false
		rp.run(0, 20*time.Second, func(d time.Duration) {
			hit := rp.c.Threats[pet.ServerID] > 0
			if rp.ms.target == rp.c.ServerID {
				if !hit && !struck {
					early = true
				}
				if joined < 0 {
					joined = d
				}
			}
			if struck && rp.ms.pet.target != rp.c.ServerID {
				petLeft = true
			}
			struck = struck || hit
		})
		if joined < 0 || early || rp.ms.target != rp.c.ServerID {
			t.Errorf("button held %v: the merc joined at %v (before the pet struck %v), its target now %d, want %d",
				hold, joined, early, rp.ms.target, rp.c.ServerID)
		}
		if petLeft {
			t.Errorf("button held %v: the pet left its fight after striking", hold)
		}
	}

	// the control: a passive merc
	rp := newRangePress(t, MercPassive, 20, 200*time.Millisecond)
	rp.run(0, 15*time.Second, nil)
	if rp.ms.pet.target != 0 || rp.ms.target != 0 {
		t.Errorf("a passive merc: its pet's target %d, its own %d; want none", rp.ms.pet.target, rp.ms.target)
	}

	// the control: a pet only following, a creature beside it fighting nobody
	r := newMercRig(t)
	ms := mercWithPet(t, r, MercAssist)
	c := r.creature("crab", 28, 6)
	r.run(10*time.Second, 25*time.Second)
	if ms.pet.target != 0 || ms.target != 0 || len(c.Threats) != 0 {
		t.Errorf("a pet only following: its target %d, the merc's %d, the crab's hate list %v; want none",
			ms.pet.target, ms.target, c.Threats)
	}
}
