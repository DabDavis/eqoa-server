package handlers

import (
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

type crapsFixture struct {
	*diceFixture // its boxes heard and answered; the dice table is not used
	c            *Craps
	dealer       uint32
	dice         []int // what comes next, a die each; 1 past the last
	rolled       int
}

// newCrapsFixture is a craps table run by Sevens Marlowe, a yard from the player.
func newCrapsFixture(t *testing.T, purse int, row string) *crapsFixture {
	f := &crapsFixture{diceFixture: newDiceFixture(t, purse, "")}
	if row == "" {
		row = `INSERT INTO crapstables (npc) VALUES ('Sevens Marlowe')`
	}
	f.exec(row)
	f.dealer = f.tw.add(4, &entity.NPC{ServerID: 3302, Name: "Sevens Marlowe", NPCType: 0x80, SpawnX: 23432, SpawnY: 54, SpawnZ: 19603})
	f.c = f.start()
	t.Cleanup(func() { crapsGames.Store(nil) })
	f.tw.s.SetDialogRoom(12)
	return f
}

// start is the tables of a server just started on the same database.
func (f *crapsFixture) start() *Craps {
	c := NewCraps(f.db, f.tw.w)
	c.now = func() time.Time { return f.now }
	c.die = func() int {
		f.rolled++
		if len(f.dice) == 0 {
			return 1
		}
		n := f.dice[0]
		f.dice = f.dice[1:]
		return n
	}
	c.after = func(_ time.Duration, fn func()) {
		if f.hold {
			f.held = append(f.held, fn)
			return
		}
		fn()
	}
	f.c = c
	c.Start()
	return c
}

// bet is a talk, a stake and a bet chosen: the box with the dice.
func (f *crapsFixture) bet(stake, bet string) (uint32, []string) {
	f.t.Helper()
	_, box, answers := f.talkTo(f.dealer)
	_, box, answers = f.answer(box, answers, stake)
	_, box, answers = f.answer(box, answers, bet)
	if len(answers) == 0 || answers[0] != "Roll the dice!" {
		f.t.Fatalf("no dice: %q", answers)
	}
	return box, answers
}

func (f *crapsFixture) roll(box uint32, answers []string, dice ...int) ([]string, uint32, []string) {
	f.t.Helper()
	f.dice = dice
	return f.answer(box, answers, "Roll the dice!")
}

// purse is what the game holds, which its row must hold too.
func (f *crapsFixture) purseIs(want int) {
	f.t.Helper()
	if f.tw.p.Tunar != want || f.purseNow() != want {
		f.t.Errorf("purse %d, its row %d, want %d", f.tw.p.Tunar, f.purseNow(), want)
	}
}

func (f *crapsFixture) waiting() *database.CrapsRound {
	f.t.Helper()
	r, err := f.db.CrapsRoundOf(f.tw.p.CharServerID)
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

// The house keeps something of every bet, exactly: all 36 rolls counted, a
// point's odds in full.
func TestCrapsTheHouseKeepsOfEveryBet(t *testing.T) {
	ways := func(sum int) float64 { return float64(6 - max(sum-7, 7-sum)) }
	want := map[string]float64{"pass": 100 * 7 / 495.0, "dontpass": 100 * 27 / 1980.0, "field": 100 * 2 / 36.0, "seven": 100 * 6 / 36.0,
		"craps": 100 * 4 / 36.0, "eleven": 100 * 4 / 36.0, "two": 100 * 5 / 36.0, "twelve": 100 * 5 / 36.0}
	for i := range crapsBets {
		b := &crapsBets[i]
		back := 0.0
		for sum := 2; sum <= 12; sum++ {
			pays, point := b.Roll(0, sum)
			if pays > b.Most() {
				t.Errorf("%s pays %d on %d, its most is %d", b.Name, pays, sum, b.Most())
			}
			if point == 0 {
				back += ways(sum) / 36 * float64(pays)
				continue
			}
			for s := 2; s <= 12; s++ {
				pays, next := b.Roll(point, s)
				decides := s == point || s == 7
				if decides != (next == 0) || !decides && (pays != 0 || next != point) {
					t.Errorf("%s at %d, a roll of %d: pays %d, then %d", b.Name, point, s, pays, next)
				}
				if decides {
					back += ways(sum) / 36 * ways(s) / (ways(point) + 6) * float64(pays)
				}
			}
		}
		keeps := 100 * (1 - back)
		if math.Abs(keeps-want[b.Key]) > 1e-9 || keeps < 1 {
			t.Errorf("%s: the house keeps %.4f%%, want %.4f%%", b.Name, keeps, want[b.Key])
		}
		t.Logf("%-22s the house keeps %.2f%%, the most it pays is %d times the stake", b.Name, keeps, b.Most())
	}
	if len(crapsBets) != len(want) {
		t.Errorf("%d bets, want %d", len(crapsBets), len(want))
	}
}

func TestCrapsPassLine(t *testing.T) {
	f := newCrapsFixture(t, 300, "")
	said, box, answers := f.talkTo(f.dealer)
	if len(said) != 4 || !strings.HasPrefix(said[0], "box:Sevens Marlowe: Welcome to the craps table!") || said[3] != "ask:Your stake? You carry 300 tunar." {
		t.Fatalf("%q", said)
	}
	if got := strings.Join(answers, "|"); got != "Not today.|10 tunar|50 tunar|100 tunar|250 tunar|How is it played?" {
		t.Errorf("%q", got)
	}
	said, box, answers = f.answer(box, answers, "50 tunar")
	want := "Pass line: even money, pays 100|Don't pass: even money, pays 100|Field: 2 or 12 double, pays 150|Any seven: 4 to 1, pays 250|" +
		"Any craps (2, 3, 12): 7 to 1, pays 400|Eleven: 15 to 1, pays 800|Snake eyes (2): 30 to 1, pays 1,550|Boxcars (12): 30 to 1, pays 1,550|Another stake."
	if got := strings.Join(answers, "|"); got != want {
		t.Errorf("%q", got)
	}
	said, box, answers = f.answer(box, answers, "Pass line")
	if said[0] != "ask:The dice are yours. Pass line, stake 50. Purse 300." || f.rolled != 0 {
		t.Errorf("%q, %d rolled", said, f.rolled)
	}
	f.purseIs(300) // nothing is staked before the player rolls

	said, box, answers = f.roll(box, answers, 3, 4)
	if !hasMsg(said, "ask:3 and 4: 7! You win 50! Pass line, stake 50. Purse 350.") {
		t.Errorf("%q", said)
	}
	f.purseIs(350)
	said, box, answers = f.roll(box, answers, 1, 1)
	if !hasMsg(said, "ask:1 and 1: 2, snake eyes! You lose. Pass line, stake 50. Purse 300.") {
		t.Errorf("%q", said)
	}
	said, box, answers = f.roll(box, answers, 4, 4) // a point: the stake is on the table
	if !hasMsg(said, "ask:4 and 4: 8, the hard way! The point is 8: 8 wins, 7 loses. Pass line, stake 50.") {
		t.Errorf("%q", said)
	}
	f.purseIs(250)
	said, box, answers = f.roll(box, answers, 5, 6) // an eleven is nothing now
	f.purseIs(250)
	if r := f.waiting(); r == nil || *r != (database.CrapsRound{NPC: "sevens marlowe", Bet: "pass", Stake: 50, Point: 8}) {
		t.Errorf("%+v", r)
	}
	said, box, answers = f.roll(box, answers, 2, 6)
	f.purseIs(350)
	f.roll(box, answers, 6, 4)
	_, box, answers = f.talkTo(f.dealer)
	if said, _, _ = f.roll(box, answers, 6, 1); !hasMsg(said, "ask:6 and 1: 7, seven out! You lose.*") {
		t.Errorf("%q", said)
	}
	f.purseIs(300)
	if f.waiting() != nil {
		t.Error("a bet left behind")
	}
}

func TestCrapsDontPassAndOneRollBets(t *testing.T) {
	f := newCrapsFixture(t, 1000, "")
	box, answers := f.bet("10 tunar", "Don't pass")
	said, box, answers := f.roll(box, answers, 6, 6)
	if !hasMsg(said, "ask:6 and 6: 12, boxcars! Your stake comes back.*") {
		t.Errorf("%q", said)
	}
	f.purseIs(1000)
	said, box, answers = f.roll(box, answers, 3, 3)
	if !hasMsg(said, "ask:3 and 3: 6, the hard way! The point is 6: 7 wins, 6 loses.*") {
		t.Errorf("%q", said)
	}
	f.roll(box, answers, 5, 2)
	f.purseIs(1010)
	for _, r := range []struct {
		bet    string
		d1, d2 int
		net    int
	}{{"Field", 1, 1, 20}, {"Field", 4, 5, 10}, {"Field", 3, 4, -10}, {"Any seven", 3, 4, 40}, {"Any craps", 1, 2, 70}, {"Any craps", 4, 4, -10},
		{"Eleven", 5, 6, 150}, {"Snake eyes", 1, 1, 300}, {"Boxcars", 6, 6, 300}, {"Boxcars", 6, 5, -10}} {
		before := f.purseNow()
		box, answers := f.bet("10 tunar", r.bet)
		f.roll(box, answers, r.d1, r.d2)
		f.purseIs(before + r.net)
		if f.waiting() != nil {
			t.Errorf("%s waits", r.bet)
		}
	}
}

// A bet on its point outlives leaving, a logout and a restart; it is neither
// given back nor taken twice, and no other bet can be made beside it.
func TestCrapsTheBetStays(t *testing.T) {
	f := newCrapsFixture(t, 1000, "")
	box, answers := f.bet("250 tunar", "Pass line")
	_, box, answers = f.roll(box, answers, 2, 2)
	f.answer(box, answers, "Leave my bet")
	f.purseIs(750)
	old := box
	f.start() // the server again
	f.tw.pick(old, 0)
	if n := f.rolled; n != 2 {
		t.Errorf("an old box rolled the dice: %d", n)
	}
	f.heard()
	f.exec(`UPDATE crapstables SET open = 0`) // shut: it is played out all the same
	f.c.Refresh()
	said, box, answers := f.talkTo(f.dealer)
	if len(said) != 1 || said[0] != "ask:Your bet is still on the table. The point is 4: 4 wins, 7 loses. Pass line, stake 250." {
		t.Fatalf("%q", said)
	}
	said, box, _ = f.roll(box, answers, 1, 3)
	f.purseIs(1250)
	if box != 0 || !hasMsg(said, "box:Sevens Marlowe: 1 and 3: 4! You win 250! The table is closing.*") {
		t.Errorf("%q", said)
	}
	if said, box, _ = f.talkTo(f.dealer); box != 0 || !hasMsg(said, "box:Sevens Marlowe: The table is closed.*") {
		t.Errorf("%q", said)
	}
	// the character gone, its bet is too
	if err := f.db.SaveCrapsRoll(f.sid, 1250, "sevens marlowe", 250000, &database.CrapsRound{Bet: "pass", Stake: 5, Point: 4}, f.now); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Delete(f.sid); err != nil || f.waiting() != nil {
		t.Errorf("%v, left %+v", err, f.waiting())
	}
}

// The dealer sent away with a box up: the player hears it, and that his bet is kept.
func TestCrapsTheDealerSentAway(t *testing.T) {
	f := newCrapsFixture(t, 1000, "")
	box, answers := f.bet("250 tunar", "Pass line")
	him := f.tw.w.NPCs[3302]
	delete(f.tw.w.NPCs, 3302)
	said, _, _ := f.roll(box, answers, 2, 2)
	if f.rolled != 0 || !hasMsg(said, "op:0A7B") || f.c.closedLine(f.tw.p) != "The craps table has closed." {
		t.Errorf("%d rolled, %q", f.rolled, said)
	}
	f.tw.w.NPCs[3302] = him
	box, answers = f.bet("250 tunar", "Pass line")
	_, box, answers = f.roll(box, answers, 2, 2)
	delete(f.tw.w.NPCs, 3302)
	if said, _, _ = f.roll(box, answers, 2, 2); !hasMsg(said, "op:0A7B") || f.c.closedLine(f.tw.p) != "The craps table has closed. Your bet of 250 tunar is kept until it opens again." {
		t.Errorf("%q", said)
	}
	f.purseIs(750)
	f.tw.w.NPCs[3302] = him
	_, box, answers = f.talkTo(f.dealer)
	f.roll(box, answers, 2, 2)
	f.purseIs(1250)
}

// What a GM changed counts for the next roll, though its box is up.
func TestCrapsAGMsChangeCounts(t *testing.T) {
	f := newCrapsFixture(t, 10000, "")
	box, answers := f.bet("1,000 tunar", "Boxcars")
	f.exec(`UPDATE crapstables SET most_win = 20000`)
	f.c.Refresh()
	said, box, _ := f.roll(box, answers, 6, 6)
	if f.rolled != 0 || !hasMsg(said, "ask:That bet is no longer taken.*") {
		t.Errorf("%d rolled, %q", f.rolled, said)
	}
	f.purseIs(10000)
	for _, bad := range []string{"most_win = 1000001", "most_win = 0", "stakes = '600000', most_win = 1000000", "stakes = '9223372036854775807'", "stakes = 'x'"} {
		f.exec(`UPDATE crapstables SET stakes = '', most_win = 100000`)
		f.exec(`UPDATE crapstables SET ` + bad)
		f.c.Refresh()
		if f.c.table("Sevens Marlowe") != nil {
			t.Errorf("a table with %s", bad)
		}
	}
	f.exec(`UPDATE crapstables SET stakes = '', most_win = 100000`)
	f.c.Refresh()
	// no bet at any table there can be pays more than the million
	for _, stake := range []int{10, 5000, 32258, 32259, 500000} {
		most := &database.CrapsTable{Stakes: []int{stake}, MostWin: database.CrapsMostWin}
		for i := range crapsBets {
			if b := &crapsBets[i]; crapsOffers(most, b, stake) && b.Most()*stake > 1000000 {
				t.Errorf("%s at %d", b.Name, stake)
			}
		}
	}
	top := 0
	tb := f.c.table("sevens marlowe")
	for i := range crapsBets {
		for _, s := range tb.Stakes {
			if crapsOffers(tb, &crapsBets[i], s) {
				top = max(top, crapsBets[i].Most()*s)
			}
		}
	}
	if top != 31000 {
		t.Errorf("the most a roll pays as shipped: %d, want 31,000", top)
	}
}

// A waiting bet no roll of ours made (a GM's slip, a row written by hand)
// moves nothing: it cannot pay past the most, nor below nothing.
func TestCrapsABetNoneOfOurs(t *testing.T) {
	f := newCrapsFixture(t, 1000, "")
	box, answers := f.bet("250 tunar", "Pass line")
	_, box, answers = f.roll(box, answers, 2, 2)
	for _, r := range [][3]any{{"pass", 40000000, 4}, {"pass", 250, 7}, {"pass", 250, 0}, {"dontpass", -5000, 4}, {"pass", int64(6000000000000000000), 4}, {"field", 250, 4}} {
		f.exec(`UPDATE crapsrounds SET bet = ?, stake = ?, point = ?`, r[0], r[1], r[2])
		for _, dice := range [][]int{{2, 2}, {3, 4}} { // with the dice in hand already
			tb := f.c.table("Sevens Marlowe")
			f.dice = dice
			if _, ok := f.c.roll(f.tw.p, tb, &crapsBets[0], 250); ok {
				t.Errorf("%v rolled for", r)
			}
		}
		if said, box, _ := f.talkTo(f.dealer); box != 0 || !hasMsg(said, "box:Sevens Marlowe: Something is wrong with the bet*") {
			t.Errorf("%v: %q", r, said)
		}
		f.purseIs(750)
	}
	// put right, it is played out
	f.exec(`UPDATE crapsrounds SET bet = 'pass', stake = 250, point = 4`)
	_, box, answers = f.talkTo(f.dealer)
	f.roll(box, answers, 2, 2)
	f.purseIs(1250)
}

// A row that does not read leaves the other tables a GM's to shut.
func TestCrapsARowThatDoesNotRead(t *testing.T) {
	f := newCrapsFixture(t, 1000, "")
	f.exec(`INSERT INTO crapstables (npc, most_win) VALUES ('Aaron', 99999.5), ('Zed', 'abc')`)
	f.exec(`UPDATE crapstables SET open = 0 WHERE npc = 'Sevens Marlowe'`)
	f.c.Refresh()
	if tb := f.c.table("Sevens Marlowe"); tb == nil || tb.Open || f.c.table("Aaron") != nil || f.c.table("Zed") != nil {
		t.Errorf("%+v", tb)
	}
}

// A roll that cannot be kept is no roll: neither the purse nor the bet moves.
func TestCrapsARollNotKept(t *testing.T) {
	f := newCrapsFixture(t, 1000, "")
	box, answers := f.bet("250 tunar", "Pass line")
	f.exec(`CREATE TRIGGER nosave BEFORE UPDATE OF tunar ON characters BEGIN SELECT RAISE(FAIL, 'disk'); END`)
	for _, dice := range [][]int{{3, 4}, {1, 1}, {4, 4}} {
		said, _, _ := f.roll(box, answers, dice...)
		f.purseIs(1000)
		if f.waiting() != nil || !hasMsg(said, "box:Sevens Marlowe: No roll!*") {
			t.Errorf("%v: %q", dice, said)
		}
		box, answers = f.bet("250 tunar", "Pass line")
	}
	f.exec(`DROP TRIGGER nosave`)
	f.exec(`CREATE TRIGGER noround BEFORE INSERT ON crapsrounds BEGIN SELECT RAISE(FAIL, 'disk'); END`)
	f.roll(box, answers, 4, 4) // the purse was written, the bet not: both go back
	f.purseIs(1000)
	f.exec(`DROP TRIGGER noround`)
	box, answers = f.bet("250 tunar", "Pass line")
	_, box, answers = f.roll(box, answers, 4, 4)
	f.exec(`CREATE TRIGGER nodel BEFORE DELETE ON crapsrounds BEGIN SELECT RAISE(FAIL, 'disk'); END`)
	f.roll(box, answers, 4, 4) // won, but not kept: the bet waits still
	f.purseIs(750)
	if f.waiting() == nil {
		t.Error("the bet is gone")
	}
}

// Many presses at once are one roll, a character come back as another Player
// moves nothing, and every tunar is accounted for beside other changes.
func TestCrapsMoneyAtOnce(t *testing.T) {
	f := newCrapsFixture(t, 100000, "")
	var n atomic.Int64
	f.c.die = func() int { n.Add(1); return 6 } // boxcars: a pass bet loses
	f.c.after = func(time.Duration, func()) {}  // stays in the air
	box, _ := f.bet("1,000 tunar", "Pass line")
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); f.c.Answer(f.tw.s, f.tw.p, box, 0) }()
	}
	wg.Wait()
	if n.Load() != 2 {
		t.Errorf("%d dice thrown by 64 presses of one box", n.Load())
	}
	f.purseIs(99000)
	if said, box, _ := f.talkTo(f.dealer); box != 0 {
		t.Errorf("a second game with the dice in the air: %q", said)
	}

	f.c.die = func() int { return 1 + rand.IntN(6) }
	tb := f.c.table("Sevens Marlowe")
	var net atomic.Int64
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 40; j++ {
				if i%2 == 0 {
					// a new bet's stake is taken when no bet waits; a waiting one is rolled for
					if r, ok := f.c.roll(f.tw.p, tb, &crapsBets[j%2], 100); ok {
						if r.point == 0 {
							net.Add(-100)
						}
						net.Add(int64(r.pays))
					}
				} else if _, ok := movePurse(f.inv, f.tw.w, f.tw.p, 7-14*(j%2)); ok {
					net.Add(int64(7 - 14*(j%2)))
				}
			}
		}(i)
	}
	wg.Wait()
	f.purseIs(99000 + int(net.Load()))

	old := *f.tw.p
	old.ServerID += 99999
	before := f.purseNow()
	if _, ok := f.c.roll(&old, tb, &crapsBets[0], 100); ok || f.purseNow() != before {
		t.Error("a stale player rolled")
	}
}

// A PS2's box holds six answers: every bet is reached.
func TestCrapsSixAnswersABox(t *testing.T) {
	f := newCrapsFixture(t, 2000000000, "")
	f.tw.s.SetDialogRoom(6)
	_, box, answers := f.talkTo(f.dealer)
	if strings.Join(answers, "|") != "Not today.|10 tunar|50 tunar|100 tunar|250 tunar|1,000 tunar" {
		t.Errorf("%q", answers)
	}
	_, box, answers = f.answer(box, answers, "1,000 tunar")
	seen := append([]string(nil), answers...)
	for i := 0; i < 5 && answers[len(answers)-1] != "Back"; i++ {
		_, box, answers = f.answer(box, answers, "More...")
		seen = append(seen, answers...)
	}
	all := strings.Join(seen, "|")
	for i := range crapsBets {
		if !strings.Contains(all, crapsBets[i].Name) {
			t.Errorf("%s not among %q", crapsBets[i].Name, seen)
		}
	}
	if len(answers) > 6 || !strings.Contains(all, "Another stake.") {
		t.Errorf("%q", seen)
	}
}

// The words fit the boxes, every bet and call at the largest figures.
func TestCrapsWordsFit(t *testing.T) {
	f := newCrapsFixture(t, 2000000000, `INSERT INTO crapstables (npc, stakes, most_win) VALUES ('Sevens Marlowe', '30000 500000', 1000000)`)
	f.exec(`UPDATE crapstables SET bank = 1000000`)
	f.c.Refresh()
	full := func() { f.exec(`DELETE FROM crapsbanks`) } // the figures are tried, not the house's luck
	fits := func(said []string) {
		t.Helper()
		for _, m := range said {
			if text, ok := strings.CutPrefix(m, "ask:"); ok && len([]rune(text)) >= questAskChars {
				t.Errorf("cut: %q", text)
			}
			if text, ok := strings.CutPrefix(m, "box:"); ok && len([]rune(text)) > questBoxChars {
				t.Errorf("too long: %q", text)
			}
		}
	}
	said, _, _ := f.talkTo(f.dealer)
	fits(said)
	for i := range crapsBets {
		stake := "30,000 tunar"
		if crapsBets[i].Line {
			stake = "500,000 tunar"
		}
		for d1 := 1; d1 <= 6; d1++ {
			for d2 := 1; d2 <= 6; d2++ {
				full()
				box, answers := f.bet(stake, crapsBets[i].Name)
				said, box, answers := f.roll(box, answers, d1, d2)
				fits(said)
				if f.waiting() != nil {
					said, _, _ = f.roll(box, answers, d1, d2) // its point
					fits(said)
				}
			}
		}
	}
	if said, _, _ := f.talkTo(f.dealer); len(said) != 1 {
		t.Errorf("the rules told again: %q", said)
	}
}

// Real dice through the real roll: what comes back is what the odds say.
func TestCrapsRealDice(t *testing.T) {
	f := newCrapsFixture(t, 1000, "")
	c := NewCraps(f.db, f.tw.w)
	var faces [7]int
	for i := 0; i < 600000; i++ {
		faces[c.die()]++
	}
	for d := 1; d <= 6; d++ {
		if faces[d] < 98500 || faces[d] > 101500 {
			t.Errorf("a die shows %d %d times of 600,000", d, faces[d])
		}
	}
	for _, key := range []string{"pass", "dontpass"} {
		b, back := crapsBetOf(key), 0
		const n = 2000000
		for i := 0; i < n; i++ {
			for point := 0; ; {
				pays, next := b.Roll(point, c.die()+c.die())
				if next == 0 {
					back += pays
					break
				}
				point = next
			}
		}
		keeps := 100 * (1 - float64(back)/n)
		t.Log(fmt.Sprintf("%s: the house kept %.2f%% of %d bets", key, keeps, n))
		if keeps < 1 || keeps > 1.8 {
			t.Errorf("%s: %.2f%%", key, keeps)
		}
	}
}

// players puts n more characters in the world, each with a purse.
func (f *crapsFixture) players(n, purse int) []*entity.Player {
	f.t.Helper()
	out := make([]*entity.Player, n)
	for i := range out {
		rec := &database.CharacterRecord{CharName: fmt.Sprintf("Shooter%c%c", 'a'+i/26, 'a'+i%26), AccountID: 1, Level: 10}
		if err := f.store.Create(rec); err != nil {
			f.t.Fatal(err)
		}
		f.exec(`UPDATE characters SET tunar = ? WHERE serverid = ?`, purse, rec.ServerID)
		p := &entity.Player{ServerID: entity.EntityID(700000 + i), Name: rec.CharName, CharServerID: rec.ServerID, Level: 10}
		f.tw.w.Players[p.ServerID] = p
		f.tw.w.ReadPurse(p, purse)
		out[i] = p
	}
	return out
}

func (f *crapsFixture) sum(q string) int {
	f.t.Helper()
	var n int
	if err := f.db.QueryRow(q).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

// Dice that always favour the players, a crowd at once, every stake: the table
// gives out its bank and not a tunar more, then takes no more bets.
func TestCrapsTheBankIsAllThatCanBeLost(t *testing.T) {
	for _, key := range []string{"pass", "dontpass", "field", "seven", "craps", "eleven", "two", "twelve"} {
		f := newCrapsFixture(t, 0, "")
		crowd := f.players(12, 100000)
		tb := f.c.table("Sevens Marlowe")
		before := f.sum(`SELECT sum(tunar) FROM characters`)
		sure := map[string][2]int{"pass": {5, 6}, "dontpass": {1, 1}, "field": {6, 6}, "seven": {3, 4}, "craps": {6, 6}, "eleven": {5, 6}, "two": {1, 1}, "twelve": {6, 6}}[key]
		k := 0
		f.c.die = func() int { k++; return sure[(k-1)%2] } // both dice of a roll are thrown under the bank's lock
		var wg sync.WaitGroup
		for _, p := range crowd {
			wg.Add(1)
			go func(p *entity.Player) {
				defer wg.Done()
				for i := 0; i < 60; i++ {
					for j := len(tb.Stakes) - 1; j >= 0; j-- {
						if _, ok := f.c.roll(p, tb, crapsBetOf(key), tb.Stakes[j]); ok {
							break
						}
					}
				}
			}(p)
		}
		wg.Wait()
		made := f.sum(`SELECT sum(tunar) FROM characters`) - before
		held := f.sum(`SELECT held FROM crapsbanks`)
		if made != 250000-held || made > 250000 || held < 0 {
			t.Errorf("%s: %d tunar made, the bank holds %d", key, made, held)
		}
		t.Logf("%s, every roll a win: %d made, %d left in the bank", key, made, held)
	}
	// and an empty bank turns a player away before he stakes
	f := newCrapsFixture(t, 6000, "")
	f.exec(`INSERT INTO crapsbanks (npc, held) VALUES ('sevens marlowe', 60)`)
	_, box, answers := f.talkTo(f.dealer)
	if strings.Join(answers, "|") != "Not today.|10 tunar|50 tunar|How is it played?" {
		t.Errorf("%q", answers)
	}
	if _, _, answers = f.answer(box, answers, "10 tunar"); strings.Join(answers, "|") != "Pass line: even money, pays 20|Don't pass: even money, pays 20|Field: 2 or 12 double, pays 30|Any seven: 4 to 1, pays 50|Another stake." {
		t.Errorf("%q", answers)
	}
	f.exec(`UPDATE crapsbanks SET held = 9`)
	if said, box, _ := f.talkTo(f.dealer); box != 0 || !hasMsg(said, "box:Sevens Marlowe: The house has no tunar left*") {
		t.Errorf("%q", said)
	}
}

// A crowd with honest dice, bets of every kind, deaths, trades of tunar, saves
// that fail and players who leave: every tunar is where the figures say.
func TestCrapsEveryTunarAccountedFor(t *testing.T) {
	f := newCrapsFixture(t, 0, "")
	crowd := f.players(16, 40000)
	f.c.die = func() int { return 1 + rand.IntN(6) }
	f.exec(`CREATE TRIGGER badluck BEFORE INSERT ON crapsbanks WHEN abs(random()) % 9 = 0 BEGIN SELECT RAISE(FAIL, 'disk'); END`)
	tb := f.c.table("Sevens Marlowe")
	var staked, paid, other, failed atomic.Int64
	var low atomic.Int64
	var wg sync.WaitGroup
	for n, p := range crowd {
		wg.Add(1)
		go func(n int, p *entity.Player) {
			defer wg.Done()
			for i := 0; i < 250; i++ {
				switch rand.IntN(8) {
				case 0:
					amount := rand.IntN(200) - 100
					if _, ok := movePurse(f.inv, f.tw.w, p, amount); ok {
						other.Add(int64(amount))
					}
				default:
					r, ok := f.c.roll(p, tb, &crapsBets[rand.IntN(len(crapsBets))], tb.Stakes[rand.IntN(len(tb.Stakes))])
					if !ok {
						failed.Add(1)
						continue
					}
					if r.point == 0 {
						staked.Add(int64(r.stake))
					}
					paid.Add(int64(r.pays))
					if r.pays > tb.MostWin {
						t.Errorf("a roll paid %d", r.pays)
					}
				}
				if up := paid.Load() - staked.Load(); up > low.Load() {
					low.Store(up)
				}
			}
		}(n, p)
	}
	wg.Wait()
	rows, held := f.sum(`SELECT sum(tunar) FROM characters`), 0
	for _, p := range crowd {
		held += p.Tunar
	}
	if want := 16*40000 + int(paid.Load()-staked.Load()+other.Load()); rows != want || held != want {
		t.Errorf("rows %d, purses %d, want %d", rows, held, want)
	}
	t.Logf("%d staked, %d paid, %d rolls refused or not kept, players up at most about %d", staked.Load(), paid.Load(), failed.Load(), low.Load())
	if paid.Load()-staked.Load() > 250000 {
		t.Error("more than the bank")
	}
}

// A character no longer in the world rolls nothing: its row may be written by
// others since.
func TestCrapsGoneFromTheWorld(t *testing.T) {
	f := newCrapsFixture(t, 1000, "")
	tb := f.c.table("Sevens Marlowe")
	delete(f.tw.w.Players, f.tw.p.ServerID)
	f.exec(`UPDATE characters SET tunar = 5 WHERE serverid = ?`, f.sid)
	_, ok := f.c.roll(f.tw.p, tb, &crapsBets[0], 250)
	if row, err := f.inv.PurseOf(f.sid); ok || row != 5 || err != nil || f.rolled != 0 {
		t.Errorf("rolled %v; the row holds %d (%v)", ok, row, err)
	}
}
