package entity

import (
	"fmt"
	"log"
	"time"

	"github.com/eqoa/server/internal/session"
)

// swingmiss.go — a melee swing at a creature out of reach, said and logged (the
// owner, 2026-12-22: "sometimes they just do the animation and dont do any
// damage"). CLIENT plays a due swing's animation on its own screen whether or not
// the target is in its reach (attack.go SwingOutOfReach), again every 2 s, and
// shows nothing else: to the player that is a hit that did no damage, and the
// server's log had no trace of it. So the player is told, in red as a cast's
// refusal is, and a line has where the server holds the two of them: a swing the
// client found out of reach at a creature the server has in it is the two seeing it
// in different places. Nothing of the fight changes here.
//
// A ranged swing the client found out of reach is logged and not told: CLIENT has
// its own "Out of range." for one (its word 723). One only the server found out of
// reach is told: the client played the shot and said nothing. A duel's or a player
// fight's swings are neither.

// swingTooFar is what the player is told: its own words, not a cast's
// castOutOfRange, so the two are not taken for each other.
const swingTooFar = "Your target is too far away to hit."

// swingMissEvery is how often a player is told, and a line logged, while its
// swings at one creature go on missing (CLIENT looks again every 2 s).
const swingMissEvery = 6 * time.Second

// swingMiss is a player's last swing out of reach that was told and logged.
type swingMiss struct {
	target EntityID
	at     time.Time
	quiet  int // the misses since, neither told nor logged
}

// swingMissedLocked tells the player its swing at npc did not reach, and logs it,
// at most every swingMissEvery a creature. byClient: CLIENT found it out of reach
// (a 0x00D8), else the server did as the hit came due. Must be called with the lock
// held.
func (w *World) swingMissedLocked(sess *session.Session, p *Player, npc *NPC, byClient bool, now time.Time) {
	m := &p.swingMiss
	if m.target == npc.ServerID && now.Sub(m.at) < swingMissEvery {
		m.quiet++
		return
	}
	more := ""
	if m.target == npc.ServerID && m.quiet > 0 {
		more = fmt.Sprintf(" (and %d more since the last line)", m.quiet)
	}
	*m = swingMiss{target: npc.ServerID, at: now}
	who := "the server"
	if byClient {
		who = "its client"
	}
	here := "out of reach"
	if inReach(p, npc) {
		here = "in reach"
	}
	log.Printf("Combat: %s's swing at %s missed, too far by %s: here %.2f off, reach %.2f, %s%s", p.Name, npc.Name, who,
		dist3(p.X, p.Y, p.Z, npc.X, npc.Y, npc.Z), p.Swing.Reach+npcReachExtra(npc), here, more)
	if sess == nil || byClient && rangedKind(p.Swing.Kind) {
		return
	}
	w.sendColoredLocked(sess, swingTooFar, castRefusalRGB)
}
