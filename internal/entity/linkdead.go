package entity

import (
	"log"
	"time"

	"github.com/eqoa/server/internal/session"
)

// linkdead.go — a character that quits in a fight stays in it, and one that
// leaves keeps its hit points and power (the user, 2026-10-31: "i just
// logged out with jedd and i fully healed and mobs did not kill me"; their
// rule, chosen that day: "HP and power are saved at logout and restored at
// login. A character that leaves while creatures are fighting it stays in
// the world, link-dead, until they stop (it dies, they leash, or about 60 s
// pass). A death there is a normal death: debt, and home to the bind
// point"). No record of the live game says what SOE's servers did.
//
// What it left with comes back at its next login with what its HoT and PoT
// give back over the time away: it rested (the user's word), so one away
// long enough comes back whole.
//
// A client that drops already left its character in the world until its
// session timed out, the creatures fighting on (takeover.go); CLIENT's Quit
// (0x09B0, which disconnects at once) ended the session at the next tick and
// every creature's threat on it with it, and the next login filled the hit
// points: a quit was a way out of any fight. Now a Quit while creatures
// fight the character (FightingSession: their threat on it, or it their
// enemy) leaves it in the world, its own swing stopped, and the session ends
// once none fights it any more, or QuitLinger after the Quit; a death waits
// for its respawn first, so it goes home to its bind point, its debt paid as
// any death's. A login meanwhile takes the character over as it stands.

// QuitLinger is the longest a character that quit in a fight stays in it.
const QuitLinger = 60 * time.Second

// fights reports npc fighting p: its threat on it, or it its enemy (a dead
// one and a training dummy fight nobody).
func (npc *NPC) fights(p *Player) bool {
	if npc.Dead || npc.Dummy != NotDummy {
		return false
	}
	_, threat := npc.Threats[p.ServerID]
	return threat || npc.CurrentEnemy == p.ServerID
}

// fightingLocked is how many creatures fight p: of the hate set alone
// (npcsets.go), as every NPC is 61,000 of them. Must be called with the lock
// held (a reader's will do).
func (w *World) fightingLocked(p *Player) int {
	n := 0
	w.readHatersLocked(func(npc *NPC) {
		if npc.fights(p) {
			n++
		}
	})
	return n
}

// foughtByLocked is a creature that fights p, 0 for none: last, the one found
// the time before, while it still does, else the first of the hate set. A stay
// after a quit asks every turn, and counting them all took 1.6 ms of each while
// a few players stayed so (530 online, 2026-12-27). Must be called with the
// lock held (a reader's will do).
func (w *World) foughtByLocked(p *Player, last EntityID) EntityID {
	if npc := w.NPCs[last]; npc != nil && npc.fights(p) {
		return last
	}
	var by EntityID
	w.readHatersUntilLocked(func(npc *NPC) bool {
		if npc.fights(p) {
			by = npc.ServerID
		}
		return by != 0
	})
	return by
}

// QuitInFight is a client's Quit (0x09B0): when creatures fight its
// character, it stays in the world, its own swing stopped, and QuitInFight
// reports how many fight it; 0 when none does (the session may end now).
func (w *World) QuitInFight(sess *session.Session) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || w.Players[p.ServerID] != p {
		return 0
	}
	n := w.fightingLocked(p)
	if n > 0 {
		p.AutoAttack = false
		p.disengage()
		log.Printf("Quit: %s quit with %d creatures fighting it: it stays in the world until they stop (%v at most)",
			p.Name, n, QuitLinger)
	}
	return n
}

// QuitStayOver reports a stay that is over for a session whose client quit
// in a fight at since: its character gone from it, or none fighting it any
// more, or QuitLinger past; never while its character is dead and its
// respawn to come (the bind point is where it then leaves the world). The tick
// goroutine alone asks it.
func (w *World) QuitStayOver(sess *session.Session, since, now time.Time) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || w.Players[p.ServerID] != p {
		return true
	}
	if p.respawnPending() {
		return false
	}
	if now.Sub(since) >= QuitLinger {
		return true
	}
	p.quitFoughtBy = w.foughtByLocked(p, p.quitFoughtBy)
	return p.quitFoughtBy == 0
}

// RespawnPending reports whether the session's player is the world's and
// dead with its respawn to come: a session whose client went silent then
// stays until the respawn has put it at its bind point (udp's
// silentInWorldOver), as QuitStayOver keeps a Quit's.
func (w *World) RespawnPending(sess *session.Session) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.sessionPlayerLocked(sess)
	return p != nil && w.Players[p.ServerID] == p && p.respawnPending()
}

// Vitals is the hit points and power the session's player leaves the world
// with, for the next login; keep is false for one dead or on its way to a
// respawn, which comes back whole. ok is false when the session's player is
// not the world's (another login took it, and keeps it).
func (w *World) Vitals(sess *session.Session) (hp, power int, keep, ok bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || w.Players[p.ServerID] != p {
		return 0, 0, false, false
	}
	if p.respawnPending() || p.IsDead() {
		return 0, 0, false, true
	}
	return p.HP, p.Power, true, true
}

// RestoreVitals gives the session's player the hit points and power it left
// the world with, and what its HoT and PoT give back over the time it was
// away (a tick of each every RegenInterval, regen.go: the user, "if player
// stays logged out for past their HoT/PoT would regen to full then they come
// back full health/power of course. they essentially rested"), within its
// maxima now (its gear and effects on): at a login, after its gear. It
// reports what it set.
func (w *World) RestoreVitals(sess *session.Session, hp, power int, away time.Duration) (int, int, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return 0, 0, false
	}
	top, topPower := p.MaxHPNow(), p.MaxPowerNow()
	if ticks := int64(max(away, 0) / RegenInterval); ticks > 0 {
		hp = int(min(int64(hp)+ticks*int64(p.restingHoT()), int64(top)))
		power = int(min(int64(power)+ticks*int64(p.restingPoT()), int64(topPower)))
	}
	p.HP = max(1, min(hp, top))
	p.Power = max(0, min(power, topPower))
	p.StatsDirty = true
	return p.HP, p.Power, true
}

// restingHoT and restingPoT are what a tick gives back while the character is
// away: its HoT and PoT, but without a price its spell effects put on them
// (Mods below nothing: Lich's -196 HoT). Its effects' time stops at the
// logout (buffsave.go), so their cost does too; Heirloom petition 4945, a
// necromancer left in Lich form for 19 hours came back at 1 HP and the
// form's next tick killed it. A price paid in the world still kills (regen.go).
func (p *Player) restingHoT() int { return max(0, p.HoTNow()-min(0, p.Mods.HoT)) }
func (p *Player) restingPoT() int { return max(0, p.PoTNow()-min(0, p.Mods.PoT)) }
