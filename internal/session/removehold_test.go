package session

import (
	"testing"
	"time"
)

func TestRemoveAndHoldDropsWritesUntilTheClientHasTheRemoval(t *testing.T) {
	s := NewStateUpdateData(8)
	alive := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	s.PutData(alive)
	_, first, _ := s.GenerateXORDelta()

	s.RemoveAndHold(time.Now().Add(time.Minute))
	_, removal, _ := s.GenerateXORDelta()
	s.PutData(alive)
	s.PutLaid(alive, 7)
	if s.GetData()[0] != 0 || s.Laid() != 0 {
		t.Fatalf("a write got through the hold: flag %d, laid %d", s.GetData()[0], s.Laid())
	}
	s.UpdateBaseXor(first) // an older message's ack is not the removal's
	s.PutData(alive)
	if s.GetData()[0] != 0 {
		t.Fatal("an ack of what went before the removal ended the hold")
	}
	s.UpdateBaseXor(removal)
	s.PutData(alive)
	if s.GetData()[0] != 1 {
		t.Fatal("the hold did not end at the removal's ack")
	}
	if d, seq, _ := s.GenerateXORDelta(); d == nil || seq == removal {
		t.Fatal("the entity put back is not sent")
	}
}

func TestRemoveAndHoldEndsWhenItsTimeIsUp(t *testing.T) {
	s := NewStateUpdateData(8)
	alive := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	s.PutData(alive)
	s.RemoveAndHold(time.Now().Add(-time.Millisecond))
	s.PutData(alive)
	if s.GetData()[0] != 1 {
		t.Fatal("a hold past its time still drops writes")
	}
}

// A channel holding no entity has nothing to take off, so nothing is held.
func TestRemoveAndHoldOfNothingHoldsNothing(t *testing.T) {
	s := NewStateUpdateData(8)
	s.RemoveAndHold(time.Now().Add(time.Minute))
	s.PutData([]byte{1, 2, 3, 4, 5, 6, 7, 8})
	if s.GetData()[0] != 1 {
		t.Fatal("a write was dropped with nothing removed")
	}
}
