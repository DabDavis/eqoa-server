package entity

import (
	"fmt"
	"math"
	"slices"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

const (
	skyTwinsNeutral = (skyTwinsClose + skyTwinsFar) / 2
	// A PS2's chat box shows five rows of about 48 characters
	// (handlers/combatrecord.go). CLIENT keeps 1023 of a line
	// (handlers/ps2opcodes.go), and sendColoredLocked's buffer holds 645.
	skyTwinsChatMost = 5 * 48
)

// skyTwinsChat is what chat told the raid since it was last asked.
func skyTwinsChat(t *testing.T, sess *session.Session) (out []string) {
	t.Helper()
	for _, m := range drain(sess) {
		if opOfMsg(m) != protocol.OpcodeColoredChat {
			continue
		}
		line := chatText(m)
		if n := utf8.RuneCountInString(line); n > skyTwinsChatMost {
			t.Errorf("%d characters, %d at most: %s", n, skyTwinsChatMost, line)
		}
		out = append(out, line)
	}
	return out
}

// skyTwinsApart stands the twins that far apart on the flat, one far over the
// other.
func skyTwinsApart(talon, bulwark *NPC, distance float64) {
	talon.X, talon.Y, talon.Z = 0, 200, 0
	bulwark.X, bulwark.Y, bulwark.Z = 0, 900, float32(distance)
}

func TestSkyTwinsDistanceBoundaries(t *testing.T) {
	r := newSkyTwins(t, 1)
	in := enterSkyTwins(t, r, 0)
	w, f := r.w, in.skyTwins
	twins := [2]*NPC{w.skyTwinLocked(f, 0), w.skyTwinLocked(f, 1)}
	const (
		hit   = 1_000_000
		slope = 2 * skyTwinsDistanceMax / (skyTwinsFar - skyTwinsClose)
		step  = 0.25
	)
	for _, tc := range []struct {
		name            string
		distance, bonus float64
	}{
		{"on top of each other", 0, skyTwinsDistanceMax},
		{"close", skyTwinsClose, skyTwinsDistanceMax},
		{"just past close", skyTwinsClose + step, skyTwinsDistanceMax - slope*step},
		{"a quarter of the way", (skyTwinsClose + skyTwinsNeutral) / 2, skyTwinsDistanceMax / 2},
		{"just short of neutral", skyTwinsNeutral - step, slope * step},
		{"neutral", skyTwinsNeutral, 0},
		{"just past neutral", skyTwinsNeutral + step, -slope * step},
		{"three quarters of the way", (skyTwinsNeutral + skyTwinsFar) / 2, -skyTwinsDistanceMax / 2},
		{"just short of far", skyTwinsFar - step, -skyTwinsDistanceMax + slope*step},
		{"far", skyTwinsFar, -skyTwinsDistanceMax},
		{"just past far", skyTwinsFar + step, -skyTwinsDistanceMax},
		{"far beyond", 10 * skyTwinsFar, -skyTwinsDistanceMax},
	} {
		skyTwinsApart(twins[0], twins[1], tc.distance)
		want := int(math.Round(hit * (1 + tc.bonus)))
		for _, n := range twins {
			if got := w.npcTakesLocked(n, hit, r.now); got != want {
				t.Errorf("%s: %s takes %d, want %d", tc.name, n.Name, got, want)
			}
			if got := w.skyTwinsDamageLocked(n, hit); got != want {
				t.Errorf("%s: %s deals %d, want %d", tc.name, n.Name, got, want)
			}
			if got := w.skyTwinsMeleeLocked(n, 800); got != int(math.Round(800*(1+tc.bonus))) {
				t.Errorf("%s: %s's swing of 800 deals %d", tc.name, n.Name, got)
			}
		}
	}

	last := int(math.Round(hit * (1 + skyTwinsDistanceMax)))
	for d := 0.0; d <= skyTwinsFar+skyTwinsClose; d += step {
		skyTwinsApart(twins[0], twins[1], d)
		got := w.npcTakesLocked(twins[0], hit, r.now)
		if got > last || float64(last-got) > hit*slope*step+1 {
			t.Fatalf("at %.2f units a hit goes from %d to %d", d, last, got)
		}
		last = got
	}
}

// The raid's own distances and what they come to, whatever the code makes of
// its constants: the full 30% from 8 units, the tuned damage at 29, and 30%
// less from 50. The twins start 20 apart.
func TestSkyTwinsDistanceNumbers(t *testing.T) {
	r := newSkyTwins(t, 1)
	in := enterSkyTwins(t, r, 0)
	w, f := r.w, in.skyTwins
	twins := [2]*NPC{w.skyTwinLocked(f, 0), w.skyTwinLocked(f, 1)}
	for _, tc := range []struct {
		distance float64
		want     int // of a hit of 10,000
	}{{0, 13000}, {2, 13000}, {8, 13000}, {15, 12000}, {20, 11286}, {22, 11000}, {29, 10000}, {36, 9000}, {43, 8000}, {50, 7000}, {55, 7000}, {106, 7000}} {
		skyTwinsApart(twins[0], twins[1], tc.distance)
		for _, n := range twins {
			if a, b := w.npcTakesLocked(n, 10_000, r.now), w.skyTwinsDamageLocked(n, 10_000); a != tc.want || b != tc.want {
				t.Errorf("%g apart: %s takes %d and deals %d of 10000, want %d", tc.distance, n.Name, a, b, tc.want)
			}
		}
	}
}

// Each distance line comes once as its place is reached and once as it fades,
// however much the twins move about a boundary.
func TestSkyTwinsDistanceLines(t *testing.T) {
	const (
		close  = "The twins are close together. Both deal and take the full 30% more damage."
		far    = "The twins are far apart. Both deal and take the full 30% less damage."
		apart  = "The twins have moved apart. Their full 30% increase is fading."
		closer = "The twins have moved closer. Their full 30% reduction is fading."
	)
	r := newSkyTwins(t, 1)
	in := enterSkyTwins(t, r, 0)
	w, f := r.w, in.skyTwins
	talon, bulwark := w.skyTwinLocked(f, 0), w.skyTwinLocked(f, 1)
	skyTwinsApart(talon, bulwark, skyTwinsNeutral)
	w.updateAggro(talon, r.ps[0].ServerID, 10)
	skyTwinsChat(t, r.ss[0])
	w.encounterSystem(r.now)
	if got := skyTwinsChat(t, r.ss[0]); len(got) != 1 {
		t.Fatalf("the pull told %q", got)
	}
	const closeFades, farFades = 11.0, 47.0 // units apart
	for i, tc := range []struct {
		distance float64
		want     string
	}{
		{skyTwinsClose + 0.25, ""},
		{skyTwinsClose, close},
		{skyTwinsClose + 0.25, ""}, {skyTwinsClose, ""}, {closeFades - 0.25, ""}, {0, ""}, // about the boundary
		{closeFades + 0.25, apart},
		{closeFades - 0.25, ""}, {closeFades + 0.25, ""}, {skyTwinsClose + 0.25, ""}, {skyTwinsNeutral, ""},
		{skyTwinsFar - 0.25, ""},
		{skyTwinsFar, far},
		{skyTwinsFar - 0.25, ""}, {skyTwinsFar + 0.25, ""}, {farFades + 0.25, ""}, {2 * skyTwinsFar, ""},
		{farFades - 0.25, closer},
		{farFades + 0.25, ""}, {farFades - 0.25, ""}, {skyTwinsFar - 0.25, ""},
		{skyTwinsFar, far},
		{0, close}, // from one end to the other between checks
		{skyTwinsFar, far},
	} {
		skyTwinsApart(talon, bulwark, tc.distance)
		w.encounterSystem(r.now.Add(time.Duration(i+1) * skyTwinsBalancePeriod))
		var want []string
		if tc.want != "" {
			want = []string{tc.want}
		}
		if got := skyTwinsChat(t, r.ss[0]); !slices.Equal(got, want) {
			t.Errorf("step %d, %.2f units apart: told %q, want %q", i, tc.distance, got, want)
		}
	}
}

// The distance bonus locks in at where both twins stand at the killing blow,
// not where the last check found them, and lasts wherever the survivor goes.
// It counts beside the health bonus, and the marks still drop once.
func TestSkyTwinsSurvivorKeepsTheDistanceBonus(t *testing.T) {
	const hit = 1_000_000
	quarter := (skyTwinsClose + skyTwinsNeutral) / 2
	for first := range 2 {
		for _, tc := range []struct {
			name               string
			checked, died, pct float64
			change             string
		}{
			{"close", skyTwinsFar, skyTwinsClose, 30, "it deals and takes 30% more damage"},
			{"partly close", skyTwinsFar, quarter, 15, "it deals and takes 15% more damage"},
			{"neutral", skyTwinsClose, skyTwinsNeutral, 0, "no change to the damage it deals or takes"},
			{"far", skyTwinsClose, skyTwinsFar, -30, "it deals and takes 30% less damage"},
		} {
			t.Run(fmt.Sprintf("%s, twin %d first", tc.name, first), func(t *testing.T) {
				m := newSkyTwinsMarks(t)
				w := m.w
				dies, survivor := m.twin(first), m.twin(1-first)
				w.updateAggro(dies, m.ps[0].ServerID, 10)
				survivor.HP = 6000
				skyTwinsApart(m.twin(0), m.twin(1), tc.checked)
				w.encounterSystem(m.now)
				skyTwinsApart(m.twin(0), m.twin(1), tc.died) // after the last check
				skyTwinsChat(t, m.ss[0])
				m.kill(dies, skyTwinsBolt, "")

				want := fmt.Sprintf("%s falls. Until the fight ends, %s deals +60%% damage from its health. "+
					"Its distance bonus is locked in too: %s.", dies.Name, survivor.Name, tc.change)
				if got := skyTwinsChat(t, m.ss[0]); !slices.Contains(got, want) {
					t.Errorf("chat said %q, not %q", got, want)
				}
				takes := int(math.Round(hit * (1 + tc.pct/100)))
				deals := int(math.Round(hit * (1 + tc.pct/100) * 1.6))
				check := func(when string) {
					t.Helper()
					if got := w.npcTakesLocked(survivor, hit, m.now); got != takes {
						t.Errorf("%s, the survivor takes %d, want %d", when, got, takes)
					}
					if got := w.skyTwinsDamageLocked(survivor, hit); got != deals {
						t.Errorf("%s, the survivor deals %d, want %d", when, got, deals)
					}
				}
				check("at the death")
				if a, b := w.npcTakesLocked(dies, hit, m.now), w.skyTwinsDamageLocked(dies, hit); a != hit || b != hit {
					t.Errorf("the dead twin takes %d and deals %d, want neither changed", a, b)
				}
				for i, d := range []float64{0, skyTwinsNeutral, 10 * skyTwinsFar} {
					skyTwinsApart(m.twin(0), m.twin(1), d)
					survivor.HP = 3000
					w.updateAggro(survivor, m.ps[0].ServerID, 10)
					w.encounterSystem(m.now.Add(time.Duration(i+1) * skyTwinsBalancePeriod))
					check(fmt.Sprintf("%g units from the corpse", d))
				}
				w.removeNPCLocked(dies)
				check("with the corpse gone")
				m.kill(survivor, skyTwinsBolt, EncounterMythicSkyTwins)
			})
		}
	}
}

// One spell that kills the first twin hits the second with the locked bonus.
func TestSkyTwinsBothDieInOneSpell(t *testing.T) {
	for first := range 2 {
		for _, left := range []int{0, 1} {
			m := newSkyTwinsMarks(t)
			dies, other := m.twin(first), m.twin(1-first)
			skyTwinsApart(m.twin(0), m.twin(1), skyTwinsFar)
			dies.HP, other.HP = 1, 350+left // the bolt's 500 at 30% less
			cs := skyTwinsTestBolt(dies.ServerID)
			cs.others = []EntityID{other.ServerID}
			cs.spell.Area = SpellArea{Centre: AreaOnTarget, Radius: 1000}
			m.w.landLocked(cs, m.ps[0], m.now)
			want := []string{"", EncounterMythicSkyTwins}[:2-left]
			if !dies.Dead || other.Dead != (left == 0) || other.HP != left || !slices.Equal(m.drops, want) {
				t.Errorf("twin %d first: dead %v %v, %d HP left, want %d; dropped %q", first, dies.Dead, other.Dead, other.HP, left, m.drops)
			}
			if done := m.in.encounterDone(); done != (left == 0) {
				t.Errorf("twin %d first: complete %v", first, done)
			}
		}
	}
}

// Anything that resets the fight clears the locked bonuses, so the next pull
// goes by where the twins stand and locks its own.
func TestSkyTwinsResetsClearTheLockedBonuses(t *testing.T) {
	const hit = 1_000_000
	for name, reset := range map[string]func(*skyTwinsMarks, *NPC){
		"wipe": func(m *skyTwinsMarks, _ *NPC) {
			m.ps[0].HP = 0
			m.w.encounterSystem(m.now)
			m.ps[0].HP = m.ps[0].MaxHP
		},
		"leash": func(m *skyTwinsMarks, survivor *NPC) {
			m.w.giveUpLocked(survivor)
			m.w.encounterSystem(m.now)
		},
		"walk away": func(m *skyTwinsMarks, survivor *NPC) {
			survivor.Threats, survivor.CurrentEnemy = nil, 0
			m.w.encounterSystem(m.now)
			m.w.encounterSystem(m.now.Add(skyTwinsIdleGrace))
		},
		"everyone leaving": func(m *skyTwinsMarks, _ *NPC) {
			if why, ok := m.w.DungeonLeave(m.ss[0]); !ok {
				m.t.Fatal(why)
			}
			m.arrive()
			m.w.encounterSystem(m.now)
			if enterSkyTwins(m.t, m.dungeonsRig, 0) != m.in {
				m.t.Fatal("the instance was not kept")
			}
		},
	} {
		for first := range 2 {
			t.Run(fmt.Sprintf("%s, twin %d first", name, first), func(t *testing.T) {
				m := newSkyTwinsMarks(t)
				w, p := m.w, m.ps[0]
				w.updateAggro(m.twin(first), p.ServerID, 10)
				skyTwinsApart(m.twin(0), m.twin(1), skyTwinsClose)
				m.kill(m.twin(first), skyTwinsBolt, "")
				survivor := m.twin(1 - first)
				if got := w.npcTakesLocked(survivor, hit, m.now); got != 1_300_000 {
					t.Fatalf("the survivor takes %d before the reset", got)
				}
				reset(m, survivor)
				if f := m.in.skyTwins; f.active || f.locked != 0 || f.healthBonus != [2]float64{} || f.defeated != [2]bool{} {
					t.Fatalf("the reset left %+v", f)
				}
				skyTwinsPastGates(m.in.skyTwins) // the next pull's hits past 75% (skytwinssides.go)
				w.updateAggro(m.twin(first), p.ServerID, 10)
				skyTwinsApart(m.twin(0), m.twin(1), skyTwinsNeutral)
				w.encounterSystem(m.now.Add(time.Minute))
				for i := range 2 {
					if a, b := w.npcTakesLocked(m.twin(i), hit, m.now), w.skyTwinsDamageLocked(m.twin(i), hit); a != hit || b != hit {
						t.Errorf("in the next pull twin %d takes %d and deals %d, want neither changed", i, a, b)
					}
				}
				skyTwinsApart(m.twin(0), m.twin(1), skyTwinsFar)
				m.kill(m.twin(first), skyTwinsBolt, "")
				if got := w.npcTakesLocked(m.twin(1-first), hit, m.now); got != 700_000 {
					t.Errorf("the next pull's survivor takes %d, want 700000", got)
				}
			})
		}
	}
}

// A restart between the deaths stages both twins again with nothing locked.
func TestSkyTwinsRestartClearsTheLockedBonuses(t *testing.T) {
	const hit = 1_000_000
	m := newSkyTwinsMarks(t)
	m.w.updateAggro(m.twin(0), m.ps[0].ServerID, 10)
	skyTwinsApart(m.twin(0), m.twin(1), skyTwinsClose)
	m.kill(m.twin(0), skyTwinsBolt, "")
	if got := m.w.skyTwinsDamageLocked(m.twin(1), hit); got != 2_600_000 {
		t.Fatalf("the survivor deals %d before the restart", got)
	}
	kept, id := m.w.KeepDungeons(time.Now()), m.in.id

	m = &skyTwinsMarks{dungeonsRig: newSkyTwins(t, 1), t: t}
	m.w.RestoreDungeons(kept)
	if m.in = m.w.dungeons.insts[id]; m.in == nil || m.in.skyTwins == nil {
		t.Fatal("the restart lost the fight")
	}
	skyTwinsPastGates(m.in.skyTwins) // hits past 75% (skytwinssides.go)
	m.w.OnKill(func(c KillCredit) { m.drops = append(m.drops, c.HeroicBoss) })
	check := func(when string, i, takes, deals int) {
		t.Helper()
		if a, b := m.w.npcTakesLocked(m.twin(i), hit, m.now), m.w.skyTwinsDamageLocked(m.twin(i), hit); a != takes || b != deals {
			t.Errorf("%s, twin %d takes %d and deals %d, want %d and %d", when, i, a, b, takes, deals)
		}
	}
	for i := range 2 {
		skyTwinsApart(m.twin(0), m.twin(1), skyTwinsNeutral)
		check("halfway", i, hit, hit)
		skyTwinsApart(m.twin(0), m.twin(1), skyTwinsFar)
		check("far apart", i, 700_000, 700_000)
	}
	m.kill(m.twin(1), skyTwinsBolt, "")
	check("as the next survivor", 0, 700_000, 1_400_000)
}

func TestSkyTwinsDeathLine(t *testing.T) {
	const start = "Talon falls. Until the fight ends, Bulwark "
	for _, tc := range []struct {
		health, distance float64
		want             string
	}{
		{1, 0.3, "deals +100% damage from its health. Its distance bonus is locked in too: it deals and takes 30% more damage."},
		{0.625, -0.3, "deals +62.5% damage from its health. Its distance bonus is locked in too: it deals and takes 30% less damage."},
		{0.02, 0, "deals +2% damage from its health. Its distance bonus is locked in too: no change to the damage it deals or takes."},
		{0, 0.0004, "gets no health bonus. Its distance bonus is locked in too: no change to the damage it deals or takes."},
		{0, -0.0123, "gets no health bonus. Its distance bonus is locked in too: it deals and takes 1.2% less damage."},
	} {
		if got := skyTwinsDeathLine("Talon", "Bulwark", tc.health, tc.distance); got != start+tc.want {
			t.Errorf("health %v, distance %v:\n got %s\nwant %s", tc.health, tc.distance, got, start+tc.want)
		}
	}
}

const (
	skyTwinsTalonHP   = 1_300_010 // as tools/mythic_sky_twins.py installs them
	skyTwinsBulwarkHP = 2_999_985
)

// skyTwinsHeroicHP gives the twins the raid's own health, each at full.
func skyTwinsHeroicHP(talon, bulwark *NPC) {
	talon.HP, talon.MaxHP = skyTwinsTalonHP, skyTwinsTalonHP
	bulwark.HP, bulwark.MaxHP = skyTwinsBulwarkHP, skyTwinsBulwarkHP
}

// The healthier twin's bonus starts at a gap of exactly 1 point (the owner,
// 2026-12-04; 2 before) and is the whole gap, whichever twin it is and
// whatever their health.
func TestSkyTwinsGapBonusStartsAtOnePoint(t *testing.T) {
	r := newSkyTwins(t, 1)
	in := enterSkyTwins(t, r, 0)
	w, f := r.w, in.skyTwins
	twins := [2]*NPC{w.skyTwinLocked(f, 0), w.skyTwinLocked(f, 1)}
	skyTwinsApart(twins[0], twins[1], skyTwinsNeutral)
	w.updateAggro(twins[0], r.ps[0].ServerID, 10)
	const hit = 1_000_000_000 // enough to show a bonus a fraction of a hit point either side
	now := r.now
	check := func(name string, ahead int, want float64) {
		t.Helper()
		now = now.Add(skyTwinsBalancePeriod)
		w.encounterSystem(now)
		for i, n := range twins {
			bonus := 0.0
			if i == ahead {
				bonus = want
			}
			if got, want := w.skyTwinsDamageLocked(n, hit), int(math.Round(hit*(1+bonus))); got < want-1 || got > want+1 {
				t.Errorf("%s: %s deals %d, want %d", name, n.Name, got, want)
			}
			if got := w.npcTakesLocked(n, hit, now); got != hit {
				t.Errorf("%s: %s takes %d, want no change", name, n.Name, got)
			}
		}
	}

	// Maxima where every one of these gaps is whole hit points.
	for ahead := range 2 {
		lead, trail := twins[ahead], twins[1-ahead]
		lead.MaxHP, trail.MaxHP = 10_000, 30_000
		for _, tc := range []struct {
			gap  int // in hundredths of a point
			want float64
		}{{0, 0}, {50, 0}, {99, 0}, {100, 0.01}, {101, 0.0101}, {250, 0.025}, {300, 0.03}, {500, 0.05}, {2000, 0.2},
			{99, 0}, {100, 0.01}, {50, 0}} { // and back and forth over the line
			for _, under := range []int{0, 1, 5000, 8000} {
				lead.HP, trail.HP = under+tc.gap, 3*under
				check(fmt.Sprintf("%s %.2f points over %.2f%%", lead.Name, float64(tc.gap)/100, float64(under)/100), ahead, tc.want)
			}
		}
	}
	for percent := 1; percent <= 100; percent++ { // 0.51 - 0.50 and the like
		twins[0].HP, twins[0].MaxHP, twins[1].HP, twins[1].MaxHP = percent, 100, percent-1, 100
		check(fmt.Sprintf("%d%% and %d%%", percent, percent-1), 0, 0.01)
	}

	// At the raid's health, one hit point moves Talon's share by 0.00008
	// points and Bulwark's by 0.00003. Take each twin in front, the other a
	// few places down, and the last hit points either side of the line.
	skyTwinsHeroicHP(twins[0], twins[1])
	for ahead := range 2 {
		lead, trail := twins[ahead], twins[1-ahead]
		for _, down := range []float64{0, 0.25, 0.5, 0.97} {
			lead.HP = int(float64(lead.MaxHP) * (1 - down))
			// the trailing twin's most at 1 point or more behind: the
			// floor of its maximum times the leader's share less 0.01
			most := int((100*int64(lead.HP) - int64(lead.MaxHP)) * int64(trail.MaxHP) / (100 * int64(lead.MaxHP)))
			for _, hp := range []int{most, most + 1} {
				trail.HP = hp
				gap := float64(lead.HP)/float64(lead.MaxHP) - float64(hp)/float64(trail.MaxHP)
				want := gap
				if hp > most {
					want = 0
				}
				if math.Abs(gap-0.01) > 1.0/float64(trail.MaxHP) {
					t.Fatalf("a gap of %v is not next to the line", gap)
				}
				check(fmt.Sprintf("%s at %d, the other at %d", lead.Name, lead.HP, hp), ahead, want)
			}
		}
		lead.HP, trail.HP = lead.MaxHP, trail.MaxHP
	}
	// No hit points of those two maxima are exactly 1 point apart, so try
	// each against a round one, at a fifth of its own, which is whole.
	for i, n := range twins {
		skyTwinsHeroicHP(twins[0], twins[1])
		other, fifth, point := twins[1-i], n.MaxHP/5, 1/float64(n.MaxHP)
		other.MaxHP = 10_000
		for _, tc := range []struct {
			hp, others, ahead int
			want              float64
		}{
			{fifth - 1, 1900, i, 0}, {fifth, 1900, i, 0.01}, {fifth + 1, 1900, i, 0.01 + point},
			{fifth + 1, 2100, 1 - i, 0}, {fifth, 2100, 1 - i, 0.01}, {fifth - 1, 2100, 1 - i, 0.01 + point},
		} {
			n.HP, other.HP = tc.hp, tc.others
			check(fmt.Sprintf("%s at %d, the other at %d of 10000", n.Name, tc.hp, tc.others), tc.ahead, tc.want)
		}
	}
}

// The first death goes by the same line: the dead twin counts as 0%, so a
// survivor under 1% keeps no health bonus, and from 1% its exact health. The
// distance bonus locks in either way and multiplies with it.
func TestSkyTwinsSurvivorHealthBonusStartsAtOnePercent(t *testing.T) {
	const hit = 1_000_000
	for first := range 2 {
		for _, tc := range []struct {
			hp, most int
			want     float64
		}{
			{1, 10_000, 0}, {99, 10_000, 0}, {100, 10_000, 0.01}, {101, 10_000, 0.0101}, {250, 10_000, 0.025}, {10_000, 10_000, 1},
			{13_000, skyTwinsTalonHP, 0}, {13_001, skyTwinsTalonHP, 13_001.0 / skyTwinsTalonHP},
			{29_999, skyTwinsBulwarkHP, 0}, {30_000, skyTwinsBulwarkHP, 30_000.0 / skyTwinsBulwarkHP},
		} {
			for _, place := range []struct{ distance, bonus float64 }{
				{skyTwinsClose, skyTwinsDistanceMax}, {skyTwinsNeutral, 0}, {skyTwinsFar, -skyTwinsDistanceMax},
			} {
				m := newSkyTwinsMarks(t)
				dies, survivor := m.twin(first), m.twin(1-first)
				skyTwinsApart(m.twin(0), m.twin(1), place.distance)
				m.w.updateAggro(dies, m.ps[0].ServerID, 10)
				survivor.HP, survivor.MaxHP = tc.hp, tc.most
				skyTwinsChat(t, m.ss[0])
				m.kill(dies, skyTwinsBolt, "")
				what := fmt.Sprintf("twin %d first, %d of %d, %g apart", first, tc.hp, tc.most, place.distance)
				if got, want := m.w.skyTwinsDamageLocked(survivor, hit), int(math.Round(hit*(1+place.bonus)*(1+tc.want))); got != want {
					t.Errorf("%s: the survivor deals %d, want %d", what, got, want)
				}
				if got, want := m.w.npcTakesLocked(survivor, hit, m.now), int(math.Round(hit*(1+place.bonus))); got != want {
					t.Errorf("%s: the survivor takes %d, want %d", what, got, want)
				}
				line := skyTwinsDeathLine(dies.Name, survivor.Name, tc.want, place.bonus)
				if got := skyTwinsChat(t, m.ss[0]); !slices.Contains(got, line) {
					t.Errorf("%s: chat said %q, not %q", what, got, line)
				}
				m.kill(survivor, skyTwinsBolt, EncounterMythicSkyTwins)
			}
		}
	}
}

// Chat names the gap bonus the check it begins, again at each ten points and
// when it changes sides, and says it is over once it has stayed so. Whatever
// it names is the bonus in force, and no boundary makes it repeat itself.
func TestSkyTwinsGapLines(t *testing.T) {
	const over = "The health gap is under 1%. Neither twin gets a bonus from it."
	for ahead := range 2 {
		r := newSkyTwins(t, 1)
		in := enterSkyTwins(t, r, 0)
		w, f := r.w, in.skyTwins
		lead, trail := w.skyTwinLocked(f, ahead), w.skyTwinLocked(f, 1-ahead)
		skyTwinsApart(lead, trail, skyTwinsNeutral)
		w.updateAggro(lead, r.ps[0].ServerID, 10)
		lead.HP, trail.HP = 9000, 9000
		w.encounterSystem(r.now)
		skyTwinsChat(t, r.ss[0])
		n := 0
		// points the leader is ahead (the other twin, below 0), and what chat
		// says of it: a bonus, over or nothing
		check := func(points float64, says string) {
			t.Helper()
			n++
			lead.HP, trail.HP = 5000+int(math.Round(points*100)), 5000
			w.encounterSystem(r.now.Add(time.Duration(n) * skyTwinsBalancePeriod))
			name := lead.Name
			if points < 0 {
				name = trail.Name
			}
			var want []string
			switch says {
			case "":
			case "over":
				want = []string{over}
			default:
				want = []string{fmt.Sprintf("%s has the higher health and deals +%s%% damage from the gap.", name, says)}
			}
			if got := skyTwinsChat(t, r.ss[0]); !slices.Equal(got, want) {
				t.Errorf("twin %d ahead, step %d at %g points: told %q, want %q", ahead, n, points, got, want)
			}
			if b := f.healthBonus; b[0] > 0 && f.leader != 1 || b[1] > 0 && f.leader != -1 {
				t.Errorf("twin %d ahead, step %d at %g points: chat has not named the bonus %v", ahead, n, points, b)
			}
		}
		for _, points := range []float64{0, 0.5, 0.9, 0.99} {
			check(points, "")
		}
		check(1, "1")
		check(2.5, "")
		check(9.9, "")
		check(10, "10")
		for range 10 { // about 10 points
			check(9.9, "")
			check(10.1, "")
		}
		check(5, "")
		check(4.9, "4.9")
		check(10, "10")
		check(20.5, "20.5")
		check(0.9, "")
		check(0.9, "")
		check(0.9, "over")
		check(0.9, "")
		check(0.9, "")
		check(1, "1")
		for range 10 { // about 1 point
			check(0.9, "")
			check(1.1, "")
			check(0.9, "")
			check(0.9, "")
			check(1, "")
		}
		check(-2.5, "2.5")
		check(-0.9, "")
		check(2.5, "2.5")
	}
}
