package handlers

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

type wikiPut struct {
	acct          int
	hash          []byte
	made, expires time.Time
}

type wikiStoreStub struct {
	puts []wikiPut
	err  error
}

func (s *wikiStoreStub) PutWikiCode(acct int, hash []byte, made, expires time.Time) error {
	if s.err != nil {
		return s.err
	}
	s.puts = append(s.puts, wikiPut{acct, append([]byte(nil), hash...), made, expires})
	return nil
}

// wikiSaid is the chat lines a session was sent.
func wikiSaid(t *testing.T, s *session.Session) []string {
	var out []string
	for _, l := range heard(t, s) {
		if l.op == protocol.OpcodeClientMessage {
			out = append(out, l.text)
		}
	}
	return out
}

// the code in a told line, its spaces taken out
func toldCode(t *testing.T, lines []string) string {
	t.Helper()
	for _, l := range lines {
		if rest, ok := strings.CutPrefix(l, "Wiki sign-in code: "); ok {
			return strings.ReplaceAll(rest, " ", "")
		}
	}
	t.Fatalf("no code told: %q", lines)
	return ""
}

// Every spelling a client sends is /wiki; a tell with words to someone named
// wiki is a tell. Control: a different word is not.
func TestWikiLineSpellings(t *testing.T) {
	for _, l := range []string{"/wiki", "#wiki", "/WIKI", "/t wiki", "/tell wiki", "/t Wiki  ", "/wiki please"} {
		if !wikiLine(l) {
			t.Errorf("%q is not /wiki", l)
		}
	}
	for _, l := range []string{"/t wiki hello there", "/wikis", "/tutorial", "wiki"} {
		if wikiLine(l) {
			t.Errorf("%q is /wiki", l)
		}
	}
}

// /wiki tells only the asker a 16-character code and keeps its SHA-256 with the
// account and ten minutes; nobody else hears it; a second ask within
// wikiCodeEvery makes none; off, nothing is made.
func TestWikiCommandTellsAndKeepsAHashedCode(t *testing.T) {
	defer SetWikiCodes(WikiCodesOn())
	defer func(p *wikiCodes) { wikiIssuer.Store(p) }(wikiIssuer.Load())
	store := &wikiStoreStub{}
	c := newChatWorld(t)
	alice, _ := c.join(1, "Alice", 25000, 16000, 0)
	bob, _ := c.join(2, "Bob", 25010, 16000, 0)
	alice.SetAccountID(77)
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	issuer := newWikiCodes(store)
	issuer.now = func() time.Time { return now }
	wikiIssuer.Store(issuer)

	// off: a tell to "wiki", no code
	SetWikiCodes(false)
	c.say(alice, "/wiki")
	if len(store.puts) != 0 {
		t.Fatalf("off: %d codes made", len(store.puts))
	}
	flushQueue(alice)
	flushQueue(bob)

	SetWikiCodes(true)
	c.say(alice, "/t wiki")
	if len(store.puts) != 1 {
		t.Fatalf("%d codes kept", len(store.puts))
	}
	code := toldCode(t, wikiSaid(t, alice))
	if len(code) != wikiCodeLen || strings.Trim(code, wikiCodeAlphabet) != "" {
		t.Fatalf("code %q", code)
	}
	put := store.puts[0]
	want := sha256.Sum256([]byte(code))
	if put.acct != 77 || !bytes.Equal(put.hash, want[:]) || !put.made.Equal(now) || put.expires.Sub(put.made) != 10*time.Minute {
		t.Fatalf("kept %+v", put)
	}
	if bytes.Contains(put.hash, []byte(code)) {
		t.Fatal("the code itself was kept")
	}
	if got := wikiSaid(t, bob); len(got) != 0 {
		t.Fatalf("Bob heard %q", got)
	}

	// again at once: no second code
	flushQueue(alice)
	now = now.Add(time.Second)
	c.say(alice, "#wiki")
	if len(store.puts) != 1 {
		t.Fatal("a second code within wikiCodeEvery")
	}
	// later: a new, different code
	now = now.Add(wikiCodeEvery)
	flushQueue(alice)
	c.say(alice, "/wiki")
	if len(store.puts) != 2 || toldCode(t, wikiSaid(t, alice)) == code {
		t.Fatal("no new code, or the same one")
	}

	// the store failing: told so, no code
	store.err = errors.New("disk")
	now = now.Add(wikiCodeEvery)
	flushQueue(alice)
	c.say(alice, "/wiki")
	for _, l := range wikiSaid(t, alice) {
		if strings.HasPrefix(l, "Wiki sign-in code") {
			t.Fatal("a code told that was not kept")
		}
	}
}

// Codes come out of crypto/rand over the whole alphabet: 2,000 of them are all
// different and use every letter.
func TestWikiCodesAreRandom(t *testing.T) {
	seen, letters := map[string]bool{}, map[rune]bool{}
	for i := 0; i < 2000; i++ {
		c, err := newWikiCode()
		if err != nil {
			t.Fatal(err)
		}
		if seen[c] {
			t.Fatalf("%q twice", c)
		}
		seen[c] = true
		for _, r := range c {
			letters[r] = true
		}
	}
	if len(letters) != len(wikiCodeAlphabet) {
		t.Fatalf("%d letters used", len(letters))
	}
}

// The table: a new code takes the account's earlier one and any code past its
// time away; another account's live code stays.
func TestWikiCodesTable(t *testing.T) {
	db, err := database.NewSQLite(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	t0 := time.Unix(1_800_000_000, 0)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.PutWikiCode(1, []byte("a1"), t0, t0.Add(10*time.Minute)))
	must(db.PutWikiCode(2, []byte("b1"), t0, t0.Add(time.Minute)))
	must(db.PutWikiCode(3, []byte("c1"), t0, t0.Add(10*time.Minute)))
	must(db.PutWikiCode(1, []byte("a2"), t0.Add(2*time.Minute), t0.Add(12*time.Minute)))
	rows, err := db.Query(`SELECT codehash FROM wikicodes ORDER BY codehash`)
	must(err)
	var got []string
	for rows.Next() {
		var h []byte
		must(rows.Scan(&h))
		got = append(got, string(h))
	}
	rows.Close()
	if strings.Join(got, ",") != "a2,c1" {
		t.Fatalf("rows %v", got)
	}
}
