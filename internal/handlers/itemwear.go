package handlers

import (
	"log"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// itemWear saves each batch before updating the client. Once it has left
// (nil session), only the rows need updating. Do not take the session's item
// hold here: repairs and equipment changes hold it while waiting on FlushWear.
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
		l.sendWear(sess, it.ItemID, it.HP, it.MaxHP, false)
	}
}

// sendWear keeps the item card and single repair price current. An older
// client sounds every 0x0060, so only send it threshold changes or items with
// unknown maximum HP. A newly added item starts without an X.
func (l *invList) sendWear(sess *session.Session, itemID, hp, max int, fromQuote bool) {
	quiet := sess.SilentItemHP()
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.recs {
		r := &l.recs[i]
		if r.itemID != itemID {
			continue
		}
		// A combat flush may have sent a lower HP since the smith read the
		// pack. A quote must never undo that update or re-arm the warning.
		if r.hpTold && (r.hp == hp || (fromQuote && r.hp > 0 && hp > r.hp)) {
			return
		}
		crossed := !fromQuote && (r.hpTold && entity.ItemXd(r.hp, max)) != entity.ItemXd(hp, max)
		if !quiet && max > 0 && !crossed {
			return
		}
		msg := adjustItemHPPayload(r.key, hp)
		if quiet && !crossed {
			msg = append(msg, 1)
		}
		queueReliable(sess, protocol.OpcodeAdjustItemHP, msg)
		r.hp, r.hpTold = hp, true
		return
	}
}

// noteItemHP remembers a repair so the next drop below a quarter sounds again.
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
