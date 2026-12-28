package weather

import (
	"math/rand/v2"
	"reflect"
	"testing"
	"time"
)

// A zone's weather kept from an earlier look is what working it out again
// gives, at any time of any day, the clock going forward by the second as the
// server's does and jumping either way, with rare events (a dry cycle now and
// then, none in sight) too.
func TestKeptWeatherIsWhatIsWorkedOut(t *testing.T) {
	for _, chance := range []float64{1, 0.5, 0.02} {
		e := testEngine()
		r := e.Rules()
		for c, rule := range r.Climates {
			rule.EventChance = chance
			r.Climates[c] = rule
		}
		e.SetRules(r)
		g := rand.New(rand.NewPCG(7, uint64(chance*100)))
		zones := []Zone{{0, 0, 0}, {0, 1, 0}, {0, 0, 1}, {0, 1, 1}, {0, 7, 7}}
		now := time.Unix(1798448400, 0)
		had, none, kept := 0, 0, 0
		look := func(now time.Time) {
			t.Helper()
			for _, z := range zones {
				var want []Timeline
				for _, c := range []Climate{Arctic, Desert, Temperate} {
					mask, ok := e.ZoneClimates(z)[c]
					if !ok {
						continue
					}
					if m, ok := e.courses[courseKey{z, c}]; ok && !now.Before(m.from) && now.Before(m.until) {
						kept++
					}
					if tl, ok := autoTimeline(z, c, e.rules.Climates[c], now, time.Time{}); ok {
						tl.Mask = mask
						want = append(want, tl)
						had++
					} else {
						none++
					}
				}
				if got := e.Zone(z, now); !reflect.DeepEqual(got, want) {
					t.Fatalf("chance %g, zone %v at %v: kept %+v, worked out %+v", chance, z, now, got, want)
				}
			}
		}
		for range 6000 { // the server's look, a second apart and then some
			now = now.Add(time.Duration(1000+g.IntN(9000)) * time.Millisecond)
			look(now)
		}
		for range 2000 { // any time within ten days either way
			look(now.Add(time.Duration(g.Int64N(int64(480*time.Hour))) - 240*time.Hour))
		}
		if had == 0 || kept < had/2 || chance < 0.1 && none == 0 {
			t.Fatalf("chance %g: %d with weather, %d with none, %d answered from what was kept", chance, had, none, kept)
		}
	}
}

// New rules and new grids are seen at once.
func TestKeptWeatherGoesWithItsRules(t *testing.T) {
	e := testEngine()
	z, now := Zone{0, 0, 0}, time.Unix(1798448400, 0)
	if len(e.Zone(z, now)) == 0 {
		t.Fatal("no weather to begin with")
	}
	r := e.Rules()
	rain := r.Climates[Temperate]
	rain.EventMin, rain.EventMax = 20, 20
	r.Climates[Temperate] = rain
	e.SetRules(r)
	if tl := e.Zone(z, now)[0]; tl.End().Sub(tl.Start()) != 20*time.Minute {
		t.Fatalf("the old rules' weather still: %v long", tl.End().Sub(tl.Start()))
	}
	e.SetGrids(nil)
	if tl := e.Zone(z, now); len(tl) != 0 {
		t.Fatalf("the old grid's weather still: %+v", tl)
	}
}
