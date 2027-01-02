package entity

import (
	"log"
	"math"
	"time"
)

// A creature that fights runs at its enemy (F3 20261025-165533: "Mobs
// currently do not chase you when they agro. They also do not attack
// consistently, only ever seeing the occasional hit if my character is in
// melee range"). Until then the AI dropped an enemy the moment it stood more
// than 10 from the NPC, which never moved: a pull from range ended the fight
// at once, and a player stepping about in a fight lost the creature's
// attention and its rounds with it, which came back only with the player's
// next hit; nor did a creature turn to face whom it fought.
//
// Now an NPC fighting a player:
//   - runs at it (NPCRunSpeed) until it is a little inside its reach
//     (npcCloseIn), and keeps there as its enemy moves, so a step back is
//     still within it and one that backs off is followed in one walk; its
//     velocity on its channel is the pace it moves at each tick, with the
//     walk or the run to match, as CLIENT's ExtrapolateMove and
//     SetLocomotion want it (a creature following a backing player walks
//     after it rather than sliding); a round's hits that fall due while it
//     is out of reach are lost (the next round begins in reach);
//   - in reach, fights its rounds (rounds.go), turned to its enemy every
//     tick, and once it has closed in, stands;
//   - gives up past its leash (leashLocked from where the fight began, 300
//     for every NPC loaded: F3 20261027-170731, a GM's "at least 3 times the
//     range" of the 100 it was, which PoD's Twins left after about 30 m) or
//     when its enemy is far off or gone to another world: its threats are
//     dropped and it runs back to where the fight
//     began, a creature that does not wander (a guard at its post) facing
//     as it was spawned. Hit on the way, it fights again.
//
// The reference server's chase is recorded (pcaps/ps2_main_capture.pcap, the Lv49
// guard Jasper Darvar after a bard who pulled him with a spell from 14 off,
// claude-notes/attack-range-20261025.md): he ran at 9.9 a second (107 units
// of path in 10.8 s, about a unit each tenth of a second; his channel said
// 10.3), so a player at the base run (8.83) does not get away; he came on at
// that pace until a step brought him within his reach of where the server
// last had the player, and stood there: 3.5 off a player who had stopped,
// the next round's swing 0.2 s later; a player who kept backing off he
// followed by turns. Until F3 pass 16 the pace was the player's own base run
// and the creature stood at 70% of its reach, 3.15 off: inside a big one's
// body, as nothing gave a big one its reach (reach.go).

// NPCRunSpeed is a creature's pace on its way home: the reference server's 9.9.
const NPCRunSpeed float32 = 9.9

// NPCChaseSpeed is a creature's pace in a chase: a player's base run
// (RunSpeed, 8.83), below the reference server's 9.9 (the owner, 2026-11-14: "neo should
// be able to outrun the mobs to kite. players cannot exceed spirit of wolf
// speed"): a player at the base run is kept pace with, the movement masteries
// (MoveRate) pull away, and Spirit of the Wolf (11.48) is gone. A template's
// run_speed (Mr. Moogie, the epic bears) is its own in both.
var NPCChaseSpeed = RunSpeed

// An explicit template speed applies equally to chases, retreats and resets.
func (n *NPC) runPace(base float32) float32 {
	if n.tmpl != nil && n.tmpl.RunSpeed > 0 {
		base = float32(n.tmpl.RunSpeed)
	} else if n.icetombKing {
		base = 12 // about 4.5% faster than Spirit of the Wolf
	}
	if n.raidBossSoW() {
		// Innate SoW cannot expire, be dispelled or break on an attack.
		return max(base, RunSpeed*speedBuff)
	}
	return base
}

// runSpeed is the NPC's pace on its way home.
func (n *NPC) runSpeed() float32 {
	return n.runPace(NPCRunSpeed)
}

// chaseSpeed is also the base pace used by scripted retreats and their deadlines.
func (n *NPC) chaseSpeed() float32 {
	return n.runPace(NPCChaseSpeed)
}

// npcStopShort is how far inside its reach a chasing creature stands: half
// of the reference server's last step (a unit), whose stops fell between 3.5 and 4.5
// off a still player.
const npcStopShort float32 = 0.5

// chaseSlack is the shortest step a creature takes (none of a hair's
// width): closer than that to where it would stop, it stands.
const chaseSlack float32 = 0.05

// chaseGain is how fast a creature closes on where it would stop: its pace
// over its enemy's has this many units a second for each unit left. At 8 it
// runs at full pace to within a unit and a quarter of where it stops, as
// the reference server's came on at full pace to its last step (it was 4, an easing
// over the last 2.5 units that held it out of reach 0.2 s longer).
const chaseGain float32 = 8

// npcStop is where a chasing creature stands off its enemy: just inside its
// reach.
func npcStop(npc *NPC) float32 {
	return npcReach(npc) - npcStopShort
}

// slopeStop is npcStop on a slope, across the ground from an enemy up over
// or under it: what their heights leave of the reach, npcStopShort inside it.
// A player's swing is measured in height too (inReach), so one that stood its
// whole stop off across the ground hit a player over it on a steep bank who
// could not hit it back (Live petition 8336, 2026-12-30: "mobs will be aggro
// of me and stop out of my melee range"; the gharials of the river banks).
// Where it can come no nearer it fights from where it is, as before.
func slopeStop(reach, up float32) float32 {
	return reachUnder(reach, up) - npcStopShort
}

// npcGiveUp is how far off an enemy may be before the fight ends at once
// (a teleport, a fast runner long gone): past every client's view.
const npcGiveUp float32 = 300

// DefaultLeash is the leash of an NPC that has none set, and of every NPC
// loaded (ours: three times the 100 it was, F3 20261027-170731).
const DefaultLeash float32 = 300

// leashLocked is how far npc follows from where its fight began: a town
// guard's after a creature (guards.go), else a Sky Twin's (skyTwinsLeash), else a GM's npcaggro leash for its
// name (petition 1535), else its own, else DefaultLeash. Must be called with
// the lock held.
func (w *World) leashLocked(npc *NPC) float32 {
	if g := w.guardLeashLocked(npc); g > 0 {
		return g
	}
	if npc.skyTwins != nil {
		return skyTwinsLeashNow // the isle's width, whatever its row says (skytwins.go)
	}
	if l := w.aggro.leashFor(npc.Name); l > 0 {
		return l
	}
	if npc.LeashRadius > 0 {
		return npc.LeashRadius
	}
	return DefaultLeash
}

// chaseState is a fight's movement: where it began (the leash's centre, and
// home after it), its last step, and the way home.
type chaseState struct {
	on            bool
	returning     bool
	returnToSpawn bool // a summoned assassin fights at the ambush spot, then goes back to camp

	fromX, fromY float32
	fromZ        float32
	last         time.Time
	route        chaseRoute // its way round, while it has one (chaseroute.go)
	// goal is the enemy its way was made for: a new enemy gets a way of its
	// own (forRoute), the chase's start kept for the leash
	goal EntityID
	// heldSince is when its steps toward its enemy began to be refused, the
	// ground in the way (chaseHeld); zero once one is not
	heldSince time.Time
	// evaded is a fight given up (giveUpLocked): home, it is whole again
	// (atHomeLocked)
	evaded bool
	// homeHeldSince is the same on its way home (homeSystem)
	homeHeldSince time.Time
	// shoreSince is when every player of a creature of the water's fight
	// (shoreHeldLocked) began to stand dry on the land; zero while one is wet
	shoreSince time.Time
	// wetHome is a way home whose dry search found nothing: the rest of it as
	// before, through the water where that is the way (landwater.go)
	wetHome bool
	// edgeHeld is a creature of the water held at its edge this tick, its enemy
	// out of its reach (waterEdgeLocked), kept on its way home from there:
	// nothing passes between it and anyone out of its reach (water.go's
	// edgeHeldFrom)
	edgeHeld bool
	// heldFor is how long it has been held from the players of the fight in all,
	// freeFor how long since it last was, and unanswered how long a creature that
	// holds its post has had no player it can answer (noreprisal.go)
	heldFor, freeFor, unanswered time.Duration
}

// chaseHeld is how long a chase's steps may be refused, the ground in their way
// and nothing to go round by (a swimmer under a bank too high to climb, its
// enemy on the land over it), before it gives up as past its leash: its enemy
// is out of its reach where it is, and stays so (petition 1500).
const chaseHeld = 8 * time.Second

// forRoute keeps the chase's way for the enemy id, dropping one made for
// another (petition 1280: a creature turned from a player to a pet ran on
// along its way to the player).
func (c *chaseState) forRoute(id EntityID) {
	if c.goal != id {
		c.route = chaseRoute{}
		c.goal = id
	}
}

// npcReach is how near an NPC must be to hit: CLIENT's melee reach, the
// player's own against it (attack.go's meleeReach, and a big creature's
// allowance, reach.go), so the two stand within each other's reach. Its
// hits land within it of where the server has the player, as the reference server's
// did (its own view of the player, a channel behind the player's 0x40, put
// every one of Jasper Darvar's 68 hits within 4.5 (4.44 the furthest),
// though he hit a player kiting him 5.7 to 7.7 off by the player's own
// reckoning).
func npcReach(npc *NPC) float32 {
	return meleeReach + npcReachExtra(npc)
}

// chaseStepDT is the time since the fight's last step (a stalled tick does
// not jump it), the step's clock set to now.
func (n *NPC) chaseStepDT(now time.Time) float32 {
	dt := float32(0)
	if !n.chase.last.IsZero() {
		dt = float32(now.Sub(n.chase.last).Seconds())
	}
	n.chase.last = now
	if dt > 0.5 {
		dt = 0.5
	}
	if dt < 0 {
		dt = 0
	}
	return dt
}

// npcTurnRate is how fast a creature turns to the enemy in its reach, in radians
// a second, and npcTurnReach the reach that rate is for (petition 1177:
// "Mobs need to turn when in combat SLIGHTLY slower ... Rogue need to be able to
// run around them in circles and get off backstabs ... Needs a very subtle delay
// just enough for a rogue flipping around them on the sides"). Ours: a rogue at the
// walk's run of 8.83, circling at 3, goes round at 169 degrees a second, so it gains
// 34 degrees a second on the creature's 135 and is behind in under 3 s; at 11.48 in
// about 1. A larger creature's reach is circled wider, so it turns the slower for it.
const (
	npcTurnRate          = 135 * math.Pi / 180
	npcTurnReach float32 = 4.5
)

// turnedInFight is a creature's facing after dt of its fight with an enemy d off,
// wanting to face want: at once past its reach (a chase runs the way it faces), else
// by no more than its rate.
func turnedInFight(npc *NPC, want, d, reach, dt float32) float32 {
	if d > reach {
		return want
	}
	most := npcTurnRate * dt
	if reach > npcTurnReach {
		most *= npcTurnReach / reach
	}
	return turnToward(npc.Facing, want, most)
}

// turnToward is a heading turned the short way toward want, by no more than most
// radians.
func turnToward(from, want, most float32) float32 {
	d := math.Mod(float64(want-from), 2*math.Pi)
	if d > math.Pi {
		d -= 2 * math.Pi
	} else if d < -math.Pi {
		d += 2 * math.Pi
	}
	if math.Abs(d) <= float64(most) {
		return want
	}
	if d < 0 {
		most = -most
	}
	h := math.Mod(float64(from+most), 2*math.Pi)
	if h < 0 {
		h += 2 * math.Pi
	}
	return float32(h)
}

// chaseLocked is a fighting NPC's movement this tick toward its enemy at
// (x, y, z), moving at (vx, vz) a second as its last word says (a player's
// 0x40): it reports whether the enemy is in reach (fight on), and gives up
// (giveUp) when the leash or the distance says so. Its way is straight while
// the ground lets it run so, else round (chaseroute.go). Must be called with
// the lock held.
func (w *World) chaseLocked(npc *NPC, x, y, z, vx, vz float32, now time.Time) (inReach, giveUp bool) {
	dives, depth := w.divesToLocked(npc, x, y, z), y // waterdepth.go
	npc.diving = npc.diving || dives
	if dives {
		depth = w.diveDepthLocked(npc, x, y, z) // its body kept in the water (seabody.go)
	}
	last, held := npc.chase.last, npc.chase.heldSince
	inReach, giveUp = w.chaseAcrossLocked(npc, x, y, z, vx, vz, dives, y-depth, now)
	if dives && !giveUp {
		inReach, giveUp = w.diveLocked(npc, x, y, z, depth, inReach, last, held, now)
	}
	if w.reachesPulledLocked(npc) { // petpull.go: it comes to its enemy, and gives up only by its leash
		if !giveUp && (!inReach || w.apartInHeightLocked(npc, x, y, z)) {
			inReach = w.pulledArrivesLocked(npc, x, y, z, now)
		} else {
			npc.pullStuck = pullStuck{}
		}
		return inReach, giveUp
	}
	return inReach, giveUp || w.heldTooLongLocked(npc, inReach, !held.IsZero(), last, now)
}

// openChase begins the NPC's chase where it stands, unless it is on one.
func (n *NPC) openChase() {
	if !n.chase.on {
		fx, fy, fz := n.X, n.Y, n.Z
		if n.chase.returning {
			// on its way home from a fight: that home kept, not a place in the
			// water it was crossing (landwater.go)
			fx, fy, fz = n.chase.fromX, n.chase.fromY, n.chase.fromZ
		}
		n.chase = chaseState{on: true, fromX: fx, fromY: fy, fromZ: fz}
	}
	n.chase.returning = false
}

// chaseAcrossLocked is chaseLocked across the ground; dives is whether the creature's depth follows its
// enemy's (diveLocked), and under how far under him it stays for its body (seabody.go). Must be called with
// the lock held.
func (w *World) chaseAcrossLocked(npc *NPC, x, y, z, vx, vz float32, dives bool, under float32, now time.Time) (inReach, giveUp bool) {
	npc.openChase()
	npc.chase.edgeHeld = false                        // set again while its edge holds it (waterEdgeLocked)
	npc.chase.route.deep = w.reachesPulledLocked(npc) // petpull.go
	// one a pet pulled that stands by its enemy stays there, as it was put (petpull.go)
	put := npc.chase.route.deep && distXZ(npc.X, npc.Z, x, z) <= npcReach(npc) && absf(y-npc.Y) <= routeLevel
	if !put && w.liftOutLocked(npc) {
		log.Printf("Chase: %s was in the ground at (%.1f, %.1f, %.1f): set on the floor over it", npc.Name, npc.X, npc.Y, npc.Z)
	}
	// its steps held by the ground since (kept only by a step refused again)
	held := npc.chase.heldSince
	npc.chase.heldSince = time.Time{}
	dt := npc.chaseStepDT(now)
	// held where it stands: by a root, or by its own cast (castHeld: petition
	// 1593, a creature stops moving while it casts), or holding its post (npcaggro's
	// holds: Tallon Zek's sentry "cannot be pulled out of position", t218)
	still := npc.rooted(now) || npc.castHeld(now) || w.aggro.holdsFor(npc.Name)
	d := distXZ(npc.X, npc.Z, x, z)
	leash := w.leashLocked(npc)
	if d > npcGiveUp || distXZ(npc.X, npc.Z, npc.chase.fromX, npc.chase.fromZ) > leash {
		return false, true
	}
	if w.shoreHeldLocked(npc, now) || w.postHeldLocked(npc, dt) {
		return false, true
	}
	reach, stop := npcReach(npc), npcStop(npc)
	if under > 0 {
		reach = reachUnder(reach, under)
		stop = reach - npcStopShort
	}
	// a creature that shoots fights from its bow's reach where it sees its enemy,
	// on another floor or not (npcshoot.go)
	shot, shooting := w.shootReachLocked(npc, d, x, y, z)
	if shooting {
		reach, stop = shot, shot-npcStopShort
	} else if up := absf(y - npc.Y); under <= 0 && up <= routeLevel {
		stop = min(stop, slopeStop(reach, up))
	}
	speed := npc.chaseSpeed() * npc.snareFactor(now)
	// its enemy over or under it, on another floor within its reach across the
	// ground (a ledge): no fight from there, but its way round to it at its run,
	// where the ground has one (chaseroute.go)
	if !shooting && !dives && d <= reach+routeLook && absf(y-npc.Y) > routeLevel && !still && dt > 0 {
		way := w.routeWayLocked(npc, &npc.chase.route, x, y, z, d, speed*dt, true, now)
		if way == routeFollow {
			return false, w.chaseRouteLocked(npc, speed, dt, held, now)
		}
		if way == routeWait {
			npc.stopMoving()
			return false, false
		}
	}
	if f := npc.gukMini; f != nil && f.gukPull != nil && f.Phase == shieldTurn {
		npc.Facing = f.Heading
	} else if d > 0 {
		npc.Facing = turnedInFight(npc, headingTo(x-npc.X, z-npc.Z), d, reach, dt)
	}
	// its pace: the speed its enemy moves away at (a player's velocity, out
	// of its last 0x40) and a closing on what is left to stop (chaseGain a
	// second of it), at most its run. A player's place changes only when its
	// 0x40 comes, about ten a second against the tick's ten, so a step to its
	// place each tick went by turns too far and nowhere: CLIENT drew a walk
	// and a stand by turns. A step that stopped dead on arriving, or a wait
	// in reach until its enemy left it, drew a slide.
	var away float32
	if d > 0 {
		away = max((vx*(x-npc.X)+vz*(z-npc.Z))/d, 0)
	}
	pace := min(away+chaseGain*(d-stop), speed)
	step := pace * dt
	if step <= chaseSlack || still || dt <= 0 {
		// closed in, its enemy still (or held where it stands by a root or
		// its cast):
		// standing, turned to its enemy
		if npc.moving() {
			npc.stopMoving()
			log.Printf("Chase: %s stands %.2f off its enemy (reach %.2f)", npc.Name, d, reach)
		}
		if !shooting && !dives && absf(y-npc.Y) > routeLevel && w.floorKnownLocked(npc.World, x, y, z) {
			// under or over its enemy, on another floor the ground knows, with
			// no way found to it: no fight through the floor (a clump of slime
			// on the floor 10 under its players, 2026-11-11), and held as a
			// blocked step is, so it gives up at chaseHeld. Where the ground
			// knows no floor under the enemy (something it stands on that the
			// baked ground lacks) the creature fights by the map, as before
			if held.IsZero() {
				held = now
			}
			npc.chase.heldSince = held
			if w.staysInWaterLocked(npc) && !w.waterAtLocked(npc.World, x, y+bodyAbove, z) {
				// a creature of the water under an enemy wading on a shelf over it
				// (the Isle of Dread's shallows, Megaladon's: water.go): held at its
				// edge, nothing passes between them while it is
				npc.chase.edgeHeld = true
			}
			return false, now.Sub(held) >= chaseHeld
		}
		return d <= reach, false
	}
	ux, uz := (x-npc.X)/d, (z-npc.Z)/d
	if keep, wet := w.portSideLocked(npc); keep && !w.portStepKeepsLocked(npc, wet, npc.X+ux*step, npc.Z+uz*step) {
		// a creature with a port keeps to its side of the water's edge, and
		// waits at it, never giving up there (port.go)
		return w.portEdgeLocked(npc, wet, x, y, z, d, reach)
	}
	inWater := w.staysInWaterLocked(npc)
	if inWater && !w.waterAheadLocked(npc, npc.X+ux*step, npc.Z+uz*step) {
		// a creature of the water stops at its edge, turned to its enemy
		// (water.go)
		return w.waterEdgeLocked(npc, x, y, z, d, reach, held, now)
	}
	// the way: straight while the ground lets it run so, else round what stands
	// between, at its run (chaseroute.go)
	way := w.routeWayLocked(npc, &npc.chase.route, x, y, z, d, step, false, now)
	if way == routeFollow {
		return false, w.chaseRouteLocked(npc, speed, dt, held, now)
	}
	if way == routeWait {
		if npc.moving() {
			npc.stopMoving()
		}
		return d <= reach && absf(y-npc.Y) <= routeLevel, false
	}
	oldX, oldY, oldZ, oldSwim := npc.X, npc.Y, npc.Z, npc.swimming
	keptIn := inWater && w.keepsInLocked(npc, npc.X, npc.Y, npc.Z) // in its water now (not up a slime bank)
	guarded := w.routesFor(npc) && !now.Before(npc.chase.route.failedUntil)
	npc.X += ux * step
	npc.Z += uz * step
	noFloor := w.groundNPCLocked(npc)
	// off a ledge to a floor well under its enemy, the way searched or not: never
	// a way to it, and no way back up (Heirloom 2821/2823: an Odus phantom whose
	// search found nothing ran straight at a pet on the ramp over it and fell
	// ten into the trench beside the ramp, under the floor its players stood on)
	pit := npc.Y < oldY-legDrop && y > npc.Y+routeLevel
	if (guarded && (npc.Y < oldY-legDrop || (npc.Y > oldY+routeClimb && !(npc.swimming && !oldSwim)))) || pit || w.intoGroundLocked(npc, noFloor) || w.movedUnderLocked(npc) {
		// off an edge the look ahead stepped over (or into the water below it),
		// into the ground (a bank too high out of the water, a face too steep:
		// groundnpc.go), or under a floor (a slab a little higher than a step,
		// groundnpc.go): not taken, and the way searched at the next step
		// (chaseroute.go); with none, it holds there, and gives up at chaseHeld
		npc.X, npc.Y, npc.Z, npc.swimming, npc.under = oldX, oldY, oldZ, oldSwim, npc.wasUnder
		npc.chase.route.edge = true
		npc.stopMoving()
		if held.IsZero() {
			held = now
		}
		npc.chase.heldSince = held
		in := d <= reach && absf(y-npc.Y) <= routeLevel
		return in, !in && now.Sub(held) >= chaseHeld
	}
	if keptIn && !w.keepsInLocked(npc, npc.X, npc.Y, npc.Z) {
		// the step took a creature of the water out of it (a swimmer off the
		// ground lifted up the sea's bed onto the beach: the Isle of Dread's
		// manta rays, petition 2190): not taken, it stops at the edge
		npc.X, npc.Y, npc.Z, npc.swimming, npc.under = oldX, oldY, oldZ, oldSwim, npc.wasUnder
		return w.waterEdgeLocked(npc, x, y, z, d, reach, held, now)
	}
	if w.SpatialIndex != nil {
		w.SpatialIndex.Update(npc.ServerID, oldX, oldZ, npc.X, npc.Z)
	}
	npc.VelX, npc.VelY, npc.VelZ = ux*pace, 0, uz*pace
	npc.Loco = LocoWalk
	if pace >= NPCRunFrom {
		npc.Loco = LocoRun
	}
	npc.Loco = locoIn(npc.Loco, npc.swimming, pace) // a chase into deep water swims (water.go)
	if !shooting && !dives && w.underEnemyLocked(npc, x, y, z, d, now) {
		// running to and fro under an enemy it has no way to: held from it as one
		// that stands there is (noreprisal.go), and no fight through the floor
		if held.IsZero() {
			held = now
		}
		npc.chase.heldSince = held
		return false, false
	}
	return d-step <= reach, false
}

// chaseRouteLocked is a chase's step along its way round (followRouteLocked),
// and whether it gives up there: a step the ground refuses holds it as a straight
// one does, since held, to chaseHeld. Must be called with the lock held.
func (w *World) chaseRouteLocked(npc *NPC, speed, dt float32, held, now time.Time) (giveUp bool) {
	if !w.followRouteLocked(npc, &npc.chase.route, speed, dt) {
		return false
	}
	if held.IsZero() {
		held = now
	}
	npc.chase.heldSince = held
	return now.Sub(held) >= chaseHeld
}

// waterEdgeLocked is a creature of the water held at the water's edge in its
// chase of an enemy at (x, y, z), d off: standing, turned to it. An enemy in
// the water, or wading at the edge, within its reach it fights; one out of its
// reach, on the dry land or wading in shallows it cannot come to, it cannot
// fight (nothing passes between them: water.go's edgeHeldFrom), and once it
// has stood so for chaseHeld it breaks off and goes home, as a chase the
// ground holds does (Heirloom petitions 2189/2190, the owner, 2026-11-15: "the
// sting rays chased players out of water at isle of dread"). A wader out of its
// reach held it at its edge for ever, unhit and unhitting (Heirloom, 2026-12-03:
// water.go). Must be called with the lock held.
func (w *World) waterEdgeLocked(npc *NPC, x, y, z, d, reach float32, held, now time.Time) (inReach, giveUp bool) {
	if npc.moving() {
		npc.stopMoving()
	}
	if d <= reach && w.wetAtLocked(npc.World, x, y, z) {
		return true, false // its enemy in the water with it, in its reach
	}
	npc.chase.edgeHeld = true
	if npc.porter() {
		return false, false // it waits at the edge, its hate kept, never whole by giving up (port.go)
	}
	if held.IsZero() {
		held = now
	}
	npc.chase.heldSince = held
	return false, now.Sub(held) >= chaseHeld
}

// shoreHeldLocked reports a creature of the water whose fight's players have
// all stood dry on the land for chaseHeld: it gives up, as waterEdgeLocked's
// chase of one does, even while it fights a pet or mercenary in the water with
// it (the owner, 2026-12-03: "mercs are killing megaladon on shore while he is
// in water": Gainz's mercenaries and pets tanked the Isle of Dread's Megaladon
// at the water's edge while he stood 17.8 off on the beach and cast, and it
// never gave up). A fight's players are those on its hate list and the owners
// of the pets and mercenaries on it. No hit passes the water's edge between a
// body in the water and a dry one (apartBodies), so a dry player is out of its
// reach wherever he stands; one wet (in the water, or wading) keeps the fight
// on. A fight with no player in it (a charmed creature's alone) is as before,
// and so is a porter's (port.go). Must be called with the lock held.
func (w *World) shoreHeldLocked(npc *NPC, now time.Time) bool {
	if npc.porter() || npc.Owner != 0 || !w.staysInWaterLocked(npc) {
		npc.chase.shoreSince = time.Time{}
		return false
	}
	players, wet := 0, false
	w.fightPlayersLocked(npc, func(p *Player) {
		players++
		wet = wet || w.wetAtLocked(p.World, p.X, p.Y, p.Z)
	})
	if players == 0 || wet {
		npc.chase.shoreSince = time.Time{}
		return false
	}
	if npc.chase.shoreSince.IsZero() {
		npc.chase.shoreSince = now
	}
	return now.Sub(npc.chase.shoreSince) >= chaseHeld
}

// giveUpLocked ends an NPC's fight past its leash: its threats dropped,
// its round with them, and the way home begun. With nobody of the fight in its
// reach it is whole again there and then: healed only once home, one more hit on
// its way began a new fight with its hurt kept, and a player on a ledge killed it
// so, a give-up at a time. With somebody in its reach (a group at it, its enemy
// alone on a ledge) it heals once home, as before, and the group's next hit goes
// on with the fight. Must be called with the lock held.
func (w *World) giveUpLocked(npc *NPC) {
	alone := !w.foeInReachLocked(npc)
	w.endAssassinBossLocked(npc)
	w.endGukMiniLocked(npc.gukMini)
	if npc.tfight != nil && npc.tfight.chareek != nil {
		npc.endTemplateFight() // detach his previous bodyguards even on an immediate repull
	}
	if npc.tfight != nil && npc.tfight.hoptor != nil {
		w.resetHoptorLocked(npc)
	}
	if f := npc.skyTwins; f != nil && f.active {
		f.evaded = true
	}
	npc.Threats = nil
	npc.resetKillCreditLocked()
	forgetHate(npc) // and its hate's holders (hcrules.go)
	npc.CurrentEnemy = 0
	npc.endRound()
	if npc.chase.on {
		npc.chase.evaded = true // whole again once home (atHomeLocked)
	}
	if alone || !npc.chase.on {
		w.wholeAgainLocked(npc) // nobody it could hit, or it never moved: home already
	}
	w.goHomeLocked(npc)
	w.companionsHomeLocked(npc) // its pets home with it (companion.go)
}

// foeInReachLocked reports anybody on npc's hate list its melee reaches from
// where it stands: a player, or a pet, a mercenary or another creature. Must be
// called with the lock held.
func (w *World) foeInReachLocked(npc *NPC) bool {
	for id := range npc.Threats {
		if p := w.Players[id]; p != nil {
			if !p.IsDead() && p.World == npc.World && w.npcSharesLocked(npc, p) && w.inReachLocked(npc, p) {
				return true
			}
		} else if o := w.NPCs[id]; o != nil && !o.Dead && o.World == npc.World && w.npcsShareLocked(npc, o) &&
			distXZ(npc.X, npc.Z, o.X, o.Z) <= npcReach(npc) && absf(o.Y-npc.Y) <= npcLevel(npc) {
			return true
		}
	}
	return false
}

// turnFromGoneLocked is a creature whose enemy is gone (foeGoneLocked: gated
// off, or in another world) while others it fights are still by it: the gone
// are off its hate list and it turns to the next it hates, the fight going on,
// where it gave the whole fight up and came home whole with the rest of the
// group still at it (Live petition 7825). False, with nothing changed, for one
// whose enemy is there (its leash, or the ground, ended the chase) or that has
// nobody else by it. Must be called with the lock held.
func (w *World) turnFromGoneLocked(npc *NPC) bool {
	if !w.foeGoneLocked(npc, npc.CurrentEnemy) {
		return false
	}
	var gone []EntityID
	left := false
	for id := range npc.Threats {
		if w.foeGoneLocked(npc, id) {
			gone = append(gone, id)
		} else if w.tauntHolderStandsLocked(npc, id) {
			left = true
		}
	}
	if !left {
		return false
	}
	from := npc.CurrentEnemy
	for _, id := range gone {
		delete(npc.Threats, id)
	}
	npc.CurrentEnemy = w.pickEnemyLocked(npc)
	w.wakeNPCLocked(npc)
	log.Printf("Chase: %s turns from %s, who is gone, to %s", npc.Name, w.entityNameLocked(from), w.entityNameLocked(npc.CurrentEnemy))
	return true
}

// wholeAgainLocked is a creature done with a fight it gave up (past its leash,
// its enemy out of its reach, the ground in its way), home or with nobody in its
// reach (giveUpLocked): its hit points full at
// once, as the live game's creatures came back from an evade, not healed out of
// the fight over a minute (Heirloom 2821, 2026-11-24: "it then reset but didnt
// go back to full health"). A player's pet, a corpse, one barred from healing and
// the event's Turkey King (turkeyKeepsHurt) are left as they are. A fight that
// ends any other way (its enemy dead, or gone) and a keep restart's (keepnpc.go)
// still heal out of the fight (npcregen.go). Must be called with the lock held.
func (w *World) wholeAgainLocked(npc *NPC) {
	npc.chase.evaded = false
	if npc.Owner != 0 || npc.Dead || npc.HP <= 0 || npc.HP >= npc.MaxHP || npc.healBarred() || npc.turkeyKeepsHurt() {
		return
	}
	if w.icetombRecoveryLocked(npc, npc.MaxHP) {
		return
	}
	log.Printf("Chase: %s done with a fight it gave up: whole again (%d -> %d)", npc.Name, npc.HP, npc.MaxHP)
	npc.HP = npc.MaxHP
	npc.healing = false
}

// goHomeLocked starts an NPC that was fighting back to where the fight
// began (nothing to do for one that never moved). Must be called with the
// lock held.
func (w *World) goHomeLocked(npc *NPC) {
	if !npc.chase.on {
		return
	}
	if npc.chase.returnToSpawn {
		npc.chase.fromX, npc.chase.fromY, npc.chase.fromZ = npc.SpawnX, npc.SpawnY, npc.SpawnZ
		npc.chase.returnToSpawn = false
	}
	npc.chase.on = false
	npc.chase.route = chaseRoute{} // the fight's way round: home is found anew
	npc.chase.wetHome = false      // its dry way searched for anew (landwater.go)
	npc.chase.heldSince, npc.chase.homeHeldSince, npc.chase.shoreSince = time.Time{}, time.Time{}, time.Time{}
	if distXZ(npc.X, npc.Z, npc.chase.fromX, npc.chase.fromZ) < 0.5 {
		w.atHomeLocked(npc)
		return
	}
	npc.chase.returning = true
	if !w.returningHas(npc) {
		w.returning = append(w.returning, npc)
	}
}

// returningHas reports an NPC already on its way home.
func (w *World) returningHas(npc *NPC) bool {
	for _, r := range w.returning {
		if r == npc {
			return true
		}
	}
	return false
}

// atHomeLocked is an NPC back where its fight began: standing, at the height it
// stood at there, a creature that does not wander facing as it was spawned. A place
// can have two floors, and one that came home by the lower stayed on it (Lord
// Nagafen, off his island's edge in a chase, came back to stand under it in the lava:
// the user, 2026-11-07, "nagafen is standing on the lava not island after killing
// raid").
func (w *World) atHomeLocked(npc *NPC) {
	npc.diving = false
	npc.chase.returning = false
	npc.chase.edgeHeld = false // home: its edge's hold over (water.go)
	if npc.chase.evaded {
		w.wholeAgainLocked(npc) // a fight it gave up: whole again
	}
	if distXZ(npc.X, npc.Z, npc.chase.fromX, npc.chase.fromZ) < 0.5 {
		npc.Y = npc.chase.fromY
		w.outOfWaterLocked(npc) // water.go: back up out of it, it swims no more
	}
	npc.stopMoving() // standing, or treading water (npcmove.go)
	if !w.wanders(npc) && distXZ(npc.X, npc.Z, npc.SpawnX, npc.SpawnZ) < 0.5 {
		npc.Facing = npc.SpawnFacing
	}
}

// homeSystem runs the NPCs on their way home after a fight (chase.go's doc)
// at the chase's pace; one that fights again, dies or leaves the world is
// let go. Every tick; must be called with the lock held.
func (w *World) homeSystem(now time.Time) {
	if len(w.returning) == 0 {
		return
	}
	kept := w.returning[:0]
	for _, npc := range w.returning {
		if w.NPCs[npc.ServerID] != npc || npc.Dead || !npc.chase.returning || npc.CurrentEnemy != 0 {
			if npc.CurrentEnemy == 0 {
				npc.chase.returning = false
				npc.chase.edgeHeld = false
			}
			continue
		}
		dt := npc.chaseStepDT(now)
		if npc.rooted(now) {
			npc.stopMoving()
			kept = append(kept, npc)
			continue
		}
		speed := npc.runSpeed()
		speed *= npc.snareFactor(now)   // a snare's slow (workbook.go)
		w.diveHomeLocked(npc, speed*dt) // waterdepth.go
		// round what stands between, where the straight way home is not one it
		// can run (chaseroute.go: off a ledge it was led down, up the ramp)
		home := distXZ(npc.X, npc.Z, npc.chase.fromX, npc.chase.fromZ)
		w.routeDry = !npc.chase.wetHome && w.homeDryLocked(npc) // on the land where it can (landwater.go)
		fails := npc.chase.route.fails
		way := w.routeWayLocked(npc, &npc.chase.route, npc.chase.fromX, npc.chase.fromY, npc.chase.fromZ, home, speed*dt,
			home <= routeLook && absf(npc.chase.fromY-npc.Y) > routeLevel, now)
		if w.routeDry && npc.chase.route.fails > fails {
			npc.chase.wetHome = true // no dry way found: not searched for again this way home
		}
		w.routeDry = false
		if way == routeFollow || way == routeWait {
			if way == routeWait {
				npc.stopMoving()
			} else if !w.followRouteLocked(npc, &npc.chase.route, speed, dt) {
				npc.chase.homeHeldSince = time.Time{}
			} else if w.homeHeldLocked(npc, now) {
				continue
			}
			kept = append(kept, npc)
			continue
		}
		// the ground is asked from its own height, the floor it walks on: from the
		// height it left at (the higher, as it was), a floor it left over this one
		// took it up through the floors between at a step (Collonridge
		// Cemetery's tower, 2026-11-13: from its floor at 56.4 to 74.8 in one
		// tick). Its way up is the route's above; one with none comes home under
		// the place it left and stands there at the height it left
		// (atHomeLocked)
		w.liftOutLocked(npc) // groundnpc.go
		bx, bz := npc.X, npc.Z
		if w.stepNPCToward(npc, npc.chase.fromX, npc.chase.fromZ, speed, dt) {
			w.atHomeLocked(npc)
			continue
		}
		if npc.X == bx && npc.Z == bz && dt > 0 {
			if w.homeHeldLocked(npc, now) {
				continue
			}
		} else {
			npc.chase.homeHeldSince = time.Time{}
		}
		kept = append(kept, npc)
	}
	w.returning = kept
}

// homeHeldLocked is a creature on its way home whose step was refused, the ground
// in the way (groundnpc.go): held so long, it is set where its fight began, as a
// creature that evades home (petition 1500), and true. Must be called with the
// lock held.
func (w *World) homeHeldLocked(npc *NPC, now time.Time) bool {
	if npc.chase.homeHeldSince.IsZero() {
		npc.chase.homeHeldSince = now
		return false
	}
	if now.Sub(npc.chase.homeHeldSince) < chaseHeld {
		return false
	}
	log.Printf("Chase: %s held by the ground on its way home at (%.1f, %.1f, %.1f): set home", npc.Name, npc.X, npc.Y, npc.Z)
	oldX, oldZ := npc.X, npc.Z
	npc.X, npc.Y, npc.Z = npc.chase.fromX, npc.chase.fromY, npc.chase.fromZ
	npc.swimming = false
	if w.SpatialIndex != nil {
		w.SpatialIndex.Update(npc.ServerID, oldX, oldZ, npc.X, npc.Z)
	}
	w.atHomeLocked(npc)
	return true
}

// floorKnownLocked reports a floor of the ground under a body at (x, y, z),
// within floorKnownBelow under it: where it stands is a floor the server
// knows, so a creature on another floor is truly on another floor. False
// without a ground. Must be called with the lock held.
func (w *World) floorKnownLocked(world uint8, x, y, z float32) bool {
	if w.ground == nil {
		return false
	}
	f, ok := w.floorLocked(world, x, y, z)
	return ok && y-f <= floorKnownBelow && f-y <= floorKnownBelow
}

// floorKnownBelow is how far over a known floor a standing body may be
// reported (a player's reports ride a little over the ground; a jump).
const floorKnownBelow float32 = 3
