package entity

import (
	"fmt"
	"testing"
	"time"
)

// critRig is the template rig's Gnoll Brute at level 40 (Attack4: a round every
// 6 s, hits at 0.5, 1, 1.7 and 2.4 s) on a template whose Critical Hit is ready
// every 10 s, no jitter, 7.4 a level (296 at 40). Its body is not one the server
// knows, so a crit's animation is critSwingDefault (2.7 s).
type critRig struct {
	*templateRig
	brute *NPC
	// figure is the crit's hit, told apart from the brute's normal hits by it
	figure int
}

func newCritRig(t *testing.T) *critRig {
	t.Helper()
	r := newCritRigWith(t, 40, `'Critical Hit', 7.4, 0, 0, 10, 0, 0`)
	if r.figure != 296 {
		t.Fatalf("the crit's figure %d, want 296", r.figure)
	}
	return r
}

// newCritRigWith is the rig with the brute at level and a template of its own: cols are its
// special, special_damage, special_fixed, special_chance, special_every, special_first and
// special_fx, in that order.
func newCritRigWith(t *testing.T, level int, cols string) *critRig {
	t.Helper()
	r := newTemplateRig(t)
	if _, err := r.db.Exec(`INSERT INTO classtemplates (name, class, special, special_damage, special_fixed, special_chance,
		special_every, special_first, special_fx, special_jitter) VALUES ('twin', 0, ` + cols + `, 0)`); err != nil {
		t.Fatal(err)
	}
	r.assign("gnoll brute", "twin")
	b := r.npc("Gnoll Brute")
	b.Level, b.HP, b.MaxHP = level, 100000, 100000
	b.OffMod, b.WeaponDamage = NPCOffMod(level), NPCWeaponDamage(level)
	return &critRig{templateRig: r, brute: b, figure: b.shared(specialFigure(b.tmpl, b.figureLevel()))}
}

// fightLog is what a session saw of the brute: its round swings' times (any
// AttackN's 0x00B1), its specials' visuals (the default's, the single red
// swing's and any other), the times of the brute's 0x00DBs on the session's
// player, with the crit's figure apart, and every one of them in order.
type fightLog struct {
	swings, crits, reds, hits, critHits []time.Duration
	other                               map[uint32][]time.Duration
	order                               []string
}

var attackFXs = map[uint32]bool{
	HashResourceID("Attack1"): true, HashResourceID("Attack2"): true,
	HashResourceID("Attack3"): true, HashResourceID("Attack4"): true,
}

func (l *fightLog) take(r *critRig, d time.Duration, msgs [][]byte) {
	src := r.objectID(r.brute.ServerID)
	for _, c := range castsIn(msgs) {
		if c.caster != src {
			continue
		}
		switch {
		case c.fx == templateSpecialFX:
			l.crits = append(l.crits, d)
			l.order = append(l.order, fmt.Sprint("crit@", d))
		case c.fx == redSwingFX:
			l.reds = append(l.reds, d)
			l.order = append(l.order, fmt.Sprint("red@", d))
		case attackFXs[c.fx]:
			l.swings = append(l.swings, d)
			l.order = append(l.order, fmt.Sprint("swing@", d))
		default:
			if l.other == nil {
				l.other = map[uint32][]time.Duration{}
			}
			l.other[c.fx] = append(l.other[c.fx], d)
		}
	}
	for _, f := range damageIndications(msgs) {
		if f[0] != int64(src) {
			continue
		}
		if f[1] == -int64(r.figure) {
			l.critHits = append(l.critHits, d)
			l.order = append(l.order, fmt.Sprint("critHit@", d))
		} else {
			l.hits = append(l.hits, d)
			l.order = append(l.order, fmt.Sprint("hit@", d))
		}
	}
}

// run ticks the rig from..to (100 ms ticks, to not included), the players' hit points kept full,
// each tick's messages into its log; at, when set, is called before each tick.
func (r *critRig) run(from, to time.Duration, logs map[*Player]*fightLog, at func(d time.Duration)) {
	for d := from; d < to; d += 100 * time.Millisecond {
		if at != nil {
			at(d)
		}
		for p := range logs {
			p.HP = p.MaxHP
		}
		r.tick(d)
		for p, l := range logs {
			sess := r.w.findSessionByEntityIDLocked(p.ServerID)
			l.take(r, d, drain(sess))
		}
	}
}

func ds(ms ...int) string {
	out := make([]time.Duration, len(ms))
	for i, m := range ms {
		out[i] = time.Duration(m) * time.Millisecond
	}
	return fmt.Sprint(out)
}

// 1. The opening on one target: the crit begins on the first turn in reach and lands as its
// animation ends (2.7 s); the first normal hit comes 2.1 s after that (4.8 s: the round from 4.3 s),
// earlier than after a whole crit round (6.5 s). The crit is ready again 10 s after it began, in
// the middle of no round's hits (10 s, the round from 4.3 s over at 10.3 s): the round due at 10.3 s
// waits for it and its first hit lands with it at 12.7 s, after it in the same tick, the next round
// one round on (18.2 s). The crit at 20 s comes in the middle of that round: its last hit (20.6 s)
// lands on time inside the wind-up and the next round (24.2 s, first hit 24.7 s after the 22.7 s
// landing) is not late.
func TestTheOpeningCritAndTheRoundsBesideIt(t *testing.T) {
	r := newCritRig(t)
	p, _ := r.player("Hero", 2001.5, 100)
	p.AC = 1763
	r.fight(r.brute, p.ServerID)
	l := &fightLog{}
	r.run(0, 30*time.Second, map[*Player]*fightLog{p: l}, nil)
	if got, want := fmt.Sprint(l.crits), ds(0, 10000, 20000); got != want {
		t.Errorf("crits at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.critHits), ds(2700, 12700, 22700); got != want {
		t.Errorf("the crit's 296 at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.swings), ds(4300, 12700, 18200, 24200); got != want {
		t.Errorf("round swings at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.hits), ds(4800, 5300, 6000, 6700, 12700, 13200, 13900, 14600, 18700, 19200, 19900, 20600,
		24700, 25200, 25900, 26600); got != want {
		t.Errorf("normal hits at %s, want %s", got, want)
	}
	if !inOrder(l.order, "critHit@12.7s", "hit@12.7s") {
		t.Errorf("at 12.7 s the round's hit before the crit's: %v", l.order)
	}
}

// inOrder reports a before b in order, both there.
func inOrder(order []string, a, b string) bool {
	ia, ib := -1, -1
	for i, s := range order {
		if s == a && ia < 0 {
			ia = i
		}
		if s == b && ib < 0 {
			ib = i
		}
	}
	return ia >= 0 && ib > ia
}

// 1. On a slow body (four swings of 1.5 s: a 6 s animation, as long as its round) the opening's
// first hit comes when it did after a whole crit round, at 7 s: earlier than 2.1 s after the crit's
// 6 s landing.
func TestTheOpeningOnASlowBody(t *testing.T) {
	withBodySwings(t)
	r := newCritRig(t)
	r.brute.ModelID = testSlowBody
	p, _ := r.player("Hero", 2001.5, 100)
	p.AC = 1763
	r.fight(r.brute, p.ServerID)
	l := &fightLog{}
	r.run(0, 9*time.Second, map[*Player]*fightLog{p: l}, nil)
	if fmt.Sprint(l.crits) != ds(0) || fmt.Sprint(l.critHits) != ds(6000) {
		t.Errorf("crit at %v landing at %v, want 0 s and 6 s", l.crits, l.critHits)
	}
	if got, want := fmt.Sprint(l.swings), ds(6500); got != want {
		t.Errorf("the first round's swing at %s, want %s", got, want)
	}
	if len(l.hits) == 0 || l.hits[0] != 7*time.Second {
		t.Errorf("normal hits at %v, want the first at 7 s", l.hits)
	}
}

// 2. An aggro change during the opening crit's wind-up: the crit still lands on the first player
// (2.7 s); the new target's round begins as it lands, its first hit 0.5 s after (3.2 s); the first
// player takes no normal hit.
func TestTheOpeningWithATargetChangeInTheWindUp(t *testing.T) {
	r := newCritRig(t)
	p, _ := r.player("Hero", 2001.5, 100)
	q, _ := r.player("Other", 2001.5, 101)
	r.fight(r.brute, p.ServerID)
	lp, lq := &fightLog{}, &fightLog{}
	r.run(0, 8*time.Second, map[*Player]*fightLog{p: lp, q: lq}, func(d time.Duration) {
		if d == time.Second {
			r.fight(r.brute, q.ServerID)
		}
	})
	if fmt.Sprint(lp.critHits) != ds(2700) || len(lp.hits) != 0 {
		t.Errorf("the first player: the crit at %v, normal hits %v; want the crit at 2.7 s and none", lp.critHits, lp.hits)
	}
	if len(lq.critHits) != 0 || len(lq.hits) == 0 || lq.hits[0] != 3200*time.Millisecond {
		t.Errorf("the new target: crits %v, hits %v; want none and the first at 3.2 s", lq.critHits, lq.hits)
	}
	if fmt.Sprint(lq.swings) != ds(2700) {
		t.Errorf("the new target's swings at %v, want 2.7 s", lq.swings)
	}
}

// 3. An aggro change after the opening crit lands and before the first round (3.5 s): the new
// target's round begins at once; the first player takes no normal hit; the new target gets no
// opening crit (the clock runs on: the next at 10 s).
func TestTheOpeningWithATargetChangeBeforeTheFirstRound(t *testing.T) {
	r := newCritRig(t)
	p, _ := r.player("Hero", 2001.5, 100)
	q, _ := r.player("Other", 2001.5, 101)
	r.fight(r.brute, p.ServerID)
	lp, lq := &fightLog{}, &fightLog{}
	r.run(0, 11*time.Second, map[*Player]*fightLog{p: lp, q: lq}, func(d time.Duration) {
		if d == 3500*time.Millisecond {
			r.fight(r.brute, q.ServerID)
		}
	})
	if len(lp.hits) != 0 || fmt.Sprint(lp.critHits) != ds(2700) {
		t.Errorf("the first player: normal hits %v, the crit %v", lp.hits, lp.critHits)
	}
	if fmt.Sprint(lq.swings) != ds(3500, 9500) || len(lq.hits) == 0 || lq.hits[0] != 4*time.Second {
		t.Errorf("the new target: swings %v, hits %v; want rounds from 3.5 s and 9.5 s, the first hit at 4 s", lq.swings, lq.hits)
	}
	var after []time.Duration // its crits seen since it turned (the opening's at the first player was seen too)
	for _, d := range lq.crits {
		if d >= 3500*time.Millisecond {
			after = append(after, d)
		}
	}
	if fmt.Sprint(after) != ds(10000) {
		t.Errorf("crits after the change at %v, want only 10 s", after)
	}
}

// 4 and 5. A crit in the middle of a round, before its first hit (every 10.5 s: at 10.5 s, the
// round from 10.3 s): that first hit waits and lands with the crit at 13.2 s, after it, the round set
// back to 12.7 s, the next one round on (18.7 s). Then a crit at 21 s, in the round from 18.7 s
// after its first hits: its last hit (21.1 s) lands on time, inside the wind-up, and the next round
// (24.7 s) is not late, its first hit (25.2 s) after the 23.7 s landing.
func TestACritInTheMiddleOfARound(t *testing.T) {
	r := newCritRigWith(t, 40, `'Critical Hit', 0, 5555, 0, 10.5, 0, 0`)
	p, _ := r.player("Hero", 2001.5, 100)
	p.AC = 1763
	r.fight(r.brute, p.ServerID)
	l := &fightLog{}
	r.run(0, 26*time.Second, map[*Player]*fightLog{p: l}, nil)
	if got, want := fmt.Sprint(l.crits), ds(0, 10500, 21000); got != want {
		t.Errorf("crits at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.critHits), ds(2700, 13200, 23700); got != want {
		t.Errorf("crit hits at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.swings), ds(4300, 10300, 18700, 24700); got != want {
		t.Errorf("round swings at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.hits), ds(4800, 5300, 6000, 6700, 13200, 13700, 14400, 15100, 19200, 19700, 20400, 21100,
		25200, 25700); got != want {
		t.Errorf("normal hits at %s, want %s", got, want)
	}
	if !inOrder(l.order, "critHit@13.2s", "hit@13.2s") {
		t.Errorf("at 13.2 s the round's hit before the crit's: %v", l.order)
	}
}

// 6. A round due in the last 0.5 s of a wind-up (every 7.8 s: the crit lands at 10.5 s, the round
// due at 10.3 s) begins as the crit lands, keeping its due time: its first hit at 10.8 s, not 10.5 s.
func TestARoundDueAtAWindUpsEndKeepsItsTime(t *testing.T) {
	r := newCritRigWith(t, 40, `'Critical Hit', 0, 5555, 0, 7.8, 0, 0`)
	p, _ := r.player("Hero", 2001.5, 100)
	p.AC = 1763
	r.fight(r.brute, p.ServerID)
	l := &fightLog{}
	r.run(0, 12*time.Second, map[*Player]*fightLog{p: l}, nil)
	if got, want := fmt.Sprint(l.crits), ds(0, 7800); got != want {
		t.Errorf("crits at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.swings), ds(4300, 10500); got != want {
		t.Errorf("round swings at %s, want %s (the second sent as the crit lands)", got, want)
	}
	if got, want := fmt.Sprint(l.hits), ds(4800, 5300, 6000, 6700, 10800, 11300); got != want {
		t.Errorf("normal hits at %s, want %s", got, want)
	}
}

// 6. A wind-up longer than a round holds back one round only: a slow body's 6 s crit at level 15
// (Attack1: a 3.2 s round, its hit at 0.5 s). The opening's first hit at 7 s (the round from 6.5 s),
// the next round from 9.7 s; the crit at 10 s, before that round's hit, lands at 16 s: the round
// waits, set back to 15.5 s, its hit with the crit, and the next follows at 18.7 s (the rounds due
// at 12.9 s and 16.1 s are not both held: one round waited).
func TestALongWindUpHoldsOneRound(t *testing.T) {
	withBodySwings(t)
	r := newCritRigWith(t, 15, `'Critical Hit', 0, 5555, 0, 10, 0, 0`)
	r.brute.ModelID = testSlowBody
	p, _ := r.player("Hero", 2001.5, 100)
	p.AC = 1763
	r.fight(r.brute, p.ServerID)
	l := &fightLog{}
	r.run(0, 20*time.Second, map[*Player]*fightLog{p: l}, nil)
	if got, want := fmt.Sprint(l.critHits), ds(6000, 16000); got != want {
		t.Errorf("crit hits at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.hits), ds(7000, 16000, 19200); got != want {
		t.Errorf("normal hits at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.swings), ds(6500, 9700, 18700); got != want {
		t.Errorf("round swings at %s, want %s", got, want)
	}
}

// twoHitBody's swings: bare-handed, Attack2 is actions 22 then 23, the red swing 23.
const testTwoHitBody = 0x0A000003

func withTwoHitBody(t *testing.T, ms int) {
	t.Helper()
	was := bodySwings.Load()
	t.Cleanup(func() { bodySwings.Store(was) })
	d := time.Duration(ms) * time.Millisecond
	SetBodySwings(map[uint32]BodySwings{testTwoHitBody: {Actions: map[int]time.Duration{22: d, 23: d, 24: d, 25: d}}})
}

// 7. A two-hit creature (level 25: Attack2, a 4 s round, hits at 0.5 and 1.5 s): its crit's hit
// lands 2 s after it begins, and it shows as a single red swing as it begins and another as it
// lands, never the default visual. A body the server does not know: each swing 0.675 s. The
// opening's first hit 2.1 s after the 2 s landing (4.1 s; the round from 3.6 s). The crit at 10 s
// lands at 12 s, the round due at 11.6 s beginning then; its swing shown after the red one (12.7 s).
func TestATwoHitCreaturesCrit(t *testing.T) {
	r := newCritRigWith(t, 25, `'Critical Hit', 0, 5555, 0, 10, 0, 0`)
	p, _ := r.player("Hero", 2001.5, 100)
	r.fight(r.brute, p.ServerID)
	l := &fightLog{}
	r.run(0, 13*time.Second, map[*Player]*fightLog{p: l}, nil)
	if len(l.crits) != 0 {
		t.Errorf("the default visual at %v", l.crits)
	}
	if got, want := fmt.Sprint(l.reds), ds(0, 2000, 10000, 12000); got != want {
		t.Errorf("red swings at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.critHits), ds(2000, 12000); got != want {
		t.Errorf("crit hits at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.swings), ds(3600, 7600, 12700); got != want {
		t.Errorf("round swings at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.hits), ds(4100, 5100, 8100, 9100, 12100); got != want {
		t.Errorf("normal hits at %s, want %s", got, want)
	}
}

// 7. On a body whose swings are 1.5 s each, the swings play in turn: the round's at 7.6 s plays 3 s,
// so the crit's first red swing (its time 10 s) waits until 10.6 s, the second (12 s) until 12.1 s
// and the round's then due (12 s) until 13.6 s; the crit's hit lands at 12 s all the same.
func TestATwoHitCreaturesSwingsWait(t *testing.T) {
	withTwoHitBody(t, 1500)
	r := newCritRigWith(t, 25, `'Critical Hit', 0, 5555, 0, 10, 0, 0`)
	r.brute.ModelID = testTwoHitBody
	p, _ := r.player("Hero", 2001.5, 100)
	r.fight(r.brute, p.ServerID)
	l := &fightLog{}
	r.run(0, 14*time.Second, map[*Player]*fightLog{p: l}, nil)
	if got, want := fmt.Sprint(l.critHits), ds(2000, 12000); got != want {
		t.Errorf("crit hits at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.reds), ds(0, 2000, 10600, 12100); got != want {
		t.Errorf("red swings at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.swings), ds(3600, 7600, 13600); got != want {
		t.Errorf("round swings at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.hits), ds(4100, 5100, 8100, 9100, 12100, 13100); got != want {
		t.Errorf("normal hits at %s, want %s (none moved by a swing shown late)", got, want)
	}
}

// 7. Swings of 4 s: a swing message that would go out more than 3 s late is dropped. The opening's
// red swings at 0 and 4 s (2 s late), the round's of 3.6 s dropped (it would go at 8 s), the next
// round's (7.6 s) at 8 s; the crit at 10 s and its round of 12 s all too late behind it; the round of
// 15.6 s at 16 s. The hits are where they always were.
func TestATwoHitCreaturesLateSwingsAreDropped(t *testing.T) {
	withTwoHitBody(t, 4000)
	r := newCritRigWith(t, 25, `'Critical Hit', 0, 5555, 0, 10, 0, 0`)
	r.brute.ModelID = testTwoHitBody
	p, _ := r.player("Hero", 2001.5, 100)
	r.fight(r.brute, p.ServerID)
	l := &fightLog{}
	r.run(0, 17*time.Second, map[*Player]*fightLog{p: l}, nil)
	if got, want := fmt.Sprint(l.reds), ds(0, 4000); got != want {
		t.Errorf("red swings at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.swings), ds(8000, 16000); got != want {
		t.Errorf("round swings at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.critHits), ds(2000, 12000); got != want {
		t.Errorf("crit hits at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.hits), ds(4100, 5100, 8100, 9100, 12100, 13100, 16100); got != want {
		t.Errorf("normal hits at %s, want %s", got, want)
	}
}

// 8. The other creatures' crits keep their hit's time and visual: a four-hit one's at the end of its
// four swings (2.7 s on a body not known), a one-hit one's the same; a two-hit creature that shoots,
// or whose special has a visual of its own (a shot: 0.7 s), as before.
func TestOtherCreaturesCritsKeepTheirTimes(t *testing.T) {
	const shot = 0x45EAC4A3
	for _, c := range []struct {
		what   string
		level  int
		fx     uint32
		shoots bool
		lands  time.Duration
	}{
		{"four hits", 40, 0, false, critSwingDefault},
		{"one hit", 15, 0, false, critSwingDefault},
		{"two hits, shooting", 25, 0, true, critSwingDefault},
		{"two hits, a visual of its own", 25, shot, false, 700 * time.Millisecond},
	} {
		r := newCritRigWith(t, c.level, fmt.Sprintf(`'Critical Hit', 0, 5555, 0, 10, 0, %d`, c.fx))
		if c.shoots {
			r.db.Exec(`UPDATE classtemplates SET class = ? WHERE name = 'twin'`, classRanger)
			r.assign("gnoll brute", "twin")
			r.brute.PrimaryWeapon, r.brute.SecondaryWeapon, r.brute.SecondaryType = 0, 77, 7
			if !npcShoots(r.brute) {
				t.Fatalf("%s: the brute does not shoot", c.what)
			}
		}
		p, _ := r.player("Hero", 2001.5, 100)
		r.fight(r.brute, p.ServerID)
		l := &fightLog{}
		r.run(0, 4*time.Second, map[*Player]*fightLog{p: l}, nil)
		want := templateSpecialFX
		if c.fx != 0 {
			want = c.fx
		}
		var seen []time.Duration
		if want == templateSpecialFX {
			seen = l.crits
		} else {
			seen = l.other[want]
		}
		if fmt.Sprint(seen) != ds(0) || len(l.reds) != 0 {
			t.Errorf("%s: its visual at %v, red swings %v; want the visual at 0 s and none", c.what, seen, l.reds)
		}
		if fmt.Sprint(l.critHits) != fmt.Sprint([]time.Duration{c.lands}) {
			t.Errorf("%s: its hit at %v, want %v", c.what, l.critHits, c.lands)
		}
	}
}

// 9. No special overlaps another: a chance special (every round, 1 s after its last hit) due while
// the crit winds up waits for it, and is lost when the wind-up outlasts its 1 s; the crit ready
// while a chance special winds up waits for that one's hit.
func TestNoSpecialOverlapsAnother(t *testing.T) {
	// a crit every 7 s: at 7 s, landing 9.7 s; the round from 4.3 s's chance due at 7.7 s is lost
	// (1 s on, still winding); the round from 10.3 s's at 13.7 s begins, and the crit ready at 14 s
	// waits for its hit.
	r := newCritRigWith(t, 40, `'Critical Hit', 0, 5555, 100, 7, 0, 0`)
	p, _ := r.player("Hero", 2001.5, 100)
	p.AC = 1763
	r.fight(r.brute, p.ServerID)
	l := &fightLog{}
	r.run(0, 15*time.Second, map[*Player]*fightLog{p: l}, nil)
	if got, want := fmt.Sprint(l.crits), ds(0, 7000, 13700); got != want {
		t.Errorf("specials at %s, want %s", got, want)
	}
	noOverlap(t, l)
	// a crit every 8 s: the chance special at 7.7 s winds up until 10.4 s; the crit ready at 8 s
	// begins as it lands
	r = newCritRigWith(t, 40, `'Critical Hit', 0, 5555, 100, 8, 0, 0`)
	p, _ = r.player("Hero", 2001.5, 100)
	p.AC = 1763
	r.fight(r.brute, p.ServerID)
	l = &fightLog{}
	r.run(0, 11*time.Second, map[*Player]*fightLog{p: l}, nil)
	if got, want := fmt.Sprint(l.crits), ds(0, 7700, 10400); got != want {
		t.Errorf("specials at %s, want %s", got, want)
	}
	noOverlap(t, l)
}

// noOverlap fails when one of the brute's specials began before the last one's hit landed.
func noOverlap(t *testing.T, l *fightLog) {
	t.Helper()
	for i := 1; i < len(l.crits) && i <= len(l.critHits); i++ {
		if l.crits[i] < l.critHits[i-1] {
			t.Errorf("a special at %v, the one before landing at %v", l.crits[i], l.critHits[i-1])
		}
	}
}

// 9. A casting creature begins no crit: one whose cast holds it from the fight's start fights its
// rounds as ever, and its crit begins as the hold ends (3 s), a later crit: no opening wait.
func TestACastingCreatureBeginsNoCrit(t *testing.T) {
	r := newCritRig(t)
	p, _ := r.player("Hero", 2001.5, 100)
	p.AC = 1763
	r.fight(r.brute, p.ServerID)
	r.brute.fight().busy = r.at(3 * time.Second)
	l := &fightLog{}
	r.run(0, 7*time.Second, map[*Player]*fightLog{p: l}, nil)
	if got, want := fmt.Sprint(l.crits), ds(3000); got != want {
		t.Errorf("crits at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.hits), ds(500, 1000, 1700, 2400, 6500); got != want {
		t.Errorf("normal hits at %s, want %s (the round from 0, the next as ever)", got, want)
	}
}

// 9. Stepping away does not dodge a crit begun: it lands on the player out of reach. A crit is still
// dropped for its old reasons (here its creature's death).
func TestSteppingAwayDoesNotDodgeACrit(t *testing.T) {
	r := newCritRig(t)
	p, _ := r.player("Hero", 2001.5, 100)
	r.fight(r.brute, p.ServerID)
	l := &fightLog{}
	r.run(0, 4*time.Second, map[*Player]*fightLog{p: l}, func(d time.Duration) {
		if d == 100*time.Millisecond {
			r.brute.Effects = append(r.brute.Effects, &ActiveEffect{Name: "Root", Root: true, Until: r.at(10 * time.Second)})
			p.X = r.brute.X + 15
		}
	})
	if fmt.Sprint(l.crits) != ds(0) || fmt.Sprint(l.critHits) != ds(2700) {
		t.Errorf("the crit at %v landing at %v, want 0 s and 2.7 s", l.crits, l.critHits)
	}
	r = newCritRig(t)
	p, _ = r.player("Hero", 2001.5, 100)
	r.fight(r.brute, p.ServerID)
	l = &fightLog{}
	r.run(0, 4*time.Second, map[*Player]*fightLog{p: l}, func(d time.Duration) {
		if d == time.Second {
			r.brute.Dead = true
		}
	})
	if fmt.Sprint(l.crits) != ds(0) || len(l.critHits) != 0 {
		t.Errorf("a dead creature's crit: begun %v, landed %v", l.crits, l.critHits)
	}
}

// A crit waits for reach: a creature rooted away from its player counts no time on its clock and
// begins no crit; on its first turn in reach the crit begins.
func TestACritWaitsForReach(t *testing.T) {
	r := newCritRig(t)
	p, _ := r.player("Hero", 2016.5, 100)
	r.brute.Effects = append(r.brute.Effects, &ActiveEffect{Name: "Root", Root: true, Until: r.at(time.Hour)})
	r.fight(r.brute, p.ServerID)
	l := &fightLog{}
	r.run(0, 3*time.Second, map[*Player]*fightLog{p: l}, nil)
	if len(l.crits) != 0 || len(l.swings) != 0 {
		t.Fatalf("out of reach: crits %v, swings %v", l.crits, l.swings)
	}
	p.X = r.brute.X + 1.5
	r.run(3*time.Second, 6*time.Second, map[*Player]*fightLog{p: l}, nil)
	if got, want := fmt.Sprint(l.crits), ds(3000); got != want {
		t.Errorf("crits at %s, want %s: the first turn in reach", got, want)
	}
}

// 10. The same rules against a player's pet: the opening crit on it and its first round 2.1 s after
// the crit lands; a later crit's waiting round; and a target change in the wind-up to the pet's
// owner, whose round begins as the crit lands.
func TestCritRulesOnAPet(t *testing.T) {
	r := newCritRig(t)
	owner, sess := r.player("Owner", 2001.5, 101)
	pet := &NPC{ServerID: 3000, Name: "skeleton", Level: 40, HP: 1000000, MaxHP: 1000000, X: 2001.5, Y: 10, Z: 100, Owner: owner.ServerID}
	r.w.NPCs[pet.ServerID] = pet
	r.w.SpatialIndex.Insert(pet.ServerID, pet.X, pet.Z)
	r.fight(r.brute, pet.ServerID)
	l := &fightLog{}
	taken := map[time.Duration]int{}
	hp := pet.HP
	for d := time.Duration(0); d < 20*time.Second; d += 100 * time.Millisecond {
		r.tick(d)
		l.take(r, d, drain(sess))
		taken[d] = hp - pet.HP
		hp = pet.HP
	}
	if got, want := fmt.Sprint(l.crits), ds(0, 10000); got != want {
		t.Errorf("crits on the pet at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.swings), ds(4300, 12700, 18200); got != want {
		t.Errorf("round swings at the pet at %s, want %s", got, want)
	}
	for _, at := range []time.Duration{2700 * time.Millisecond, 12700 * time.Millisecond} {
		if taken[at] < 296 {
			t.Errorf("the pet took %d at %v, want the crit's 296 and more", taken[at], at)
		}
	}
	for at := time.Duration(0); at < 4800*time.Millisecond; at += 100 * time.Millisecond {
		if n := taken[at]; n != 0 && at != 2700*time.Millisecond {
			t.Errorf("the pet took %d at %v, before the opening's first hit (4.8 s)", n, at)
		}
	}

	// the target change in the opening's wind-up, from the pet to its owner
	r = newCritRig(t)
	owner, sess = r.player("Owner", 2001.5, 101)
	pet = &NPC{ServerID: 3000, Name: "skeleton", Level: 40, HP: 1000000, MaxHP: 1000000, X: 2001.5, Y: 10, Z: 100, Owner: owner.ServerID}
	r.w.NPCs[pet.ServerID] = pet
	r.w.SpatialIndex.Insert(pet.ServerID, pet.X, pet.Z)
	r.fight(r.brute, pet.ServerID)
	l = &fightLog{}
	var petHit []time.Duration
	hp = pet.HP
	for d := time.Duration(0); d < 5*time.Second; d += 100 * time.Millisecond {
		if d == time.Second {
			r.fight(r.brute, owner.ServerID)
		}
		owner.HP = owner.MaxHP
		r.tick(d)
		l.take(r, d, drain(sess))
		if pet.HP != hp {
			petHit = append(petHit, d)
		}
		hp = pet.HP
	}
	if fmt.Sprint(petHit) != ds(2700) {
		t.Errorf("the pet hit at %v, want only the crit at 2.7 s", petHit)
	}
	if len(l.hits) == 0 || l.hits[0] != 3200*time.Millisecond {
		t.Errorf("the owner's hits at %v, want the first at 3.2 s", l.hits)
	}
}

// Every new engagement opens with the crit: a fight ended (its enemy gone, the fight forgotten) and
// begun again at once, mid-way through the crit's 10 s, opens with the crit again. A target changed
// inside the fight is no new engagement: the crit's clock runs on.
func TestEveryEngagementOpensWithTheCrit(t *testing.T) {
	r := newCritRig(t)
	p, _ := r.player("Hero", 2001.5, 100)
	q, _ := r.player("Other", 2001.5, 101)
	r.fight(r.brute, p.ServerID)
	l, lq := &fightLog{}, &fightLog{}
	r.run(0, 4*time.Second, map[*Player]*fightLog{p: l}, nil)
	// the fight ends: no enemy, the next tick puts it away; a new one begins
	r.brute.CurrentEnemy, r.brute.Threats = 0, nil
	r.run(4*time.Second, 4100*time.Millisecond, map[*Player]*fightLog{p: &fightLog{}}, nil)
	r.fight(r.brute, p.ServerID)
	r.run(4100*time.Millisecond, 7*time.Second, map[*Player]*fightLog{p: l, q: &fightLog{}}, nil)
	if got, want := fmt.Sprint(l.crits), ds(0, 4100); got != want {
		t.Errorf("crits at %s, want %s (the second fight's opening at 4.1 s)", got, want)
	}
	// the target changes at 7 s, after the crit landed (6.8 s): the new round at once, no crit
	r.fight(r.brute, q.ServerID)
	r.run(7*time.Second, 12*time.Second, map[*Player]*fightLog{q: lq}, nil)
	if len(lq.crits) != 0 || fmt.Sprint(lq.swings) != ds(7000) {
		t.Errorf("after the target change: crits %v, swings %v; want none and the round at 7 s", lq.crits, lq.swings)
	}
	// its clock ran on: ready at 14.1 s (10 s after 4.1 s)
	r.run(12*time.Second, 20*time.Second, map[*Player]*fightLog{q: lq}, nil)
	if got, want := fmt.Sprint(lq.crits), ds(14100); got != want {
		t.Errorf("crits on the new target at %s, want %s", got, want)
	}
}
