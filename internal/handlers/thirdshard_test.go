package handlers

import (
	"strings"
	"testing"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
	"github.com/eqoa/server/internal/shardchat"
	"github.com/eqoa/server/internal/shardpost"
)

// Slagbreath, the third shard, shares chat alone: it keeps its own mail, and one
// addressed to another server goes nowhere and is said so.
func TestMailOnSlagbreathIsItsOwn(t *testing.T) {
	was := mailPost.Load()
	t.Cleanup(func() { mailPost.Store(was) })
	h, ann, _, _ := mailWorld(t)
	h.Share(shardpost.New(shardchat.FromConfig("progression")))
	ann.SetMailLiveForms(true)
	ann.SetMailRealms(true)
	h.handleRequest(ann, incoming(opcodeGramRequest, liveSend([]string{"Bob"}, "Hi", "here")))
	if got := mailBox(h, "Bob"); !strings.Contains(got, "here") {
		t.Fatalf("Bob's box: %q", got)
	}
	ann.Queue().GetPending()
	h.handleRequest(ann, incoming(opcodeGramRequest, liveSend([]string{"v.Bob"}, "Hi", "there")))
	if got, said := mailAnswer(ann); len(got) == 1 && got[0] == gramSent {
		t.Fatalf("a gram to another server was said sent: %q", said)
	}
	if got := mailBox(h, "Bob"); strings.Contains(got, "there") {
		t.Fatalf("it came to this server's Bob: %q", got)
	}
}

// Heirloom's shouts reach both servers, each server's reach Heirloom alone, and a tell goes back to the server it is of.
func TestSlagbreathsChatIsLinkedToSandbox(t *testing.T) {
	sandbox, vanilla, slag := newChatWorld(t), newChatWorld(t), newChatWorld(t)
	linkChatWorlds(t, sandbox, vanilla)
	joinChatWorld(t, sandbox, slag, shardchat.Slagbreath)
	fence := func() {
		t.Helper()
		for _, realm := range sandbox.h.shards.Home.Peers() {
			fenceShardLink(t, sandbox.h.shards.To(realm))
		}
		fenceShardChat(t, vanilla.h.shards)
		fenceShardChat(t, slag.h.shards)
	}
	s, _ := sandbox.join(1, "Twin", 0, 0, 0)
	v, _ := vanilla.join(1, "Twin", 0, 0, 0)
	b, _ := slag.join(1, "Twin", 0, 0, 0)
	shout := func(text string) line {
		return line{op: protocol.OpcodeColoredChat, text: text, rgb: [3]byte{0x3f, 0xff, 0x3f}}
	}

	for _, w := range []struct {
		from    *chatWorld
		sess    *session.Session
		s, v, b []line
	}{
		{slag, b, []line{shout("b.Twin shouts: hi")}, nil, []line{shout("Twin shouts: hi")}},
		{sandbox, s, []line{shout("Twin shouts: hi")}, []line{shout("s.Twin shouts: hi")}, []line{shout("s.Twin shouts: hi")}},
		{vanilla, v, []line{shout("v.Twin shouts: hi")}, []line{shout("Twin shouts: hi")}, nil},
	} {
		w.from.mode(w.sess, ChatModeShout)
		w.from.say(w.sess, "hi")
		fence()
		wantShardLines(t, s, w.s...)
		wantShardLines(t, v, w.v...)
		wantShardLines(t, b, w.b...)
	}

	for _, address := range []string{"b.twin", "Slagbreath.Twin"} {
		sandbox.say(s, "/tell "+address+" hello")
		wantShardLines(t, s, tellPacket("You told b.Twin, 'hello'"))
		wantShardLines(t, b, line{op: protocol.OpcodeReplyName, text: "s.Twin"}, tellPacket("s.Twin tells you, 'hello'"))
	}
	slag.say(b, "/tell s.Twin back")
	wantShardLines(t, s, line{op: protocol.OpcodeReplyName, text: "b.Twin"}, tellPacket("b.Twin tells you, 'back'"))
	wantShardLines(t, b, tellPacket("You told s.Twin, 'back'"))
	vanilla.say(v, "/tell b.Twin hello")
	wantShardLines(t, v, line{op: protocol.OpcodeErrorMessage, text: "Shard chat is unavailable."})
	wantShardLines(t, b)
}

// Mail to a character of Slagbreath reaches no one: not Vanilla's of that name.
func TestMailToSlagbreathGoesNowhere(t *testing.T) {
	was := mailPost.Load()
	t.Cleanup(func() { mailPost.Store(was) })
	h, ann, _, _ := mailWorld(t)
	post := shardpost.New(shardchat.Sandbox)
	post.SetPaired(true)
	h.Share(post)
	for _, n := range []string{"b.Bob", "slagbreath.Bob"} {
		got, why := h.gramAddresses(ann, &entity.Player{Name: "Ann"}, []string{n})
		if why != "" || len(got) != 1 || got[0].other || got[0].name == "Bob" {
			t.Errorf("%s: %+v %q", n, got, why)
		}
	}
	got, _ := h.gramAddresses(ann, &entity.Player{Name: "Ann"}, []string{"v.Bob"})
	if len(got) != 1 || !got[0].other || got[0].name != "Bob" {
		t.Errorf("v.Bob: %+v", got)
	}
}
