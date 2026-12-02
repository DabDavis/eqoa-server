package entity

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const (
	testSlowBody  = 0x0A000001 // four swings of 1.5 s, holds nothing
	testArmedBody = 0x0A000002 // holds items, each action a length of its own
)

// withBodySwings gives the server the tests' bodies for one test.
func withBodySwings(t *testing.T) {
	t.Helper()
	was := bodySwings.Load()
	t.Cleanup(func() { bodySwings.Store(was) })
	ms := func(v int) time.Duration { return time.Duration(v) * time.Millisecond }
	armed := map[int]time.Duration{}
	for a := 22; a <= 42; a++ {
		armed[a] = ms(500 + a)
	}
	SetBodySwings(map[uint32]BodySwings{
		testSlowBody:  {Actions: map[int]time.Duration{22: ms(1500), 23: ms(1500), 24: ms(1500), 25: ms(1500), 26: ms(100)}},
		testArmedBody: {Holds: true, Actions: armed},
	})
}

// The hit's time is the first two of the body's four swings, by what it holds (critAnimation: all
// four); half a man's four for a body not known; the other visuals' own, whole; none for a visual of
// no swings.
func TestCritSwing(t *testing.T) {
	npc := func(body int64, primary, secondary int, types ...byte) *NPC {
		n := &NPC{ModelID: body, PrimaryWeapon: primary, SecondaryWeapon: secondary}
		if len(types) == 2 {
			n.PrimaryType, n.SecondaryType = types[0], types[1]
		}
		return n
	}
	sum := func(actions ...int) time.Duration {
		var d time.Duration
		for _, a := range actions {
			d += time.Duration(500+a) * time.Millisecond
		}
		return d
	}
	unknown := npc(0x0A0000FF, 0, 0)
	if d, a := critSwing(unknown, templateSpecialFX), critAnimation(unknown, templateSpecialFX); d != critHitDefault || a != critSwingDefault {
		t.Errorf("a body not known: %v of %v, want %v of %v", d, a, critHitDefault, critSwingDefault)
	}
	withBodySwings(t)
	own := sum(26, 29, 42) + critFXLead
	for _, c := range []struct {
		what      string
		npc       *NPC
		fx        uint32
		hit, anim time.Duration
	}{
		{"a body not known", npc(0x0A0000FF, 0, 0), templateSpecialFX, critHitDefault, critSwingDefault},
		{"the slow body", npc(testSlowBody, 0, 0), templateSpecialFX, 3 * time.Second, 6 * time.Second},
		{"the slow body given a two-hander it cannot hold", npc(testSlowBody, 5, 0, 2, 0), templateSpecialFX, 3 * time.Second, 6 * time.Second},
		{"bare hands", npc(testArmedBody, 0, 0), templateSpecialFX, sum(22, 23), sum(22, 23, 24, 25)},
		{"a type with no weapon", npc(testArmedBody, 0, 0, 2, 0), templateSpecialFX, sum(22, 23), sum(22, 23, 24, 25)},
		{"a one-hander", npc(testArmedBody, 5, 0, 1, 0), templateSpecialFX, sum(22, 25), sum(22, 25, 24, 41)},
		{"two one-handers", npc(testArmedBody, 5, 6, 1, 1), templateSpecialFX, sum(24, 25), sum(24, 25, 40, 41)},
		{"a two-hander", npc(testArmedBody, 5, 0, 2, 0), templateSpecialFX, sum(26, 26), sum(26, 26, 42, 42)},
		{"three swings of their own", npc(testArmedBody, 5, 0, 1, 0), 0x768BAF20, own, own},
		{"a shot", npc(testSlowBody, 0, 0), 0x45EAC4A3, 700 * time.Millisecond, 700 * time.Millisecond},
		{"a visual of no swings", npc(testSlowBody, 0, 0), WereInfectFX, 0, 0},
	} {
		if d := critSwing(c.npc, c.fx); d != c.hit {
			t.Errorf("%s: its hit at %v, want %v", c.what, d, c.hit)
		}
		if d := critAnimation(c.npc, c.fx); d != c.anim {
			t.Errorf("%s: its animation %v, want %v", c.what, d, c.anim)
		}
	}
}

// On a body whose four swings take its whole 6 s round, a crit's hit lands after two of them, 3 s
// in. The opening crit (0 s, landing 3 s) holds no round: the first begins with it and the next on
// time (6 s). A later crit holds its next round: the crit at 10 s lands at 13 s, and the round due at
// 12 s, inside its wind-up, begins as it lands, set back to 12.5 s (its first hit with the crit, after
// it in the same tick), whole and with its own swing, its four hits at their times from there.
func TestASlowBodysCritHoldsItsNextRound(t *testing.T) {
	withBodySwings(t)
	r := newCritRig(t)
	r.brute.ModelID = testSlowBody
	p, sess := r.player("Hero", 2001.5, 100)
	p.AC = 1763
	r.fight(r.brute, p.ServerID)
	var l fightLog
	for d := time.Duration(0); d < 16*time.Second; d += 100 * time.Millisecond {
		p.HP = p.MaxHP
		r.tick(d)
		l.take(r, d, drain(sess))
	}
	if got, want := fmt.Sprint(l.crits), ds(0, 10000); got != want {
		t.Errorf("the crit's animation at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.critHits), ds(3000, 13000); got != want {
		t.Errorf("its hits at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.swings), ds(0, 6000, 13000); got != want {
		t.Errorf("round swings at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.hits), ds(500, 1000, 1700, 2400, 6500, 7000, 7700, 8400, 13000, 13500, 14200, 14900); got != want {
		t.Errorf("normal hits at %s, want %s", got, want)
	}
	if !inOrder(l.order, "critHit@13s", "hit@13s") {
		t.Errorf("at 13 s the round's hit before the crit's: %v", l.order)
	}
}

// What was decided as the animation began stays so: the hit lands on a player who stepped out of
// reach during it (1.4 s), and not on the one the creature turned to (1 s); the opening crit's
// wind-up holds no round, so the round at the other begins at once.
func TestACritUnderWayLandsOnItsTarget(t *testing.T) {
	r := newCritRig(t)
	p, sess := r.player("Hero", 2001.5, 100)
	q, qsess := r.player("Other", 2001.5, 101)
	r.fight(r.brute, p.ServerID)
	var l, lq fightLog
	for d := time.Duration(0); d < 4*time.Second; d += 100 * time.Millisecond {
		if d == time.Second {
			p.X = r.brute.X + 15
			r.fight(r.brute, q.ServerID)
		}
		r.tick(d)
		l.take(r, d, drain(sess))
		lq.take(r, d, drain(qsess))
	}
	if got, want := fmt.Sprint(l.critHits), ds(1400); got != want {
		t.Errorf("the hit on its target at %s, want %s", got, want)
	}
	if len(lq.critHits) != 0 {
		t.Errorf("the hit on the other at %v", lq.critHits)
	}
	// the swings the other sees: the first round's at its target (0 s), then its own from 1 s
	if fmt.Sprint(lq.swings) != ds(0, 1000) || fmt.Sprint(lq.hits) != ds(1500, 2000, 2700, 3400) {
		t.Errorf("the other: swings %v, hits %v; want its round from 1 s, its hits from 1.5 s", lq.swings, lq.hits)
	}
}

// A crit under way lands nothing once its creature is dead, a new spawn, a pet or its fight is over,
// or its target dead: each set at 1 s, inside the wind-up (the hit due at 1.4 s).
func TestACritUnderWayEnds(t *testing.T) {
	for what, end := range map[string]func(r *critRig, p *Player){
		"dead":              func(r *critRig, _ *Player) { r.brute.Dead = true },
		"another spawn":     func(r *critRig, _ *Player) { r.brute.spawnGen++ },
		"its fight over":    func(r *critRig, _ *Player) { r.brute.CurrentEnemy, r.brute.Threats = 0, nil },
		"a pet":             func(r *critRig, p *Player) { r.brute.Owner = p.ServerID },
		"its target dead":   func(_ *critRig, p *Player) { p.HP = 0 },
		"nothing (it hits)": func(*critRig, *Player) {},
	} {
		r := newCritRig(t)
		p, sess := r.player("Hero", 2001.5, 100)
		r.fight(r.brute, p.ServerID)
		var l fightLog
		for d := time.Duration(0); d < 4*time.Second; d += 100 * time.Millisecond {
			if d == time.Second {
				end(r, p)
			}
			r.tick(d)
			l.take(r, d, drain(sess))
		}
		want := 0
		if what == "nothing (it hits)" {
			want = 1
		}
		if len(l.crits) == 0 || l.crits[0] != 0 || len(l.critHits) != want {
			t.Errorf("%s: animations %v, hits %v; want the first animation at 0 s and %d hits", what, l.crits, l.critHits, want)
		}
	}
}

// The file cmd/modelbake -swings writes: a line a body, # a comment.
func TestLoadBodySwings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "swings.txt")
	load := func(s string) (map[uint32]BodySwings, error) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		return LoadBodySwings(path)
	}
	m, err := load("# swings\n0A000001 0 22:1500 23:900\n\n0A000002 1 26:1000  # armed\n")
	if err != nil {
		t.Fatal(err)
	}
	if a, b := m[testSlowBody], m[testArmedBody]; len(m) != 2 || a.Holds || a.Actions[22] != 1500*time.Millisecond ||
		a.Actions[23] != 900*time.Millisecond || !b.Holds || b.Actions[26] != time.Second {
		t.Errorf("%v", m)
	}
	for _, bad := range []string{"0A000001\n", "0A000001 0\n", "0A000001 2 22:1\n", "0A000001 0 22\n", "0A000001 0 22:-5\n", "body 0 22:5\n"} {
		if _, err := load(bad); err == nil {
			t.Errorf("%q read", bad)
		}
	}
}
