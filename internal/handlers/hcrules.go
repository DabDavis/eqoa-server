package handlers

import (
	"errors"
	"fmt"
	"log"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// hcrules.go — what a Hardcore character may not use (the owner, 2026-11-18:
// "so HC players aren't helped (can't be power-levelled, can't have high levels
// kill quest mobs for them)", "hardcore chars cant use the teleporter", "cant
// hire mercs either", "cant use the auction house either or trade at all even
// with other HC players"). Where world.hardcore is on, a Hardcore character
// (entity.Player.HardcoreBound):
//
//   - trades with no one, Hardcore or not, either way (trade.go: the ask
//     refused, both told);
//   - at the auction house only looks, and buys (a bid or a buyout) crafting
//     materials that are not rare (database CommonMaterial), out of and into
//     its own bank (jibrish, 2026-11-29; until then it used no part of it, as
//     the owner's words above say): it lists nothing. A fallen one, still
//     connected for a moment after its death, uses no part of it (auction.go's
//     Handle);
//   - never shares the account bank: its bank is its own, rows and tunar
//     (database/accountbank.go's hcBankSplit, turned on here);
//   - uses no mail (the owner, 2026-11-19: "[HC] can't use mail"; mail.go,
//     mailattach.go): it sends no gram, text or parcel, a gram to it is
//     refused at the send, and it takes nothing from one it held from before;
//   - is not carried by the server's own conveniences: the Teleporter, the
//     Summoning Portal (opening one, being called through one, a portal's trip
//     to Freeport), the Rock of Freeport, the players' homes (the Real Estate
//     Listings board and /home), the account pages' teleport; nor is it given
//     levels or mastery points by Dabrish. The game's own travel stays: the
//     coaches, the waysenders' routes, the gate and port spells, Return Home
//     and /stuck (home as Return Home sends it), the orbs, a raid's portals and
//     the portals GMs mark where the live game had teleporters;
//   - hires no mercenary (entity.HireMercAt, RestoreMerc: refused; one it had
//     is not brought back at its login).
//
// The words are ours.

func init() {
	database.SetHardcoreBankCheck(entity.HardcoreOn)
}

// The refusals' words (ours).
const (
	hcNoTradeWords       = "A Hardcore adventurer trades with no one."
	hcNoTradeThemWords   = "%s is a Hardcore adventurer and trades with no one."
	hcFallenAuctionWords = "The fallen cannot use the auction house."
	hcNoSellWords        = "A Hardcore adventurer sells nothing at the auction house."
	hcMaterialsWords     = "A Hardcore adventurer may buy only crafting materials here, and no rare ones."
	hcTeleporterWords    = "The Teleporter will not carry a Hardcore adventurer."
	hcPortalWords        = "No portal carries a Hardcore adventurer."
	hcPortalTargetWords  = "%s is a Hardcore adventurer: no portal carries them."
	hcRockWords          = "The Rock of Freeport will not carry a Hardcore adventurer."
	hcHomesWords         = "A Hardcore adventurer makes no home here: the road is their home."
	hcDabrishWords       = "I keep no ledger for a Hardcore adventurer. Every level you earn yourself."
	hcArchivistWords     = "I copy no scrolls for a Hardcore adventurer: every spell you learn, you find yourself."
	hcMercLiaisonWords   = "I hire no one out to a Hardcore adventurer: you fight without mercenaries."
	hcWebTeleportRefusal = "a Hardcore character cannot be teleported from here"
)

// hardcoreNoTrade reports a trade asked of or by a Hardcore character, refused:
// the asker told.
func hardcoreNoTrade(sess *session.Session, me, them *entity.Player) bool {
	switch {
	case me.HardcoreBound():
		SendErrorMessage(sess, hcNoTradeWords)
	case them.HardcoreBound():
		SendErrorMessage(sess, fmt.Sprintf(hcNoTradeThemWords, them.Name))
	default:
		return false
	}
	log.Printf("Hardcore: a trade of %s with %s refused", me.Name, them.Name)
	return true
}

// hardcoreNoAuction reports an auction request of a Hardcore character
// refused and told: any of a fallen one's, a living one's listing (sub-op 5).
// What it may bid on is hardcoreMayBuy's.
func hardcoreNoAuction(sess *session.Session, p *entity.Player, sub byte) bool {
	switch {
	case !p.HardcoreBound():
		return false
	case p.Fallen:
		auctionLine(sess, hcFallenAuctionWords)
	case sub == 5:
		auctionLine(sess, hcNoSellWords)
	default:
		return false
	}
	return true
}

// hardcoreMayBuy reports whether p may bid on the lot or buy it: anyone but a
// Hardcore character, which may only where the lot is of a crafting material
// that is not rare. A lot or recipes that cannot be read are refused.
func (a *AuctionHouse) hardcoreMayBuy(p *entity.Player, lot int) bool {
	if !p.HardcoreBound() {
		return true
	}
	lots, err := a.db.AuctionLotsByID([]int{lot})
	if err != nil || len(lots) == 0 {
		log.Printf("Hardcore: %s's bid on lot %d refused: not read (%v)", p.Name, lot, err)
		return false
	}
	recipes, err := a.db.CraftRecipes()
	if err != nil {
		log.Printf("Hardcore: %s's bid on lot %d refused: the recipes: %v", p.Name, lot, err)
		return false
	}
	return recipes.CommonMaterial(lots[0].Item.Pattern.PatternID)
}

// hcSay says a refusal in red.
func hcSay(sess *session.Session, line string) { SendErrorMessage(sess, line) }

// HardcoreWebTeleport refuses the account pages' teleport of a Hardcore
// character (on a shard with world.hardcore); nil for any other.
func HardcoreWebTeleport(db *database.SQLiteDB, serverID uint32) error {
	if db == nil || !entity.HardcoreOn() {
		return nil
	}
	st, err := db.HardcoreOf(serverID)
	if err != nil || !st.Hardcore {
		return nil
	}
	return errors.New(hcWebTeleportRefusal)
}
