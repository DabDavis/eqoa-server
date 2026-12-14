package handlers

import (
	"errors"
	"fmt"
	"log"
	"math/bits"
	"strings"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// Reuse the raid dialog's one-time, character-bound counters. There is
// no board entry or alternate route to the Queen's exchange.
type icetombQuestion struct {
	choices  []database.IcetombOffer
	selected *database.IcetombOffer
	confirm  byte // index of the spend button in the box actually shown
	next     int
}

// Match the equipment check, including custom classes that wear their wire
// class's gear. The Queen still lets players upgrade a piece for another class.
func icetombWrongClass(o database.IcetombOffer, class int) bool {
	return o.ResultClassUse != 0 && o.ResultClassUse&(1<<uint(entity.WireClass(class))) == 0
}

func icetombClasses(mask int, compact bool) string {
	if mask == 0 || mask&entity.AllClassesMask == entity.AllClassesMask {
		return "All classes"
	}
	name, sep := entity.ClassName, ", "
	if compact && bits.OnesCount(uint(mask)) > 1 {
		name, sep = entity.ClassShort, "/"
	}
	var names []string
	for id := range bits.Len(uint(mask)) {
		if mask&(1<<id) != 0 {
			names = append(names, name(id))
		}
	}
	if len(names) == 1 {
		return names[0] + " only"
	}
	return strings.Join(names, sep)
}

// The equipment slot alone can't distinguish the three secondary weapons.
// Frostvein Gloves already names its type.
var icetombKinds = map[string]string{
	"Winter's Verdict": "2H axe",
	"Oath in Ice":      "sword",
	"Rimeward":         "shield",
	"Queen's Vigil":    "staff",
	"Rimetalons":       "claws",
}

func icetombChoice(o database.IcetombOffer, class int) string {
	name := o.Name
	_, piece, _ := strings.Cut(name, " ") // Rusty or Uncharged
	if kind := icetombKinds[piece]; kind != "" {
		name += " (" + kind + ")"
	}
	if icetombWrongClass(o, class) {
		name = "! " + name
	}
	return fmt.Sprintf("%s - %s - %d orbs", name, icetombClasses(o.ResultClassUse, true), o.Cost)
}

func icetombPreview(o database.IcetombOffer, class int) (*icetombQuestion, string, []string) {
	q := &icetombQuestion{selected: &o}
	prompt := fmt.Sprintf("%s -> %s (%s)", o.Name, o.Result, icetombClasses(o.ResultClassUse, false))
	spend := fmt.Sprintf("Spend %d Icetomb Orbs for %s", o.Cost, o.Result)
	if icetombWrongClass(o, class) {
		prompt = "Your class can't equip this. " + prompt
		q.confirm = 1
		return q, prompt, []string{"Go back", spend, "Leave"}
	}
	return q, prompt, []string{spend, "Go back", "Leave"}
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
		labels = append(labels, icetombChoice(o, p.Class))
	}
	if end < len(offers) {
		q.next = end
		labels = append(labels, "More pieces")
	}
	prompt := fmt.Sprintf("The Blue Queen: You have %d Icetomb Orbs. Choose a piece to preview. ! means your class can't equip it.", count)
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
		preview, prompt, labels := icetombPreview(q.choices[option], p.Class)
		askHeroicRaids(sess, p, heroicRaidsAsked{npc: asked.npc, infusion: preview}, prompt, labels)
		return
	}
	if option > 1 {
		return
	}
	if option != q.confirm {
		h.askBlueQueen(sess, p, asked.npc, 0)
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
		SendErrorMessage(sess, "That offer changed. Keep the piece unequipped and speak to the Blue Queen again.")
	case err != nil:
		log.Printf("Icetomb infusion for %d: %v", p.CharServerID, err)
		SendErrorMessage(sess, "The infusion could not be saved.")
	default:
		sendHeroicExchange(sess, p, inv, done)
		SendClientMessage(sess, fmt.Sprintf("You spend %d Icetomb Orbs to upgrade %s to %s.", o.Cost, o.Name, o.Result))
	}
}
