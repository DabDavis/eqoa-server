package entity

import (
	"testing"
	"time"
)

func TestIcetombCompletionClosedSealsInMovementPath(t *testing.T) {
	r, in, _ := icetombRaidRig(t, 1)
	w, player := r.w, r.ps[0]
	player.Speed = 6
	mode := MoveCheck()
	t.Cleanup(func() { SetMoveCheck(mode) })
	type approach struct {
		name      string
		from, to  [3]float32
		animation byte
	}
	west := approach{"west floor", [3]float32{8837, 62.906, 4030.5}, [3]float32{8827, 62.906, 4030.5}, 1}
	east := approach{"east floor", [3]float32{8997, 62.906, 4030.5}, [3]float32{9007, 62.906, 4030.5}, 1}
	ramp := approach{"ramp shoulder", [3]float32{8922, 55.906, 4038}, [3]float32{8922, 52.156, 4051}, 1}
	jump := approach{"west jump", [3]float32{8837, 69.75, 4030.5}, [3]float32{8827, 70, 4030.5}, 4}
	reconnect := approach{"west doorway relog", [3]float32{8832, 62.906, 4030.5}, west.to, 1}
	now := r.now
	walk := func(a approach, interval time.Duration, steps int) bool {
		w.putAtLocked(player, 20, a.from[0], a.from[1], a.from[2])
		player.door, player.mv = doorWatch{}, moveState{}
		for i := 0; i <= steps; i++ {
			f := float32(i) / float32(steps)
			now = now.Add(interval)
			w.ApplyClientUpdate(player.ServerID, ClientUpdate{World: 20, HasWorld: true, At: now, Animation: a.animation,
				X: a.from[0] + (a.to[0]-a.from[0])*f, Y: a.from[1] + (a.to[1]-a.from[1])*f, Z: a.from[2] + (a.to[2]-a.from[2])*f})
		}
		return [3]float32{player.X, player.Y, player.Z} == a.to
	}
	for _, m := range []MoveCheckMode{MoveCheckOff, MoveCheckLog, MoveCheckSpeed} {
		SetMoveCheck(m)
		for _, a := range []approach{west, east, ramp, jump, reconnect} {
			for _, cadence := range []struct {
				dt    time.Duration
				steps int
			}{{100 * time.Millisecond, 24}, {400 * time.Millisecond, 6}} {
				if walk(a, cadence.dt, cadence.steps) {
					t.Errorf("%s accepted passage through the closed %s seal at %s", m, a.name, cadence.dt)
				}
			}
		}
	}
	SetMoveCheck(MoveCheckOff)
	w.openIcetombDoorLocked(in, icetombWest)
	w.openIcetombDoorLocked(in, icetombEast)
	w.icetombBreakRampLocked(in)
	for _, a := range []approach{west, east, ramp} {
		if !walk(a, 100*time.Millisecond, 24) {
			t.Errorf("open %s passage remained blocked", a.name)
		}
	}
}
