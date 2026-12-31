package handlers

import (
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// petitioncmd.go: /petition (or #petition), the typed way to a GM for what is no
// bug (the GM Jibrish, 2026-12-21: "Player issues, help requests as the
// categories"). Support's form offers the same two (support.go csCategories).
//
//   - /petition player <name> <what happened>: Player Issue / Sent from chat.
//     Beside the server's view every petition has (petitionview.go: place,
//     target, the chat the filer was shown lately), the GMs get who the name is:
//     account, whether and where in the world, and what mutes or suspension hold.
//   - /petition help <what you need>, or any other words: Help Request / Sent
//     from chat.
//
// A mute or a GM's Silence does not stop one.

const (
	playerIssueCategory = database.PlayerIssueCategory
	helpCategory        = database.HelpRequestCategory

	playerIssueChatSubcategory = 32
	helpChatSubcategory        = 41
)

const petitionUsage = "/petition player <name> <what happened> reports a player; /petition help <what you need> asks a GM for help (or #petition). " + ticketAINotice + " A GM answers in Support's inbox (start menu)."

// viewReported is the player a Player Issue names, as the server knew it when
// it was filed. Found false: no character has the name.
type viewReported struct {
	Name      string   `json:"name"`
	Found     bool     `json:"found"`
	AccountID int      `json:"accountid,omitempty"`
	Online    bool     `json:"online"`
	World     int      `json:"world"`
	X         float32  `json:"x"`
	Y         float32  `json:"y"`
	Z         float32  `json:"z"`
	Holds     []string `json:"holds,omitempty"` // its mutes and suspension
}

// reported looks up the player a petition names.
func (h *ChatHandler) reported(name string) *viewReported {
	acct, shown, ok := h.muteSubject(name)
	if !ok {
		return &viewReported{Name: name}
	}
	v := &viewReported{Name: shown, Found: true, AccountID: acct, Holds: h.muteHolds(acct, "")}
	if s, held, err := h.suspension(acct); err == nil && held {
		v.Holds = append(v.Holds, "suspended for another "+muteSpan(s.Until.Sub(h.mutes.clock()))+".")
	}
	if p := h.gameWorld.PlayerByName(shown); p != nil && h.gameWorld.IsLivePlayer(p) {
		v.Online, v.World, v.X, v.Y, v.Z = true, int(p.World), p.X, p.Y, p.Z
	}
	return v
}

// petitionCommand is /petition; rest is the line after the word.
func (h *ChatHandler) petitionCommand(sess *session.Session, me *entity.Player, rest string) {
	if h.support == nil || h.support.store == nil {
		SendErrorMessage(sess, "This server keeps no petitions.")
		return
	}
	word, text, _ := strings.Cut(strings.TrimSpace(rest), " ")
	text = strings.TrimSpace(text)
	switch strings.ToLower(word) {
	case "":
		SendClientMessage(sess, petitionUsage)
	case "player":
		name, what, _ := strings.Cut(text, " ")
		if strings.TrimSpace(what) == "" {
			SendClientMessage(sess, petitionUsage)
			return
		}
		about := h.reported(name)
		if h.support.chatFileIn(sess, me, "Player: "+about.Name+"\n"+strings.TrimSpace(what), playerIssueCategory, playerIssueChatSubcategory,
			"/petition player", "petition", func(v *serverView) { v.Reported = about }) && !about.Found {
			SendClientMessage(sess, fmt.Sprintf("No character here is named %q: if it was misspelled, add the name in a reply to the ticket.", name))
		}
	case "help":
		if text == "" {
			SendClientMessage(sess, petitionUsage)
			return
		}
		h.support.chatFileIn(sess, me, text, helpCategory, helpChatSubcategory, "/petition help", "petition", nil)
	default:
		h.support.chatFileIn(sess, me, strings.TrimSpace(rest), helpCategory, helpChatSubcategory, "/petition", "petition", nil)
	}
}

// chatFileIn files text typed after word under cat / sub, with more of the
// server's view set (nil: none), and tells the player its ticket (kind is what
// it is told it is) or why there is none. It reports whether one was filed.
func (h *SupportHandler) chatFileIn(sess *session.Session, me *entity.Player, text string, cat, sub int64, word, kind string,
	more func(v *serverView)) bool {
	p, err := h.fileTicketWith(sess, me, cat, sub, text, "chat", time.Now(), more)
	switch {
	case err == errReportLimit:
		SendErrorMessage(sess, reportLimitText)
	case err != nil:
		log.Printf("Support: %s's %s refused: %v", me.Name, word, err)
		SendErrorMessage(sess, "Your "+kind+" could not be kept: "+refusalText(err))
	default:
		SendColoredChat(sess, fmt.Sprintf("Thank you: your %s is Ticket #%d. %s A GM answers in Support's inbox (start menu).", kind, p.ID, ticketAINotice), 255, 255, 0)
	}
	return err == nil
}
