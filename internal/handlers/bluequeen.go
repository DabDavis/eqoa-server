package handlers

import (
	"errors"
	"fmt"
	"log"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// Reuse the raid dialog's one-time, character-bound counters. There is
// no board entry or alternate route to the Queen's exchange.
type icetombQuestion struct {
	choices  []database.IcetombOffer
	selected *database.IcetombOffer
	next     int
}

func (h *InteractHandler) blueQueenTalk(sess *session.Session, p *entity.Player, npc *entity.NPC) bool {
	if npc == nil || npc.Name != entity.BlueQueenName || uint32(npc.ModelID) != entity.BlueQueenModel {
		return false
	}
	forgetDialogs(p)
	if h.gameWorld == nil || !h.gameWorld.NearBlueQueen(p, npc.ServerID, entity.InteractRange) {
		SendErrorMessage(sess, talkOutOfReachLine)
		return true
	}
	h.askBlueQueen(sess, p, npc.ServerID, 0)
	return true
}

func (h *InteractHandler) askBlueQueen(sess *session.Session, p *entity.Player, id entity.EntityID, page int) {
	if h.heroicMarkInventory == nil || p.Reliving() {
		return
	}
	offers, count, err := h.heroicMarkInventory.IcetombOffers(p.CharServerID)
	if err != nil {
		log.Printf("Icetomb infusion offers: %v", err)
		SendErrorMessage(sess, "The Blue Queen cannot restore equipment right now.")
		return
	}
	if len(offers) == 0 {
		SendClientMessage(sess, "The Blue Queen: Bring me a Rusty piece and 2 Icetomb Orbs, or an Uncharged piece and 6 orbs. Unequip it first.")
		return
	}
	if page >= len(offers) {
		page = 0
	}
	end := min(page+4, len(offers))
	q := &icetombQuestion{choices: offers[page:end]}
	var labels []string
	for _, o := range q.choices {
		labels = append(labels, fmt.Sprintf("%s (%d orbs)", o.Name, o.Cost))
	}
	if end < len(offers) {
		q.next = end
		labels = append(labels, "More pieces")
	}
	prompt := fmt.Sprintf("The Blue Queen: You carry %d Icetomb Orbs. Which piece shall I restore?", count)
	askHeroicRaids(sess, p, heroicRaidsAsked{npc: id, infusion: q}, prompt, append(labels, "Leave"))
}

func (h *InteractHandler) answerBlueQueen(sess *session.Session, p *entity.Player, asked heroicRaidsAsked, option byte) {
	if !h.gameWorld.NearBlueQueen(p, asked.npc, heroicRaidsReach) {
		SendErrorMessage(sess, "Return to the Blue Queen to infuse your gear.")
		return
	}
	inv := sessionInvList(sess)
	if inv == nil || h.heroicMarkInventory == nil || p.Reliving() {
		return
	}
	q := asked.infusion
	if q.selected == nil {
		if q.next > 0 && int(option) == len(q.choices) {
			h.askBlueQueen(sess, p, asked.npc, q.next)
			return
		}
		if int(option) >= len(q.choices) {
			return
		}
		o := q.choices[option]
		prompt := fmt.Sprintf("Spend %d Icetomb Orbs to turn %s into %s?", o.Cost, o.Name, o.Result)
		askHeroicRaids(sess, p, heroicRaidsAsked{npc: asked.npc, infusion: &icetombQuestion{selected: &o}},
			prompt, []string{"Infuse this piece", "Go back", "Leave"})
		return
	}
	if option == 1 {
		h.askBlueQueen(sess, p, asked.npc, 0)
		return
	}
	if option != 0 {
		return
	}
	if trade := keepTrades.Load(); trade != nil && trade.trading(sess) {
		SendErrorMessage(sess, "Close the trade window first.")
		return
	}
	o := *q.selected
	if inv.loreHeld(o.To) {
		SendErrorMessage(sess, fmt.Sprintf(loreLine, o.Result))
		return
	}
	if inv.indexOfItem(o.ItemID) < 0 {
		SendErrorMessage(sess, "Keep the piece in your pack.")
		return
	}
	done, err := h.heroicMarkInventory.InfuseIcetomb(p.CharServerID, o)
	switch {
	case errors.Is(err, database.ErrIcetombShort):
		SendErrorMessage(sess, fmt.Sprintf("You need %d Icetomb Orbs in your pack.", o.Cost))
	case errors.Is(err, database.ErrIcetombLore):
		SendErrorMessage(sess, fmt.Sprintf(loreLine, o.Result))
	case errors.Is(err, database.ErrIcetombChanged):
		SendErrorMessage(sess, "Unequip the piece and speak to the Blue Queen again.")
	case err != nil:
		log.Printf("Icetomb infusion for %d: %v", p.CharServerID, err)
		SendErrorMessage(sess, "The infusion could not be saved.")
	default:
		sendHeroicExchange(sess, p, inv, done)
		SendClientMessage(sess, fmt.Sprintf("You spend %d Icetomb Orbs and receive %s.", o.Cost, o.Result))
	}
}
