package handlers

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

type diceFixture struct {
	*rehabFixture
	d       *Dice
	him     uint32
	now     time.Time
	throws  []int // what comes next; 1 past the last
	thrown  int
	atThrow func()
	held    []func() // what is to happen after a throw's suspense, while hold
	hold    bool
}

// newDiceFixture is a game run by Lucky Grix, a yard from the player.
func newDiceFixture(t *testing.T, purse int, row string) *diceFixture {
	f := &diceFixture{rehabFixture: newRehabFixture(t), now: time.Date(2026, 12, 30, 9, 30, 0, 0, time.UTC)}
	f.purse(purse)
	if row == "" {
		row = `INSERT INTO dicetables (npc) VALUES ('Lucky Grix')`
	}
	f.exec(row)
	f.him = f.tw.add(3, &entity.NPC{ServerID: 3301, Name: "Lucky Grix", NPCType: 0x80, SpawnX: 23433, SpawnY: 54, SpawnZ: 19603})
	f.d = NewDice(f.db, f.inv, f.tw.w)
	f.d.now = func() time.Time { return f.now }
	f.d.throw = func() int {
		if f.atThrow != nil {
			f.atThrow()
		}
		f.thrown++
		if len(f.throws) == 0 {
			return 1
		}
		n := f.throws[0]
		f.throws = f.throws[1:]
		return n
	}
	f.d.after = func(_ time.Duration, fn func()) {
		if f.hold {
			f.held = append(f.held, fn)
			return
		}
		fn()
	}
	diceGames.Store(f.d)
	t.Cleanup(func() { diceGames.Store(nil) })
	return f
}

var diceAskRe = regexp.MustCompile(`^ask#(\d+):([^|]*)\|(.*)$`)

// heard is what came: the boxes and chat, the last question's id and answers.
func (f *diceFixture) heard() (said []string, box uint32, answers []string) {
	for _, m := range questMsgs(f.tw.s) {
		if g := diceAskRe.FindStringSubmatch(m); g != nil {
			id, _ := strconv.ParseUint(g[1], 10, 32)
			box, answers = uint32(id), strings.Split(g[3], "|")
			said = append(said, "ask:"+g[2])
			continue
		}
		said = append(said, m)
	}
	return said, box, answers
}

func (f *diceFixture) talkTo(id uint32) ([]string, uint32, []string) {
	f.t.Helper()
	f.tw.talk(id)
	return f.heard()
}

// answer picks the answer that starts with label.
func (f *diceFixture) answer(box uint32, answers []string, label string) ([]string, uint32, []string) {
	f.t.Helper()
	for i, a := range answers {
		if strings.HasPrefix(a, label) {
			f.tw.pick(box, byte(i))
			return f.heard()
		}
	}
	f.t.Fatalf("no answer %q in %q", label, answers)
	return nil, 0, nil
}

// sit is a talk and a stake chosen: the box of guesses.
func (f *diceFixture) sit(stake string) (uint32, []string) {
	f.t.Helper()
	_, box, answers := f.talkTo(f.him)
	_, box, answers = f.answer(box, answers, stake)
	if box == 0 {
		f.t.Fatal("no guesses asked")
	}
	return box, answers
}

func (f *diceFixture) pot() float64 {
	f.d.mu.Lock()
	defer f.d.mu.Unlock()
	return f.d.pots["lucky grix"].held
}

func TestDiceTalkAndThrow(t *testing.T) {
	f := newDiceFixture(t, 300, "")
	f.tw.s.SetDialogRoom(12)
	said, box, answers := f.talkTo(f.him)
	if len(said) != 3 || !strings.HasPrefix(said[0], "box:Lucky Grix: Come, come! I throw, one to 100.") ||
		!strings.Contains(said[1], "up to 200 times your stake!") ||
		said[2] != "ask:Your stake for a throw? You carry 300 tunar. My pot holds 1,000." {
		t.Fatalf("%q", said)
	}
	// a player pressing through his boxes stakes nothing
	if want := "Not today.|10 tunar|50 tunar|250 tunar|How is it played?"; strings.Join(answers, "|") != want {
		t.Errorf("stakes %q, want %q", answers, want)
	}
	said, box, answers = f.answer(box, answers, "50 tunar")
	if len(said) != 1 || said[0] != "ask:Where will it land? Stake 50, purse 300." {
		t.Errorf("%q", said)
	}
	want := []string{"Below 48: 47 in 100, pays 100", "Above 53: 47 in 100, pays 100", "Below 33: 32 in 100, pays 150",
		"Below 20: 19 in 100, pays 250", "Below 10: 9 in 100, pays 500", "Above 95: 5 in 100, pays 950",
		"Below 5: 4 in 100, pays 1,150", "Exactly 77: 1 in 100, pays 4,500", "Another stake."}
	if strings.Join(answers, "|") != strings.Join(want, "|") {
		t.Errorf("guesses %q", answers)
	}

	// a wrong guess: the stake is gone, and was before the dice were thrown
	atThrow := -1
	f.atThrow = func() { atThrow = f.tw.p.Tunar }
	f.throws = []int{72}
	said, box, answers = f.answer(box, answers, "Below 33")
	if atThrow != 250 || f.purseNow() != 250 {
		t.Errorf("purse %d at the throw, %d after", atThrow, f.purseNow())
	}
	// his throw is seen, then the purse and the next question
	if strings.Join(said, "|") != "op:0775|op:0052|ask:72. Below 33 loses. Again? Stake 50, purse 250." {
		t.Errorf("%q", said)
	}
	if answers[0] != "Again: below 33, pays 150" || len(answers) != 10 {
		t.Errorf("%q", answers)
	}
	// a right one, by one press
	f.throws = []int{32}
	said, box, answers = f.answer(box, answers, "Again")
	if f.purseNow() != 350 || strings.Join(said, "|") != "op:0052|ask:32! Below 33 wins 150! Again? Stake 50, purse 350." {
		t.Errorf("purse %d, %q", f.purseNow(), said)
	}
	if got := f.pot(); got != 1002 { // two in the hundred of two stakes of 50
		t.Errorf("the pot holds %v", got)
	}
	// another stake, and leaving
	said, box, answers = f.answer(box, answers, "Another stake.")
	if len(said) != 1 || answers[0] != "Not today." {
		t.Errorf("%q %q", said, answers)
	}
	if said, _, _ = f.answer(box, answers, "Not today."); len(said) != 0 || f.thrown != 2 {
		t.Errorf("%q, %d throws", said, f.thrown)
	}
	// his rules are not told again the same day
	if said, _, _ = f.talkTo(f.him); len(said) != 1 {
		t.Errorf("%q", said)
	}
	f.now = f.now.Add(13 * time.Hour)
	if said, _, _ = f.talkTo(f.him); len(said) != 3 {
		t.Errorf("%q", said)
	}
	if f.purseNow() != 350 {
		t.Errorf("purse %d", f.purseNow())
	}
}

// Every guess pays exactly what its box says, and the purse never moves by
// anything else: each of them over every throw there is.
func TestDicePaysWhatItSays(t *testing.T) {
	f := newDiceFixture(t, 1000000, `INSERT INTO dicetables (npc, pot_times) VALUES ('Lucky Grix', 0)`)
	f.tw.s.SetDialogRoom(12)
	box, answers := f.sit("1,000 tunar")
	purse := 1000000
	pays := regexp.MustCompile(`^(Below|Above|Exactly) (\d+): (\d+) in 100, pays ([\d,]+)$`)
	guesses := append([]string(nil), answers[:len(answers)-1]...)
	if len(guesses) != 8 {
		t.Fatalf("%q", guesses)
	}
	staked, paid := 0, 0
	for _, g := range guesses {
		m := pays.FindStringSubmatch(g)
		if m == nil {
			t.Fatalf("%q", g)
		}
		n, _ := strconv.Atoi(m[2])
		of, _ := strconv.Atoi(m[3])
		pay, _ := strconv.Atoi(strings.ReplaceAll(m[4], ",", ""))
		won := 0
		for throw := 1; throw <= database.DiceSides; throw++ {
			f.throws = []int{throw}
			_, box, answers = f.answer(box, answers, g)
			right := m[1] == "Below" && throw < n || m[1] == "Above" && throw > n || m[1] == "Exactly" && throw == n
			purse -= 1000
			staked += 1000
			if right {
				purse += pay
				paid += pay
				won++
			}
			if f.tw.p.Tunar != purse {
				t.Fatalf("%s, thrown %d: purse %d, want %d", g, throw, f.tw.p.Tunar, purse)
			}
		}
		if won != of {
			t.Errorf("%s: %d throws win", g, won)
		}
	}
	if f.purseNow() != purse || paid >= staked*97/100 || paid < staked*90/100 {
		t.Errorf("purse %d, staked %d, paid %d", f.purseNow(), staked, paid)
	}
	if f.pot() != 1000 { // no pot is played, none grows past what a stake adds
		t.Logf("pot %v", f.pot())
	}
}

func TestDiceRefusesWhatThePurseLacks(t *testing.T) {
	f := newDiceFixture(t, 9, "")
	said, box, _ := f.talkTo(f.him)
	if box != 0 || !strings.Contains(said[len(said)-1], "does not hold even 10 tunar") {
		t.Errorf("%q", said)
	}
	// spent between the box and its answer: nothing is thrown
	f.purse(60)
	box, answers := f.sit("50 tunar")
	f.purse(20)
	said, box, answers = f.answer(box, answers, "Below 48")
	if f.thrown != 0 || f.purseNow() != 20 || !strings.HasPrefix(said[0], "ask:Your purse is too light for that.") {
		t.Errorf("%d throws, purse %d, %q", f.thrown, f.purseNow(), said)
	}
	if strings.Join(answers, "|") != "Not today.|10 tunar|How is it played?" {
		t.Errorf("%q", answers)
	}
	// the last of it lost: he asks for a stake the purse holds
	_, box, answers = f.answer(box, answers, "10 tunar")
	f.throws = []int{90, 90}
	_, box, answers = f.answer(box, answers, "Below 48")
	said, box, _ = f.answer(box, answers, "Again")
	if f.purseNow() != 0 || box != 0 || !strings.Contains(said[len(said)-1], "90. Below 48 loses. Your purse does not hold even 10 tunar.") {
		t.Errorf("purse %d, %q", f.purseNow(), said)
	}
}

func TestDiceOldBoxesAndPlaces(t *testing.T) {
	f := newDiceFixture(t, 1000, "")
	box, answers := f.sit("10 tunar")
	first := box
	_, box, answers = f.answer(box, answers, "Below 48")
	f.tw.pick(first, 0) // answered before
	f.tw.pick(box, 200) // no such answer
	f.tw.pick(box, 255) // closed
	if said, _, _ := f.heard(); f.thrown != 1 || len(said) != 0 {
		t.Errorf("%d throws, %q", f.thrown, said)
	}
	f.tw.p.X += 40
	said, _, _ := f.answer(box, answers, "Again")
	if f.thrown != 1 || len(said) != 1 {
		t.Errorf("from afar: %d throws, %q", f.thrown, said)
	}
	f.tw.p.X -= 40
	box, answers = f.sit("10 tunar")
	hp := f.tw.p.HP
	f.tw.p.HP = 0
	if f.answer(box, answers, "Below 48"); f.thrown != 1 {
		t.Error("a dead player threw")
	}
	f.tw.p.HP = hp
	// shut: no box, and an old one plays nothing
	box, answers = f.sit("10 tunar")
	f.exec(`UPDATE dicetables SET open = 0`)
	f.d.Refresh()
	if f.answer(box, answers, "Below 48"); f.thrown != 1 {
		t.Error("a shut table threw")
	}
	if said, box, _ := f.talkTo(f.him); box != 0 || len(said) != 1 || !strings.Contains(said[0], "No dice now.") {
		t.Errorf("%q", said)
	}
	if f.purseNow() != 1000-10+20 { // the one throw, a 1, won
		t.Errorf("purse %d", f.purseNow())
	}
}

// Sent away with a question open (his season off: a GM's trigger), he takes no
// stake; back, he does.
func TestDiceSentAway(t *testing.T) {
	f := newDiceFixture(t, 1000, "")
	box, answers := f.sit("50 tunar")
	f.exec(`INSERT INTO npcseason (name, season) VALUES ('Lucky Grix', 'Casino Emissary')`)
	turn := func() {
		t.Helper()
		if _, _, err := f.tw.w.LoadSpawnOnly(f.db); err != nil {
			t.Fatal(err)
		}
	}
	turn()
	if said, _, _ := f.answer(box, answers, "Below 48"); f.thrown != 0 || f.purseNow() != 1000 || len(said) != 1 {
		t.Fatalf("sent away: %d thrown, a purse of %d, %q", f.thrown, f.purseNow(), said)
	}
	f.exec(`INSERT INTO gmseasons (name, active) VALUES ('Casino Emissary', 1)`)
	turn()
	box, answers = f.sit("50 tunar")
	if f.answer(box, answers, "Below 48"); f.thrown != 1 {
		t.Errorf("back: %d thrown", f.thrown)
	}
}

// While the dice are in the air another talk starts no second game, and the
// money is kept at once.
func TestDiceOneThrowAtATime(t *testing.T) {
	f := newDiceFixture(t, 1000, "")
	f.hold = true
	box, answers := f.sit("250 tunar")
	f.throws = []int{99}
	if said, _, _ := f.answer(box, answers, "Below 48"); strings.Join(said, "|") != "op:0775" {
		t.Errorf("told before its time: %q", said)
	}
	if f.purseNow() != 750 {
		t.Errorf("purse %d", f.purseNow())
	}
	if said, box, _ := f.talkTo(f.him); len(said) != 0 || box != 0 {
		t.Errorf("a second game: %q", said)
	}
	f.held[0]()
	if said, box, _ := f.heard(); box == 0 || said[len(said)-1] != "ask:99. Below 48 loses. Again? Stake 250, purse 750." {
		t.Errorf("%q", said)
	}
	// gone before it is told: nothing is sent, nothing is stuck
	f.held = nil
	box, answers = f.sit("250 tunar")
	f.answer(box, answers, "Below 48")
	f.tw.s.SetECSEntity(nil)
	f.held[0]()
	f.tw.s.SetECSEntity(f.tw.p)
	if said, _, _ := f.heard(); len(said) != 0 || f.d.rolling[f.tw.p.CharServerID] {
		t.Errorf("%q", said)
	}
}

func TestDicePot(t *testing.T) {
	f := newDiceFixture(t, 10000, "")
	f.tw.s.SetDialogRoom(12)
	f.exec(`INSERT INTO dicepots (npc, pot) VALUES ('Lucky Grix', 5000)`)
	f.d.Refresh()
	if f.pot() != 5000 {
		t.Fatalf("a GM's pot not taken up: %v", f.pot())
	}
	box, answers := f.sit("10 tunar")
	f.throws = []int{100, 40} // a hundred, and not again
	said, box, answers := f.answer(box, answers, "Above 95")
	if f.purseNow() != 10000-10+190 || !hasMsg(said, "box:Lucky Grix: 100! Now I throw for the pot... 40.*") {
		t.Errorf("purse %d, %q", f.purseNow(), said)
	}
	f.throws = []int{100, 100} // the pot, 200 times the stake of it, a wrong guess's
	said, box, answers = f.answer(box, answers, "Below 48")
	if f.purseNow() != 10180-10+2000 || !hasMsg(said, "box:Lucky Grix: 100! And again for the pot... 100!*") {
		t.Errorf("purse %d, %q", f.purseNow(), said)
	}
	if got := f.pot(); got < 3000.39 || got > 3000.41 {
		t.Errorf("left in the pot: %v", got)
	}
	pots, _ := f.db.DicePots()
	if p := pots["lucky grix"]; p.Winner != "Talker" || p.Won != 2000 || p.Pot != 3000 || p.WonAt != "2026-12-30T09:30:00Z" {
		t.Errorf("%+v", p)
	}
	// a stake that covers all of it: what it starts from is there again
	_, box, answers = f.answer(box, answers, "Another stake.")
	_, box, answers = f.answer(box, answers, "250 tunar")
	f.throws = []int{100, 100}
	f.answer(box, answers, "Below 48")
	if f.purseNow() != 12170-250+3005 || f.pot() != 1000 {
		t.Errorf("purse %d, pot %v", f.purseNow(), f.pot())
	}
	// kept as it grows, and its own writing is no GM's
	f.d.mu.Lock()
	f.d.pots["lucky grix"].held = 1017.25
	f.d.mu.Unlock()
	f.d.savePots()
	f.d.mu.Lock()
	f.d.pots["lucky grix"].held = 1020
	f.d.mu.Unlock()
	f.d.Refresh()
	if pots, _ = f.db.DicePots(); pots["lucky grix"].Pot != 1017.25 || f.pot() != 1020 || pots["lucky grix"].Winner != "Talker" {
		t.Errorf("%+v, held %v", pots, f.pot())
	}
	// told with his rules, and in the lines he calls out
	f.now = f.now.Add(13 * time.Hour)
	if said, _, _ = f.talkTo(f.him); !strings.HasSuffix(said[1], "The last to do it was Talker: 3,005 tunar. I still weep.") {
		t.Errorf("%q", said)
	}
	for line, want := range map[string]string{"The pot holds {pot} tunar!": "The pot holds 1,020 tunar!", "Come!": "Come!"} {
		if got := f.d.words("lucky grix", line); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	if got := f.d.words("Tinker Bomag", "{pot}"); got != "" {
		t.Errorf("%q", got)
	}
}

// A big win is called out by him, and not one after the other.
func TestDiceCriesABigWin(t *testing.T) {
	f := newDiceFixture(t, 100000, "")
	f.tw.s.SetDialogRoom(12)
	_, box, answers := f.talkTo(f.him)
	_, box, answers = f.answer(box, answers, "10 tunar")
	f.throws = []int{3}
	said, box, answers := f.answer(box, answers, "Below 5")
	if !hasMsg(said, "chat:Lucky Grix: 3! Talker takes 230 tunar off me! Who is next?") {
		t.Errorf("%q", said)
	}
	f.throws = []int{2}
	if said, box, answers = f.answer(box, answers, "Below 5"); hasMsg(said, "chat:*") {
		t.Errorf("again at once: %q", said)
	}
	f.now = f.now.Add(diceCryEvery)
	f.throws = []int{4, 1}
	if said, box, answers = f.answer(box, answers, "Below 48"); hasMsg(said, "chat:*") {
		t.Errorf("a small win: %q", said)
	}
	if said, _, _ = f.answer(box, answers, "Below 5"); !hasMsg(said, "chat:Lucky Grix: 1!*") {
		t.Errorf("%q", said)
	}
}

// A PS2's box holds six answers: every guess is reached, and none that would
// pay past the most is offered.
func TestDiceSixAnswersABox(t *testing.T) {
	f := newDiceFixture(t, 50000, "")
	if f.tw.s.DialogRoom() != session.RetailDialogRoom {
		t.Fatal("not a PS2's box")
	}
	_, box, answers := f.talkTo(f.him)
	if strings.Join(answers, "|") != "Not today.|10 tunar|50 tunar|250 tunar|1,000 tunar|5,000 tunar" {
		t.Errorf("%q", answers)
	}
	_, box, answers = f.answer(box, answers, "5,000 tunar")
	seen := append([]string(nil), answers...)
	for len(answers) <= 6 && answers[len(answers)-1] != "Back" {
		_, box, answers = f.answer(box, answers, "More...")
		seen = append(seen, answers...)
	}
	all := strings.Join(seen, "|")
	for _, g := range []string{"Below 48", "Above 53", "Below 33", "Below 20", "Below 10", "Above 95", "Below 5:", "Another stake."} {
		if !strings.Contains(all, g) {
			t.Errorf("%q not among %q", g, seen)
		}
	}
	if strings.Contains(all, "Exactly 77") {
		t.Errorf("%q would pay 450,000", seen)
	}
	f.throws = []int{4}
	said, box, answers := f.answer(box, answers, "Below 5")
	if f.purseNow() != 50000-5000+115000 || box == 0 || answers[0] != "Again: below 5, pays 115,000" || len(answers) != 6 {
		t.Errorf("purse %d, %q, %q", f.purseNow(), said, answers)
	}
}

// The words fit the boxes at the largest figures a game can show.
func TestDiceWordsFit(t *testing.T) {
	f := newDiceFixture(t, 2000000000, "")
	f.exec(`INSERT INTO dicepots (npc, pot, winner, won) VALUES ('Lucky Grix', 999999999, 'Abcdefghijklmno', 999999999)`)
	f.d.pots = map[string]*dicePot{}
	f.d.Refresh()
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
	said, box, answers := f.talkTo(f.him)
	fits(said)
	_, box, answers = f.answer(box, answers, "5,000 tunar")
	for i := 0; i < 3; i++ {
		f.throws = []int{4 + 90*i}
		for !strings.Contains(strings.Join(answers, "|"), "Below 5:") {
			_, box, answers = f.answer(box, answers, "More...")
		}
		said, box, answers = f.answer(box, answers, "Below 5:")
		fits(said)
	}
	if t.Failed() {
		fmt.Println(said)
	}
}
