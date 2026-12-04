package entity

import (
	"math"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
)

// skyTwinsLanding is one area attack as it landed.
type skyTwinsLanding struct {
	at      time.Duration // into the fight
	twin    int
	rampage bool
	hits    int // raiders a rampage hit
}

// skyTwinsPlay fights both twins tick by tick for length, a tank on each at
// neutral distance and even health, with the raid's own timers. Later puts off
// each twin's first abilities by seconds. With moves, the tanks keep changing
// places, which shifts the twins' clocks. It returns each breath and rampage
// as it landed, and what each tank took.
func skyTwinsPlay(t *testing.T, length time.Duration, later [2]float64, moves bool) (lands []skyTwinsLanding, taken [2]int) {
	t.Helper()
	// each swing a made-up 1.3 s, which puts a crit's hit 5.2 s after it begins
	body, was := BodySwings{Actions: map[int]time.Duration{}}, bodySwings.Load()
	for action := 22; action <= 42; action++ {
		body.Actions[action] = 1300 * time.Millisecond
	}
	defer bodySwings.Store(was)
	SetBodySwings(map[uint32]BodySwings{2957408071: body})
	melee := meleeIntn
	defer func() { meleeIntn = melee }()
	meleeIntn = rand.New(rand.NewSource(65)).Intn
	steps := rand.New(rand.NewSource(19))

	r := newSkyTwins(t, 2)
	r.group(r.ps...)
	in := enterSkyTwins(t, r, 0)
	enterSkyTwins(t, r, 1)
	w, f := r.w, in.skyTwins
	w.SetBalance(NewBalance([]database.BalanceLevel{
		{Level: 60, HPPct: 400, DamagePct: 160, ConPct: 100},
	}, []database.BalanceCon{{Diff: 5, DamagePct: 230, TakenPct: 90}}).WithClassLevels([]database.BalanceClassLevel{
		{Class: 0, Level: 60, MeleeTakenPct: 85},
	}))
	w.mu.Lock()
	defer w.mu.Unlock()

	const pool = 1 << 28
	var twins [2]*NPC
	for i := range twins {
		n := w.skyTwinLocked(f, i)
		twins[i] = n
		x := n.X
		if i == 1 {
			x = twins[0].X + (skyTwinsClose+skyTwinsFar)/2
		}
		w.SpatialIndex.Update(n.ServerID, n.X, n.Z, x, twins[0].Z)
		n.X, n.Y, n.Z = x, twins[0].Y, twins[0].Z
		secs := func(s float64) time.Duration { return time.Duration((s + later[i]) * float64(time.Second)) }
		debuff := &CastSpell{SpellID: 990110 + i, Name: "Debuff", CastTime: time.Second, resist: []Stat{StatFR, StatCR}[i],
			Def: SpellDef{Harmful: true, Duration: 24 * time.Second, Effects: []SpellEffect{{Kind: EffectStat, Stat: StatAgi, Amount: -25, AmountMax: -25}}}}
		installed := skyTwinsInstalled(t, i)
		n.tmpl = skyTwinsTraits(t, i, &ClassTemplate{
			ClassTemplate: database.ClassTemplate{MeleePct: installed.MeleePct, TakenPct: 100,
				SpecialFixed: installed.SpecialFixed, SpecialEvery: 10},
			areaRampage: &database.TemplateAbility{Kind: database.AbilityRampage, Every: 32, First: 20 + later[i], Radius: 10, DamagePct: 100},
			abilities: []templateAbility{
				{TemplateAbility: database.TemplateAbility{Kind: database.AbilityAoE}, every: 32 * time.Second, first: secs(12),
					pinned: skyTwinsTestBreath(990002+i, "Breath", []Stat{StatFR, StatCR}[i])},
				{TemplateAbility: database.TemplateAbility{Kind: database.AbilityDebuff}, every: 64 * time.Second, first: secs(5), pinned: debuff},
			},
		})
		p := r.ps[i]
		p.AC, p.Agi, p.Level = 4500, 400, 60
		skyTwinsStep(w, p, n.X, n.Y, n.Z+6)
	}
	home := twins[0].Z
	for i, n := range twins {
		w.updateAggro(n, r.ps[i].ServerID, 1000)
	}

	moveAt := [2]time.Duration{7 * time.Second, 11 * time.Second}
	for d := time.Duration(0); d < length; d += 100 * time.Millisecond {
		now := r.now.Add(d)
		for i, p := range r.ps {
			p.HP, p.MaxHP = pool, pool
			twins[i].HP = twins[i].MaxHP
			if moves && d >= moveAt[i] {
				moveAt[i] = d + time.Duration(4000+steps.Intn(16000))*time.Millisecond
				skyTwinsStep(w, p, p.X, p.Y, home+float32([]int{-22, 6, 20}[steps.Intn(3)]))
			}
		}
		cast := f.areaCast
		w.critLandSystem(now)
		w.aiSystem(now)
		if cast == nil {
			cast = f.areaCast
		}
		w.templateSystem(now)
		if cast != nil && f.areaCast != cast {
			lands = append(lands, skyTwinsLanding{at: d, twin: f.index(cast.npc)})
		}
		coming := f.rampage
		w.encounterSystem(now)
		landed := coming != 0 && f.rampage == 0
		if landed {
			lands = append(lands, skyTwinsLanding{at: d, twin: f.index(w.NPCs[coming]), rampage: true})
		}
		w.effectSystem(now)
		for i, p := range r.ps {
			taken[i] += pool - p.HP
			for _, m := range drain(r.ss[i]) {
				if opOfMsg(m) == protocol.OpcodeColoredChat && strings.Contains(chatText(m), "goes on a RAMPAGE!") {
					if !landed {
						t.Errorf("%q %v in, with no rampage landing", chatText(m), d)
						continue
					}
					lands[len(lands)-1].hits++
				}
			}
		}
		if !f.active || f.evaded {
			t.Fatalf("the fight ended %v in", d)
		}
	}
	return lands, taken
}

// skyTwinsStep takes a player there, and the world's index with it.
func skyTwinsStep(w *World, p *Player, x, y, z float32) {
	w.SpatialIndex.Update(p.ServerID, p.X, p.Z, x, z)
	p.X, p.Y, p.Z = x, y, z
}

// The twins' breaths and rampages over twenty minutes: each comes as often as
// its own clock says, and no two land inside skyTwinsAreaGap of each other.
// With it, all a tank of 4500 AC takes a second from its twin.
func TestSkyTwinsAreaCadence(t *testing.T) {
	const length = 20 * time.Minute
	for _, tc := range []struct {
		name  string
		later [2]float64
		moves bool
		takes [2]float64
	}{
		{"the raid's own timers", [2]float64{0, 16}, false, [2]float64{1487, 684}}, // today's (jibrish 2026-12-03, #936 item 13); 1251, 580 before main's combat changes of 12-01..03
		{"tanks on the move", [2]float64{0, 16}, true, [2]float64{1286, 617}},      // today's; 1152, 538 before
		{"both twins' clocks together", [2]float64{0, 0}, false, [2]float64{1487, 684}},
		{"both together on the move", [2]float64{0, 0}, true, [2]float64{1286, 617}},
	} {
		lands, taken := skyTwinsPlay(t, length, tc.later, tc.moves)
		var count [2][2]int
		var last [2][2]time.Duration
		dodged := 0
		least, longest := length, [2]time.Duration{}
		for i, l := range lands {
			kind := 0
			if l.rampage {
				kind = 1
				if l.hits == 0 {
					dodged++
				}
			}
			if i > 0 {
				least = min(least, l.at-lands[i-1].at)
			}
			if count[l.twin][kind] > 0 {
				longest[kind] = max(longest[kind], l.at-last[l.twin][kind])
			}
			count[l.twin][kind]++
			last[l.twin][kind] = l.at
		}
		secs := length.Seconds()
		t.Logf("%s: Talon %d breaths and %d rampages, Bulwark %d and %d; least apart %v; longest between a twin's own breaths %v and rampages %v; rampages dodged %d; tanks took %.1f and %.1f a second",
			tc.name, count[0][0], count[0][1], count[1][0], count[1][1], least, longest[0], longest[1], dodged,
			float64(taken[0])/secs, float64(taken[1])/secs)
		for i, want := range tc.takes {
			if got := float64(taken[i]) / secs; math.Abs(got-want) > 0.03*want {
				t.Errorf("%s: tank %d took %.1f a second, not about %.0f", tc.name, i, got, want)
			}
		}
		if least < skyTwinsAreaGap {
			t.Errorf("%s: two landed %v apart", tc.name, least)
		}
		// Without a warning each came 37 or 38 times, 32 s apart at most on
		// the stand and 35.7 s on the move. A rampage's warning begins in
		// reach, so one due out of reach lands up to the warning later.
		for i := range count {
			for kind, n := range count[i] {
				if n < 37 || n > 38 {
					t.Errorf("%s: twin %d's kind %d came %d times, not 37 or 38", tc.name, i, kind, n)
				}
			}
		}
		limit := 32 * time.Second
		if tc.moves {
			limit = 35700*time.Millisecond + skyTwinsRampageWarn
		}
		if most := max(longest[0], longest[1]); most > limit {
			t.Errorf("%s: a twin went %v between its own, want %v at most", tc.name, most, limit)
		}
		if !tc.moves && dodged > 0 {
			t.Errorf("%s: %d rampages missed a tank that stood still", tc.name, dodged)
		}
	}
}
