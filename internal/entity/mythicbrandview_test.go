package entity

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"
)

func TestMythicCinderBrandView(t *testing.T) {
	r := newMythic(t, 4)
	r.group(r.ps[:3]...)
	inst := r.enter(t, 0)
	r.enter(t, 1)
	r.enter(t, 2)
	r.ps[3].World, r.ps[3].Instance = 18, inst+1
	w, in, boss, carrier := r.w, r.w.dungeons.insts[inst], r.boss(t, inst), r.ps[1]
	f := in.enc
	r.pull(boss, r.ps[0])
	w.TickCount = 0
	for i, s := range r.ss {
		s.AcceptCutscenes()
		if i != 2 {
			s.AcceptDungeonAnnouncements()
		}
		r.ps[i].NPCDebuffs = false
		vs := GetOrCreateVisibility(s)
		if i != 1 {
			vs.ChannelEntity[0], vs.ChannelObjectID[0] = carrier.ServerID, uint32(100010+i)
		}
	}
	packet := func(ms, id uint32) []byte {
		d := binary.LittleEndian.AppendUint32([]byte{0xc4, 0x7e, 0xff, 18}, inst)
		d = binary.LittleEndian.AppendUint32(append(d, 4), ms)
		if ms == 0 {
			return append(d, 0)
		}
		return binary.LittleEndian.AppendUint32(append(d, 1), id)
	}
	// Include a fully subscribed viewer in a different copy of the zone.
	pass := func(after time.Duration, want ...[]byte) {
		t.Helper()
		for _, s := range r.ss {
			s.Queue().Clear()
		}
		w.npcDebuffsSystem(r.now.Add(after))
		for i, s := range r.ss {
			var got []byte
			for _, msg := range s.Queue().PeekPending() {
				if d := msg.Data(); bytes.HasPrefix(d, []byte{0xc4, 0x7e}) {
					got = append(got, d...)
				}
			}
			if !bytes.Equal(got, want[i]) {
				t.Fatalf("viewer %d after %v got %x, want %x", i, after, got, want[i])
			}
		}
	}
	pass(0, nil, nil, nil, nil)
	f.nextBrand = r.now
	w.mythicBrandStepLocked(in, f, boss, r.now)
	if f.brandOn != carrier.ServerID {
		t.Fatalf("brand on %d, want the non-tank", f.brandOn)
	}
	pass(0, packet(6000, 100010), packet(6000, 0), nil, nil)
	pass(time.Second, nil, nil, nil, nil)
	r.ss[2].AcceptDungeonAnnouncements()
	vs := GetOrCreateVisibility(r.ss[0])
	vs.ChannelEntity[0] = 0
	clear := packet(0, 0)
	pass(2*time.Second, clear, nil, packet(4000, 100012), nil)
	vs.ChannelEntity[0], vs.ChannelObjectID[0] = carrier.ServerID, 200014
	pass(3*time.Second, packet(3000, 200014), nil, nil, nil)
	r.ps[2].Instance = inst + 1
	pass(4*time.Second, nil, nil, clear, nil)
	carrier.X += 7
	w.mythicBrandStepLocked(in, f, boss, f.brandImpact)
	pass(mythicBrandWarn, clear, clear, nil, nil)
	if len(f.pools) != 1 || f.pools[0].x != carrier.X {
		t.Fatal("brand did not drop at the carrier's final position")
	}
	pass(7*time.Second, nil, nil, nil, nil)
}

func TestMythicCinderBrandClearsEarly(t *testing.T) {
	for _, reason := range []string{"gate", "wipe", "death", "victory", "exit"} {
		t.Run(reason, func(t *testing.T) {
			r := newMythic(t, 1)
			inst := r.enter(t, 0)
			w, p, s := r.w, r.ps[0], r.ss[0]
			in, b := w.dungeons.insts[inst], r.boss(t, inst)
			f := in.enc
			f.phase, f.brandOn, f.brandImpact = mythicActive, p.ServerID, r.now.Add(mythicBrandWarn)
			if v := w.raidMarksLocked(s, p, r.now); v.n != 1 || v.objects[0] != 0 || v.kind != 4 {
				t.Fatalf("missing initial warning: %+v", v)
			}
			at := r.now.Add(time.Second)
			switch reason {
			case "gate":
				w.mythicGateLocked(f, b, at)
			case "wipe":
				w.mythicResetLocked(f, "test", at)
			case "death":
				p.HP = 0
			case "victory":
				w.mythicCompleteLocked(in, f, at)
			case "exit":
				p.Instance = 0
			}
			if v := w.raidMarksLocked(s, p, at); v != (raidMarkView{}) {
				t.Fatalf("stale brand: %+v", v)
			}
		})
	}
}
