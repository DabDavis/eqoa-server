package polls

import (
	"database/sql"
	"errors"
	"path/filepath"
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
