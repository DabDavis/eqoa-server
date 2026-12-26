package entity

import (
	"strings"
	"testing"
	"time"
)

// newyear_test.go — the countdown to 2027 (newyear.go; the owner, 2026-12-26):
// every hour of UTC to every player, a happy new year at its turn, then done.

func TestTheNewYearCountdownIsToldEachHour(t *testing.T) {
	r := newPetRig(t)
	at := time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC)
	utc := func(day, hour, min, sec int) time.Time {
		return time.Date(2026, time.December, day, hour, min, sec, 0, time.UTC)
	}
	// told runs the countdown at now and returns the countdown lines it sent
	told := func(now time.Time) []string {
		r.w.mu.Lock()
		r.w.newYearSystem(now)
		r.w.mu.Unlock()
		var lines []string
		for _, m := range r.sent() {
			if s := chatText(m); strings.Contains(s, "New Year") {
				lines = append(lines, s)
			}
		}
		return lines
	}
	want := func(now time.Time, line string) {
		t.Helper()
		got := told(now)
		if line == "" && len(got) != 0 || line != "" && (len(got) != 1 || got[0] != line) {
			t.Errorf("at %s: told %q, want %q", now.Format("Jan 2 15:04:05"), got, line)
		}
	}
	r.w.SetNewYearCountdown(at)
	want(utc(26, 2, 30, 0), "") // a server starting mid-hour waits for the next
	want(utc(26, 2, 59, 59), "")
	want(utc(26, 3, 0, 0), "New Year countdown: 5 days and 21 hours until 2027 (00:00 UTC, January 1).")
	want(utc(26, 3, 0, 1), "") // once an hour
	want(utc(27, 0, 0, 0), "New Year countdown: 5 days until 2027 (00:00 UTC, January 1).")

	// a restart over the hour tells it once; one later in the hour does not
	// tell again what the server before it told
	r.w.SetNewYearCountdown(at)
	want(utc(27, 9, 0, 40), "New Year countdown: 4 days and 15 hours until 2027 (00:00 UTC, January 1).")
	r.w.SetNewYearCountdown(at)
	want(utc(27, 9, 1, 40), "")

	want(utc(31, 0, 0, 0), "New Year countdown: 1 day until 2027 (00:00 UTC, January 1).")
	want(utc(31, 23, 0, 0), "New Year countdown: 1 hour until 2027 (00:00 UTC, January 1).")
	want(at, "Happy New Year! 2027 has begun (00:00 UTC).")
	want(at.Add(time.Hour), "")
	if !r.w.newYear.IsZero() {
		t.Error("the countdown did not end with the new year")
	}
}
