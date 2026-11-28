package handlers

import (
	"encoding/binary"
	"log"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// A class of classdefs by its own words, for a client that can show them
// (protocol.OpcodeClassLabels, entity/classlabels.go).
//
// After a session's first character list, and only while classdefs has a row,
// the server offers them (a u32, 1); a client that can answers 1 to have them and
// 0 to stop, and from then on is sent who reads differently
// (OpcodeClassLabelsData), at once and whenever that changes. A PS2 ignores the
// offer and is never sent any; a server with no row (the Live Server) offers
// nothing, so every session's bytes are as before.

// buildClassLabelsOffer is OpcodeClassLabels from the server: a u32, 1.
func buildClassLabelsOffer() []byte {
	return build(protocol.OpcodeClassLabels, 6, func(w *buffer.Writer) {
		w.WriteUint32(1)
	})
}

// SendClassLabelsOffer offers the session's client the class labels, once a
// session, while classdefs has a row.
func SendClassLabelsOffer(sess *session.Session) {
	if len(entity.ClassDefs()) == 0 {
		return
	}
	if sess.OfferClassLabelsOnce() {
		queueReliable(sess, protocol.OpcodeClassLabels, buildClassLabelsOffer())
	}
}

// ClassLabelsHandler takes a client's OpcodeClassLabels, and hears the logins
// that may change the list.
type ClassLabelsHandler struct {
	world *entity.World
	db    *database.SQLiteDB
}

// NewClassLabelsHandler creates the class labels handler.
func NewClassLabelsHandler(w *entity.World, db *database.SQLiteDB) *ClassLabelsHandler {
	return &ClassLabelsHandler{world: w, db: db}
}

// RegisterHandlers registers the handler, and has a login of a character of such
// a class tell the clients that asked (its row or name may be newer than their
// lists; an ordinary character's login asks nothing of the database).
func (h *ClassLabelsHandler) RegisterHandlers(r *Registry) {
	r.Register(protocol.OpcodeClassLabels, h.HandleClassLabels)
	if h.world != nil {
		h.world.OnPlayerEntered(func(_ *session.Session, p *entity.Player) {
			if entity.IsCustomClass(p.Class) {
				h.world.RefreshClassLabels(h.db)
			}
		})
	}
}

// HandleClassLabels makes the client's answer its session's: a u32, nonzero to
// be sent the list, 0 to stop. Nothing is answered.
func (h *ClassLabelsHandler) HandleClassLabels(sess *session.Session, msg *protocol.Message) error {
	data := msg.Data()
	if len(data) < 4 {
		log.Printf("ClassLabels: short (%d bytes) from %s", len(data), sess.RemoteAddr())
		return nil
	}
	on := binary.LittleEndian.Uint32(data[:4]) != 0
	sess.SetClassLabels(on)
	if on && h.world != nil {
		h.world.RefreshClassLabels(h.db)
	}
	log.Printf("ClassLabels: %s %s", sess.RemoteAddr(), map[bool]string{true: "shows them", false: "stopped"}[on])
	return nil
}
