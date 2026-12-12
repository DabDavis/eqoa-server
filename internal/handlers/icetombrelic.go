package handlers

import (
	"log"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

func (h *EquipHandler) claimIcetombRelic(sess *session.Session, p *entity.Player, npc *entity.NPC) bool {
	claim, line, handled := h.gameWorld.ClaimIcetombChest(sess, npc.ServerID)
	if !handled {
		return false
	}
	if claim.Pattern == 0 && !claim.Manual {
		SendClientMessage(sess, line)
		return true
	}
	installed := false
	defer func() {
		if !installed {
			h.gameWorld.FinishIcetombClaim(claim, 0)
		}
	}()
	if trade := keepTrades.Load(); trade != nil && trade.trading(sess) {
		SendClientMessage(sess, "Close the trade window before claiming the relic sword.")
		return true
	}
	db := h.charHandler.store.DB()
	patternID := claim.Pattern
	wearSlot := wearEitherHand
	if claim.Manual {
		wearSlot = wearTwoHand
		if err := db.QueryRow("SELECT CASE WHEN count(*)=1 THEN min(patternid) END FROM itempattern WHERE itemname=?",
			claim.Item.Name).Scan(&patternID); err != nil {
			log.Printf("Icetomb: relic pattern %q: %v", claim.Item.Name, err)
			SendClientMessage(sess, "The relic sword is unavailable.")
			return true
		}
	}
	pattern, err := database.NewItemPatternStore(db).GetItemPattern(patternID)
	if err != nil || pattern == nil || claim.Manual && uint32(pattern.Model) != uint32(claim.Item.Model) || pattern.Rent != 0 || pattern.Trade != 1 ||
		pattern.EquipSlot != wearSlot || pattern.WeaponDamage <= 0 || pattern.MaxStack > 1 ||
		!mayWear(sess, p, pattern) {
		log.Printf("Icetomb: invalid relic item pattern %d: %v", patternID, err)
		SendClientMessage(sess, "The relic sword cannot be equipped.")
		return true
	}
	l := sessionInvList(sess)
	if l == nil || l.wouldAdd(pattern.PatternID, 1, 1) == 0 || l.loreRoom(pattern, 1) == 0 {
		SendClientMessage(sess, "Make room in your inventory before claiming the relic sword.")
		return true
	}
	issue := db.EquipIcetombRelic
	if claim.Manual {
		issue = db.GiveIcetombRelic
	}
	item, err := issue(p.CharServerID, *pattern)
	if err != nil {
		log.Printf("Icetomb: could not equip relic for %d: %v", p.CharServerID, err)
		SendClientMessage(sess, "The relic sword is still in the chest. Try again.")
		return true
	}
	if !claim.Manual {
		h.wornChanged(sess, p, p.CharServerID)
	}
	if !h.gameWorld.FinishIcetombClaim(claim, item) {
		if _, err := db.ReturnIcetombRelic(p.CharServerID, item); err != nil {
			log.Printf("Icetomb: could not return invalidated relic %d: %v", item, err)
		}
		h.showIcetombEquipment(sess, p.CharServerID)
		return true
	}
	installed = true
	h.showIcetombEquipment(sess, p.CharServerID)
	if claim.Manual {
		SendClientMessage(sess, "Equip the relic sword from your inventory and strike the ice with it.")
		return true
	}
	SendClientMessage(sess, "Run the relic sword to the boss and strike the ice shield with it!")
	return true
}

func (h *EquipHandler) returnIcetombRelic(sess *session.Session, char uint32, item int) bool {
	var ok bool
	withItems(sess, func() {
		changed, err := h.charHandler.store.DB().ReturnIcetombRelic(char, item)
		if err != nil {
			log.Printf("Icetomb: could not return relic %d for %d: %v", item, char, err)
			return
		}
		if changed && sess != nil {
			h.showIcetombEquipment(sess, char)
		}
		ok = true
	})
	return ok
}

func (h *EquipHandler) showIcetombEquipment(sess *session.Session, char uint32) {
	p := h.gameWorld.SessionPlayer(sess)
	if p == nil || p.CharServerID != char {
		return
	}
	h.wornChanged(sess, p, char)
	if snap, ok := h.gameWorld.PlayerSnapshot(p.ServerID); ok && !snap.IsDead() {
		h.charHandler.queueMemoryDump(sess, &snap)
	}
}
