package entity

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime/metrics"
	"strconv"
	"strings"
	"time"
)

// tickstall.go — whether a slow turn was the world's work or the process held up.
// The tick timer's laps are wall time, so a process that waits for a CPU, or stops
// for a collection, shows as whichever system ran just then: on a server with three
// players, systems that take 0.02 ms on average took 60 to 350 ms at their most. The
// minute's report ends with what held the process: the collections and their longest
// pause, the longest a goroutine ready to run waited for a thread, and how long the
// process's threads were ready and waited for a CPU, summed over the threads (Linux's
// schedstat: another process had it, or a limit on this one).

// The runtime's figures read, all of them since the process began.
const (
	stallCycles = "/gc/cycles/total:gc-cycles"
	stallPauses = "/sched/pauses/total/gc:seconds"
	stallReady  = "/sched/latencies:seconds"
)

// stallMark is the figures as one report left them; the zero value is none yet.
type stallMark struct {
	read          bool
	cycles        uint64
	pauses, ready []uint64
	threads       map[string]time.Duration // each thread's wait for a CPU; nil where the system has no such figure
}

// stallLine is the report's line for the time since prev, "" for the first (there
// is nothing to count from), and the figures as they are now.
func stallLine(prev stallMark) (string, stallMark) {
	s := []metrics.Sample{{Name: stallCycles}, {Name: stallPauses}, {Name: stallReady}}
	metrics.Read(s)
	now := stallMark{read: true, threads: cpuWaits("/proc/self/task")}
	if s[0].Value.Kind() == metrics.KindUint64 {
		now.cycles = s[0].Value.Uint64()
	}
	var pause, ready time.Duration
	now.pauses, pause = histSince(histOf(s[1].Value), prev.pauses)
	now.ready, ready = histSince(histOf(s[2].Value), prev.ready)
	if !prev.read {
		return "", now
	}
	line := fmt.Sprintf("the process: %d collections, their longest pause %s; the longest wait for a thread %s",
		now.cycles-prev.cycles, msText(pause), msText(ready))
	if now.threads != nil {
		line += fmt.Sprintf("; its threads waited %s for a CPU", msText(waitedSince(now.threads, prev.threads)))
	}
	return line, now
}

// histOf is a figure's histogram, nil for one this runtime does not have.
func histOf(v metrics.Value) *metrics.Float64Histogram {
	if v.Kind() != metrics.KindFloat64Histogram {
		return nil
	}
	return v.Float64Histogram()
}

// histSince is a runtime histogram's counts and the longest value counted since
// prev, as the upper bound of its bucket (the lower where that has none).
func histSince(h *metrics.Float64Histogram, prev []uint64) ([]uint64, time.Duration) {
	if h == nil {
		return nil, 0
	}
	counts := append([]uint64(nil), h.Counts...)
	for i := len(counts) - 1; i >= 0; i-- {
		if i < len(prev) && counts[i] == prev[i] || counts[i] == 0 {
			continue
		}
		top := h.Buckets[i+1]
		if math.IsInf(top, 1) {
			top = h.Buckets[i]
		}
		return counts, time.Duration(top * float64(time.Second))
	}
	return counts, 0
}

// waitedSince is how long the threads waited since prev: a thread begun since
// counts from its start, one gone counts nothing.
func waitedSince(now, prev map[string]time.Duration) time.Duration {
	var sum time.Duration
	for id, d := range now {
		sum += max(d-prev[id], 0)
	}
	return sum
}

// cpuWaits is each thread's time ready and waiting for a CPU, the second figure of
// its schedstat in nanoseconds, by thread; nil where there is none (not Linux).
func cpuWaits(dir string) map[string]time.Duration {
	files, _ := filepath.Glob(filepath.Join(dir, "*", "schedstat"))
	var out map[string]time.Duration
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue // the thread ended
		}
		fields := strings.Fields(string(b))
		if len(fields) < 2 {
			continue
		}
		ns, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			continue
		}
		if out == nil {
			out = make(map[string]time.Duration, len(files))
		}
		out[filepath.Base(filepath.Dir(f))] = time.Duration(ns)
	}
	return out
}
