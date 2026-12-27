package handlers

import (
	"encoding/binary"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// reviewWorld is campWorld with account 1 a GM and account 2 a tester, and
// three more wolves in the camp.
type reviewWorld struct {
	*chatWorld
	t      *testing.T
	db     *database.SQLiteDB
	gs, ts *session.Session
	gp, tp *entity.Player
	object uint32
}

func newReviewWorld(t *testing.T) *reviewWorld {
	t.Helper()
	c, db, _, gs, gp, ts, tp := campWorldWithPlayer(t)
	c.h.SetAccessLevels(subs{levels{1: 1, 2: 0, 3: 1}, map[int]bool{2: true, 5: true}})
	gp.AccountID, tp.AccountID = 1, 2
	w := &reviewWorld{c, t, db, gs, ts, gp, tp, 100300}
	c.h.SendGMChannel(gs) // their world entries: a GM's, a tester's
	c.h.SendGMChannel(ts)
	for i := range 3 {
		w.exec(`INSERT INTO npcs (id, npc_name, world, x_coord, y_coord, z_coord, facing, modelid, size, npc_level, npc_type,
			race, zone) SELECT ?, npc_name, world, ?, 50, ?, 0, modelid, size, npc_level, npc_type, race, zone FROM npcs WHERE id = ?`,
			campDummy+1+i, 25110+10*i, 15010+10*i, campWolfNear)
	}
	c.gw.LoadNPCs(database.NewNPCStore(db))
	c.gw.SetRoamRadius(0) // state compares where they stand: none sets off on a wander while sees ticks the world
	return w
}

func (w *reviewWorld) exec(q string, args ...any) {
	w.t.Helper()
	if _, err := w.db.Exec(q, args...); err != nil {
		w.t.Fatal(err)
	}
}

// must says line and wants part in a reply.
func (w *reviewWorld) must(s *session.Session, line, part string) {
	w.t.Helper()
	gmReplies(w.t, s)
	w.say(s, line)
	if l := gmReplies(w.t, s); !hasLine(l, part) {
		w.t.Fatalf("%s: %q, want %q", line, l, part)
	}
}

func (w *reviewWorld) target(p *entity.Player, s *session.Session, id int64) {
	w.object++
	targetAs(p, entity.EntityID(id), w.object, s)
}

// ghost is suggestion id's (first) ghost's entity id.
func ghost(id int64) int64 { return 0x6D000000 + id*ghostsEach }

// sees is how many ghosts s's client is shown, by the world's own ticks.
func (w *reviewWorld) sees(s *session.Session) int {
	w.t.Helper()
	for range 2 * entity.VisibilityTickInterval {
		w.gw.Tick(time.Now())
	}
	seen := map[entity.EntityID]bool{} // each once: targetAs may have put one on two channels
	for _, id := range entity.GetOrCreateVisibility(s).ChannelEntity {
		if id >= 0x6D000000 && id < 0x6E000000 {
			seen[id] = true
		}
	}
	return len(seen)
}

// state is all an unapproved suggestion must leave as it is: every NPC's rows,
// the audit log, and where the world's NPCs stand.
func (w *reviewWorld) state() string {
	w.t.Helper()
	var b strings.Builder
	rows, err := w.db.Query(`SELECT id, x_coord || ' ' || z_coord || ' ' || facing FROM npcs UNION ALL SELECT npc_row, 'hidden' FROM npchidden
		UNION ALL SELECT npcid, 'wanders ' || radius FROM npcwander UNION ALL SELECT COUNT(*), 'audit lines' FROM gm_audit ORDER BY 1, 2`)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		var s string
		if err := rows.Scan(&id, &s); err != nil {
			w.t.Fatal(err)
		}
		fmt.Fprintln(&b, id, s)
		ids = append(ids, id)
	}
	for _, id := range append(ids, w.next()) {
		if st, ok := w.gw.NPCStateOf(entity.EntityID(id)); ok {
			fmt.Fprintln(&b, "world", id, st.X, st.Z)
		}
	}
	return b.String()
}

func (w *reviewWorld) next() int64 {
	return int64(count(w.t, w.db, `SELECT MAX(id) + 1 FROM npcs`))
}

func (w *reviewWorld) status(s string) int {
	w.t.Helper()
	return count(w.t, w.db, `SELECT COUNT(*) FROM testersuggestions WHERE status = ?`, s)
}

func (w *reviewWorld) wantAt(when string, id int64, x float32) {
	w.t.Helper()
	st, ok := w.gw.NPCStateOf(entity.EntityID(id))
	if x == 0 && ok || x != 0 && (!ok || st.X != x) {
		w.t.Fatalf("%s: row %d at %v (%v), want %v", when, id, st.X, ok, x)
	}
}

// suggestCamp has the tester place 5, copy 3 and delete 3 in the camp.
func (w *reviewWorld) suggestCamp() (old []int64) {
	w.t.Helper()
	old = []int64{campDummy + 1, campDummy + 2, campDummy + 3}
	for i := range 5 {
		stand(w.chatWorld, w.tp, 25100+float32(i), 50, 15000, 0)
		w.must(w.ts, "/place wolf", "nothing changes until a GM approves it")
	}
	for i, word := range []string{"/copy", "#clone", "/t copy"} {
		stand(w.chatWorld, w.tp, 25140+float32(i), 50, 15000, 0)
		w.target(w.tp, w.ts, old[0])
		w.must(w.ts, word, "add wolf (a copy of row")
	}
	for _, id := range old {
		w.target(w.tp, w.ts, id)
		w.must(w.ts, "/delete", "take out wolf")
	}
	if n := w.status("waiting"); n != 11 {
		w.t.Fatalf("%d suggestions waiting", n)
	}
	return old
}

// A tester places 5, copies 3 and deletes 3 in a camp: nothing real changes.
// Its tester sees its own ghosts always; a GM or another tester sees them while
// its /review switch is on, a review open or not, and a player never; a GM or
// tester who is one no more sees none and has its switch off at its next world
// entry, and another tester changes none of them. A GM is taken to the camp,
// nothing changed still; approved, all of it is real at once, audited as the
// GM's, and no ghost is left.
func TestAGMApprovesATestersCamp(t *testing.T) {
	w := newReviewWorld(t)
	ps, pp := w.join(4, "Player", 25100, 15000, 0)
	ps.SetAccountID(4)
	pp.AccountID = 4
	w.exec(database.GMAuditSchema)
	was, first := w.state(), w.next()
	old := w.suggestCamp()
	stand(w.chatWorld, w.gp, 25100, 50, 15000, 0)
	if n := w.sees(w.ts); n != 11 {
		t.Fatalf("the tester sees %d ghosts", n)
	}
	if w.sees(ps) != 0 || w.sees(w.gs) != 0 {
		t.Fatal("a player, or a GM with its switch off, sees ghosts")
	}
	w.must(w.gs, "/review", "ghosts on: 11 suggestion(s) waiting in 1 camp(s)")
	if w.sees(w.gs) != 11 {
		t.Fatal("a GM with its switch on does not see the ghosts")
	}
	w.must(w.gs, "/review", "ghosts off: 11 suggestion(s) waiting")
	if w.sees(w.gs) != 0 {
		t.Fatal("a GM with its switch off sees the ghosts")
	}
	w.must(w.ts, "/review", "ghosts on")
	w.must(w.ts, "/review", "Your own still show")
	if w.sees(w.ts) != 11 {
		t.Fatal("the tester, its switch off, does not see its own ghosts")
	}
	t2s, t2p := w.join(5, "Othertester", 25100, 15000, 0) // a tester too (subs: 2 and 5)
	t2s.SetAccountID(5)
	t2p.AccountID = 5
	w.h.SendGMChannel(t2s)
	g2s, g2p := w.join(3, "Othergm", 25100, 15000, 0) // a GM too (levels: 1 and 3)
	g2s.SetAccountID(3)
	g2p.AccountID = 3
	w.h.SendGMChannel(g2s)
	if w.sees(t2s) != 0 || w.sees(g2s) != 0 {
		t.Fatal("another tester, or another GM, sees the ghosts with its switch off")
	}
	w.must(t2s, "/review", "ghosts on")
	w.must(g2s, "/t review", "ghosts on")
	if w.sees(t2s) != 11 || w.sees(g2s) != 11 {
		t.Fatal("another tester, or another GM, does not see the ghosts with its switch on")
	}
	// seeing them, no tester decides them, the one whose they are neither
	for _, ts := range []*session.Session{t2s, w.ts} {
		for _, line := range []string{"/review approve", "/review deny", "/review approve 1", "/review here",
			"/review 1", "/t review approve", "/t review deny 1"} {
			w.must(ts, line, "a GM approves or denies them")
		}
		w.must(ts, "/reviewport", "Unrecognized command")
	}
	if w.status("waiting") != 11 || w.state() != was {
		t.Fatal("a tester decided a suggestion")
	}
	w.target(t2p, t2s, ghost(1))
	w.must(t2s, "/move", "that ghost is "+w.tp.Name+"'s suggestion, not yours")
	w.must(t2s, "/delete", "that ghost is "+w.tp.Name+"'s suggestion, not yours")
	w.h.SetAccessLevels(subs{levels{1: 1, 2: 0, 3: 0}, map[int]bool{2: true}}) // 3 a GM, 5 a tester no more
	w.h.SendGMChannel(t2s)                                                     // their next world entries
	w.h.SendGMChannel(g2s)
	if w.sees(t2s) != 0 || w.sees(g2s) != 0 || w.sees(w.ts) != 11 || w.gw.GhostView(3) || w.gw.GhostView(5) {
		t.Fatal("a GM or tester no more still sees the ghosts or has its switch on, or the tester does not see its own")
	}
	stand(w.chatWorld, w.gp, 1000, 50, 1000, 0)
	w.must(w.gs, "/review list", "8 add, 3 remove, by "+w.tp.Name)
	w.must(w.gs, "/review 1", "11. take out wolf")
	if w.gp.X < 25000 || w.gp.X > 25200 {
		t.Fatalf("the GM is at %v", w.gp.X)
	}
	if w.sees(w.gs) != 11 || w.sees(ps) != 0 {
		t.Fatal("the reviewing GM does not see the ghosts, or a player does")
	}
	if now := w.state(); now != was {
		t.Fatalf("changed before an approval:\n%s\nwas\n%s", now, was)
	}
	w.must(w.gs, "/review close", "still waits")
	if w.sees(w.gs) != 11 || w.sees(w.ts) != 11 {
		t.Fatal("a closed review took the ghosts away")
	}

	w.must(w.gs, "/review here", "1. add wolf")
	w.must(w.gs, "/review approve", "Approved 11 suggestion(s). Nothing is left here")
	for i := range int64(8) {
		if _, ok := w.gw.NPCStateOf(entity.EntityID(first + i)); !ok {
			t.Fatalf("approved row %d is not in the world", first+i)
		}
	}
	for _, id := range old {
		w.wantAt("approved", id, 0)
	}
	if w.next() != first+8 || count(t, w.db, `SELECT COUNT(*) FROM npchidden`) != 3 || w.status("approved") != 11 ||
		count(t, w.db, `SELECT COUNT(*) FROM gm_audit WHERE accountid = 1 AND detail LIKE 'tester suggestion%'`) < 11 {
		t.Fatal("the approved rows or their audit lines are not right")
	}
	if w.sees(w.gs) != 0 || w.sees(w.ts) != 0 {
		t.Fatal("ghosts are left")
	}
	w.must(w.gs, "/review list", "No tester suggestions are waiting")
	w.must(w.gs, "/reviewport", "No tester suggestions are waiting")
}

// Denied, nothing ever changes and the ghosts go.
func TestAGMDeniesATestersCamp(t *testing.T) {
	w := newReviewWorld(t)
	w.exec(database.GMAuditSchema)
	was := w.state()
	w.suggestCamp()
	w.must(w.gs, "/review 5", "1. add wolf")
	w.must(w.gs, "/review deny", "Denied 11 suggestion(s). Nothing is left here")
	if now := w.state(); now != was || w.status("denied") != 11 || w.sees(w.ts) != 0 {
		t.Fatalf("a denied camp changed something:\n%s\nwas\n%s", now, was)
	}
}

// Some are approved and others denied by their numbers; a /move and a /roamer
// of one creature are one suggestion, approved together.
func TestAReviewDecidesSome(t *testing.T) {
	w := newReviewWorld(t)
	stand(w.chatWorld, w.tp, 25090, 51, 15090, 1)
	w.target(w.tp, w.ts, campWolfNear)
	w.must(w.ts, "/move", "Suggestion 1: move wolf")
	w.target(w.tp, w.ts, campWolfNear)
	w.must(w.ts, "/roamer 500", "Suggestion 1 changed: move wolf")
	w.must(w.ts, "/place wolf", "Suggestion 2")
	w.must(w.ts, "/place wolf roamer", "Suggestion 3")
	id := w.next()
	w.must(w.gs, "/t review 1", "1. move wolf")
	w.must(w.gs, "/review approve 4", "not a number on this review's list")
	w.must(w.gs, "/review deny 2", "Denied 1 suggestion(s). 2 left")
	w.must(w.gs, "/review approve 2", "not a number on this review's list")
	w.wantAt("undecided", campWolfNear, 25080)
	w.must(w.gs, "/review approve 1 3", "Approved 2 suggestion(s). Nothing is left")
	w.wantAt("approved", campWolfNear, 25090)
	w.wantAt("approved", id, 25090)
	for row, want := range map[entity.EntityID]float32{campWolfNear: 500, entity.EntityID(id): database.RoamerRadius} {
		if r, ok := w.gw.RowWanderOf(row); !ok || r != want {
			t.Errorf("row %d wanders %v (%v), want %v", row, r, ok, want)
		}
	}
	if w.next() != id+1 {
		t.Error("the denied one was made")
	}
}

// A suggestion is not approved when its creature was changed since, nor decided
// when its tester changed it since the GM's list, until the GM lists it again.
func TestAStaleSuggestionIsNotApproved(t *testing.T) {
	w := newReviewWorld(t)
	stand(w.chatWorld, w.tp, 25090, 50, 15080, 0)
	w.target(w.tp, w.ts, campWolfNear)
	w.must(w.ts, "/move", "Suggestion 1")
	w.must(w.ts, "/place wolf", "Suggestion 2")
	stand(w.chatWorld, w.gp, 25100, 50, 15080, 0)
	w.target(w.gp, w.gs, campWolfNear)
	w.must(w.gs, "/move", "Moved wolf")
	w.must(w.gs, "/review here", "cannot be approved")
	w.must(w.gs, "/review approve 1", "not decided: its creature was changed")
	w.wantAt("a GM's move", campWolfNear, 25100)
	w.must(w.gs, "/review deny 1", "Denied 1")

	stand(w.chatWorld, w.tp, 25095, 50, 15080, 0)
	w.target(w.tp, w.ts, ghost(2))
	w.must(w.ts, "/move", "Suggestion 2 changed")
	id := w.next()
	w.must(w.gs, "/review approve", "not decided: its tester changed it")
	w.wantAt("not listed again", id, 0)
	w.must(w.gs, "/review list", "(25095,")
	w.must(w.gs, "/review approve", "Approved 1")
	w.wantAt("listed again", id, 25095)
}

// A tester's commands on its own ghosts change, copy and withdraw the
// suggestion; a GM's on a ghost do nothing. Each word's undo withdraws the
// tester's own last of its kind, never a GM's edit.
func TestATesterChangesAndWithdrawsItsSuggestions(t *testing.T) {
	w := newReviewWorld(t)
	w.exec(database.GMAuditSchema)
	was := w.state()
	stand(w.chatWorld, w.tp, 25090, 50, 15080, 0)
	w.must(w.ts, "/place wolf roamer 90", "Suggestion 1")
	w.target(w.tp, w.ts, ghost(1))
	w.must(w.ts, "/clone", "Suggestion 2: add wolf (a copy of row")
	if n := count(t, w.db, `SELECT COUNT(*) FROM testersuggestions WHERE wander LIKE '%90%'`); n != 2 {
		t.Fatalf("%d suggestions wander 90: a ghost's clone lost its own", n)
	}
	w.target(w.tp, w.ts, ghost(1))
	w.must(w.ts, "/t roamer stay", "/place undo withdraws your last like it")
	w.must(w.ts, "/t delete", "Suggestion 1 withdrawn")
	w.must(w.ts, "/delete", "target") // its target is gone: nothing
	w.must(w.ts, "/t clone undo", "Suggestion 2 withdrawn")
	w.must(w.ts, "/place undo", "no such suggestion")

	w.target(w.tp, w.ts, campWolfNear)
	w.must(w.ts, "/move", "Suggestion 3: move wolf")
	w.target(w.tp, w.ts, campWolfNear)
	w.must(w.ts, "/delete", "Suggestion 3 changed: take out wolf")
	w.target(w.tp, w.ts, ghost(3))
	w.must(w.ts, "/move", "/delete on it withdraws that")
	w.must(w.gs, "/review 3", "1. take out wolf")
	if w.sees(w.gs) != 1 {
		t.Fatal("the GM does not see the mark")
	}
	w.target(w.gp, w.gs, ghost(3))
	for _, word := range []string{"/delete", "/move", "/clone"} {
		w.must(w.gs, word, "that is a ghost")
	}
	w.must(w.gs, "#tdelete", "not yours")
	w.must(w.ts, "/move undo", "no such suggestion")
	w.must(w.ts, "/delete undo", "Suggestion 3 withdrawn")
	w.must(w.gs, "/review approve", "not decided")
	w.must(w.gs, "/review list", "withdrawn or decided since")
	if now := w.state(); now != was {
		t.Fatalf("withdrawn suggestions changed something:\n%s\nwas\n%s", now, was)
	}
}

// A ghost's target box says whose it is, and a talk with it, through the
// client's own messages, does nothing.
func TestAGhostsTargetBox(t *testing.T) {
	w := newReviewWorld(t)
	stand(w.chatWorld, w.tp, 25090, 50, 15080, 0)
	w.must(w.ts, "/place wolf", "Suggestion 1")
	if w.sees(w.ts) != 1 {
		t.Fatal("no ghost")
	}
	vs := entity.GetOrCreateVisibility(w.ts)
	object := vs.ChannelObjectID[slices.Index(vs.ChannelEntity, entity.EntityID(ghost(1)))]
	w.ts.Queue().GetPending()
	th := NewTargetHandler(w.sm)
	th.SetGameWorld(w.gw)
	data := binary.LittleEndian.AppendUint32(binary.LittleEndian.AppendUint32(nil, 7), object)
	if err := th.HandleTarget(w.ts, incoming(protocol.OpcodeClassicTargetInfo, data)); err != nil {
		t.Fatal(err)
	}
	want := buildClassicTargetInfo(7, entity.FaceNeutral, calcConColor(w.tp.Level, 12), 1, "Suggested by "+w.tp.Name, "")
	var lines []string
	for _, l := range heard(t, w.ts) {
		lines = append(lines, l.text)
	}
	told := hasLine(lines, "[Ghost] Suggested by "+w.tp.Name+" (suggestion 1)")
	found := false
	for _, m := range w.ts.Queue().GetPending() {
		found = found || reflect.DeepEqual(m.Data(), want) || strings.Contains(string(m.Span()), string(want[2:]))
	}
	if !found {
		t.Fatal("no target box for the ghost")
	}
	if !told {
		t.Fatal("no chat line saying whose the ghost is")
	}
	ih := NewInteractHandler(w.sm)
	ih.SetGameWorld(w.gw)
	if err := ih.HandleInteract(w.ts, incoming(protocol.OpcodeInteract, binary.LittleEndian.AppendUint32(nil, object))); err != nil {
		t.Fatal(err)
	}
	if n := len(w.ts.Queue().GetPending()); n != 0 {
		t.Fatalf("a talk with a ghost sent %d messages", n)
	}
}

// The testers' words are their own commands, never a GM's; a player has none of
// them and a tester no #review; an instance is refused; far suggestions are
// another camp. A GM's own commands are real at once, as before.
func TestOnlyTestersSuggestAndOnlyGMsReview(t *testing.T) {
	w := newReviewWorld(t)
	ps, pp := w.join(4, "Player", 25080, 15080, 0)
	ps.SetAccountID(4)
	for _, s := range []string{"/place wolf", "/tplace wolf", "#clone", "#tdelete", "/review", "/reviewport"} {
		w.target(pp, ps, campWolfNear)
		w.must(ps, s, "Unrecognized command")
	}
	for _, s := range []string{"/reviewport", "#camp wolf", "/size 2"} {
		w.must(w.ts, s, "Unrecognized command")
	}
	for _, s := range []string{"#review approve", "/review list", "/t review 1"} {
		w.must(w.ts, s, "a GM approves or denies them")
	}
	for word, own := range testerAliases {
		if !gmCommands[word] || !gmCommands[own] || !subGMCommands[own] || subGMCommands[word] ||
			!w.h.granted(w.ts, word) || w.h.granted(ps, word) || testerKinds[testerUndo[testerKinds[own[2:]]][1:]] != testerKinds[own[2:]] {
			t.Errorf("%s, %s: not the tester's own alone", word, own)
		}
	}
	w.tp.Instance = 7
	w.must(w.ts, "/place wolf", "not in an instance")
	w.tp.Instance = 0
	if w.status("waiting") != 0 {
		t.Fatal("something was suggested")
	}
	stand(w.chatWorld, w.tp, 25080, 50, 15080, 0)
	w.must(w.ts, "/place wolf", "Suggestion 1")
	stand(w.chatWorld, w.tp, 30000, 50, 20000, 0)
	w.must(w.ts, "/place wolf", "Suggestion 2")
	w.must(w.gs, "/review list", "waiting in 2 camp(s)")
	w.must(w.gs, "/review approve", "no review open")
	id := w.next()
	w.must(w.gs, "/place wolf", "Placed wolf")
	if _, ok := w.gw.NPCStateOf(entity.EntityID(id)); !ok || w.status("waiting") != 2 {
		t.Fatal("a GM's /place is not real at once")
	}
}

// A ghost's name is its creature's and " Ghost", within the 24 bytes a name
// has: a long one cut to make room, a trailing '$' off.
func TestAGhostsName(t *testing.T) {
	for name, want := range map[string]string{
		"wolf":                         "wolf Ghost",
		"beetle$":                      "beetle Ghost",
		"Coachman Ronks":               "Coachman Ronks Ghost",
		"a very long creature name ab": "a very long creatu Ghost",
		"exactly eighteen c":           "exactly eighteen c Ghost",
	} {
		if got := ghostName(name); got != want || len(got) > ghostNameMost {
			t.Errorf("ghostName(%q) = %q, want %q", name, got, want)
		}
	}
}

// /reviewport takes a GM to each camp in turn, oldest first, round again past
// the last, its review opened and its switch on; a camp another GM reviews is
// skipped; with none left it says so.
func TestReviewportGoesToEachCampInTurn(t *testing.T) {
	w := newReviewWorld(t)
	w.exec(database.GMAuditSchema)
	for _, at := range [][2]float32{{25080, 15080}, {30000, 20000}, {25090, 15090}} {
		stand(w.chatWorld, w.tp, at[0], 50, at[1], 0)
		w.must(w.ts, "/place wolf", "Suggestion")
	}
	stand(w.chatWorld, w.gp, 1000, 50, 1000, 0)
	w.must(w.gs, "/reviewport", "1. add wolf")
	if w.gp.X < 25000 || w.gp.X > 25200 || !w.gw.GhostView(1) || w.sees(w.gs) != 2 {
		t.Fatalf("the first: the GM is at %v, switch %v", w.gp.X, w.gw.GhostView(1))
	}
	w.must(w.gs, "/t reviewport", "1. add wolf")
	if w.gp.X < 29900 {
		t.Fatalf("the second: the GM is at %v", w.gp.X)
	}
	w.must(w.gs, "/reviewport", "2. add wolf") // round again: the first camp, its two
	if w.gp.X > 25200 {
		t.Fatalf("round again: the GM is at %v", w.gp.X)
	}
	w.must(w.gs, "/review approve", "Approved 2")
	g2s, g2p := w.join(3, "Othergm", 1000, 1000, 0)
	g2s.SetAccountID(3)
	g2p.AccountID = 3
	w.h.SendGMChannel(g2s)
	w.must(g2s, "/reviewport", "1. add wolf") // the far camp, the one left
	w.must(w.gs, "/reviewport", "in another GM's review")
	w.must(g2s, "/review deny", "Denied 1")
	w.must(w.gs, "/reviewport", "No tester suggestions are waiting")
}
