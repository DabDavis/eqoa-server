package handlers

import (
	"log"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// itemWear writes the worn items' hit points their wear left (entity's
// ItemWearFunc, entity/durability.go) and tells the client one that crossed
// the X (0x0060, as the reference server's capture reports wear in combat and
// the blacksmith's repair here does). CLIENT's Msg0060 plays sound 1 (the
// repair's) on each, so telling every wear played it on every hit taken, four
// times on a quad (Live petition 6002; jib board #1401, jibrish 2026-12-10:
// "send 0x0060 only when the item reaches the X ... plus repairs"): the client
// is told when an item goes under the X (entity.ItemXd, CLIENT's mark below a
// quarter of its most), or its most is not known; the rows take every wear. A
// repair tells its own (blacksmith.go). sess nil: the character has left, the
// rows alone. The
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

// tellItemHP is the key to tell the client the item's hit points under, and
// whether to: it has gone under the X (or back over it) since its client was
// last told, or its most is not known. A record never told (AddItem's) is taken
// as not X'd. Notes them told.
func (l *invList) tellItemHP(itemID, hp, max int) (uint32, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.recs {
		r := &l.recs[i]
		if r.itemID != itemID {
			continue
		}
		if max > 0 && (r.hpTold && entity.ItemXd(r.hp, max)) == entity.ItemXd(hp, max) {
			return r.key, false
		}
		r.hp, r.hpTold = hp, true
		return r.key, true
	}
	return 0, false
}

// noteItemHP notes that the client was told the item's hit points (a repair's
// 0x0060), so wear tells it again only once it goes under the X anew.
func (l *invList) noteItemHP(itemID, hp int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.recs {
		if l.recs[i].itemID == itemID {
			l.recs[i].hp, l.recs[i].hpTold = hp, true
			return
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
