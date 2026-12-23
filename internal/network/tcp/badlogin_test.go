package tcp

import (
	"bytes"
	"testing"
)

// A login refused for its name or password says so, in the text STATION never
// reads, and in no more than its field holds.
func TestAWrongPasswordsAnswerSaysSo(t *testing.T) {
	if len(badLogin) > 63 {
		t.Fatalf("%d characters", len(badLogin))
	}
	s := &AuthServer{}
	got := s.buildLoginRefusedResponse(7, badLogin)
	want := s.buildLoginFailResponse(7)
	if !bytes.Equal(got[:12], want[:12]) || !bytes.Equal(got[76:], want[76:]) {
		t.Fatal("it differs from a plain refusal outside the text")
	}
	if string(got[12:12+len(badLogin)]) != badLogin || got[12+len(badLogin)] != 0 {
		t.Fatalf("text %q", got[12:76])
	}
}
