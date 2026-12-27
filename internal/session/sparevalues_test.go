package session

import (
	"bytes"
	"math/rand"
	"testing"
)

// heldBy is every buffer a channel may still read: sent's and the base.
func (s *StateUpdateData) heldBy() [][]byte {
	out := [][]byte{s.baseXOR}
	for _, v := range s.sent {
		out = append(out, v.data)
	}
	return out
}

// A channel's spare buffers are never ones it still holds, whatever comes:
// changes (of any length), acks late, lost, out of order and of messages long
// gone, resends, removals, whole resends and numbers past 65535. And what it
// says is what one that never keeps a buffer says, byte for byte.
func TestSpareValuesAreNeverHeldOnes(t *testing.T) {
	rng := rand.New(rand.NewSource(20261227))
	kept, fresh := NewStateUpdateData(24), NewStateUpdateData(24)
	kept.messageCounter, fresh.messageCounter = 64000, 64000
	room := make([]byte, 0, 256)
	reused := 0
	for step := 0; step < 60000; step++ {
		var v []byte
		switch k := rng.Intn(20); {
		case k < 13:
			v = make([]byte, 24)
		case k < 15:
			v = make([]byte, rng.Intn(60))
		}
		if v != nil {
			rng.Read(v)
			if len(v) > 0 {
				v[0] = 1
			}
			kept.PutData(v)
			fresh.PutData(v)
		}
		if rng.Intn(400) == 0 {
			kept.MarkRemoved()
			fresh.MarkRemoved()
		}
		if rng.Intn(900) == 0 {
			kept.ForceFullResend()
			fresh.ForceFullResend()
		}
		fresh.spare = nil // every value of its own buffer
		had := len(kept.spare)
		d1, s1, x1 := kept.AppendXORDelta(room)
		d2, s2, x2 := fresh.GenerateXORDelta()
		if len(kept.spare) < had {
			reused++
		}
		if (d1 == nil) != (d2 == nil) || !bytes.Equal(d1, d2) || s1 != s2 || x1 != x2 {
			t.Fatalf("step %d: with kept buffers %x (%d, %d), with fresh ones %x (%d, %d)", step, d1, s1, x1, d2, s2, x2)
		}
		if rng.Intn(3) > 0 {
			ack := kept.lastSentSeq - uint16(rng.Intn(6))
			if rng.Intn(50) == 0 {
				ack = kept.lastSentSeq - uint16(rng.Intn(90))
			}
			kept.UpdateBaseXor(ack)
			fresh.UpdateBaseXor(ack)
		}
		if !bytes.Equal(kept.baseXOR, fresh.baseXOR) || len(kept.sent) != len(fresh.sent) {
			t.Fatalf("step %d: the bases differ, or what was sent does", step)
		}
		for i, b := range kept.spare {
			for _, h := range kept.heldBy() {
				if sameBuffer(b, h) {
					t.Fatalf("step %d: a spare buffer is still held", step)
				}
			}
			for _, o := range kept.spare[:i] {
				if sameBuffer(b, o) {
					t.Fatalf("step %d: a buffer is spare twice", step)
				}
			}
		}
		if len(kept.spare) > spareValues {
			t.Fatalf("step %d: %d spare", step, len(kept.spare))
		}
	}
	if reused < 20000 {
		t.Fatalf("only %d values went in a spare buffer: the test tested little", reused)
	}
}

// A channel that changes every tick and is acknowledged a tick or two later
// allocates nothing.
func TestAChangingChannelMakesNoGarbage(t *testing.T) {
	s := NewStateUpdateData(365)
	v := make([]byte, 365)
	v[0] = 1
	room := make([]byte, 0, 1024)
	n := 0
	turn := func() {
		n++
		v[9], v[10] = byte(n), byte(n>>8)
		s.PutData(v)
		if d, _, _ := s.AppendXORDelta(room); d == nil {
			t.Fatal("nothing sent")
		}
		if n > 2 {
			s.UpdateBaseXor(s.lastSentSeq - 2)
		}
	}
	for i := 0; i < 50; i++ {
		turn()
	}
	if got := testing.AllocsPerRun(500, turn); got != 0 {
		t.Errorf("%v allocations a change", got)
	}
}
