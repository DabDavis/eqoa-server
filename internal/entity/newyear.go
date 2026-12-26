package entity

// newyear.go — the countdown to a new year (the owner, 2026-12-26: "lets add a
// New Year's 2027 Countdown for UTC, a chat notification every hour for all
// players"): as each hour of UTC begins, every player in the world is told in
// chat how long is left until the new year; as it begins they're wished a happy
// one, and the countdown is done. main turns it on (SetNewYearCountdown).

import (
	"strconv"
	"strings"
	"time"
)

// newYearGold is the countdown's colour in chat.
var newYearGold = [3]byte{255, 215, 0}

// newYearGrace is how late into an hour a server that has just started may
// still tell it: a restart over the hour tells it once, and one later in the
// hour, which the server before it told, does not.
const newYearGrace = time.Minute

// SetNewYearCountdown starts the hourly countdown to the new year that begins
// at at (on the hour, UTC). A zero at turns it off.
func (w *World) SetNewYearCountdown(at time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.newYear, w.newYearTold = at.UTC(), time.Time{}
}

// newYearSystem tells the countdown as each hour begins. Must be called with
// the lock held.
func (w *World) newYearSystem(now time.Time) {
	if w.newYear.IsZero() {
		return
	}
	hour := now.UTC().Truncate(time.Hour)
	if !hour.After(w.newYearTold) {
		return
	}
	first := w.newYearTold.IsZero()
	w.newYearTold = hour
	if first && now.Sub(hour) > newYearGrace {
		return
	}
	line := countdownLine(w.newYear, hour)
	if line == "" {
		w.newYear = time.Time{} // the new year has come
		return
	}
	w.announceAllLocked(line, newYearGold)
}

// countdownLine is what is told as the hour beginning at hour begins, "" once
// the new year at at has passed.
func countdownLine(at, hour time.Time) string {
	left := at.Sub(hour)
	switch {
	case left < 0:
		return ""
	case left == 0:
		return "Happy New Year! " + at.Format("2006") + " has begun (00:00 UTC)."
	}
	hours := int((left + time.Hour - 1) / time.Hour)
	count := func(n int, unit string) string {
		if n == 1 {
			return "1 " + unit
		}
		return strconv.Itoa(n) + " " + unit + "s"
	}
	var parts []string
	if d := hours / 24; d > 0 {
		parts = append(parts, count(d, "day"))
	}
	if h := hours % 24; h > 0 {
		parts = append(parts, count(h, "hour"))
	}
	return "New Year countdown: " + strings.Join(parts, " and ") + " until " +
		at.Format("2006") + " (00:00 UTC, " + at.Format("January 2") + ")."
}
