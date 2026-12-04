package entity

import (
	"time"

	"github.com/eqoa/server/internal/session"
)

// The work after the tick's lock (Tick) hands what the tick queued to hooks that
// may take the lock themselves. Each queue used to be taken by taking the lock
// again (runTravels, runHeroCalls, runHandsBack, runMercNotes, runCorpsesLeft and
// runAmbient's look, every turn, with nothing queued too): six more turns at a lock
// the handlers queue for, each waiting its place behind them. On Heirloom,
// 2026-12-04 01:04-01:53 UTC, ~30 players, those waits were 100-230 ms of every
// turn ("afterlock" in the tick's minute lines, its longest callback a different
// one each minute) while the systems under the lock took ~22 ms. tickLocked now
// takes every queue and hook before it lets go (takeAfterLocked), and Tick hands
// them on with the lock not taken again for any of them.

// afterLock is what tickLocked takes for the work after its lock: the queues,
// each emptied, and the hooks that hear them.
type afterLock struct {
	due, gates []respawnDue // the respawns and the gates' trips home come due
	gone       []EntityID   // the corpses that decayed

	respawn      RespawnFunc
	onGate       GateFunc
	travels      []GateTravel
	travel       TravelFunc
	calls        []HeroCall
	ask          HeroCallFunc
	handsBack    []respawnDue
	onHandsBack  HandsBackFunc
	mercNotes    []MercNote
	onMercNote   MercNoteFunc
	left         []CorpseLeft
	onCorpseLeft CorpseLeftFunc
	onCorpseGone CorpseGoneFunc
	ambientIdle  bool // nothing for runAmbient this turn (ambientIdleLocked)
}

// takeAfterLocked takes the queues and hooks for the work after the tick's lock.
// Must be called with the lock held, at the end of tickLocked.
func (w *World) takeAfterLocked(now time.Time, a *afterLock) {
	a.respawn, a.onGate = w.respawn, w.onGate
	a.travels, a.travel = w.takeTravelsLocked()
	a.calls, a.ask = w.takeHeroCallsLocked()
	a.handsBack, a.onHandsBack = w.takeHandsBackLocked()
	a.mercNotes, a.onMercNote = w.takeMercNotesLocked()
	a.left, a.onCorpseLeft = w.takeCorpsesLeftLocked()
	a.onCorpseGone = w.onCorpseGone
	a.ambientIdle = w.ambientIdleLocked(now)
}

// runAfterLock is Tick's work after its lock, in the order it has always run, the
// queues as tickLocked took them. Must be called WITHOUT the lock.
func (w *World) runAfterLock(now time.Time, a *afterLock) {
	w.runDuelPurse() // a duel's wager held or paid (duelpurse.go)
	w.ticks.markPost("duel purse")
	w.runCombatRecords() // a PvP death or a duel's end counted (combatrecord.go)
	w.ticks.markPost("combat records")
	w.runBestiary() // the creatures met and killed, written (bestiary.go)
	w.ticks.markPost("bestiary")
	w.runProgressSaves(now) // a level gained, and experience every few minutes, written (progresssave.go)
	w.ticks.markPost("progress saves")
	handPlayers(a.due, a.respawn)
	w.ticks.markPost("respawns")
	handPlayers(a.gates, a.onGate)
	w.ticks.markPost("gates")
	deliverTravels(a.travels, a.travel) // the spells that send players to a named place (gates.go)
	w.ticks.markPost("travels")
	deliverHeroCalls(a.calls, a.ask) // Call of the Hero's members asked (callhero.go)
	w.ticks.markPost("hero calls")
	handPlayers(a.handsBack, a.onHandsBack) // the hands a switch took off for a cast, back after it (cast.go)
	w.ticks.markPost("hands back")
	deliverMercNotes(a.mercNotes, a.onMercNote) // what became of the mercs, to the handlers (merc.go)
	w.ticks.markPost("merc notes")
	if !a.ambientIdle {
		w.runAmbient(now) // the NPCs' unprompted lines, npcdialog read with no lock held (ambient.go)
	}
	w.ticks.markPost("ambient dialogue")
	w.deliverCorpsesLeft(a.left, a.onCorpseLeft)
	if len(a.gone) > 0 && a.onCorpseGone != nil {
		a.onCorpseGone(a.gone)
	}
	w.ticks.markPost("corpses gone")
}

// handPlayers hands each player queued (a session with it) to fn: the respawn,
// gate and hands-back hooks'. Must be called WITHOUT the lock.
func handPlayers(due []respawnDue, fn func(sess *session.Session, p *Player)) {
	if fn == nil {
		return
	}
	for _, d := range due {
		if d.sess != nil {
			fn(d.sess, d.p)
		}
	}
}
