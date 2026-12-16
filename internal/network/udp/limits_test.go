package udp

import (
	"net"
	"testing"

	"github.com/eqoa/server/internal/handlers"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// An opcode handled by the fallback registry has its limit as one registered
// here has; a minute of the most a player was seen to send all goes through.
func TestTheLimitsHoldForEveryOpcode(t *testing.T) {
	for _, tc := range []struct {
		op         protocol.GameOpcode
		seen, most int
	}{
		{protocol.OpcodeMerchantSell, 59, 300},
		{protocol.OpcodeMerchantBuy, 26, 300},
		{protocol.OpcodeInteractItem, 26, 300},
		{protocol.OpcodeUseSkill, 360, 1200},
		{protocol.OpcodeEmoteWave, 13, 60},
		{protocol.OpcodeClientShout, 1, 30},
	} {
		handled := 0
		f := handlers.NewRegistry()
		f.Register(tc.op, func(*session.Session, *protocol.Message) error { handled++; return nil })
		r := NewHandlerRegistry()
		r.SetFallback(f)
		s := session.NewSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 44), Port: 7044}, 44, 1, 1, 2, true)
		msg := &protocol.Message{Opcode: tc.op}

		r.Handle(s, msg)
		if handled != 0 {
			t.Errorf("%s: handled before the world", tc.op)
		}
		s.SetCharacterInWorld(true)
		for range tc.seen {
			r.Handle(s, msg)
		}
		if handled != tc.seen {
			t.Errorf("%s: %d of %d in a burst handled", tc.op, handled, tc.seen)
		}
		for range tc.most {
			r.Handle(s, msg)
		}
		if handled != tc.most {
			t.Errorf("%s: %d handled in a minute; want %d", tc.op, handled, tc.most)
		}
	}
}
