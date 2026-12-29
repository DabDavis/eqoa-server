package entity

// movecheck.go — the server's own view of a player's moves (2026-11-01, the
// user: "we are hardening the production server. the client is authoritative
// on several things like Y axis, gravity, etc.", "its really in the state
// channel manipulation").
//
// A client says where it is in its own state channel, 0x40, and until now
// the server took every word: a client that writes its own channel (a
// modified client, a PS2's memory written by a cheat, a script speaking the
// protocol) could stand in the air, walk under the ground and through walls,
// run at any speed and never drown, since the 0x40's walker flags are the
// client's own claim of standing and of being under water. The place itself
// is the one thing a client must send; everything else the server can work
// out from it, as CLIENT's own walk does (decomp viwalkcontrol.cpp), against
// the same collision baked off the disc (internal/ground: the terrain,
// everything placed on it, and the water's BSP):
//
//   - a body stands on a floor: a surface whose front looks up within half a
//     unit under its feet (CalcFit's sweep takes one from 1.2 over the feet
//     to 0.6 under them, and Move sets the feet on it), or swims in a liquid
//     (the env leaf at its middle, 1.2 over the feet, as Move asks);
//   - anything else is in the air, and falls: CLIENT adds Gravity (-19.6)
//     to a body with no floor and no liquid, damped by m_parm44 (0.8) a
//     second, and nothing pushes it up (Walk and Run need a floor or a
//     liquid; VIWalkControl has no jump). A body in the air that does not
//     come down is held up by nothing. The one rise in the air taken is a
//     jump's, from a player whose client jumps on a server with world.jump
//     (jump.go): from a floor, to JumpTop over it, once;
//   - on a floor it climbs no steeper than the walk lets it: the sweep's
//     ball (0.6 round at 1.2 over the feet) stops at anything steeper, and
//     a step up is at most what the ball clears;
//   - it moves no faster than the speed the server gave it (0x00F8: the run
//     speed, its buffs and masteries), and in a liquid no faster than that
//     along its pitch plus SwimUp's 3;
//   - its middle never passes through the front of a face of the collision
//     (VIScene::Collide stops the ball at one): a wall, a house, the
//     terrain's own floor (down through the ground), a cave's roof.
//
// Measured on the production server's own players before any of it judged anyone
// (cmd/movereplay over the live log of 2026-10-31, 58,422 reports of 16
// sessions, PS2s, native and browser clients): every report its walker said
// stood on a floor was within 0.1 of a floor of the ground but six, all
// single reports on a step down (1.6 at most), which the fall rule takes;
// no climb between two reports was steeper than 1:1 plus 0.13; no way
// between two reports crossed a face; the fastest was the Spirit of the
// Wolf's 11.48 (the reports' own cadence, 101.7 ms, puts a few a step at
// 12-13); every fall went down at the game's gravity; and the walker's
// water flags agreed with the server's water at all but one report, at a
// surface's edge.
//
// What it does with a report it does not believe is the mode's
// (world.movecheck, #movecheck): "off" takes every report, as before;
// "log" (the default) takes every report and logs what it would not have
// taken ("MOVECHECK" lines); "enforce" leaves the player where it last was
// right (the report's place is not taken, so nothing the server decides by
// a player's place, its fights, its reach, who sees it, uses it), and when
// the client keeps it up, or crosses a wall at all, moves the client back
// there with a teleport (0x00B2, which CLIENT's Respawn answers with 0x0049).
// "speed" holds the speed rule as "enforce" does and logs every other rule
// as "log" does: a client whose clock runs fast (a speed hack such as
// OpenSpeedy, which speeds the program's own clock, so its walk runs and
// its reports come that many times as often) never outruns its speed, while
// the rules of the ground and the air, which still meet honest players now
// and then, move no one. Whatever the mode (but off), a client that sends
// its reports faster than its clock allows is logged ("MOVECHECK clock").
// A server move (a login, a teleport, a coach, a gate, a respawn, a GM's
// goto) is the server's own: the reports from before the client heard of it
// are dropped until one comes from where the server put it.

import (
	"fmt"
	"log"
	"math"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/protocol"
)

// MoveCheckMode is what the server does with a report it does not believe.
type MoveCheckMode int32

const (
	MoveCheckOff     MoveCheckMode = iota // every report taken, unjudged (as before)
	MoveCheckLog                          // every report taken; what would not be is logged
	MoveCheckEnforce                      // a report not believed is not taken; the client is moved back
	MoveCheckSpeed                        // the speed rule as enforce holds it; the other rules logged, as log
)

func (m MoveCheckMode) String() string {
	switch m {
	case MoveCheckOff:
		return "off"
	case MoveCheckEnforce:
		return "enforce"
	case MoveCheckSpeed:
		return "speed"
	}
	return "log"
}

// ParseMoveCheckMode reads world.movecheck's word ("" is log).
func ParseMoveCheckMode(s string) (MoveCheckMode, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "off":
		return MoveCheckOff, nil
	case "", "log":
		return MoveCheckLog, nil
	case "enforce", "on":
		return MoveCheckEnforce, nil
	case "speed":
		return MoveCheckSpeed, nil
	}
	return MoveCheckLog, fmt.Errorf("movecheck %q: off, log, speed or enforce", s)
}

var moveCheckMode atomic.Int32

func init() { moveCheckMode.Store(int32(MoveCheckLog)) }

// SetMoveCheck sets the mode, at once for every player.
func SetMoveCheck(m MoveCheckMode) { moveCheckMode.Store(int32(m)) }

// MoveCheck is the mode now.
func MoveCheck() MoveCheckMode { return MoveCheckMode(moveCheckMode.Load()) }

// MoveGround is what the judge asks of the ground (internal/ground's
// Support, Blocked and Knows). A Ground that is not one (or no ground) leaves
// only the speed rule.
type MoveGround interface {
	Support(world uint8, x, y, z, up, down float32) (float32, bool)
	Blocked(world uint8, x0, y0, z0, x1, y1, z1 float32) (string, bool)
	Knows(world uint8) bool
}

// embedGround is a MoveGround that knows what is placed on the terrain
// (internal/ground's Embedded and Free): a body in it, and the nearest place
// it stands free. A ground that is not one leaves a body in something
// placed where it is, as before.
type embedGround interface {
	Embedded(world uint8, x, y, z, mid, r float32) bool
	Free(world uint8, x, y, z, mid, r, least float32) (fx, fy, fz float32, top, ok bool)
}

// envKnows is an Env that says which worlds it has (ground.Env's Knows):
// where the water is unknown, a body off every floor may be swimming, and
// the rules of the air are not applied.
type envKnows interface {
	Knows(world uint8) bool
}

// The rules' numbers. The game's are CLIENT's (viwalkcontrol.cpp); the
// margins are over the measured players' (the file's comment).
const (
	mcStandTol    float32 = 0.5  // a floor this far under the feet holds them
	mcFloorAbove  float32 = 0.25 // ...or this far over them (the report's rounding)
	mcFloorDepth  float32 = 2    // how far down a floor is looked for (it stands within mcStandTol)
	mcMiddle      float32 = 1.2  // the body's middle over its feet (m_parm38)
	mcRiseSlope   float32 = 1.0  // a climb on a floor: up at most this much a unit across...
	mcRiseStep    float32 = 1.3  // ...and a step more (the walk lifts a body 1.2; measured: 0.13)
	mcAirRise     float32 = 0.3  // up in the air, at most (nothing pushes a body up)
	mcSwimUp      float32 = 3.0  // SwimUp's speed (m_swimSpeed), over the speed's own
	mcSlack       float32 = 1.15 // the speed allowed over the speed given
	mcBurst       float32 = 3    // units in hand over the speed's seconds
	mcSpeedHeld           = 3 * time.Second
	mcFallGrace           = 0.75   // seconds in the air before the fall is asked for
	mcCadence             = 0.1017 // a falling client reports this far apart at least (m_p07568: 100 VITimer ticks)
	mcLag                 = 2.0    // seconds of reports a stalled link may bring in a bunch
	mcFallTol     float32 = 1.0    // and this much short of it allowed
	mcFallShare           = 0.7    // the share of the game's own fall asked for
	mcArriveAcr   float32 = 4      // a report this near a server move's place is the client there
	mcArriveUp    float32 = 5      // (CLIENT's Respawn puts it there, on a floor 3 up or down,
	mcArriveDown  float32 = 30     // and it may have stepped off since, or begun to fall)
	mcDiverge     float32 = 20     // the client this far ahead of a speed it may not have: moved back
	mcResend              = 10 * time.Second
	mcPlacedHold          = 5 * time.Second // a placement's stale reports dropped this long in any mode
	mcBadReports          = 3               // reports not believed in a row before the client is moved back
	mcBadFor              = time.Second     // or for this long
	mcSilentAir           = 3 * time.Second // in the air with no report for this long: put down
	mcFixesWindow         = 5 * time.Minute
	mcFixesNoted          = 5               // moves back in the window that are logged as a pattern
	mcSnapSilence         = 3 * time.Second // no report for this long: the next are held to where it was
	mcSnapWindow          = 2 * time.Second // for this long after the first report back
	mcLogEvery            = 2 * time.Second

	// The client's clock: a client sends its 0x40 once each m_p07578 of its
	// own clock (100 VITimer ticks, 101.7 ms; no server sends 0x07B2 to
	// change it), on the first frame after, so at most mcReportsMax a second
	// whatever its frame rate. One that sends more, over mcRateWindow of
	// the server's clock, has a clock that runs fast (OpenSpeedy, Cheat
	// Engine's speed hack, an emulator's turbo), and its walk runs as fast
	// with it. Over mcRateOver times as many is logged (a stalled link's
	// bunch, at most a few seconds' worth in a window, stays under it).
	mcReportsMax = 1 / 0.1017
	mcRateWindow = 20 * time.Second
	mcRateOver   = 1.5

	// A body in something placed (the owner, 2026-11-18: a player in the
	// rock by Noroxus; ground/embed.go): the walk keeps a 0.6 ball round the
	// middle off every face, and no report of the 58,422 real ones of
	// 2026-10-31 had a ball of mcBall in one (116 at 0.6: the walk's ball
	// touching, 1 at 0.5). One in something that long is put out, on top of
	// it or beside it, with mcClear clear; at once when it is where a
	// server move put it.
	mcBall     float32 = 0.45
	mcClear    float32 = 0.75
	mcStuckFor         = time.Second

	// A body standing in something is put out only when a ball of mcDeep is in
	// it, half the walk's own: one leaning on a counter or a stair's side was
	// moved half a step from where it stood each second (2,593 times in the week
	// to 2026-12-29, 1,149 players, most of them before a merchant). And never
	// round and round: each putting out within mcPutOutSpell of the last looks
	// mcPutOutStep farther off, and past mcPutOutMost the body stays where its
	// client has it for that long. A client sent to a place lands on whatever is
	// over it (a creature's head, a ledge), so the place it reports can be in
	// something where the place it was sent was not (one was put out 1,734 times
	// in 88 seconds).
	mcDeep        float32 = 0.3
	mcPutOutStep  float32 = 2
	mcPutOutMost          = 3
	mcPutOutSpell         = time.Minute
)

// gravity and the air's damping (VIWalkControl::Gravity, m_parm44)
const (
	mcGravity = 19.6
	mcAirK    = 0.2231435513142097 // -ln(0.8)
)

// fallMin is how far a body falls in t seconds from rest, at mcFallShare of
// the game's: the damped fall, -g/k (t - (1 - e^-kt)/k).
func fallMin(t float64) float32 {
	if t <= 0 {
		return 0
	}
	return float32(mcFallShare * mcGravity / mcAirK * (t - (1-math.Exp(-mcAirK*t))/mcAirK))
}

// moveState is a player's moves as the server judged them.
type moveState struct {
	init    bool
	world   uint8
	x, y, z float32   // the place last taken: the player's place after the last report
	at      time.Time // when it was taken
	judged  bool      // the last place was judged with the ground and the water known
	air     bool      // and was in the air
	wet     bool      // and in a liquid
	airAt   time.Time // when it last stood or swam: the fall's start
	airY    float32   // and at what height
	airN    int       // reports taken in the air since
	jump    jumpState // the jump it is in (jump.go), none

	credit  float32 // the speed rule's distance in hand
	fastest float32 // the fastest speed given lately
	fastAt  time.Time

	pending           bool // a server move the client has not reported from yet
	pendWorld         uint8
	pendX, pendY      float32
	pendZ             float32
	pendAt, pendFixAt time.Time
	pendFix           bool // the move is ours: a move back
	// placeHold: the server placed the player (a respawn, a rez's return,
	// place's moves): reports from before the client heard of it are
	// dropped in every mode, log mode too, for mcPlacedHold from the first
	// of them (holdFrom). Live petition 5816: in log mode the client's last
	// report from beside Fright, sent before it heard of its respawn, put
	// Supxr back there for a second, and Fright's death touch found it
	// there each time it respawned at its bind point.
	placeHold bool
	holdFrom  time.Time

	bad   int // reports not believed in a row
	badAt time.Time
	fixes []time.Time

	loggedAt time.Time
	held     int // log lines held back since
	why      string

	breathLogged uint64 // the tick the breath's disagreement was last logged

	inAt  time.Time // since when the places taken have been in something placed; zero, not
	putN  int       // times put out of something within mcPutOutSpell of each other
	putAt time.Time // the last of them
	hang  hangState // hung in the air (hang.go)

	// a silence's end (entry 1623, snapback): when the last report came,
	// when the first after a silence of mcSnapSilence came and the place the
	// player had then, held to it for mcSnapWindow; and a move back of the
	// snapback's that drops the rest of the burst, whatever the mode
	heard               time.Time
	snapAt              time.Time
	snapSilent          time.Duration
	snapX, snapY, snapZ float32
	snapping            bool

	// the client's clock (mcReportsMax): reports counted since rateFrom (a
	// time ahead of now while a silence's bunch comes in, not counted), and
	// the last window whose count said its clock ran fast, and how fast
	rateFrom  time.Time
	rateN     int
	clockFast float64
	clockAt   time.Time
}

// serverMovedLocked: the player stands where the server put it, and the
// client is to report from there.
func (st *moveState) serverMoved(p *Player, now time.Time, ours bool) {
	st.init = true
	st.world, st.x, st.y, st.z, st.at = p.World, p.X, p.Y, p.Z, now
	st.judged, st.air, st.wet = false, false, false
	st.airAt, st.airY = now, p.Y
	st.jump = jumpState{}
	st.credit = 0
	st.pending, st.pendWorld, st.pendX, st.pendY, st.pendZ = true, p.World, p.X, p.Y, p.Z
	st.pendAt, st.pendFixAt, st.pendFix = now, now, ours
	st.bad = 0
	st.inAt = time.Time{}
	st.snapAt, st.snapping = time.Time{}, false
}

// arrived reports a report from where a server move put the player.
func (st *moveState) arrived(world uint8, x, y, z float32) bool {
	if world != st.pendWorld {
		return false
	}
	dx, dz := x-st.pendX, z-st.pendZ
	return dx*dx+dz*dz <= mcArriveAcr*mcArriveAcr && y <= st.pendY+mcArriveUp && y >= st.pendY-mcArriveDown
}

// speed is the fastest speed the server gave the player in the last few
// seconds (0x00F8: the run speed with its buffs, masteries and holds): a
// speed taken away reaches the client a moment later.
func (st *moveState) speed(p *Player, now time.Time) float32 {
	s := max(p.SpeedNow(), 0)
	if s >= st.fastest || now.Sub(st.fastAt) > mcSpeedHeld {
		st.fastest, st.fastAt = s, now
	}
	return max(s, st.fastest)
}

// judgement is what the judge made of a report.
type judgement struct {
	why               string // "" believed
	severe            bool   // a fault no client on its own makes even once
	slow              bool   // too fast, and nothing else: the place it may have reached is taken
	fast              bool   // too fast, whatever else (speed mode slows it all the same)
	sx, sy, sz        float32
	ahead             float32 // how far the report is past it
	held, wet, judged bool    // the place stands, swims, and the server knows
	in                bool    // and is in something placed (inPlacedLocked)
	credit, cost      float32
	jump              jumpState // the jump it is a report of (jump.go), none
}

// judgeMoveLocked judges one report: whether its place is taken, or (too
// fast) the place it may have reached on its way there (at). It is
// ApplyClientUpdate's, under the lock; tookMove follows the update. Must be
// called with the lock held.
func (w *World) judgeMoveLocked(p *Player, u *ClientUpdate, now time.Time) (take bool, at *[3]float32) {
	mode := MoveCheck()
	st := &p.mv
	if mode == MoveCheckOff || p.flyingNow(now) {
		// off, or a GM in the air by its own #fly (fly.go): nothing to judge
		st.init = false
		return true, nil
	}
	if !st.init || st.world != p.World || st.x != p.X || st.y != p.Y || st.z != p.Z {
		// something but this put the player where it is: a login, a
		// teleport, a respawn
		st.serverMoved(p, now, false)
	}
	// how long the client was silent before this report (snapback)
	var silent time.Duration
	if !st.heard.IsZero() {
		silent = now.Sub(st.heard)
	}
	st.heard = now
	w.clockRateLocked(p, st, now, silent)
	world := p.World
	if u.HasWorld && u.World != world {
		// a report from another world: from before a world change the
		// client has not made yet, or a client that never made it
		// (listener's reportWorldMismatch says so)
		return mode != MoveCheckEnforce, nil
	}
	if st.pending {
		if w.arrivedLocked(st, world, u) {
			st.placeHold, st.holdFrom = false, time.Time{}
			held, wet, judged := w.heldLocked(world, u.X, u.Y, u.Z)
			st.pending, st.bad, st.snapping = false, 0, false
			st.x, st.y, st.z, st.at = u.X, u.Y, u.Z, now
			st.judged, st.air, st.wet = judged, judged && !held && !wet, wet
			st.airAt, st.airY, st.airN = now, u.Y, 0
			st.jump = jumpState{}
			st.credit = 0 // a move back of ours: nothing in hand
			if !st.pendFix {
				st.credit = st.speed(p, now)*mcSlack + mcBurst // the server's own move: a second's worth
			}
			st.inAt = time.Time{}
			if judged && w.inPlacedLocked(world, u.X, u.Y, u.Z) {
				// put in something placed (a login where it logged out
				// in it, a teleport, a summons onto it): out at once. Not
				// from a move back of ours, which chose a place clear of
				// everything: its client is falling onto it still, or stands
				// on something over it, and has a second as any other (but
				// where no place in something is taken)
				if (!st.pendFix || mode == MoveCheckEnforce) && w.putOutLocked(p, now, u.X, u.Y, u.Z, "where it was put") {
					return false, nil
				}
				st.inAt = now
			}
			return true, nil
		}
		// a snapback's: the rest of the burst dropped, whatever the mode
		if st.snapping {
			if now.Sub(st.pendFixAt) >= mcResend {
				st.pendFixAt = now
				w.sendMoveBackLocked(p, st.pendWorld, st.pendX, st.pendY, st.pendZ)
			}
			return false, nil
		}
		// a placement's (place): its stale reports dropped for mcPlacedHold
		// whatever the mode; after that, as any server move's
		if st.placeHold {
			if st.holdFrom.IsZero() {
				st.holdFrom = now
			}
			if now.Sub(st.holdFrom) < mcPlacedHold {
				return false, nil
			}
			st.placeHold, st.holdFrom = false, time.Time{}
		}
		// from before the client heard of the move: not a place it is (a
		// put out of something placed is sent again in log mode too)
		if (mode == MoveCheckEnforce || st.pendFix) && now.Sub(st.pendFixAt) >= mcResend {
			st.pendFixAt = now
			w.sendMoveBackLocked(p, st.pendWorld, st.pendX, st.pendY, st.pendZ)
			w.moveLogLocked(p, now, fmt.Sprintf("no report from where it was put (%.1f, %.1f, %.1f) in %.0f s",
				st.pendX, st.pendY, st.pendZ, now.Sub(st.pendAt).Seconds()), u, "sent there again", true)
		}
		return mode != MoveCheckEnforce, nil
	}

	if silent >= mcSnapSilence {
		st.snapAt, st.snapSilent = now, silent
		st.snapX, st.snapY, st.snapZ = st.x, st.y, st.z
	}
	if !st.snapAt.IsZero() && now.Sub(st.snapAt) <= mcSnapWindow && w.snapBackLocked(p, st, u, now) {
		return false, nil
	}

	j := w.judgeLocked(p, st, u, now)
	if j.why == "" {
		st.take(u.Y, now, j)
		st.bad = 0
		return w.stuckLocked(p, st, u, now, j), nil
	}
	st.why = j.why
	if mode == MoveCheckLog || (mode == MoveCheckSpeed && !j.fast) {
		w.moveLogLocked(p, now, j.why, u, "taken ("+mode.String()+" mode)", false)
		st.take(u.Y, now, j)
		st.bad = 0
		return w.stuckLocked(p, st, u, now, j), nil
	}
	if mode == MoveCheckSpeed && !j.slow {
		// too fast and something else besides (a jump, the air, a wall):
		// the speed is held all the same, the rest only logged
		if !strings.HasPrefix(j.why, "jumped") {
			j.why = fmt.Sprintf("too fast (%.1f, %.1f allowed) and %s", j.cost, j.credit, j.why)
		}
		w.slowPlaceLocked(p, st, u, &j)
		st.why = j.why
	}
	if j.slow {
		// too fast and nothing else: the place it may have reached on its
		// way, so the server's player never outruns its speed; the client,
		// that far ahead and more, is moved back to it
		st.take(j.sy, now, j)
		st.bad = 0
		if j.ahead <= mcDiverge {
			w.moveLogLocked(p, now, j.why, u, "slowed", false)
			return true, &[3]float32{j.sx, j.sy, j.sz}
		}
		w.moveLogLocked(p, now, j.why, u, "slowed, moved back", true)
		st.x, st.y, st.z = j.sx, j.sy, j.sz
		oldX, oldZ := p.X, p.Z
		p.X, p.Y, p.Z = j.sx, j.sy, j.sz
		w.SpatialIndex.Update(p.ServerID, oldX, oldZ, p.X, p.Z)
		w.moveBackLocked(p, now) // the place set here, the client sent to it
		return false, nil
	}
	// enforce: the place is not taken
	st.bad++
	if st.bad == 1 {
		st.badAt = now
	}
	fix := j.severe || st.bad >= mcBadReports || now.Sub(st.badAt) >= mcBadFor
	if fix {
		w.moveLogLocked(p, now, j.why, u, "moved back", true)
		w.moveBackLocked(p, now)
	} else {
		w.moveLogLocked(p, now, j.why, u, "not taken", false)
	}
	return false, nil
}

// snapBackLocked holds a client back from a silence (entry 1623: a stalled
// link that recovers brings its buffered reports in a burst, a UDP lag switch
// one jump): for mcSnapWindow after the first report back, every report must
// be within the move rate's reach of where the player was when it fell
// silent, a second's worth more than the time since that first report (the
// speed with mcSlack, and mcBurst). One past it, whatever world.movecheck's
// mode: the server's place kept (the player stayed there while silent, and
// creatures saw and hit it there), the client moved back there with the
// teleport, and the rest of the burst dropped. True when it was one. Must be
// called with the lock held.
func (w *World) snapBackLocked(p *Player, st *moveState, u *ClientUpdate, now time.Time) bool {
	dx, dz := u.X-st.snapX, u.Z-st.snapZ
	far := float32(math.Sqrt(float64(dx*dx + dz*dz)))
	since := float32(now.Sub(st.snapAt).Seconds())
	// the silence counts (the owner, 2026-11-22: honest players' lost packets
	// rubberbanded them back by Tethelin): what it ran while unheard at its
	// speed is taken, only a move past what that speed allows is held back
	silent := float32(st.snapSilent.Seconds())
	reach := st.speed(p, now)*mcSlack*(silent+since+1) + mcBurst
	if far <= reach {
		return false
	}
	log.Printf("MOVECHECK snapback: %s silent %.0fs, report %.1f from last place (%.1f, %.1f, %.1f), reach %.1f",
		p.Name, st.snapSilent.Seconds(), far, st.snapX, st.snapY, st.snapZ, reach)
	st.why = "snapback after a silence"
	st.x, st.y, st.z = st.snapX, st.snapY, st.snapZ
	st.air = false
	if p.World == st.world {
		oldX, oldZ := p.X, p.Z
		p.X, p.Y, p.Z = st.x, st.y, st.z
		w.SpatialIndex.Update(p.ServerID, oldX, oldZ, p.X, p.Z)
	}
	w.moveBackLocked(p, now)
	st.snapping = true
	st.snapAt = time.Time{}
	return true
}

// arrivedLocked reports a report from where a server move put the player:
// near it, and not on the far side of a wall from it. Must be called with
// the lock held.
func (w *World) arrivedLocked(st *moveState, world uint8, u *ClientUpdate) bool {
	if !st.arrived(world, u.X, u.Y, u.Z) {
		return false
	}
	if mg, ok := w.ground.(MoveGround); ok && mg.Knows(world) {
		if _, hit := mg.Blocked(world, st.pendX, st.pendY+mcMiddle, st.pendZ, u.X, u.Y+mcMiddle, u.Z); hit {
			return false
		}
	}
	return true
}

// judgeLocked is what is wrong with a report's place against the last one
// taken (the judgement's why, "" nothing). It changes nothing but the speed
// remembered. Must be called with the lock held.
func (w *World) judgeLocked(p *Player, st *moveState, u *ClientUpdate, now time.Time) (j judgement) {
	world := p.World
	dt := now.Sub(st.at).Seconds()
	if dt < 0 {
		dt = 0
	}
	dx, dz, dy := u.X-st.x, u.Z-st.z, u.Y-st.y
	dh := float32(math.Hypot(float64(dx), float64(dz)))
	j.held, j.wet, j.judged = w.heldLocked(world, u.X, u.Y, u.Z)
	j.in = j.judged && w.inPlacedLocked(world, u.X, u.Y, u.Z)

	// the speed: a distance in hand that the speed fills, a few seconds'
	// worth (the reports' timing as they reach the server)
	v := st.speed(p, now) * mcSlack
	gap := float32(min(5, max(2, dt)))
	if !st.snapAt.IsZero() && now.Sub(st.snapAt) <= mcSnapWindow {
		// a silence's reports (snapback's window, entry 1623): what it ran
		// while unheard counts here as the snapback's reach counts it (the
		// owner, 2026-11-22), so the speed allows the bunch the snapback took
		gap = max(gap, float32(st.snapSilent.Seconds()+now.Sub(st.snapAt).Seconds()+1))
	}
	j.credit = min(v*gap+mcBurst, st.credit+v*float32(dt))
	j.cost = dh
	if j.wet || st.wet {
		up := max(0, dy-mcSwimUp*float32(dt))
		j.cost = float32(math.Hypot(float64(dh), float64(up)))
	}
	if j.cost > 3*j.credit+5+mcDiverge {
		// a jump no client makes on its way anywhere: not a place
		j.why = fmt.Sprintf("jumped %.1f in %.2f s, %.1f allowed at speed %.2f", j.cost, dt, j.credit, v/mcSlack)
		j.severe, j.fast = true, true
		return j
	}
	fast := j.cost > j.credit+0.05
	j.fast = fast
	if fast {
		j.why = fmt.Sprintf("too fast: %.1f in %.2f s, %.1f allowed at speed %.2f", j.cost, dt, j.credit, v/mcSlack)
	}
	if j.judged {
		dry := !j.wet && !st.wet
		if dry && !j.held {
			// a jump's, from a client that jumps (jump.go)
			var why string
			if j.jump, why = w.judgeJumpLocked(p, st, u, dy); why != "" {
				j.why = why
				return j
			}
		}
		rising := j.jump.on && !j.jump.down // a jump on its way up
		switch {
		case dy > mcAirRise && dry && !j.held && !rising:
			j.why = fmt.Sprintf("rose %.2f in the air", dy)
			return j
		case dy > dh*mcRiseSlope+mcRiseStep+j.jump.higher(rising) && dry:
			j.why = fmt.Sprintf("climbed %.2f over %.2f across", dy, dh)
			return j
		}
		if !j.held && !j.wet {
			start, from, n := st.airAt, st.airY, st.airN+1
			if !st.air || !st.judged {
				// it stood at the last report (or the ground was not
				// known): it left its floor since, and no more than a
				// moment ago
				start, from, n = st.at, st.y, 1
				if t := now.Add(-300 * time.Millisecond); start.Before(t) {
					start = t
				}
			}
			if j.jump.on {
				// a jump falls from the floor it left (a froglok's from as
				// much higher as its jump is: jump.go)
				from = max(from, j.jump.floor+j.jump.higher(true))
			}
			// how long it has been in the air: a falling client reports
			// at its cadence (its state changes every frame), so its
			// reports count the fall's time even when a stalled link
			// brings them in a bunch; their arrival counts it too, less
			// what a stall may hold back (a client that reports seldom
			// while it hangs in the air)
			recv := now.Sub(start).Seconds()
			t := min(recv, max(float64(n)*mcCadence, recv-mcLag))
			need := fallMin(t - mcFallGrace)
			if u.Y > from-need+mcFallTol && !w.nearBlockerLocked(p, u.X, u.Y, u.Z) {
				j.why = fmt.Sprintf("held up in the air: %.1f s off its floor (%d reports), %.1f under where it left it (%.1f asked)",
					t, n, from-u.Y, need)
				return j
			}
		}
		if mg, ok := w.ground.(MoveGround); ok {
			if what, hit := mg.Blocked(world, st.x, st.y+mcMiddle, st.z, u.X, u.Y+mcMiddle, u.Z); hit {
				j.why, j.severe = "through "+what, true
				return j
			}
		}
		if what, hit := w.blockerBetweenLocked(p, world, st.x, st.y+mcMiddle, st.z, u.X, u.Y+mcMiddle, u.Z, now); hit {
			j.why, j.severe = "through "+what, true
			return j
		}
		if j.in && !fast {
			j.why = "in something placed"
			return j
		}
	}
	if fast {
		w.slowPlaceLocked(p, st, u, &j)
	}
	return j
}

// slowPlaceLocked makes a too fast judgement a slow one: the place the
// report may have reached on its way there at its speed, on the floor there
// if there is one near, and how far the report is past it. Must be called
// with the lock held.
func (w *World) slowPlaceLocked(p *Player, st *moveState, u *ClientUpdate, j *judgement) {
	dx, dy, dz := u.X-st.x, u.Y-st.y, u.Z-st.z
	f := float32(0)
	if j.cost > 0 {
		f = min(1, max(0, j.credit)/j.cost)
	}
	j.slow = true
	j.sx, j.sy, j.sz = st.x+dx*f, st.y+dy*f, st.z+dz*f
	j.ahead = j.cost - max(0, j.credit)
	if mg, ok := w.ground.(MoveGround); ok && j.judged {
		if y, ok := mg.Support(p.World, j.sx, j.sy, j.sz, 1.5, 3); ok {
			j.sy = y
		}
		j.held, j.wet, _ = w.heldLocked(p.World, j.sx, j.sy, j.sz)
	}
	j.cost = j.credit
}

// clockRateLocked counts a client's reports against the server's clock
// (mcReportsMax): over mcRateWindow, more than mcRateOver times as many as
// its clock allows is a clock that runs fast, logged ("MOVECHECK clock")
// and kept for #movecheck. A silence's bunch (a stalled link's reports,
// buffered) is not counted: the window starts again once it is in. Must be
// called with the lock held.
func (w *World) clockRateLocked(p *Player, st *moveState, now time.Time, silent time.Duration) {
	if silent >= mcSnapSilence || st.rateFrom.IsZero() {
		st.rateFrom, st.rateN = now, 0
		if silent >= mcSnapSilence {
			st.rateFrom = now.Add(mcSnapWindow)
		}
		return
	}
	if now.Before(st.rateFrom) {
		return
	}
	st.rateN++
	span := now.Sub(st.rateFrom)
	if span < mcRateWindow {
		return
	}
	rate := float64(st.rateN) / span.Seconds()
	if rate > mcReportsMax*mcRateOver {
		st.clockFast, st.clockAt = rate/mcReportsMax, now
		log.Printf("MOVECHECK clock: %s sent %d reports in %.1f s, %.1f a second, where a client sends at most %.1f (one each 101.7 ms of its own clock): its clock runs %.1f times as fast as it should (a speed hack such as OpenSpeedy)",
			p.Name, st.rateN, span.Seconds(), rate, mcReportsMax, st.clockFast)
	}
	st.rateFrom, st.rateN = now, 0
}

// take moves the judge's state to a place taken (at height y): the speed's
// distance spent, the fall's start. The place itself tookMove takes.
func (st *moveState) take(y float32, now time.Time, j judgement) {
	st.credit = max(0, j.credit-j.cost)
	if !j.judged {
		st.judged, st.air, st.wet = false, false, false
		st.jump = jumpState{}
		return
	}
	switch {
	case j.held || j.wet:
		st.airAt, st.airY, st.airN = now, y, 0
	case !st.air || !st.judged:
		st.airAt, st.airY, st.airN = st.at, st.y, 1
		if t := now.Add(-300 * time.Millisecond); st.airAt.Before(t) {
			st.airAt = t
		}
	default:
		st.airN++
	}
	// the jump it is in: none once it stands or swims (judgeLocked judges no
	// jump there), its fall from the floor it left (jump.go)
	st.jump = j.jump
	if st.jump.on {
		st.airY = max(st.airY, st.jump.floor)
	}
	st.judged, st.air, st.wet = true, !j.held && !j.wet, j.wet
}

// tookMove notes the place ApplyClientUpdate took (or kept): the next
// report is judged from it, and a place moved by anything else is a server
// move. Must be called with the lock held.
func (st *moveState) tookMove(p *Player, now time.Time, taken bool) {
	if !st.init {
		return
	}
	if taken {
		st.x, st.y, st.z, st.at = p.X, p.Y, p.Z, now
	}
	st.world = p.World
}

// inAir reports the player in the air at its last report: the judge's own
// word where it enforces and knows the ground, else the walker's flags. One
// that only touches something is in the air too: hung there (hang.go), its
// place was kept as where it last stood, and the next login hung again.
func (p *Player) inAir() bool {
	if MoveCheck() == MoveCheckEnforce && p.mv.init && p.mv.judged {
		return p.mv.air
	}
	return p.HasWalkFlags && !footing(p.WalkFlags)
}

// heldLocked is whether a body with its feet at (x, y, z) stands on a floor
// or swims, and whether the server knows (the ground and the water of the
// world). Must be called with the lock held.
func (w *World) heldLocked(world uint8, x, y, z float32) (held, wet, judged bool) {
	mg, ok := w.ground.(MoveGround)
	if !ok || w.env == nil || !mg.Knows(world) {
		return false, false, false
	}
	if ek, ok := w.env.(envKnows); ok && !ek.Knows(world) {
		return false, false, false
	}
	if f, ok := mg.Support(world, x, y, z, mcFloorAbove, mcFloorDepth); ok && y-f <= mcStandTol {
		held = true
	} else if w.onDeckLocked(world, x, y, z) {
		held = true // a vehicle's deck walked onto (npcwalkon, npctour.go)
	}
	// in a liquid: the leaf at its middle, a little over and under it (the
	// walk's surface test asks 0.1 either side)
	for _, dy := range [...]float32{mcMiddle - 0.2, mcMiddle, mcMiddle + 0.2} {
		if f, ok := w.env.Flags(world, x, y+dy, z); ok && f&0xF != 0 {
			wet = true
			break
		}
	}
	return held, wet, true
}

// underLiquidLocked is CLIENT's IsUnderLiquid worked out from the place, as
// Move sets the flags: in a liquid at its middle and at no liquid's surface
// (over the middle by 0.1 not in it, under it by 0.1 in it); known false
// where the water is not. Must be called with the lock held.
func (w *World) underLiquidLocked(p *Player) (under, known bool) {
	if w.env == nil {
		return false, false
	}
	if ek, ok := w.env.(envKnows); ok && !ek.Knows(p.World) {
		return false, false
	}
	at := func(dy float32) uint32 {
		f, _ := w.env.Flags(p.World, p.X, p.Y+dy, p.Z)
		return f & 0xF
	}
	mid, up, dn := at(mcMiddle), at(mcMiddle+0.1), at(mcMiddle-0.1)
	return mid != 0 && dn&^up == 0, true
}

// nearBlockerLocked is a place over an invisible blocker's box (the reference server's
// collision-only SimpleSprite, 5 a side, which a body may stand on and the
// ground does not hold). Must be called with the lock held.
func (w *World) nearBlockerLocked(p *Player, x, y, z float32) bool {
	on := false
	look := func(n *NPC) {
		if on || uint32(n.ModelID) != BlockerBody || !w.npcSharesLocked(n, p) {
			return
		}
		dx, dz := n.X-x, n.Z-z
		on = dx*dx+dz*dz < 6*6 && y > n.Y-1 && y < n.Y+8
	}
	w.eachRowWearingLocked(BlockerBody, look) // npcfind.go
	w.eachCopyLocked(look)
	return on
}

// blockerBetweenLocked is an invisible blocker's box (BlockerBody: CLIENT's
// collision-only box, 5 a side times the entity's size about its place, faces out,
// so a walk is stopped at it from outside and leaves it freely: claude-notes/
// invisible-blockers-20261029.md) that the move from (x0, y0, z0) to (x1, y1, z1)
// enters from outside: one standing in the player's view (alive, not held out of
// the world, not a quest wall the player passes), so a client that walks through a
// door's blocker (Tallon's fortress while its sentry lives) is put back. Its name.
// Must be called with the lock held.
func (w *World) blockerBetweenLocked(p *Player, world uint8, x0, y0, z0, x1, y1, z1 float32, now time.Time) (string, bool) {
	if w.SpatialIndex == nil {
		return "", false
	}
	mx, mz := (x0+x1)/2, (z0+z1)/2
	half := float32(math.Hypot(float64(x1-x0), float64(z1-z0))) / 2
	for _, id := range w.SpatialIndex.QueryRadius(mx, mz, half+blockerLook) {
		n := w.NPCs[id]
		if n == nil || n.World != world || uint32(n.ModelID) != BlockerBody || !w.npcSharesLocked(n, p) || n.Dead || n.hiddenAt(now) || w.wallPassedLocked(n, p) {
			continue
		}
		size := n.Size
		if size <= 0 {
			size = 1
		}
		if segmentEntersBox(n, size*blockerHalf, x0, y0, z0, x1, y1, z1) {
			return fmt.Sprintf("the blocker %s (%d)", n.Name, n.ServerID), true
		}
	}
	return "", false
}

// blockerHalf is a blocker's half side at size 1; blockerLook how far round a
// move's middle blockers are looked for (a size-8 box's corner, and more).
const (
	blockerHalf float32 = 2.5
	blockerLook float32 = 40
)

// segmentEntersBox is whether the segment from (x0, y0, z0) to (x1, y1, z1), its
// start outside, meets the cube of half side h about n's place turned by n's
// facing (radians, 0 facing +z).
func segmentEntersBox(n *NPC, h, x0, y0, z0, x1, y1, z1 float32) bool {
	c, sn := float32(math.Cos(float64(n.Facing))), float32(math.Sin(float64(n.Facing)))
	local := func(x, y, z float32) [3]float32 {
		dx, dz := x-n.X, z-n.Z
		return [3]float32{dx*c - dz*sn, y - n.Y, dx*sn + dz*c}
	}
	a, b := local(x0, y0, z0), local(x1, y1, z1)
	if absf(a[0]) <= h && absf(a[1]) <= h && absf(a[2]) <= h {
		return false // from inside: it leaves freely
	}
	t0, t1 := float32(0), float32(1)
	for i := 0; i < 3; i++ {
		d := b[i] - a[i]
		if absf(d) < 1e-6 {
			if absf(a[i]) > h {
				return false
			}
			continue
		}
		ta, tb := (-h-a[i])/d, (h-a[i])/d
		if ta > tb {
			ta, tb = tb, ta
		}
		t0, t1 = max(t0, ta), min(t1, tb)
		if t0 > t1 {
			return false
		}
	}
	return true
}

// moveBackLocked moves the client back to the last place taken, or, when
// that was in the air, onto the floor under it, where the fall would have
// put it. Must be called with the lock held.
func (w *World) moveBackLocked(p *Player, now time.Time) {
	st := &p.mv
	if st.judged && st.air {
		if mg, ok := w.ground.(MoveGround); ok {
			if f, ok := mg.Support(st.world, st.x, st.y, st.z, mcFloorAbove, 2000); ok {
				st.y = f
			} else if p.HasStood && p.StoodWorld == st.world {
				st.x, st.y, st.z = p.StoodX, p.StoodY, p.StoodZ
			}
		}
		if p.World == st.world {
			oldX, oldZ := p.X, p.Z
			p.X, p.Y, p.Z = st.x, st.y, st.z
			if oldX != st.x || oldZ != st.z {
				w.SpatialIndex.Update(p.ServerID, oldX, oldZ, st.x, st.z)
			}
		}
		st.air = false
	}
	if w.inPlacedLocked(st.world, st.x, st.y, st.z) {
		// back to a place in something placed (taken in log mode, or a
		// floor under the air that is a rock's inside): out of it instead
		if eg, ok := w.ground.(embedGround); ok {
			if fx, fy, fz, _, ok := eg.Free(st.world, st.x, st.y, st.z, mcMiddle, mcClear, 0); ok {
				st.x, st.y, st.z = fx, fy, fz
				if p.World == st.world {
					oldX, oldZ := p.X, p.Z
					p.X, p.Y, p.Z = fx, fy, fz
					w.SpatialIndex.Update(p.ServerID, oldX, oldZ, fx, fz)
				}
			}
		}
	}
	st.inAt = time.Time{}
	p.VelX, p.VelY, p.VelZ = 0, 0, 0
	st.bad = 0
	st.jump = jumpState{}
	st.pending, st.pendWorld, st.pendX, st.pendY, st.pendZ = true, st.world, st.x, st.y, st.z
	st.pendAt, st.pendFixAt, st.pendFix = now, now, true
	w.sendMoveBackLocked(p, st.world, st.x, st.y, st.z)
	cut := now.Add(-mcFixesWindow)
	k := 0
	for _, t := range st.fixes {
		if t.After(cut) {
			st.fixes[k] = t
			k++
		}
	}
	st.fixes = append(st.fixes[:k], now)
	if len(st.fixes) == mcFixesNoted {
		log.Printf("MOVECHECK: %s moved back %d times in %.0f minutes (the last: %s)",
			p.Name, len(st.fixes), mcFixesWindow.Minutes(), st.why)
	}
}

// sendMoveBackLocked is the teleport (0x00B2) to a place in the player's
// own world, as a GM's #goto sends it. Must be called with the lock held.
func (w *World) sendMoveBackLocked(p *Player, world uint8, x, y, z float32) {
	if w.SessionManager == nil {
		return
	}
	sess := w.findSessionByEntityIDLocked(p.ServerID)
	if sess == nil {
		return
	}
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeTeleport)
	wr := buffer.NewWriter(msg.Span())
	wr.WriteUint16(uint16(protocol.OpcodeTeleport))
	wr.WriteByte(world)
	wr.WriteFloat32(x)
	wr.WriteFloat32(y)
	wr.WriteFloat32(z)
	wr.WriteFloat32(p.Facing)
	wr.WriteUint32(0)
	wr.WriteUint32(0)
	wr.WriteUint32(0) // the token (0x0049 answers it), as #goto's
	msg.SetSize(wr.Position())
	sess.Queue().AddWithSequence(msg)
}

// moveLogLocked logs a report not believed and what became of it, a line
// every few seconds a player at most but for a move back. Must be called
// with the lock held.
func (w *World) moveLogLocked(p *Player, now time.Time, why string, u *ClientUpdate, what string, always bool) {
	st := &p.mv
	if !always && now.Sub(st.loggedAt) < mcLogEvery {
		st.held++
		return
	}
	more := ""
	if st.held > 0 {
		more = fmt.Sprintf(" (+%d more since)", st.held)
	}
	log.Printf("MOVECHECK %s: %s at (%.1f, %.1f, %.1f) world %d from (%.1f, %.1f, %.1f), flags %#x: %s%s",
		what, p.Name, u.X, u.Y, u.Z, p.World, st.x, st.y, st.z, u.WalkFlags, why, more)
	st.loggedAt, st.held = now, 0
}

// silentAirSystem puts down a player whose last report was in the air and
// that has sent none since: a falling client reports at every step (its
// state changes), so one that stops in the air is held up by nothing but
// its silence. Must be called with the lock held.
func (w *World) silentAirSystem(now time.Time) {
	if MoveCheck() != MoveCheckEnforce || w.TickCount%10 != 0 {
		return
	}
	for _, p := range w.Players {
		st := &p.mv
		if !st.init || !st.judged || !st.air || st.pending || p.HP <= 0 || now.Sub(st.at) < mcSilentAir {
			continue
		}
		if st.x != p.X || st.y != p.Y || st.z != p.Z || st.world != p.World {
			continue // moved by the server since: its judge starts again
		}
		log.Printf("MOVECHECK put down: %s silent %.1f s in the air at (%.1f, %.1f, %.1f)",
			p.Name, now.Sub(st.at).Seconds(), p.X, p.Y, p.Z)
		st.why = "silent in the air"
		w.moveBackLocked(p, now)
	}
}

// MoveCheckSummary is a line for each player the check moved back in the
// last few minutes: how many times, and the last fault; and one for each
// whose client's clock ran fast in them (clockRateLocked).
func (w *World) MoveCheckSummary(now time.Time) []string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	var out []string
	cut := now.Add(-mcFixesWindow)
	for _, p := range w.Players {
		n := 0
		for _, t := range p.mv.fixes {
			if t.After(cut) {
				n++
			}
		}
		if n > 0 {
			out = append(out, fmt.Sprintf("%s: moved back %d times (last: %s)", p.Name, n, p.mv.why))
		}
		if p.mv.clockAt.After(cut) {
			out = append(out, fmt.Sprintf("%s: its client's clock ran %.1f times as fast %.0f s ago (a speed hack)",
				p.Name, p.mv.clockFast, now.Sub(p.mv.clockAt).Seconds()))
		}
	}
	sort.Strings(out)
	return out
}

// inPlacedLocked reports a body with its feet at (x, y, z) in something
// placed on the terrain (ground's Embedded, the walk's ball less a margin):
// false where the ground does not know what is placed. Must be called with
// the lock held.
func (w *World) inPlacedLocked(world uint8, x, y, z float32) bool {
	eg, ok := w.ground.(embedGround)
	return ok && eg.Embedded(world, x, y, z, mcMiddle, mcBall)
}

// stuckLocked follows a report taken: one in something placed for
// mcStuckFor (log mode takes it, and a client may stay there) is put out of
// it. Whether the report's place stays taken. Must be called with the lock
// held.
func (w *World) stuckLocked(p *Player, st *moveState, u *ClientUpdate, now time.Time, j judgement) bool {
	if !j.in {
		st.inAt = time.Time{}
		return true
	}
	if st.inAt.IsZero() {
		st.inAt = now
	}
	if now.Sub(st.inAt) < mcStuckFor || !w.deepInLocked(p.World, u.X, u.Y, u.Z) {
		return true
	}
	return !w.putOutLocked(p, now, u.X, u.Y, u.Z, fmt.Sprintf("%.1f s", now.Sub(st.inAt).Seconds()))
}

// deepInLocked is inPlacedLocked with a ball of mcDeep: in something, not
// against it. Must be called with the lock held.
func (w *World) deepInLocked(world uint8, x, y, z float32) bool {
	eg, ok := w.ground.(embedGround)
	return ok && eg.Embedded(world, x, y, z, mcMiddle, mcDeep)
}

// putOutLocked puts a player in something placed at (x, y, z) out of it, on
// top of it or beside it (ground's Free), or where it last stood when
// neither is near, and sends its client there; false where it cannot
// (no such ground, nowhere free, or put out mcPutOutMost times already in
// mcPutOutSpell). Must be called with the lock held.
func (w *World) putOutLocked(p *Player, now time.Time, x, y, z float32, how string) bool {
	eg, ok := w.ground.(embedGround)
	if !ok {
		return false
	}
	world, st := p.World, &p.mv
	if now.Sub(st.putAt) > mcPutOutSpell {
		st.putN = 0
	}
	if st.putN >= mcPutOutMost {
		if st.putN == mcPutOutMost {
			st.putN++ // said once
			log.Printf("MOVECHECK in something placed: %s at (%.1f, %.1f, %.1f) world %d (%s), put out %d times already: left there",
				p.Name, x, y, z, world, how, mcPutOutMost)
		}
		return false
	}
	fx, fy, fz, top, ok := eg.Free(world, x, y, z, mcMiddle, mcClear, float32(st.putN)*mcPutOutStep)
	where := "beside it"
	switch {
	case ok && top:
		where = "on top of it"
	case !ok && p.HasStood && p.StoodWorld == world && !w.inPlacedLocked(world, p.StoodX, p.StoodY, p.StoodZ):
		fx, fy, fz, where = p.StoodX, p.StoodY, p.StoodZ, "where it last stood"
	case !ok:
		log.Printf("MOVECHECK in something placed: %s at (%.1f, %.1f, %.1f) world %d (%s), nowhere free near", p.Name, x, y, z, world, how)
		return false
	}
	st.putN++
	st.putAt = now
	log.Printf("MOVECHECK put out: %s in something placed at (%.1f, %.1f, %.1f) world %d (%s), to (%.1f, %.1f, %.1f) %s",
		p.Name, x, y, z, world, how, fx, fy, fz, where)
	w.setDownLocked(p, fx, fy, fz, "in something placed", now)
	return true
}

// setDownLocked puts a player at a place to stand in its own world, for the
// reason why, and sends its client there. Must be called with the lock held.
func (w *World) setDownLocked(p *Player, x, y, z float32, why string, now time.Time) {
	st := &p.mv
	st.why = why
	st.world, st.x, st.y, st.z, st.at = p.World, x, y, z, now
	st.judged, st.air, st.wet = true, false, false
	oldX, oldZ := p.X, p.Z
	p.X, p.Y, p.Z = x, y, z
	w.SpatialIndex.Update(p.ServerID, oldX, oldZ, x, z)
	w.moveBackLocked(p, now)
}
