package entity

import (
	"testing"
	"time"
)

// perf1129_bench_test.go — the tick's CPU, 2026-11-29 (a profile of Heirloom
// at 85 players and 67,240 NPCs): benchmarks on the tick rig (a copy of a
// server's database and its ground: tickrig_real_test.go) of the systems
// changed, run on main before them for the figures.

// BenchmarkRigChannelsAndView is a view's tick's channel work: the channels'
// pass, the systems between, and the view's pass as tickLocked runs them.
func BenchmarkRigChannelsAndView(b *testing.B) {
	r := rigBench(b)
	w := r.w
	for i := 0; i < b.N; i++ {
		w.mu.Lock()
		w.TickCount = VisibilityTickInterval * (w.TickCount/VisibilityTickInterval + 1)
		w.entityChannelSyncSystem()
		w.statChannelSyncSystem()
		w.buffChannelSyncSystem()
		w.guildAnnounceSystem()
		rigViewPass(w)
		w.mu.Unlock()
	}
}

// BenchmarkRigFindRoamers is the wander's look for the creatures near the
// players (findRoamersLocked, every roamRefreshTicks ticks).
func BenchmarkRigFindRoamers(b *testing.B) {
	r := rigBench(b)
	w := r.w
	for i := 0; i < b.N; i++ {
		r.now = r.now.Add(100 * time.Millisecond)
		w.mu.Lock()
		w.findRoamersLocked(r.now)
		w.mu.Unlock()
	}
}
