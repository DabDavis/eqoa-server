package handlers

import (
	"log"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// The vampires' trainers have nothing but insults for the living (the owner,
// 2026-12-29: "have them insult all players as filthy daywalkers if a player
// talks to them that isnt vampire"). An NPC with rows of its own name in
// npcdialog of use mortal says one of them to any player who is no vampire, a
// GM's character too, and does none of its business: no quest, menu or other
// line. A vampire never hears one. Which NPCs, and the words, are the rows'.

// snubsMortal reports whether npc has only an insult for the player, and says it.
func (h *InteractHandler) snubsMortal(sess *session.Session, player *entity.Player, npc *entity.NPC) bool {
	if h.gameWorld == nil || h.dialogLines == nil {
		return false
	}
	lines, err := h.dialogLines()
	if err != nil {
		log.Printf("Interact: npcdialog: %v", err)
		return false
	}
	key := lineKey(player, npc)
	h.lastMu.Lock()
	last := h.lastLine[key]
	h.lastMu.Unlock()
	speaker, line, id, ok := h.gameWorld.MortalLine(player, npc, lines, last)
	if !ok {
		return false
	}
	h.sayLine(sess, player, key, speaker, line, id)
	return true
}

// The vampires' grocer sells its food and drink to the living alone (the
// owner, 2026-12-29: "add vendor food and drink to the grocer, only non
// vampires can buy it"): a merchant with a row of its own name of use nofood
// says it in red to a vampire who would buy a meal or a drink, and keeps the
// item. Its other wares, a sale to it and what a vampire buys back of its own
// are as at any merchant.

// noFoodFor reports whether npc will not sell p, a meal or a drink, to the
// player, and says so when it will not.
func (h *NPCWindowHandler) noFoodFor(sess *session.Session, player *entity.Player, npc *entity.NPC, p *database.ItemPatternRecord) bool {
	if h.gameWorld == nil || h.dialogLines == nil {
		return false
	}
	if _, food := consumableOf(p); !food {
		return false
	}
	lines, err := h.dialogLines()
	if err != nil {
		log.Printf("MerchantBuy: npcdialog: %v", err)
		return false
	}
	speaker, line, ok := h.gameWorld.NoFoodLine(player, npc, lines)
	if !ok {
		return false
	}
	log.Printf("MerchantBuy: %q sells %s, a vampire, no %q", npc.Name, player.Name, p.ItemName)
	SendColoredChat(sess, speaker+": "+line, 255, 63, 63)
	return true
}
