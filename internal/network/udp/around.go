package udp

import (
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// around runs before each message's handler. With ok false the message is not
// handled; otherwise done runs after its handler. This one does nothing: a
// build may set its own in an init.
var around = func(*session.Session, *protocol.Message) (ok bool, done func()) {
	return true, func() {}
}

// handle runs a message's handler, with around about it.
func (l *Listener) handle(sess *session.Session, msg *protocol.Message) {
	ok, done := around(sess, msg)
	if !ok {
		return
	}
	defer done()
	l.handlers.Handle(sess, msg)
}
