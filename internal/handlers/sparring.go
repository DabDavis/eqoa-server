package handlers

import (
	"fmt"
	"log"
	"strings"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// A sparring dummy's menu (entity/sparring.go; F3 20261025-174503): talked
// to, it asks the level to spar at, then the element to strike with; the
// player then strikes it to begin, as any dummy. The levels are more than
// CLIENT's box of six holds: there they come five a box and "More...", the
// last box's going back to the first (enchantPage), and in one box on a
// client that shows them all (dialogRoom).

const (
	sparAskLevel   = "Spar with me at what level?"
	sparAskElement = "And with what shall I strike you?"
)

// askSparLevel opens the dummy's first question.
func (h *InteractHandler) askSparLevel(sess *session.Session, player *entity.Player, npc *entity.NPC) {
	forgetDialogs(player)
	h.askSparPage(sess, player, npc.ServerID, 0)
}

// sparLevelAnswers are the levels as the menu names them.
func sparLevelAnswers() []string {
	answers := make([]string, len(entity.SparLevels))
	for i, l := range entity.SparLevels {
		answers[i] = fmt.Sprintf("Level %d", l)
	}
	return answers
}

// askSparPage asks the level with the page'th box of them.
func (h *InteractHandler) askSparPage(sess *session.Session, player *entity.Player, npc entity.EntityID, page int) {
	player.PendingSpar = entity.SparPick{NPC: npc, Asked: 1, Page: page}
	shown, _, _ := enchantPage(sparLevelAnswers(), page, dialogRoom(sess))
	h.sendOptionBox(sess, sparAskLevel, shown)
}

// answerSpar takes an answer: "More..." asks the next levels, a level asks
// the element, an element sets the dummy (refused while it spars with
// someone else).
func (h *InteractHandler) answerSpar(sess *session.Session, player *entity.Player, option byte) {
	pick := player.PendingSpar
	player.PendingSpar = entity.SparPick{}
	switch pick.Asked {
	case 1:
		shown, first, paged := enchantPage(sparLevelAnswers(), pick.Page, dialogRoom(sess))
		if int(option) >= len(shown) {
			return
		}
		if paged && int(option) == len(shown)-1 {
			h.askSparPage(sess, player, pick.NPC, pick.Page+1)
			return
		}
		player.PendingSpar = entity.SparPick{NPC: pick.NPC, Asked: 2, Level: first + int(option)}
		options := make([]string, len(entity.SparElements))
		for i, e := range entity.SparElements {
			options[i] = e.Name
		}
		h.sendOptionBox(sess, sparAskElement, options)
	case 2:
		if int(option) >= len(entity.SparElements) {
			return
		}
		name, busy, ok := h.gameWorld.SetSparring(pick.NPC, player.ServerID, pick.Level, int(option))
		switch {
		case ok:
			sess.Queue().AddWithSequence(buildClientMessage(fmt.Sprintf("%s: Level %d, %s. Strike me when you are ready.",
				name, entity.SparLevels[pick.Level], strings.ToLower(entity.SparElements[option].Name))))
		case busy != "":
			sess.Queue().AddWithSequence(buildClientMessage(fmt.Sprintf("%s: I am sparring with %s.", name, busy)))
		default:
			log.Printf("Sparring: %s's pick for NPC %d was refused", player.Name, pick.NPC)
		}
	}
}
