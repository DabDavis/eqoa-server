package main

import (
	"bytes"
	"database/sql"
	"os"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/polls"
)

func TestPollctl(t *testing.T) {
	dir := t.TempDir()
	path, world, file := dir+"/staff.db", dir+"/world.db", dir+"/q.json"
	db, err := sql.Open("sqlite", world)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE petitions(accountid INTEGER); INSERT INTO petitions VALUES (190438),(190438)"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	call := func(args ...string) string {
		t.Helper()
		out.Reset()
		if err := run(args, &out); err != nil {
			t.Fatal(args, err)
		}
		return out.String()
	}
	const spec = `{"id":"test","title":"Test poll","questions":[{"text":"Choose one","choices":["West","East"]}]}`
	for _, bad := range []string{spec + spec, strings.Replace(spec, "choices", "answers", 1),
		strings.Replace(spec, `"title":`, `"follows":"other","title":`, 1)} {
		if err := os.WriteFile(file, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if run([]string{"check", file}, &out) == nil {
			t.Fatal("accepted malformed poll")
		}
	}
	if err := os.WriteFile(file, []byte(spec), 0600); err != nil {
		t.Fatal(err)
	}
	call("check", file)
	call("init", path)
	call("open", path, file, world)
	if got := call("report", path, "test"); !strings.Contains(got, "Completed 0 (-)") || strings.Contains(got, "NaN") {
		t.Fatal(got)
	}
	store, err := polls.Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for pick, id := range []int{190438, 190439} {
		b, err := store.Offers(id)
		if err != nil || len(b) != 1 {
			t.Fatal(b, err)
		}
		if err := store.Save(b[0], pick); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(file, []byte(strings.Replace(spec, `"test"`, `"extra"`, 1)), 0600); err != nil {
		t.Fatal(err)
	}
	call("followup", path, "test", file)
	if got := call("report", path, "extra"); !strings.Contains(got, "Active") || !strings.Contains(got, "Offered 0") {
		t.Fatal(got)
	}
	call("close", path, "test")
	if got := call("report", path, "extra"); !strings.Contains(got, "Closed") {
		t.Fatal(got)
	}
	got := call("report", path, "test")
	for _, want := range []string{"INTERNAL", "Completed 2 (100.0%)", "West", "50.0%", "54.5%", "45.5%", "Total weight 2.20"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "19043") {
		t.Fatal("account in aggregate report")
	}
	if got := call("report", "-per-ticket", "25", "-cap", "50", path, "test"); !strings.Contains(got, "60.0%") {
		t.Fatal(got)
	}
}
