package handlers

import (
	"log"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// itemWear writes the worn items' hit points their wear left (entity's
// ItemWearFunc, entity/durability.go) and tells the client each one (0x0060,
// as the reference server's capture reports wear in combat and the blacksmith's
// repair here does). sess nil: the character has left, the rows alone. The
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
		if key, ok := l.keyOfItem(it.ItemID); ok {
			queueReliable(sess, protocol.OpcodeAdjustItemHP, adjustItemHPPayload(key, it.HP))
		}
	}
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
