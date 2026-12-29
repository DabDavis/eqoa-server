package handlers

import (
	"log"
	"math"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/economy"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// SendRepairAllOffer offers Repair All at world entry, never to an [OG]
// character (ogaccount.go), who repairs an item at a time as the game does.
// Its client accepts quiet wear by its bug report answer instead
// (bugreport.go), having no offer to answer.
func SendRepairAllOffer(sess *session.Session) {
	if sess.OG() {
		return
	}
	queueReliable(sess, protocol.OpcodeRepairAll, build(protocol.OpcodeRepairAll, 2, nil))
}

func sendRepairQuote(sess *session.Session, smith uint32, count uint32, total uint64) {
	queueReliable(sess, protocol.OpcodeRepairAll, build(protocol.OpcodeRepairAll, 18, func(w *buffer.Writer) {
		w.WriteUint32(smith)
		w.WriteUint32(count)
		w.WriteUint64(total)
	}))
}

func (h *NPCWindowHandler) HandleRepairAll(sess *session.Session, msg *protocol.Message) error {
	data := msg.Data()
	if len(data) == 1 && data[0] == 1 {
		sess.AcceptSilentItemHP()
		return nil
	}
	if len(data) != 4 && len(data) != 12 {
		return nil
	}
	r := buffer.NewReader(data)
	smith, _ := r.ReadUint32()
	// Made [OG] after its offer (madeOG), or kept through a restart: its
	// window still has the bar, and is told it is unavailable.
	if sess.OG() {
		sendRepairQuote(sess, smith, math.MaxUint32, 0)
		return nil
	}
	player, npc, ok := h.windowNPC(sess, smith, npcFlagBlacksmith, "Repair All")
	inv := sessionInvList(sess)
	if !ok || h.inv == nil || inv == nil || h.windowRefuses(sess, player, npc) {
		sendRepairQuote(sess, smith, math.MaxUint32, 0)
		return nil
	}
	// The first Repair All clients read silent 0x0060 but only identify
	// themselves when requesting a quote. Flush pending wear in that mode.
	if len(data) == 4 {
		sess.AcceptSilentItemHP()
	}
	if h.gameWorld != nil {
		h.gameWorld.FlushWear(player.ServerID)
	}
	rows, err := h.inv.GetPackItems(player.CharServerID)
	if err != nil {
		sendRepairQuote(sess, smith, math.MaxUint32, 0)
		return err
	}
	items := rows[:0]
	keys := make([]uint32, 0, len(rows))
	var total uint64
	for _, item := range rows {
		p := item.Pattern
		if p.MaxHP <= 0 || item.RemainHP >= p.MaxHP || (p.EquipSlot == -1 && p.Craft == 0) {
			continue
		}
		key, ok := inv.keyOfItem(item.ItemID)
		if !ok {
			continue
		}
		if len(data) == 4 {
			// Catch up wear saved before the client identified itself.
			inv.sendWear(sess, item.ItemID, item.RemainHP, p.MaxHP, true)
		}
		items = append(items, item)
		keys = append(keys, key)
		total += uint64(max(0, repairCost(p.ItemCost, item.RemainHP, p.MaxHP)))
	}
	count := uint32(len(items))
	if len(data) == 4 || count == 0 {
		sendRepairQuote(sess, smith, count, total)
		return nil
	}
	quoted, _ := r.ReadUint64()
	if quoted != total {
		SendColoredChat(sess, "The repair cost changed. Check the new total.", 255, 63, 63)
		sendRepairQuote(sess, smith, count, total)
		return nil
	}
	unlock := lockPurse(player.CharServerID) // purse.go
	paid := false
	if total <= math.MaxInt {
		_, paid = changePurse(h.gameWorld, player, -int(total))
	}
	if !paid {
		unlock()
		SendColoredChat(sess, cantAffordLine, 255, 63, 63)
		sendRepairQuote(sess, smith, count, total)
		return nil
	}
	if err = h.inv.RepairPackItems(player.CharServerID, items, heldPurse(h.gameWorld, player)); err != nil {
		changePurse(h.gameWorld, player, int(total))
	}
	unlock()
	if err != nil {
		SendColoredChat(sess, "Repair All failed. Try again.", 255, 63, 63)
		sendRepairQuote(sess, smith, count, total)
		return err
	}
	for i, item := range items {
		hp := item.Pattern.MaxHP
		if h.gameWorld != nil {
			h.gameWorld.SetWornItemHP(player.ServerID, item.ItemID, hp)
		}
		inv.noteItemHP(item.ItemID, hp)
		update := adjustItemHPPayload(keys[i], hp)
		if i > 0 {
			update = append(update, 1)
		}
		queueReliable(sess, protocol.OpcodeAdjustItemHP, update)
	}
	economy.Spent(economy.Repair, player.CharServerID, player.Name, int(total))
	sendPurse(sess, h.gameWorld, player)
	sendRepairQuote(sess, smith, 0, 0)
	log.Printf("Repair All: %q mended %d items for %s for %d tunar", npc.Name, count, player.Name, total)
	return nil
}
