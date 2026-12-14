package polls

import (
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func fixture(t *testing.T) (*Store, string, string) {
	t.Helper()
	dir := t.TempDir()
	path, world := filepath.Join(dir, "private polls.db"), filepath.Join(dir, "world.db")
	if err := Init(path); err != nil {
		t.Fatal(err)
	}
	if Init(path) == nil {
		t.Fatal("overwrote existing file")
	}
	s, err := Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	tickets(t, world, "(1,'open'),(1,'deleted'),(1,'closed'),(0,'open')")
	return s, path, world
}

func tickets(t *testing.T, path, values string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE IF NOT EXISTS petitions (accountid INTEGER, status TEXT); INSERT INTO petitions VALUES " + values); err != nil {
		t.Fatal(err)
	}
}

func definition(id string) Definition {
	return Definition{ID: id, Title: "Test", Questions: []Question{
		{"First?", []string{"A", "B"}}, {"Second?", []string{"A", "B", "C"}},
	}}
}

func offer(t *testing.T, s *Store, id int) *Ballot {
	t.Helper()
	b, err := s.Offer(id)
	if err != nil || b == nil {
		t.Fatalf("account %d: %v, %v", id, b, err)
	}
	return b
}

func save(t *testing.T, s *Store, b *Ballot, choices ...int) {
	t.Helper()
	for _, c := range choices {
		if err := s.Save(b, c); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSharedBallotAndReport(t *testing.T) {
	s, path, world := fixture(t)
	other := filepath.Join(t.TempDir(), "second.db")
	tickets(t, other, "(1,'open')"+strings.Repeat(",(3,'closed')", 12))
	if err := s.Publish(definition("one"), []string{world, other}); err != nil {
		t.Fatal(err)
	}
	// No change in influence after opening.
	tickets(t, world, "(1,'closed'),(2,'open')")
	peer, err := Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	b, stale := offer(t, s, 1), offer(t, peer, 1)
	if s.Save(b, 2) == nil {
		t.Fatal("out-of-range choice accepted")
	}
	save(t, s, b, 0, Later)
	if err := peer.Save(stale, Never); !errors.Is(err, ErrStale) {
		t.Fatalf("stale skip: %v", err)
	}
	resumed := offer(t, peer, 1)
	if resumed.Next() != 1 {
		t.Fatal("lost progress")
	}
	save(t, peer, resumed, 2)
	if err := s.Save(b, 0); !errors.Is(err, ErrStale) {
		t.Fatalf("stale vote: %v", err)
	}
	save(t, s, offer(t, s, 2), 0, 1)
	save(t, s, offer(t, s, 3), 1, 0)
	save(t, s, offer(t, s, 4), 0, Never)
	save(t, s, offer(t, s, 5), Later)
	save(t, s, offer(t, s, 6), 1)
	offer(t, s, 7)
	for _, id := range []int{1, 2, 3, 4} {
		if got, err := peer.Offer(id); err != nil || got != nil {
			t.Fatalf("offered again to %d: %v %v", id, got, err)
		}
	}
	ro, err := Open(path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if ro.End("one") == nil {
		t.Fatal("report connection can write")
	}
	report, err := ro.Report("one", 10, 100)
	if err != nil {
		t.Fatal(err)
	}
	if report.Offered != 7 || report.Completed != 3 || report.Later != 1 || report.Partial != 1 || report.Unanswered != 1 ||
		report.Skipped != 1 || report.Tickets != 16 || report.Score != 440 {
		t.Fatalf("totals %+v", report)
	}
	if c := report.Questions[0].Choices; c[0].Votes != 2 || c[0].Score != 240 || c[1].Votes != 1 || c[1].Score != 200 || c[0].Tickets != 4 || c[1].Tickets != 12 {
		t.Fatal(c)
	}
	if c := report.Questions[1].Choices; c[0].Score != 200 || c[1].Score != 100 || c[2].Score != 140 {
		t.Fatal(c)
	}
	plain, err := ro.Report("one", 0, 100)
	if err != nil || plain.Score != 300 || plain.Tickets != 16 {
		t.Fatalf("reweight: %+v %v", plain, err)
	}
}

func TestFollowUpAcrossShards(t *testing.T) {
	s, path, world := fixture(t)
	peer, err := Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	if err := s.Publish(definition("first"), []string{world}); err != nil {
		t.Fatal(err)
	}
	save(t, s, offer(t, s, 1), 1, 2)
	save(t, s, offer(t, s, 2), Never)
	save(t, s, offer(t, s, 3), 1, Later)
	inFlight := offer(t, peer, 4)
	save(t, peer, inFlight, 0)
	before, err := s.Report("first", 10, 100)
	if err != nil {
		t.Fatal(err)
	}
	tickets(t, world, "(1,'open'),(3,'open')")
	if err := s.FollowUp("first", definition("extra")); err != nil {
		t.Fatal(err)
	}
	noOffer := func(account int) {
		t.Helper()
		if got, err := peer.Offer(account); err != nil || got != nil {
			t.Fatalf("unexpected offer for %d: %v, %v", account, got, err)
		}
	}
	noOffer(2)
	b := offer(t, peer, 1)
	if b.ID != "extra" || b.Next() != 0 {
		t.Fatal("repeated original ballot")
	}
	old := offer(t, s, 1)
	save(t, peer, b, 0, Later)
	if !errors.Is(s.Save(old, Never), ErrStale) {
		t.Fatal("stale account overwrote progress")
	}
	resumed := offer(t, s, 1)
	if resumed.ID != "extra" || resumed.Next() != 1 {
		t.Fatal("lost follow-up progress")
	}
	save(t, s, resumed, 2)
	noOffer(1)
	after, err := s.Report("first", 10, 100)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("original report changed", after, err)
	}
	pending := offer(t, peer, 3)
	if pending.ID != "first" || pending.Next() != 1 || offer(t, s, 5).ID != "first" {
		t.Fatal("bypassed original questions")
	}
	save(t, peer, pending, 2)
	save(t, peer, inFlight, 1)
	save(t, s, offer(t, s, 3), Never)
	noOffer(3)
	save(t, peer, offer(t, peer, 4), 1, 0)
	r, err := s.Report("extra", 10, 100)
	if err != nil || r.Offered != 3 || r.Skipped != 1 || r.Completed != 2 || r.Tickets != 3 ||
		r.Score != 230 || r.Questions[0].Choices[0].Score != 130 {
		t.Fatal(r, err)
	}
	if r, err = s.Report("first", 10, 100); err != nil || r.Completed != 3 || r.Skipped != 1 {
		t.Fatal(r, err)
	}

	save(t, peer, offer(t, peer, 5), 0, 0)
	save(t, peer, offer(t, peer, 5), 1, Later)
	before, err = s.Report("extra", 10, 100)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.FollowUp("extra", definition("third")); err != nil {
		t.Fatal(err)
	}
	noOffer(2) // skipped the original
	noOffer(3) // skipped the second ballot
	if b := offer(t, peer, 5); b.ID != "extra" || b.Next() != 1 {
		t.Fatal("lost partial second ballot")
	}
	third := offer(t, peer, 1)
	if third.ID != "third" || third.Next() != 0 {
		t.Fatal("wrong invitation after two submissions")
	}
	save(t, peer, third, 0, Later)
	save(t, s, offer(t, s, 1), 2)
	noOffer(1)
	if r, err := s.Report("third", 10, 100); err != nil || r.Completed != 1 || r.Tickets != 3 || r.Score != 130 {
		t.Fatal("lost ticket snapshot", r, err)
	}
	if after, err := s.Report("extra", 10, 100); err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("second report changed", after, err)
	}
}

func TestFollowUpLifecycle(t *testing.T) {
	s, _, world := fixture(t)
	if err := s.Publish(definition("first"), []string{world}); err != nil {
		t.Fatal(err)
	}
	var version int
	if s.FollowUp("wrong", definition("extra")) == nil || s.FollowUp("first", definition("first")) == nil ||
		s.FollowUp("first", Definition{}) == nil {
		t.Fatal("accepted invalid activation")
	}
	if err := s.db.QueryRow("SELECT version FROM poll_schema").Scan(&version); err != nil || version != 1 {
		t.Fatal("failed activation upgraded schema", version, err)
	}
	save(t, s, offer(t, s, 1), 1, 1)
	if err := s.FollowUp("first", definition("extra")); err != nil {
		t.Fatal(err)
	}
	if s.FollowUp("first", definition("again")) == nil || s.FollowUp("extra", definition("first")) == nil ||
		s.Publish(definition("another"), []string{world}) == nil {
		t.Fatal("overlapping activation")
	}
	old := offer(t, s, 1)
	if err := s.End("extra"); err != nil || !errors.Is(s.Save(old, 0), ErrStale) || offer(t, s, 2).ID != "first" {
		t.Fatal("closing the follow-up", err)
	}
	if err := s.FollowUp("first", definition("next")); err != nil {
		t.Fatal(err)
	}
	b := offer(t, s, 1)
	if err := s.End("first"); err != nil || !errors.Is(s.Save(b, 0), ErrStale) {
		t.Fatal("closing the original", err)
	}
	if r, err := s.Report("next", 10, 100); err != nil || r.Closed == "" {
		t.Fatal(r, err)
	}
	if s.FollowUp("first", definition("late")) == nil {
		t.Fatal("accepted closed original")
	}
	if err := s.Publish(definition("fresh"), []string{world}); err != nil {
		t.Fatal(err)
	}
}

func TestAppendToExistingPair(t *testing.T) {
	s, _, world := fixture(t)
	if err := s.Publish(definition("first"), []string{world}); err != nil {
		t.Fatal(err)
	}
	// Reproduce an open pair made by the previous schema 2 tool.
	if _, err := s.db.Exec(`
        UPDATE poll_schema SET version=2;
        DROP INDEX one_active;
        CREATE UNIQUE INDEX one_active ON polls((json_extract(definition,'$.follows') IS NULL))
            WHERE closed IS NULL;
        INSERT INTO polls(id,definition)
            SELECT 'second',json_set(definition,'$.id','second','$.follows','first')
            FROM polls WHERE id='first';`); err != nil {
		t.Fatal(err)
	}
	if s.FollowUp("first", definition("wrong")) == nil {
		t.Fatal("accepted a branch")
	}
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name='one_active'").Scan(&n); err != nil || n != 1 {
		t.Fatal("failed append changed the index", n, err)
	}
	appendPoll := func(previous, next string) {
		t.Helper()
		if err := s.FollowUp(previous, definition(next)); err != nil {
			t.Fatal(err)
		}
	}
	checkOpen := func(open string) {
		t.Helper()
		var got string
		if err := s.db.QueryRow("SELECT group_concat(id,',' ORDER BY rowid) FROM polls WHERE closed IS NULL").Scan(&got); err != nil || got != open {
			t.Fatal("open polls", got, err)
		}
	}
	appendPoll("second", "third")
	checkOpen("first,second,third")
	if s.FollowUp("second", definition("other")) == nil || s.FollowUp("third", definition("third")) == nil {
		t.Fatal("accepted a branch or duplicate")
	}
	if err := s.End("third"); err != nil {
		t.Fatal(err)
	}
	checkOpen("first,second")
	appendPoll("second", "replacement")
	appendPoll("replacement", "fourth")
	if err := s.End("second"); err != nil {
		t.Fatal(err)
	}
	checkOpen("first")
	if s.FollowUp("fourth", definition("late")) == nil {
		t.Fatal("accepted a closed predecessor")
	}
	appendPoll("first", "next")
	appendPoll("next", "last")
	if err := s.End("first"); err != nil {
		t.Fatal(err)
	}
	if err := s.Publish(definition("fresh"), []string{world}); err != nil {
		t.Fatal(err)
	}
	checkOpen("fresh")
}

func TestLifecycle(t *testing.T) {
	s, _, world := fixture(t)
	for _, sources := range [][]string{nil, {world, world}, {world, world + ".missing"}} {
		if s.Publish(definition("one"), sources) == nil {
			t.Fatal("published with invalid sources")
		}
	}
	if b, err := s.Offer(3); err != nil || b != nil {
		t.Fatal("poll opened on failure")
	}
	if _, err := s.Offer(0); err == nil {
		t.Fatal("anonymous offer")
	}
	publish := func(id string) error { return s.Publish(definition(id), []string{world}) }
	if err := publish("one"); err != nil {
		t.Fatal(err)
	}
	if publish("two") == nil {
		t.Fatal("two active polls")
	}
	old := offer(t, s, 1)
	save(t, s, offer(t, s, 2), Never)
	if err := s.End("one"); err != nil {
		t.Fatal(err)
	}
	if publish("one") == nil {
		t.Fatal("reused an id")
	}
	if err := publish("two"); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(old, 1); !errors.Is(err, ErrStale) {
		t.Fatal(err)
	}
	if got := offer(t, s, 2); got.ID != "two" || got.Next() != 0 {
		t.Fatal("opt-out followed account to future poll")
	}
	if r, err := s.Report("one", 10, 100); err != nil || r.Closed == "" || r.Completed != 0 || r.Skipped != 1 {
		t.Fatal(r, err)
	}
}

func TestDefinitionLimits(t *testing.T) {
	for i, breakIt := range []func(*Definition){
		func(d *Definition) { d.ID = "bad id" },
		func(d *Definition) { d.Questions = nil },
		func(d *Definition) { d.Title = "Oops|" },
		func(d *Definition) { d.Questions[0].Text = strings.Repeat("a", 119) },
		func(d *Definition) { d.Questions[0].Choices[0] = strings.Repeat("😀", 32) },
		func(d *Definition) { d.Questions[0].Choices[0] = "b" },
		func(d *Definition) { d.Questions[0].Choices[0] = Pause },
		func(d *Definition) { d.Questions[0].Choices = []string{"A", "B", "C", "D", "E", "F", "G"} },
		func(d *Definition) {
			d.Questions[0] = Question{strings.Repeat("x", 103), []string{"A", "B", "C", "D", "E", "F"}}
		},
	} {
		d := definition("one")
		breakIt(&d)
		if d.Validate() == nil {
			t.Errorf("invalid definition %d accepted", i)
		}
	}
}
