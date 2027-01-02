package entity

import "testing"

// The fourth to join leaves and comes back with nothing about the other three
// changed: its group channel must send their health again, or its party list
// stays empty (ticket 9000: vanilla draws only the members it has health for).
func TestRejoinSendsGroupHealthAgain(t *testing.T) {
	r := newRaidRig(t, 4, 30)
	r.form(4)
	r.sync()
	ch := r.sess[3].Connection().GetServerGroupUpdate()
	data, seq, _ := ch.AppendXORDelta(nil)
	if data == nil {
		t.Fatal("no health update on joining")
	}
	ch.UpdateBaseXor(seq) // the client has it
	r.sync()
	if data, _, _ := ch.AppendXORDelta(nil); data != nil {
		t.Fatalf("nothing changed, and %d bytes went", len(data))
	}

	r.w.GroupLeave(r.sess[3])
	r.sync()
	r.join(0, 3)
	r.sync()
	data, _, refnum := ch.AppendXORDelta(nil)
	if data == nil {
		t.Fatal("no health update after joining again: the party list stays empty")
	}
	if refnum != 0 {
		t.Errorf("refnum %d: the client dropped its copy, so the state goes whole (refnum 0)", refnum)
	}
	recs := 0
	for k, d := 0, ch.GetData(); k+13 <= len(d); k += 13 {
		if d[k]|d[k+1]|d[k+2]|d[k+3] != 0 {
			recs++
		}
	}
	if recs != 3 {
		t.Errorf("%d members' health, want the other 3", recs)
	}
}
