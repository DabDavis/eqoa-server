package handlers

import (
	"slices"
	"testing"

	"github.com/eqoa/server/internal/protocol"
)

// Registering asks where the queue is open, and only there; yes joins, no does not; /lfg
// auto joins and leaves.
func TestAutoGroupQuestionAndCommand(t *testing.T) {
	w := newLFGWorld(t)
	boxes := func() int {
		n := 0
		for _, m := range w.dave.Queue().GetPending() {
			if m.Opcode == protocol.OpcodeQuestPopupMulti {
				n++
			}
		}
		return n
	}
	boxes()
	w.say(w.dave, "/lfg on")
	if boxes() != 0 {
		t.Fatal("asked with the queue closed")
	}
	w.say(w.dave, "/lfg auto")
	if got := heard(t, w.dave); len(got) != 1 || got[0].op != protocol.OpcodeErrorMessage {
		t.Errorf("/lfg auto, closed: %+v", got)
	}
	w.gw.SetAutoGroup(true)
	boxes()
	w.say(w.dave, "/lfg on")
	if boxes() != 1 || w.gw.InAutoGroup(w.dave) {
		t.Fatal("registering did not ask, or joined unasked")
	}
	if !answerAutoGroup(w.gw, w.dave, autoGroupBoxMark|1, 1) || w.gw.InAutoGroup(w.dave) {
		t.Fatal("a no joined")
	}
	if !answerAutoGroup(w.gw, w.dave, autoGroupBoxMark|1, 0) || !w.gw.InAutoGroup(w.dave) {
		t.Fatal("a yes did not join")
	}
	boxes()
	w.say(w.dave, "/lfg")
	if got := texts(heard(t, w.dave)); !slices.Contains(got, autoGroupInLine) {
		t.Errorf("/lfg: %q", got)
	}
	w.say(w.dave, "/lfg auto off")
	if w.gw.InAutoGroup(w.dave) || !w.pd.LFG {
		t.Error("/lfg auto off")
	}
	w.say(w.dave, "/lfg off")
	w.say(w.dave, "/lfg auto")
	if !w.gw.InAutoGroup(w.dave) || !w.pd.LFG {
		t.Error("/lfg auto did not register and join")
	}
	// a member who does not lead its group
	w.say(w.erin, "/lfg auto")
	if w.gw.InAutoGroup(w.erin) {
		t.Error("a member joined")
	}
	for _, q := range []string{autoGroupAskAlone, autoGroupAskLeader} {
		if len(q) > questAskChars {
			t.Errorf("%d letters: %q", len(q), q)
		}
	}
}
