package entity

import (
	"testing"
	"time"
)

// An account's picks stop at the day's limit, over all its characters, and the
// creature keeps its pockets and its temper; another account, the next day and
// no limit go on.
func TestPickDailyMost(t *testing.T) {
	old := pickIntn
	t.Cleanup(func() { pickIntn = old; SetPickDailyMost(nil) })
	pickIntn = func(n int) int { return map[int]int{51: 25}[n] } // never caught, the middle take
	most := 800
	SetPickDailyMost(&most)

	w := NewWorld()
	day := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	npc := &NPC{ServerID: 9, Name: "Test Kappa", Level: 60, HP: 1000, MaxHP: 1000}
	a := &Player{ServerID: 1, CharServerID: 11, AccountID: 5, Level: 60}
	alt := &Player{ServerID: 2, CharServerID: 12, AccountID: 5, Level: 60}
	b := &Player{ServerID: 3, CharServerID: 13, AccountID: 6, Level: 60}
	pick := func(p *Player, at time.Time, want int, why string) {
		t.Helper()
		npc.picks = 0
		before := p.Tunar
		w.mu.Lock()
		w.pickpocketLocked(p, nil, npc, 55, at)
		w.mu.Unlock()
		if got := p.Tunar - before; got != want {
			t.Errorf("%s: %d tunar, want %d", why, got, want)
		}
	}
	pick(a, day, 543, "the first")
	pick(alt, day, 257, "the same account's other character, what is left")
	pick(a, day, 0, "at the limit")
	if npc.picks != 0 || npc.CurrentEnemy != 0 {
		t.Errorf("at the limit: %d picks spent, enemy %d", npc.picks, npc.CurrentEnemy)
	}
	pick(b, day, 543, "another account")
	pick(a, day.Add(12*time.Hour), 543, "the next day")
	most = 0
	SetPickDailyMost(&most)
	pick(a, day.Add(13*time.Hour), 543, "no limit")
	pick(a, day.Add(13*time.Hour), 543, "no limit, again")
}

func TestSetPickDailyMost(t *testing.T) {
	t.Cleanup(func() { SetPickDailyMost(nil) })
	for _, c := range []struct {
		set  *int
		want int
	}{{nil, 100_000}, {intPtr(0), 0}, {intPtr(-5), 0}, {intPtr(25_000), 25_000}} {
		SetPickDailyMost(c.set)
		if PickDailyMost != c.want {
			t.Errorf("world.pickpocket_daily_most %v: %d, want %d", c.set, PickDailyMost, c.want)
		}
	}
}
