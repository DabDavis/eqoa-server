package entity

import (
	"encoding/binary"
	"testing"
)

func TestSpellImpactCastPacket(t *testing.T) {
	const stock, variant uint32 = 0xabcde123, 0x7234abcd
	for _, tc := range []struct {
		name     string
		line     string
		area     AreaCentre
		self     bool
		usePatch bool
		wantFX   uint32
	}{
		{"single target", "Target, Increase Power by 50", AreaNone, false, true, variant},
		{"target centered area", "Target, Increase Power by 50, AOE", AreaOnTarget, false, true, variant},
		{"no patch art", "Target, Increase Power by 50", AreaNone, false, false, stock},
		{"self", "Self, Increase Power by 50", AreaNone, true, true, stock},
		{"caster centered", "Target, Increase Power by 50", AreaOnCaster, false, true, stock},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newAreaRig(t)
			target := r.player(1002, "Recipient", r.p.X+10, r.p.Z)
			if tc.self {
				target = r.p
			}
			if tc.usePatch {
				r.w.SetTargetSpellImpacts(map[uint32]uint32{stock: variant})
			}
			spell := spellOf(100, 1, "Mana gift", tc.line)
			spell.FX, spell.Area.Centre = stock, tc.area
			packet := r.cast(t, spell, target.ServerID)
			if len(packet) < 19 {
				t.Fatalf("cast packet = %x", packet)
			}
			if got := binary.LittleEndian.Uint32(packet[6:]); got != r.objectID(target.ServerID) {
				t.Fatalf("target %08x, want %08x", got, r.objectID(target.ServerID))
			}
			if got := binary.LittleEndian.Uint32(packet[len(packet)-4:]); got != tc.wantFX {
				t.Fatalf("visual %08x, want %08x", got, tc.wantFX)
			}
		})
	}
}
