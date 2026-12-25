package handlers

import (
	"math"
	"strings"
	"sync/atomic"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// mailstatus.go — whether the player has mail, for the HUD's mail icon
// (protocol.OpcodeMailStatus).
//
// "Has mail" is something waiting in the box: a gram not read yet, or one
// still carrying tunar or an item this character can take, read or not (one
// opened and left with its parcel on it: the pack was full, say). Grams read
// and kept count for nothing, or the icon would never go out. A Hardcore
// character takes nothing from a gram (mailattach.go), nor does a character
// whose name a gram's parcel was sent to another character of.
//
// Sent at the world entry (announceUnread), as a gram arrives (tellArrived),
// after one is opened, deleted or has what it carries taken (mail.go,
// mailattach.go), at a keep restart's resume (keep.go), and when a choice in
// the world changes what it says ([OG], Hardcore).

// mailH is the handler whose boxes are told of from outside the mail's own
// code (a keep restart's resume, a choice in the world).
var mailH atomic.Pointer[MailHandler]

// mailStatusVersion is OpcodeMailStatus's layout.
const mailStatusVersion = 1

// mailStatus is what the icon shows of p's box: its unread grams, and those
// still carrying something p can take, read or not.
func (h *MailHandler) mailStatus(p *entity.Player) (unread, waiting int) {
	takes := !p.HardcoreBound()
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, g := range h.boxes[strings.ToLower(p.Name)] {
		if !g.read {
			unread++
		}
		if takes && len(g.atts) > 0 && (g.ownerID == 0 || g.ownerID == p.CharServerID) {
			waiting++
		}
	}
	return unread, waiting
}

// buildMailStatus is OpcodeMailStatus.
func buildMailStatus(unread, waiting int) []byte {
	return build(protocol.OpcodeMailStatus, 7, func(w *buffer.Writer) {
		w.WriteByte(mailStatusVersion)
		w.WriteUint16(uint16(min(unread, math.MaxUint16)))
		w.WriteUint16(uint16(min(waiting, math.MaxUint16)))
	})
}

// sendStatus tells sess's client whether p has mail: both counts 0, its icon
// out, where the quality-of-life additions are off for the session. Never
// with mu held.
func (h *MailHandler) sendStatus(sess *session.Session, p *entity.Player) {
	if sess == nil || p == nil {
		return
	}
	var unread, waiting int
	if QoLOnFor(sess) {
		unread, waiting = h.mailStatus(p)
	}
	queueReliable(sess, protocol.OpcodeMailStatus, buildMailStatus(unread, waiting))
}

// refreshMailStatus is sendStatus by the server's mail handler, for code that
// has none; nothing before there is one.
func refreshMailStatus(sess *session.Session, p *entity.Player) {
	if h := mailH.Load(); h != nil {
		h.sendStatus(sess, p)
	}
}
