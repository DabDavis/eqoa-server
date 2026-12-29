package entity

import (
	"math"
	"testing"
)

// The zones as the game's search window names them where these NPCs stand.
func TestZoneNameIsTheGames(t *testing.T) {
	for _, c := range []struct {
		who   string
		world uint8
		x, z  float32
		want  string
	}{
		{"William Nothard", 0, 25198.9, 15552.6, "Freeport"},
		{"Ammathor Lithkin", 0, 4213, 17080, "Qeynos"},
		{"Corison", 0, 5481.9, 6499.4, "Zentar's Keep"},
		{"Historian Ilena", 0, 23241.3, 19712.3, "Muniel's Tea Garden"},
		{"Prophet of Kumaj", 2, 5627, 7794.6, "Kerra Isle"},
		{"a square's first corner", 0, 24000, 14000, "Freeport"},
		{"the square west of it", 0, 23999.9, 14000, "Temple of Light"},
		{"the open sea", 0, 3000, 13000, ""},
		{"off the grid", 0, 30000, 40000, ""},
		{"before it", 0, 1000, 15000, ""},
		{"nowhere", 0, float32(math.NaN()), 15000, ""},
		{"a world of ours", 10, 25198.9, 15552.6, ""},
	} {
		if got, ok := ZoneName(c.world, c.x, c.z); got != c.want || ok != (c.want != "") {
			t.Errorf("%s: %q, %v, want %q", c.who, got, ok, c.want)
		}
	}
}
