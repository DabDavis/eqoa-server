package handlers

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
)

// The list's words are spelled here rot13'd, as in its seed file, so the
// tests do not spell them out (unrot is the word).
func unrot(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z':
			return 'a' + (r-'a'+13)%26
		case r >= 'A' && r <= 'Z':
			return 'A' + (r-'A'+13)%26
		}
		return r
	}, s)
}

// withSeedFilter loads the seed list from a fresh database and keeps hits
// in it; the list is put back as it was after the test.
func withSeedFilter(t *testing.T) *database.SQLiteDB {
	t.Helper()
	db, err := database.NewSQLite(t.TempDir() + "/cf.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	before, beforeStore := chatFilterNow.Load(), chatFilterStore.Load()
	t.Cleanup(func() { chatFilterNow.Store(before); chatFilterStore.Store(beforeStore) })
	if err := SetChatFilter(db, "heirloom"); err != nil {
		t.Fatal(err)
	}
	chatFilterWarnMu.Lock()
	chatFilterWarnLast = map[uint32]time.Time{}
	chatFilterWarnMu.Unlock()
	return db
}

func TestTheChatFilterStarsTheSlursAndTheirSpellings(t *testing.T) {
	withSeedFilter(t)
	nw := unrot("avttre") // the n-word
	f := unrot("snttbg")
	for _, c := range []struct{ in, want string }{
		{"you " + nw, "you " + strings.Repeat("*", len(nw))},
		{"you " + strings.ToUpper(nw) + "!", "you " + strings.Repeat("*", len(nw)) + "!"},
		{"lol " + unrot("a1tt4"), "lol *****"},           // leet
		{"lol " + unrot("avvvvttnnn"), "lol **********"}, // drawn out
		{"lol " + unrot("a.v.t.t.n"), "lol *********"},   // signs between
		{"get off " + unrot("s n t"), "get off * * *"},   // spaced letters
		{"you " + f + "s.", "you " + strings.Repeat("*", len(f)+1) + "."},
		{"a " + unrot("ge4aal") + " ok", "a ****** ok"}, // leet, a whole word
		{"(" + unrot("xvxr") + ")", "(****)"},
	} {
		if got, changed := filterHate(c.in); got != c.want || !changed {
			t.Errorf("filterHate(%q) = %q (%v), want %q", c.in, got, changed, c.want)
		}
	}
}

func TestTheChatFilterLeavesFairWordsAlone(t *testing.T) {
	withSeedFilter(t)
	for _, in := range []string{
		"what spec are you", "the raccoon and the cocoon", "he sniggered at it", "con artist",
		"that's gay lol", "so retarded", "queer old wizard", "homo sapiens", "Niger and Nigeria",
		"a cockatrice in Scunthorpe", "assist the tank", "Dagoth Ur", "spice the stew", "a chinook wind",
		"bigot", "the pakistan coast",
	} {
		if got, changed := filterHate(in); changed {
			t.Errorf("filterHate(%q) = %q: a fair line changed", in, got)
		}
	}
}

func TestTheChatFilterRefusesNames(t *testing.T) {
	withSeedFilter(t)
	for _, n := range []string{unrot("Avttnfynlre"), unrot("Snttbgxvyyre"), unrot("Genaalfynlre"), unrot("Xvxr"), unrot("A1ttn")} {
		if !hateInName(n) || !refusedName(n) {
			t.Errorf("name %q passed", n)
		}
	}
	for _, n := range []string{"Raccoon", "Specter", "Dagoth", "Coonan", "Chinook", "Spicer"} {
		if hateInName(n) {
			t.Errorf("fair name %q refused", n)
		}
	}
}

// Every channel's line reaches its hearers starred, even one whose profanity
// filter is off; the sender is told once, and the line is kept.
func TestTheChatFilterStarsEveryChannelForEveryHearer(t *testing.T) {
	db := withSeedFilter(t)
	var mu sync.Mutex
	var hits []database.ChatFilterHit
	chatFilterStore.Store(&chatFilterRecorder{add: func(h database.ChatFilterHit) error {
		mu.Lock()
		hits = append(hits, h)
		mu.Unlock()
		return db.AddChatFilterHit(h)
	}})
	slurLine := "you " + unrot("a1ttn") // leet: the profanity filter's own masks miss it
	starred := "you *****"

	c := newChatWorld(t)
	alice, pa := c.join(1, "Alice", 25000, 16000, 0)
	bob, pb := c.join(2, "Bob", 25010, 16000, 0)
	pb.ProfanityFilterOff = true
	pa.GuildID, pb.GuildID = 7, 7
	c.group(t, alice, pa, bob, pb)
	heard(t, alice)
	heard(t, bob)

	check := func(what string) {
		t.Helper()
		got := texts(heard(t, bob))
		found := false
		for _, g := range got {
			if strings.Contains(g, unrot("a1ttn")) {
				t.Errorf("%s: Bob heard %q", what, g)
			}
			if strings.Contains(g, starred) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: Bob heard %q, no starred line", what, got)
		}
	}

	c.say(alice, slurLine)
	check("say")
	warned := 0
	for _, l := range heard(t, alice) {
		if l.text == chatFilterWarn {
			warned++
		}
	}
	if warned != 1 {
		t.Errorf("Alice warned %d times, want 1", warned)
	}

	c.send(alice, protocol.OpcodeClientShout, append([]byte{2}, wide(slurLine, 0xFFFFFFFF)...))
	check("shout")
	c.say(alice, "/t Bob "+slurLine)
	check("tell")
	c.mode(alice, ChatModeGroup)
	c.say(alice, slurLine)
	check("group")
	c.mode(alice, ChatModeGuild)
	c.say(alice, slurLine)
	check("guild")
	warned = 0 // heard keeps what was sent: every line since the start
	for _, l := range heard(t, alice) {
		if l.text == chatFilterWarn {
			warned++
		}
	}
	if warned != 1 {
		t.Errorf("Alice warned %d times within the minute, want 1", warned)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		n := len(hits)
		mu.Unlock()
		if n >= 5 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	chans := map[string]bool{}
	for _, h := range hits {
		chans[h.Channel] = true
		if h.CharName != "Alice" || h.ServerID != 1 || h.Shard != "heirloom" || !strings.Contains(h.Filtered, starred) {
			t.Errorf("hit %+v", h)
		}
	}
	for _, ch := range []string{"say", "shout", "tell", "group", "guild"} {
		if !chans[ch] {
			t.Errorf("no hit kept for %s (%v)", ch, chans)
		}
	}
}

// A GM's edit to the list is used at once (the panel calls ReloadChatFilter).
func TestTheChatFilterListReloads(t *testing.T) {
	db := withSeedFilter(t)
	if _, changed := filterHate("zorbleflax"); changed {
		t.Fatal("not on the list yet")
	}
	if _, err := db.Exec(`INSERT INTO chatfilter (pattern, kind) VALUES ('zorbleflax', 'word')`); err != nil {
		t.Fatal(err)
	}
	if err := ReloadChatFilter(db); err != nil {
		t.Fatal(err)
	}
	if got, _ := filterHate("a zorbleflax"); got != "a **********" {
		t.Errorf("after the reload: %q", got)
	}
	if _, err := db.Exec(`UPDATE chatfilter SET enabled = 0 WHERE pattern = 'zorbleflax'`); err != nil {
		t.Fatal(err)
	}
	_ = ReloadChatFilter(db)
	if _, changed := filterHate("a zorbleflax"); changed {
		t.Error("a word turned off is still starred")
	}
}

// A gram's subject and text are starred before they are filed; an away
// message too.
func TestTheChatFilterStarsMailAndAwayMessages(t *testing.T) {
	withSeedFilter(t)
	m, as, _, _ := mailWorld(t)
	w := unrot("xvxr")
	if err := m.handleRequest(as, incoming(opcodeGramRequest, liveSend([]string{"Bob"}, "hey "+w, "you "+w+"s"))); err != nil {
		t.Fatal(err)
	}
	box := m.boxes["bob"]
	if len(box) != 1 || box[0].subject != "hey ****" || box[0].text != "you *****" {
		t.Fatalf("Bob's box: %+v", box)
	}
	c := newChatWorld(t)
	s, p := c.join(5, "Eve", 100, 100, 0)
	c.say(s, "/afk back soon "+w)
	got, ok := c.gw.AFKReply(p.ServerID, 99, time.Now())
	if !ok || strings.Contains(got, w) || !strings.Contains(got, "back soon ****") {
		t.Errorf("away reply %q (%v)", got, ok)
	}
}
