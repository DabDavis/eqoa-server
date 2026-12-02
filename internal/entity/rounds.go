package entity

import (
	"time"

	"github.com/eqoa/server/internal/session"
)

// NPC melee in rounds, as the reference server's NPCs fight (recorded 2026-10-21 on
// training dummies and the beach creatures by Muniel's Tea Garden, and in
// pcaps/ps2_main_capture.pcap and ps2_sandstorm_cast_spells_and_autoattack.pcap;
// claude-notes/training-dummies-20261021.md):
//
//   - A round opens with the NPC's swing at its target, 0x00B1 with the
//     swing's delay (VISwing::Delay) as the cast time and VISwing::Effect's
//     id, sent to everyone who sees the NPC (the reference server showed us a guard's
//     swing at another player).
//   - Its hits come at fixed times into the round, each a 0x00DB to the
//     player hit alone.
//   - The swing is CLIENT's GetSwing for the NPC's class and level,
//     carrying what it carries, as a player's is. For a warrior, which most
//     of the reference server's NPCs are (641 of the 833 names it has shown us):
//     below Lv20 Attack1, one hit at 0.5 s in a 3.2 s round; Lv20-34
//     Attack2, hits at 0.5 and 1.5 s in 4 s; from Lv35 Attack4, hits at
//     0.5, 1, 1.7 and 2.4 s in 6 s; from Lv35 with a shield Attack3, hits
//     at 0.5 and 1 s in 4 s (a Lv49 guard with sword and shield, the PS2
//     capture's). A caster's is always Attack1; a paladin's or shadow
//     knight's Attack3 from Lv20.

// npcSwingKind is the swing an NPC fights with: GetSwing for its class (a
// warrior's when it has none we know) and level, a weapon in the primary
// and a shield as it carries them, and the ranged weapon of one that shoots
// it (npcshoot.go).
func npcSwingKind(npc *NPC) int {
	if npc.SwingFixed {
		return npc.SwingKind
	}
	var worn [21]bool
	worn[14] = npc.PrimaryWeapon != 0
	worn[17] = npc.Shield != 0
	worn[18] = npcShoots(npc)
	if b14, b16, b18, ok := npc.swingWornPrimary(); ok { // a GM's npcswing rule (npcswing.go)
		worn[14], worn[16] = b14, b16
		if b18 {
			worn[18] = true
		} else if b16 {
			worn[18] = false // a two-hander is swung, not a bow beside it
		}
	}
	class := npc.Class
	if class < 0 || class > 14 {
		class = 0
	}
	return GetSwing(class, npc.Level, worn)
}

// npcRound is the shape of the NPC's round: its length, the swing (the
// delay its 0x00B1 carries, its effect id) and the times of its hits. The
// length is the delay but for Attack1's: the reference server's said 3000 and came
// every 3.2 s, twelve in a row.
func npcRound(npc *NPC) (length, delay time.Duration, fx uint32, hits []time.Duration) {
	kind := npcSwingKind(npc)
	delay = SwingDelay(kind)
	length = delay
	if kind == 0 {
		length = 3200 * time.Millisecond
	}
	if npc.SwingFixed && npc.SwingRound > 0 {
		length = npc.SwingRound // a recorded pet's (petrotation.go)
	}
	hits = swingHits(kind)
	if npcShoots(npc) {
		hits = npcShotHits(kind) // an arrow a hit (npcshoot.go)
	}
	return length, delay, HashResourceID(SwingEffectName(kind)), hits
}

// swingHits is the times of a round's hits by swing kind, as the reference server's
// NPCs and players both land them (a player's measured from the first hit:
// a bard's Attack4 0, 0.5, 1.2, 1.9 s; an SK's Attack3 0, 0.5; an
// enchanter's Attack1 one): Attack1 one hit at 0.5 s; Attack2 at 0.5 and
// 1.5; Attack3 at 0.5 and 1; Attack4 at 0.5, 1, 1.7 and 2.4; a ranged swing
// one.
func swingHits(kind int) []time.Duration {
	ms := func(v ...int) []time.Duration {
		out := make([]time.Duration, len(v))
		for i, x := range v {
			out[i] = time.Duration(x) * time.Millisecond
		}
		return out
	}
	switch SwingEffectName(kind) {
	case "Attack2":
		return ms(500, 1500)
	case "Attack3":
		return ms(500, 1000)
	case "Attack4":
		return ms(500, 1000, 1700, 2400)
	}
	return ms(500)
}

// npcRoundLocked runs the NPC's round against its target: a new round's
// swing when the last is over, then the hits that are due, each through hit
// (which reports whether the fight ended with it). Must be called with the
// lock held.
func (w *World) npcRoundLocked(npc *NPC, target *Player, now time.Time, hit func() bool) {
	w.npcRoundAtLocked(npc, target.ServerID, now, hit)
}

// npcRoundAtLocked is npcRoundLocked at anyone by its id (a dummy's round on a
// pet: dummy.go; a creature's on a pet: npcFightPetLocked). A creature's crit
// is checked first, on its own clock (critround.go), and its rounds go on
// beside it: a round's hits land through a special's wind-up but a first hit
// falling inside one, which waits for it, and no round begins inside one; the
// opening crit's wind-up holds none.
func (w *World) npcRoundAtLocked(npc *NPC, target EntityID, now time.Time, hit func() bool) {
	length, delay, fx, hits := npcRound(npc)
	w.critTurnLocked(npc, target, now, length, hits) // its crit, before its round (critround.go)
	npc.critHoldsRound(hits, now)
	if npc.RoundStart.IsZero() || !now.Before(npc.RoundStart.Add(length)) {
		start, ok := npc.roundDue(length, hits, now)
		if !ok {
			return // waiting: a two-hit creature's opening, or a special winding up (critround.go)
		}
		npc.RoundStart, npc.RoundHits = start, 0
		w.npcSwingLocked(npc, target, uint32(delay/time.Millisecond), fx, now) // none while it casts (classtemplate.go)
	}
	for npc.RoundHits < len(hits) && !now.Before(npc.RoundStart.Add(hits[npc.RoundHits])) {
		npc.RoundHits++
		if hit() {
			return
		}
	}
}

// loseDueHits lets the hits of the NPC's round that fall due while it is
// out of reach go by unlanded (it is closing in: chase.go); the next round
// begins in reach, on the last one's cadence.
func (n *NPC) loseDueHits(now time.Time) {
	if n.RoundStart.IsZero() {
		return
	}
	_, _, _, hits := npcRound(n)
	for n.RoundHits < len(hits) && !now.Before(n.RoundStart.Add(hits[n.RoundHits])) {
		n.RoundHits++
	}
}

// endRound forgets the NPC's round: its next fight, or its fight with a new
// target, starts a new one, without a two-hit creature's opening wait
// (critround.go); the swing of it still waiting to be shown goes with it
// (swingqueue.go).
func (n *NPC) endRound() {
	n.RoundStart = time.Time{}
	n.RoundHits = 0
	if f := n.tfight; f != nil {
		f.openAt = time.Time{}
		f.roundHeld = false
		f.dropRoundSwings()
	}
}

// broadcastNPCSwingLocked sends an NPC's swing (0x00B1) to everyone who
// sees the NPC, each with the ids it knows the NPC and the target by, and a
// templated NPC's area spell's others it sees (classtemplate.go, area.go).
func (w *World) broadcastNPCSwingLocked(npc *NPC, target EntityID, ms, fx uint32, others ...EntityID) {
	// a creature faces what it swings at or casts on, so a rogue behind it
	// while it fights another may backstab (backstab.go)
	w.faceLocked(npc, target)
	w.broadcastNPCCastLocked(npc, target, ms, fx, others...)
}

// broadcastNPCCastLocked is broadcastNPCSwingLocked's 0x00B1 with the NPC
// left facing as it stands (Buffer's casts, buffer.go: a town's NPC keeps
// facing its plaza).
func (w *World) broadcastNPCCastLocked(npc *NPC, target EntityID, ms, fx uint32, others ...EntityID) {
	if w.SessionManager == nil {
		return
	}
	w.SessionManager.ForEach(func(s *session.Session) bool {
		if !s.CharacterInWorld() {
			return true
		}
		c := w.objectIDSeenByLocked(s, npc.ServerID)
		if c == 0 {
			return true
		}
		t := w.objectIDSeenByLocked(s, target)
		if t == 0 {
			t = c
		}
		w.sendCastingCombat(s, c, t, ms, fx, w.areaSeenLocked(s, others)...)
		return true
	})
}
