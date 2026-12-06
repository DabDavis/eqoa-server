package entity

import (
	"encoding/binary"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
)

// skyTwinsHard is a raid in a pull, whose raider 0, Talon's tank, is Hardcore
// and had a counted fall just now: another kills it for good. The test makes
// its reports.
type skyTwinsHard struct {
	*skyTwinsFallRig
	p     *Player
	falls chan HardcoreFall
	at    [3]float32   // where it stands, 1 inside the rim and in Talon's leash
	low   float32      // how high drop's last report was
	walk  *uint32      // its reports' walker flags, nil for as CLIENT's on this ground
	mute  bool         // its reports have none
	sent  [][3]float32 // the places its client was sent to
	when  []time.Time
	lines []string
}

// isleRim is a place this far out from the isle's rim on its west.
func isleRim(out, y float32) [3]float32 { return [3]float32{isleX - isleR - out, y, isleZ} }

func newSkyTwinsHard(t *testing.T) *skyTwinsHard {
	t.Helper()
	hardcoreOn(t)
	r := &skyTwinsHard{skyTwinsFallRig: newSkyTwinsFall(t, 2, skyTwinsIsle{}), at: isleRim(-1, isleY)}
	r.p, r.falls = r.ps[0], falls(t, r.w)
	r.p.Hardcore = true
	r.stand(0, 5062, 5758)
	r.stand(1, 5108, 5790)
	r.pull()
	r.run(6*time.Second, r.watch([2]int{0, 1}))
	r.divers[0].gone = true
	r.stand(0, r.at[0], r.at[2])
	r.fell(r.now)
	drain(r.ss[0])
	return r
}

// fell makes raider 0's last counted fall end at that time.
func (r *skyTwinsHard) fell(at time.Time) {
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.f.fell = map[uint32]time.Time{r.p.CharServerID: at}
}

// step is a tick after raider 0's reports.
func (r *skyTwinsHard) step(at ...[3]float32) {
	r.now = r.now.Add(100 * time.Millisecond)
	for _, a := range at {
		u := ClientUpdate{X: a[0], Y: a[1], Z: a[2], World: 19, HasWorld: true, At: r.now, HasWalkFlags: !r.mute}
		if _, floor := (skyTwinsIsle{}).Support(19, a[0], a[1], a[2], mcMiddle, 0.6); floor {
			u.WalkFlags = walkFlagsOnFloor
		}
		if r.walk != nil {
			u.WalkFlags = *r.walk
		}
		r.w.ApplyClientUpdate(r.p.ServerID, u)
	}
	r.w.Tick(r.now)
	for _, m := range drain(r.ss[0]) {
		switch opOfMsg(m) {
		case protocol.OpcodeColoredChat:
			r.lines = append(r.lines, chatText(m))
		case protocol.OpcodeTeleport:
			var to [3]float32
			for k := range to {
				to[k] = math.Float32frombits(binary.LittleEndian.Uint32(m[3+4*k:]))
			}
			r.sent, r.when = append(r.sent, to), append(r.when, r.now)
		}
	}
}

// drop is n reports of a fall off the rim, each this much lower than the one
// before.
func (r *skyTwinsHard) drop(n int, lower float32) {
	r.low = isleY + lower
	r.sink(n, lower)
}

// sink is n more of them.
func (r *skyTwinsHard) sink(n int, lower float32) {
	for range n {
		r.low -= lower
		r.step(isleRim(1, r.low))
	}
}

// stands makes its reports say it has its floor, or is in the air.
func (r *skyTwinsHard) stands(floor bool) {
	flags := uint32(0)
	if floor {
		flags = walkFlagsOnFloor
	}
	r.walk = &flags
}

func (r *skyTwinsHard) silent(d time.Duration) {
	for end := r.now.Add(d); r.now.Before(end); {
		r.step()
	}
}

func (r *skyTwinsHard) landing() [3]float32 { return [3]float32{r.home.X, r.home.Y, r.home.Z} }

// alive checks that raider 0 lives, with the same last counted fall.
func (r *skyTwinsHard) alive(counted time.Time) {
	r.t.Helper()
	if r.p.Fallen || r.p.IsDead() || r.p.respawnPending() || len(r.falls) != 0 {
		r.t.Fatalf("it killed a Hardcore raider: fallen %v, %d HP, told %q", r.p.Fallen, r.p.HP, r.lines)
	}
	if got := r.f.fell[r.p.CharServerID]; !got.Equal(counted) {
		r.t.Errorf("counted as a fall: the last ended at %v, not %v", got, counted)
	}
	if slices.Contains(r.lines, skyTwinsFallDeath) || slices.ContainsFunc(r.lines, func(l string) bool { return strings.Contains(l, skyTwinsFallWarning) }) {
		r.t.Errorf("told of a counted fall: %q", r.lines)
	}
}

// A real second fall inside five minutes kills a Hardcore raider for good,
// once, by a fall, where the server kept it on the isle. Its client goes on
// falling, and its body stays there.
func TestSkyTwinsSecondFallEndsAHardcoreCharacter(t *testing.T) {
	r := newSkyTwinsHard(t)
	began := r.now.Add(100 * time.Millisecond)
	for i := 0; !r.p.Fallen && i < 40; i++ {
		r.step(isleRim(1, isleY-float32(i)*1.4))
	}
	fell := r.now
	if got := fell.Sub(began); !r.p.Fallen || got != skyTwinsFallAfter {
		t.Fatalf("fallen %v, %v into its second fall", r.p.Fallen, got)
	}
	f := oneFall(t, r.falls)
	if f.CharServerID != r.p.CharServerID || f.Cause != CauseFall || f.Killer != "a fall" || f.World != 19 ||
		[3]float32{f.X, f.Y, f.Z} != r.at || !f.At.Equal(fell) {
		t.Errorf("the fall: %+v, want at %v", f, r.at)
	}
	if !slices.Contains(r.lines, skyTwinsFallDeath) || len(r.sent) != 0 {
		t.Errorf("told %q and sent to %v", r.lines, r.sent)
	}
	for i := range 200 {
		r.step(isleRim(1, isleY-60-float32(i)))
		if at := [3]float32{r.p.X, r.p.Y, r.p.Z}; at != r.at || r.p.World != 19 {
			t.Fatalf("%v after its death its body is at %v, not %v", r.now.Sub(fell), at, r.at)
		}
	}
	if len(r.falls) != 0 || len(r.sent) != 0 {
		t.Errorf("%d more falls, and its client sent to %v", len(r.falls), r.sent)
	}
}

// Nothing but a real second fall in a pull kills: not lag, a floor the server
// has wrong, a client's fault, a move of the server's, a new login, a fall
// outside the pull, a visiting GM's or one with no ground known. Only a place
// off the isle returns the raider, and none of it counts.
func TestSkyTwinsFallNeverWronglyKillsAHardcoreCharacter(t *testing.T) {
	type xyz = [3]float32
	for _, c := range []struct {
		name     string
		returned bool
		do       func(r *skyTwinsHard)
	}{
		{"one report over the edge, then no link", true, func(r *skyTwinsHard) {
			r.step(isleRim(0.05, isleY))
			r.silent(5 * time.Second)
		}},
		{"a few reports of a fall, far between", true, func(r *skyTwinsHard) {
			for i := range 5 { // 4 of them lower, to 28 under
				r.step(isleRim(1, isleY-float32(i)*7))
				r.silent(400 * time.Millisecond)
			}
			r.silent(time.Second)
		}},
		{"a fall whose client goes quiet before its end", true, func(r *skyTwinsHard) {
			r.drop(19, 1.4) // to 25 under, 0.7 s before
			r.silent(5 * time.Second)
		}},
		{"a fall whose first reports are lost", true, func(r *skyTwinsHard) {
			r.step(isleRim(3, isleY-2.6))
			r.low = isleY - 2.6
			r.sink(30, 1.4)
		}},
		{"feet sinking under the floor as it runs off the edge", true, func(r *skyTwinsHard) {
			r.step(isleRim(-0.5, isleY-0.3))
			r.drop(40, 1.4)
		}},
		{"a floor lost on the way to the edge", true, func(r *skyTwinsHard) {
			r.stands(true)
			r.step(isleRim(-2.1, isleY))
			r.stands(false)
			r.step(isleRim(-1.2, isleY-0.1))
			r.step(isleRim(-0.3, isleY-0.2))
			r.low = isleY - 0.2
			r.sink(40, 1.4)
		}},
		{"a floor lost on the way to the edge, after a jump that landed", true, func(r *skyTwinsHard) {
			r.stands(false)
			r.step(isleRim(-4, isleY+0.5))
			r.stands(true)
			r.step(isleRim(-2.1, isleY))
			r.stands(false)
			r.step(isleRim(-1.2, isleY-0.1))
			r.step(isleRim(-0.3, isleY-0.2))
			r.low = isleY - 0.2
			r.sink(40, 1.4)
		}},
		{"a floor lost on the way to the edge, where the ground falls away", true, func(r *skyTwinsHard) {
			r.stands(true)
			r.step(isleRim(-2.1, isleY+0.9))
			r.stands(false)
			r.step(isleRim(-1.2, isleY+0.5)) // over a floor CLIENT would stand on
			r.step(isleRim(-0.3, isleY+0.1))
			r.drop(40, 1.4)
		}},
		{"reports that go down too little", true, func(r *skyTwinsHard) { r.drop(40, 0.24) }},
		{"standing on a floor the server doesn't have", true, func(r *skyTwinsHard) {
			r.stands(true)
			r.drop(40, 0)
		}},
		{"going down a slope the server doesn't have", true, func(r *skyTwinsHard) {
			r.stands(true)
			r.drop(40, 0.8)
		}},
		{"on a slope the server doesn't have for one report", true, func(r *skyTwinsHard) {
			r.stands(false)
			r.drop(12, 1.4)
			r.stands(true)
			r.sink(1, 1.4)
			r.stands(false)
			r.sink(30, 1.4)
		}},
		{"a client that never says whether it stands", true, func(r *skyTwinsHard) {
			r.mute = true
			r.step(r.at)
			r.drop(40, 1.4)
		}},
		{"a client that stops saying whether it stands before the edge", true, func(r *skyTwinsHard) {
			r.mute = true
			r.step(r.at)
			r.mute = false
			r.drop(40, 1.4)
		}},
		{"a client that stops saying whether it stands in the fall", true, func(r *skyTwinsHard) {
			r.drop(12, 1.4)
			r.mute = true
			r.sink(30, 1.4)
		}},
		{"feet a little under the isle's floor", false, func(r *skyTwinsHard) {
			for i := range 60 {
				r.step(xyz{isleX, isleY - 0.3 - float32(i)/75, isleZ}) // to 1.1 under
			}
		}},
		{"falling through the isle's floor", true, func(r *skyTwinsHard) {
			for i := range 40 {
				r.step(xyz{isleX, isleY - float32(i)*1.4, isleZ})
			}
		}},
		{"falling through the floor next to the rim, and out beside the isle", true, func(r *skyTwinsHard) {
			for i := range 40 {
				r.step(isleRim(float32(i)/5-1, isleY-float32(i)*1.4))
			}
		}},
		{"a client that says it is at the world's middle", true, func(r *skyTwinsHard) {
			for i := range 40 {
				r.step(xyz{0, -float32(i), 0})
			}
		}},
		{"a fall with one report far off", true, func(r *skyTwinsHard) {
			r.drop(10, 1.4)
			r.step(isleRim(40, isleY-15))
			r.drop(20, 1.4)
		}},
		{"a fall with one report far under", true, func(r *skyTwinsHard) {
			r.step(isleRim(1, isleY))
			for i := range 30 {
				r.step(isleRim(1, -1000-float32(i)))
			}
		}},
		{"a summon in the fall", false, func(r *skyTwinsHard) {
			r.drop(20, 1.4)
			r.w.UpdatePosition(r.p.ServerID, 5108, isleY, 5745, 0)
			r.drop(40, 1.4) // what its client still says
			r.step(xyz{5108, isleY, 5745})
			r.silent(5 * time.Second)
		}},
		{"a summon in the fall, then no link", false, func(r *skyTwinsHard) {
			r.drop(20, 1.4)
			r.w.UpdatePosition(r.p.ServerID, 5108, isleY, 5745, 0)
			r.silent(5 * time.Second)
		}},
		{"a summon in the fall, while its client loads", false, func(r *skyTwinsHard) {
			r.drop(20, 1.4)
			r.w.UpdatePosition(r.p.ServerID, 5108, isleY, 5745, 0)
			r.ss[0].HoldStateChannels(time.Hour)
			r.drop(3, 1.4)
			r.ss[0].ReleaseStateChannels()
			r.drop(40, 1.4)
		}},
		{"a summon before the fall's first report", false, func(r *skyTwinsHard) {
			r.w.UpdatePosition(r.p.ServerID, 5108, isleY, 5745, 0)
			r.drop(60, 1.4)
		}},
		{"a summon before the fall's first report, while its client loads", false, func(r *skyTwinsHard) {
			r.w.UpdatePosition(r.p.ServerID, 5108, isleY, 5745, 0)
			r.ss[0].HoldStateChannels(time.Hour)
			r.drop(3, 1.4)
			r.ss[0].ReleaseStateChannels()
			r.drop(60, 1.4)
		}},
		{"a new login in the fall, quiet", false, func(r *skyTwinsHard) {
			r.drop(20, 1.4)
			r.w.mu.Lock()
			r.w.handedOverLocked(r.p)
			r.w.mu.Unlock()
			r.silent(5 * time.Second)
		}},
		{"a new login in the fall, and the old client's reports", false, func(r *skyTwinsHard) {
			r.drop(20, 1.4)
			r.w.mu.Lock()
			r.w.handedOverLocked(r.p)
			r.w.mu.Unlock()
			r.drop(60, 1.4)
		}},
		{"a floor lost on steep ground, up to 1.2 under its feet", true, func(r *skyTwinsHard) {
			r.stands(true)
			r.step(isleRim(-2.1, isleY+1.3))
			r.stands(false)
			r.step(isleRim(-1.2, isleY+1.1))
			r.step(isleRim(-0.3, isleY+0.8))
			r.low = isleY + 0.8
			r.sink(40, 1.4)
		}},
		{"a jump down through its floor", true, func(r *skyTwinsHard) {
			r.stands(true)
			r.step(isleRim(-3, isleY))
			r.stands(false)
			r.step(isleRim(-2.4, isleY+0.6))
			r.step(isleRim(-1.6, isleY+0.3))
			r.step(isleRim(-0.8, isleY-0.2))
			r.low = isleY - 0.2
			r.sink(40, 1.4)
		}},
		{"a floor lost after a jump shown late", true, func(r *skyTwinsHard) {
			r.stands(true)
			r.step(isleRim(-4, isleY+0.5))
			r.stands(false)
			r.step(isleRim(-3.2, isleY+0.3))
			r.step(isleRim(-2.4, isleY+0.7)) // the jump, which clears what went before
			r.step(isleRim(-1.6, isleY+0.4))
			r.step(isleRim(-0.8, isleY-0.1)) // through its floor
			r.low = isleY - 0.1
			r.sink(40, 1.4)
		}},
		{"a fall that begins before the pull", true, func(r *skyTwinsHard) {
			r.f.active = false
			r.drop(1, 1.4)
			r.f.active = true
			r.sink(30, 1.4)
		}},
		{"a fall that ends after the raid is won", true, func(r *skyTwinsHard) {
			r.drop(20, 1.4)
			r.f.completed = true
			r.sink(20, 1.4)
		}},
		{"a floor far over where it fell", true, func(r *skyTwinsHard) {
			r.w.SetGround(skyTwinsRoof{})
			r.drop(40, 1.4)
		}},
		{"a way out already taken", false, func(r *skyTwinsHard) {
			r.drop(25, 1.4)
			if why, ok := r.w.DungeonLeave(r.ss[0]); !ok {
				r.t.Fatal(why)
			}
			r.w.mu.Lock()
			if len(r.w.gates.due) != 1 {
				r.t.Errorf("%d travels are due", len(r.w.gates.due))
			}
			r.w.skyTwinsFallsLocked(r.in, r.now.Add(time.Second)) // the next tick's, before it travels
			r.w.gates.due = nil
			r.w.mu.Unlock()
			r.step(r.at)
		}},
		{"a visiting GM's", true, func(r *skyTwinsHard) {
			r.p.raidVisit = r.in.id
			r.drop(40, 1.4)
		}},
		{"a world the server has no ground for", true, func(r *skyTwinsHard) {
			r.w.SetGround(nil)
			r.drop(60, 1.4)
		}},
		{"a fall shorter than the return's time", false, func(r *skyTwinsHard) {
			r.drop(24, 1.4)
			r.step(r.at)
			r.silent(5 * time.Second)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newSkyTwinsHard(t)
			counted := r.f.fell[r.p.CharServerID]
			c.do(r)
			r.alive(counted)
			if len(r.sent) > 0 && !slices.Contains(r.sent, r.landing()) != !c.returned || c.returned != slices.Contains(r.sent, r.landing()) {
				t.Errorf("its client was sent to %v, and a return was wanted: %v", r.sent, c.returned)
			}
			if told := slices.Contains(r.lines, skyTwinsFallLine); told != c.returned {
				t.Errorf("told %q, and a return was wanted: %v", r.lines, c.returned)
			}

			// the same raider's real fall then kills
			r.f.active, r.f.completed, r.p.raidVisit = true, false, 0
			r.w.SetGround(r.g.(Ground))
			r.ss[0].ReleaseStateChannels()
			r.walk, r.mute = nil, false
			r.stand(0, r.at[0], r.at[2])
			for range 5 {
				r.step(r.at)
			}
			r.fell(r.now)
			for i := 0; !r.p.Fallen && i < 40; i++ {
				r.step(isleRim(1, isleY-float32(i)*1.4))
			}
			if f := oneFall(t, r.falls); !r.p.Fallen || f.Cause != CauseFall {
				t.Errorf("a real second fall after it: fallen %v, %+v", r.p.Fallen, f)
			}
		})
	}
}

// A client told late of its return goes on with its first fall for as long as
// it likes: that is one counted fall, and no death.
func TestSkyTwinsLateReportsOfACountedFallNeverKill(t *testing.T) {
	mode := MoveCheck()
	t.Cleanup(func() { SetMoveCheck(mode) })
	for _, mode := range []MoveCheckMode{MoveCheckOff, MoveCheckLog, MoveCheckEnforce} {
		SetMoveCheck(mode)
		r := newSkyTwinsHard(t)
		r.fell(r.now.Add(-time.Hour))
		for i := range 400 {
			r.step(isleRim(1, isleY-float32(i)*1.4))
		}
		if len(r.sent) != 4 || r.p.Fallen || len(r.falls) != 0 { // the return, then every 10 s
			t.Fatalf("%v: sent %d times, fallen %v", mode, len(r.sent), r.p.Fallen)
		}
		for i, to := range r.sent {
			if to != r.landing() || r.when[i].Sub(r.when[0]) != time.Duration(i)*mcResend {
				t.Errorf("%v: sent to %v, %v after its return", mode, to, r.when[i].Sub(r.when[0]))
			}
		}
		if got := r.f.fell[r.p.CharServerID]; !got.Equal(r.when[0]) {
			t.Errorf("%v: its one counted fall ended at %v, not at its return %v", mode, got, r.when[0])
		}
	}
}

// The five minutes run from the end of the last counted fall to the start of
// the next. Each counted fall starts them again, a deadly one too.
func TestSkyTwinsSecondFallTiming(t *testing.T) {
	for _, c := range []struct {
		after time.Duration
		dies  bool
	}{
		{0, true}, {skyTwinsFallAgain - time.Millisecond, true}, {skyTwinsFallAgain, false}, {skyTwinsFallAgain + time.Millisecond, false},
	} {
		r := newSkyTwinsHard(t)
		r.p.Hardcore = false
		r.step(isleRim(1, isleY))
		r.fell(r.now.Add(-c.after))
		for i := range 25 {
			r.step(isleRim(1, isleY-float32(i+1)*1.4))
		}
		if r.p.IsDead() != c.dies || (len(r.sent) == 0) != c.dies {
			t.Errorf("a fall that began %v after the last: dead %v, sent to %v", c.after, r.p.IsDead(), r.sent)
		}
		if got := r.f.fell[r.p.CharServerID]; !got.Equal(r.now) {
			t.Errorf("a fall that began %v after the last: the time runs from %v, not %v", c.after, got, r.now)
		}
	}
}

// A first counted fall warns its raider, a Hardcore one that the next is for
// good. The second is an ordinary death: the raider's aggro goes to the next
// on the list, no creature is blamed, the fight goes on, and no one else's
// falls change. It can be resurrected on the isle.
func TestSkyTwinsSecondFallIsAnOrdinaryDeath(t *testing.T) {
	for _, hardcore := range []bool{false, true} {
		hardcoreOn(t)
		r := newSkyTwinsFall(t, 3, skyTwinsIsle{})
		ch := falls(t, r.w)
		r.ps[0].Hardcore = hardcore
		for i, at := range [][2]float32{{5062, 5758}, {5108, 5790}, {5070, 5750}} {
			r.stand(i, at[0], at[1])
		}
		r.pull()
		r.hate(0, 0, 0, 10_000) // raider 2 is next on Talon's list
		watch := r.watch([2]int{0, 1})
		r.run(6*time.Second, watch)
		p, d := r.ps[0], r.divers[0]
		r.jump(0, 5000, 5780, watch)
		want := skyTwinsFallLine + skyTwinsFallWarning
		if hardcore {
			want += skyTwinsFallForGood
		}
		if n := slices.Index(d.lines, want); n < 0 || len(r.f.fell) != 1 {
			t.Fatalf("Hardcore %v: told %q after its first fall, %d counted", hardcore, d.lines, len(r.f.fell))
		}
		r.run(4*time.Second, watch)
		debt := p.Debt
		d.toX, d.toZ, d.offAt, d.landing = 5000, 5745, time.Time{}, time.Time{}
		for d.offAt.IsZero() {
			r.run(100*time.Millisecond, watch)
		}
		kept := [3]float32{p.X, p.Y, p.Z}
		for i := 0; !p.IsDead() && i < 40; i++ {
			r.run(100*time.Millisecond, nil)
		}
		if !p.IsDead() || !p.respawnPending() || p.Fallen != hardcore || !d.landing.IsZero() || !slices.Contains(d.lines, skyTwinsFallDeath) {
			t.Fatalf("Hardcore %v: after its second fall: dead %v, fallen %v, returned at %v, told %q", hardcore, p.IsDead(), p.Fallen, d.landing, d.lines)
		}
		if !hardcore && p.Debt <= debt {
			t.Errorf("no experience debt from it: %d, then %d", debt, p.Debt)
		}
		if p.deathCause != "" || p.deathBy != "" {
			t.Errorf("its cause %q by %q is left for its next death", p.deathCause, p.deathBy)
		}
		r.run(14*time.Second, r.watch([2]int{2, 1}))
		if at := [3]float32{p.X, p.Y, p.Z}; at != kept || r.w.skyTwinsOffLocked(r.in, at[0], at[1], at[2]) {
			t.Errorf("its body went from %v to %v", kept, at)
		}
		for i := range r.f.bosses {
			if _, listed := r.twin(i).Threats[p.ServerID]; listed {
				t.Errorf("%s still has it on its list", r.twin(i).Name)
			}
		}
		if len(r.f.fell) != 1 || r.ps[1].IsDead() || r.ps[2].IsDead() {
			t.Errorf("another raider's falls changed: %v", r.f.fell)
		}
		if hardcore != (len(ch) == 1) {
			t.Errorf("Hardcore %v, and %d falls were handed to the hook", hardcore, len(ch))
		}

		// another's first fall is still a first
		r.jump(2, 5000, 5745, nil)
		if r.ps[2].IsDead() || len(r.f.fell) != 2 {
			t.Errorf("another raider's first fall: dead %v, %d have fallen", r.ps[2].IsDead(), len(r.f.fell))
		}
	}
}

// Only the twins' reset clears a counted fall: not leaving, a death, or a new
// login.
func TestSkyTwinsOnlyAResetForgetsAFall(t *testing.T) {
	r := newSkyTwinsHard(t)
	r.p.Hardcore = false
	char, counted := r.p.CharServerID, r.f.fell[r.p.CharServerID]
	r.w.mu.Lock()
	r.w.handedOverLocked(r.p)
	r.w.mu.Unlock()
	r.kill(0)
	r.silent(time.Second)
	if why, ok := r.w.DungeonLeave(r.ss[0]); !ok {
		t.Fatal(why)
	}
	r.arrive()
	r.silent(time.Second)
	if got := r.f.fell[char]; !r.f.active || !got.Equal(counted) {
		t.Fatalf("the pull on %v, the fall at %v, want %v", r.f.active, got, counted)
	}
	r.w.mu.Lock()
	r.w.skyTwinsResetLocked(r.in)
	n := len(r.f.fell)
	r.w.mu.Unlock()
	if n != 0 {
		t.Errorf("the reset kept %d falls", n)
	}
}

// A GM's #testmode stops the death, so the fall only returns the GM, and
// nothing of it is left for its next death.
func TestSkyTwinsSecondFallInTestMode(t *testing.T) {
	r := newSkyTwinsHard(t)
	r.p.GMTestMode = true
	r.drop(27, 1.4)
	if r.p.Fallen || r.p.IsDead() || r.p.respawnPending() || len(r.falls) != 0 || len(r.sent) != 1 || r.sent[0] != r.landing() {
		t.Fatalf("in test mode: fallen %v, dead %v, sent to %v", r.p.Fallen, r.p.IsDead(), r.sent)
	}
	if r.p.deathCause != "" || r.p.deathBy != "" {
		t.Errorf("its next death would be by %q", r.p.deathCause)
	}
}

// Wherever the server has moved a raider in a fall, its client is sent there
// 2.5 seconds on and then every ten, while it still reports the fall, never to
// the landing. If that place is itself off the isle, both go to the landing.
// One moved after its return is first sent there when it would be again.
func TestSkyTwinsFallSendsAMovedRaiderToItsPlace(t *testing.T) {
	for _, moved := range []time.Duration{time.Second, 2600 * time.Millisecond} { // in the fall, and after the return
		for k := range 4 {
			off, quiet := k&1 != 0, k&2 != 0
			r := newSkyTwinsHard(t)
			r.fell(r.now.Add(-time.Hour))
			r.drop(int(moved/(100*time.Millisecond)), 1.4)
			r.sent, r.when = nil, nil
			from := r.now
			to := [3]float32{5108, isleY, 5745}
			if off {
				to = [3]float32{5000, isleY, 5600}
			}
			r.w.UpdatePosition(r.p.ServerID, to[0], to[1], to[2], 0)
			if quiet {
				r.step() // its tick sees the move first
			}
			for i := range 320 {
				r.step(isleRim(1, isleY-40-float32(i)))
			}
			want := to
			if off {
				want = r.landing()
			}
			first := skyTwinsFallAfter
			if moved > skyTwinsFallAfter {
				first = mcResend
			}
			for i, at := range r.when {
				if got := at.Sub(from) - first - time.Duration(i)*mcResend; got < -200*time.Millisecond || got > 200*time.Millisecond {
					t.Errorf("moved %v in, off the isle %v: teleport %d came %v after the move", moved, off, i, at.Sub(from))
				}
			}
			if len(r.sent) != 3 || slices.ContainsFunc(r.sent, func(s [3]float32) bool { return s != want }) ||
				[3]float32{r.p.X, r.p.Y, r.p.Z} != want {
				t.Errorf("moved %v in, off the isle %v: its client sent to %v, and the server has it at (%.1f, %.1f, %.1f), want %v", moved, off,
					r.sent, r.p.X, r.p.Y, r.p.Z, want)
			}
			r.step(want)
			if !r.p.twinsFall.sent.IsZero() {
				t.Errorf("moved %v in, off the isle %v: it arrived, and is still waited for", moved, off)
			}
		}
	}
}

// A client that mixes reports of ground into a false fall can't put off its
// return, so it can't hold a twin off.
func TestSkyTwinsFallCannotBePutOff(t *testing.T) {
	for _, c := range []struct {
		name   string
		ground int // ticks of ground between two off the isle, 0 for both in each tick
	}{{"both in each tick", 0}, {"every other tick", 1}, {"one tick in three", 2}} {
		r := newSkyTwinsHard(t)
		off := isleRim(5, isleY)
		start := r.now
		for i := 0; len(r.sent) == 0 && r.now.Sub(start) < 20*time.Second; i++ {
			switch {
			case c.ground == 0:
				r.step(r.at, off)
			case i%(c.ground+1) == 0:
				r.step(off)
			default:
				r.step(r.at)
			}
		}
		if got := r.now.Sub(start); len(r.sent) != 1 || r.sent[0] != r.landing() || got > skyTwinsFallAfter+400*time.Millisecond {
			t.Errorf("%s: after %v it was sent to %v", c.name, got, r.sent)
		}
		r.alive(r.f.fell[r.p.CharServerID])
	}
}

// A twin whose target's fall never ends, as its client never finishes loading,
// gives up after chaseHeld past its leash. A real fall doesn't make it.
func TestSkyTwinsFallHoldsATwinOnlySoLong(t *testing.T) {
	skyTwinsInsideLeash(t)
	r := newSkyTwinsFall(t, 2, skyTwinsIsle{})
	r.pull()
	r.run(12*time.Second, r.watch([2]int{0, 1})) // Bulwark comes to the landing
	r.stand(0, 5105, 5673)
	d := r.divers[0]
	d.toX, d.toZ = 5105, 5620
	for d.offAt.IsZero() {
		r.run(100*time.Millisecond, nil)
	}
	r.ss[0].HoldStateChannels(time.Hour)
	d.gone = true
	r.hate(0, 1_000_000)
	r.hate(1, 1_000_000)
	var first time.Time // Bulwark is held back from here
	for r.f.active && r.now.Sub(d.offAt) < 30*time.Second {
		r.tick()
		if h := r.f.held[1]; first.IsZero() && !h.since.IsZero() {
			first = h.since
		}
	}
	if got := r.now.Sub(first); r.f.active || first.IsZero() || got < chaseHeld || got > chaseHeld+300*time.Millisecond {
		t.Errorf("the pull on %v, %v after a twin was first held back", r.f.active, got)
	}

	var h skyTwinsHeld
	at := r.now
	for range 10 { // real falls, one after another
		for range int(skyTwinsFallAfter / (100 * time.Millisecond)) {
			if at = at.Add(100 * time.Millisecond); h.over(at) {
				t.Fatal("real falls made a twin give up")
			}
		}
		at = at.Add(skyTwinsHeldGap + time.Millisecond)
	}
}

// A step a twin doesn't take after its falling target, off the isle or past
// its leash, leaves all of it as it was.
func TestSkyTwinsFallUndoesAllOfAStep(t *testing.T) {
	skyTwinsInsideLeash(t)
	for k, past := range []string{"the rim", "its leash", "the rim", "its leash"} {
		for _, under := range [][2]bool{{true, false}, {false, true}, {false, false}} {
			r := newSkyTwinsHard(t)
			n, w := r.twin(k/2), r.w
			x, z, to := isleX-isleR+0.3, isleZ, isleX-isleR-20
			if past == "its leash" {
				x, z, to = n.SpawnX-54.8, n.SpawnZ, n.SpawnX-64
				w.SetGround(skyTwinsWide{})
			}
			w.mu.Lock()
			r.p.X, r.p.Z = to, z
			w.SpatialIndex.Update(n.ServerID, n.X, n.Z, x, z)
			n.X, n.Y, n.Z = x, isleY, z
			n.chase = chaseState{on: true, fromX: n.SpawnX, fromY: n.SpawnY, fromZ: n.SpawnZ, last: r.now}
			if past == "the rim" {
				n.chase.fromX, n.chase.fromZ = x, z // its leash is nowhere near
			}
			n.under, n.wasUnder = under[0], under[1]
			_, giveUp := w.skyTwinsChaseFallLocked(n, r.p, r.now.Add(400*time.Millisecond))
			if n.X != x || n.Z != z || n.Y != isleY || n.under != under[0] || n.wasUnder != under[1] || n.moving() || giveUp {
				t.Errorf("%s past %s: at (%.2f, %.2f, %.2f) from (%.2f, %.2f), under %v and %v from %v, moving %v, giving up %v", n.Name, past,
					n.X, n.Y, n.Z, x, z, n.under, n.wasUnder, under, n.moving(), giveUp)
			}
			if r.f.held[k/2].last.IsZero() {
				t.Errorf("%s past %s: it took no step, and isn't held back", n.Name, past)
			}
			w.mu.Unlock()
		}
	}
}

// skyTwinsWide is flat ground with no edge.
type skyTwinsWide struct{ skyTwinsIsle }

func (skyTwinsWide) Support(_ uint8, _, y, _, up, down float32) (float32, bool) {
	return isleY, isleY <= y+up && isleY >= y-down
}

func (g skyTwinsWide) Floor(world uint8, x, y, z float32) (float32, bool) {
	return g.Support(world, x, y, z, floorStepUp, 1e6)
}

// A silent raider killed in its fall is not returned, and neither is one whose
// client is loading until it has. Only a returned raider's own breath still
// hits it, and it stood at the landing for its logout.
func TestSkyTwinsFallLeavesTheSilentDeadAndTheLoading(t *testing.T) {
	r := newSkyTwinsHard(t)
	r.p.Hardcore = false
	counted := r.f.fell[r.p.CharServerID]
	r.drop(22, 1.4)
	r.kill(0)
	r.silent(5 * time.Second)
	if len(r.sent) != 0 || !r.p.IsDead() || slices.Contains(r.lines, skyTwinsFallLine) || !r.p.twinsFall.since.IsZero() ||
		slices.Contains(r.lines, skyTwinsFallDeath) || !r.f.fell[r.p.CharServerID].Equal(counted) {
		t.Errorf("killed in its fall, then silent: sent to %v, %d HP, told %q", r.sent, r.p.HP, r.lines)
	}

	r = newSkyTwinsHard(t)
	r.fell(r.now.Add(-time.Hour))
	r.f.areaCast = &npcCast{npc: r.twin(0), target: r.ps[1].ServerID, lands: r.now.Add(time.Hour)}
	r.drop(10, 1.4)
	r.ss[0].HoldStateChannels(time.Hour)
	r.silent(5 * time.Second)
	if len(r.sent) != 0 {
		t.Fatalf("returned as its client loaded: %v", r.sent)
	}
	r.ss[0].ReleaseStateChannels()
	r.silent(200 * time.Millisecond)
	if len(r.sent) != 1 || r.sent[0] != r.landing() {
		t.Fatalf("its client has loaded, and was sent to %v", r.sent)
	}
	if r.f.areaCast.caught {
		t.Error("its return caught another raider's breath")
	}
	if r.p.StoodX != r.home.X || r.p.StoodZ != r.home.Z || r.p.StoodWorld != 19 {
		t.Errorf("it last stood at (%.1f, %.1f) in world %d, not at the landing", r.p.StoodX, r.p.StoodZ, r.p.StoodWorld)
	}
}

// skyTwinsRoof is the isle, with a floor high over all that is west of it.
type skyTwinsRoof struct{ skyTwinsIsle }

func (g skyTwinsRoof) Support(world uint8, x, y, z, up, down float32) (float32, bool) {
	if h, ok := g.skyTwinsIsle.Support(world, x, y, z, up, down); ok {
		return h, true
	}
	const h = isleY + 60
	return h, x < isleX-isleR && h <= y+up && h >= y-down
}

// skyTwinsNoFloors knows the raid's world, and has no floor in it.
type skyTwinsNoFloors struct{ skyTwinsIsle }

func (skyTwinsNoFloors) Support(uint8, float32, float32, float32, float32, float32) (float32, bool) {
	return 0, false
}

func (skyTwinsNoFloors) Floor(uint8, float32, float32, float32) (float32, bool) { return 0, false }

// What a client that has not heard of a move still does never counts, though a
// report of ground from before it heard came too: a summon's, a move back of
// the movement check's, or a return's of this rule. It can have heard since,
// and be safe. In every mode of the check, however late it hears.
func TestSkyTwinsFallBeforeAMoveIsHeardNeverCounts(t *testing.T) {
	mode := MoveCheck()
	t.Cleanup(func() { SetMoveCheck(mode) })
	for _, mode := range []MoveCheckMode{MoveCheckOff, MoveCheckLog, MoveCheckEnforce} {
		for name, move := range map[string]func(r *skyTwinsHard){
			"a summon 10 away": func(r *skyTwinsHard) { r.w.UpdatePosition(r.p.ServerID, r.at[0]+10, isleY, isleZ, 0) },
			"a summon 60 away": func(r *skyTwinsHard) { r.w.UpdatePosition(r.p.ServerID, r.at[0]+60, isleY, isleZ, 0) },
			"a move back": func(r *skyTwinsHard) {
				if mode != MoveCheckOff { // which has none
					r.w.mu.Lock()
					r.w.moveBackLocked(r.p, r.now)
					r.w.mu.Unlock()
					r.step(r.at) // an old report where it was sent, which is taken for its arrival
				}
			},
			"a return": func(r *skyTwinsHard) {
				r.step(isleRim(0.05, isleY))
				r.silent(skyTwinsFallAfter)
				if len(r.sent) != 1 || r.sent[0] != r.landing() {
					r.t.Fatalf("not returned: %v", r.sent)
				}
			},
		} {
			for _, wait := range []time.Duration{0, mcResend - 500*time.Millisecond} {
				for _, hears := range []int{8, 11, 14, 20, 26} { // reports of the fall before it does
					if name == "a move back" && mode == MoveCheckOff || name == "a return" && wait > 0 {
						continue
					}
					SetMoveCheck(mode)
					r := newSkyTwinsHard(t)
					for range 3 {
						r.step(r.at)
					}
					counted := r.f.fell[r.p.CharServerID]
					move(r)
					for range wait / (100 * time.Millisecond) {
						r.step([3]float32{r.at[0], isleY, isleZ + 0.3})
					}
					r.step([3]float32{r.at[0], isleY, isleZ + 0.5})
					r.drop(hears, 1.4)
					r.silent(4 * time.Second) // it heard, and loads
					if r.p.Fallen || r.p.IsDead() || len(r.falls) != 0 || !r.f.fell[r.p.CharServerID].Equal(counted) {
						t.Errorf("%v, %s, %v of ground and then %d reports of a fall: fallen %v, told %q", mode, name, wait, hears, r.p.Fallen, r.lines)
					}
				}
			}
		}
	}
}

// While the movement check still waits to see a moved client arrive, its falls
// don't count, however long that is. In log mode its old place is taken.
func TestSkyTwinsFallBeforeAnArrivalNeverCounts(t *testing.T) {
	mode := MoveCheck()
	t.Cleanup(func() { SetMoveCheck(mode) })
	SetMoveCheck(MoveCheckLog)
	r := newSkyTwinsHard(t)
	for range 3 {
		r.step(r.at)
	}
	r.w.UpdatePosition(r.p.ServerID, r.at[0]+60, isleY, isleZ, 0)
	for range 2 * mcResend / (100 * time.Millisecond) {
		r.step(r.at)
	}
	r.fell(r.now)
	if !r.p.mv.pending || r.p.X != r.at[0] || r.now.Sub(r.p.skyTwinsMovedAt()) < mcResend {
		t.Fatalf("waited for %v, at %.1f, moved %v ago", r.p.mv.pending, r.p.X, r.now.Sub(r.p.skyTwinsMovedAt()))
	}
	counted := r.now
	r.drop(30, 1.4)
	r.alive(counted)
}

// A client sent to its place again can just have heard of it. The wait goes
// from then, not from the first sending: after a summon in a fall with no
// check, and after the check's move back in its other modes.
func TestSkyTwinsFallWaitsAgainAfterAResend(t *testing.T) {
	mode := MoveCheck()
	t.Cleanup(func() { SetMoveCheck(mode) })
	for _, mode := range []MoveCheckMode{MoveCheckOff, MoveCheckLog, MoveCheckEnforce} {
		SetMoveCheck(mode)
		r := newSkyTwinsHard(t)
		for range 3 {
			r.step(r.at)
		}
		from, to := r.now, r.at
		if mode == MoveCheckOff {
			r.drop(10, 1.4)
			to[2] += 2
			r.w.UpdatePosition(r.p.ServerID, to[0], to[1], to[2], 0)
			r.sent, from = nil, r.now
			r.sink(130, 1) // it doesn't hear until it is sent a second time
		} else {
			r.w.mu.Lock()
			r.w.moveBackLocked(r.p, r.now)
			r.w.mu.Unlock()
			r.sent = nil
			for range 102 { // nor here
				r.step([3]float32{r.at[0] + 6, isleY, r.at[2] + 6})
			}
		}
		if n := len(r.sent); n < 2 || r.sent[n-1] != to || r.now.Sub(from) < mcResend {
			t.Fatalf("%v: sent to %v in %v, want %v again", mode, r.sent, r.now.Sub(from), to)
		}
		r.step(to)
		r.fell(r.now)
		counted := r.now
		r.drop(30, 1.4)
		r.alive(counted)
	}
}

// Only what is recent, or still to be seen, holds off the count: 10 seconds
// after a summon or a move back a real fall counts, and so does one right
// after its raider was seen back at the landing.
func TestSkyTwinsFallCountsAgainAfterAMove(t *testing.T) {
	mode := MoveCheck()
	t.Cleanup(func() { SetMoveCheck(mode) })
	for _, mode := range []MoveCheckMode{MoveCheckOff, MoveCheckLog, MoveCheckEnforce} {
		for _, c := range []struct {
			name string
			wait time.Duration
			dies bool
			move func(r *skyTwinsHard)
		}{
			{"a summon, under 10 s", mcResend - 200*time.Millisecond, false, func(r *skyTwinsHard) {
				r.w.UpdatePosition(r.p.ServerID, r.at[0], isleY, r.at[2]+2, 0)
			}},
			{"a summon, 10 s on", mcResend, true, func(r *skyTwinsHard) {
				r.w.UpdatePosition(r.p.ServerID, r.at[0], isleY, r.at[2]+2, 0)
			}},
			{"a summon in a fall, under 10 s", mcResend - 400*time.Millisecond, false, func(r *skyTwinsHard) {
				r.drop(10, 1.4)
				r.w.UpdatePosition(r.p.ServerID, r.at[0], isleY, r.at[2]+2, 0)
				r.step() // which its tick alone sees
			}},
			{"a summon in a fall, 10 s on", mcResend + 200*time.Millisecond, true, func(r *skyTwinsHard) {
				r.drop(10, 1.4)
				r.w.UpdatePosition(r.p.ServerID, r.at[0], isleY, r.at[2]+2, 0)
				r.step()
			}},
			{"a return, seen at the landing", 0, true, func(r *skyTwinsHard) {
				r.step(isleRim(0.05, isleY))
				r.silent(skyTwinsFallAfter)
				r.step(r.landing())
				// then at once at the rim, as if it ran there
				r.w.mu.Lock()
				r.w.putAtLocked(r.p, 19, r.at[0], r.at[1], r.at[2])
				r.p.twinsFall.at = r.at
				r.p.mv.x, r.p.mv.y, r.p.mv.z = r.at[0], r.at[1], r.at[2]
				r.w.mu.Unlock()
			}},
		} {
			SetMoveCheck(mode)
			r := newSkyTwinsHard(t)
			for range 3 {
				r.step(r.at)
			}
			c.move(r)
			place := [3]float32{r.p.X, r.p.Y, r.p.Z}
			r.step(place)
			for range c.wait / (100 * time.Millisecond) {
				r.step(place)
			}
			r.fell(r.now)
			r.drop(30, 1.4)
			if r.p.Fallen != c.dies {
				t.Errorf("%v, %s: fallen %v, told %q", mode, c.name, r.p.Fallen, r.lines)
			}
		}
	}
}

// However a raider leaves the isle of its own accord, its fall counts: a run,
// a jump, or a drop off something higher, and though its first report off the
// isle still says it stands.
func TestSkyTwinsFallCountsHoweverItBegins(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(r *skyTwinsHard)
	}{
		{"a run", func(r *skyTwinsHard) {
			r.stands(true)
			for i := range 4 {
				r.step(isleRim(float32(i)*0.88-3.1, isleY))
			}
		}},
		{"a run, whose first report off the isle says it stands", func(r *skyTwinsHard) {
			r.stands(true)
			for i := range 4 {
				r.step(isleRim(float32(i)*0.88-3.1, isleY))
			}
			r.sink(1, 0.1)
		}},
		{"a jump", func(r *skyTwinsHard) {
			r.stands(true)
			r.step(isleRim(-3, isleY))
			r.stands(false)
			for i, up := range []float32{0.3, 0.7, 0.9, 0.6, 0.2} { // and down over the edge
				r.step(isleRim(float32(i)*0.6-2.5, isleY+up))
			}
		}},
		{"a jump at the edge", func(r *skyTwinsHard) {
			r.stands(true)
			r.step(isleRim(-0.5, isleY))
			r.stands(false)
			r.step(isleRim(-0.1, isleY+0.1))
		}},
		{"a run up to the edge, then a jump", func(r *skyTwinsHard) {
			r.stands(false) // a jump before, which landed
			r.step(isleRim(-3, isleY+0.5))
			r.stands(true)
			r.step(isleRim(-2, isleY))
			r.stands(false)
			r.step(isleRim(-1, isleY+0.6))
		}},
		{"a jump after a run downhill", func(r *skyTwinsHard) {
			r.stands(true)
			r.step(isleRim(-3, isleY+0.5))
			r.stands(false)
			r.step(isleRim(-2.2, isleY+0.3)) // lower, with a floor at its feet
			r.step(isleRim(-1.4, isleY+0.8)) // and its rise
			r.step(isleRim(-0.6, isleY+0.9))
		}},
		{"a jump after a run downhill, whose rise is first seen off the isle", func(r *skyTwinsHard) {
			r.stands(true)
			r.step(isleRim(-1.2, isleY+0.5))
			r.stands(false)
			r.step(isleRim(-0.4, isleY+0.3))
			r.step(isleRim(0.4, isleY+0.8))
			r.low = isleY + 0.8
		}},
		{"a run, after a floor lost and found again", func(r *skyTwinsHard) {
			r.stands(false)
			r.step(isleRim(-3, isleY-0.1))
			r.stands(true)
			r.step(isleRim(-2, isleY))
			r.step(isleRim(-1, isleY))
		}},
		{"a drop off something higher", func(r *skyTwinsHard) {
			r.stands(true)
			r.step(isleRim(-3, isleY+3))
			r.stands(false)
			r.step(isleRim(-2, isleY+2.9))
			r.step(isleRim(-1, isleY+2.4))
			r.low = isleY + 2.4
		}},
	} {
		r := newSkyTwinsHard(t)
		r.low = isleY
		c.do(r)
		r.walk = new(uint32)
		r.sink(30, 1.4)
		if f := r.p.Fallen; !f {
			t.Errorf("%s: its fall didn't count: %q", c.name, r.lines)
		}
	}
}

// Where the ground has no floor at the landing, the rule goes by height alone:
// raiders walk on as reported, no one is held at the landing, one below the
// isle is still returned, and nothing counts.
func TestSkyTwinsFallWithNoFloorAtTheLanding(t *testing.T) {
	mode := MoveCheck()
	t.Cleanup(func() { SetMoveCheck(mode) })
	for _, mode := range []MoveCheckMode{MoveCheckOff, MoveCheckLog} {
		SetMoveCheck(mode)
		r := newSkyTwinsHard(t)
		counted := r.f.fell[r.p.CharServerID]
		r.w.SetGround(skyTwinsNoFloors{})
		for i := range 60 {
			r.step([3]float32{r.at[0] + float32(i)/2, isleY, isleZ})
		}
		if len(r.sent) != 0 || r.p.X != r.at[0]+29.5 {
			t.Errorf("%v: walking, it is at %.1f and was sent to %v", mode, r.p.X, r.sent)
		}
		for i := range 30 {
			r.step([3]float32{r.at[0] + 29.5, isleY - 16 - float32(i), isleZ})
		}
		if len(r.sent) != 1 || r.sent[0] != r.landing() {
			t.Errorf("%v: below the isle, it was sent to %v", mode, r.sent)
		}
		r.alive(counted)
	}
}

// A return not yet heard leaves the movement check to drop the rest, but for a
// check that is off: an old report of ground begins no second fall.
func TestSkyTwinsFallReturnUnheardBeginsNoOther(t *testing.T) {
	mode := MoveCheck()
	t.Cleanup(func() { SetMoveCheck(mode) })
	for _, mode := range []MoveCheckMode{MoveCheckLog, MoveCheckEnforce} {
		SetMoveCheck(mode)
		r := newSkyTwinsHard(t)
		r.step(isleRim(0.05, isleY))
		r.silent(skyTwinsFallAfter)
		for range 3 {
			r.step(r.at)
		}
		r.drop(40, 1.4)
		if len(r.sent) != 1 || !r.p.twinsFall.since.IsZero() || [3]float32{r.p.X, r.p.Y, r.p.Z} != r.landing() {
			t.Errorf("%v: sent to %v, falling since %v, at (%.1f, %.1f, %.1f)", mode, r.sent, r.p.twinsFall.since, r.p.X, r.p.Y, r.p.Z)
		}
	}
}

// The primary hit reaches the marked target after a change in height. The
// twin still needs to be eligible to rampage at impact.
func TestSkyTwinsRampageChecksItsTwinAndTarget(t *testing.T) {
	for name, change := range map[string]func(n *NPC, p *Player){
		"on its twin's level":      nil,
		"a target far over it":     func(n *NPC, p *Player) { p.Y = n.Y + routeLevel + 12 },
		"a twin that is a pet":     func(n *NPC, p *Player) { n.Owner = p.ServerID },
		"a twin of no template":    func(n *NPC, _ *Player) { n.tmpl = nil },
		"a template of no rampage": func(n *NPC, _ *Player) { n.tmpl.areaRampage = nil },
	} {
		r := newSkyTwins(t, 1)
		in := enterSkyTwins(t, r, 0)
		w, f, p := r.w, in.skyTwins, r.ps[0]
		w.mu.Lock()
		n := w.skyTwinLocked(f, 0)
		n.tmpl.areaRampage = &database.TemplateAbility{Kind: database.AbilityRampage, Radius: 10, DamagePct: 100}
		skyTwinsStep(w, p, n.X, n.Y, n.Z+3)
		w.updateAggro(n, p.ServerID, 10)
		p.HP, p.MaxHP = skyTwinsTestHP, skyTwinsTestHP
		lands := r.now.Add(skyTwinsRampageWarn)
		w.skyTwinsRampageWarnLocked(n, p.ServerID, r.now, lands)
		if change != nil {
			change(n, p)
		}
		w.skyTwinsRampageStepLocked(f, lands)
		wantHit := name == "on its twin's level" || name == "a target far over it"
		if hit := p.HP < skyTwinsTestHP; hit != wantHit || f.rampage != 0 {
			t.Errorf("%s: hit %v, still on its way %d", name, hit, f.rampage)
		}
		w.mu.Unlock()
	}
}
