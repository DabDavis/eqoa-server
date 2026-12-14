package handlers

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/polls"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

func TestAccountPollLoginAndAnswers(t *testing.T) {
	dir := t.TempDir()
	path, world := dir+"/polls.db", dir+"/world.db"
	if err := polls.Init(path); err != nil {
		t.Fatal(err)
	}
	store, err := polls.Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	db, err := sql.Open("sqlite", world)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE petitions(accountid INTEGER); INSERT INTO petitions VALUES (8)"); err != nil {
		t.Fatal(err)
	}
	publish := func(id string) {
		t.Helper()
		if err := store.Publish(polls.Definition{ID: id, Title: "Sample", Questions: []polls.Question{
			{Text: "First?", Choices: []string{"A", "B"}}, {Text: "Next?", Choices: []string{"A", "B", "C", "D", "E"}},
		}}, []string{world}); err != nil {
			t.Fatal(err)
		}
	}
	r := newPortalRig(t)
	s, alt, other := r.anna, r.bert, r.cora
	r.pa.AccountID, r.pb.AccountID, r.pc.AccountID = 8, 8, 9
	s.SetAccountID(8)
	alt.SetAccountID(8)
	other.SetAccountID(9)
	reg := NewRegistry()
	r.ih.RegisterHandlers(reg)
	r.ih.enablePolls(store, nil)
	var timers []func()
	r.ih.polls.later = func(_ time.Duration, f func()) { timers = append(timers, f) }
	tick := func() {
		t.Helper()
		if len(timers) != 1 {
			t.Fatalf("expected one timer, got %d", len(timers))
		}
		f := timers[0]
		timers = nil
		f()
	}
	enter := func(s *session.Session) { t.Helper(); r.gw.PlayerEntered(s); tick() }
	pick := func(s *session.Session, box uint32, option byte) {
		t.Helper()
		if err := reg.Handle(s, incoming(protocol.OpcodeDialogueBoxOption, append(u32b(box), option))); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(s *session.Session, want string) uint32 {
		t.Helper()
		got := questMsgs(s)
		if want == "" {
			if len(got) != 0 {
				t.Fatalf("unexpected messages: %q", got)
			}
			return 0
		}
		if len(got) != 1 || !strings.Contains(got[0], want) {
			t.Fatalf("want %q; got %q", want, got)
		}
		return boxID(got)
	}
	const invite = "|Do it now|Later (next login)|Never show this poll again"
	enter(s)
	expect(s, "")
	publish("one")
	s.HoldStateChannels(time.Minute)
	enter(s)
	expect(s, "")
	s.ReleaseStateChannels()
	r.pa.LastCombatTime = time.Now()
	tick()
	expect(s, "")
	r.pa.LastCombatTime = time.Time{}
	r.pa.DiedAt = time.Now()
	tick()
	expect(s, "")
	r.pa.DiedAt = time.Time{}
	tick()
	box := expect(s, invite)
	pick(alt, box, 2) // another session cannot answer a box even for this account
	expect(alt, "")
	pick(s, box, 255)
	pick(s, box, 1)
	expect(s, "chat:You can continue this poll next login.")
	tick() // the real pick cancelled the client's automatic retry
	expect(s, "")
	enter(alt)
	pick(alt, expect(alt, invite), 0)
	first := expect(alt, "1/2. First?|A|B|Finish later")
	pick(alt, first, 9)
	expect(alt, "")
	pick(alt, first, 1)
	second := expect(alt, "2/2. Next?|A|B|C|D|E|Finish later")
	pick(alt, first, 0)
	expect(alt, "")
	pick(alt, second, 5)
	expect(alt, "continue this poll")
	enter(s)
	pick(s, expect(s, invite), 0)
	pick(s, expect(s, "2/2. Next?"), 4)
	expect(s, "chat:Thank you! Your answers have been recorded.")
	enter(alt)
	expect(alt, "")
	enter(other)
	pick(other, expect(other, invite), 2)
	expect(other, "Future polls will still appear.")
	enter(other)
	expect(other, "")
	rep, err := store.Report("one", 10, 100)
	if err != nil || rep.Skipped != 1 || rep.Completed != 1 || rep.Questions[1].Choices[4].Score != 110 {
		t.Fatalf("report %+v %v", rep, err)
	}
	if err := store.FollowUp("one", polls.Definition{ID: "more", Title: "Follow-up", Questions: []polls.Question{
		{Text: "Another?", Choices: []string{"X", "Y", "Z"}},
	}}); err != nil {
		t.Fatal(err)
	}
	enter(other)
	expect(other, "") // prior opt-out
	enter(alt)
	pick(alt, expect(alt, "Follow-up (1/1)"), 0)
	pick(alt, expect(alt, "1/1. Another?|X|Y|Z|Finish later"), 2)
	expect(alt, "Thank you!")
	enter(s)
	expect(s, "")
	if err := store.End("one"); err != nil {
		t.Fatal(err)
	}
	publish("two")
	enter(other)
	old := expect(other, invite)
	if err := store.End("two"); err != nil {
		t.Fatal(err)
	}
	pick(other, old, 0)
	expect(other, "This poll has closed")
	// A fresh poll is available without restarting. The sixth choice
	// survives the retail client's limit, and Close resumes on another character.
	d := polls.Definition{ID: "three", Title: "Sample", Questions: []polls.Question{
		{Text: "Choose one.", Choices: []string{"A", "B", "C", "D", "E", "F"}},
	}}
	if err := store.Publish(d, []string{world}); err != nil {
		t.Fatal(err)
	}
	const six = "Choose one. Close to pause.|A|B|C|D|E|F"
	enter(s)
	pick(s, expect(s, invite), 0)
	full := expect(s, six)
	pick(s, full, 6) // no seventh answer
	expect(s, "")
	pick(s, full, 255)
	expect(s, "")
	enter(alt)
	pick(alt, expect(alt, invite), 0)
	pick(alt, expect(alt, six), 5)
	expect(alt, "Thank you!")
	rep, err = store.Report("three", 10, 100)
	if err != nil || rep.Completed != 1 || rep.Questions[0].Choices[5].Votes != 1 {
		t.Fatalf("sixth choice %+v %v", rep, err)
	}
	if err := store.End("three"); err != nil {
		t.Fatal(err)
	}
	publish("four")
	r.gw.PlayerEntered(s)
	s.SetCharacterInWorld(false)
	tick()
	expect(s, "")
}
