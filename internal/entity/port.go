package entity

import (
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/eqoa/server/internal/database"
)

// port.go — a boss's moment that moves its creature itself between two places
// (database.AbilityPort), and the bind that holds it in one (a quest's bind
// event: handlers/questrune.go). Graal the Leviathan, as the live game's
// players had him: he "ports" between the shore and the sea, healing each
// time (their "despawn/respawn trick"), until a rune of the land or of the
// tide binds him on its side, rooted; a GM, 2026-12-02: "Count it as a
// reset", and the server's own water rules are not to heal him.
//
// The jump: due on the moment's clock in a fight (Every, First, Chance, as any
// moment's), the creature alive and not bound, it is put at once on the other
// of its two places, its spawn and To (in its own world): the one it stands
// farther from. It is the same NPC (its id, its quest spawn's list, its kill's
// credit to come and its corpse are its own), but as a fresh spawn there: its
// hit points full, its hate list, enemy, round, chase and casts under way
// forgotten, every effect on it not its own taken off, its template's fight
// ended (the next fight's clocks begin with it). The place it lands is where
// its next fight begins, so a fight's end brings it back there, never across.
// The players who were on its hate list are told in a line; Say is its line in
// /say as it goes. No new message: its move and its health are its channel's,
// as any NPC's.
//
// Its side: a creature with a port keeps in a chase to the side of the water's
// edge it is on, the water or the land (the edge's tests, water.go), and
// stops at the edge either way, turned to its enemy, its hate kept: it never
// gives up there (a creature of the water gives up at the edge after
// chaseHeld and goes home whole: wholeAgainLocked), so only its jumps heal it;
// and it takes up on sight no one across the edge from it (aggro.go), as a
// creature of the water takes up no one on the land. No hit of a player's passes
// the edge (apartLocked), so its players must come to its side to fight it; from
// the land it hits one in the water within its reach (npcHitApartLocked). Its leash
// and an enemy far off end its fight as any creature's. Without the water
// files none of the side applies.
//
// The bind (BindNPC): no jump for the rest of its life, and rooted (rooted:
// it stands, turning to what it fights, and hits whatever is in its reach and
// casts); a hit never frees it, as a spell's root is broken. Asked on the
// other side, it is put on the side asked first, as its jump does. Never while
// it fights. A death and a new spawn end it.

// portLine is what the players a port took from it are told, by where it lands
// (landing in the water, coming out of it, or with no water known).
const (
	portLineWater = "%s sinks beneath the waves."
	portLineLand  = "%s surges up onto the shore."
	portLineAny   = "%s vanishes, and rises again elsewhere."
)

// portMoment is npc's port (its template's first), nil for none.
func (n *NPC) portMoment() *database.TemplateAbility {
	if n == nil || n.tmpl == nil {
		return nil
	}
	for i := range n.tmpl.moments {
		if m := &n.tmpl.moments[i]; m.Kind == database.AbilityPort && len(m.To) == 4 {
			return m
		}
	}
	return nil
}

// porter reports a creature with a port: it keeps to its side of the water's
// edge, never giving up there (the file's doc). Never a pet or a charmed one.
func (n *NPC) porter() bool { return n.Owner == 0 && n.Charm == nil && n.portMoment() != nil }

// PortBound reports a creature a bind holds (the file's doc).
func (n *NPC) PortBound() bool { return n != nil && n.portBound }

// portTo is a port's other place, its world first.
func portTo(m *database.TemplateAbility) (world uint8, x, y, z float32) {
	return uint8(m.To[0]), float32(m.To[1]), float32(m.To[2]), float32(m.To[3])
}

// portAway reports npc nearer its port's place than its spawn (on its "to"
// side), false for none.
func portAway(npc *NPC, m *database.TemplateAbility) bool {
	if m == nil {
		return false
	}
	_, x, _, z := portTo(m)
	return distXZ(npc.X, npc.Z, x, z) < distXZ(npc.X, npc.Z, npc.SpawnX, npc.SpawnZ)
}

// portLocked is npc's port moment m due (the file's doc): it jumps, and
// reports that its fight is over; false when it does not (bound, dead, a pet,
// a place in another world). Must be called with the lock held.
func (w *World) portLocked(npc *NPC, m *database.TemplateAbility, now time.Time) bool {
	if npc.Dead || npc.HP <= 0 || npc.portBound || npc.Owner != 0 || npc.Charm != nil || len(m.To) != 4 {
		return false
	}
	world, tx, ty, tz := portTo(m)
	if world != npc.World {
		log.Printf("Port: %s (%d): its place is in world %d, it stands in %d: no port", npc.Name, npc.ServerID, world, npc.World)
		return false
	}
	var told []*Player
	for id, th := range npc.Threats {
		if p := w.Players[id]; p != nil && th > 0 {
			told = append(told, p)
		}
	}
	if p := w.Players[npc.CurrentEnemy]; p != nil && !slices.Contains(told, p) {
		told = append(told, p)
	}
	sortPlayersByID(told)
	x, y, z, where := tx, ty, tz, "its place"
	if portAway(npc, m) {
		x, y, z, where = npc.SpawnX, npc.SpawnY, npc.SpawnZ, "its spawn"
	}
	wasIn := w.npcInWaterLocked(npc)
	fromX, fromY, fromZ := npc.X, npc.Y, npc.Z
	w.portJumpLocked(npc, x, y, z)
	if m.Say != "" {
		w.sayNearLocked(npc.Name, npc.World, fromX, fromZ, m.Say)
	}
	line := portLineAny
	switch in := w.npcInWaterLocked(npc); {
	case w.env == nil || in == wasIn:
	case in:
		line = portLineWater
	default:
		line = portLineLand
	}
	for _, p := range told {
		if sess := w.findSessionByEntityIDLocked(p.ServerID); sess != nil {
			w.sendChatToSession(sess, fmt.Sprintf(line, npc.Name))
		}
	}
	log.Printf("Port: %s (%d) jumps from (%.1f, %.1f, %.1f) to %s (%.1f, %.1f, %.1f), whole (%d), its fight with %d forgotten",
		npc.Name, npc.ServerID, fromX, fromY, fromZ, where, x, y, z, npc.HP, len(told))
	return true
}

// portJumpLocked puts npc at (x, y, z) in its world as a fresh spawn there (the
// file's doc): its fight forgotten, every effect on it not its own taken off,
// its hit points full, facing the way it came. Must be called with the lock
// held.
func (w *World) portJumpLocked(npc *NPC, x, y, z float32) {
	oldX, oldZ := npc.X, npc.Z
	if dx, dz := oldX-x, oldZ-z; dx != 0 || dz != 0 {
		npc.Facing = headingTo(dx, dz)
	}
	npc.stopMoving()
	npc.X, npc.Y, npc.Z = x, y, z
	npc.swimming, npc.under, npc.wasUnder = false, false, false
	if w.SpatialIndex != nil {
		w.SpatialIndex.Update(npc.ServerID, oldX, oldZ, x, z)
	}
	// its fight, as a new spawn's (respawnNPCLocked)
	npc.Threats = nil
	npc.resetKillCreditLocked()
	forgetHate(npc) // hcrules.go
	npc.CurrentEnemy = 0
	npc.endRound()
	npc.endTemplateFight() // its clocks begin with its next fight (classtemplate.go)
	npc.chase = chaseState{}
	w.npcCasts = slices.DeleteFunc(w.npcCasts, func(c *npcCast) bool { return c.npc == npc }) // a cast under way lands nowhere
	// what is on it: its own (a buff of its template's) kept, the rest gone
	npc.Effects = slices.DeleteFunc(npc.Effects, func(e *ActiveEffect) bool { return e.Caster != npc.ServerID })
	npc.syncEffectMaxHP() // pet.go: a maximum's effect gone
	npc.HP = npc.MaxHP
	npc.regenAt, npc.healing = time.Time{}, false
	w.wakeNPCLocked(npc) // its enemy and hit points changed (npcsets.go)
}

// portSideLocked is the side of the water's edge a creature with a port keeps
// to in a chase (the file's doc): keep, and wet for the water. keep is false
// for any other creature, a bound one, and with no water known. Must be called
// with the lock held.
func (w *World) portSideLocked(npc *NPC) (keep, wet bool) {
	if w.env == nil || npc.portBound || !npc.porter() {
		return false, false
	}
	return true, w.edgeInLocked(npc.World, npc.X, npc.Y, npc.Z)
}

// portStepKeepsLocked reports a step of a creature with a port to (x, z) as one
// that keeps it on its side, wet the water's: on the water's side, the water at
// least half a unit deep at its feet there (edgeInLocked); on the land's, no
// water at its feet there at all (edgeWetLocked). Its feet are on the floor
// there for one on the ground (waterAheadLocked's), else at its height. Must be
// called with the lock held.
func (w *World) portStepKeepsLocked(npc *NPC, wet bool, x, z float32) bool {
	y := npc.Y
	if w.ground != nil && w.spawnOnGroundLocked(npc) {
		if f, ok := w.ground.Floor(npc.World, x, y, z); ok {
			y = f
		}
	}
	if wet {
		return w.edgeInLocked(npc.World, x, y, z)
	}
	return !w.edgeWetLocked(npc.World, x, y, z)
}

// portEdgeLocked is a creature with a port held at the water's edge in its
// chase of an enemy at (x, y, z), d off, wet its side the water's: standing,
// turned to it. An enemy within its reach it fights, but from the water one dry on
// the land; any other it waits for, its hate kept, and never gives up on (the file's
// doc). Must be called with the lock held.
func (w *World) portEdgeLocked(npc *NPC, wet bool, x, y, z, d, reach float32) (inReach, giveUp bool) {
	if npc.moving() {
		npc.stopMoving()
	}
	if wet {
		return d <= reach && w.wetAtLocked(npc.World, x, y, z), false
	}
	return d <= reach, false // one in the water beside the bank too (npcHitApartLocked)
}

// BindOutcome is what a bind (BindNPC) did.
type BindOutcome int

const (
	// BindDone: bound now
	BindDone BindOutcome = iota
	// BindFighting: in a fight, so not bound
	BindFighting
	// BindAlready: bound before: nothing done
	BindAlready
	// BindGone: not in the world, or dead
	BindGone
)

// BindNPC binds the NPC of that id where a quest's rune holds it (the file's
// doc): a creature with a port on its port's place (away) or on its spawn
// (else), put there first, as its jump does, when it stands on the other;
// any other where it stands. Not while it fights (someone on its hate list, or
// an enemy it is on), nor twice; by is for the log.
func (w *World) BindNPC(id EntityID, away bool, by string) BindOutcome {
	w.mu.Lock()
	defer w.mu.Unlock()
	npc, ok := w.NPCs[id]
	switch {
	case !ok || npc.Dead || npc.HP <= 0:
		return BindGone
	case npc.portBound:
		return BindAlready
	case len(npc.Threats) > 0 || npc.CurrentEnemy != 0:
		return BindFighting
	}
	moved := ""
	if m := npc.portMoment(); m != nil && portAway(npc, m) != away {
		if world, x, y, z := portTo(m); away && world == npc.World {
			w.portJumpLocked(npc, x, y, z)
			moved = " (moved to its place first)"
		} else if !away {
			w.portJumpLocked(npc, npc.SpawnX, npc.SpawnY, npc.SpawnZ)
			moved = " (moved to its spawn first)"
		}
	}
	npc.portBound = true
	npc.stopMoving()
	log.Printf("Port: %s (%d) bound by %s at (%.1f, %.1f, %.1f)%s", npc.Name, npc.ServerID, by, npc.X, npc.Y, npc.Z, moved)
	return BindDone
}

// NPCBindState is the NPC of that id: its name, alive in the world, bound
// (BindNPC), and in a fight.
func (w *World) NPCBindState(id EntityID) (name string, alive, bound, fighting bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	npc, ok := w.NPCs[id]
	if !ok || npc.Dead || npc.HP <= 0 {
		return "", false, false, false
	}
	return npc.Name, true, npc.portBound, len(npc.Threats) > 0 || npc.CurrentEnemy != 0
}

// PortState is what a restart that keeps the sessions carries of the NPC of
// that id for the quest spawn made again in its place (handlers/keep.go): on
// its port's place (away) and bound; ok false for one not alive in the world.
func (w *World) PortState(id EntityID) (away, bound, ok bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	npc, found := w.NPCs[id]
	if !found || npc.Dead {
		return false, false, false
	}
	return portAway(npc, npc.portMoment()), npc.portBound, true
}

// RestorePort puts a quest spawn made again after a restart back as it was
// (PortState): on its port's place when away, and bound when bound, as a
// fresh spawn there. Nothing for one not alive.
func (w *World) RestorePort(id EntityID, away, bound bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	npc, ok := w.NPCs[id]
	if !ok || npc.Dead {
		return
	}
	if m := npc.portMoment(); away && m != nil && !portAway(npc, m) {
		if world, x, y, z := portTo(m); world == npc.World {
			w.portJumpLocked(npc, x, y, z)
		}
	}
	if bound {
		npc.portBound = true
		npc.stopMoving()
	}
	log.Printf("Port: %s (%d) back after a restart at (%.1f, %.1f, %.1f), bound %v", npc.Name, npc.ServerID, npc.X, npc.Y, npc.Z, npc.portBound)
}
