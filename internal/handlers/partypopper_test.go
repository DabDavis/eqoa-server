package handlers

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// A pair shares one Cheer whoever pops whom and however often; one's own
// account is none; each new popper's account gives a wish not held, to eight,
// and a favor; all of it outlives a restart.
func TestAPairIsOneCheer(t *testing.T) {
	db := newScribeFixture(t).db
	b := newPopBook(db)
	pop := func(from uint32, fa int, to uint32, ta int) popResult {
		t.Helper()
		r, err := b.pop(from, fa, to, ta)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := pop(1, 10, 2, 20); !r.from || !r.to || r.wish == 0 || !r.favor {
		t.Fatalf("the first: %+v", r)
	}
	if r := pop(1, 10, 2, 20); r != (popResult{}) {
		t.Errorf("again: %+v", r)
	}
	if r := pop(2, 20, 1, 10); r.from || r.to || r.wish == 0 || !r.favor {
		t.Errorf("popped back: %+v, want a wish and a favor but no Cheer", r)
	}
	if r := pop(3, 20, 1, 10); r.wish != 0 || r.to || !r.from {
		t.Errorf("another character of an account met: %+v", r)
	}
	if r := pop(1, 10, 4, 10); r != (popResult{}) {
		t.Errorf("one's own account: %+v", r)
	}
	for i := 0; i < 9; i++ {
		pop(uint32(100+i), 100+i, 5, 50)
	}
	b = newPopBook(db)
	if people, wishes := b.counts(5); people != 9 || wishes != 8 {
		t.Errorf("nine poppers: %d people, %d wishes", people, wishes)
	}
	seen := map[int]bool{}
	m, _ := db.NewYearPops(5)
	for _, w := range m {
		seen[w] = true
	}
	if len(seen) != 9 {
		t.Errorf("wishes %v: one given twice", m)
	}
	if people, wishes := b.counts(1); people != 1 || wishes != 1 {
		t.Errorf("the first popper: %d people, %d wishes", people, wishes)
	}
	for n, want := range map[int]string{1: "Cheer 1 of 5!", 5: "Cheer 5 of 5!", 6: "Cheer 6 of 10!", 20: "Cheer 20 of 20!", 21: "Cheer 21!"} {
		if got := cheerLine(n); got != want {
			t.Errorf("%d: %q", n, got)
		}
	}
}

// A popper's Use at another player: one spent, the burst from the one onto the
// other shown to both, both told, the other given a favor; at nobody, oneself or
// with the party over it is kept; Muniel's own is never spent.
func TestAPopperIsUsed(t *testing.T) {
	f := newScribeFixture(t)
	w := f.potionWorld()
	inWorld(f, w)
	f.sess.SetPlayerObjectID(0x1424A1D0)
	f.sess.SetAccountID(1)
	party = newPartyState()
	n := NewNewYear(f.db, w, w.SessionManager)
	defer newYear.Store(newYear.Swap(n))
	for _, name := range partyFavors {
		if n, _ := n.record(name); n == nil {
			partyGoods(f, name, 0+1)
		}
	}
	if _, err := f.db.Exec(`DELETE FROM charinventory`); err != nil {
		t.Fatal(err)
	}
	partyGoods(f, PopperName, 5)
	partyGoods(f, MunielPopperName, 1)
	f.loadList()

	rec := &database.CharacterRecord{CharName: "Pal", AccountID: 77}
	if err := database.NewSQLiteCharacterStore(f.db).Create(rec); err != nil {
		t.Fatal(err)
	}
	pal := &entity.Player{ServerID: 7001, CharServerID: rec.ServerID, Name: "Pal", HP: 10, MaxHP: 10, Level: 5, World: f.player.World, X: f.player.X + 5, Y: f.player.Y, Z: f.player.Z}
	w.Players[pal.ServerID] = pal
	ps := w.SessionManager.CreateSession(testAddr(9), 9, 9, 9, 9, true)
	ps.SetECSEntity(pal)
	ps.SetCharacterInWorld(true)
	ps.SetPlayerObjectID(0x14330D1E)
	ps.SetAccountID(77)
	ps.SetInventoryList(newInvList(nil))
	vs := entity.GetOrCreateVisibility(f.sess)
	vs.ChannelEntity[0], vs.ChannelObjectID[0] = pal.ServerID, 100001
	pv := entity.GetOrCreateVisibility(ps)
	pv.ChannelEntity[0], pv.ChannelObjectID[0] = f.player.ServerID, 100002

	bursts := func(ms [][]byte) (c int) {
		for _, m := range ms {
			if binary.LittleEndian.Uint16(m) == uint16(protocol.OpcodeCastingCombat) && bytes.Contains(m, binary.LittleEndian.AppendUint32(nil, popperFX)) {
				c++
			}
		}
		return c
	}
	told := func(ms [][]byte, words string) bool {
		for _, m := range ms {
			if bytes.Contains(m, wideBytes(words)) {
				return true
			}
		}
		return false
	}
	if ms := f.useAs(0, 100001, 0); !told(ms, popperOverLine) || f.stackOf(PopperName) != 5 {
		t.Error("the party over: a popper went off")
	}
	n.show, n.open = &database.NewYearShow{Radius: 150}, true
	for _, target := range []uint32{0xFFFFFFFF, 0x1424A1D0, 555} {
		if ms := f.useAs(0, target, 0); !told(ms, popperTargetLine) || f.stackOf(PopperName) != 5 {
			t.Errorf("at %#x: a popper went off", target)
		}
	}
	orc := &entity.NPC{ServerID: 9100, Name: "an orc", HP: 9, MaxHP: 9, CurrentEnemy: pal.ServerID}
	w.NPCs[orc.ServerID] = orc
	if ms := f.useAs(0, 100001, 0); !told(ms, popperFightLine) {
		t.Error("popped in a fight")
	}
	delete(w.NPCs, orc.ServerID)
	drain(ps)
	ms := f.useAs(0, 100001, 0)
	time.Sleep(300 * time.Millisecond)
	theirs := drain(ps)
	if bursts(ms) != 1 || bursts(theirs) != 1 || f.stackOf(PopperName) != 4 {
		t.Errorf("bursts %d and %d, %d left", bursts(ms), bursts(theirs), f.stackOf(PopperName))
	}
	if !told(ms, "You pop a Party Popper over Pal!") || !told(ms, "Cheer 1 of 5!") || !told(theirs, "New Year's Wish 1 of 8: ") || !told(theirs, "Cheer 1 of 5!") || !told(theirs, "You have received ") {
		t.Errorf("not all told")
	}
	if rows, _ := f.inv.GetCharacterItems(rec.ServerID); len(rows) != 1 || !isPartyGood(&rows[0].Pattern) {
		t.Errorf("the favor: %v", rows)
	}
	if ms := f.useAs(0, 100001, 0); bursts(ms) != 0 || f.stackOf(PopperName) != 4 {
		t.Error("no rest between two")
	}
	// the same two again: both told why it counts for nothing
	party = newPartyState()
	drain(ps)
	ms = f.useAs(0, 100001, 0)
	theirs = drain(ps)
	if bursts(ms) != 1 || !told(ms, popAgainLine) || told(ms, "Cheer ") || !told(theirs, "You already have this player's New Year's Wish, so this doesn't count again. You hold 1 of 8") {
		t.Error("popped again: not told why it doesn't count")
	}
	party = newPartyState()
	n.show, n.open = nil, false
	if ms := f.useAs(1, 100001, 0); bursts(ms) != 1 || f.stackOf(MunielPopperName) != 1 || told(ms, "Cheer") {
		t.Error("Muniel's own, after the party")
	}
	var _ *session.Session = ps
}

// Ten seconds after a popper and thirty after Muniel's own, whichever is used
// next, and a rest for the one popped; none in a fight, none over one who
// ignores the popper.
func TestAPopperCannotBeSpammed(t *testing.T) {
	s, now := newPartyState(), time.Unix(1_800_000_000, 0)
	at := func(to uint32, kept bool, after time.Duration) bool { return s.popReady(1, to, "Pal", kept, now.Add(after)) == "" }
	for _, c := range []struct {
		to    uint32
		kept  bool
		after time.Duration
		want  bool
	}{{2, false, 0, true}, {3, false, 9900 * time.Millisecond, false}, {3, true, 9900 * time.Millisecond, false}, {3, true, 10 * time.Second, true},
		{4, false, 39 * time.Second, false}, {4, true, 39 * time.Second, false}, {4, false, 40 * time.Second, true}} {
		if got := at(c.to, c.kept, c.after); got != c.want {
			t.Errorf("kept %v at %s: %v", c.kept, c.after, got)
		}
	}
	if s.popReady(9, 4, "Pal", false, now.Add(41*time.Second)) == "" {
		t.Error("popped twice in a second")
	}
	if merchantWouldPay(&database.CharInventoryEntry{Pattern: database.ItemPatternRecord{ItemName: "Dragonfire Rocket", EquipSlot: -1, ItemCost: 100}}) != 0 ||
		!isPartyGood(&database.ItemPatternRecord{ItemName: "Costume Draught: Owl", EquipSlot: -1}) || isPartyGood(&database.ItemPatternRecord{ItemName: "Rocket", EquipSlot: -1}) {
		t.Error("party goods are worth something")
	}
}

// The quest: offered only while the party is on; those met before it was taken
// count, by whoever popped; the step is done at its count.
func TestTheCheerStep(t *testing.T) {
	f := newQuestFixture(t)
	n := NewNewYear(f.db, f.tw.w, f.tw.mgr)
	defer newYear.Store(newYear.Swap(n))
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, minlevel, maxlevel, offer, accept, source) VALUES (110290, 'Last Call', 1, 'Muniel', 1, 60, 'Help?', 'Yes.', ?)`, newYearQuestSource)
	f.exec(`INSERT INTO queststeps (questid, step, kind, count, journal) VALUES (110290, 1, 'cheer', 5, 'Five people.'), (110290, 2, 'wish', 1, 'A wish.')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (110290, 3, 'talk', 'Muniel', 'Tell Muniel.')`)
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	may := func() string {
		f.qe.mu.Lock()
		defer f.qe.mu.Unlock()
		return f.qe.mayTakeLocked(nil, f.tw.p, f.qe.charLocked(f.sid), f.qe.cat.byID[110290])
	}
	if may() == "" {
		t.Error("offered with the party off")
	}
	n.show, n.open = &database.NewYearShow{Radius: 150}, true
	if why := may(); why != "" {
		t.Fatalf("not offered: %s", why)
	}
	for i := 0; i < 4; i++ {
		if i%2 == 0 {
			n.pops.pop(f.sid, 1, uint32(900+i), 900+i)
		} else {
			n.pops.pop(uint32(900+i), 900+i, f.sid, 1)
		}
	}
	f.qe.mu.Lock()
	f.qe.startLocked(f.tw.s, f.tw.p, f.qe.charLocked(f.sid), f.qe.cat.byID[110290], 1, true)
	f.qe.mu.Unlock()
	at := func() (int, int) {
		f.qe.checkParty()
		f.qe.mu.Lock()
		defer f.qe.mu.Unlock()
		cq := f.qe.charLocked(f.sid).quests[110290]
		return cq.Step, cq.Count
	}
	if step, count := at(); step != 1 || count != 4 {
		t.Fatalf("four met: step %d, count %d", step, count)
	}
	if !f.qe.pops(f.sid) {
		t.Error("no more poppers for one on the step")
	}
	n.pops.pop(950, 950, f.sid, 1)
	at()
	if step, _ := at(); step != 3 {
		t.Errorf("five met and a wish held: step %d", step)
	}
	// the season off: kept a while, then off the journal
	n.open, n.shut = false, time.Now().Add(-time.Minute)
	if step, _ := at(); step != 3 {
		t.Error("taken away at a slip of the switch")
	}
	n.shut = time.Now().Add(-partyOverAfter)
	f.qe.checkParty()
	if _, lines := f.journal(); len(lines) != 0 {
		t.Errorf("the party over: %q", lines)
	}
}

// Every pop tells both what it was worth, and one worth nothing says why.
func TestAPopSaysWhatItWasWorth(t *testing.T) {
	db := newScribeFixture(t).db
	b := newPopBook(db)
	pop := func(from uint32, fa int, to uint32, ta int) (string, string) {
		t.Helper()
		r, err := b.pop(from, fa, to, ta)
		if err != nil {
			t.Fatal(err)
		}
		fp, _ := b.counts(from)
		tp, tw := b.counts(to)
		x, y := popLines(r, fa == ta, fp, tp, tw)
		return strings.Join(x, "|"), strings.Join(y, "|")
	}
	check := func(what, got, want string) {
		t.Helper()
		if !strings.HasPrefix(got, want) || want == "" && got != "" {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	x, y := pop(1, 10, 2, 20)
	check("first, popper", x, "Cheer 1 of 5!")
	check("first, popped", y, "New Year's Wish 1 of 8: ")
	if !strings.HasSuffix(y, "|Cheer 1 of 5!") {
		t.Errorf("first, popped: %q has no Cheer", y)
	}
	x, y = pop(1, 10, 2, 20)
	check("again, popper", x, popAgainLine)
	check("again, popped", y, "You already have this player's New Year's Wish, so this doesn't count again. You hold 1 of 8")
	x, y = pop(9, 10, 2, 20)
	check("the popper's alt, popper", x, "Cheer 1 of 5!")
	check("the popper's alt, popped", y, "You already have this player's New Year's Wish")
	x, y = pop(2, 20, 1, 10)
	check("popped back, popper", x, "You already share a Cheer with this player, so your count stays at 1.")
	check("popped back, popped", y, "New Year's Wish 1 of 8: ")
	if !strings.HasSuffix(y, "|You already share a Cheer with this player, so your count stays at 1.") {
		t.Errorf("popped back, popped: %q", y)
	}
	x, y = pop(1, 10, 4, 10)
	check("own account, popper", x, popOwnLine)
	check("own account, popped", y, popOwnLine)
	for i := 0; i < 8; i++ {
		pop(uint32(100+i), 100+i, 5, 50)
	}
	_, y = pop(200, 200, 5, 50)
	check("a ninth popper", y, "You already hold all 8 New Year's Wishes.|Cheer 9 of 10!")
	_, y = pop(200, 200, 5, 50)
	check("the ninth again", y, "You already hold all 8 New Year's Wishes.")
}
