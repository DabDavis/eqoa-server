package main

import (
	"math"
	"testing"
)

// walker is a made-up body: a hip 1 up, and under it feet that go back on the
// ground at speed for half of the cycle and swing ahead through the air in the
// other half, one half a cycle after the other.
func walker(frames, feet int, cycle, speed float64) (bones [][][3]float64, parents []int) {
	parents = []int{-1}
	for range feet {
		parents = append(parents, 0)
	}
	stride := speed * cycle / 2
	for t := range frames {
		fr := [][3]float64{{0, 1, 0}}
		for f := range feet {
			at := math.Mod(float64(t)/float64(frames)+0.5*float64(f%2), 1)
			if at < 0.5 {
				fr = append(fr, [3]float64{0.2, 0, stride/2 - at*2*stride})
			} else {
				fr = append(fr, [3]float64{0.2, 0.3 * math.Sin((at-0.5)*2*math.Pi), -stride/2 + (at-0.5)*2*stride})
			}
		}
		bones = append(bones, fr)
	}
	return bones, parents
}

func TestAWalksSpeedIsItsFeets(t *testing.T) {
	for _, c := range []struct {
		name         string
		frames, feet int
		cycle, speed float64
	}{
		{"a man's", 20, 2, 1, 2.2},
		{"a wolf's", 20, 4, 0.8, 3},
		{"a slow one", 20, 2, 2, 0.6},
	} {
		bones, parents := walker(c.frames, c.feet, c.cycle, c.speed)
		v, ok := strideOf(bones, parents, c.cycle, false)
		if !ok || math.Abs(v-c.speed) > 0.06*c.speed {
			t.Errorf("%s: %.2f (%v), want %.2f", c.name, v, ok, c.speed)
		}
	}
	// a tail that sways a little near the floor, and a jaw, are no feet
	bones, parents := walker(20, 4, 1, 2)
	parents = append(parents, 0)
	for i := range bones {
		bones[i] = append(bones[i], [3]float64{0, 0.05, -1.5 + 0.1*math.Sin(2*math.Pi*float64(i)/20)})
	}
	if v, ok := strideOf(bones, parents, 1, false); !ok || math.Abs(v-2) > 0.12 {
		t.Errorf("with a tail: %.2f (%v), want 2", v, ok)
	}
}

func TestWhatDoesNotWalkHasNoPace(t *testing.T) {
	// a flyer: its wings' tips go down to the floor's height and swing wide, and rest nowhere
	var flyer [][][3]float64
	for i := range 20 {
		a := 2 * math.Pi * float64(i) / 20
		flyer = append(flyer, [][3]float64{{0, 2, 0}, {3, 2 + 2*math.Sin(a), 1.5 * math.Cos(a)}, {-3, 2 + 2*math.Sin(a), 1.5 * math.Cos(a)}})
	}
	if v, ok := strideOf(flyer, []int{-1, 0, 0}, 0.6, false); ok {
		t.Errorf("a flyer walks at %.2f", v)
	}
	// a ghost: its hem stirs, no foot strides
	var ghost [][][3]float64
	for i := range 20 {
		ghost = append(ghost, [][3]float64{{0, 1.6, 0}, {0, 0, 0.05 * math.Sin(2*math.Pi*float64(i)/20)}})
	}
	if v, ok := strideOf(ghost, []int{-1, 0}, 1, false); ok {
		t.Errorf("a ghost walks at %.2f", v)
	}
}

// A snake goes on as fast as its wave goes back: 0.9 long a wave, one a cycle of 1.2 s. The same body
// with its bones swinging as one has no wave, and only a crawler is asked for one.
func TestASnakeGoesAsFastAsItsWave(t *testing.T) {
	snake := func(wave bool) (bones [][][3]float64, parents []int) {
		for i := range 24 {
			parents = append(parents, i-1)
		}
		for f := range 16 {
			var fr [][3]float64
			for i := range 24 {
				z, a := -0.08*float64(i), 2*math.Pi*float64(f)/16
				if wave {
					a += 2 * math.Pi * z / 0.9
				}
				fr = append(fr, [3]float64{0.1 * math.Sin(a), 0.001 * float64(i%2), z})
			}
			bones = append(bones, fr)
		}
		return bones, parents
	}
	bones, parents := snake(true)
	if v, ok := strideOf(bones, parents, 1.2, true); !ok || math.Abs(v-0.75) > 0.01 {
		t.Errorf("a snake: %.3f (%v), want 0.75", v, ok)
	}
	if v, ok := strideOf(bones, parents, 1.2, false); ok {
		t.Errorf("no crawler, yet it goes at %.3f", v)
	}
	bones, parents = snake(false)
	if v, ok := strideOf(bones, parents, 1.2, true); ok {
		t.Errorf("a body that only sways goes at %.3f", v)
	}
}
