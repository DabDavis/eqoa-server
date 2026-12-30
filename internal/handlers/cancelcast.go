package handlers

import (
	"fmt"
	"log"
	"strings"
	"sync/atomic"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// cancelcast.go — a player calls off the spell it is casting (world.cancel_cast;
// entity/cancelcast.go has what a cast called off is and keeps; Heirloom petition
// 4188, the owner, 2026-12-30: "yes build cancel cast").
//
// With the switch on, everyone may, but an [OG] character (QoLOnFor):
//
//   - by typing /cancel or /cancel cast (or with "#"; a PS2's "/t cancel", since it
//     keeps an unknown /command to itself and cannot type a #);
//   - by its client's key (vanilla), offered at world entry and after a restart to
//     one that has not answered (protocol.OpcodeCancelCast).
//
// Not by pressing the ability again: over 87 minutes of Slagbreath's evening
// (61,811 casts, 2026-12-30) players pressed the ability they were casting again in
// 20% of their casts, and each of those would have ended a cast nobody meant to end.
//
// Off, /cancel is an unknown command, nothing is offered and an ask does nothing.

// cancelCastOn is world.cancel_cast: off unless set.
var cancelCastOn atomic.Bool

// SetCancelCast lets players call off a cast, or not (world.cancel_cast).
func SetCancelCast(on bool) { cancelCastOn.Store(on) }

// CancelCastOnFor is world.cancel_cast for the session's player.
func CancelCastOnFor(sess *session.Session) bool { return cancelCastOn.Load() && QoLOnFor(sess) }

// cancelCastWord is /cancel's word.
const cancelCastWord = "cancel"

// cancelCastLayout is the layout the offer names.
const cancelCastLayout = 1

// The lines /cancel answers with, and its line of /help.
const (
	cancelCastDone     = "You stop casting %s."
	cancelCastLate     = "Too late: %s is already on its way."
	cancelCastNone     = "You are not casting anything."
	cancelCastHelpLine = "  /cancel - stops the spell you are casting; its power stays spent and its recast runs"
)

// cancelCastLine reads a typed line as /cancel: "/cancel" or "#cancel" (any
// case), alone or with "cast" after it.
func cancelCastLine(word, rest string) bool {
	if rest = strings.TrimSpace(rest); rest != "" && !strings.EqualFold(rest, "cast") {
		return false
	}
	return strings.EqualFold(word, "/"+cancelCastWord) || strings.EqualFold(word, "#"+cancelCastWord)
}

// cancelCastCommand is /cancel: the cast called off, or why none was.
func cancelCastCommand(w *entity.World, sess *session.Session, now time.Time) {
	if w == nil {
		return
	}
	switch name, came := w.CancelCast(sess, now); came {
	case entity.CastCancelled:
		SendColoredChat(sess, fmt.Sprintf(cancelCastDone, name), 255, 255, 0)
	case entity.CastOnItsWay:
		SendColoredChat(sess, fmt.Sprintf(cancelCastLate, name), 255, 255, 0)
	default:
		SendColoredChat(sess, cancelCastNone, 255, 255, 0)
	}
}

// buildCancelCastOffer is OpcodeCancelCast's offer: CancelCastOffer and a u8,
// the layout.
func buildCancelCastOffer() []byte {
	return build(protocol.OpcodeCancelCast, 4, func(w *buffer.Writer) {
		w.WriteByte(protocol.CancelCastOffer)
		w.WriteByte(cancelCastLayout)
	})
}

// SendCancelCastOffer offers the session's client a key to call off a cast,
// where its player may.
func SendCancelCastOffer(sess *session.Session) {
	if CancelCastOnFor(sess) {
		queueReliable(sess, protocol.OpcodeCancelCast, buildCancelCastOffer())
	}
}

// CancelCastHandler takes a client's OpcodeCancelCast.
type CancelCastHandler struct{ gameWorld *entity.World }

// NewCancelCastHandler creates the cancel cast handler.
func NewCancelCastHandler(w *entity.World) *CancelCastHandler {
	return &CancelCastHandler{gameWorld: w}
}

// RegisterHandlers registers the cancel cast handler.
func (h *CancelCastHandler) RegisterHandlers(r *Registry) {
	r.Register(protocol.OpcodeCancelCast, h.HandleCancelCast)
}

// HandleCancelCast takes the client's answer to the offer, and its key: the
// cast called off, said in a line. A key pressed with no cast on, or as the
// spell is already on its way, is answered with nothing (/cancel says which).
func (h *CancelCastHandler) HandleCancelCast(sess *session.Session, msg *protocol.Message) error {
	data := msg.Data()
	if len(data) < 1 {
		log.Printf("CancelCast: an empty message from %s", sess.RemoteAddr())
		return nil
	}
	if !CancelCastOnFor(sess) {
		return nil
	}
	switch data[0] {
	case protocol.CancelCastOffer:
		sess.SetCancelCast(true)
	case protocol.CancelCastAsk:
		if h.gameWorld == nil {
			return nil
		}
		if name, came := h.gameWorld.CancelCast(sess, time.Now()); came == entity.CastCancelled {
			SendColoredChat(sess, fmt.Sprintf(cancelCastDone, name), 255, 255, 0)
		}
	}
	return nil
}
