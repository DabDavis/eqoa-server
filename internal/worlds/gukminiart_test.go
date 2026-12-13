package worlds

import (
	"bytes"
	"io"
	"math"
	"os"
	"slices"
	"testing"
)

func TestGukSigns(t *testing.T) {
	for i, g := range gukSigns {
		if g.id != GukFork+16*int64(i) {
			t.Fatalf("wrong sign order %#x", g.id)
		}
		if g.id != GukBite && g.id != GukTether {
			for _, line := range g.glyph {
				if len(line) != 9 {
					t.Fatalf("bad glyph %#x %q", g.id, line)
				}
			}
		}
		lit := 0
		for y := 0; y < 32; y++ {
			for x := 0; x < 32; x++ {
				u, v := (float64(x)+.5)/16-1, (float64(y)+.5)/16-1
				on := gukFloorPixel(u, v, floorPattern(g.id)) != 0
				if on {
					lit++
				}
				if g.id == GukBite {
					d := math.Hypot(2*u, 2-2*v)
					if on != (d <= 4 && (2-2*v) >= d*math.Cos(math.Pi/6)) {
						t.Fatalf("bite at %v %v", u, v)
					}
				}
			}
		}
		if lit == 0 {
			t.Fatalf("empty sign %#x", g.id)
		}
	}
}

type gukDiscFile struct{ *os.File }

func (f gukDiscFile) Open(name string) (io.ReaderAt, int64, error) {
	if name != "TUNARIA.ESF" {
		return nil, 0, os.ErrNotExist
	}
	fi, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	return f, fi.Size(), nil
}

func TestGukMiniArtBuild(t *testing.T) {
	path := os.Getenv("EQOA_TUNARIA_ESF")
	if path == "" {
		t.Skip("EQOA_TUNARIA_ESF not set")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	src := gukDiscFile{f}
	recipe := ArtRecipe{Shutaki: true, AssassinSmoke: true, BuggupLanes: true}
	out, _, err := AddArt(src, objf(), recipe, nil)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := ArtIDs(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range gukSigns {
		if !slices.Contains(ids, DictID(s.id)) {
			t.Errorf("missing %#x", s.id)
		}
	}
	again, _, err := AddArt(src, out, recipe, nil)
	if err != nil || !bytes.Equal(again, out) {
		t.Fatalf("rebuilding signs changed the patch: %v", err)
	}
	t.Logf("compact encounter art %d bytes", len(out))
}
