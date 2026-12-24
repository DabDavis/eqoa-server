package handlers

import (
	"strings"
	"testing"
)

// /gminvis is a GM's of world.gminvis_accounts alone: a player, listed or not, has
// no such command, another GM is told it is not theirs and #help does not name it.
func TestGMInvisIsTheListedGMsAlone(t *testing.T) {
	c := newChatWorld(t)
	c.h.SetAccessLevels(namedLevels{levels: levels{1: 1, 2: 1, 3: 0}, names: map[int]string{1: "listed", 2: "other", 3: "player"}})
	SetGMInvisAccounts([]string{" LISTED ", "player"})
	t.Cleanup(func() { SetGMInvisAccounts(nil) })
	ls, lp := c.join(1, "Listed", 25000, 15000, 0)
	os, op := c.join(2, "Other", 25001, 15000, 0)
	ps, pp := c.join(3, "Player", 25002, 15000, 0)
	ls.SetAccountID(1)
	os.SetAccountID(2)
	ps.SetAccountID(3)

	c.say(ps, "/gminvis")
	if got := heard(t, ps); len(got) != 1 || got[0].text != `Unrecognized command "/gminvis".` || pp.GMVanished {
		t.Fatalf("a player's: %+v", got)
	}
	c.say(os, "/gminvis")
	if got := gmReplies(t, os); !hasLine(got, gmInvisNotYours) || op.GMVanished {
		t.Fatalf("another GM's: %q", got)
	}
	os.Queue().GetPending()
	c.say(os, "#help")
	if got := strings.Join(gmReplies(t, os), "\n"); strings.Contains(got, "gminvis") {
		t.Fatal("#help names it to a GM who may not")
	}
	c.say(ls, "#help")
	if got := strings.Join(gmReplies(t, ls), "\n"); !strings.Contains(got, "#gminvis") {
		t.Fatal("#help does not name it to one who may")
	}
	ls.Queue().GetPending()
	c.say(ls, "/GMinvis")
	if got := gmReplies(t, ls); !hasLine(got, gmInvisOnLine) || !lp.GMVanished || !lp.Invisible() {
		t.Fatalf("on: %q", got)
	}
	ls.Queue().GetPending()
	c.say(ls, "#gminvis")
	if got := gmReplies(t, ls); !hasLine(got, gmInvisOffLine) || lp.GMVanished || lp.Invisible() {
		t.Fatalf("off: %q", got)
	}
}
