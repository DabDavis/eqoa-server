package ground

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// Queries take no lock (Ground's doc): many at once, of zones none has asked
// yet and of zones let go under them (SetKeep), answer as one after another
// does. Run with -race it holds what they share to being only read.
func TestQueriesAtOnce(t *testing.T) {
	dir := t.TempDir()
	const zones = 24
	var zs []Zone
	var ws []WallZone
	for i := 0; i < zones; i++ { // a floor of its own height each, 100 across, a wall standing on it
		x, y := float32(i)*200, float32(i)
		zs = append(zs, Zone{Strips: [][]Vertex{{{x, y, 0}, {x, y, 100}, {x + 100, y, 0}, {x + 100, y, 100}}}})
		ws = append(ws, WallZone{Placements: []Placement{{Buffer: 0, M: [12]float32{1, 0, 0, x + 50, 0, 1, 0, y, 0, 0, 1, 50}}}})
	}
	write := func(name string, do func(f *os.File) error) {
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := do(f); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	write("0.ground", func(f *os.File) error { return Write(f, zs) })
	wall := Buffer{Strips: [][]Vertex{{{0, 0, -20}, {0, 10, -20}, {0, 0, 20}, {0, 10, 20}}}}
	write("0.walls", func(f *os.File) error { return WriteWalls(f, []Buffer{wall}, ws) })

	ask := func(g *Ground, i int) string {
		x := float32(i%zones) * 200
		h, ok := g.Floor(0, x+20, 30, 40)
		s, placed, roofed, stands := g.Stand(0, x+20, 30, 40)
		return fmt.Sprint(h, ok, s, placed, roofed, stands,
			g.Wall(0, x+40, float32(i%zones)+2, 50, x+60, float32(i%zones)+2, 50), g.Wall(0, x+60, float32(i%zones)+2, 50, x+40, float32(i%zones)+2, 50),
			g.Sees(0, x+40, float32(i%zones)+2, 50, x+60, float32(i%zones)+2, 50), g.Placed(0, x+10, 30, 10, x+20, 30, 10),
			len(g.Surfaces(0, x+20, 40, -10, 40)), g.Roof(0, x+20, 0, 20, 40))
	}
	open := func() *Ground {
		g, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(g.Close)
		return g
	}
	one := open()
	var want []string
	for i := 0; i < zones; i++ {
		want = append(want, ask(one, i))
	}
	for _, keep := range []int{0, 3} {
		g := open()
		g.SetKeep(keep)
		var wg sync.WaitGroup
		wrong := make(chan string, 8)
		for w := 0; w < 8; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < 40*zones; i++ {
					k := (i*(2*w+1) + w) % zones
					if got := ask(g, k); got != want[k] {
						select {
						case wrong <- fmt.Sprintf("keep %d, zone %d: %s, want %s", keep, k, got, want[k]):
						default:
						}
						return
					}
				}
			}()
		}
		wg.Wait()
		close(wrong)
		for s := range wrong {
			t.Error(s)
		}
		if keep == 0 && (g.Loads != zones || g.WallLoads != zones) {
			t.Errorf("%d and %d loads of %d zones: two queries read one zone each", g.Loads, g.WallLoads, zones)
		}
		if n := len(g.worlds[0].loaded); keep > 0 && n != keep {
			t.Errorf("%d zones loaded, want %d", n, keep)
		}
	}
}
