package entity

import (
	"encoding/binary"
	"fmt"
	"io"
	"log"
	"maps"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/ground"
	"github.com/eqoa/server/internal/protocol"
)

// skyTwinsIsle is the raid's isle in small: a round floor as high as the
// landing, one floor inside its rock, a tall rock no twin can climb, and
// nothing else anywhere. With wall, a wall stands between the twins and the
// landing.
type skyTwinsIsle struct{ wall bool }

const (
	isleX, isleZ, isleR = float32(5111), float32(5737), float32(66)
	isleY               = float32(235.446)
	isleWallZ           = float32(5722)
)

var isleRock = [2]float32{5084, 5725}

func (skyTwinsIsle) Support(world uint8, x, y, z, up, down float32) (float32, bool) {
	if world != 19 || distXZ(x, z, isleX, isleZ) > isleR {
		return 0, false
	}
	for _, h := range []float32{isleY + 8, isleY, isleY - 19} {
		if (h <= isleY || distXZ(x, z, isleRock[0], isleRock[1]) <= 3) && h <= y+up && h >= y-down {
			return h, true
		}
	}
	return 0, false
}

func (i skyTwinsIsle) Floor(world uint8, x, y, z float32) (float32, bool) {
	return i.Support(world, x, y, z, floorStepUp, 1e6)
}

func (skyTwinsIsle) Blocked(uint8, float32, float32, float32, float32, float32, float32) (string, bool) {
	return "", false
}

func (i skyTwinsIsle) Sees(world uint8, x0, y0, z0, x1, y1, z1 float32) bool {
	return !i.wall || (z0 > isleWallZ) == (z1 > isleWallZ)
}

func (skyTwinsIsle) Knows(world uint8) bool { return world == 19 }

func (skyTwinsIsle) Flags(uint8, float32, float32, float32) (uint32, bool) { return 0, true }

// skyTwinsDiver is a raider's client: it runs, falls where it has no ground,
// reports each tick, and goes where a teleport puts it once it hears of it. It
// hears of any more sent meanwhile with the first.
type skyTwinsDiver struct {
	p              *Player
	x, y, z        float32
	toX, toZ       float32
	fall           float32       // how fast it falls
	air            bool          // it has no floor
	silent, gone   bool          // says only that it left the ground; has no link
	late           time.Duration // how long it takes to hear of a teleport
	obeyAt         time.Time
	obey           [3]float32
	teleports      int
	sent           []time.Time // when each teleport was
	lines          []string
	offAt, landing time.Time // when it first left the ground, and the server put it at the landing
}

type skyTwinsFallRig struct {
	*dungeonsRig
	t      *testing.T
	g      MoveGround
	in     *dungeonInst
	f      *skyTwinsFight
	divers []*skyTwinsDiver
	home   HomeSpot // the landing
	inRun  [2]int   // ticks each twin had its target in reach, and all ticks
	ticks  int
}

// skyTwinsInsideLeash gives the twins the leash they had to 2026-12-06, 55,
// inside the isle, so a test can lead one past it: the isle is wider now.
func skyTwinsInsideLeash(t *testing.T) {
	t.Helper()
	was := skyTwinsLeashNow
	skyTwinsLeashNow = 55
	t.Cleanup(func() { skyTwinsLeashNow = was })
}

// newSkyTwinsFall is a raid on ground g, its raiders at the landing. The twins
// have their real reach, pull radius and leash.
func newSkyTwinsFall(t *testing.T, raiders int, g MoveGround) *skyTwinsFallRig {
	t.Helper()
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	was := modelRadii.Load()
	t.Cleanup(func() { modelRadii.Store(was) })
	SetModelRadii(map[uint32]float32{2957408071: 15.29})
	r := &skyTwinsFallRig{dungeonsRig: newSkyTwins(t, raiders), t: t, g: g}
	if len(r.ps) > 1 {
		r.group(r.ps...)
	}
	w := r.w
	if g != nil {
		w.SetGround(g.(Ground))
	}
	if env, ok := g.(Env); ok {
		w.SetEnv(env)
	}
	rule := AggroRule{Aggressive: true, Radius: 22, Leash: skyTwinsLeash} // as the raid's rows have
	w.SetAggroRules(map[string]AggroRule{strings.ToLower(SkyTwinsTalonName): rule, strings.ToLower(SkyTwinsBulwarkName): rule})
	for i, p := range r.ps {
		r.in = enterSkyTwins(t, r.dungeonsRig, i)
		p.HP, p.MaxHP, p.Speed = skyTwinsTestHP, skyTwinsTestHP, RunSpeed
		drain(r.ss[i])
		r.divers = append(r.divers, &skyTwinsDiver{p: p, x: p.X, y: p.Y, z: p.Z, toX: p.X, toZ: p.Z, late: 300 * time.Millisecond})
	}
	r.f, r.home = r.in.skyTwins, w.dungeons.defs[r.in.def].Entrance
	if got := npcReach(r.twin(0)); math.Abs(float64(got-9.5)) > 0.01 {
		t.Fatalf("the twins reach %.2f, want 9.5", got)
	}
	return r
}

func (r *skyTwinsFallRig) twin(i int) *NPC {
	r.t.Helper()
	n := r.w.skyTwinLocked(r.f, i)
	if n == nil {
		r.t.Fatalf("twin %d is gone", i)
	}
	return n
}

// stand puts raider i at (x, z) on the isle, as if long ago, and its client
// says it is there.
func (r *skyTwinsFallRig) stand(i int, x, z float32) {
	d := r.divers[i]
	y := isleY
	if r.g != nil {
		y, _ = r.g.Support(19, x, 250, z, 0, 60)
	}
	r.w.mu.Lock()
	r.w.putAtLocked(d.p, d.p.World, x, y, z)
	r.w.mu.Unlock()
	d.x, d.y, d.z, d.toX, d.toZ, d.air = x, y, z, x, z, false
	r.report(d)
	r.w.mu.Lock()
	d.p.twinsStance, d.p.mv.pendAt, d.p.mv.pendFixAt = skyTwinsStance{y: y, told: true}, time.Time{}, time.Time{}
	r.w.mu.Unlock()
}

// forgive forgets the counted falls so far, as if they were long ago: the next
// is a first one.
func (r *skyTwinsFallRig) forgive() {
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	clear(r.f.fell)
}

// hate gives twin i's raiders this much threat, the most for its tank.
func (r *skyTwinsFallRig) hate(i int, threat ...int) {
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	for j, n := range threat {
		if n > 0 {
			r.w.addThreatLocked(r.twin(i), r.ps[j].ServerID, n)
		}
	}
}

// pull has raider 0 hold Talon and raider 1 (0, alone) Bulwark, everyone on
// both lists.
func (r *skyTwinsFallRig) pull() {
	for i := range r.f.bosses {
		threat := make([]int, len(r.ps))
		for j := range threat {
			threat[j] = 100 + j
		}
		threat[min(i, len(threat)-1)] = 50_000
		r.hate(i, threat...)
	}
}

// tick is one of the server's, 100 ms on, after each client's report.
func (r *skyTwinsFallRig) tick() {
	r.t.Helper()
	const dt = float32(0.1)
	r.now = r.now.Add(100 * time.Millisecond)
	for _, d := range r.divers {
		if d.gone {
			continue
		}
		if !d.obeyAt.IsZero() && !r.now.Before(d.obeyAt) {
			d.x, d.y, d.z, d.toX, d.toZ, d.fall, d.obeyAt = d.obey[0], d.obey[1], d.obey[2], d.obey[0], d.obey[2], 0, time.Time{}
		}
		if dx, dz := d.toX-d.x, d.toZ-d.z; dx != 0 || dz != 0 {
			step := min(1, RunSpeed*dt/float32(math.Hypot(float64(dx), float64(dz))))
			d.x, d.z = d.x+dx*step, d.z+dz*step
		}
		falling := true
		if r.g != nil {
			if y, ok := r.g.Support(19, d.x, d.y, d.z, 1.2, 1.2); ok {
				d.y, d.fall, falling = y, 0, false
			}
		} else {
			falling = distXZ(d.x, d.z, isleX, isleZ) > isleR
		}
		if falling {
			d.fall += 19.6 * dt
			d.y -= d.fall * dt
			if d.offAt.IsZero() {
				d.offAt = r.now
			}
		}
		d.air = falling
		if !falling || !d.silent || d.offAt.Equal(r.now) {
			r.report(d)
		}
	}
	r.w.Tick(r.now)
	r.ticks++
	for i := range r.f.bosses {
		if n := r.w.skyTwinLocked(r.f, i); n != nil && n.CurrentEnemy != 0 {
			if p := r.w.Players[n.CurrentEnemy]; p != nil && distXZ(n.X, n.Z, p.X, p.Z) <= npcReach(n) {
				r.inRun[i]++
			}
		}
	}
	for i, d := range r.divers {
		for _, m := range drain(r.ss[i]) {
			switch opOfMsg(m) {
			case protocol.OpcodeColoredChat, protocol.OpcodeClientMessage:
				d.lines = append(d.lines, chatText(m))
			case protocol.OpcodeTeleport:
				d.teleports++
				for k := range d.obey {
					d.obey[k] = math.Float32frombits(binary.LittleEndian.Uint32(m[3+4*k:]))
				}
				if d.obeyAt.IsZero() {
					d.obeyAt = r.now.Add(d.late)
				}
				d.landing, d.sent = r.now, append(d.sent, r.now)
				if m[2] != 19 || d.obey != [3]float32{r.home.X, r.home.Y, r.home.Z} {
					r.t.Errorf("%s was sent to world %d %v, not the landing", d.p.Name, m[2], d.obey)
				}
			}
		}
	}
}

func (r *skyTwinsFallRig) report(d *skyTwinsDiver) {
	u := ClientUpdate{X: d.x, Y: d.y, Z: d.z, World: 19, HasWorld: true, At: r.now, HasWalkFlags: true}
	if !d.air {
		u.WalkFlags = walkFlagsOnFloor
	}
	r.w.ApplyClientUpdate(d.p.ServerID, u)
}

func (r *skyTwinsFallRig) run(d time.Duration, each func()) {
	r.t.Helper()
	for end := r.now.Add(d); r.now.Before(end); {
		r.tick()
		if each != nil {
			each()
		}
	}
}

// watch checks that the pull goes on with each twin on the isle, inside its
// leash, on this target.
func (r *skyTwinsFallRig) watch(target [2]int) func() {
	return func() {
		r.t.Helper()
		if !r.f.active || r.f.evaded {
			r.t.Fatalf("the fight reset (%v, evaded %v)", r.f.active, r.f.evaded)
		}
		for i, who := range target {
			if who < 0 {
				continue
			}
			n := r.twin(i)
			if r.w.skyTwinsOffLocked(r.in, n.X, n.Y, n.Z) {
				r.t.Fatalf("%s left the isle at (%.1f, %.1f, %.1f)", n.Name, n.X, n.Y, n.Z)
			}
			if d := distXZ(n.X, n.Z, n.SpawnX, n.SpawnZ); d > skyTwinsLeashNow {
				r.t.Fatalf("%s is %.1f from home", n.Name, d)
			}
			if n.CurrentEnemy != r.ps[who].ServerID {
				r.t.Fatalf("%s is on %d, not %s", n.Name, n.CurrentEnemy, r.ps[who].Name)
			}
		}
	}
}

// jump runs raider i off the isle that way and waits for its return.
func (r *skyTwinsFallRig) jump(i int, toX, toZ float32, each func()) {
	r.t.Helper()
	d := r.divers[i]
	d.toX, d.toZ, d.offAt, d.landing = toX, toZ, time.Time{}, time.Time{}
	for n := 0; d.offAt.IsZero(); n++ {
		if n > 200 {
			r.t.Fatalf("%s never left the isle", d.p.Name)
		}
		r.run(100*time.Millisecond, each)
	}
	r.returned(i, each)
}

// returned waits for a falling raider's return, which must come on time.
func (r *skyTwinsFallRig) returned(i int, each func()) {
	r.t.Helper()
	d := r.divers[i]
	for d.landing.IsZero() {
		if fell := r.now.Sub(d.offAt); fell > 3*time.Second {
			r.t.Fatalf("%s is still falling after %v", d.p.Name, fell)
		}
		r.run(100*time.Millisecond, each)
	}
	if fell := d.landing.Sub(d.offAt); fell < skyTwinsFallAfter {
		r.t.Fatalf("%s was returned after only %v", d.p.Name, fell)
	}
}

// skyTwinsFallState is all a return must leave as it was.
type skyTwinsFallState struct {
	threats            [2]map[EntityID]int64
	enemy              [2]EntityID
	active, evaded     bool
	roster, seats      map[uint32]bool
	instance, entry    uint32
	group              uint32
	hp, power, effects int
	casts              []*castState
}

func (r *skyTwinsFallRig) state(p *Player) skyTwinsFallState {
	s := skyTwinsFallState{active: r.f.active, evaded: r.f.evaded, roster: maps.Clone(r.in.raidPull),
		seats: r.w.raidOccupantsLocked(r.in), instance: p.Instance, entry: p.raidEntry, group: p.GroupID,
		hp: p.HP, power: p.Power, effects: len(p.Effects), casts: slices.Clone(r.w.casts)}
	for i := range s.threats {
		if n := r.w.skyTwinLocked(r.f, i); n != nil { // nil once its corpse is gone
			s.threats[i], s.enemy[i] = maps.Clone(n.Threats), n.CurrentEnemy
		}
	}
	return s
}

func (r *skyTwinsFallRig) same(what string, a, b skyTwinsFallState) {
	r.t.Helper()
	for i := range a.threats {
		if !maps.Equal(a.threats[i], b.threats[i]) || a.enemy[i] != b.enemy[i] {
			r.t.Errorf("%s: twin %d's threat and target went from %v on %d to %v on %d", what, i,
				a.threats[i], a.enemy[i], b.threats[i], b.enemy[i])
		}
	}
	if a.active != b.active || a.evaded != b.evaded {
		r.t.Errorf("%s: the pull changed", what)
	}
	if !maps.Equal(a.roster, b.roster) || !maps.Equal(a.seats, b.seats) || a.instance != b.instance ||
		a.entry != b.entry || a.group != b.group {
		r.t.Errorf("%s: the seat, roster, instance or group changed", what)
	}
}

// A fall returns its raider to the landing with all aggro, and leaves the
// fight alone: each twin's tank, a DPS and a healer, in each of the movement
// check's modes, reporting as they fall or not.
func TestSkyTwinsFallKeepsAggro(t *testing.T) {
	if 2*skyTwinsFallAfter >= min(chaseHeld, skyTwinsIdleGrace) {
		t.Errorf("a return after %v is too near the resets", skyTwinsFallAfter)
	}
	mode := MoveCheck()
	t.Cleanup(func() { SetMoveCheck(mode) })
	for _, mode := range []MoveCheckMode{MoveCheckOff, MoveCheckLog, MoveCheckEnforce} {
		for who, name := range []string{"Talon's tank", "Bulwark's tank", "DPS", "healer"} {
			for _, silent := range []bool{false, true} {
				t.Run(mode.String()+"/"+name+map[bool]string{true: "/silent"}[silent], func(t *testing.T) {
					SetMoveCheck(mode)
					r := newSkyTwinsFall(t, 4, skyTwinsIsle{})
					for i, at := range [][2]float32{{5062, 5758}, {5108, 5790}, {5150, 5740}, {5100, 5690}} {
						r.stand(i, at[0], at[1])
					}
					r.pull()
					watch := r.watch([2]int{0, 1})
					r.run(6*time.Second, watch)
					d, before := r.divers[who], r.state(r.ps[who])
					d.silent = silent
					if len(before.roster) != 4 || len(before.seats) != 4 || len(before.threats[0]) != 4 {
						t.Fatalf("the pull has %d on its roster, %d seats and %d on Talon's list", len(before.roster), len(before.seats), len(before.threats[0]))
					}
					last := before
					to := [][2]float32{{5000, 5780}, {5112, 5850}, {5230, 5742}, {5090, 5630}}[who]
					r.jump(who, to[0], to[1], func() {
						watch()
						if d.landing.IsZero() {
							last = r.state(d.p)
							if r.w.skyTwinsOffLocked(r.in, d.p.X, d.p.Y, d.p.Z) {
								t.Fatal("the server moved the falling raider off the isle")
							}
						}
					})
					now := r.state(d.p)
					r.same("just after the return", last, now)
					if at := [3]float32{d.p.X, d.p.Y, d.p.Z}; at != d.obey || d.p.World != 19 || d.p.Facing != r.home.Facing {
						t.Fatalf("returned to %v, facing %.2f", at, d.p.Facing)
					}
					r.run(12*time.Second, watch)
					r.same("later", before, r.state(d.p))
					if d.teleports != 1 || distXZ(d.p.X, d.p.Z, r.home.X, r.home.Z) > 1 || !d.p.twinsFall.since.IsZero() {
						t.Errorf("%d teleports, and %.1f from the landing", d.teleports, distXZ(d.p.X, d.p.Z, r.home.X, r.home.Z))
					}
					told := 0
					for _, line := range d.lines {
						if strings.HasPrefix(line, skyTwinsFallLine) {
							told++
						}
					}
					if told != 1 {
						t.Errorf("told %d times: %q", told, d.lines)
					}
					if who < 2 {
						if n := r.twin(who); distXZ(n.X, n.Z, d.p.X, d.p.Z) > npcReach(n) {
							t.Errorf("%s is %.1f off its tank, out of reach", n.Name, distXZ(n.X, n.Z, d.p.X, d.p.Z))
						}
					}
				})
			}
		}
	}
}

// told is how many times chat told raider i of a return.
func (r *skyTwinsFallRig) told(i int) (n int) {
	for _, line := range r.divers[i].lines {
		if strings.HasPrefix(line, skyTwinsFallLine) {
			n++
		}
	}
	return n
}

// A client may hear late that it was returned, and go on reporting its old
// fall. Whatever the movement check's mode, that is one return, told once: the
// server keeps the raider at the landing and begins no other fall. While it
// reports, it is sent there again every 10 seconds. Then it arrives and walks
// on, and its next fall is as any other. So too for one in the rock under the
// landing, which is near enough for the check to take as its arrival.
func TestSkyTwinsFallHeardLate(t *testing.T) {
	mode := MoveCheck()
	t.Cleanup(func() { SetMoveCheck(mode) })
	for _, mode := range []MoveCheckMode{MoveCheckOff, MoveCheckLog, MoveCheckEnforce} {
		for _, tc := range []struct {
			how  string
			late time.Duration
			sent int
		}{
			{"falling", 300 * time.Millisecond, 1},
			{"falling", 4 * time.Second, 1},
			{"falling", mcResend, 1}, // it hears as the next would be sent
			{"falling", 12 * time.Second, 2},
			{"falling", 23 * time.Second, 3},
			{"silent", 23 * time.Second, 1},
			{"under the landing", 300 * time.Millisecond, 1},
			{"under the landing", 4 * time.Second, 1},
			{"under the landing", 12 * time.Second, 2},
		} {
			t.Run(fmt.Sprintf("%v/%s/%v", mode, tc.how, tc.late), func(t *testing.T) {
				SetMoveCheck(mode)
				r := newSkyTwinsFall(t, 2, skyTwinsIsle{})
				r.stand(0, 5062, 5758)
				r.stand(1, 5108, 5790)
				r.pull()
				watch := r.watch([2]int{0, 1})
				r.run(6*time.Second, watch)
				p, d, before := r.ps[0], r.divers[0], r.state(r.ps[0])
				d.late, d.silent = tc.late, tc.how == "silent"
				if tc.how == "under the landing" {
					d.x, d.y, d.z, d.toX, d.toZ = r.home.X+2, r.home.Y-19, r.home.Z, r.home.X+2, r.home.Z
					d.offAt = r.now.Add(100 * time.Millisecond)
					r.returned(0, watch)
				} else {
					r.jump(0, 5000, 5780, watch)
				}
				returned, moved, fell := d.landing, "", ""
				for !d.obeyAt.IsZero() {
					r.run(100*time.Millisecond, nil)
					if moved == "" && (p.X != r.home.X || p.Y != r.home.Y || p.Z != r.home.Z) {
						moved = fmt.Sprintf("%v after the return, the server moved them to (%.1f, %.1f, %.1f)", r.now.Sub(returned), p.X, p.Y, p.Z)
					}
					if fell == "" && !p.twinsFall.since.IsZero() {
						fell = fmt.Sprintf("%v after the return, another fall began", r.now.Sub(returned))
					}
					if moved == "" && fell == "" {
						watch()
					}
				}
				if moved != "" || fell != "" {
					t.Fatalf("%s; %s; told %d times", moved, fell, r.told(0))
				}
				if got := r.now.Sub(returned); got != tc.late {
					t.Fatalf("it heard %v after the return", got)
				}
				for i, at := range d.sent {
					if want := time.Duration(i) * mcResend; at.Sub(returned) != want {
						t.Errorf("teleport %d was sent %v after the return, want %v", i, at.Sub(returned), want)
					}
				}
				if len(d.sent) != tc.sent || r.told(0) != 1 {
					t.Errorf("%d teleports and told %d times, want %d and once", len(d.sent), r.told(0), tc.sent)
				}
				if !p.twinsFall.sent.IsZero() || mode != MoveCheckOff && (p.mv.pending || p.mv.snapping) {
					t.Errorf("it arrived, and is still waited for: %v, %v, %v", p.twinsFall.sent, p.mv.pending, p.mv.snapping)
				}

				d.toX, d.toZ = r.home.X+6, r.home.Z+6
				r.run(2*time.Second, watch)
				if p.X != d.x || p.Z != d.z || p.X != d.toX || p.Z != d.toZ {
					t.Errorf("it walked on to (%.1f, %.1f), and the server has (%.1f, %.1f)", d.x, d.z, p.X, p.Z)
				}
				r.run(3*time.Second, watch)
				r.same("after the first fall", before, r.state(p))

				d.late, d.silent = 300*time.Millisecond, false
				r.forgive()
				r.jump(0, 5000, 5745, watch)
				r.run(3*time.Second, watch)
				if len(d.sent) != tc.sent+1 || r.told(0) != 2 || !p.twinsFall.sent.IsZero() || distXZ(p.X, p.Z, r.home.X, r.home.Z) > 1 {
					t.Errorf("a fall later: %d more teleports, told %d times in all, %.1f from the landing", len(d.sent)-tc.sent,
						r.told(0), distXZ(p.X, p.Z, r.home.X, r.home.Z))
				}
				r.same("after the second fall", before, r.state(p))
			})
		}
	}
}

// The movement check's own move back after a silence is not a return. The rest
// of its burst is the check's to drop, off the isle too: no fall begins, and
// the client is sent to where it fell silent, again after 10 seconds. Once it
// arrives, a fall is a fall.
func TestSkyTwinsFallLeavesASnapbackToTheCheck(t *testing.T) {
	mode := MoveCheck()
	t.Cleanup(func() { SetMoveCheck(mode) })
	for _, mode := range []MoveCheckMode{MoveCheckLog, MoveCheckEnforce} { // off has none
		SetMoveCheck(mode)
		r := newSkyTwinsFall(t, 1, skyTwinsIsle{})
		r.stand(0, 5060, isleZ)
		p, d, from := r.ps[0], r.divers[0], [3]float32{5060, isleY, isleZ}
		var sent [][3]float32
		var at []time.Time
		told := 0
		report := func(x, y, z float32) {
			r.now = r.now.Add(100 * time.Millisecond)
			d.x, d.y, d.z = x, y, z
			r.report(d)
			r.w.Tick(r.now)
			for _, m := range drain(r.ss[0]) {
				switch opOfMsg(m) {
				case protocol.OpcodeTeleport:
					var to [3]float32
					for k := range to {
						to[k] = math.Float32frombits(binary.LittleEndian.Uint32(m[3+4*k:]))
					}
					sent, at = append(sent, to), append(at, r.now)
				case protocol.OpcodeColoredChat:
					if chatText(m) == skyTwinsFallLine {
						told++
					}
				}
			}
		}
		for range 10 {
			report(from[0], from[1], from[2])
		}
		r.now = r.now.Add(mcSnapSilence)
		report(5165, isleY, isleZ) // on the isle, and too far for the time
		if !p.mv.snapping || !slices.Equal(sent, [][3]float32{from}) {
			t.Fatalf("%v: no move back after a silence (%v): sent to %v", mode, p.mv.snapping, sent)
		}
		for i := range 110 { // off the isle
			report(5185, isleY-float32(i), isleZ)
			if !p.mv.snapping || !p.twinsFall.since.IsZero() || !p.twinsFall.sent.IsZero() || [3]float32{p.X, p.Y, p.Z} != from {
				t.Fatalf("%v: %v into the burst, at (%.1f, %.1f, %.1f): the check drops it %v, falling since %v, returned %v", mode,
					time.Duration(i)*100*time.Millisecond, p.X, p.Y, p.Z, p.mv.snapping, p.twinsFall.since, p.twinsFall.sent)
			}
		}
		if !slices.Equal(sent, [][3]float32{from, from}) || at[1].Sub(at[0]) != mcResend || told != 0 {
			t.Errorf("%v: sent to %v at %v and told of %d returns, want where it fell silent, twice, %v apart, and none", mode, sent, at, told, mcResend)
		}
		report(from[0], from[1], from[2])
		if p.mv.snapping || p.mv.pending {
			t.Errorf("%v: back where it fell silent, and still dropped", mode)
		}
		sent = nil
		for range 1 + int(skyTwinsFallAfter/(100*time.Millisecond)) {
			report(isleX-isleR-5, isleY-5, isleZ)
		}
		if !slices.Equal(sent, [][3]float32{{r.home.X, r.home.Y, r.home.Z}}) || told != 1 {
			t.Errorf("%v: a fall after that sent it to %v and told it of %d returns, want the landing, once", mode, sent, told)
		}
	}
}

// No twin follows its falling tank off the isle, and the fall resets nothing.
// Each tank falls where its twin is nearest its leash.
func TestSkyTwinsFallKeepsTheTwinOnTheIsle(t *testing.T) {
	for who, at := range [][4]float32{{5046, 5740, 4960, 5740}, {5052, 5765, 4960, 5765}} {
		r := newSkyTwinsFall(t, 2, skyTwinsIsle{})
		r.stand(who, at[0], at[1])
		r.stand(1-who, 5100, 5750)
		r.pull()
		r.run(8*time.Second, r.watch([2]int{0, 1}))
		d, twin := r.divers[who], r.twin(who)
		home := distXZ(twin.X, twin.Z, twin.SpawnX, twin.SpawnZ)
		d.toX, d.toZ = at[2], at[3]
		off, reset := time.Duration(0), time.Duration(0)
		for start := r.now; r.now.Sub(start) < 10*time.Second; {
			r.tick()
			if off == 0 && r.w.skyTwinsOffLocked(r.in, twin.X, twin.Y, twin.Z) {
				off = r.now.Sub(start)
			}
			if reset == 0 && (!r.f.active || r.f.evaded) {
				reset = r.now.Sub(start)
			}
		}
		if off != 0 {
			t.Errorf("%s followed its falling tank off the isle after %v", twin.Name, off)
		}
		if reset != 0 {
			t.Errorf("%s's tank, falling with %s %.1f from home, reset the fight after %v", twin.Name, twin.Name, home, reset)
		}
		if home < 40 || d.teleports != 1 {
			t.Errorf("%s began %.1f from home, with %d returns", twin.Name, home, d.teleports)
		}
	}
}

// A fall gives nothing: the twin goes on hitting its tank, and a return leaves
// health, power, effects and a cast as they were.
func TestSkyTwinsFallGivesNothing(t *testing.T) {
	r := newSkyTwinsFall(t, 2, skyTwinsIsle{})
	r.stand(0, 5062, 5758)
	r.stand(1, 5108, 5790)
	r.pull()
	watch := r.watch([2]int{0, 1})
	r.run(6*time.Second, watch)
	p, d := r.ps[0], r.divers[0]
	d.toX, d.toZ = 5000, 5780
	for d.offAt.IsZero() {
		r.run(100*time.Millisecond, watch)
	}
	debuff := &ActiveEffect{SpellID: 9401, Name: "Chill", Caster: r.f.bosses[0], Until: r.now.Add(time.Minute)}
	debuff.Mods.CR = -60
	cast := &castState{spell: CastSpell{Name: "Long Cast"}, caster: r.ps[0].ServerID, ends: r.now.Add(time.Minute), lands: r.now.Add(time.Minute)}
	root := r.now.Add(time.Minute)
	w := r.w
	w.mu.Lock()
	w.addEffectLocked(p, debuff, r.now)
	w.casts = append(w.casts, cast)
	p.Power, p.MaxPower = 100, 5000
	p.HP = 500_000
	w.mu.Unlock()
	r.twin(0).endRound() // its next begins now, and all its hits are due in the fall
	last, hits, fell, reach := r.state(p), 0, r.now, r.inRun[0]
	ticks := r.ticks
	r.returned(0, func() {
		watch()
		if d.landing.IsZero() {
			if p.HP < last.hp {
				hits++
			}
			last = r.state(p)
		}
	})
	now := r.state(p)
	if inReach, all := r.inRun[0]-reach, r.ticks-ticks-1; hits == 0 || inReach != all {
		t.Errorf("Talon hit its tank %d times in a fall of %v, in reach for %d of %d ticks", hits, r.now.Sub(fell), inReach, all)
	}
	if now.hp > last.hp || now.hp >= 500_000 || now.power != 100 || now.effects != last.effects || now.effects == 0 || !slices.Contains(now.casts, cast) {
		t.Errorf("the return changed more than the place: %+v to %+v", last, now)
	}
	if !debuff.Until.Equal(root) {
		t.Error("the debuff's time changed")
	}
}

// A breath named on a raider who falls still hits them, whether it lands in
// the fall or after the return, and whatever stands by the landing. One who
// runs there is spared as before. A rampage hits them where they left.
func TestSkyTwinsFallDodgesNoBreathOrRampage(t *testing.T) {
	for _, c := range []struct {
		name  string
		jumps bool
		after time.Duration // into the fall the breath begins
		wall  bool
		hit   bool
	}{
		{"lands in the fall", true, 0, false, true},
		{"lands in the fall, with the landing walled off", true, 0, true, true},
		{"lands after the return", true, time.Second, false, true},
		{"lands after the return, with the landing walled off", true, time.Second, true, true},
		{"on one who runs behind the wall", false, 0, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newSkyTwinsFall(t, 2, skyTwinsIsle{wall: c.wall})
			r.stand(0, 5062, 5758)
			r.stand(1, 5108, 5790)
			r.pull()
			watch := r.watch([2]int{0, 1})
			r.run(6*time.Second, watch)
			d, talon := r.divers[0], r.twin(0)
			breath := skyTwinsTestBreath(990001, "Lava Breath", StatFR)
			if c.jumps {
				breath.CastTime = time.Second // lands before a return
				if c.after > 0 {
					breath.CastTime = 3 * time.Second
				}
				d.toX, d.toZ = 5000, 5780
				for d.offAt.IsZero() {
					r.run(100*time.Millisecond, watch)
				}
				r.run(c.after, watch)
			}
			r.w.mu.Lock()
			talon.tmpl = &ClassTemplate{ClassTemplate: database.ClassTemplate{MeleePct: 100, TakenPct: 100},
				abilities: []templateAbility{{TemplateAbility: database.TemplateAbility{Kind: database.AbilityAoE, DamagePct: 100},
					every: time.Hour, pinned: breath}}}
			if !r.w.templateCastLocked(talon, 0, d.p.ServerID, r.now) {
				t.Fatal("the breath did not cast")
			}
			bc := r.f.areaCast
			r.w.mu.Unlock()
			if !c.jumps {
				r.stand(0, r.home.X, r.home.Z)
			}
			returnedFirst := false
			for r.f.areaCast == bc {
				returnedFirst = !d.landing.IsZero()
				r.run(100*time.Millisecond, nil)
			}
			if c.jumps && returnedFirst != (c.after > 0) {
				t.Fatalf("returned before the breath: %v", returnedFirst)
			}
			if bc.caught != (c.after > 0) {
				t.Errorf("caught by the return: %v", bc.caught)
			}
			hit := slices.ContainsFunc(d.lines, func(l string) bool { return strings.Contains(l, "Lava Breath hits you for ") })
			if hit != c.hit {
				t.Errorf("the breath hit its target: %v, want %v (told %q)", hit, c.hit, d.lines)
			}
		})
	}

	r := newSkyTwinsFall(t, 2, skyTwinsIsle{})
	r.stand(0, 5047, 5742)
	r.stand(1, 5050, 5737)
	talon := r.twin(0)
	r.w.mu.Lock()
	r.w.SpatialIndex.Update(talon.ServerID, talon.X, talon.Z, 5052, 5739)
	talon.X, talon.Z = 5052, 5739 // near the rim, and near its tank
	talon.tmpl.areaRampage = &database.TemplateAbility{Kind: database.AbilityRampage, Radius: 10}
	r.w.mu.Unlock()
	r.pull()
	r.divers[1].toX = 5000
	for r.divers[1].offAt.IsZero() {
		r.run(100*time.Millisecond, nil)
	}
	r.run(2*time.Second, nil)
	r.w.mu.Lock()
	ps, _ := r.w.areaRampageReachLocked(talon, r.ps[0].ServerID, r.now)
	r.w.mu.Unlock()
	if !slices.Contains(ps, r.ps[1]) || r.ps[1].twinsFall.since.IsZero() {
		t.Errorf("a rampage missed a raider 2 s into a fall beside it (%.1f away, falling since %v)",
			distXZ(talon.X, talon.Z, r.ps[1].X, r.ps[1].Z), r.ps[1].twinsFall.since)
	}
}

// Both tanks fall at once, and one falls again and again, each long after the
// last: no reset, and neither twin leaves the isle or its target.
func TestSkyTwinsFallTogetherAndAgain(t *testing.T) {
	r := newSkyTwinsFall(t, 2, skyTwinsIsle{})
	r.stand(0, 5062, 5758)
	r.stand(1, 5108, 5790)
	r.pull()
	watch := r.watch([2]int{0, 1})
	r.run(6*time.Second, watch)
	before := r.state(r.ps[0])
	r.divers[1].toX, r.divers[1].toZ = 5112, 5850
	r.jump(0, 5000, 5780, watch)
	r.returned(1, watch)
	r.run(10*time.Second, watch)
	r.same("after both fell", before, r.state(r.ps[0]))
	for n := 0; n < 6; n++ {
		r.forgive()
		r.jump(0, 5000, 5745, watch) // the rim nearest Talon's way, from the landing
		r.run(500*time.Millisecond, watch)
	}
	r.run(10*time.Second, watch)
	r.same("after six more falls", before, r.state(r.ps[0]))
	if n := r.divers[0].teleports; n != 7 {
		t.Errorf("%d returns for 7 falls", n)
	}
}

// A twin far behind its falling target does not pass its leash for it: a raider
// who takes Bulwark from beyond its leash and falls at once resets nothing. One
// who stands there, or runs on over ground, still resets it.
func TestSkyTwinsFallNeverLeadsATwinPastItsLeash(t *testing.T) {
	skyTwinsInsideLeash(t)
	for _, fall := range []bool{true, false} {
		r := newSkyTwinsFall(t, 2, skyTwinsIsle{})
		r.pull()
		r.run(12*time.Second, r.watch([2]int{0, 1})) // Bulwark comes to the landing
		bulwark := r.twin(1)
		if d := distXZ(bulwark.X, bulwark.Z, bulwark.SpawnX, bulwark.SpawnZ); d < 45 || d > 50 {
			t.Fatalf("Bulwark is %.1f from home at the landing, not about 47", d)
		}
		r.stand(0, 5105, 5672)
		if fall {
			r.divers[0].toX, r.divers[0].toZ = 5105, 5620
			for r.divers[0].offAt.IsZero() {
				r.run(100*time.Millisecond, nil)
			}
		}
		r.hate(0, 1_000_000)
		r.hate(1, 1_000_000)
		if fall {
			r.returned(0, r.watch([2]int{0, 0}))
			r.run(10*time.Second, r.watch([2]int{0, 0}))
			continue
		}
		r.run(5*time.Second, nil)
		if r.f.active {
			t.Error("a target standing past the leash did not reset the fight")
		}
	}
}

// The resets still work: a target the twins cannot reach, even one who falls
// on the way, a raid with no target, and a wipe with the last raider falling.
func TestSkyTwinsFallLeavesTheResets(t *testing.T) {
	unreached := func(t *testing.T, falls bool) (reset time.Duration) {
		r := newSkyTwinsFall(t, 1, skyTwinsIsle{})
		r.stand(0, 5090, 5740)
		r.pull()
		r.run(4*time.Second, r.watch([2]int{0, 0}))
		top := func() {
			r.w.mu.Lock()
			r.w.putAtLocked(r.ps[0], 19, isleRock[0], isleY+8, isleRock[1])
			r.w.mu.Unlock()
			d := r.divers[0]
			d.x, d.y, d.z, d.toX, d.toZ = isleRock[0], isleY+8, isleRock[1], isleRock[0], isleRock[1]
		}
		top()
		start := r.now
		if falls {
			r.run(8*time.Second, r.watch([2]int{0, 0}))
			r.divers[0].x, r.divers[0].toX = 5020, 5020 // into the air beside the isle
			r.run(2400*time.Millisecond, r.watch([2]int{0, 0}))
			top()
		}
		for r.f.active && r.now.Sub(start) < 20*time.Second {
			r.tick()
		}
		return r.now.Sub(start)
	}
	// it runs to the rock first, then counts
	alone := unreached(t, false)
	if alone < chaseHeld || alone > chaseHeld+3*time.Second {
		t.Errorf("an unreachable target reset the fight after %v, want %v from when the twin could not reach it", alone, chaseHeld)
	}
	if got := unreached(t, true); alone > 10400*time.Millisecond || got < 10400*time.Millisecond || got > 10800*time.Millisecond {
		t.Errorf("a target unreachable for %v, whose last 2.4 s of 10.4 s were a fall, reset the fight at %v, not as the fall ended", alone, got)
	}

	r := newSkyTwinsFall(t, 2, skyTwinsIsle{})
	r.stand(0, 5062, 5758)
	r.stand(1, 5108, 5790)
	r.pull()
	r.run(4*time.Second, r.watch([2]int{0, 1}))
	r.kill(1)
	r.run(time.Second, nil)
	d := r.divers[0]
	d.toX, d.toZ, d.offAt = 5000, 5780, time.Time{}
	for d.offAt.IsZero() {
		r.run(100*time.Millisecond, nil)
	}
	r.run(time.Second, nil)
	if !r.f.active {
		t.Fatal("the last raider's fall reset the fight")
	}
	r.kill(0)
	r.run(200*time.Millisecond, nil)
	if r.f.active || r.in.raidPull != nil {
		t.Error("the wipe did not reset the fight")
	}
	r.run(5*time.Second, nil)
	if d.teleports != 0 || !r.ps[0].IsDead() {
		t.Errorf("the rule moved or raised the dead: %d returns, %d HP", d.teleports, r.ps[0].HP)
	}

	r = newSkyTwinsFall(t, 1, skyTwinsIsle{})
	r.stand(0, 5090, 5700)
	r.pull()
	r.w.mu.Lock()
	r.w.dropAggroLocked(r.ps[0].ServerID)
	r.w.mu.Unlock()
	r.run(skyTwinsIdleGrace+time.Second, nil)
	if r.f.active {
		t.Error("a pull with no target did not reset")
	}
}

func (r *skyTwinsFallRig) kill(i int) {
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.ps[i].HP = 0
	r.w.playerDiedLocked(r.ss[i], r.ps[i], r.now)
}

// A raider who dies as they fall has the usual death: off both lists, not
// returned and not raised. The fight goes on with the rest.
func TestSkyTwinsFallDeath(t *testing.T) {
	r := newSkyTwinsFall(t, 2, skyTwinsIsle{})
	r.stand(0, 5062, 5758)
	r.stand(1, 5108, 5790)
	r.pull()
	r.run(6*time.Second, r.watch([2]int{0, 1}))
	d, p := r.divers[0], r.ps[0]
	d.toX, d.toZ = 5000, 5780
	for d.offAt.IsZero() {
		r.run(100*time.Millisecond, nil)
	}
	r.run(time.Second, nil)
	r.kill(0)
	r.run(4*time.Second, r.watch([2]int{1, 1}))
	_, listed := r.twin(0).Threats[p.ServerID]
	if d.teleports != 0 || slices.Contains(d.lines, skyTwinsFallLine) || p.HP != 0 || listed || !p.twinsFall.since.IsZero() {
		t.Errorf("dead in a fall: %d returns, %d HP, on Talon's list %v, counted %v", d.teleports, p.HP, listed, p.twinsFall.since)
	}
}

// A fall as the first twin dies, and one with only the survivor left: the
// survivor keeps its bonuses, its target and its threat.
func TestSkyTwinsFallAtTheFirstDeathAndAfter(t *testing.T) {
	for dies := range 2 {
		r := newSkyTwinsFall(t, 2, skyTwinsIsle{})
		r.stand(0, 5062, 5758)
		r.stand(1, 5108, 5790)
		r.pull()
		target := [2]int{0, 1}
		r.run(6*time.Second, r.watch(target))
		survives := 1 - dies
		jump := [][2]float32{{5000, 5780}, {5112, 5850}}[survives]
		d := r.divers[survives]
		d.toX, d.toZ = jump[0], jump[1]
		for d.offAt.IsZero() {
			r.run(100*time.Millisecond, r.watch(target))
		}
		r.run(time.Second, r.watch(target))
		r.w.mu.Lock()
		r.twin(dies).HP = 0
		r.w.killNPC(r.twin(dies))
		r.w.mu.Unlock()
		locked, health := r.f.locked, r.f.healthBonus
		target[dies] = -1
		threat := maps.Clone(r.twin(survives).Threats)
		r.returned(survives, r.watch(target))
		r.run(10*time.Second, r.watch(target))
		r.forgive()
		r.jump(survives, jump[0], jump[1], r.watch(target))
		r.run(10*time.Second, r.watch(target))
		if r.f.locked != locked || r.f.healthBonus != health || !r.f.defeated[dies] || r.f.completed {
			t.Errorf("twin %d dead: the fight changed with the falls", dies)
		}
		if !maps.Equal(threat, r.twin(survives).Threats) || r.divers[survives].teleports != 2 {
			t.Errorf("twin %d dead: the survivor's threat went from %v to %v, after %d returns", dies, threat,
				r.twin(survives).Threats, r.divers[survives].teleports)
		}
	}
}

// Outside a pull a fall is returned too, and starts none. A shorter one, a
// step over the rim that lands, a jump, a drop off a rock and standing on the
// edge are not falls. A place inside the rock under the isle is.
func TestSkyTwinsFallOnlyRealFalls(t *testing.T) {
	r := newSkyTwinsFall(t, 1, skyTwinsIsle{})
	r.stand(0, 5090, 5690)
	p, d := r.ps[0], r.divers[0]
	p.HP, p.Power, p.MaxPower = 4000, 10, 1000
	r.jump(0, 5080, 5640, nil)
	r.run(time.Second, nil)
	if d.teleports != 1 || r.f.active || r.in.raidPull != nil || p.HP > 4100 || p.Power > 110 || distXZ(p.X, p.Z, r.home.X, r.home.Z) > 1 {
		t.Fatalf("a fall with no pull: %d returns, pull %v, %d HP, %d power", d.teleports, r.f.active, p.HP, p.Power)
	}

	report := func(x, y, z float32) {
		r.now = r.now.Add(100 * time.Millisecond)
		d.x, d.y, d.z = x, y, z
		r.report(d)
		r.w.Tick(r.now)
	}
	d.gone = true // the reports are the test's now
	rimZ := isleZ - isleR
	r.stand(0, isleX, rimZ+1)
	for _, c := range []struct {
		name string
		at   func(i int) (x, y, z float32)
		n    int
	}{
		{"standing on the edge", func(int) (float32, float32, float32) { return isleX, isleY, rimZ + 0.1 }, 60},
		{"a jump on the spot", func(i int) (float32, float32, float32) {
			return isleX, isleY + 3*float32(math.Abs(math.Sin(float64(i)*math.Pi/10))), rimZ + 1
		}, 60},
		{"a step over the rim and back, again and again", func(i int) (float32, float32, float32) {
			if i%24 < 21 { // the other 3 reports are longer than skyTwinsFallGap
				return isleX, isleY - float32(i%24), rimZ - 1
			}
			return isleX, isleY, rimZ + 1
		}, 120},
		{"a drop off a rock", func(i int) (float32, float32, float32) {
			return isleRock[0] + 4, max(isleY, isleY+8-float32(i)), isleRock[1]
		}, 60},
	} {
		d.teleports, d.lines = 0, nil
		x, _, z := c.at(0)
		r.stand(0, x, z)
		for i := range c.n {
			report(c.at(i))
		}
		for _, m := range drain(r.ss[0]) {
			if opOfMsg(m) == protocol.OpcodeTeleport {
				t.Errorf("%s was taken for a fall", c.name)
				break
			}
		}
		if p.X == r.home.X && p.Z == r.home.Z {
			t.Errorf("%s went to the landing", c.name)
		}
		report(isleX, isleY, rimZ+1)
	}

	// over the floor inside the rock, 19 under the landing
	for i := 0; i < 30 && p.Z != r.home.Z; i++ {
		report(isleX, isleY-19, isleZ-40)
	}
	if p.X != r.home.X || p.Z != r.home.Z {
		t.Error("a raider under the isle was left there")
	}
}

// The rule returns no flying GM, none of the dead, no client loading the world,
// and goes by no report from another world. Only the dead stay where they are.
func TestSkyTwinsFallLeavesOthersAlone(t *testing.T) {
	for name, set := range map[string]func(r *skyTwinsFallRig, u *ClientUpdate){
		"a flying GM": func(r *skyTwinsFallRig, _ *ClientUpdate) { r.ps[0].Flying = true },
		"the dead":    func(r *skyTwinsFallRig, _ *ClientUpdate) { r.ps[0].HP = 0 },
		"one waiting to respawn": func(r *skyTwinsFallRig, _ *ClientUpdate) {
			r.ps[0].DiedAt = r.now
		},
		"one loading the world":       func(r *skyTwinsFallRig, _ *ClientUpdate) { r.ss[0].HoldStateChannels(time.Hour) },
		"reports from another world":  func(_ *skyTwinsFallRig, u *ClientUpdate) { u.World = 4 },
		"one in no instance":          func(r *skyTwinsFallRig, _ *ClientUpdate) { r.ps[0].Instance = 0 },
		"one in a different dungeon":  func(r *skyTwinsFallRig, _ *ClientUpdate) { r.in.skyTwins = nil },
		"one whose raid is elsewhere": func(r *skyTwinsFallRig, u *ClientUpdate) { r.ps[0].World, u.World = 18, 18 },
	} {
		r := newSkyTwinsFall(t, 1, skyTwinsIsle{})
		r.stand(0, isleX, isleZ-isleR+1)
		u := ClientUpdate{X: isleX, Y: 200, Z: isleZ - isleR - 5, World: 19, HasWorld: true}
		set(r, &u)
		for range 60 {
			r.now = r.now.Add(100 * time.Millisecond)
			u.At = r.now
			r.w.ApplyClientUpdate(r.ps[0].ServerID, u)
			r.w.mu.Lock()
			r.w.skyTwinsFallsLocked(r.in, r.now)
			r.w.mu.Unlock()
			if !r.ps[0].twinsFall.since.IsZero() {
				t.Errorf("%s: counted as falling", name)
				break
			}
		}
		for _, m := range drain(r.ss[0]) {
			if opOfMsg(m) == protocol.OpcodeTeleport || opOfMsg(m) == protocol.OpcodeColoredChat && chatText(m) == skyTwinsFallLine {
				t.Errorf("%s: was returned", name)
			}
		}
		if kept := name == "the dead" || name == "one waiting to respawn"; name != "reports from another world" && (r.ps[0].Y != 200) != kept {
			t.Errorf("%s: at a height of %.1f, kept %v", name, r.ps[0].Y, kept)
		}
	}
}

// Each copy of the raid has its own falls: one in the second copy leaves the
// first's pull alone, and the other way round.
func TestSkyTwinsFallInAnotherCopy(t *testing.T) {
	r := newSkyTwinsFall(t, 2, skyTwinsIsle{})
	w := r.w
	w.mu.Lock()
	r.ps[1].GroupID = 0
	for id := range w.groups {
		delete(w.groups, id)
	}
	r.ps[0].GroupID = 0
	r.ps[1].World, r.ps[1].Instance = 0, 0
	w.mu.Unlock()
	second := enterSkyTwins(t, r.dungeonsRig, 1)
	if second == r.in {
		t.Fatal("no second copy")
	}
	drain(r.ss[1])
	d := r.divers[1]
	d.x, d.y, d.z, d.toX, d.toZ = r.ps[1].X, r.ps[1].Y, r.ps[1].Z, r.ps[1].X, r.ps[1].Z
	r.stand(0, 5062, 5758)
	r.hate(0, 5000)
	r.run(6*time.Second, r.watch([2]int{0, 0}))
	before := r.state(r.ps[0])
	r.jump(1, 5105, 5620, r.watch([2]int{0, 0}))
	r.run(time.Second, r.watch([2]int{0, 0}))
	r.same("a fall in the second copy", before, r.state(r.ps[0]))
	if r.divers[0].teleports != 0 || r.ps[1].Instance != second.id || second.skyTwins.active {
		t.Errorf("the second copy's fall: %d returns in the first, instance %d (want %d), pull %v",
			r.divers[0].teleports, r.ps[1].Instance, second.id, second.skyTwins.active)
	}
	r.jump(0, 5000, 5780, r.watch([2]int{0, 0}))
	r.run(time.Second, r.watch([2]int{0, 0}))
	if d.teleports != 1 || second.skyTwins.active {
		t.Error("a fall in the first copy reached the second")
	}
}

// A raider who loses their link as they fall is saved on the isle, even by a
// client that says it stands at the world's floor, and can come back to the
// same copy. The fight goes on without them.
func TestSkyTwinsFallDisconnect(t *testing.T) {
	for _, parked := range []bool{false, true} {
		r := newSkyTwinsFall(t, 2, skyTwinsIsle{})
		r.stand(0, 5062, 5758)
		r.stand(1, 5108, 5790)
		r.pull()
		r.run(6*time.Second, r.watch([2]int{0, 1}))
		d, p := r.divers[0], r.ps[0]
		d.toX, d.toZ = 5000, 5780
		for d.offAt.IsZero() {
			r.run(100*time.Millisecond, nil)
		}
		r.run(time.Second, nil)
		u := ClientUpdate{X: d.x, Y: d.y, Z: d.z, World: 19, HasWorld: true, HasWalkFlags: true, At: r.now}
		if parked {
			u.Y, u.WalkFlags = WorldFloorY, walkFlagsOnFloor
		}
		r.w.ApplyClientUpdate(p.ServerID, u)
		x, y, z, _ := p.SavePlace()
		if r.w.skyTwinsOffLocked(r.in, x, y, z) {
			t.Errorf("saved off the isle at (%.1f, %.1f, %.1f)", x, y, z)
		}
		d.gone = true
		r.w.RemovePlayer(p.ServerID)
		r.run(5*time.Second, func() {
			if !r.f.active {
				t.Fatal("the lost link reset the fight")
			}
		})
		if d.teleports != 0 {
			t.Errorf("%d returns with no link", d.teleports)
		}
		if _, resume, inst, _ := r.w.DungeonLogin(p.CharServerID, 19, x, z); !resume || inst != r.in.id {
			t.Errorf("a login resumes %v in instance %d, want %d", resume, inst, r.in.id)
		}
		back := &Player{ServerID: p.ServerID, CharServerID: p.CharServerID, Name: p.Name, Level: 60, HP: 9000, MaxHP: 9000,
			World: 19, Instance: r.in.id, X: x, Y: y, Z: z, GroupID: p.GroupID}
		r.w.mu.Lock()
		r.w.Players[back.ServerID] = back
		r.w.SpatialIndex.Insert(back.ServerID, back.X, back.Z)
		r.w.mu.Unlock()
		r.ss[0].SetECSEntity(back)
		r.ps[0] = back
		*d = skyTwinsDiver{p: back, x: x, y: y, z: z, toX: x, toZ: z}
		r.run(4*time.Second, nil)
		if d.teleports != 0 || distXZ(back.X, back.Z, x, z) > 0.5 {
			t.Errorf("back on the isle, and moved %.1f with %d returns", distXZ(back.X, back.Z, x, z), d.teleports)
		}
	}
}

// With no baked ground a fall shows only in its height, so the return comes a
// little later, still long before the resets. Until then the raider drifts out
// from the rim, so a twin near its leash can still be led past it: the raid
// needs its baked ground.
func TestSkyTwinsFallWithNoGround(t *testing.T) {
	r := newSkyTwinsFall(t, 2, nil)
	r.stand(0, 5062, 5758)
	r.stand(1, 5108, 5790)
	r.pull()
	alive := func() {
		if !r.f.active || r.f.evaded {
			t.Fatal("the fight reset")
		}
	}
	r.run(6*time.Second, alive)
	before := r.state(r.ps[1])
	d := r.divers[1]
	d.toX, d.toZ = 5112, 5850
	for n := 0; d.landing.IsZero() && n < 200; n++ {
		r.run(100*time.Millisecond, alive)
	}
	if fell := d.landing.Sub(d.offAt); d.landing.IsZero() || fell < skyTwinsFallAfter || fell > 5*time.Second {
		t.Fatalf("returned %v after leaving the isle", fell)
	}
	r.run(10*time.Second, alive)
	r.same("with no ground", before, r.state(r.ps[1]))
}

// The owner's pet and mercenary stay on the isle in the owner's fall, keep
// their own aggro, and are alive and the owner's after it.
func TestSkyTwinsFallOfAPetAndMercOwner(t *testing.T) {
	for _, kept := range []string{"owner", "pet", "merc"} {
		t.Run(kept+" has aggro", func(t *testing.T) {
			r := newSkyTwinsFall(t, 2, skyTwinsIsle{})
			w, owner := r.w, r.ps[0]
			r.stand(0, 5066, 5756)
			r.stand(1, 5108, 5790)
			w.mu.Lock()
			pet := &NPC{ServerID: 940101, Name: "Pet", Level: 60, Owner: owner.ServerID, World: 19, Instance: r.in.id,
				X: owner.X + 2, Y: isleY, Z: owner.Z, HP: skyTwinsTestHP, MaxHP: skyTwinsTestHP}
			w.putNPCLocked(pet)
			w.SpatialIndex.Insert(pet.ServerID, pet.X, pet.Z)
			w.pets = map[EntityID]*petState{owner.ServerID: {owner: owner, npc: pet}}
			kit := MercKit{Class: 0, Level: 60, Name: "Merc", Base: [7]int{300, 100, 100, 300}, Gear: Gear{WeaponCond: 1, WeaponDamage: 60}}
			ms := w.spawnMercLocked(owner, 1, kit, MercAssist, r.now)
			merc := ms.npc
			merc.Instance, merc.HP, merc.MaxHP = r.in.id, skyTwinsTestHP, skyTwinsTestHP
			w.mu.Unlock()
			r.pull()
			w.mu.Lock()
			holder := map[string]EntityID{"owner": owner.ServerID, "pet": pet.ServerID, "merc": merc.ServerID}[kept]
			for _, id := range []EntityID{pet.ServerID, merc.ServerID} {
				w.addThreatLocked(r.twin(0), id, 500)
			}
			w.addThreatLocked(r.twin(0), holder, 10_000_000)
			w.mu.Unlock()
			whole := func() {
				t.Helper()
				if !r.f.active || r.f.evaded {
					t.Fatal("the fight reset")
				}
				pet.HP, merc.HP = pet.MaxHP, merc.MaxHP
				for _, n := range []*NPC{r.twin(0), r.twin(1), pet, merc} {
					if n.Dead || r.w.skyTwinsOffLocked(r.in, n.X, n.Y, n.Z) {
						t.Fatalf("%s is dead (%v) or off the isle at (%.1f, %.1f, %.1f)", n.Name, n.Dead, n.X, n.Y, n.Z)
					}
				}
				if got := r.twin(0).CurrentEnemy; got != holder {
					t.Fatalf("Talon is on %d, not the %s (%d)", got, kept, holder)
				}
			}
			r.run(6*time.Second, whole)
			was := maps.Clone(r.twin(0).Threats)
			r.jump(0, 5000, 5780, whole)
			r.run(12*time.Second, whole)
			for _, id := range []EntityID{owner.ServerID, pet.ServerID, merc.ServerID} {
				if r.twin(0).Threats[id] < was[id] || was[id] == 0 {
					t.Errorf("the threat of %d fell from %d to %d", id, was[id], r.twin(0).Threats[id])
				}
			}
			if pet.Owner != owner.ServerID || merc.Owner != owner.ServerID || w.pets[owner.ServerID] == nil ||
				w.npcInstanceLocked(pet) != r.in.id || w.npcInstanceLocked(merc) != r.in.id {
				t.Error("the owner lost the pet or the mercenary")
			}
			t.Logf("12 s after the return: pet %.0f and mercenary %.0f from their owner, Talon %.0f",
				distXZ(pet.X, pet.Z, owner.X, owner.Z), distXZ(merc.X, merc.Z, owner.X, owner.Z),
				distXZ(r.twin(0).X, r.twin(0).Z, owner.X, owner.Z))
		})
	}
}

// World 4's falls are as they were: taken as reported, counted by their own
// rule and sent home after 15 seconds (TestSkyFallSendsHome).
func TestSkyTwinsFallLeavesWorld4Alone(t *testing.T) {
	var up float32
	w := NewWorld()
	w.SetGround(skyTwinsAsked{func(u float32) { up = u }})
	w.mu.Lock()
	w.skyLostLocked(&Player{World: skyWorld, HP: 1}, time.Now())
	w.mu.Unlock()
	if up != mcFloorAbove {
		t.Errorf("world 4 looks for a floor %v over the feet, not %v", up, mcFloorAbove)
	}
	if skyFallAfter != 15*time.Second || skyWorld != 4 || skyBottom != -354 {
		t.Errorf("world %d's rule: %v, %v", skyWorld, skyFallAfter, skyBottom)
	}
	c := newCaster(t)
	c.w.SetGround(skyGround{})
	c.p.World, c.p.X, c.p.Y, c.p.Z = skyWorld, 50, 400, 50
	for i := range 60 {
		at := c.at(time.Duration(i) * 100 * time.Millisecond)
		y := 400 - float32(i)
		c.w.ApplyClientUpdate(c.p.ServerID, ClientUpdate{X: 110, Y: y, Z: 50, World: skyWorld, HasWorld: true, At: at})
		if c.p.Y != y || c.p.skyFallSince.IsZero() || !c.p.twinsFall.since.IsZero() {
			t.Fatalf("%v into a fall in world 4: at %.1f, counted %v by its rule and %v by the raid's", at.Sub(c.at(0)),
				c.p.Y, c.p.skyFallSince, c.p.twinsFall.since)
		}
	}
}

// skyTwinsAsked is a ground that tells how far over the feet it is asked.
type skyTwinsAsked struct{ up func(float32) }

func (g skyTwinsAsked) Support(_ uint8, _, _, _, up, _ float32) (float32, bool) {
	g.up(up)
	return 0, false
}

func (skyTwinsAsked) Floor(uint8, float32, float32, float32) (float32, bool) { return 0, false }

func (skyTwinsAsked) Blocked(uint8, float32, float32, float32, float32, float32, float32) (string, bool) {
	return "", false
}

func (skyTwinsAsked) Sees(uint8, float32, float32, float32, float32, float32, float32) bool {
	return true
}

func (skyTwinsAsked) Knows(uint8) bool { return true }

// skyTwinsRealGround is the baked ground with its water.
type skyTwinsRealGround struct {
	*ground.Ground
	env *ground.Env
}

func (g skyTwinsRealGround) Flags(world uint8, x, y, z float32) (uint32, bool) {
	return g.env.Flags(world, x, y, z)
}

// openSkyTwinsGround is the raid's own, baked. Without it a test is skipped.
func openSkyTwinsGround(t *testing.T) skyTwinsRealGround {
	t.Helper()
	dir := os.Getenv("EQOA_GROUND_DIR")
	if dir == "" {
		t.Skip("EQOA_GROUND_DIR names the baked ground")
	}
	open, err := ground.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { open.Close() })
	env, err := ground.OpenEnv(dir)
	if err != nil || !open.Knows(19) {
		t.Skipf("no baked world 19: %v", err)
	}
	return skyTwinsRealGround{open, env}
}

// The same on the real isle: each twin's tank falls off every side the twin can
// follow to. No twin leaves the isle or its leash, and it reaches the landing.
func TestSkyTwinsFallOnBakedGround(t *testing.T) {
	g := openSkyTwinsGround(t)
	for tank, name := range []string{"Talon", "Bulwark"} {
		falls, skipped, longest, farthest := 0, 0, time.Duration(0), float32(0)
		for a := range 24 {
			sin, cos := math.Sincos(float64(a) * math.Pi / 12)
			r := newSkyTwinsFall(t, 2, g)
			twin := r.twin(tank)
			// the rim that way from the twin's home
			rim := float32(0)
			for r.onIsle(twin.SpawnX+float32(sin)*(rim+1), twin.SpawnZ+float32(cos)*(rim+1)) {
				rim++
			}
			if rim+3 > skyTwinsLeashNow { // past its leash, where a tank standing there resets the fight
				skipped++
				continue
			}
			r.stand(tank, twin.SpawnX+float32(sin)*(rim-3), twin.SpawnZ+float32(cos)*(rim-3))
			r.stand(1-tank, 5101, 5745)
			r.pull()
			watch := r.watch([2]int{0, 1})
			r.run(9*time.Second, watch)
			before := r.state(r.ps[tank])
			r.jump(tank, twin.SpawnX+float32(sin)*(rim+40), twin.SpawnZ+float32(cos)*(rim+40), watch)
			d, reached := r.divers[tank], time.Time{}
			r.run(14*time.Second, func() {
				watch()
				if reached.IsZero() && distXZ(twin.X, twin.Z, d.p.X, d.p.Z) <= npcReach(twin) {
					reached = r.now
				}
			})
			r.same("on the real isle", before, r.state(r.ps[tank]))
			if reached.IsZero() || d.teleports != 1 {
				t.Errorf("%s, direction %d: never reached its tank at the landing (%.1f away), after %d returns", name, a,
					distXZ(twin.X, twin.Z, d.p.X, d.p.Z), d.teleports)
				continue
			}
			falls++
			longest = max(longest, reached.Sub(d.landing))
			farthest = max(farthest, distXZ(twin.X, twin.Z, twin.SpawnX, twin.SpawnZ))
		}
		t.Logf("%s: %d falls, %d directions past its leash; it took up to %.1f s to reach its tank, and ended up to %.1f from home",
			name, falls, skipped, longest.Seconds(), farthest)
		if falls < 8 {
			t.Errorf("%s: only %d falls", name, falls)
		}
	}
}

func (r *skyTwinsFallRig) onIsle(x, z float32) bool {
	_, ok := r.g.Support(19, x, 250, z, 0, 60)
	return ok
}
