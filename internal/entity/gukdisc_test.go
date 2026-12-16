package entity

import (
	"math"
	"testing"
	"time"
)

func TestGukMiniDiscBoundaries(t *testing.T) {
	checkRim := func(r *miniRig, center string, radius float32, body gukBody) {
		t.Helper()
		m := r.f.Marks[center]
		if m == nil || m.Body != body || len(r.f.Marks) != 5 {
			t.Fatalf("missing center or rim for %s", center)
		}
		for _, key := range []string{"north", "east", "south", "west"} {
			edge := r.f.Marks[key]
			if edge == nil || edge.Body != body || absf(edge.Spot.distance(m.Spot)-radius) > .001 {
				t.Errorf("%s edge does not match %s radius", key, center)
			}
		}
	}
	r := fightMini(t, gnawtoothRow, 2)
	r.put(0, 1.5, 2) // non-cardinal heading
	r.next()
	left, right, tip := 0, 0, 0
	for _, m := range r.f.Marks {
		d := m.Spot.distance(r.f.Origin)
		cos := r.f.Origin.forward(m.Spot, r.f.Heading) / d
		switch {
		case m.Body != gukEmber:
			t.Fatal("wrong bite marker")
		case absf(d-4) < .001 && absf(cos-1) < .001:
			tip++
		case (absf(d-2) < .001 || absf(d-4) < .001) && absf(cos-float32(math.Cos(math.Pi/6))) < .001:
			if r.f.Origin.forward(m.Spot, r.f.Heading+math.Pi/2) < 0 {
				left++
			} else {
				right++
			}
		default:
			t.Fatalf("wisp off bite boundary at %+v", m.Spot)
		}
	}
	if left != 2 || right != 2 || tip != 1 {
		t.Fatalf("bite outline %d/%d/%d", left, right, tip)
	}
	r.due()
	checkRim(r, "tail", 1.5, gukMending)
	r = fightMini(t, invokerRow, 2)
	r.next()
	locked := r.f.Origin
	checkRim(r, "jade", 2, gukDusk)
	r.put(1, 9, 0)
	r.due()
	checkRim(r, "jade", 2, gukDusk)
	if r.f.Marks["jade"].Spot != locked {
		t.Fatal("the second impact followed the runner")
	}
}

func TestGukMiniDiscTether(t *testing.T) {
	r := fightMini(t, channelerRow, 2)
	r.put(1, 8, 0)
	r.next()
	var ids [3]EntityID
	for i, key := range drainLink {
		m := r.f.Marks[key]
		if m == nil || m.Spot.X-r.b.X != float32(2*(i+1)) || m.Spot.Z != r.b.Z {
			t.Fatal("link did not point at target")
		}
		ids[i] = m.id
	}
	r.put(1, 0, -12)
	r.step(250 * time.Millisecond)
	for i, key := range drainLink {
		m := r.f.Marks[key]
		if m == nil || m.id != ids[i] || m.Spot.Z-r.b.Z != -float32(3*(i+1)) || m.Spot.X != r.b.X {
			t.Fatal("link failed to move the same three wisps")
		}
	}
	r.put(0, 0, -4.5) // between the wisps
	r.step(250 * time.Millisecond)
	r.noMarks(t)
}
