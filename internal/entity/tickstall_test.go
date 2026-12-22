package entity

import (
	"math"
	"os"
	"path/filepath"
	"runtime"
	"runtime/metrics"
	"strings"
	"testing"
	"time"
)

// The first report has nothing to count from; the next counts the collections since.
func TestStallLineCountsSinceTheLast(t *testing.T) {
	line, mark := stallLine(stallMark{})
	if line != "" || !mark.read {
		t.Fatalf("the first reading: %q, read %v", line, mark.read)
	}
	runtime.GC()
	line, next := stallLine(mark)
	t.Log(line)
	if next.cycles <= mark.cycles || !strings.Contains(line, "collections, their longest pause") || strings.Contains(line, "the process: 0 ") {
		t.Fatalf("after a collection: %q (%d then %d cycles)", line, mark.cycles, next.cycles)
	}
	if len(next.pauses) == 0 || len(next.ready) == 0 {
		t.Fatal("the runtime has no pauses or no waits: a figure's name changed")
	}
}

// The longest value since the last reading, not since the process began: its
// bucket's upper bound, the lower for the last bucket, which has none.
func TestHistSince(t *testing.T) {
	h := &metrics.Float64Histogram{Buckets: []float64{math.Inf(-1), 0, 0.001, 0.05, math.Inf(1)}, Counts: []uint64{0, 4, 1, 0}}
	prev, most := histSince(h, nil)
	if most != 50*time.Millisecond {
		t.Fatalf("the longest %v, want 50ms", most)
	}
	h.Counts[1]++
	next, most := histSince(h, prev)
	if most != time.Millisecond {
		t.Fatalf("since the last: %v, want 1ms", most)
	}
	if _, most = histSince(h, next); most != 0 {
		t.Fatalf("nothing since: %v", most)
	}
	h.Counts[3]++
	if _, most = histSince(h, next); most != 50*time.Millisecond {
		t.Fatalf("the last bucket: %v, want its lower bound, 50ms", most)
	}
}

// A thread's wait is its schedstat's second figure; one begun since counts whole, one
// gone counts nothing, and a system without the files has no figure.
func TestCPUWaits(t *testing.T) {
	dir := t.TempDir()
	put := func(id, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(dir, id), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, id, "schedstat"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("11", "900 5000000 3\n")
	put("12", "900 7000000 3\n")
	put("13", "unreadable\n")
	prev := cpuWaits(dir)
	if len(prev) != 2 || prev["11"] != 5*time.Millisecond {
		t.Fatalf("read %v", prev)
	}
	put("11", "900 25000000 3\n")
	put("14", "900 1000000 3\n")
	if err := os.RemoveAll(filepath.Join(dir, "12")); err != nil {
		t.Fatal(err)
	}
	if got := waitedSince(cpuWaits(dir), prev); got != 21*time.Millisecond {
		t.Fatalf("waited %v, want 21ms", got)
	}
	if got := cpuWaits(filepath.Join(dir, "none")); got != nil {
		t.Fatalf("no files: %v", got)
	}
}
