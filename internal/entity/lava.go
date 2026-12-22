package entity

import (
	"fmt"
	"log"
	"time"
)

// lava.go — the lava burns a player in it (a GM's petition 2281, 2026-11-17,
// owner-approved: "Enable lava damage per tick").
//
// The lava is the game's own: the zone leaves' lava flag (4) in each world's environment bake
// (internal/ground's env.go, the files beside the ground files), the flag CLIENT's walk sets
// its inLava and atLavaSurface bits from (VIWalkControl's CalcFloor, decomp
// src/viwalkcontrol.cpp). A player is in it when the point just over its feet is (lavaFeet: a
// foot in the lava, wading, counts).
//
// No rule of the live game is known: CLIENT carries VIWalkControl::IsInLava and nothing calls
// it, the client hurts no one itself, and no server code of SOE's survives. So the figure is
// the operator's (config world.lava_*, LavaRule): a share of the player's most hit points
// and/or a flat figure, every Every; with neither, none (the default: off). Optionally its
// fire resistance takes its share as a fire spell's would (resolvePlayerElemental, the
// server's resist model, FR). Not burnt: the dead and those waiting to respawn, a GM (the
// account's at its login) unless in #testmode, which takes every hit in full and holds the
// death off, a GM flying (#fly), a session loading a world. No levitation
// exists on this server (no spell gives one); a player over the lava, not in it, is not
// burnt. A burn says its figure in red with the number on the player (as a hazard's,
// hazards.go), and a death of it is a death as a drowning's.

// LavaRule is what the lava does: PctMaxHP percent of the player's most hit points (its
// MaxHPNow) plus Flat, at least 1 when either is set, every Every (0: 3 s); FireResist lets
// its FR take its share. The zero rule burns no one.
type LavaRule struct {
	PctMaxHP   float64
	Flat       int
	Every      time.Duration
	FireResist bool
}

// On reports a rule that burns.
func (r LavaRule) On() bool { return r.PctMaxHP > 0 || r.Flat > 0 }

// every is its tick.
func (r LavaRule) every() time.Duration {
	if r.Every <= 0 {
		return lavaEveryDefault
	}
	return r.Every
}

func (r LavaRule) String() string {
	if !r.On() {
		return "lava: off"
	}
	return fmt.Sprintf("lava: %g%% of most HP + %d every %v (fire resist %v)", r.PctMaxHP, r.Flat, r.every(), r.FireResist)
}

// lavaEveryDefault is a rule's tick with none given; lavaFeet how far over its feet a player
// is looked at for the lava.
const (
	lavaEveryDefault         = 3 * time.Second
	lavaFeet         float32 = 0.1
)

// lavaWords is a burn's line (ours).
const lavaWords = "The lava burns you for %d."

// SetLava sets the lava's rule.
func (w *World) SetLava(r LavaRule) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.lava = r
}

// Lava is the lava's rule.
func (w *World) Lava() LavaRule {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.lava
}

// playerInLavaLocked reports the player's feet in the lava; false where the server knows
// none. Must be called with the lock held.
func (w *World) playerInLavaLocked(p *Player) bool {
	if w.env == nil {
		return false
	}
	f, ok := w.env.Flags(p.World, p.X, p.Y+lavaFeet, p.Z)
	return ok && f&envLava != 0
}

// dryGround is where a player last stood clear of the lava.
type dryGround struct {
	known    bool
	world    uint8
	instance uint32
	x, y, z  float32
}

// lavaClear is how far under its feet a player on dry ground has no lava: one
// jumping or swimming at the lava's top is over it, not clear of it.
const lavaClear float32 = 4

// noteDryLocked keeps where p stands when it is clear of the lava. Must be
// called with the lock held.
func (w *World) noteDryLocked(p *Player) {
	for d := float32(0); d <= lavaClear; d++ {
		if f, ok := w.env.Flags(p.World, p.X, p.Y+lavaFeet-d, p.Z); ok && f&envLava != 0 {
			return
		}
	}
	p.dry = dryGround{true, p.World, p.Instance, p.X, p.Y, p.Z}
}

// deathSpotLocked is where a rez or a way back brings p back to: where it
// died, or, dead in the lava, the dry ground it last stood on in that world,
// for the lava would kill it again as it came (petition 4779). Must be called
// with the lock held.
func (w *World) deathSpotLocked(p *Player) (x, y, z float32) {
	if d := p.dry; d.known && d.world == p.World && d.instance == p.Instance && w.playerInLavaLocked(p) {
		return d.x, d.y, d.z
	}
	return p.X, p.Y, p.Z
}

// burn is what the rule takes from p now.
func (r LavaRule) burn(p *Player) int {
	n := int(float64(p.MaxHPNow())*r.PctMaxHP/100) + r.Flat
	n = max(n, 1)
	if r.FireResist {
		n = resolvePlayerElemental(playerElem{d0: n, resist: p.StatNow(StatFR)}).Taken
	}
	return n
}

// lavaSystem keeps burning players who stay put and finds players placed in lava by the
// server. Run due burns on their own clocks, between the slower scans for new arrivals.
// Must be called with the lock held.
func (w *World) lavaSystem(now time.Time) {
	if (!w.lava.On() && w.duels.arenaMove == nil) || w.env == nil {
		return
	}
	scan := w.TickCount%hazardEvery == 0
	for _, p := range w.Players {
		if scan || (!p.lavaNext.IsZero() && !now.Before(p.lavaNext)) {
			w.lavaStepLocked(p, now)
		}
	}
}

// lavaStepLocked checks the player's accepted position on movement and on world ticks.
// Both paths share lavaNext so an entry and a world tick cannot burn twice.
func (w *World) lavaStepLocked(p *Player, now time.Time) {
	if w.env != nil && p.HP > 0 && !p.respawnPending() {
		w.noteDryLocked(p)
	}
	rule := w.lava
	fighter := p.arenaStay != nil && !p.arenaStay.observer && p.World == DuelArenaWorld
	if fighter && !rule.On() {
		rule = LavaRule{PctMaxHP: 5, Every: lavaEveryDefault}
	}
	if !rule.On() || p.HP <= 0 || p.respawnPending() || p.justRose(now) || (!fighter && ((p.GM && !p.GMTestMode) || p.flyingNow(now))) {
		p.lavaNext = time.Time{}
		return
	}
	if !w.playerInLavaLocked(p) {
		// out of it the time since its last burn still runs: a step out and
		// back in is not burnt sooner (the owner, 2026-12-16)
		if !now.Before(p.lavaNext) {
			p.lavaNext = time.Time{}
		}
		return
	}
	if now.Before(p.lavaNext) {
		return
	}
	sess := w.findSessionByEntityIDLocked(p.ServerID)
	if sess != nil && sess.StateChannelsHeld() {
		return // loading a world
	}
	p.lavaNext = now.Add(rule.every())
	n := min(rule.burn(p), p.HP)
	if n <= 0 {
		return
	}
	p.HP -= n
	p.StatsDirty = true
	log.Printf("Lava: %s at (%.1f, %.1f, %.1f) world=%d takes %d (HP %d/%d)", p.Name, p.X, p.Y, p.Z, p.World, n, p.HP, p.MaxHPNow())
	if sess != nil {
		me := sess.PlayerObjectID()
		w.sendDamageIndication(sess, me, -n, me, 0)
		w.sendColoredLocked(sess, fmt.Sprintf(lavaWords, n), castRefusalRGB)
	}
	if p.HP <= 0 {
		p.setDeathCause(CauseLava, "lava") // hardcore.go
		w.playerDiedLocked(sess, p, now)
	}
}
