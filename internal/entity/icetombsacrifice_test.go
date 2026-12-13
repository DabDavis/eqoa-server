package entity

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"
)

func TestIcetombSacrificesStopAtFifteen(t *testing.T) {
	r, in, b := icetombRaidRig(t, 2)
	w, raid := r.w, in.icetomb.raid
	raid.stage = icetombReturnWest
	w.icetombArriveAtThroneLocked(in, b, r.now)
	now := r.now
	for arrival := 1; arrival <= 17; arrival++ {
		m := &raid.marches[0]
		add := w.NPCs[m.id]
		m.next = len(in.icetomb.config.Raid.Walkers[m.route])
		add.X, add.Y, add.Z = b.SpawnX, b.SpawnY, b.SpawnZ
		now = m.endsAt
		w.icetombMarchLocked(in, b, now)
		if !add.Dead || raid.stacks != min(15, arrival) {
			t.Fatalf("arrival %d: dead=%t stacks=%d", arrival, add.Dead, raid.stacks)
		}
	}
	w.icetombShieldBreakLocked(in, b, now)
	if raid.stacks != 15 {
		t.Fatal("shattering the shield lost the buff")
	}
	w.icetombResetRaidLocked(in, b)
	if raid.stacks != 0 {
		t.Fatal("new pull inherited sacrifices")
	}
}

func TestIcetombSacrificeVisibleToEveryViewer(t *testing.T) {
	r, in, b := icetombRaidRig(t, 3)
	w, raid := r.w, in.icetomb.raid
	w.TickCount = 0
	for i, s := range r.ss {
		s.AcceptCutscenes()
		s.AcceptDungeonAnnouncements()
		if i != 2 {
			s.AcceptDungeonSacrifice()
		}
		vs := GetOrCreateVisibility(s)
		vs.ChannelEntity[0], vs.ChannelObjectID[0] = b.ServerID, uint32(100001+i)
		r.ps[i].NPCDebuffs = i == 1
	}
	pass := func(stacks int, want ...int) {
		t.Helper()
		for _, s := range r.ss {
			s.Queue().Clear()
		}
		raid.stacks = stacks
		w.npcDebuffsSystem(r.now.Add(time.Second))
		for i, s := range r.ss {
			var got []byte
			for _, m := range s.Queue().GetPending() {
				if d := m.Data(); len(d) >= 3 && bytes.Equal(d[:3], []byte{0xC5, 0x7E, 11}) {
					got = append(got, d...)
				}
			}
			var expected []byte
			if want[i] >= 0 {
				expected = binary.LittleEndian.AppendUint32([]byte{0xC5, 0x7E, 11}, in.id)
				expected = binary.LittleEndian.AppendUint32(expected, uint32(100001+i))
				expected = append(expected, 20, byte(want[i]))
			}
			if !bytes.Equal(got, expected) {
				t.Fatalf("viewer %d, %d stacks: %x, want %x", i, stacks, got, expected)
			}
		}
	}
	pass(1, 1, 1, -1)
	pass(1, -1, -1, -1)
	pass(15, 15, 15, -1)
	r.ss[2].AcceptDungeonSacrifice()
	pass(15, -1, -1, 15)
	vs := GetOrCreateVisibility(r.ss[0])
	vs.ChannelEntity[0] = 0
	pass(15, 0, -1, -1)
	vs.ChannelEntity[0] = b.ServerID
	pass(15, 15, -1, -1)
	r.ps[1].Instance = 0
	pass(15, -1, 0, -1)
	pass(15, -1, -1, -1)
	r.ps[1].Instance = in.id
	pass(15, -1, 15, -1)
	pass(0, 0, 0, 0)
	pass(9, 9, 9, 9)
	b.Dead = true
	pass(9, 0, 0, 0)
}
