package entity

import (
	"strings"
	"testing"
	"time"
)

func TestIcetombRimefang(t *testing.T) {
	r := weaponRig(t, "Rimefang", "")
	p := r.friend
	wp := p.Gear.MainProc
	if wp.Kind != ProcPower || wp.Power != 25 || wp.Damage != 0 || !strings.Contains(wp.Explain(), "75%") || !strings.Contains(wp.String(), "25 power") {
		t.Fatalf("proc %s / %s", wp, wp.Explain())
	}
	defer func(fn func(int) int) { procIntn = fn }(procIntn)
	p.Level = 60
	p.CMEffects[cmSlotCap+int(StatDex-StatStr)] = 400
	p.Int, p.Wis = 750, 750
	for _, c := range []struct{ dex, want int }{{0, 45}, {19, 45}, {20, 46}, {400, 65}, {599, 74}, {600, 75}, {750, 75}} {
		p.Dex = c.dex
		count := 0
		for i := 0; i < 100; i++ {
			procIntn = func(n int) int {
				if n != 100 {
					t.Fatalf("unexpected chance die %d", n)
				}
				return i
			}
			if !wp.misses(p) {
				count++
			}
		}
		if count != c.want {
			t.Fatalf("%d DEX gave %d%%, want %d%%", c.dex, count, c.want)
		}
	}
	p.Dex, p.MaxPower = 600, 1000
	for _, off := range []bool{false, true} {
		p.Gear.OffArmed = true
		p.Gear.MainProc, p.Gear.OffProc = wp, nil
		if off {
			p.Gear.MainProc, p.Gear.OffProc = nil, wp
		}
		for _, c := range []struct{ die, hit, start, want int }{{74, 1, 10, 35}, {75, 1, 10, 10}, {0, 2, 10, 10}, {0, 1, 995, 1000}} {
			p.Power, p.RoundHits = c.start, c.hit
			if off {
				p.RoundHits = 3 - c.hit
			}
			hp, other := r.npc.HP, r.p.Power
			procIntn = func(n int) int { return c.die }
			r.w.mu.Lock()
			killed := r.w.weaponProcLocked(r.fsess, p, r.npc, time.Now())
			r.w.mu.Unlock()
			if killed || r.npc.HP != hp || r.p.Power != other || p.Power != c.want {
				t.Fatalf("off hand %v roll %+v got power %d, NPC HP delta %d, group power delta %d", off, c, p.Power, r.npc.HP-hp, r.p.Power-other)
			}
		}
	}
}

func TestIcetombFrostveinSpeed(t *testing.T) {
	c := newCaster(t)
	p := c.p
	for _, sow := range []bool{false, true} {
		p.Effects = []*ActiveEffect{{Speed: sow, Until: c.at(time.Minute)}}
		for _, stride := range []int{0, 5, 25, 80} {
			p.MoveRateBonus = stride
			for _, other := range []float64{0, 7} {
				p.Gear.SpeedPct = other
				before := p.SpeedNow()
				p.Gear.SpeedPct += 3
				if got := p.SpeedNow(); !speedNear(got, before+.03*p.Speed) {
					t.Fatalf("SoW %v mastery %d worn %g, speed %g from %g", sow, stride, other, got, before)
				}
			}
		}
	}
	p.Effects[0].Root = true
	if p.SpeedNow() != 0 {
		t.Fatal("boots broke root")
	}
}
