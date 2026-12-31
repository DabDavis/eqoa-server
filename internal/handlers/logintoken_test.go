package handlers

import (
	"net"
	"slices"
	"testing"

	"github.com/eqoa/server/internal/auth"
	"github.com/eqoa/server/internal/protocol"
)

type fakeTokens struct {
	fakePasswords
	tokens int
}

func (f *fakeTokens) CheckUDPToken(string, []byte, *net.UDPAddr) (int, string) {
	f.tokens++
	return f.id, f.refusal
}

// A login token goes to the token check and never to the password's; refused, the
// client is told as for a password. A checker that takes none refuses it.
func TestALoginTokenIsCheckedAsOne(t *testing.T) {
	h, tok := ticketAuthHandler(t), auth.NewLoginToken()
	for _, c := range []struct {
		refusal string
		told    []protocol.GameOpcode
	}{{"", nil}, {"token too old", []protocol.GameOpcode{protocol.OpcodeBadLoginPassword}}, {"address", []protocol.GameOpcode{protocol.OpcodeForceDisconnect}}} {
		f := &fakeTokens{fakePasswords: fakePasswords{id: 9, refusal: c.refusal}}
		h.SetPasswordChecker(f)
		s := testSession()
		id, ok := h.authorizeUsername(s, "Authenticate", "erin", tok)
		if ok != (c.refusal == "") || ok && id != 9 || f.tokens != 1 || len(f.asked) != 0 {
			t.Errorf("%q: %d %v, %d tokens and %v passwords asked", c.refusal, id, ok, f.tokens, f.asked)
		}
		if got := queuedOps(s); !slices.Equal(got, c.told) {
			t.Errorf("%q: told %v", c.refusal, got)
		}
	}
	f := &fakePasswords{id: 9}
	h.SetPasswordChecker(f)
	if _, ok := h.authorizeUsername(testSession(), "Authenticate", "erin", tok); ok || len(f.asked) != 0 {
		t.Errorf("a checker of passwords alone: %v, asked %v", ok, f.asked)
	}
}
