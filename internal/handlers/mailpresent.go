package handlers

import (
	"log"
	"strings"
	"sync/atomic"
	"time"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// mailpresent.go — the Dev Team's presents for a client that cannot take what a
// gram carries (a PS2, mailattach.go): the server takes them for it, into the
// character's bag, once the client has had presentWait after a world entry (or a
// restart) to say it takes attachments itself. The owner, 2026-12-25, of the
// Christmas Automatic Snowball Launcher mailed that day: "yes give ps2 players
// launchers". A gram a player sent waits for a client that can take it.

// devTeamSender is the sender of the server's own presents. No character's name
// has a space, so no player's gram is taken for one.
const devTeamSender = "Dev Team"

// presentWait is how long a client has to answer the attachments' offer
// (vanilla does at once) before the Dev Team's grams are taken for it.
const presentWait = 30 * time.Second

const (
	presentLine     = "The Dev Team's present is in your bag: choose Use on it to try it."
	presentHeldLine = "The Dev Team's present waits in your mail: make room in your bag, then log out and back in."
)

// mailPresents is the mail the presents are taken from (registry.go).
var mailPresents atomic.Pointer[MailHandler]

// deliverPresentsLater takes the session's character's presents presentWait from now, if its client then takes none.
func deliverPresentsLater(sess *session.Session) {
	h := mailPresents.Load()
	if h == nil || !mailAttachOn.Load() {
		return
	}
	id := sess.CharacterServerID()
	time.AfterFunc(presentWait, func() { h.takePresents(sess, id) })
}

// takePresents takes each Dev Team gram's attachment for the session's character, when that character still plays and
// its client takes no attachments.
func (h *MailHandler) takePresents(sess *session.Session, charID uint32) {
	if h.gameWorld == nil || sess.MailAttach() {
		return
	}
	me := h.gameWorld.SessionPlayer(sess)
	if me == nil || me.CharServerID != charID || me.HardcoreBound() {
		return
	}
	withItems(sess, func() {
		for _, id := range h.presents(me) {
			if !h.take(sess, me, id) {
				SendColoredChat(sess, presentHeldLine, 255, 255, 0)
				return
			}
			SendColoredChat(sess, presentLine, 255, 255, 0)
			log.Printf("MailAttach: %s's client takes no attachments: the Dev Team's gram %d taken for them", me.Name, id)
		}
	})
}

// presents is the grams in me's box from the Dev Team that carry something.
func (h *MailHandler) presents(me *entity.Player) []uint32 {
	h.mu.Lock()
	defer h.mu.Unlock()
	var ids []uint32
	for _, g := range h.boxes[strings.ToLower(me.Name)] {
		if g.from == devTeamSender && len(g.atts) > 0 && (g.ownerID == 0 || g.ownerID == me.CharServerID) {
			ids = append(ids, g.id)
		}
	}
	return ids
}
