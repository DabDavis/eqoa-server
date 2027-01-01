package handlers

import (
	"fmt"
	"testing"
	"time"

	"github.com/eqoa/server/internal/shardchat"
)

// On Slagbreath a player has three shouts at once, by either way of shouting,
// and one back every 20 seconds, three at most; one past them is unheard and
// answered, and costs nothing. Another player's shouts and its own says are
// apart.
func TestShoutLimitOnSlagbreath(t *testing.T) {
	c, clk, gs, ps, by := muteWorld(t)
	c.h.shards = shardchat.New(shardchat.Slagbreath, c.h.receiveShardChat)
	drainAll(gs, ps, by)
	shout0C01(c, ps, "one")
	c.mode(ps, ChatModeShout)
	c.say(ps, "two")
	shout0C01(c, ps, "three")
	if got := heard(t, by); len(got) != 3 {
		t.Fatalf("the first three: %+v", got)
	}
	drainAll(gs, ps, by)
	c.say(ps, "four")
	clk.at = clk.at.Add(19 * time.Second)
	shout0C01(c, ps, "five")
	if got := heard(t, by); len(got) != 0 {
		t.Fatalf("heard past the limit: %+v", got)
	}
	got := heard(t, ps)
	if len(got) != 2 || got[0].text != "You can shout again in 20 seconds." ||
		got[1].text != "You can shout again in 1 second." {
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
	for _, step := range []struct {
		wait time.Duration
		want int
	}{
		{time.Second, 1},      // 20 seconds after the three: one is back
		{40 * time.Second, 2}, // two more
		{time.Hour, 3},        // never more than three
	} {
		clk.at = clk.at.Add(step.wait)
		drainAll(gs, ps, by)
		for range 5 {
			shout0C01(c, ps, "again")
		}
		if got := heard(t, by); len(got) != step.want {
			t.Fatalf("%v on, heard %d of 5, want %d", step.wait, len(got), step.want)
		}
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
