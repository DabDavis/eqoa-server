package entity

import (
	"math"
	"time"
)

// picklimit.go: the most tunar an account takes by pickpocketing in a UTC day
// (world.pickpocket_daily_most). A pick makes new tunar by the creature's level
// (workbookmore.go), so without a limit what a rogue left picking all day makes
// has no end. The count is the account's, all its characters', and is kept in
// memory: a restart starts it again.

// DefaultPickDailyMost is PickDailyMost with world.pickpocket_daily_most unset.
const DefaultPickDailyMost = 100_000

// PickDailyMost is the day's limit, 0 for none. Set at the start, before any
// player is in the world.
var PickDailyMost = DefaultPickDailyMost

// SetPickDailyMost sets PickDailyMost: nil is the default, a negative one 0.
func SetPickDailyMost(most *int) {
	if most == nil {
		PickDailyMost = DefaultPickDailyMost
		return
	}
	PickDailyMost = max(0, *most)
}

// pickDone is what a rogue at the limit is told (ours). The creature keeps its
// pockets and is not angered by the pick.
const pickDone = "You have pickpocketed all you can for today."

// pickDay is what each account took on one UTC day.
type pickDay struct {
	day  int64
	took map[int]int
}

// pickAccount is whose count a player's picks go to: its account's, or, with
// none, its character's own (never an account's number).
func pickAccount(p *Player) int {
	if p.AccountID != 0 {
		return p.AccountID
	}
	return -int(p.CharServerID)
}

// pickLeftLocked is what p's account may still take today. Must be called with
// the lock held.
func (w *World) pickLeftLocked(p *Player, now time.Time) int {
	if day := now.Unix() / 86400; w.pickDay.took == nil || w.pickDay.day != day {
		w.pickDay = pickDay{day: day, took: map[int]int{}}
	}
	if PickDailyMost == 0 {
		return math.MaxInt
	}
	return PickDailyMost - w.pickDay.took[pickAccount(p)]
}
