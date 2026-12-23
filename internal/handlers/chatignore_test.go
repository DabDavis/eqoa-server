package handlers

import (
	"slices"
	"testing"

	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
	"github.com/eqoa/server/internal/shardchat"
)

// An ignored player's says, shouts, tells and whispers do not reach the one
// who ignores them (petitions 6590-6592); everyone else still hears them, a
// GM's tell always arrives, and the ignoring is one way.
func TestAnIgnoredPlayerIsNotHeard(t *testing.T) {
	c := newChatWorld(t)
	troll, pt := c.join(1, "Troll", 25000, 16000, 0)
	bob, _ := c.join(2, "Bob", 25010, 16000, 0)
	carl, _ := c.join(3, "Carl", 25020, 16000, 0)
	// taken is what each session was sent since the last look
	taken := func(s *session.Session) []string {
		got := texts(heard(t, s))
		s.Queue().GetPending()
		return got
	}
	check := func(what string, s *session.Session, want ...string) {
		t.Helper()
		if got := taken(s); !slices.Equal(got, want) && len(got)+len(want) > 0 {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	c.gw.IgnoreAdd(bob, "troll")
	taken(bob)

	c.say(troll, "hi")
	check("a say to the one ignoring", bob)
	check("a say to another", carl, "Troll: hi")
	check("a say to its speaker", troll, "Troll: hi")

	c.mode(troll, ChatModeShout)
	c.say(troll, "hey all")
	check("a shout to the one ignoring", bob)
	check("a shout to another", carl, "Troll shouts: hey all")
	taken(troll)

	c.say(troll, "/t Bob psst")
	check("a tell to the one ignoring", bob)
	check("the sender's echo", troll, "You told Bob, 'psst'")

	c.mode(troll, ChatModeWhisper)
	c.send(troll, protocol.OpcodeClientSayChat, wide("close", c.gw.IDSeenBy(troll, c.gw.PlayerByName("Bob"))))
	check("a whisper to the one ignoring", bob)
	check("the whisperer's echo", troll, "You whisper to Bob, 'close'")

	// one way: the one ignoring can still be heard
	c.say(bob, "go away")
	check("the ignored hears", troll, "Bob: go away")
	taken(bob)
	taken(carl)

	// another shard's player, ignored by the name chat shows
	c.gw.IgnoreAdd(bob, "v.Far")
	taken(bob)
	c.h.receiveShardChat(shardchat.Vanilla, shardchat.Message{Channel: "tell", From: "Far", To: "Bob", Text: "hello"})
	check("another shard's tell", bob)
	c.h.receiveShardChat(shardchat.Vanilla, shardchat.Message{Channel: "shout", From: "Far", Text: "hello"})
	check("another shard's shout", bob)
	check("another shard's shout, to another", carl, "v.Far shouts: hello")
	taken(troll)

	pt.GM = true
	c.say(troll, "/t Bob a GM's word")
	if got := taken(bob); !slices.Contains(got, "Troll tells you, 'a GM's word'") {
		t.Errorf("a GM's tell: %q", got)
	}
	taken(troll)
	pt.GM = false

	c.gw.IgnoreRemove(bob, 1) // the troll's entry
	taken(bob)
	c.mode(troll, ChatModeSay)
	c.say(troll, "back")
	check("after Stop Ignore", bob, "Troll: back")
}
