package handlers

import (
	"encoding/binary"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
)

// shoutRows are the test catalog and a five-rank Shout line, each rank needing
// the spell the one before gives and replacing it with its own (Shout 1 needs
// and replaces Taunt, 500): ids 101-105, spells 701-705, costing 10 to 50.
func shoutRows(edit func(i int, r *database.CMRankRow)) []database.CMRankRow {
	rows := testCatalog()
	for i := 1; i <= 5; i++ {
		prev, prevName := 700+i-1, fmt.Sprintf("Shout %d", i-1)
		if i == 1 {
			prev, prevName = 500, "Taunt"
		}
		r := database.CMRankRow{ID: 100 + i, Classes: 32767, Races: 2047, Mastery: "Shout", Rank: i, Name: fmt.Sprintf("Shout %d", i),
			Cost: 10 * i, Level: 1, Effects: "STR:1",
			Requires: prevName + "@1", RequireSpells: fmt.Sprint(prev), Removes: prevName + "@1", RemoveSpells: fmt.Sprint(prev),
			Adds: fmt.Sprintf("Shout %d@1", i), AddSpells: fmt.Sprint(700 + i), Enabled: true}
		if i > 1 {
			r.Parent = 100 + i - 1
		}
		if edit != nil {
			edit(i, &r)
		}
		rows = append(rows, r)
	}
	return rows
}

// newRunTest is newCMTest with the Shout line, points and a store that keeps
// what each purchase took (cmtaken.go).
func newRunTest(t *testing.T, level, points int, edit func(i int, r *database.CMRankRow)) (*cmTest, *takenMastery) {
	c := newCMTest(t, 0, 0, level)
	c.w.gw.SetCMCatalog(shoutRows(edit))
	store := &takenMastery{}
	store.book = c.book
	c.h.SetStore(store)
	c.kept = &store.keptMastery
	c.p.Mastery.Points = points
	return c, store
}

// runHeard is what a run sent: its box (id, question, answers), its Recv05s,
// and its lines.
type runHeard struct {
	box      uint32
	question string
	answers  []string
	bought   [][]byte
	lines    []line
}

func (h runHeard) said() string { return strings.Join(texts(h.lines), " | ") }

// runMsgs reads what c's session was sent since the last look.
func runMsgs(c *cmTest) runHeard {
	c.t.Helper()
	var out runHeard
	for _, l := range heard(c.t, c.sess) {
		switch l.op {
		case protocol.OpcodeClientMessage, protocol.OpcodeErrorMessage, protocol.OpcodeColoredChat:
			out.lines = append(out.lines, l)
		}
	}
	for _, m := range c.sess.Queue().GetPending() {
		d := m.Data()
		switch protocol.GameOpcode(binary.LittleEndian.Uint16(d)) {
		case protocol.OpcodeQuestPopupMulti:
			out.box = binary.LittleEndian.Uint32(d[2:])
			q, rest := readWideLine(d[6:])
			out.question = q
			n := int(rest[0])
			rest = rest[1:]
			out.answers = nil
			for i := 0; i < n; i++ {
				var a string
				a, rest = readWideLine(rest)
				out.answers = append(out.answers, a)
			}
		case protocol.OpcodeClassMasteryServer:
			if d[2] == cmRespBought {
				out.bought = append(out.bought, d[2:])
			}
		}
	}
	return out
}

// ask is /mastery rest from c's player.
func (c *cmTest) ask(rest string) runHeard {
	c.t.Helper()
	c.sess.Queue().GetPending()
	c.h.RunCommand(c.sess, c.p, rest)
	return runMsgs(c)
}

// answer is the box's answer.
func (c *cmTest) answer(box uint32, option byte) runHeard {
	c.t.Helper()
	c.sess.Queue().GetPending()
	if !c.h.AnswerRun(c.sess, c.p, box, option) {
		c.t.Fatalf("box %08X was not taken as a run's", box)
	}
	return runMsgs(c)
}

// bookIDs is the book's spells, sorted.
func bookIDs(b *fakeBook) []int {
	return slices.Sorted(maps.Keys(b.spells))
}

// Five ranks bought at once are five bought in the window: the same points,
// ranks, rows, book and cmtaken rows, each rank's need of the spell the one
// before gives met as it is bought. The run asks once, names the ranks and the
// cost, and says one line for them all; its five Recv05s carry the known flags
// in the last alone and read as CLIENT reads them.
func TestCMRunIsFiveSinglePurchases(t *testing.T) {
	run, runStore := newRunTest(t, 60, 400, nil)
	single, singleStore := newRunTest(t, 60, 400, nil)

	asked := run.ask("shout 5")
	if asked.box&0xFF000000 != masteryBoxMark || asked.question != "Buy ranks 1-5 of Shout for 150 of your 400 mastery points?" ||
		!slices.Equal(asked.answers, []string{"Yes, buy them", "No"}) || len(asked.lines) != 0 {
		t.Fatalf("asked: %08X %q %v, said %q", asked.box, asked.question, asked.answers, asked.said())
	}
	if len(run.p.CMs) != 0 || run.p.Mastery.Points != 400 {
		t.Fatalf("asking bought: %v %+v", run.p.CMs, run.p.Mastery)
	}
	got := run.answer(asked.box, 0)
	for id := 101; id <= 105; id++ {
		if rs, red := single.send(cmBuy, id); len(red) != 0 || rs[0][0] != cmRespBought {
			t.Fatalf("the window's purchase of %d: % x %v", id, rs, red)
		}
	}

	if run.p.Mastery != single.p.Mastery || run.p.Mastery.Points != 250 || run.p.Mastery.Spent != 150 {
		t.Errorf("points: run %+v, window %+v; want 250 left, 150 spent", run.p.Mastery, single.p.Mastery)
	}
	if !reflect.DeepEqual(run.p.CMs, single.p.CMs) || len(run.p.CMs) != 5 {
		t.Errorf("ranks: run %v, window %v", run.p.CMs, single.p.CMs)
	}
	if !reflect.DeepEqual(run.kept.owned, single.kept.owned) || !reflect.DeepEqual(run.kept.rows, single.kept.rows) {
		t.Errorf("rows: run %v %v, window %v %v", run.kept.owned, run.kept.rows, single.kept.owned, single.kept.rows)
	}
	if b := bookIDs(run.book); !slices.Equal(b, bookIDs(single.book)) || !slices.Equal(b, []int{705}) {
		t.Errorf("books: run %v, window %v; want [705]", b, bookIDs(single.book))
	}
	if !reflect.DeepEqual(runStore.taken, singleStore.taken) || !runStore.taken[103][702] {
		t.Errorf("cmtaken: run %v, window %v", runStore.taken, singleStore.taken)
	}
	if run.p.CMEffects != single.p.CMEffects || run.p.CMEffects[0] != 5 {
		t.Errorf("the masteries' stats: run STR %d, window STR %d", run.p.CMEffects[0], single.p.CMEffects[0])
	}

	if s := got.said(); s != "You have bought ranks 1-5 of Shout for 150 mastery points: 250 left." {
		t.Errorf("the run said %q", s)
	}
	if len(got.bought) != 5 {
		t.Fatalf("%d Recv05s, want 5", len(got.bought))
	}
	for i, b := range got.bought {
		r := &cmReader{b: b, o: 5}
		id, unspent, spent := r.u32(), r.u32(), r.u32()
		st := r.state()
		if r.err != nil || r.o != len(r.b) {
			t.Fatalf("Recv05 %d does not read as CLIENT reads it: %v", i, r.err)
		}
		cost := 0
		for k := 1; k <= i+1; k++ {
			cost += 10 * k
		}
		if int(id) != 101+i || int(unspent) != 400-cost || int(spent) != cost {
			t.Errorf("Recv05 %d: id %d, %d/%d", i, id, unspent, spent)
		}
		if last := i == 4; (len(st.flags) > 0) != last {
			t.Errorf("Recv05 %d carries %d flags (flags in the last alone)", i, len(st.flags))
		}
	}
}

// The points stop a run where they run out: the box asks what they reach and a
// line says the rank past it; a first rank they do not reach is refused, with
// no box. A run that changed between its box and its Yes (points spent
// elsewhere) is asked again as it stands, and buys nothing until then. "No"
// buys nothing, and an old box does nothing.
func TestCMRunStopsWhereThePointsDo(t *testing.T) {
	c, _ := newRunTest(t, 60, 45, nil)
	asked := c.ask("shout")
	if asked.question != "Buy ranks 1-2 of Shout for 30 of your 45 mastery points?" ||
		asked.said() != "Your points reach no further: Shout 3 costs 30, and you will have 15 left." {
		t.Fatalf("45 points: %q, said %q", asked.question, asked.said())
	}
	got := c.answer(asked.box, 0)
	if !reflect.DeepEqual(c.p.CMs, map[int]int{101: 10, 102: 20}) || c.p.Mastery.Points != 15 {
		t.Errorf("bought %v, %+v", c.p.CMs, c.p.Mastery)
	}
	if got.said() != "You have bought ranks 1-2 of Shout for 30 mastery points: 15 left." {
		t.Errorf("said %q", got.said())
	}
	if again := c.ask("shout"); again.box != 0 || again.said() != "You need 30 mastery points to buy Shout 3: you have 15." {
		t.Errorf("15 points for Shout 3: box %08X, said %q", again.box, again.said())
	}

	moved, _ := newRunTest(t, 60, 400, nil)
	first := moved.ask("shout 5")
	moved.p.Mastery.Points = 25 // spent elsewhere meanwhile
	re := moved.answer(first.box, 0)
	if len(moved.p.CMs) != 0 || re.box == first.box || re.box&0xFF000000 != masteryBoxMark ||
		re.question != "Buy Shout 1 for 10 of your 25 mastery points?" ||
		!strings.HasPrefix(re.said(), "Something has changed since you were asked.") {
		t.Fatalf("changed: bought %v, box %08X %q, said %q", moved.p.CMs, re.box, re.question, re.said())
	}
	if !slices.Equal(re.answers, []string{"Yes, buy it", "No"}) {
		t.Errorf("one rank's answers: %v", re.answers)
	}
	if old := moved.answer(first.box, 0); len(moved.p.CMs) != 0 || len(old.lines) != 0 {
		t.Errorf("the old box bought %v, said %q", moved.p.CMs, old.said())
	}
	if no := moved.answer(re.box, 1); len(moved.p.CMs) != 0 || no.said() != "Nothing bought." {
		t.Errorf("No: bought %v, said %q", moved.p.CMs, no.said())
	}
	if again := moved.answer(re.box, 0); len(moved.p.CMs) != 0 || len(again.lines) != 0 {
		t.Errorf("a box answered twice: bought %v, said %q", moved.p.CMs, again.said())
	}
}

// A rank refused for its level, or for a stat it needs, stops the run there:
// the ranks before it are bought, and why it stopped is said in BuyCM's words.
// A first rank the level refuses is refused at the asking, with no box.
func TestCMRunStopsAtARankRefused(t *testing.T) {
	c, _ := newRunTest(t, 30, 400, func(i int, r *database.CMRankRow) {
		if i == 3 {
			r.Level = 40
		}
	})
	asked := c.ask("shout 5")
	if asked.question != "Buy ranks 1-5 of Shout for 150 of your 400 mastery points?" {
		t.Fatalf("asked %q, said %q", asked.question, asked.said())
	}
	got := c.answer(asked.box, 0)
	if !reflect.DeepEqual(c.p.CMs, map[int]int{101: 10, 102: 20}) || c.p.Mastery.Points != 370 || len(got.bought) != 2 {
		t.Errorf("level 30: bought %v, %+v, %d Recv05s", c.p.CMs, c.p.Mastery, len(got.bought))
	}
	if want := "You have bought ranks 1-2 of Shout for 30 mastery points: 370 left. | Stopped at Shout 3: You must be level 40 to buy Shout 3."; got.said() != want {
		t.Errorf("said %q, want %q", got.said(), want)
	}

	weak, _ := newRunTest(t, 60, 400, func(i int, r *database.CMRankRow) {
		if i == 4 {
			r.MinStats = "STR:200"
		}
	})
	got = weak.answer(weak.ask("shout").box, 0)
	if !reflect.DeepEqual(weak.p.CMs, map[int]int{101: 10, 102: 20, 103: 30}) ||
		!strings.HasSuffix(got.said(), "Stopped at Shout 4: Your STR must be at least 200 to buy Shout 4.") {
		t.Errorf("STR 200: bought %v, said %q", weak.p.CMs, got.said())
	}

	low, _ := newRunTest(t, 30, 400, func(i int, r *database.CMRankRow) { r.Level = 40 })
	if asked := low.ask("shout"); asked.box != 0 || asked.said() != "You must be level 40 to buy Shout 1." {
		t.Errorf("Shout 1 at level 40: box %08X, said %q", asked.box, asked.said())
	}
}

// An unknown name and one several masteries begin are refused with the
// candidates; a rank held is refused, and a line held whole; a typed rank
// below 1 or no name is the usage. The control: a name the player's
// masteries alone begin is asked.
func TestCMRunRefusesWhatItCannotName(t *testing.T) {
	c, _ := newRunTest(t, 60, 400, nil)
	cases := map[string]string{
		"zzz":     `You have no mastery named "zzz".`,
		"d":       `"d" begins 2 masteries: Destroyer, Defender. Say more of its name.`,
		"b":       `"b" begins 2 masteries: Brawn, Battle Cry. Say more of its name.`,
		"shout 0": "Usage: /t mastery <name or id> [rank] - buys the ranks of a mastery you lack, up to that rank (else as many as your points reach), after one Yes.",
		"":        "Usage: /t mastery <name or id> [rank] - buys the ranks of a mastery you lack, up to that rank (else as many as your points reach), after one Yes.",
		"shout 6": "Shout has no rank 6 offered to you: its ranks go to 5.",
	}
	for rest, want := range cases {
		if got := c.ask(rest); got.box != 0 || got.said() != want {
			t.Errorf("%q: box %08X, said %q; want %q", rest, got.box, got.said(), want)
		}
	}
	c.answer(c.ask("shout 3").box, 0)
	if got := c.ask("shout 2"); got.box != 0 || got.said() != "You already have Shout 2." {
		t.Errorf("Shout 2 held: %q", got.said())
	}
	if got := c.ask("Sho"); got.question != "Buy ranks 4-5 of Shout for 90 of your 340 mastery points?" {
		t.Errorf("the control, the rest of Shout: %q, said %q", got.question, got.said())
	}
	c.answer(c.ask("shout").box, 0)
	if got := c.ask("SHOUT"); got.box != 0 || got.said() != "You already have every rank of Shout." {
		t.Errorf("Shout held whole: %q", got.said())
	}
}

// /mastery reaches the run from chat ("/mastery", "#mastery" and a PS2's
// "/t mastery"), its box's answer from HandleDialogueOption, and /help names
// it. The control: a tell to another word is still a tell.
func TestCMRunIsReachedFromChatAndTheBox(t *testing.T) {
	c, _ := newRunTest(t, 60, 400, nil)
	c.w.h.SetClassMastery(c.h)
	for _, typed := range []string{"/mastery shout 2", "#mastery shout 2", "/t mastery shout 2", "/tell Mastery Shout 2"} {
		c.sess.Queue().GetPending()
		c.w.say(c.sess, typed)
		if got := runMsgs(c); got.question != "Buy ranks 1-2 of Shout for 30 of your 400 mastery points?" {
			t.Errorf("%q: asked %q, said %q", typed, got.question, got.said())
		}
	}
	c.sess.Queue().GetPending()
	c.w.say(c.sess, "/mastery shout 2")
	box := runMsgs(c).box
	ih := &InteractHandler{gameWorld: c.w.gw, cm: c.h}
	if err := ih.HandleDialogueOption(c.sess, incoming(protocol.OpcodeDialogueBoxOption, append(u32b(box), 0))); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c.p.CMs, map[int]int{101: 10, 102: 20}) {
		t.Errorf("the box's Yes through HandleDialogueOption bought %v", c.p.CMs)
	}
	if !strings.Contains(strings.Join(playerHelpLines, "\n"), "/mastery <name or id> [rank]") {
		t.Error("/help does not name /mastery")
	}
	c.sess.Queue().GetPending()
	c.w.say(c.sess, "/t Masterful hello")
	if got := runMsgs(c); got.box != 0 {
		t.Errorf("the control, a tell to Masterful, was asked %q", got.question)
	}
}
