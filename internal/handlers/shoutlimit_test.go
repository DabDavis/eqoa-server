package handlers

import (
	"fmt"
	"testing"
	"time"

	"github.com/eqoa/server/internal/shardchat"
)

// On Slagbreath a player's fourth shout in a minute, by either way of
// shouting, is unheard and answered, and not counted; each shout frees its
// place a minute after it. Another player's shouts and its own says are apart.
func TestShoutLimitOnSlagbreath(t *testing.T) {
	c, clk, gs, ps, by := muteWorld(t)
	c.h.shards = shardchat.New(shardchat.Slagbreath, c.h.receiveShardChat)
	drainAll(gs, ps, by)
	shout0C01(c, ps, "one")
	clk.at = clk.at.Add(10 * time.Second)
	c.mode(ps, ChatModeShout)
	c.say(ps, "two")
	shout0C01(c, ps, "three")
	if got := heard(t, by); len(got) != 3 {
		t.Fatalf("the first three: %+v", got)
	}
	drainAll(gs, ps, by)
	c.say(ps, "four")
	clk.at = clk.at.Add(49 * time.Second)
	shout0C01(c, ps, "five")
	if got := heard(t, by); len(got) != 0 {
		t.Fatalf("heard past the limit: %+v", got)
	}
	got := heard(t, ps)
	if len(got) != 2 || got[0].text != "You can shout 3 times a minute. Try again in 50 seconds." ||
		got[1].text != "You can shout 3 times a minute. Try again in 1 second." {
		t.Fatalf("the answers: %+v", got)
	}
	drainAll(gs, ps, by)
	c.mode(ps, 0)
	c.say(ps, "hello")
	if !heardText(t, by, "hello") {
		t.Fatal("a say was stopped by the shout limit")
	}
	shout0C01(c, by, "mine")
	if !heardText(t, ps, "mine") {
		t.Fatal("another player's shout was stopped")
	}
	clk.at = clk.at.Add(time.Second) // a minute after the first
	drainAll(gs, ps, by)
	shout0C01(c, ps, "six")
	shout0C01(c, ps, "seven")
	if !heardText(t, by, "six") || heardText(t, by, "seven") {
		t.Fatal("a minute after the first, one more alone may be heard")
	}
}

// A GM shouts freely on Slagbreath, and so does everyone on the other servers.
func TestShoutLimitSpares(t *testing.T) {
	for _, realm := range []shardchat.Realm{shardchat.Slagbreath, shardchat.Sandbox, shardchat.Vanilla} {
		c, _, gs, ps, by := muteWorld(t)
		c.h.shards = shardchat.New(realm, c.h.receiveShardChat)
		from := ps
		if realm == shardchat.Slagbreath {
			from = gs
		}
		drainAll(gs, ps, by)
		for i := range 5 {
			shout0C01(c, from, fmt.Sprint("line", i))
		}
		if got := heard(t, by); len(got) != 5 {
			t.Errorf("%s: %d of 5 heard", realm.Title(), len(got))
		}
	}
}

// Shouts relayed from another server are not counted against anyone.
func TestShoutLimitLeavesRelayedShouts(t *testing.T) {
	c, _, _, _, by := muteWorld(t)
	c.h.shards = shardchat.New(shardchat.Slagbreath, c.h.receiveShardChat)
	drainAll(by)
	for i := range 5 {
		c.h.receiveShardChat(shardchat.Sandbox, shardchat.Message{Channel: "shout", From: "Twin", Text: fmt.Sprint("line", i)})
	}
	if got := heard(t, by); len(got) != 5 {
		t.Fatalf("%d of 5 relayed shouts heard", len(got))
	}
}
