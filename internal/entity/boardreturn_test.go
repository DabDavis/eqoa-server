package entity

import (
	"testing"
	"time"
)

// A sign's way back once an hour: a second death's is refused until the hour
// is over, its place and chance kept; the wait outlives Mr. Moogie's reset and
// a logout. The control: with no wait set the second is given at once.
func TestASignsWayBackOnceAnHour(t *testing.T) {
	for _, every := range []time.Duration{0, time.Hour} {
		r := newRezRig(t)
		p := r.b
		r.w.SetBoardReturnEvery(every)
		r.die(p, r.sb, 0)
		r.respawn(PlayerRespawnDelay)
		now := r.at(20 * time.Second)
		if r.w.BoardReturnWait(r.sb, now) != 0 {
			t.Fatal("a wait before the first")
		}
		if _, _, _, _, ok := r.w.TakeDeathPlace(r.sb, now); !ok {
			t.Fatal("the first way back refused")
		}
		died := func(at time.Time) { p.Rez = RezChance{Until: at.Add(10 * time.Minute), Placed: true, X: 1, Y: 2, Z: 3} }
		died(now)
		if every == 0 {
			if _, _, _, _, ok := r.w.TakeDeathPlace(r.sb, now.Add(time.Second)); !ok || len(p.Lockouts) != 0 {
				t.Errorf("with no wait: ok %v, %d lockouts", ok, len(p.Lockouts))
			}
			continue
		}
		if _, _, _, _, ok := r.w.TakeDeathPlace(r.sb, now.Add(time.Second)); ok || !p.Rez.Placed {
			t.Errorf("a second within the hour: ok %v, place kept %v", ok, p.Rez.Placed)
		}
		p.resetAbilityCooldowns(nil, now)
		if got := r.w.BoardReturnWait(r.sb, now.Add(20*time.Minute)); got != 40*time.Minute {
			t.Errorf("after Mr. Moogie's reset: %v left, want 40m", got)
		}
		rows, _ := r.w.SavedLockouts(p.ServerID, now.Add(30*time.Minute)) // a logout and a login
		p.Lockouts = nil
		r.w.RestoreLockouts(r.sb, rows, nil, now.Add(30*time.Minute))
		if got := r.w.BoardReturnWait(r.sb, now.Add(59*time.Minute)); got != time.Minute {
			t.Errorf("after a login: %v left, want 1m", got)
		}
		died(now.Add(time.Hour))
		if _, _, _, _, ok := r.w.TakeDeathPlace(r.sb, now.Add(time.Hour)); !ok {
			t.Error("the hour over, refused")
		}
	}
}
