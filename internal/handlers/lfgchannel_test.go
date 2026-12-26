package handlers

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/shardchat"
)

func lfgPacket(text string) line {
	return line{op: protocol.OpcodeColoredChat, text: text, rgb: lfgRGB}
}

// /l reaches everyone in the world whatever their distance and the linked
// shard's players, by each of its spellings; a say (the control) neither.
func TestLFGReachesWhoAShoutDoes(t *testing.T) {
	sandbox, vanilla := newChatWorld(t), newChatWorld(t)
	linkChatWorlds(t, sandbox, vanilla)
	s, _ := sandbox.join(1, "Speaker", 0, 0, 0)
	far, _ := sandbox.join(2, "Other", 9000, 9000, 1)
	v, _ := vanilla.join(1, "Twin", 0, 0, 0)
	for _, typed := range []string{"/l tank for Guk?", "/l   tank for Guk?", "/L tank for Guk?", "#l tank for Guk?", "/t l tank for Guk?", "/tell L tank for Guk?"} {
		sandbox.say(s, typed)
		fenceShardChat(t, sandbox.h.shards)
		wantShardLines(t, s, lfgPacket("Speaker tells LFG: tank for Guk?"))
		wantShardLines(t, far, lfgPacket("Speaker tells LFG: tank for Guk?"))
		wantShardLines(t, v, lfgPacket("s.Speaker tells LFG: tank for Guk?"))
	}
	sandbox.say(s, "tank for Guk?")
	fenceShardChat(t, sandbox.h.shards)
	wantShardLines(t, far)
	wantShardLines(t, v)
}

// /l off closes it for that character alone, over a restart and against the
// other shard's lines too, its shouts still heard; /l on opens it.
func TestLFGClosedAndOpened(t *testing.T) {
	db, _ := newSafeDB(t)
	c := newChatWorld(t)
	c.h.SetLFGClosedStore(db)
	a, _ := c.join(1, "Speaker", 0, 0, 0)
	b, _ := c.join(2, "Closer", 0, 0, 0)
	d, _ := c.join(3, "Third", 0, 0, 0)
	c.say(b, "/l off")
	if got := texts(heard(t, b)); len(got) != 1 || got[0] != lfgClosedLine {
		t.Fatalf("/l off: %q", got)
	}
	drainAll(a, b, d)
	c.h.SetLFGClosedStore(db) // as a restart reads it
	c.say(a, "/l anyone?")
	c.h.receiveShardChat(shardchat.Vanilla, shardchat.Message{Channel: "shout", LFG: true, From: "Twin", Text: "here"})
	wantShardLines(t, b)
	wantShardLines(t, d, lfgPacket("Speaker tells LFG: anyone?"), lfgPacket("v.Twin tells LFG: here"))
	shout0C01(c, a, "still heard")
	if !heardText(t, b, "Speaker shouts: still heard") {
		t.Fatal("/l off stopped a shout")
	}
	drainAll(a, b, d)
	c.say(b, "/l me")
	wantShardLines(t, b, line{op: protocol.OpcodeErrorMessage, text: lfgShutLine})
	wantShardLines(t, a)
	c.say(b, "/l on")
	drainAll(b)
	c.say(a, "/l again")
	wantShardLines(t, b, lfgPacket("Speaker tells LFG: again"))
	c.say(a, "/l")
	drainAll(b)
	if got := texts(heard(t, a)); len(got) == 0 || got[len(got)-1] != lfgUsageLine {
		t.Fatalf("/l alone: %q", got)
	}
}

// A shout mute stops it, and Slagbreath counts it to three a minute, apart
// from the shouts.
func TestLFGIsHeldToWhatAShoutIs(t *testing.T) {
	if !muteStops(database.ChatMuteShout, lfgKind) || muteStops(database.ChatMuteShout, "say") {
		t.Fatal("a shout mute stops LFG and no say")
	}
	c, clk, gs, ps, by := muteWorld(t)
	c.h.shards = shardchat.New(shardchat.Slagbreath, c.h.receiveShardChat)
	drainAll(gs, ps, by)
	for range 4 {
		c.say(ps, "/l one")
	}
	if got := heard(t, by); len(got) != 3 {
		t.Fatalf("heard %d of 4, want 3: %+v", len(got), got)
	}
	if !heardText(t, ps, "You can talk in LFG 3 times a minute. Try again in 60 seconds.") {
		t.Fatal("the fourth is not answered")
	}
	drainAll(gs, ps, by)
	shout0C01(c, ps, "a shout")
	if !heardText(t, by, "a shout") {
		t.Fatal("LFG's lines were counted as shouts")
	}
	clk.at = clk.at.Add(time.Minute)
	drainAll(gs, ps, by)
	c.say(ps, "/l five")
	if !heardText(t, by, "five") {
		t.Fatal("a minute later it is still stopped")
	}
}

// In LFG's mode plain text is said in the channel, whatever its words, and a
// command is still one; a mute stops it once told; another mode (the control)
// says it no more.
func TestLFGAsTheChatMode(t *testing.T) {
	c, _, gs, ps, by := muteWorld(t)
	drainAll(gs, ps, by)
	name := c.gw.SessionPlayer(ps).Name
	c.mode(ps, ChatModeLFG)
	for _, said := range []string{"tank for Guk", "off", "on"} {
		c.say(ps, said)
		wantShardLines(t, by, lfgPacket(name+" tells LFG: "+said))
		wantShardLines(t, ps, lfgPacket(name+" tells LFG: "+said))
	}
	c.say(ps, "/nosuch thing")
	wantShardLines(t, by)
	drainAll(gs, ps, by)
	c.h.silenceChar(c.gw.SessionPlayer(ps).CharServerID)
	c.say(ps, "hello?")
	wantShardLines(t, by)
	if got := heard(t, ps); len(got) != 1 {
		t.Fatalf("a silenced player is told %+v, want one line", got)
	}
	c.h.gm.mu.Lock()
	delete(c.h.gm.silenced, c.gw.SessionPlayer(ps).CharServerID)
	c.h.gm.mu.Unlock()
	c.mode(ps, ChatModeShout)
	c.say(ps, "again")
	if !heardText(t, by, " shouts: again") {
		t.Fatal("Shout's mode after LFG's")
	}
}
