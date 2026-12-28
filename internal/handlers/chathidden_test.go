package handlers

import (
	"testing"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
	"github.com/eqoa/server/internal/shardchat"
)

// The quick chat's Ignore Guild and Ignore Shouts (petition 7671): the server
// holds the lines back, since CLIENT prints whatever comes.

// Ignore Guild (0x0578 sub 13, 0) answers 0x0468's 14, word 648, and the
// guild's lines go to that member no more, by either of the two ways a line
// comes in and with a link in it or not; its own still comes back to it, and
// the guild's news. Restore Guild (1) answers 13, word 647, and they come
// again. The controls: another member hears all of it throughout.
func TestIgnoreGuildHoldsTheGuildsChatBack(t *testing.T) {
	f := newGroupFixture(t, "Ann", "Bob", "Cid")
	gh := NewGuildHandler(f.sm)
	gh.SetGameWorld(f.world)
	run := func(who string, m *protocol.Message) {
		t.Helper()
		if err := gh.HandleGuildCommand(f.sess[who], m); err != nil {
			t.Fatal(err)
		}
	}
	run("Ann", guildCmd(guildCmdCreate, wideb("Zion")))
	for _, who := range []string{"Bob", "Cid"} {
		if err := f.world.JoinGuild(f.world.GuildOf(f.p["Ann"]), f.p[who]); err != nil {
			t.Fatal(err)
		}
	}
	clear := func() {
		for _, who := range []string{"Ann", "Bob", "Cid"} {
			f.take(who)
		}
	}
	// chats is the guild's lines who got since the last look.
	chats := func(who string) []string {
		var out []string
		for _, m := range f.take(who) {
			if hasSub([][]byte{m}, 5) {
				r := open(t, m, protocol.OpcodeGuildInfo)
				r.u8()
				r.u32()
				out = append(out, r.wide(512))
			}
		}
		return out
	}
	want := func(when, who string, lines ...string) {
		t.Helper()
		got := chats(who)
		if len(got) != len(lines) {
			t.Fatalf("%s: %s heard %q, want %q", when, who, got, lines)
		}
		for i := range lines {
			if got[i] != lines[i] {
				t.Errorf("%s: %s heard %q, want %q", when, who, got, lines)
			}
		}
	}
	// every way a line comes: the guild's own message, mode 4's, one with a link
	say := func(who, text string) {
		run(who, guildCmd(guildCmdChat, wideb(text)))
		RouteGuildChat(f.world, f.sess[who], f.p[who], text+" too")
		linked := plainText(text + " linked")
		linked.ps2 = text + " plain" // as a line with a link has one for a PS2
		gh.chatLine(f.sess[who], f.p[who], linked)
	}
	clear()

	run("Bob", guildCmd(guildCmdShow, []byte{0}))
	if subs := subsOf(f.take("Bob")); len(subs) != 1 || subs[0] != 14 {
		t.Fatalf("Ignore Guild was answered %v, want 14", subs)
	}
	say("Ann", "hello")
	want("ignored", "Bob")
	if got := chats("Cid"); len(got) != 3 {
		t.Fatalf("the control: Cid heard %q, want all three", got)
	}
	if got := chats("Ann"); len(got) != 3 {
		t.Fatalf("the speaker heard %q, want all three", got)
	}
	run("Bob", guildCmd(guildCmdChat, wideb("quiet please")))
	want("its own line", "Bob", "Bob tells the guild: quiet please")
	want("its own line", "Ann", "Bob tells the guild: quiet please")
	clear()
	run("Ann", guildCmd(guildCmdCharter, wideb("Be kind")))
	if !hasSub(f.take("Bob"), entity.GuildWordCharter) {
		t.Error("the guild's news is held back with its chat")
	}

	run("Bob", guildCmd(guildCmdShow, []byte{1}))
	if subs := subsOf(f.take("Bob")); len(subs) != 1 || subs[0] != 13 {
		t.Fatalf("Restore Guild was answered %v, want 13", subs)
	}
	say("Ann", "again")
	if got := chats("Bob"); len(got) != 3 {
		t.Fatalf("restored: Bob heard %q, want all three", got)
	}
}

// A choice with its byte cut off is none.
func TestIgnoreGuildCutShortChangesNothing(t *testing.T) {
	f := newGroupFixture(t, "Ann")
	gh := NewGuildHandler(f.sm)
	gh.SetGameWorld(f.world)
	f.take("Ann")
	if err := gh.HandleGuildCommand(f.sess["Ann"], guildCmd(guildCmdShow)); err != nil {
		t.Fatal(err)
	}
	if f.p["Ann"].GuildChatHidden || len(subsOf(f.take("Ann"))) != 0 {
		t.Error("a cut message hid the guild's chat")
	}
}

// Ignore Shouts (0x0C01 sub 1, 0): no one's shout goes to that player, this
// shard's or another's, but its own; a say, a tell and the LFG channel still
// do. Restore Shouts (1) brings them back. The control: another player hears
// every one.
func TestIgnoreShoutsHoldsShoutsBack(t *testing.T) {
	c := newChatWorld(t)
	a, _ := c.join(1, "Alice", 25000, 16000, 0)
	b, pb := c.join(2, "Bob", 25005, 16000, 0)
	d, _ := c.join(3, "Dora", 25005, 16005, 0)
	choose := func(heard byte) { c.send(b, protocol.OpcodeClientShout, []byte{1, heard}) }
	shouts := func(n string) {
		shout0C01(c, a, n)
		c.h.receiveShardChat(shardchat.Vanilla, shardchat.Message{Channel: "shout", From: "Twin", Text: n})
	}

	c.send(b, protocol.OpcodeClientShout, []byte{1}) // cut short: nothing changes
	if pb.ShoutsHidden {
		t.Error("a cut message hid the shouts")
	}
	choose(0)
	if !pb.ShoutsHidden {
		t.Fatal("Ignore Shouts was not kept")
	}
	shouts("one")
	wantTexts(t, "ignored", b)
	wantTexts(t, "the control", d, "Alice shouts: one", "v.Twin shouts: one")
	wantTexts(t, "the speaker", a, "Alice shouts: one", "v.Twin shouts: one")
	shout0C01(c, b, "mine")
	wantTexts(t, "its own", b, "Bob shouts: mine")
	drainAll(a, d)
	c.mode(a, ChatModeSay)
	c.say(a, "near")
	c.say(a, "/t Bob psst")
	c.say(a, "/l anyone?")
	wantTexts(t, "a say, a tell and an LFG line with shouts ignored", b,
		"Alice: near", "Alice", "Alice tells you: psst", "Alice tells LFG: anyone?")
	drainAll(a, d)

	choose(1)
	shouts("two")
	wantTexts(t, "restored", b, "Alice shouts: two", "v.Twin shouts: two")
}

func wantTexts(t *testing.T, when string, s *session.Session, want ...string) {
	t.Helper()
	got := texts(heard(t, s))
	drainAll(s)
	if len(got) != len(want) {
		t.Fatalf("%s: heard %q, want %q", when, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%s: heard %q, want %q", when, got, want)
		}
	}
}
