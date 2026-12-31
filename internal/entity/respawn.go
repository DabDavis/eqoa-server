package entity

import (
	"fmt"
	"log"
	"time"

	"github.com/eqoa/server/internal/session"
)

// respawn.go — a player's death and the respawn that ends it.
//
// What the client does with a death (CLIENT, decomp viclient.cpp): Msg005E
// lays the body down and starts ResetCamera's death camera, which swings round
// the body for 4 s and then fades the screen to black over 4 s more. While
// m_pC1B0 (dead) is set, SetKey and PadKeys return at once: the player can do
// nothing. The flag is cleared in exactly three places — Init, Notify (a
// disconnect) and Msg000D, the MemoryDump, which also plays the "respawn" cue
// and fades the screen back in over a second. Msg00B2 (a teleport) moves the
// player but leaves the flag set, so on a PS2 a warp alone keeps the screen
// black and the pad dead. The dump is what ends a death.
//
// What the reference server sends, measured on one death in pcaps/breath_capture.pcap
// (a level 1 character drowned): 0x005E at 163.36 s; nothing more for the
// player until 178.96 s, 15.6 s later, when one packet carries the player's
// state channel, a 0x007B, the stat channel with HP back at 16/16 (its whole
// maximum; it had counted down to 0), and then the MemoryDump at the
// character's bind point. The client answers it as it answers a login's dump
// (0x0014, 0x000E, 0x00C9, 0x00CA), and the reference server sends nothing in reply.
//
// Here: the death drops every NPC's threat on the player and is told once;
// PlayerRespawnDelay later the tick restores the player's HP and power to full
// and hands the player to the respawn hook (OnPlayerRespawn), which the
// handlers set to move the player to the login spawn and send the dump.

// PlayerRespawnDelay is how long a dead player waits for the respawn: the
// 15.6 s between the reference server's 0x005E and its MemoryDump in
// pcaps/breath_capture.pcap (one death, so one sample), rounded down to the
// second; the client's own death camera and fade take the first 8 s of it.
const PlayerRespawnDelay = 15 * time.Second

// RespawnFunc moves a player who has just been restored to the respawn point
// (PlaceRisen) and tells its client. It runs after the tick with the World lock
// released: beside it on the game server (beside.go), on its goroutine elsewhere.
type RespawnFunc func(sess *session.Session, p *Player)

// respawnDue is a player whose respawn came due this tick, with the session
// to tell.
type respawnDue struct {
	sess *session.Session
	p    *Player
}

// OnPlayerRespawn sets the hook that moves a restored player and tells its
// client. With none set, a respawn restores the player where it lies.
func (w *World) OnPlayerRespawn(fn RespawnFunc) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.respawn = fn
}

// respawnPending reports a player who has died and not yet respawned.
func (p *Player) respawnPending() bool {
	return !p.DiedAt.IsZero()
}

// playerDiedLocked is a player's death: the time kept for the respawn, its
// own fight over, every NPC's threat on it dropped, and 0x005E sent — once,
// however many more hits or drowning ticks the corpse would have taken. sess
// may be nil (no client to tell). Must be called with the lock held.
func (w *World) playerDiedLocked(sess *session.Session, p *Player, now time.Time) {
	w.playerFallsLocked(sess, p, now, DeathDebt(p.Level), true)
}

// playerDownLocked is playerDiedLocked with the death's experience debt given
// and no tunar lost: a PvP death's (pvp.go: a duel's too), at no cost.
func (w *World) playerDownLocked(sess *session.Session, p *Player, now time.Time, debt int) {
	w.playerFallsLocked(sess, p, now, debt, false)
}

// playerFallsLocked is a death, its experience debt given; purse is whether it
// costs the carried tunar too (deathtunar.go: a PvE death's).
func (w *World) playerFallsLocked(sess *session.Session, p *Player, now time.Time, debt int, purse bool) {
	if p.respawnPending() || p.Fallen {
		return
	}
	if d := w.duels.of[p.ServerID]; d != nil && d.Arena && p.arenaStay != nil {
		p.HP, p.StatsDirty = DuelLoserHP, true
		if d.Phase == duelOn {
			w.endDuelLocked(d, p.ServerID, duelDefeated, now)
		} else {
			w.callOffDuelLocked(d, "The duel is off.")
		}
		return
	}
	if w.challengeDefeatLocked(sess, p, now) { // a duel with Metal Moogie lost: 1 HP left (metalmoogie.go)
		return
	}
	if p.GMTestMode { // a GM's #testmode (gmchannel.go): the hit was taken and shown, the death is not
		p.HP = 1
		p.StatsDirty = true
		log.Printf("Death: %s would have died (GM test mode): 1 HP left", p.Name)
		return
	}
	for f := range p.gukEffects {
		w.clearGukEffectLocked(f, p.ServerID)
	}
	var fall *HardcoreFall
	price := p.priceDeath // questdeath.go: a quest's price is no Hardcore fall
	p.priceDeath = false
	if p.HardcoreBound() && !p.Fallen && !price {
		f := w.hardcoreFallLocked(p, now) // hardcore.go: its last death, read before the hate lists drop it
		fall = &f
	}
	p.deathCause, p.deathBy = "", ""
	p.HP = 0
	p.DiedAt = now
	p.icetombRespawn = 0
	w.ctfDownLocked(p, now) // ctfflag.go: a carrier's banner drops where it fell
	p.AutoAttack = false
	w.markFallenLocked(p) // its share of its group's fights kept (fallen.go), before the hate lists drop it
	p.disengage()
	// the body it falls in stays on the corpse: clearing its spells would end
	// an illusion or a were form and stand the corpse up in its own body
	// (Body; Live petition 6212)
	p.deadModel = 0 // Body reads its own, not an earlier death's
	p.deadModel, p.deadSize = p.Body()
	w.clearSpellsLocked(p)
	w.dropAggroLocked(p.ServerID)
	if fall != nil {
		// a Hardcore character's: no debt, no chance of a rez, no respawn; the
		// hook writes it down, announces it and sends the client to its login
		if sess != nil {
			w.sendPlayerDied(sess)
		}
		handHardcoreFall(sess, *fall)
		return
	}
	debt = min(debt, MaxDebt-capDebt(p.Debt)) // deathdebt.go: no more past the cap
	p.Debt = capDebt(p.Debt + debt)
	w.noteIcetombFallLocked(p)
	p.noteRezChance(debt, now) // resurrect.go: what a rez may give back of it
	if w.env != nil {
		p.Rez.X, p.Rez.Y, p.Rez.Z = w.deathSpotLocked(p) // not back into the lava (lava.go)
	}
	p.Rez.X, p.Rez.Z = w.outOfHazardsLocked(p.Rez.World, p.Rez.X, p.Rez.Y, p.Rez.Z) // nor into a hazard (hazards.go)
	if sess != nil {
		w.sendPlayerDied(sess)
		if debt > 0 {
			// the debt icon on the player's own target bar (0x00D9), and ours: a line
			sendExpDebt(sess, p.Debt)
			w.sendChatToSession(sess, fmt.Sprintf("Your death left an experience debt of %d (%d owed in all).", debt, p.Debt))
		}
	}
	lost := 0
	if purse {
		lost = w.deathTunarLocked(sess, p) // deathtunar.go: half the purse, the bank untouched
	}
	log.Printf("Death: %s died at level %d, %d experience debt (%d owed), %d tunar lost (%d carried); respawn in %v", p.Name, p.Level, debt, p.Debt, lost, p.Tunar, PlayerRespawnDelay)
}

// dropAggroLocked takes the entity off every NPC's threat table. An NPC whose
// current enemy it was turns to the next highest threat, or to nothing. Must
// be called with the lock held.
func (w *World) dropAggroLocked(id EntityID) {
	w.petHateToMasterLocked(id) // a pet's master goes on the list first (pethate.go)
	w.eachHaterLocked(func(npc *NPC) {
		delete(npc.Threats, id)
		if npc.CurrentEnemy != id {
			return
		}
		npc.CurrentEnemy = w.pickEnemyLocked(npc) // its next, a preferred foe first (prefer.go)
		w.wakeNPCLocked(npc)                      // its next enemy, or its fight to put away (npcsets.go)
	})
}

// setRezVitals applies to a resurrection spell or a return to the death
// location by signpost or town board, even after a full respawn at bind.
func (p *Player) setRezVitals() {
	p.HP = max(1, p.MaxHPNow()/5)
	p.Power = 0
	p.StatsDirty = true
}

// riseLocked restores full vitals on an automatic respawn.
func (w *World) riseLocked(p *Player) {
	w.endDeathLocked(p)
	p.HP, p.Power = p.MaxHPNow(), p.MaxPowerNow()
	p.StatsDirty = true
}

// endDeathLocked clears the death state shared by respawns and spell rezzes.
// The caller sets HP and power according to how the player rose.
func (w *World) endDeathLocked(p *Player) {
	p.DiedAt, p.rising = time.Time{}, time.Time{}
	p.deadModel, p.deadSize = 0, 0 // its own body again (Body)
	w.pvpRiseLocked(p)             // each client that saw the player fall makes it anew
	p.Breath = BreathFull
	p.DrowningCounter = 0
}

// roseHold is how long after a respawn the ground a player died on leaves it
// be (justRose).
const roseHold = 2 * time.Second

// justRose reports a player whose respawn has only now come due: its hit
// points are back while it still stands where it died, until the respawn hook
// has moved it (runRespawns). The lava and the hazards there let it be, so
// that one death is not counted as two (Heirloom petition 4779).
func (p *Player) justRose(now time.Time) bool {
	return !p.roseAt.IsZero() && now.Sub(p.roseAt) < roseHold
}

// playerRespawnSystem restores every dead player whose respawn is due,
// with full breath and out of combat, and returns them with
// their sessions for the respawn hook, which runs once the lock is let go.
// With the respawns beside the tick (beside.go) each stays dead until the hook
// places it. Every tick; must be called with the lock held.
func (w *World) playerRespawnSystem(now time.Time) []respawnDue {
	var due []respawnDue
	beside := w.beside.on.Load()
	for _, p := range w.Players {
		if !p.respawnPending() || p.Fallen || !p.rising.IsZero() { // a fallen Hardcore character never respawns (hardcore.go)
			continue
		}
		if due, arena := w.ctfRespawnDueLocked(p, now); arena { // ctf.go: the arena's waves
			if !due {
				continue
			}
		} else if now.Sub(p.DiedAt) < PlayerRespawnDelay && w.icetombVictoryRespawnLocked(p) == nil {
			continue
		}
		if beside {
			p.rising = now // it rises where the hook puts it (beside.go)
		} else {
			w.riseDueLocked(p, now)
		}
		var sess *session.Session
		if w.SessionManager != nil {
			sess = w.findSessionByEntityIDLocked(p.ServerID)
		}
		due = append(due, respawnDue{sess: sess, p: p})
	}
	return due
}

// riseDueLocked is a respawn come due at now: the player whole again, out of combat and
// standing still. Must be called with the lock held.
func (w *World) riseDueLocked(p *Player, now time.Time) {
	w.riseLocked(p)
	p.roseAt = now
	p.LastCombatTime = time.Time{}
	p.AutoAttack = false
	p.disengage()
	p.VelX, p.VelY, p.VelZ = 0, 0, 0
	log.Printf("Respawn: %s restored to %d/%d HP, %d/%d power", p.Name, p.HP, p.MaxHPNow(), p.Power, p.MaxPowerNow())
}

// runRespawns hands each player whose respawn came due to the respawn hook.
// Must be called WITHOUT the lock: the hook moves the player and sends the
// dump through methods that take it.
func (w *World) runRespawns(due []respawnDue) {
	if len(due) == 0 {
		return
	}
	w.mu.RLock()
	fn := w.respawn
	w.mu.RUnlock()
	if fn == nil {
		return
	}
	for _, d := range due {
		if d.sess == nil {
			continue
		}
		fn(d.sess, d.p)
	}
}

// PlaceRespawn puts a respawned player at the respawn point, standing still.
// It returns a copy of the player as placed, for the MemoryDump: the live
// struct can be moved again at any moment by a 0x40 the client sent before it
// heard of the respawn, and a dump built from that would put the player back
// where it died. It also reports whether the respawn changed the world.
func (w *World) PlaceRespawn(id EntityID, x, y, z float32, world uint8) (placed Player, worldChanged, ok bool) {
	return w.place(id, x, y, z, world, nil)
}

// PlaceFacing is PlaceRespawn turning the player to facing too (an orb's
// trip, orbs.go: it lands facing away from the orb it lands beside).
func (w *World) PlaceFacing(id EntityID, x, y, z float32, world uint8, facing float32) (placed Player, worldChanged, ok bool) {
	return w.place(id, x, y, z, world, &facing)
}

// PlaceRisen is the respawn hook's PlaceRespawn, facing nil to keep the player's: a
// player whose respawn waited beside the tick (beside.go) rises here, at its new place.
// It is not ok for one something else brought back while the hook worked (a rez's Yes,
// which has placed it): the hook then leaves it there.
func (w *World) PlaceRisen(id EntityID, x, y, z float32, world uint8, facing *float32) (placed Player, worldChanged, ok bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.beside.on.Load() {
		p := w.Players[id]
		if !w.risingLocked(p) {
			return Player{}, false, false
		}
		w.riseDueLocked(p, p.rising)
	}
	return w.placeLocked(id, x, y, z, world, facing)
}

// place is PlaceRespawn's and PlaceFacing's move, facing nil to keep the
// player's.
func (w *World) place(id EntityID, x, y, z float32, world uint8, facing *float32) (placed Player, worldChanged, ok bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.placeLocked(id, x, y, z, world, facing)
}

// placeLocked is place with the lock held.
func (w *World) placeLocked(id EntityID, x, y, z float32, world uint8, facing *float32) (placed Player, worldChanged, ok bool) {
	p, found := w.Players[id]
	if !found || (world == DuelArenaWorld && w.duels.arenaMove != nil && p.arenaStay == nil) ||
		p.World != world && worldLockedFor(p, world) { // contenthold.go
		return Player{}, false, false
	}
	if facing != nil {
		p.Facing = *facing
	}
	oldX, oldZ := p.X, p.Z
	worldChanged = p.World != world
	if worldChanged {
		for f := range p.gukEffects {
			w.clearGukEffectLocked(f, p.ServerID)
		}
	}
	w.raidPlacementLocked(p, world)
	p.World = world
	p.X, p.Y, p.Z = x, y, z
	p.VelX, p.VelY, p.VelZ = 0, 0, 0
	p.noteStood()
	p.mv.placeHold, p.mv.holdFrom = true, time.Time{} // its stale reports dropped (movecheck.go; Live 5816)
	w.updateBuggupMudLocked(p)
	w.SpatialIndex.Update(id, oldX, oldZ, x, z)
	return *p, worldChanged, true
}

// PlayerSnapshot is a copy of the player as it is now, taken under the lock.
func (w *World) PlayerSnapshot(id EntityID) (Player, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	p, found := w.Players[id]
	if !found {
		return Player{}, false
	}
	return *p, true
}

// SnapshotOf is a copy of p as it is now, taken under the lock, and whether p is the
// world's own (not one a newer login replaced).
func (w *World) SnapshotOf(p *Player) (Player, bool) {
	if p == nil {
		return Player{}, false
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	return *p, w.Players[p.ServerID] == p
}

// selfHold is the longest StandSelf holds a player's own figure off its channel
// for the client to have that.
const selfHold = 3 * time.Second

// StandSelf makes a player's own figure anew once it lives again and its client
// has loaded the respawn (the 0x0014 that answers its dump). CLIENT's Msg005E
// lays the player's sprite down and only a new sprite stands (VICSprite::m_dead),
// and neither the dump nor anything else makes the player's own again, so a PS2
// played on lying flat until it was restarted (Live petition 8752). Taking the
// entity off channel 0 and putting it back has CLIENT build it again. Our own
// client stands itself up.
func (w *World) StandSelf(sess *session.Session) {
	w.mu.Lock()
	defer w.mu.Unlock()

	p := w.sessionPlayerLocked(sess)
	conn := sess.Connection()
	if p == nil || conn == nil || p.respawnPending() || p.IsDead() {
		return // still down: the dump that brings it back asks again
	}
	sess.SetSelfDown(false)
	// (the slots and the show: a session kept from before OwnClient was)
	if sess.OwnClient() || conn.EntitySlots() > session.RetailEntitySlots || sess.PartyLayout() != 0 {
		return
	}
	if state := conn.GetServerObject(0); state != nil {
		state.RemoveAndHold(time.Now().Add(selfHold))
	}
}

// SyncSelfChannels writes the session's player into its own state channel
// (0) and its stat channel (0x42) now rather than at the next sync, so a
// respawn's HP and place go out with it, as the reference server's do.
func (w *World) SyncSelfChannels(sess *session.Session) {
	w.mu.Lock()
	defer w.mu.Unlock()

	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return
	}
	conn := sess.Connection()
	if conn == nil {
		return
	}
	if objectID := sess.PlayerObjectID(); objectID != 0 {
		SetEntityState(conn.GetServerObject(0), ForViewerAuras(sess, SerializePlayerUpdate(objectID, p), p.LookDyes(), w.PieceAurasOf(p)))
	}
	if stat := conn.GetClientStatUpdate(); stat != nil {
		stat.SetData(SerializeStatUpdate(p))
	}
}
