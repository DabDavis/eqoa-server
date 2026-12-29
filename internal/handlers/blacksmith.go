package handlers

import (
	"log"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/economy"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// The blacksmith's repair window [A]: no capture holds one.
//
//	C>S 0x0061  u32 the blacksmith               InteractWithTarget [V]
//	S>C 0x0061  u32 → Msg0061 [V]: idle, +0x22B78 ← it and the window opens
//	C>S 0x0062  u32 key, u32 +0x22B78            Send0062 0x00BCCC70 [V], one item a request
//	S>C 0x0060  u32 key, zz condition → Msg0060 [V]: Find(key), Op0060, sound 1, refresh
//	C>S 0x0063  (empty)                          Send0063 0x00BCCB88 [V]: +0x22B78 ← -1 first
//
// The window shows each item's GetInvItemRepairCost (0x00BCCC00 [V]):
// (int)(value × (1 − condition)). A repair costs that and restores the item
// to its pattern's maximum; 0x0052 then carries the purse. The request has no
// pending flag, so a refused repair needs no answer. The reference server's 0x0060 also
// reports wear in combat (ps2_main_capture), as itemwear.go's does here. Wear the World
// holds and has not written yet is written first (World.FlushWear), and a worn item
// mended is whole in the World at once (World.SetWornItemHP, entity/durability.go).

// adjustItemHPPayload is 0x0060: an item's condition, by key.
func adjustItemHPPayload(key uint32, hp int) []byte {
	return build(protocol.OpcodeAdjustItemHP, 16, func(w *buffer.Writer) {
		w.WriteUint32(key)
		w.Write7BitEncodedInt64(int64(hp))
	})
}

// blacksmithPayload is 0x0061: the id the client hands back with each repair.
func blacksmithPayload(id uint32) []byte {
	return build(protocol.OpcodeBlackSmithMenu, 8, func(w *buffer.Writer) {
		w.WriteUint32(id)
	})
}

// repairCost is GetInvItemRepairCost.
func repairCost(value, cur, max int) int {
	return int(float32(value) * (1 - itemCondition(cur, max)))
}

// HandleBlacksmithOpen is 0x0061, u32 the blacksmith: answered with the same
// id, which opens the window.
func (h *NPCWindowHandler) HandleBlacksmithOpen(sess *session.Session, msg *protocol.Message) error {
	id, err := buffer.NewReader(msg.Data()).ReadUint32()
	if err != nil {
		return nil
	}
	player, npc, ok := h.windowNPC(sess, id, npcFlagBlacksmith, "Blacksmith")
	if !ok {
		return nil
	}
	// a smith of a people who will not speak to the player (talkrefusal.go)
	if h.windowRefuses(sess, player, npc) {
		return nil
	}
	// a quest's step to do at it is done first (questevents.go: CLIENT
	// never talks to an NPC with a window)
	if questsAtWindow(sess, player, npc) {
		return nil
	}
	queueReliable(sess, protocol.OpcodeBlackSmithMenu, blacksmithPayload(id))
	log.Printf("Blacksmith: %s opened %q", player.Name, npc.Name)
	return nil
}

// HandleRepair is 0x0062: u32 the item's key, u32 the blacksmith.
func (h *NPCWindowHandler) HandleRepair(sess *session.Session, msg *protocol.Message) error {
	r := buffer.NewReader(msg.Data())
	key, e1 := r.ReadUint32()
	id, e2 := r.ReadUint32()
	if e1 != nil || e2 != nil {
		return nil
	}
	player, npc, ok := h.windowNPC(sess, id, npcFlagBlacksmith, "Repair")
	inv := sessionInvList(sess)
	if !ok || h.inv == nil || inv == nil {
		return nil
	}
	rec, found := inv.at(inv.index(key))
	if !found {
		log.Printf("Repair: %s asks for key %d, which the inventory does not hold", player.Name, key)
		return nil
	}
	if h.gameWorld != nil {
		h.gameWorld.FlushWear(player.ServerID) // its wear not yet written, first (entity/durability.go)
	}
	row, err := h.inv.GetCharItem(player.CharServerID, rec.itemID)
	if err != nil {
		log.Printf("Repair: %s: %v", player.Name, err)
		return nil
	}
	p := &row.Pattern
	if p.MaxHP <= 0 || row.RemainHP >= p.MaxHP {
		return nil // nothing to mend
	}
	cost := repairCost(p.ItemCost, row.RemainHP, p.MaxHP)
	unlock := lockPurse(player.CharServerID) // purse.go
	purse, paid := changePurse(h.gameWorld, player, -cost)
	if !paid {
		unlock()
		log.Printf("Repair: %s cannot afford %q (%d > %d)", player.Name, p.ItemName, cost, purse)
		SendColoredChat(sess, cantAffordLine, 255, 63, 63) // the merchant's line (ours here, not filmed)
		return nil
	}
	if err = h.inv.SetItemRemainHP(player.CharServerID, rec.itemID, p.MaxHP); err != nil {
		changePurse(h.gameWorld, player, cost)
	} else {
		savePurseLocked(h.inv, h.gameWorld, player)
	}
	unlock()
	if err != nil {
		log.Printf("Repair: %s: %v", player.Name, err)
		return nil
	}
	if h.gameWorld != nil {
		h.gameWorld.SetWornItemHP(player.ServerID, rec.itemID, p.MaxHP) // worn: whole again, its stats with it
	}
	economy.Spent(economy.Repair, player.CharServerID, player.Name, cost)
	queueReliable(sess, protocol.OpcodeAdjustItemHP, adjustItemHPPayload(key, p.MaxHP))
	inv.noteItemHP(rec.itemID, p.MaxHP) // whole again: wear tells it at the X anew (itemwear.go)
	sendPurse(sess, h.gameWorld, player)
	log.Printf("Repair: %q mended %s's %q (%d/%d) for %d", npc.Name, player.Name, p.ItemName, row.RemainHP, p.MaxHP, cost)
	return nil
}

// HandleBlacksmithClose is 0x0063: the client has closed the window itself;
// a genie's forge ends with it (genie.go).
func (h *NPCWindowHandler) HandleBlacksmithClose(sess *session.Session, msg *protocol.Message) error {
	if h.genie != nil && h.genie.gw != nil {
		h.genie.gw.EndGenieWindow(sess, entity.GenieSmith, h.genie.now())
	}
	return nil
}
