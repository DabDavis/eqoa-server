package handlers

import (
	"fmt"
	"strings"
	"time"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// boardboon.go — a board asks before it gives the towns' boon (entity/boon.go;
// the owner, 2026-12-23, from a player's report: "There's also no warning
// before accepting the buff and no way to get rid of it"). A player with no
// boon on is asked, and a yes gives it; one with a boon on said yes before, so
// its boon is put back to its whole time unasked. An [OG] character is given
// none and told so, unless world.boon_og has the boon for them too. After the
// answer, either way, the board's other offer is asked (boardinvis.go): one box
// at a time. "/boon off" ends the boon, for a client with no buff window to
// click it off in (a PS2's, an [OG] character's). The words are ours.

// boonAsk is a board's boon asked of a character: its box and the board's town.
type boonAsk struct {
	box  uint32
	town string
}

// The boon's words (127 characters a question, 63 an answer).
const (
	boonQuestion = "The %s gives %s for %s of play, wherever you go. Will you take it?"
	boonYes      = "Yes, bless me"
	boonNo       = "No, thank you"
	boonOGLine   = "The Boon is not for [OG] characters."
	boonEndLine  = "To end the Boon early, type /boon off (on a PS2, /t boon off)."
	boonOffLine  = "You end the %s."
	boonNoneLine = "You have no Boon on you."
	boonLeftLine = "The %s is on you: %s for %s more of play."
	boonOGOnLine = "The %s is on you, but gives an [OG] character nothing."
)

// boardBoon is a board's boon for one who talks to it: renewed, asked, or
// refused an [OG] character it is not for. It reports whether a box was sent.
func (h *InteractHandler) boardBoon(sess *session.Session, p *entity.Player, town string) bool {
	rule := h.gameWorld.Boon()
	if !rule.On() || p.IsDead() {
		return false
	}
	if sess.OG() && !h.gameWorld.BoonOG() {
		SendClientMessage(sess, boonOGLine)
		return false
	}
	if _, _, on := h.gameWorld.BoonOn(sess, time.Now()); on {
		h.giveBoardBoon(sess, town)
		return false
	}
	h.boardMu.Lock()
	h.boardSeq++
	id := boardBoxMark | (h.boardSeq & 0xFFFFFF)
	if h.boonAsked == nil {
		h.boonAsked = map[uint32]boonAsk{}
	}
	h.boonAsked[p.CharServerID] = boonAsk{box: id, town: town}
	h.boardMu.Unlock()
	// CLIENT reads '%' as a code: "250% experience" says "250 percent"
	what := strings.ReplaceAll(rule.What(), "%", " percent")
	SendQuestPopupMulti(sess, id, fmt.Sprintf(boonQuestion, entity.BoonName(town), what, entity.SpanWords(rule.Duration)),
		[]string{boonYes, boonNo})
	return true
}

// giveBoardBoon gives the boon and tells its player, a new one with how to end it.
func (h *InteractHandler) giveBoardBoon(sess *session.Session, town string) {
	g, ok := h.gameWorld.GiveBoon(sess, town, time.Now())
	if !ok {
		return
	}
	SendClientMessage(sess, g.Line())
	if g.Replaced == "" {
		SendClientMessage(sess, boonEndLine)
	}
}

// answerBoardBoon is HandleDialogueOption's question for the boon's box: its
// first answer gives the boon, once, and any answer goes on to the board's
// other offer. It reports whether the box was the one asked; an old one is
// left to answerBoardInvis, whose boxes share its mark and its count, and
// does nothing there.
func (h *InteractHandler) answerBoardBoon(sess *session.Session, p *entity.Player, box uint32, option byte) bool {
	h.boardMu.Lock()
	ask, ok := h.boonAsked[p.CharServerID]
	ok = ok && ask.box == box
	if ok {
		delete(h.boonAsked, p.CharServerID)
	}
	h.boardMu.Unlock()
	if !ok || h.gameWorld == nil {
		return false
	}
	if option == 0 {
		h.giveBoardBoon(sess, ask.town)
	}
	h.askBoardInvis(sess, p, true)
	return true
}

// boonLine reads a /boon line: "/boon", "#boon" or a PS2's "/t boon", alone or
// with "off". Any other words after "/t boon" are a tell to a player of that
// name.
func boonLine(line string) (off, ok bool) {
	word, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
	if !strings.EqualFold(word, "/boon") && !strings.EqualFold(word, "#boon") {
		name, body, tell := parseTell(line)
		if !tell || !strings.EqualFold(name, "boon") {
			return false, false
		}
		rest = body
	}
	switch strings.ToLower(strings.TrimSpace(rest)) {
	case "":
		return false, true
	case "off":
		return true, true
	}
	return false, false
}

// boonCommand is /boon: what is on the player and how to end it, or its end.
func (h *ChatHandler) boonCommand(sess *session.Session, off bool) {
	if h.gameWorld == nil {
		return
	}
	if off {
		if name, ok := h.gameWorld.RemoveBoon(sess); ok {
			SendClientMessage(sess, fmt.Sprintf(boonOffLine, name))
		} else {
			SendClientMessage(sess, boonNoneLine)
		}
		return
	}
	name, left, on := h.gameWorld.BoonOn(sess, time.Now())
	switch {
	case !on:
		SendClientMessage(sess, boonNoneLine)
		return
	case sess.OG() && !h.gameWorld.BoonOG():
		SendClientMessage(sess, fmt.Sprintf(boonOGOnLine, name))
	default:
		SendClientMessage(sess, fmt.Sprintf(boonLeftLine, name, h.gameWorld.Boon().What(), entity.SpanWords(left)))
	}
	SendClientMessage(sess, boonEndLine)
}
