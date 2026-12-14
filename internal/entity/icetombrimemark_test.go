package entity

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"
)

func TestIcetombRimeMarkView(t *testing.T) {
	r, in, b := icetombRaidRig(t, 5)
	w, f := r.w, in.icetomb
	w.TickCount = 0
	for i, s := range r.ss {
		s.AcceptCutscenes()
		if i != 4 {
			s.AcceptDungeonAnnouncements()
		}
		r.ps[i].NPCDebuffs = false
		vs := GetOrCreateVisibility(s)
		for j := range 4 {
			if i != j {
				vs.ChannelEntity[j] = r.ps[j].ServerID
				vs.ChannelObjectID[j] = uint32(100001 + 10*i + j)
			}
		}
	}
	// Each expected entry is the whole packet on that connection.
	pass := func(elapsed time.Duration, want map[int][]byte) {
		t.Helper()
		for _, s := range r.ss {
			s.Queue().Clear()
		}
		w.npcDebuffsSystem(r.now.Add(elapsed))
		for i, s := range r.ss {
			var got []byte
			for _, m := range s.Queue().GetPending() {
				if d := m.Data(); bytes.HasPrefix(d, []byte{0xc4, 0x7e, 0xff}) {
					got = append(got, d...)
				}
			}
			if !bytes.Equal(got, want[i]) {
				t.Fatalf("viewer %d at %v: %x, want %x", i, elapsed, got, want[i])
			}
		}
	}
	packet := func(left uint32, ids ...uint32) []byte {
		d := binary.LittleEndian.AppendUint32([]byte{0xc4, 0x7e, 0xff, 20}, in.id)
		d = binary.LittleEndian.AppendUint32(append(d, 3), left)
		d = append(d, byte(len(ids)))
		for _, id := range ids {
			d = binary.LittleEndian.AppendUint32(d, id)
		}
		return d
	}
	pass(0, nil)
	f.raid.stage = icetombFinal
	f.kit.brandImpact = r.now.Add(mythicBrandWarn)
	for _, p := range r.ps[:4] {
		f.raid.marks = append(f.raid.marks, icetombMark{id: p.ServerID})
	}
	pass(0, map[int][]byte{
		0: packet(6000, 0, 100002, 100003, 100004),
		1: packet(6000, 100011, 0, 100013, 100014),
		2: packet(6000, 100021, 100022, 0, 100024),
		3: packet(6000, 100031, 100032, 100033, 0),
	})
	pass(time.Second, nil) // no duplicates, no timer refresh
	r.ss[4].AcceptDungeonAnnouncements()
	vs := GetOrCreateVisibility(r.ss[0])
	vs.ChannelEntity[1] = 0
	pass(2*time.Second, map[int][]byte{
		0: packet(4000, 0, 100003, 100004),
		4: packet(4000, 100041, 100042, 100043, 100044),
	})
	vs.ChannelEntity[1], vs.ChannelObjectID[1] = r.ps[1].ServerID, 123456
	r.ps[4].Instance = 0
	pass(3*time.Second, map[int][]byte{0: packet(3000, 0, 123456, 100003, 100004), 4: packet(0)})
	r.ps[3].HP = 0
	pass(4*time.Second, map[int][]byte{
		0: packet(2000, 0, 123456, 100003),
		1: packet(2000, 100011, 0, 100013),
		2: packet(2000, 100021, 100022, 0),
		3: packet(2000, 100031, 100032, 100033),
	})
	w.icetombRaidMarkStepLocked(in, b, false, f.kit.brandImpact)
	if len(f.kit.pools) != 4 {
		t.Fatalf("got %d pools at impact, want 4 including the last position of the dead player", len(f.kit.pools))
	}
	pass(mythicBrandWarn, map[int][]byte{0: packet(0), 1: packet(0), 2: packet(0), 3: packet(0)})
	pass(mythicBrandWarn+time.Second, nil)

	// A new pull and an early cancellation, before impact.
	f.kit.brandImpact = r.now.Add(14 * time.Second)
	f.raid.marks = []icetombMark{{id: r.ps[0].ServerID}}
	pass(8*time.Second, map[int][]byte{0: packet(6000, 0), 1: packet(6000, 100011), 2: packet(6000, 100021), 3: packet(6000, 100031)})
	w.icetombResetRaidLocked(in, b)
	pass(9*time.Second, map[int][]byte{0: packet(0), 1: packet(0), 2: packet(0), 3: packet(0)})
}
