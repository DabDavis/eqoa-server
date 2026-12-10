package handlers

import (
	"log"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// itemWear writes the worn items' hit points their wear left (entity's
// ItemWearFunc, entity/durability.go) and tells the client one whose condition
// crossed a step (0x0060, as the reference server's capture reports wear in
// combat and the blacksmith's repair here does). CLIENT's Msg0060 plays sound 1
// (the repair's) on each, so telling every wear played it on every hit taken,
// four times on a quad (Live petition 6002, Destiny, 2026-12-10: "everytime a
// mob hits me, a sound glitch happens ... its a sound of unequipping an item"):
// the client is told when an item's condition passes a twentieth of its most
// (hpStep; CLIENT's X below a quarter is one of the steps), the rows every wear. sess nil: the character has left, the rows alone. The
// list is not changed, so the session's item hold is not taken: a blacksmith's
// repair and a change of gear, which hold it, wait on these writes
// (World.FlushWear) before they read the rows.
func (h *EquipHandler) itemWear(sess *session.Session, charServerID uint32, items []entity.ItemHP) {
	if h.inventoryStore == nil || len(items) == 0 {
		return
	}
	hp := make(map[int]int, len(items))
	for _, it := range items {
		hp[it.ItemID] = it.HP
	}
	if err := h.inventoryStore.SetItemsRemainHP(charServerID, hp); err != nil {
		log.Printf("Wear: character %d's items: %v", charServerID, err)
		return
	}
	l := sessionInvList(sess)
	if l == nil {
		return
	}
	for _, it := range items {
		if key, ok := l.tellItemHP(it.ItemID, it.HP, it.MaxHP); ok {
			queueReliable(sess, protocol.OpcodeAdjustItemHP, adjustItemHPPayload(key, it.HP))
		}
	}
}

// hpSteps is how many steps an item's condition is told in (itemWear).
const hpSteps = 20

// hpStep is the step of hp hit points of max: 0 below a twentieth, hpSteps whole.
func hpStep(hp, max int) int {
	if hp >= max {
		return hpSteps
	}
	if hp <= 0 {
		return 0
	}
	return hp * hpSteps / max
}

// tellItemHP is the key to tell the client the item's hit points under, and
// whether to: its step has changed since it was last told, or it was never told,
// or its most is not known. Notes them told.
func (l *invList) tellItemHP(itemID, hp, max int) (uint32, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.recs {
		r := &l.recs[i]
		if r.itemID != itemID {
			continue
		}
		if r.hpTold && max > 0 && hpStep(r.hp, max) == hpStep(hp, max) {
			return r.key, false
		}
		r.hp, r.hpTold = hp, true
		return r.key, true
	}
	return 0, false
}

// keyOfItem is the key the client files the record of a row under.
func (l *invList) keyOfItem(itemID int) (uint32, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, r := range l.recs {
		if r.itemID == itemID {
			return r.key, true
		}
	}
	return 0, false
}
