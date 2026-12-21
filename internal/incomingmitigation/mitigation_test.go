package incomingmitigation

import (
	"math"
	"testing"
)

func near(t *testing.T, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-12 {
		t.Fatalf("got %.15g; want %.15g", got, want)
	}
}

func TestArmorTiers(t *testing.T) {
	cases := []struct {
		ac                    int
		effective, multiplier float64
	}{
		{-1000, -1000, 2},
		{-500, -500, 1.5},
		{0, 0, 1},
		{500, 500, 2.0 / 3},
		{1000, 1000, .5},
		{4000, 4000, .2},
		{4499, 4499, 1000.0 / 5499},
		{4500, 4500, 1000.0 / 5500},
		{4501, 4500.9, 1000.0 / 5500.9},
		{7000, 6750, 1000.0 / 7750},
		{7499, 7199.1, 1000.0 / 8199.1},
		{7500, 7200, 1000.0 / 8200},
		{7501, 7200.6, 1000.0 / 8200.6},
		{9000, 8100, 1000.0 / 9100},
		{10499, 8999.4, 1000.0 / 9999.4},
		{10500, 9000, .1},
		{10501, 9000.6, .1},
		{100000, 62700, .1},
	}
	for _, c := range cases {
		near(t, EffectiveAC(c.ac), c.effective)
		near(t, ArmorMultiplier(c.ac), c.multiplier)
	}
}

func TestArmorMonotonicAndExactCap(t *testing.T) {
	prev := 1.0
	for ac := 0; ac <= 100000; ac++ {
		got := ArmorMultiplier(ac)
		if got > prev+1e-12 || got < MinArmorMultiplier {
			t.Fatalf("nonmonotonic or below armor floor at %d: %v", ac, got)
		}
		if ac < ArmorHardCap && got <= MinArmorMultiplier {
			t.Fatalf("premature armor cap at %d", ac)
		}
		if ac >= ArmorHardCap && got != MinArmorMultiplier {
			t.Fatalf("armor cap not reached at %d", ac)
		}
		prev = got
	}
}

func TestLevelTable(t *testing.T) {
	levels := []float64{1, .95, .90, .80, .70, .60, .45, .30, .20, .10, .05, .05}
	for gap, want := range levels {
		near(t, LevelMultiplier(60, 60-gap), want)
	}
	near(t, LevelMultiplier(60, 64), 1)
	near(t, LevelMultiplier(60, 1), .05)
	near(t, LevelMultiplier(60, 0), 1)
}

func TestZeroACAndNoStacking(t *testing.T) {
	for _, ac := range []int{0, 500, 1000, 4000, 7000, 10500, 100000} {
		near(t, Multiplier(ac, 60, 51, true), .10)
		near(t, Multiplier(ac, 60, 50, true), .05)
	}
	// Armor wins against a monster only two levels below the player.
	near(t, Multiplier(1000, 60, 58, true), .5)
	// Level wins against ordinary lower-level monsters even naked.
	near(t, Multiplier(0, 60, 54, true), .45)
	near(t, Multiplier(1000, 60, 54, true), .45)
	// Equal/higher enemies retain only armor. Raid bosses never get
	// lower-level bonus even when below the player.
	near(t, Multiplier(1000, 60, 60, true), .5)
	near(t, Multiplier(1000, 60, 64, true), .5)
	near(t, Multiplier(0, 60, 50, false), 1)
	near(t, Multiplier(1000, 60, 50, false), .5)
	near(t, Multiplier(10500, 60, 50, false), .1)
	// Negative AC still increases the hit after level advantage.
	near(t, Multiplier(-500, 60, 51, true), .15)
	near(t, Multiplier(-500, 60, 66, true), 1.5)
}

func TestVariancePreservesActualMean(t *testing.T) {
	// Floor-clipped distribution: mean differs from endpoint midpoint.
	faces := []float64{33, 33, 33, 33, 33, 50, 100, 150}
	sum := 0.0
	for _, hit := range faces {
		sum += hit
	}
	mean := sum / float64(len(faces))
	compressed := 0.0
	for _, hit := range faces {
		compressed += CompressRoll(hit, mean)
	}
	near(t, compressed/float64(len(faces)), mean)
	near(t, CompressRoll(150, mean)-CompressRoll(33, mean), (150-33)*.40)
	near(t, CompressRoll(mean, mean), mean)
}
