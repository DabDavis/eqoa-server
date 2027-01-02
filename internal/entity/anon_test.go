package entity

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/eqoa/server/internal/database"
)

// buddyPlaceIn is the last column of the one 0x03D5 among msgs: a u32 count of
// UTF-16 units, then them.
func buddyPlaceIn(t *testing.T, msgs [][]byte, name string) string {
	t.Helper()
	var rows [][]byte
	for _, m := range msgs {
		if bytes.HasPrefix(m, []byte{0xD5, 0x03}) {
			rows = append(rows, m)
		}
	}
	if len(rows) != 1 {
		t.Fatalf("%d buddy rows in %x, want one", len(rows), msgs)
	}
	_, rest, ok := bytes.Cut(rows[0], []byte(name))
	if !ok || len(rest) < 8 {
		t.Fatalf("no %s in %x", name, rows[0])
	}
	rest = rest[8:] // class, race, level, online, the count
	var out []byte
	for i := 0; i < len(rest); i += 2 {
		out = append(out, rest[i])
	}
	return string(out)
}

// /anon: a buddy's row says ANONYMOUS at once, at a world entry, and when the
// two become buddies; off, it is blank again.
func TestAnonShowsOnBuddyLists(t *testing.T) {
	w, a, b := socialPair(t)
	if err := w.SetAnon(b, true); err != nil {
		t.Fatal(err)
	}
	if n := len(sent(a)) + len(sent(b)); n != 0 {
		t.Fatalf("no buddies yet, %d messages", n)
	}
	w.BuddyAdd(a, "Friend")
	sent(b)
	w.BuddyAnswer(b, 7, true, 0)
	if got := buddyPlaceIn(t, sent(a), "Friend"); got != AnonPlace {
		t.Errorf("new buddies: %q", got)
	}
	if got := buddyPlaceIn(t, sent(b), "Asker"); got != "" {
		t.Errorf("the asker is not anonymous, yet: %q", got)
	}
	w.SendBuddyList(a)
	if got := buddyPlaceIn(t, sent(a), "Friend"); got != AnonPlace {
		t.Errorf("at the world entry: %q", got)
	}
	for _, on := range []bool{false, true} {
		want := map[bool]string{true: AnonPlace}[on]
		if err := w.SetAnon(b, on); err != nil {
			t.Fatal(err)
		}
		if got := buddyPlaceIn(t, sent(a), "Friend"); got != want {
			t.Errorf("anonymous %v: %q, want %q", on, got, want)
		}
	}
	if got := w.buddyPlaceLocked(database.BuddyRecord{ID: 40}, false); got != "" {
		t.Errorf("offline: %q", got)
	}
}

// It is kept by character over a restart.
func TestAnonIsKept(t *testing.T) {
	db, err := database.NewSQLite(filepath.Join(t.TempDir(), "anon.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	w, _, b := socialPair(t)
	w.SetSocialStore(db)
	if err := w.SetAnon(b, true); err != nil {
		t.Fatal(err)
	}
	again, a2, b2 := socialPair(t)
	again.SetSocialStore(db)
	if !again.Anon(again.SessionPlayer(b2)) || again.Anon(again.SessionPlayer(a2)) {
		t.Error("after a restart: not Friend alone anonymous")
	}
	if err := again.SetAnon(b2, false); err != nil {
		t.Fatal(err)
	}
	if ids, err := db.Anons(); err != nil || len(ids) != 0 {
		t.Errorf("turned off, kept: %v %v", ids, err)
	}
}
