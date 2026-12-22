package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/session"
)

// lavaEnv is lava where x < 200 up to y 10.3, nothing elsewhere.
type lavaEnv struct{}

func (lavaEnv) Flags(world uint8, x, y, z float32) (uint32, bool) {
	if x < 200 && y < 10.3 {
		return envLava, true
	}
	return 0, true
}

// The lava (petition 2281): with a rule, a player with its feet in it is burnt at once, not
// again before the tick, again at it; out of it, a GM, the dead, and with no rule (the
// default, the control) nothing; a death of it is a death.
func TestLavaBurnsAPlayerInIt(t *testing.T) {
	burnt := func(c *caster, at time.Duration) int {
		c.w.mu.Lock()
		defer c.w.mu.Unlock()
		before := c.p.HP
		c.w.TickCount = 0
		c.w.lavaSystem(c.at(at))
		return before - c.p.HP
	}
	rig := func(r LavaRule) *caster {
		c := newCaster(t)
		c.w.SetEnv(lavaEnv{})
		c.w.SetLava(r)
		c.p.HP, c.p.MaxHP = 1000, 1000
		c.p.X, c.p.Y, c.p.Z = 100, 10, 100
		return c
	}
	rule := LavaRule{PctMaxHP: 10, Every: 3 * time.Second}

	c := rig(rule)
	if n := burnt(c, 0); n != c.p.MaxHPNow()/10 {
		t.Fatalf("at once: %d, want %d", n, c.p.MaxHPNow()/10)
	}
	if n := burnt(c, 2900*time.Millisecond); n != 0 {
		t.Fatalf("before the tick: %d", n)
	}
	if n := burnt(c, 3*time.Second); n == 0 {
		t.Fatal("not again at the tick")
	}
	c.p.X = 300 // out of it
	if n := burnt(c, 6*time.Second); n != 0 {
		t.Fatalf("out of it: %d", n)
	}
	c.p.X = 100 // back in, 3.5 s after the last burn: at once
	if n := burnt(c, 6500*time.Millisecond); n == 0 {
		t.Fatal("not at once on stepping in again")
	}
	c.p.X = 300 // out and back in within the 3 s: no sooner
	burnt(c, 7*time.Second)
	c.p.X = 100
	if n := burnt(c, 8*time.Second); n != 0 {
		t.Fatalf("burnt %d again 1.5 s after the last", n)
	}
	c.p.HP = 5 // a death of it
	burnt(c, 10*time.Second)
	if c.p.HP != 0 || !c.p.IsDead() {
		t.Fatalf("HP %d, dead %v", c.p.HP, c.p.IsDead())
	}
	if n := burnt(c, 20*time.Second); n != 0 {
		t.Fatalf("the dead burnt %d", n)
	}

	g := rig(rule)
	g.p.GM = true
	if n := burnt(g, 0); n != 0 {
		t.Fatalf("a GM burnt %d", n)
	}
	off := rig(LavaRule{})
	if n := burnt(off, 0); n != 0 || off.w.Lava().On() {
		t.Fatalf("the control, no rule: burnt %d", n)
	}
	flat := rig(LavaRule{Flat: 50, FireResist: true})
	if n := burnt(flat, 0); n < 1 || n > 50 {
		t.Fatalf("flat 50 with fire resist: %d", n)
	}
	over := rig(rule)
	over.p.Y = 11 // over the lava, not in it
	if n := burnt(over, 0); n != 0 {
		t.Fatalf("over it: %d", n)
	}
}

func TestLavaOnMovement(t *testing.T) {
	for _, reenter := range []bool{false, true} {
		name := "continuous exposure"
		if reenter {
			name = "quick reentry"
		}
		t.Run(name, func(t *testing.T) {
			c := newCaster(t)
			c.w.SetEnv(lavaEnv{})
			c.w.SetLava(LavaRule{PctMaxHP: 49})
			c.p.HP, c.p.MaxHP = 1000, 1000
			c.p.X = 200.25
			c.w.TickCount = 1 // between environment scans
			move := func(x float32, elapsed time.Duration) {
				c.w.ApplyClientUpdate(c.p.ServerID, ClientUpdate{X: x, Y: c.p.Y, Z: c.p.Z, At: c.at(elapsed)})
			}
			wantHP := func(want int, when string) {
				t.Helper()
				if c.p.HP != want {
					t.Fatalf("%s: HP %d, want %d", when, c.p.HP, want)
				}
			}

			move(199.75, 0)
			wantHP(510, "on entry")
			move(199.5, 100*time.Millisecond)
			wantHP(510, "moving within lava")

			var lastBurn time.Duration
			if reenter {
				move(200.25, 200*time.Millisecond)
				wantHP(510, "on exit")
				move(199.75, 300*time.Millisecond)
				wantHP(510, "on reentry")
				lastBurn = lavaEveryDefault
				c.w.lavaSystem(c.at(lastBurn))
				wantHP(20, "at the next burn")
			} else {
				c.w.lavaSystem(c.at(lavaEveryDefault - time.Millisecond))
				wantHP(510, "before second tick")
				c.w.lavaSystem(c.at(lavaEveryDefault))
				wantHP(20, "after second tick")
				lastBurn = lavaEveryDefault
			}
			c.w.lavaSystem(c.at(lastBurn + lavaEveryDefault))
			wantHP(0, "after third burn")
			if !c.p.IsDead() {
				t.Fatal("the third burn did not kill the player")
			}
		})
	}
}

// A player who died in the lava has its hit points back a moment before it is moved to its
// bind point: the lava it still stands in does not take them again (petition 4779).
func TestLavaLetsARespawnBeMovedFirst(t *testing.T) {
	f := newDeathFixture(t)
	f.w.SetEnv(lavaEnv{})
	f.w.SetLava(LavaRule{PctMaxHP: 50, Every: 3 * time.Second})
	f.p.X, f.p.Y = 100, 10 // in it
	moved := 0
	f.w.OnPlayerRespawn(func(_ *session.Session, p *Player) {
		moved++
		if p.HP <= 0 || p.respawnPending() {
			t.Errorf("dead again before it was moved: HP %d", p.HP)
		}
	})
	f.kill(t)
	f.w.TickCount = hazardEvery - 1 // the lava's own look comes on this tick
	f.w.Tick(f.t0.Add(PlayerRespawnDelay))
	if moved != 1 {
		t.Fatalf("moved %d times, want once", moved)
	}
	// left there, the lava burns it again once the moment is over
	f.w.TickCount = hazardEvery - 1
	f.w.Tick(f.t0.Add(PlayerRespawnDelay + roseHold + 100*time.Millisecond))
	if f.p.HP > 0 && f.p.lavaNext.IsZero() {
		t.Error("the lava never burns it again")
	}
}

// A rez or a way back after a death in the lava leads to the dry ground the player last stood
// on, not into the lava; a hop at the lava's top is no dry ground, and a death elsewhere keeps
// its own place (petition 4779).
func TestTheWayBackIsClearOfTheLava(t *testing.T) {
	c := newCaster(t)
	c.w.SetEnv(lavaEnv{})
	c.w.SetLava(LavaRule{PctMaxHP: 60, Every: 3 * time.Second})
	c.p.HP, c.p.MaxHP = 1000, 1000
	c.p.Y = 10
	move := func(x, y float32, at time.Duration) {
		c.w.ApplyClientUpdate(c.p.ServerID, ClientUpdate{X: x, Y: y, Z: c.p.Z, At: c.at(at)})
	}
	c.p.X = 200.6
	move(200.5, 10, 0)                    // dry
	move(199.9, 10, 100*time.Millisecond) // in: burnt
	move(199.8, 11, 200*time.Millisecond) // a hop over it
	move(199.7, 10, 3100*time.Millisecond) // in again, at the next burn: dead
	if !c.p.IsDead() {
		t.Fatalf("not dead: HP %d", c.p.HP)
	}
	if c.p.Rez.X != 200.5 || c.p.Rez.Y != 10 {
		t.Errorf("brought back to (%.1f, %.1f), want the dry ground (200.5, 10)", c.p.Rez.X, c.p.Rez.Y)
	}
	d := newCaster(t)
	d.w.SetEnv(lavaEnv{})
	d.p.X, d.p.Y = 300, 10
	d.w.mu.Lock()
	d.p.dry = dryGround{known: true, world: d.p.World, instance: d.p.Instance, x: 250, y: 10}
	d.p.HP = 0
	d.w.playerDiedLocked(nil, d.p, d.at(0))
	d.w.mu.Unlock()
	if d.p.Rez.X != 300 {
		t.Errorf("a death on dry ground brought back to x %.1f, want its own place", d.p.Rez.X)
	}
}

// A GM is spared but in #testmode: there the lava burns it as anyone, 49% of its most hit
// points on entry and at each tick, stepping out and in again no sooner, and the burn that
// would kill leaves 1 HP. Test mode off, or flying, it is spared again.
func TestLavaBurnsAGMInTestMode(t *testing.T) {
	c := newCaster(t)
	c.w.SetEnv(lavaEnv{})
	c.w.SetLava(LavaRule{PctMaxHP: 49})
	c.p.HP, c.p.MaxHP = 1000, 1000
	c.p.X, c.p.GM = 200.25, true
	c.w.TickCount = 1 // between environment scans
	step := func(x float32, at time.Duration, want int, when string) {
		t.Helper()
		c.w.ApplyClientUpdate(c.p.ServerID, ClientUpdate{X: x, Y: c.p.Y, Z: c.p.Z, At: c.at(at)})
		if c.p.HP != want {
			t.Fatalf("%s: HP %d, want %d", when, c.p.HP, want)
		}
	}
	step(199.75, 0, 1000, "a GM, test mode off")
	step(200.25, 100*time.Millisecond, 1000, "out")
	if on, ok := c.w.ToggleGMTestMode(c.p.ServerID); !on || !ok {
		t.Fatal("test mode did not go on")
	}
	step(199.75, 200*time.Millisecond, 510, "test mode, on entry")
	step(200.25, 300*time.Millisecond, 510, "stepping out")
	step(199.75, 400*time.Millisecond, 510, "straight back in")
	step(199.5, 3200*time.Millisecond, 20, "the second tick")
	step(199.25, 6200*time.Millisecond, 1, "the third, no death")
	if c.p.IsDead() {
		t.Fatal("a GM in test mode died")
	}
	c.p.HP = 1000
	c.p.Flying = true
	step(199.5, 9200*time.Millisecond, 1000, "flying")
	c.p.Flying = false
	c.w.ToggleGMTestMode(c.p.ServerID)
	step(199.75, 12200*time.Millisecond, 1000, "test mode off again")
}
