package udp

import (
	"net"
	"testing"

	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// around runs before a message's handler and done after it; with ok false
// neither the handler nor done runs.
func TestAroundAMessagesHandler(t *testing.T) {
	was := around
	defer func() { around = was }()
	var order string
	r := NewHandlerRegistry()
	r.Register(0, func(*session.Session, *protocol.Message) { order += "handler " })
	l := &Listener{handlers: r}
	s := session.NewSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 41), Port: 7041}, 7041, 1, 1, 2, true)
	for _, c := range []struct {
		ok   bool
		want string
	}{{true, "before handler after "}, {false, "before "}} {
		order = ""
		around = func(*session.Session, *protocol.Message) (bool, func()) {
			order += "before "
			return c.ok, func() { order += "after " }
		}
		l.handle(s, &protocol.Message{})
		if order != c.want {
			t.Errorf("ok %v: ran %q, want %q", c.ok, order, c.want)
		}
	}
}
