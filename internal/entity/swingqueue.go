package entity

import "time"

// swingqueue.go — a two-hit creature's swings shown one after another.
//
// A two-hit creature's special with the default visual (twoHitSpecial: critswing.go) shows as two
// single red swings, redSwingFX (one swing of the primary hand, cast time 0), the first as it begins
// and the second as its hit lands; a visual of two swings would play them with no pause between.
// So that no swing cuts another short on CLIENT, such a creature's swing messages, its rounds' and
// the red ones, are shown in turn: each at its own time or when the last shown ends on its body,
// whichever is later (swingShown: its body's actions, as critSwing's), and dropped when that is more
// than swingLateMost late. They only show: no hit, damage or round waits on them.
//
// What waits goes with its creature's death or its fight's end (the fight keeps it), a round's own
// with the round (endRound), and a special's red swings with the special when it
// lands nothing (critLandSystem), its second never sent.

// redSwingFX is a single red swing of the primary hand, cast time 0.
const redSwingFX uint32 = 0x66CD778B

// swingLateMost is the latest a waiting swing is still shown.
const swingLateMost = 3 * time.Second

// swingLengthDefault is one swing of a body the server does not know: a quarter of a man's four.
const swingLengthDefault = critSwingDefault / 4

// queuedSwing is a swing message waiting to be shown: its 0x00B1's target, cast time and visual,
// its own time, and the special it is a red swing of (0: a round's).
type queuedSwing struct {
	target EntityID
	ms, fx uint32
	at     time.Time
	crit   uint64
}

// swingsInTurn reports a creature whose swings are shown in turn: one whose specials show as red
// swings (twoHitSpecial), at its level.
func (n *NPC) swingsInTurn() bool {
	t := n.tmpl
	return t != nil && hasSpecial(t) && n.Level >= t.SpecialFrom && twoHitSpecial(n, specialVisual(t))
}

type swingHand struct {
	hand int
	alt  bool
}

var (
	attack2FX = HashResourceID("Attack2")
	attack3FX = HashResourceID("Attack3")
	attack4FX = HashResourceID("Attack4")
)

// swingShown is how long the swing of visual fx plays on npc's body, by the hands it swings
// (attackAction) and the body's actions (swings.txt); swingLengthDefault a swing the server does
// not know.
func swingShown(npc *NPC, fx uint32) time.Duration {
	var hands []swingHand
	switch fx {
	case attack2FX:
		hands = []swingHand{{1, false}, {0, false}}
	case attack3FX:
		hands = []swingHand{{0, false}, {0, true}}
	case attack4FX:
		hands = []swingHand{{1, false}, {0, false}, {1, true}, {0, true}}
	default: // a red swing, an Attack1
		hands = []swingHand{{0, false}}
	}
	var b BodySwings
	known := false
	if m := bodySwings.Load(); m != nil {
		b, known = (*m)[uint32(npc.ModelID)]
	}
	types := b.attackTypes(npc)
	var d time.Duration
	for _, h := range hands {
		l := swingLengthDefault
		if known {
			if a := b.Actions[attackAction(types, h.hand, h.alt)]; a > 0 {
				l = a
			}
		}
		d += l
	}
	return d
}

// queueSwingLocked shows npc's swing at target of its own time at, now when it can (swingNPCs: in
// turn otherwise); crit the special it is a red swing of (0: a round's). Must be called with the
// lock held.
func (w *World) queueSwingLocked(npc *NPC, target EntityID, ms, fx uint32, at, now time.Time, crit uint64) {
	f := npc.fight()
	f.swings = append(f.swings, queuedSwing{target: target, ms: ms, fx: fx, at: at, crit: crit})
	w.showSwingsLocked(npc, f, now)
}

// showSwingsLocked shows npc's waiting swings whose time has come, in order, dropping one too late,
// and lists it while any still wait. Must be called with the lock held.
func (w *World) showSwingsLocked(npc *NPC, f *templateFight, now time.Time) {
	for len(f.swings) > 0 {
		s := f.swings[0]
		at := s.at
		if f.swingEnds.After(at) {
			at = f.swingEnds
		}
		if at.Sub(s.at) > swingLateMost || now.Sub(s.at) > swingLateMost {
			f.swings = f.swings[1:] // too late to show
			continue
		}
		if now.Before(at) {
			break
		}
		f.swings = f.swings[1:]
		w.broadcastNPCSwingLocked(npc, s.target, s.ms, s.fx)
		f.swingEnds = now.Add(swingShown(npc, s.fx))
	}
	if len(f.swings) == 0 {
		f.swings = nil
	} else if !f.swingListed {
		f.swingListed = true
		w.swingNPCs = append(w.swingNPCs, npc)
	}
}

// swingQueueSystem shows the waiting swings whose time has come; a dead or gone creature's go
// unshown. Every tick (critLandSystem's); must be called with the lock held.
func (w *World) swingQueueSystem(now time.Time) {
	if len(w.swingNPCs) == 0 {
		return
	}
	all := w.swingNPCs
	w.swingNPCs = nil
	for _, npc := range all {
		f := npc.tfight
		if f == nil || !f.swingListed {
			continue // its fight is over: its swings with it
		}
		f.swingListed = false
		if npc.Dead || w.NPCs[npc.ServerID] != npc {
			f.swings = nil
			continue
		}
		w.showSwingsLocked(npc, f, now)
	}
}

// turnRoundSwings turns the rounds' swings waiting to target (a target change's: turnRoundLocked).
func (f *templateFight) turnRoundSwings(target EntityID) {
	for i := range f.swings {
		if f.swings[i].crit == 0 {
			f.swings[i].target = target
		}
	}
}

// dropRoundSwings drops the rounds' swings waiting (a round forgotten's: endRound).
func (f *templateFight) dropRoundSwings() {
	f.dropSwings(func(s queuedSwing) bool { return s.crit == 0 })
}

// dropCritSwings drops the red swings waiting of the special id.
func (f *templateFight) dropCritSwings(id uint64) {
	f.dropSwings(func(s queuedSwing) bool { return s.crit == id })
}

func (f *templateFight) dropSwings(drop func(queuedSwing) bool) {
	if len(f.swings) == 0 {
		return
	}
	keep := f.swings[:0:0]
	for _, s := range f.swings {
		if !drop(s) {
			keep = append(keep, s)
		}
	}
	f.swings = keep
}
