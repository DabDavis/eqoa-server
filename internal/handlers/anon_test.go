package handlers

import (
	"encoding/binary"
	"slices"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// An inspect of an anonymous player is answered with the line alone, no gear
// and no status; far off it is refused as anyone's. Its own inspect of itself
// and of others works, and /anon again gives its gear back.
func TestAnonRefusesInspect(t *testing.T) {
	w := newLinkWorld(t)
	alice, pa := w.join(1, "Alice", 25000, 16000, 0)
	bob, pb := w.join(2, "Bob", 25010, 16000, 0)
	alice.SetItemLinks(true)
	bob.SetItemLinks(true)
	id := w.gw.IDSeenBy(alice, pb)
	ask := func(s *session.Session, id uint32) (status int, all string) {
		t.Helper()
		if err := w.h.HandleInspectAsk(s, incoming(protocol.OpcodeInspectAsk, u32b(id))); err != nil {
			t.Fatal(err)
		}
		status = -1
		for _, m := range drain(s) {
			if protocol.GameOpcode(binary.LittleEndian.Uint16(m)) == protocol.OpcodeInspectGear {
				status = int(m[6])
			} else {
				all += strings.ReplaceAll(string(m), "\x00", "")
			}
		}
		return status, all
	}
	say := func(line string) string {
		t.Helper()
		word, rest, _ := strings.Cut(line, " ")
		arg, ok := anonLine(word, rest)
		if !ok {
			t.Fatalf("%q is not /anon", line)
		}
		w.h.anonCommand(bob, pb, arg)
		var all string
		for _, m := range drain(bob) {
			all += strings.ReplaceAll(string(m), "\x00", "")
		}
		return all
	}

	if st, _ := ask(alice, id); st != 1 {
		t.Fatalf("before /anon: status %d", st)
	}
	if got := say("/anon"); !strings.Contains(got, anonOnLine) {
		t.Fatalf("/anon says %q", got)
	}
	if st, line := ask(alice, id); st != -1 || !strings.Contains(line, inspectAnonLine) {
		t.Errorf("anonymous: status %d, %q", st, line)
	}
	if st, _ := ask(bob, w.gw.IDSeenBy(bob, pb)); st != 1 {
		t.Errorf("itself: status %d", st)
	}
	if st, _ := ask(bob, w.gw.IDSeenBy(bob, pa)); st != 1 {
		t.Errorf("another, from an anonymous player: status %d", st)
	}
	pb.X = 25000 + inspectReach + 1
	if st, line := ask(alice, id); st != 0 || line != "" {
		t.Errorf("out of reach: status %d, %q", st, line)
	}
	pb.X = 25010
	if got := say("#ANON ON"); !strings.Contains(got, anonOnLine) || !w.gw.Anon(pb) {
		t.Errorf("on again: %q", got)
	}
	if got := say("/anon maybe"); !strings.Contains(got, "Usage") || !w.gw.Anon(pb) {
		t.Errorf("a wrong word: %q", got)
	}
	if got := say("/anon"); !strings.Contains(got, anonOffLine) {
		t.Errorf("off: %q", got)
	}
	if st, _ := ask(alice, id); st != 1 {
		t.Errorf("off: status %d", st)
	}
	if !slices.Equal([]bool{anonTellWords(""), anonTellWords("Off"), anonTellWords("hi there")}, []bool{true, true, false}) {
		t.Error("a PS2's /t anon words")
	}
}

// Typed as chat: each spelling turns it on or off and says so; "/anon" alone
// turns it over; "/t anon hi there" is a tell.
func TestAnonSpellings(t *testing.T) {
	c := newChatWorld(t)
	s, p := c.join(5, "Plain", 100, 100, 0)
	for _, tc := range []struct {
		line string
		on   bool
	}{
		{"/anon", true}, {"/anon", false},
		{"/ANON On", true}, {"#anon off", false},
		{"/t anon", true}, {"/tell anon off", false}, {"/t anon on", true},
	} {
		c.say(s, tc.line)
		want := anonOffLine
		if tc.on {
			want = anonOnLine
		}
		if got := texts(heard(t, s)); len(got) != 1 || got[0] != want || c.h.gameWorld.Anon(p) != tc.on {
			t.Fatalf("%s: told %q, want %q", tc.line, got, want)
		}
		s.Queue().GetPending()
	}
	c.say(s, "/t anon hi there")
	if got := texts(heard(t, s)); len(got) != 1 || got[0] != "anon is not connected." || !c.h.gameWorld.Anon(p) {
		t.Fatalf("a tell read as /anon: %q", got)
	}
}
