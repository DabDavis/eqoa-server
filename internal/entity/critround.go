package entity

import "time"

// critround.go — a creature's critical hit on its own clock, beside its rounds.
//
// A creature with a timed special (its class template's special_every) at or above its
// special_from and no owner fights its player or pet in rounds as ever (rounds.go), and its crit
// comes on a clock of its own: the creature's time AT its enemy (its turns in reach,
// templateContactGap apart at most; none while a cast holds it, castHeld), the crit ready at the
// start of every fight (whatever its special_first) and special_every on (special_jitter either
// way) from each crit's START. The crit is checked on each turn in reach before the round, and
// begins at once when it is ready and no other special of the creature's is winding up (from a
// special's start to its hit, critLands: critswing.go), in the middle of a round or not; a crit of
// no wind-up (a were's infection, a visual of no swings) lands as it begins.
//
// No round is spent on a crit: the rounds go on beside it (critTurnLocked, roundDue):
//
//   - a round that has landed a hit lands its others at their times through a wind-up;
//   - a round whose first hit falls inside a wind-up waits for it and lands that hit as the special
//     lands, after it, in the same tick: its start set back to critLands less the first hit's time,
//     its other hits and the next round following from there;
//   - no round begins inside a wind-up: one due then begins as the special lands, keeping its own
//     due time when that is later than critLands less the first hit's time; one round waits, however
//     long the wind-up; its swing goes out when it begins;
//   - a target change begins no round: the one under way goes on at the new target, its hits left at
//     their times and the next round on time (turnRoundLocked, rounds.go).
//
// The opening: a crit begun before any normal round of the fight is its opening crit.
//
//   - Its wind-up holds no round (openingWind): the fight's first round begins with it, on the same
//     turn, and its hits land through the wind-up at their usual times, the crit landing among them.
//     So the live game's creatures fought (2026-12-01, the camera player's own damage numbers and hit
//     points: two ancient gharials and a minotaur, each four hits a round): the first normal hit with
//     the fight's first exchange or within 0.8 s of it, the crit 0.8-1.6 s in, between the first
//     round's hits, and that round whole, the next on time.
//   - But a two-hit creature's (twoHitSpecial), whose crit shows as two single red swings with its
//     rounds' swings queued between (swingqueue.go): its first round waits (openingRoundStart), its
//     first hit at the earlier of openingGap after the crit lands and when the round after a whole
//     crit round came before crits ran on their own clock. So an orc siegemaster fought (a live film
//     of 2009): the first normal hit 2.1 s after his opening special landed. A target change
//     leaves that wait as it is.
//
// What is left on the old clock: a creature's fight with another NPC (guards.go, a trigger's),
// which keeps templateSpecialLocked's own clock, and a player's pet's specials (pettemplate.go),
// which are no creature's crits.

// openingGap is how long after a two-hit creature's opening crit lands the fight's first normal hit
// comes, at most.
const openingGap = 2100 * time.Millisecond

// critRounds reports a creature whose timed special runs on its crit clock (the file's doc): a
// template's timed special of some damage, at its level, on a creature of no owner.
func (n *NPC) critRounds() bool {
	t := n.tmpl
	return t != nil && n.Owner == 0 && t.SpecialEvery > 0 && hasSpecial(t) && n.Level >= t.SpecialFrom
}

// critClock counts the creature's time at its enemy on its crit's clock
// since its last turn in reach, a fight's first turn finding its crit ready.
// Must be called with the lock held.
func critClock(f *templateFight, now time.Time) {
	switch gap := now.Sub(f.timedSeen); {
	case f.timedSeen.IsZero():
		f.timedLeft = 0 // a new engagement opens with its crit
	case gap > 0 && gap <= templateContactGap:
		f.timedLeft -= gap // at its enemy since its last turn
	}
	f.timedSeen = now
}

// critTurnLocked is the creature's crit at its turn in reach at target, before its round: its
// clock counted, and the crit begun when it is ready and no special of its is winding up; an
// opening crit's wind-up holding no round (openingWind), or a two-hit creature's setting when the
// fight's first round begins. Must be called with the lock held.
func (w *World) critTurnLocked(npc *NPC, target EntityID, now time.Time, length time.Duration, hits []time.Duration) {
	if !npc.critRounds() {
		return
	}
	f := npc.fight()
	f.critRounds = true
	if npc.castHeld(now) {
		return // its cast holds it: no clock counts and no crit begins
	}
	critClock(f, now)
	if f.timedLeft > 0 || npc.critSwinging(now) {
		return
	}
	t := npc.tmpl
	f.timedLeft = templateJitter(t.SpecialEvery, t.SpecialJitter)
	opening := !f.roundBegun && npc.RoundStart.IsZero()
	lands, ok := w.critHitLocked(npc, target, now)
	if !ok {
		return
	}
	f.openingWind = false
	switch {
	case !opening:
	case twoHitSpecial(npc, specialVisual(t)):
		f.openAt = openingRoundStart(npc, now, lands, length, hits)
	default:
		f.openingWind = true
	}
}

// openingRoundStart is when a two-hit creature's first round begins after its opening crit, begun at
// start and landing at lands (zero: no wind-up): its first hit at the earlier of openingGap after the
// crit lands (after its start, with no wind-up) and start + max(length, first hit + the crit's
// animation) + first hit, the round after a whole crit round.
func openingRoundStart(npc *NPC, start, lands time.Time, length time.Duration, hits []time.Duration) time.Time {
	var first time.Duration
	if len(hits) > 0 {
		first = hits[0]
	}
	soon := start
	var swing time.Duration
	if !lands.IsZero() {
		soon = lands
		swing = critAnimation(npc, specialVisual(npc.tmpl)) // the animation's, whatever its hit's time
	}
	at := soon.Add(openingGap)
	if was := start.Add(max(length, first+swing) + first); was.Before(at) {
		at = was
	}
	return at.Add(-first)
}

// critHitLocked is a creature's crit on target (a player, a pet): when its hit lands (zero: as it
// began, or not at all) and whether it began. Must be called with the lock held.
func (w *World) critHitLocked(npc *NPC, target EntityID, now time.Time) (time.Time, bool) {
	if w.wereCritLocked(npc, target, now) {
		return time.Time{}, true // a were's crit with its infection (werecrit.go)
	}
	return w.templateSpecialHitLocked(npc, target, now)
}

// roundDue is when the creature's round due now begins, a new round being due (none, or the last
// over): ok false while it waits (a two-hit creature's opening, or a special winding up but the
// opening crit: the file's doc). A round begins a round's length on from the last one's start, a
// steady cadence as the reference server's; the first from now; one after a pause of a round or more
// from now (not one a wind-up held back), and one that came due before a new target was reached
// (roundTurned), so that no hits of it are owed at once.
func (n *NPC) roundDue(length time.Duration, hits []time.Duration, now time.Time) (time.Time, bool) {
	f := n.tfight
	fresh := n.RoundStart.IsZero()
	due := n.RoundStart.Add(length)
	if fresh {
		due = now
		if f != nil && !f.openAt.IsZero() {
			if now.Before(f.openAt) {
				return time.Time{}, false // a two-hit creature's opening wait
			}
			due, fresh = f.openAt, false
		}
	} else if n.roundTurned && due.Before(now) {
		due = now
	}
	start := due
	switch {
	case f != nil && now.Before(f.critLands) && !f.openingWind:
		f.roundHeld = true
		return time.Time{}, false // none begins inside a wind-up
	case f != nil && f.roundHeld:
		f.roundHeld = false
		if fresh {
			start = f.critLands // a new target's: its first hit with the special, after it
		} else if len(hits) > 0 {
			if back := f.critLands.Add(-hits[0]); back.After(start) {
				start = back // its first hit as the special lands
			}
		}
	case fresh:
		start = now
	}
	if now.Sub(start) >= length {
		start = now // a pause of a round or more
	}
	if f != nil {
		f.openAt = time.Time{}
		f.roundBegun = true
	}
	return start, true
}

// critHoldsRound sets the creature's round back when its first hit falls inside a special's
// wind-up (no hit of it landed yet), but the opening crit's: that hit lands as the special lands,
// after it.
func (n *NPC) critHoldsRound(hits []time.Duration, now time.Time) {
	f := n.tfight
	if f == nil || f.openingWind || !now.Before(f.critLands) || n.RoundStart.IsZero() || n.RoundHits > 0 || len(hits) == 0 {
		return
	}
	if n.RoundStart.Add(hits[0]).Before(f.critLands) {
		n.RoundStart = f.critLands.Add(-hits[0])
	}
}
