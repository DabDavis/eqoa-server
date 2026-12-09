package entity

import (
	"strings"
	"testing"
	"time"
)

// A speed hack that speeds the client program's own clock (OpenSpeedy,
// Cheat Engine's speed hack, an emulator's turbo): the client's walk steps
// as it always does on its clock, and it reports each 101.7 ms of that
// clock, so on the server's clock its reports come `factor` times as often,
// each one an honest step of the run further on. Heirloom, 2026-12-09: a
// client reported a step of 0.9-1.1 every 30-70 ms, 26-35 a second, at the
// run speed of 8.83.

// mcClient is the hacked client's own walk: where it is, and the move backs
// it has heard (a client that is moved back reports from there next, as the
// teleport puts it).
type mcClient struct {
	x, z  float32
	fixes int
}

// hackedRun runs the client west for secs seconds of the server's clock with
// its clock factor times as fast; it returns the reports not taken.
func (r *mcRig) hackedRun(c *mcClient, factor float64, secs float64) int {
	step := RunSpeed * float32(0.1017)
	every := time.Duration(float64(101700*time.Microsecond) / factor)
	missed := 0
	for end := r.now.Add(time.Duration(secs * float64(time.Second))); r.now.Before(end); {
		if n := len(r.p.mv.fixes); n > c.fixes && r.p.mv.pending {
			// the move back's teleport: the client is where it was put
			c.fixes = n
			c.x, c.z = r.p.mv.pendX, r.p.mv.pendZ
		} else {
			c.x -= step
		}
		r.now = r.now.Add(every)
		r.w.ApplyClientUpdate(r.p.ServerID, ClientUpdate{X: c.x, Y: 0, Z: c.z, World: r.p.World, HasWorld: true, At: r.now})
		if r.p.X != c.x || r.p.Z != c.z {
			missed++
		}
	}
	return missed
}

// honestRun is the same client at the right speed: a report each 101.7 ms.
func (r *mcRig) honestRun(c *mcClient, secs float64) int {
	return r.hackedRun(c, 1, secs)
}

func TestMoveCheckSpeedModeHoldsAFastClock(t *testing.T) {
	// the control: an honest run in speed mode is taken whole
	r := newMCRig(t, MoveCheckSpeed, 0, 0, 0)
	c := &mcClient{}
	if n := r.honestRun(c, 10); n != 0 {
		t.Fatalf("an honest run: %d reports not taken (%s)", n, r.p.mv.why)
	}
	if len(r.p.mv.fixes) != 0 {
		t.Fatalf("an honest run moved back %d times", len(r.p.mv.fixes))
	}

	// the control: log mode takes the hacked run whole (what Heirloom did)
	r = newMCRig(t, MoveCheckLog, 0, 0, 0)
	c = &mcClient{}
	if n := r.hackedRun(c, 3, 10); n != 0 {
		t.Fatalf("log mode refused %d reports", n)
	}
	if r.p.X > -200 {
		t.Fatalf("the hacked client ran only to x %.1f in log mode", r.p.X)
	}

	// speed mode: the server's player never runs past its speed, and the
	// client is moved back to where it may be
	r = newMCRig(t, MoveCheckSpeed, 0, 0, 0)
	c = &mcClient{}
	start := r.now
	r.hackedRun(c, 3, 10)
	most := RunSpeed*mcSlack*float32(r.now.Sub(start).Seconds()) + mcBurst + RunSpeed*mcSlack + mcDiverge
	if -r.p.X > most {
		t.Errorf("the server has the hacked player at x %.1f, past the %.1f its speed reaches", r.p.X, -most)
	}
	if len(r.p.mv.fixes) == 0 {
		t.Error("the hacked client was never moved back")
	}
	// the hack gains nothing: the server's player went no further than an
	// honest runner would have
	if honest := RunSpeed * mcSlack * 10; -r.p.X > honest+mcBurst+RunSpeed*mcSlack {
		t.Errorf("the hacked run went %.1f, an honest one %.1f", -r.p.X, honest)
	}
	// and enforce holds it the same
	r = newMCRig(t, MoveCheckEnforce, 0, 0, 0)
	c = &mcClient{}
	r.hackedRun(c, 3, 10)
	if -r.p.X > most || len(r.p.mv.fixes) == 0 {
		t.Errorf("enforce: x %.1f, moved back %d times", r.p.X, len(r.p.mv.fixes))
	}
}

// Speed mode holds the speed alone: what the other rules find (the air, a
// wall) is logged and taken, as in log mode.
func TestMoveCheckSpeedModeLogsTheOtherRules(t *testing.T) {
	r := newMCRig(t, MoveCheckSpeed, 0, 0, 0)
	r.walk(10, 0, RunSpeed, flat)
	if !r.report(10.5, 8, 0, 100) || !r.report(11, 8.1, 0, 100) {
		t.Fatalf("speed mode refused a hover (%s)", r.p.mv.why)
	}
	r = newMCRig(t, MoveCheckSpeed, 95, 0, 0)
	r.walk(99.5, 0, RunSpeed, flat)
	if !r.report(100.5, 0, 0, 100) {
		t.Fatalf("speed mode refused a step through a wall (%s)", r.p.mv.why)
	}
	if len(r.p.mv.fixes) != 0 || r.p.mv.pending {
		t.Error("speed mode moved the client for a fault but the speed")
	}
}

// A report too fast and in the air besides (a hacked run's jump): speed mode
// holds its speed all the same; log mode took it.
func TestMoveCheckSpeedModeHoldsAFastReportInTheAir(t *testing.T) {
	r := newMCRig(t, MoveCheckSpeed, 0, 0, 0)
	r.walk(-10, 0, RunSpeed, flat)
	if r.report(-70, 5, 0, 100) {
		t.Fatal("a report 60 on and 5 up in a tenth of a second was taken")
	}
	if r.p.X < -40 {
		t.Errorf("the server has it at x %.1f", r.p.X)
	}
	if !r.p.mv.pending || len(r.p.mv.fixes) != 1 {
		t.Errorf("not moved back: pending %v, fixes %d", r.p.mv.pending, len(r.p.mv.fixes))
	}
}

// A stalled link (Heirloom 2026-12-09: "too fast: 82.1 in 9.67 s, 69.0
// allowed"): a run at the player's speed through a silence of 9.7 s is
// taken, in one report and in a bunch, as the snapback takes it; a run past
// it is still held.
func TestMoveCheckSpeedModeTakesARunThroughASilence(t *testing.T) {
	r := newMCRig(t, MoveCheckSpeed, 0, 0, 0)
	r.walk(-20, 0, RunSpeed, flat)
	if !r.report(-100, 0, 0, 9700) {
		t.Fatalf("a run of 80 through a 9.7 s silence was not taken (%s)", r.p.mv.why)
	}
	// a browser's bunch: the silence's reports buffered, all at once
	r = newMCRig(t, MoveCheckSpeed, 0, 0, 0)
	r.walk(-20, 0, RunSpeed, flat)
	r.now = r.now.Add(9700 * time.Millisecond)
	x := float32(-20)
	for i := 0; i < 95; i++ {
		x -= RunSpeed * 0.1017
		if !r.report(x, 0, 0, 0) {
			t.Fatalf("bunch report %d (x %.1f) of a run through the silence not taken (%s)", i, x, r.p.mv.why)
		}
	}
	if len(r.p.mv.fixes) != 0 {
		t.Errorf("moved back %d times", len(r.p.mv.fixes))
	}
	// past its speed through the same silence: not taken
	r = newMCRig(t, MoveCheckSpeed, 0, 0, 0)
	r.walk(-20, 0, RunSpeed, flat)
	if r.report(-320, 0, 0, 9700) {
		t.Fatal("a run of 300 through a 9.7 s silence was taken")
	}
}

// The client's clock: a hacked client's reports, three times as many as its
// clock allows, are logged and summed up for #movecheck; an honest client's,
// a stalled link's bunch among them, are not.
func TestMoveCheckClockRateCatchesAFastClock(t *testing.T) {
	r := newMCRig(t, MoveCheckLog, 0, 0, 0)
	c := &mcClient{}
	r.hackedRun(c, 3, 25)
	if r.p.mv.clockAt.IsZero() {
		t.Fatal("a clock three times as fast was not noticed")
	}
	if f := r.p.mv.clockFast; f < 2.5 || f > 3.5 {
		t.Errorf("the clock ran %.2f times as fast, want about 3", f)
	}
	sum := strings.Join(r.w.MoveCheckSummary(r.now), "\n")
	if !strings.Contains(sum, "clock ran 3.") {
		t.Errorf("#movecheck's summary: %q", sum)
	}

	// the controls: an honest client, on a fast display (a report as soon
	// as each 101.7 ms is up) or with a stalled link's bunches
	r = newMCRig(t, MoveCheckSpeed, 0, 0, 0)
	c = &mcClient{}
	r.honestRun(c, 30)
	for round := 0; round < 3; round++ {
		// a 2.5 s stall (no snapback), its 25 reports at once
		r.now = r.now.Add(2500 * time.Millisecond)
		for i := 0; i < 25; i++ {
			c.x -= RunSpeed * 0.1017
			r.report(c.x, 0, c.z, 0)
		}
		r.honestRun(c, 8)
		// a 20 s silence (a dropped link), its 200 reports at once
		r.now = r.now.Add(20 * time.Second)
		for i := 0; i < 200; i++ {
			c.x -= RunSpeed * 0.1017
			r.report(c.x, 0, c.z, 0)
		}
		r.honestRun(c, 25)
	}
	if !r.p.mv.clockAt.IsZero() {
		t.Errorf("an honest client's clock was said to run %.2f times as fast", r.p.mv.clockFast)
	}
	if len(r.p.mv.fixes) != 0 {
		t.Errorf("the honest client was moved back %d times (%s)", len(r.p.mv.fixes), r.p.mv.why)
	}
}

// A GM's /speed (#speed 1-10, gmscale.go) is the server's own speed: speed
// mode lets a GM run at it (its reports at the client's own cadence, each a
// longer step) and never calls its clock fast. Given back with /speed 1, the
// speed is held again once the given speed's hold (mcSpeedHeld) is over.
func TestMoveCheckSpeedModeLetsAGMsSpeedRun(t *testing.T) {
	for _, factor := range []float32{2, 5, 10} {
		r := newMCRig(t, MoveCheckSpeed, 0, 0, 0)
		speed := r.p.SetGMSpeed(factor)
		x := float32(0)
		for i := 0; i < 250; i++ { // 25 s west
			x -= speed * 0.1017
			r.now = r.now.Add(101700 * time.Microsecond)
			r.w.ApplyClientUpdate(r.p.ServerID, ClientUpdate{X: x, Y: 0, Z: 0, World: r.p.World, HasWorld: true, At: r.now})
			if r.p.X != x {
				t.Fatalf("/speed %g: report %d at x %.1f not taken (%s)", factor, i, x, r.p.mv.why)
			}
		}
		if len(r.p.mv.fixes) != 0 || !r.p.mv.clockAt.IsZero() {
			t.Fatalf("/speed %g: moved back %d times, clock said %.2f", factor, len(r.p.mv.fixes), r.p.mv.clockFast)
		}
	}
	// /speed 1 again, and the client goes on at 5 times: held once the hold is over
	r := newMCRig(t, MoveCheckSpeed, 0, 0, 0)
	fast := r.p.SetGMSpeed(5)
	x := float32(0)
	for i := 0; i < 20; i++ {
		x -= fast * 0.1017
		r.report(x, 0, 0, 102)
	}
	r.p.SetGMSpeed(1)
	for i := 0; i < 100; i++ { // 10 s
		x -= fast * 0.1017
		r.report(x, 0, 0, 102)
	}
	if len(r.p.mv.fixes) == 0 {
		t.Error("five times the run after /speed 1: never moved back")
	}
}

func TestMoveCheckSpeedModeWord(t *testing.T) {
	m, err := ParseMoveCheckMode(" Speed ")
	if err != nil || m != MoveCheckSpeed || m.String() != "speed" {
		t.Fatalf("speed: %v, %v", m, err)
	}
	for _, w := range []string{"off", "log", "enforce"} {
		if m, err := ParseMoveCheckMode(w); err != nil || m.String() != w {
			t.Errorf("%s: %v, %v", w, m, err)
		}
	}
}
