package handlers

import (
	"strings"
	"testing"

	"github.com/eqoa/server/internal/shardchat"
	"github.com/eqoa/server/internal/shardpost"
)

// A server of no chat realm (a third shard) keeps its own mail, and one
// addressed to another server goes nowhere and is said so.
func TestMailOnAServerOfNoRealm(t *testing.T) {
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
