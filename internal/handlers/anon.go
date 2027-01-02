package handlers

import (
	"log"
	"strings"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// anon.go: /anon, everyone's (Jibrish, 2027-01-02): a player's gear is kept
// from /inspect and its place from the buddy lists (entity/anon.go). "/anon"
// turns it on or off in turn, "/anon on" and "/anon off" say which. The same
// with "#", and a PS2's "/t anon" (chat.go). Kept over a logout and a restart.

const anonWord = "anon"

// The lines it answers with.
const (
	anonOnLine  = "You are now anonymous: no one can inspect you, and buddy lists show ANONYMOUS for your location. /anon again turns it off."
	anonOffLine = "You are no longer anonymous."
	anonUsage   = "Usage: /anon, /anon on or /anon off (on a PS2 /t anon)."
	anonFailed  = "That could not be changed just now: try again."
)

// anonLine reads a typed line's word and rest as /anon.
func anonLine(word, rest string) (arg string, ok bool) {
	if strings.EqualFold(word, "/"+anonWord) || strings.EqualFold(word, "#"+anonWord) {
		return strings.ToLower(strings.TrimSpace(rest)), true
	}
	return "", false
}

// anonTellWords is whether a PS2's "/t anon <body>" is /anon; any other body is
// a tell to someone of that name.
func anonTellWords(body string) bool {
	switch strings.ToLower(strings.TrimSpace(body)) {
	case "", "on", "off":
		return true
	}
	return false
}

// anonCommand is /anon.
func (h *ChatHandler) anonCommand(sess *session.Session, player *entity.Player, arg string) {
	if player == nil || h.gameWorld == nil {
		return
	}
	var on bool
	switch arg {
	case "":
		on = !h.gameWorld.Anon(player)
	case "on":
		on = true
	case "off":
	default:
		SendErrorMessage(sess, anonUsage)
		return
	}
	if err := h.gameWorld.SetAnon(sess, on); err != nil {
		log.Printf("Anon: '%s' not kept: %v", player.Name, err)
		SendErrorMessage(sess, anonFailed)
		return
	}
	line := anonOffLine
	if on {
		line = anonOnLine
	}
	SendColoredChat(sess, line, 255, 255, 0)
}
