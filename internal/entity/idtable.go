package entity

// idTable finds an index by an entity's id: open addressing in one slice, emptied
// by its turn in place of a clear. The view asks one for every slot of every
// player (viewAssignLocked), where a map made for each view was a third of its
// work.
type idTable struct {
	slots []idSlot
	turn  uint32 // a slot of another turn is empty
	shift uint8  // 32 less the slots' power of two
}

type idSlot struct {
	id   EntityID
	turn uint32
	at   int32
}

// empty readies t for up to n ids.
func (t *idTable) empty(n int) {
	size, shift := 16, uint8(28)
	for size < 2*n {
		size, shift = 2*size, shift-1
	}
	if len(t.slots) < size {
		t.slots, t.turn, t.shift = make([]idSlot, size), 0, shift
	}
	if t.turn++; t.turn == 0 { // round again: the old turns' marks would be this one's
		clear(t.slots)
		t.turn = 1
	}
}

// put files at under id, false when id is there already (it keeps the first).
func (t *idTable) put(id EntityID, at int) bool {
	mask := uint32(len(t.slots) - 1)
	for i := uint32(id) * 0x9E3779B1 >> t.shift; ; i = (i + 1) & mask {
		switch s := &t.slots[i]; {
		case s.turn != t.turn:
			*s = idSlot{id, t.turn, int32(at)}
			return true
		case s.id == id:
			return false
		}
	}
}

// find is what id was filed under.
func (t *idTable) find(id EntityID) (int, bool) {
	mask := uint32(len(t.slots) - 1)
	for i := uint32(id) * 0x9E3779B1 >> t.shift; ; i = (i + 1) & mask {
		switch s := &t.slots[i]; {
		case s.turn != t.turn:
			return 0, false
		case s.id == id:
			return int(s.at), true
		}
	}
}
