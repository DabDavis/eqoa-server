package entity

import (
	"fmt"
	"testing"
	"time"
)

// critRig is the template rig's Gnoll Brute at level 40 (Attack4: a round every
// 6 s, hits at 0, 1, 2 and 3 s) on a template whose Critical Hit is ready
// every 10 s, no jitter, 7.4 a level (296 at 40). Its body is not one the server
// knows, so a crit's hit lands critHitDefault (1.35 s: the 1.4 s tick) after it
// begins, two of the four swings of its animation (critSwingDefault, 2.7 s).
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

// tickOf is the first of the rigs' 100 ms ticks at or after d: when what is due at d is seen.
func tickOf(d time.Duration) time.Duration {
	const tick = 100 * time.Millisecond
	return (d + tick - 1) / tick * tick
}

func ds(ms ...int) string {
	out := make([]time.Duration, len(ms))
	for i, m := range ms {
		out[i] = time.Duration(m) * time.Millisecond
	}
	return fmt.Sprint(out)
}

// 1. The opening on one target: the crit begins on the first turn in reach, and the fight's first
// round begins on that same turn, its swing after the crit's visual; the round's hits land at their
// times (0, 1, 2, 3 s) straight through the crit's wind-up, the crit landing among them, after two of
// its swings (1.35 s: the 1.4 s tick), between the second and third, as on film. Nothing is held
// back: the next round comes on time (6 s). The crit is ready again 10 s after it began, in no
// round's hits (the round from 6 s over at 9 s), and lands at 11.4 s before the round due at 12 s,
// which is on time. The crit at 20 s comes in the middle of the round from 18 s: its last hit (21 s)
// lands on time inside the wind-up (to 21.4 s) and the next round (24 s) is not late.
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
	if got, want := fmt.Sprint(l.critHits), ds(1400, 11400, 21400); got != want {
		t.Errorf("the crit's 296 at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.swings), ds(0, 6000, 12000, 18000, 24000); got != want {
		t.Errorf("round swings at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.hits), ds(0, 1000, 2000, 3000, 6000, 7000, 8000, 9000, 12000, 13000, 14000, 15000,
		18000, 19000, 20000, 21000, 24000, 25000, 26000, 27000); got != want {
		t.Errorf("normal hits at %s, want %s", got, want)
	}
	if !inOrder(l.order, "crit@0s", "swing@0s") || !inOrder(l.order, "hit@1s", "critHit@1.4s") ||
		!inOrder(l.order, "critHit@1.4s", "hit@2s") {
		t.Errorf("the opening: want the crit's visual, the round's swing, then the crit's hit between its second and third hits: %v", l.order)
	}
	if !inOrder(l.order, "crit@20s", "hit@21s") || !inOrder(l.order, "hit@21s", "critHit@21.4s") {
		t.Errorf("the crit at 20 s: want the round's last hit inside its wind-up: %v", l.order)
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

// 1. On a slow body (four swings of 1.5 s: a 6 s animation, as long as its round) the opening crit
// lands after two of them (3 s), with the first round's last hit (3 s): that round began with the
// crit and lands whole at its times, and the next comes on time (6 s), nothing held back.
func TestTheOpeningOnASlowBody(t *testing.T) {
	withBodySwings(t)
	r := newCritRig(t)
	r.brute.ModelID = testSlowBody
	p, _ := r.player("Hero", 2001.5, 100)
	p.AC = 1763
	r.fight(r.brute, p.ServerID)
	l := &fightLog{}
	r.run(0, 9*time.Second, map[*Player]*fightLog{p: l}, nil)
	if fmt.Sprint(l.crits) != ds(0) || fmt.Sprint(l.critHits) != ds(3000) {
		t.Errorf("crit at %v landing at %v, want 0 s and 3 s", l.crits, l.critHits)
	}
	if got, want := fmt.Sprint(l.swings), ds(0, 6000); got != want {
		t.Errorf("round swings at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.hits), ds(0, 1000, 2000, 3000, 6000, 7000, 8000); got != want {
		t.Errorf("normal hits at %s, want %s", got, want)
	}
}

// 1. The opening as the live game's four-hit creatures fought it (2026-12-01): on a body as the
// filmed ancient gharial's (bare-handed swings of 750 and 900 ms: its crit lands after those two,
// 1.65 s in), the crit's visual and the first round's swing both at 0 s, the round's hits at 0, 1, 2
// and 3 s (on film 0, 0.93 and 1.87 s), the crit's damage at the first tick at or after 1.65 s
// (1.7 s), after the second hit and before the third (on film about 1.5 s, between them), and the
// next round's swing on time at 6 s.
func TestTheOpeningLikeLive(t *testing.T) {
	withBareBody(t, testFilmedBody, 750, 900, 750, 900)
	r := newCritRig(t)
	r.brute.ModelID = testFilmedBody
	if d, a := critSwing(r.brute, templateSpecialFX), critAnimation(r.brute, templateSpecialFX); d != 1650*time.Millisecond ||
		a != 3300*time.Millisecond {
		t.Fatalf("the crit's hit %v into its %v animation, want 1.65 s into 3.3 s", d, a)
	}
	p, _ := r.player("Hero", 2001.5, 100)
	p.AC = 1763
	r.fight(r.brute, p.ServerID)
	l := &fightLog{}
	r.run(0, 7*time.Second, map[*Player]*fightLog{p: l}, nil)
	if got, want := fmt.Sprint(l.crits), ds(0); got != want {
		t.Errorf("the crit's visual at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.swings), ds(0, 6000); got != want {
		t.Errorf("round swings at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.hits), ds(0, 1000, 2000, 3000, 6000); got != want {
		t.Errorf("normal hits at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.critHits), fmt.Sprint([]time.Duration{tickOf(1650 * time.Millisecond)}); got != want {
		t.Errorf("the crit's 296 at %s, want %s", got, want)
	}
	if !inOrder(l.order, "crit@0s", "swing@0s") || !inOrder(l.order, "hit@1s", "critHit@1.7s") ||
		!inOrder(l.order, "critHit@1.7s", "hit@2s") {
		t.Errorf("want the crit's visual, the round's swing, its two hits, the crit's hit, then its third: %v", l.order)
	}
}

// 2. An aggro change during the opening crit's wind-up (1 s): the crit still lands on the first
// player (1.4 s); the round goes on at the new target, its hits left at their times (1, 2 and 3 s) and
// the next round on time (6 s); the first player took only the first round's first hit (0 s). No second opening crit: the clock runs on (the next at 10 s).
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
	if fmt.Sprint(lp.critHits) != ds(1400) || fmt.Sprint(lp.hits) != ds(0) {
		t.Errorf("the first player: the crit at %v, normal hits %v; want the crit at 1.4 s and a hit at 0 s", lp.critHits, lp.hits)
	}
	if len(lq.critHits) != 0 || fmt.Sprint(lq.hits) != ds(1000, 2000, 3000, 6000, 7000) {
		t.Errorf("the new target: crits %v, hits %v; want none and hits from 1 s", lq.critHits, lq.hits)
	}
	// the swings it sees: the first round's at the first player (0 s), then its own
	if fmt.Sprint(lq.swings) != ds(0, 6000) {
		t.Errorf("the new target's swings at %v, want 0 and 6 s", lq.swings)
	}
	if fmt.Sprint(lq.crits) != ds(0) {
		t.Errorf("crits seen by the new target at %v, want only the opening's at the first player (0 s)", lq.crits)
	}
}

// 3. An aggro change after the opening crit lands and the first round's hits, before the second round
// (3.5 s): the new target's round begins when the next was due (6 s), the round's rest kept; the first
// player took the first round whole and takes no more normal hits; the new target gets no opening
// crit (the clock runs on: the next at 10 s).
func TestTheOpeningWithATargetChangeBeforeTheSecondRound(t *testing.T) {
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
	if fmt.Sprint(lp.hits) != ds(0, 1000, 2000, 3000) || fmt.Sprint(lp.critHits) != ds(1400) {
		t.Errorf("the first player: normal hits %v, the crit %v", lp.hits, lp.critHits)
	}
	// the swings it sees: the first round's at the first player (0 s), then its own
	if fmt.Sprint(lq.swings) != ds(0, 6000) || fmt.Sprint(lq.hits) != ds(6000, 7000, 8000, 9000) {
		t.Errorf("the new target: swings %v, hits %v; want the round and its hits from 6 s", lq.swings, lq.hits)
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

// 4 and 5. A later crit in the middle of a round, after its first hit (every 12.2 s: at 12.2 s, the
// round from 12 s, whose first hit came with its swing): its other hits (13, 14 and 15 s) land on
// time, the first inside the wind-up (to 13.55 s), and the next round (18 s) is not late. And a crit
// before a round's first hit, which only a shooting creature's round has (its first arrow 0.5 s in:
// npcShotHits): a level 40 ranger's crit every 10.2 s, at 10.2 s in the round from 10 s, holds that
// arrow, which lands with the crit at 11.6 s (11.55 s), after it in the same tick, the round set back
// to 11.05 s, its second arrow (12.1 s) and the next round (16.05 s: the 16.1 s tick) following from
// there.
func TestACritInTheMiddleOfARound(t *testing.T) {
	r := newCritRigWith(t, 40, `'Critical Hit', 0, 5555, 0, 12.2, 0, 0`)
	p, _ := r.player("Hero", 2001.5, 100)
	p.AC = 1763
	r.fight(r.brute, p.ServerID)
	l := &fightLog{}
	r.run(0, 21*time.Second, map[*Player]*fightLog{p: l}, nil)
	if got, want := fmt.Sprint(l.crits), ds(0, 12200); got != want {
		t.Errorf("after its first hit: crits at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.critHits), ds(1400, 13600); got != want {
		t.Errorf("after its first hit: crit hits at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.swings), ds(0, 6000, 12000, 18000); got != want {
		t.Errorf("after its first hit: round swings at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.hits), ds(0, 1000, 2000, 3000, 6000, 7000, 8000, 9000, 12000, 13000, 14000, 15000,
		18000, 19000, 20000); got != want {
		t.Errorf("after its first hit: normal hits at %s, want %s", got, want)
	}
	if !inOrder(l.order, "hit@12s", "crit@12.2s") || !inOrder(l.order, "crit@12.2s", "hit@13s") ||
		!inOrder(l.order, "hit@13s", "critHit@13.6s") {
		t.Errorf("want the round's second hit inside the crit's wind-up: %v", l.order)
	}

	r = newCritRigWith(t, 40, `'Critical Hit', 0, 5555, 0, 10.2, 0, 0`)
	r.shooting(t)
	p, _ = r.player("Hero", 2001.5, 100)
	p.AC = 1763
	r.fight(r.brute, p.ServerID)
	l = &fightLog{}
	r.run(0, 18*time.Second, map[*Player]*fightLog{p: l}, nil)
	if got, want := fmt.Sprint(l.crits), ds(0, 10200); got != want {
		t.Errorf("before its first arrow: crits at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.critHits), ds(1400, 11600); got != want {
		t.Errorf("before its first arrow: crit hits at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.other[range4FX]), ds(0, 5000, 10000, 16100); got != want {
		t.Errorf("before its first arrow: round swings at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.hits), ds(500, 1000, 5500, 6000, 11600, 12100, 16600, 17100); got != want {
		t.Errorf("before its first arrow: arrows at %s, want %s", got, want)
	}
	if !inOrder(l.order, "critHit@11.6s", "hit@11.6s") {
		t.Errorf("at 11.6 s the round's arrow before the crit's: %v", l.order)
	}
}

// range4FX is a level 35 and up shooter's round swing (Range4), which fightLog keeps in other.
var range4FX = HashResourceID("Range4")

// shooting makes the brute a ranger with a bow: at level 40 Range4, a round every 5 s, its two
// arrows 0.5 and 1 s in (npcShotHits), the first not with its swing.
func (r *critRig) shooting(t *testing.T) {
	t.Helper()
	r.db.Exec(`UPDATE classtemplates SET class = ? WHERE name = 'twin'`, classRanger)
	r.assign("gnoll brute", "twin")
	r.brute.PrimaryWeapon, r.brute.SecondaryWeapon, r.brute.SecondaryType = 0, 77, 7
	if !npcShoots(r.brute) {
		t.Fatal("the brute does not shoot")
	}
	if _, delay, fx, hits := npcRound(r.brute); delay != 5*time.Second || fx != range4FX || fmt.Sprint(hits) != ds(500, 1000) {
		t.Fatalf("the ranger's round: %v, %08X, arrows %v", delay, fx, hits)
	}
}

// 6. A round due in the last 0.5 s of a later crit's wind-up begins as the crit lands, keeping its
// due time when its first hit falls after the landing: a shooting creature's (its first arrow 0.5 s
// in: npcShotHits; a melee round's first hit comes with its swing, so such a round begins as the crit
// lands, its first hit with it: TestALongWindUpHoldsOneRound). A level 40 ranger's crit every 9 s
// lands at 10.4 s (10.35 s), inside the round due at 10 s: that round begins then (its swing at
// 10.4 s), its arrows at 10.5 and 11 s, not 0.5 s after the landing, and the next round at 15 s.
func TestARoundDueAtAWindUpsEndKeepsItsTime(t *testing.T) {
	r := newCritRigWith(t, 40, `'Critical Hit', 0, 5555, 0, 9, 0, 0`)
	r.shooting(t)
	p, _ := r.player("Hero", 2001.5, 100)
	p.AC = 1763
	r.fight(r.brute, p.ServerID)
	l := &fightLog{}
	r.run(0, 17*time.Second, map[*Player]*fightLog{p: l}, nil)
	if got, want := fmt.Sprint(l.crits), ds(0, 9000); got != want {
		t.Errorf("crits at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.critHits), ds(1400, 10400); got != want {
		t.Errorf("crit hits at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.other[range4FX]), ds(0, 5000, 10400, 15000); got != want {
		t.Errorf("round swings at %s, want %s (the third sent as the crit lands)", got, want)
	}
	if got, want := fmt.Sprint(l.hits), ds(500, 1000, 5500, 6000, 10500, 11000, 15500, 16000); got != want {
		t.Errorf("arrows at %s, want %s", got, want)
	}
}

// 6. A later crit's wind-up longer than a round holds back one round only: a long body's 6 s crit
// (two swings of 3 s) at level 15 (Attack1: a 3.2 s round, its hit with its swing). The opening crit's
// 6 s wind-up holds none: rounds from 0, 3.2, 6.4 and 9.6 s; the crit at 10 s lands at 16 s: the
// rounds due at 12.8 s and 16 s are not both held, one round waits and begins as the crit lands
// (16 s), its hit with the crit, after it, and the next follows at 19.2 s.
func TestALongWindUpHoldsOneRound(t *testing.T) {
	withBareBody(t, testLongBody, 3000, 3000, 3000, 3000)
	r := newCritRigWith(t, 15, `'Critical Hit', 0, 5555, 0, 10, 0, 0`)
	r.brute.ModelID = testLongBody
	p, _ := r.player("Hero", 2001.5, 100)
	p.AC = 1763
	r.fight(r.brute, p.ServerID)
	l := &fightLog{}
	r.run(0, 20*time.Second, map[*Player]*fightLog{p: l}, nil)
	if got, want := fmt.Sprint(l.critHits), ds(6000, 16000); got != want {
		t.Errorf("crit hits at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.hits), ds(0, 3200, 6400, 9600, 16000, 19200); got != want {
		t.Errorf("normal hits at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.swings), ds(0, 3200, 6400, 9600, 16000, 19200); got != want {
		t.Errorf("round swings at %s, want %s", got, want)
	}
	if !inOrder(l.order, "critHit@16s", "hit@16s") {
		t.Errorf("at 16 s the round's hit before the crit's: %v", l.order)
	}
}

// 6. Only the opening crit's wind-up holds no round: a chance special begun after it holds rounds
// as any later special's does. A long body (two swings of 3 s: a 6 s wind-up), Attack4, a chance
// special every round (1 s after its last hit: 4 s in), the crit every 30 s. The opening crit (0 s,
// landing 6 s) holds nothing: the first round's hits at 0, 1, 2 and 3 s, the next round at 6 s; that
// round's chance due at 4 s is lost behind it. The round from 6 s's chance begins at 10 s and lands at
// 16 s: the round due at 12 s waits and begins as it lands, its first hit with the special (16 s,
// after it), the rest from there. Its own chance (20 s, landing 26 s) holds the next, due at 22 s,
// the same way: begun at 26 s, its first hit with that special.
func TestAChanceSpecialAfterTheOpeningHoldsItsRound(t *testing.T) {
	withBareBody(t, testLongBody, 3000, 3000, 3000, 3000)
	r := newCritRigWith(t, 40, `'Critical Hit', 0, 5555, 100, 30, 0, 0`)
	r.brute.ModelID = testLongBody
	p, _ := r.player("Hero", 2001.5, 100)
	p.AC = 1763
	r.fight(r.brute, p.ServerID)
	l := &fightLog{}
	r.run(0, 27*time.Second, map[*Player]*fightLog{p: l}, nil)
	if got, want := fmt.Sprint(l.crits), ds(0, 10000, 20000); got != want {
		t.Errorf("specials at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.critHits), ds(6000, 16000, 26000); got != want {
		t.Errorf("their hits at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.swings), ds(0, 6000, 16000, 26000); got != want {
		t.Errorf("round swings at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.hits), ds(0, 1000, 2000, 3000, 6000, 7000, 8000, 9000, 16000, 17000, 18000, 19000,
		26000); got != want {
		t.Errorf("normal hits at %s, want %s", got, want)
	}
	if !inOrder(l.order, "critHit@16s", "hit@16s") || !inOrder(l.order, "critHit@26s", "hit@26s") {
		t.Errorf("a waiting round's first hit before the special's: %v", l.order)
	}
}

const (
	// twoHitBody's swings: bare-handed, Attack2 is actions 22 then 23, the red swing 23.
	testTwoHitBody = 0x0A000003
	// testLongBody holds nothing, its bare-handed swings set by the test (withBareBody).
	testLongBody = 0x0A000004
	// testFilmedBody is as the filmed ancient gharial's body (swings.txt): bare-handed, actions 22
	// and 24 of 750 ms, 23 and 25 of 900 ms.
	testFilmedBody = 0x0A000005
)

// withBareBody gives the server one body for one test, holding nothing: its bare-handed swings,
// actions 22, 23, 24 and 25 (the crit's visual plays them in that order, its hit landing as the
// second ends), of these lengths in ms.
func withBareBody(t *testing.T, body uint32, a22, a23, a24, a25 int) {
	t.Helper()
	was := bodySwings.Load()
	t.Cleanup(func() { bodySwings.Store(was) })
	ms := func(v int) time.Duration { return time.Duration(v) * time.Millisecond }
	SetBodySwings(map[uint32]BodySwings{body: {Actions: map[int]time.Duration{22: ms(a22), 23: ms(a23), 24: ms(a24), 25: ms(a25)}}})
}

func withTwoHitBody(t *testing.T, ms int) {
	t.Helper()
	was := bodySwings.Load()
	t.Cleanup(func() { bodySwings.Store(was) })
	d := time.Duration(ms) * time.Millisecond
	SetBodySwings(map[uint32]BodySwings{testTwoHitBody: {Actions: map[int]time.Duration{22: d, 23: d, 24: d, 25: d}}})
}

// 7. A two-hit creature (level 25: Attack2, a 4 s round, hits at 0 and 1 s): its crit's hit lands
// 2 s after it begins, and it shows as a single red swing as it begins and another as it lands, never
// the default visual. A body the server does not know: each swing 0.675 s. The opening's first round
// at 4 s, a whole round after the crit began (sooner than 2.1 s after its 2 s landing), its first hit
// with it. The crit at 10 s lands at 12 s, the round due at 12 s beginning then; its swing shown after
// the red one (12.7 s).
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
	if got, want := fmt.Sprint(l.swings), ds(4000, 8000, 12700); got != want {
		t.Errorf("round swings at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.hits), ds(4000, 5000, 8000, 9000, 12000); got != want {
		t.Errorf("normal hits at %s, want %s", got, want)
	}
}

// 7. On a body whose swings are 1.5 s each, the swings play in turn: the opening's first round at
// 4.1 s (2.1 s after the crit lands, sooner than a whole crit round on this body), the round's at
// 8.1 s plays 3 s, so the crit's first red swing (its time 10 s) waits until 11.1 s, the second (12 s)
// until 12.6 s and the round's then due (12.1 s) until 14.1 s; the crit's hit lands at 12 s all the
// same.
func TestATwoHitCreaturesSwingsWait(t *testing.T) {
	withTwoHitBody(t, 1500)
	r := newCritRigWith(t, 25, `'Critical Hit', 0, 5555, 0, 10, 0, 0`)
	r.brute.ModelID = testTwoHitBody
	p, _ := r.player("Hero", 2001.5, 100)
	r.fight(r.brute, p.ServerID)
	l := &fightLog{}
	r.run(0, 15*time.Second, map[*Player]*fightLog{p: l}, nil)
	if got, want := fmt.Sprint(l.critHits), ds(2000, 12000); got != want {
		t.Errorf("crit hits at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.reds), ds(0, 2000, 11100, 12600); got != want {
		t.Errorf("red swings at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.swings), ds(4100, 8100, 14100); got != want {
		t.Errorf("round swings at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.hits), ds(4100, 5100, 8100, 9100, 12100, 13100); got != want {
		t.Errorf("normal hits at %s, want %s (none moved by a swing shown late)", got, want)
	}
}

// 7. Swings of 4 s: a swing message that would go out more than 3 s late is dropped. The opening's
// red swings at 0 and 4 s (2 s late), the round's of 4.1 s dropped (it would go at 8 s), the next
// round's (8.1 s) at once; the crit at 10 s and its round of 12.1 s all too late behind it; the round
// of 16.1 s at once. The hits are where they always were.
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
	if got, want := fmt.Sprint(l.swings), ds(8100, 16100); got != want {
		t.Errorf("round swings at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.critHits), ds(2000, 12000); got != want {
		t.Errorf("crit hits at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.hits), ds(4100, 5100, 8100, 9100, 12100, 13100, 16100); got != want {
		t.Errorf("normal hits at %s, want %s", got, want)
	}
}

// 8. The other creatures' crits keep their hit's time (critSwing) and visual: a four-hit one's after
// the first two of its four swings (1.35 s on a body not known: the 1.4 s tick), a one-hit one's the
// same; a two-hit creature that shoots the same, and one whose special has a visual of its own (a
// shot: 0.7 s) at that visual's time.
func TestOtherCreaturesCritsKeepTheirTimes(t *testing.T) {
	const shot = 0x45EAC4A3
	for _, c := range []struct {
		what   string
		level  int
		fx     uint32
		shoots bool
		lands  time.Duration
	}{
		{"four hits", 40, 0, false, tickOf(critHitDefault)},
		{"one hit", 15, 0, false, tickOf(critHitDefault)},
		{"two hits, shooting", 25, 0, true, tickOf(critHitDefault)},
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

// 9. No special overlaps another: a chance special (every round, 1 s after its last hit: 4 s into
// it) due while the crit winds up waits for it, and is lost when the wind-up outlasts its 1 s; the
// crit ready while a chance special winds up waits for that one's hit.
func TestNoSpecialOverlapsAnother(t *testing.T) {
	// a crit every 9.8 s: the opening's lands at 1.4 s, the round from 0's chance at 4 s begins; the
	// crit at 9.8 s lands at 11.2 s (11.15 s), so the round from 6 s's chance due at 10 s is lost (1 s
	// on, at 11.1 s, still winding); the round from 12 s's at 16 s begins.
	r := newCritRigWith(t, 40, `'Critical Hit', 0, 5555, 100, 9.8, 0, 0`)
	p, _ := r.player("Hero", 2001.5, 100)
	p.AC = 1763
	r.fight(r.brute, p.ServerID)
	l := &fightLog{}
	r.run(0, 17*time.Second, map[*Player]*fightLog{p: l}, nil)
	if got, want := fmt.Sprint(l.crits), ds(0, 4000, 9800, 16000); got != want {
		t.Errorf("specials at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.critHits), ds(1400, 5400, 11200); got != want {
		t.Errorf("their hits at %s, want %s", got, want)
	}
	noOverlap(t, l)
	// a crit every 9 s: the crit at 9 s lands at 10.4 s (10.35 s); the round from 6 s's chance due at
	// 10 s waits for it and begins as it lands, within its 1 s.
	r = newCritRigWith(t, 40, `'Critical Hit', 0, 5555, 100, 9, 0, 0`)
	p, _ = r.player("Hero", 2001.5, 100)
	p.AC = 1763
	r.fight(r.brute, p.ServerID)
	l = &fightLog{}
	r.run(0, 13*time.Second, map[*Player]*fightLog{p: l}, nil)
	if got, want := fmt.Sprint(l.crits), ds(0, 4000, 9000, 10400); got != want {
		t.Errorf("specials at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.critHits), ds(1400, 5400, 10400, 11800); got != want {
		t.Errorf("their hits at %s, want %s", got, want)
	}
	noOverlap(t, l)
	// a crit every 5 s: the round from 0's chance at 4 s winds up until 5.4 s (5.35 s); the crit ready
	// at 5 s begins as it lands, and holds the round due at 6 s until it lands in turn (6.8 s: 6.75 s).
	r = newCritRigWith(t, 40, `'Critical Hit', 0, 5555, 100, 5, 0, 0`)
	p, _ = r.player("Hero", 2001.5, 100)
	p.AC = 1763
	r.fight(r.brute, p.ServerID)
	l = &fightLog{}
	r.run(0, 8*time.Second, map[*Player]*fightLog{p: l}, nil)
	if got, want := fmt.Sprint(l.crits), ds(0, 4000, 5400); got != want {
		t.Errorf("specials at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.critHits), ds(1400, 5400, 6800); got != want {
		t.Errorf("their hits at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.swings), ds(0, 6800); got != want {
		t.Errorf("round swings at %s, want %s", got, want)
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
	if got, want := fmt.Sprint(l.hits), ds(0, 1000, 2000, 3000, 6000); got != want {
		t.Errorf("normal hits at %s, want %s (the round from 0, the next as ever)", got, want)
	}
}

// 9. Stepping away does not dodge a crit begun: it lands on the player out of reach (1.4 s). A crit
// is still dropped for its old reasons (here its creature's death at 1 s, in its wind-up).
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
	if fmt.Sprint(l.crits) != ds(0) || fmt.Sprint(l.critHits) != ds(1400) {
		t.Errorf("the crit at %v landing at %v, want 0 s and 1.4 s", l.crits, l.critHits)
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

// 10. The same rules against a player's pet: the opening crit on it with its first round begun on
// the same turn, the round's hits through the wind-up and the crit landing among them (1.4 s); a
// later crit (10 s, landing 11.4 s) and the rounds on time; and a target change in the opening's
// wind-up to the pet's owner, who takes the round's hits left.
func TestCritRulesOnAPet(t *testing.T) {
	r := newCritRig(t)
	owner, sess := r.player("Owner", 2001.5, 101)
	pet := &NPC{ServerID: 3000, Name: "skeleton", Level: 40, HP: 1000000, MaxHP: 1000000, X: 2001.5, Y: 10, Z: 100, Owner: owner.ServerID}
	r.w.NPCs[pet.ServerID] = pet
	r.w.SpatialIndex.Insert(pet.ServerID, pet.X, pet.Z)
	r.fight(r.brute, pet.ServerID)
	l := &fightLog{}
	taken := map[time.Duration]int{}
	var hurt []time.Duration // the ticks the pet lost hit points in
	hp := pet.HP
	for d := time.Duration(0); d < 20*time.Second; d += 100 * time.Millisecond {
		r.tick(d)
		l.take(r, d, drain(sess))
		taken[d] = hp - pet.HP
		if taken[d] != 0 {
			hurt = append(hurt, d)
		}
		hp = pet.HP
	}
	if got, want := fmt.Sprint(l.crits), ds(0, 10000); got != want {
		t.Errorf("crits on the pet at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(l.swings), ds(0, 6000, 12000, 18000); got != want {
		t.Errorf("round swings at the pet at %s, want %s", got, want)
	}
	for _, at := range []time.Duration{1400 * time.Millisecond, 11400 * time.Millisecond} {
		if taken[at] != 296 {
			t.Errorf("the pet took %d at %v, want the crit's 296 alone", taken[at], at)
		}
	}
	if got, want := fmt.Sprint(hurt), ds(0, 1000, 1400, 2000, 3000, 6000, 7000, 8000, 9000, 11400, 12000, 13000, 14000, 15000,
		18000, 19000); got != want {
		t.Errorf("the pet hit at %s, want %s", got, want)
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
	if fmt.Sprint(petHit) != ds(0, 1400) {
		t.Errorf("the pet hit at %v, want the first round's first hit (0 s) and the crit (1.4 s)", petHit)
	}
	if fmt.Sprint(l.hits) != ds(1000, 2000, 3000) || len(l.critHits) != 0 {
		t.Errorf("the owner's hits at %v, the crit's %v; want hits from 1 s and no crit", l.hits, l.critHits)
	}
	// the swings the owner sees: the first round's at the pet (0 s) alone, the next not due until 6 s
	if fmt.Sprint(l.swings) != ds(0) {
		t.Errorf("round swings at %v, want 0 s alone", l.swings)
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
	// the target changes at 7 s, after the crit landed (5.5 s): the round on time (10.1 s), no crit
	r.fight(r.brute, q.ServerID)
	r.run(7*time.Second, 12*time.Second, map[*Player]*fightLog{q: lq}, nil)
	if len(lq.crits) != 0 || fmt.Sprint(lq.swings) != ds(10100) {
		t.Errorf("after the target change: crits %v, swings %v; want none and the round at 10.1 s", lq.crits, lq.swings)
	}
	// its clock ran on: ready at 14.1 s (10 s after 4.1 s)
	r.run(12*time.Second, 20*time.Second, map[*Player]*fightLog{q: lq}, nil)
	if got, want := fmt.Sprint(lq.crits), ds(14100); got != want {
		t.Errorf("crits on the new target at %s, want %s", got, want)
	}
}

// A template of special_away keeps its crit's clock running out of reach: a creature held 12 s away
// from its player after its opening crit (every 10 s) crits on its first turn back in reach, as it
// does not without it, its clock then as at the start of its time away; and at its enemy the two
// crit alike.
func TestACritsClockRunsAway(t *testing.T) {
	for _, away := range []int{0, 1} {
		for _, kited := range []bool{false, true} {
			r := newCritRig(t)
			r.brute.tmpl.SpecialAway = away
			p, _ := r.player("Hero", 2001.5, 100)
			r.fight(r.brute, p.ServerID)
			l := &fightLog{}
			r.run(0, 24*time.Second, map[*Player]*fightLog{p: l}, func(d time.Duration) {
				if kited && d == 2*time.Second {
					r.brute.Effects = append(r.brute.Effects, &ActiveEffect{Name: "Root", Root: true, Until: r.at(time.Hour)})
					p.X = r.brute.X + 15
				}
				if kited && d == 14*time.Second {
					p.X = r.brute.X + 1.5
				}
			})
			want := ds(0, 10000, 20000)
			if kited {
				want = ds(0, 22100) // 1.9 s counted before it left, 8.1 s after
				if away == 1 {
					want = ds(0, 14000) // at once
				}
			}
			if got := fmt.Sprint(l.crits); got != want {
				t.Errorf("special_away %d, kited %v: crits at %s, want %s", away, kited, got, want)
			}
		}
	}
}
