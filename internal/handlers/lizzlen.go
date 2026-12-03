package handlers

import (
	"fmt"
	"log"
	"strings"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// lizzlen.go — Master Lizzlen, the Plane of Sky's recharger (a player's petition 1985,
// 2026-11-13: "Master Lizzlen in plane of sky is supposed to be the npc that will allow you to
// recharge clicky items such as the Ring of Speed and other clicky style POS drops").
//
// A talk to him restores, free, the charges of every item with a use of charges (itemeffect.charges,
// a record that stacks no more than one: InventoryStore.ItemCharges) that the player carries in its
// pack, not worn, short of its full count (but one whose line says "No Recharge", the Toy
// Shoppe's Puppet Strings: neverRecharged): its remaincharge set to the full count, and the client
// told by the item taken off its list and given again with them (0x003C, 0x003B: CLIENT has no
// message that sets an item's charges; the item comes back at the end of the pack, as an exchange
// at Dabrish's does). A worn one is named and left: taken off, it is recharged at the next talk.
// Nothing short: he says so.

// LizzlenName is the recharger's name.
const LizzlenName = "Master Lizzlen"

// lizzlenSay is a line of his in the dialog box.
func lizzlenSay(sess *session.Session, line string) {
	for _, part := range splitSay(LizzlenName+": "+line, questBoxChars) {
		SendDialogueBox(sess, 0, part)
	}
}

// rechargeStore is what the recharge reads and writes (database.InventoryStore).
type rechargeStore interface {
	GetCharacterItems(serverID uint32) ([]database.CharInventoryEntry, error)
	ItemCharges(patternID int) int
	SetItemCharges(serverID uint32, itemID, charges int) error
	ItemEffect(patternID int) (database.ItemEffectRow, bool, error)
}

// neverRecharged reports an item whose use's line says "No Recharge" (the Toy Shoppe's
// Puppet Strings: the owner, 2026-11-17, "the charm has 10 charges then disappears"):
// Lizzlen leaves it, unsaid, so its last charge takes it for good.
func neverRecharged(inv rechargeStore, patternID int) bool {
	r, ok, err := inv.ItemEffect(patternID)
	if err != nil || !ok {
		return false
	}
	d := entity.ParseSpell(r.Line, "")
	return d.NoRecharge
}

// lizzlenTalk is a talk to npc: the recharge when npc is Master Lizzlen, else false.
func (h *InteractHandler) lizzlenTalk(sess *session.Session, p *entity.Player, npc *entity.NPC) bool {
	if npc == nil || npc.Dead || !strings.EqualFold(strings.TrimSpace(npc.Name), LizzlenName) {
		return false
	}
	if h.recharge == nil {
		lizzlenSay(sess, "My tools are packed away today.")
		return true
	}
	done, worn, err := rechargeItems(sess, p, h.recharge)
	if err != nil {
		log.Printf("Lizzlen: %s's items: %v", p.Name, err)
		lizzlenSay(sess, "Something went wrong at my bench. Try me again.")
		return true
	}
	switch {
	case len(done) > 0:
		lizzlenSay(sess, "There, as good as the day they were made: "+strings.Join(done, ", ")+".")
	case len(worn) == 0:
		lizzlenSay(sess, "Bring me an item whose charges you have used and I will restore them. Carry it in your pack, not worn.")
	}
	if len(worn) > 0 {
		lizzlenSay(sess, "Take off "+strings.Join(worn, ", ")+" and talk to me again: I cannot work on what you wear.")
	}
	return true
}

// rechargeItems restores the charges of p's pack items short of them (the file's doc): the names
// recharged (with their counts) and the worn ones left.
func rechargeItems(sess *session.Session, p *entity.Player, inv rechargeStore) (done, worn []string, err error) {
	rows, err := inv.GetCharacterItems(p.CharServerID)
	if err != nil {
		return nil, nil, err
	}
	l := sessionInvList(sess)
	for _, r := range rows {
		if r.Location != database.LocPack || r.Pattern.MaxStack >= 2 {
			continue
		}
		full := inv.ItemCharges(r.Pattern.PatternID)
		if full <= 0 || r.Charges >= full || neverRecharged(inv, r.Pattern.PatternID) {
			continue
		}
		name := r.Pattern.ItemName
		if r.EquipLoc >= 0 {
			worn = append(worn, name)
			continue
		}
		ok, err := rechargeRow(sess, p, inv, l, r, full)
		if err != nil {
			return done, worn, err
		}
		if !ok {
			continue // not in the client's list: nothing to tell it by
		}
		done = append(done, fmt.Sprintf("%s (%d charges)", name, full))
		log.Printf("Lizzlen: %s's %q (row %d) recharged %d -> %d", p.Name, name, r.ItemID, r.Charges, full)
	}
	return done, worn, nil
}

// rechargeRow sets one pack item's charges to full and tells the client, as an exchange does: the
// item taken off its list and given again with them (CLIENT has no message that sets an item's
// charges). False, with nothing changed, when the item is not in the client's list.
func rechargeRow(sess *session.Session, p *entity.Player, inv rechargeStore, l *invList, r database.CharInventoryEntry,
	full int) (bool, error) {
	at := -1
	if l != nil {
		at = l.indexOfItem(r.ItemID)
	}
	if at < 0 {
		return false, nil
	}
	if err := inv.SetItemCharges(p.CharServerID, r.ItemID, full); err != nil {
		return false, err
	}
	if l.took(at, 1) {
		queueReliable(sess, protocol.OpcodeRemoveInvItem, removeInvItemPayload(at, 0, 1))
	}
	rec := wireRecord(r)
	rec.StackLeft, rec.Charges = 1, full
	if key, took := l.add(r.ItemID, r.Pattern.PatternID, 1, r.Pattern.MaxStack); took > 0 {
		queueReliable(sess, protocol.OpcodeAddInvItem, addInvItemPayload(&rec, key, readsCapes(sess)))
	}
	return true, nil
}

// refillHeld is a spell's summon of a LORE item of charges that p already carries in its pack, not
// worn (the Returning Stone's Alchemist's Returning Potion; the owner, 2026-12-03: "This refills to 3
// when the alc uses the stone"): that copy's charges set back to full, as Lizzlen's are, in place of
// the second copy its lore would refuse. True when such a copy was found (one full already is left
// as it is); false lets the summon give as ever.
func refillHeld(sess *session.Session, p *entity.Player, inv rechargeStore, pattern database.ItemPatternRecord) (bool, error) {
	if pattern.Lore == 0 || pattern.MaxStack >= 2 {
		return false, nil
	}
	full := inv.ItemCharges(pattern.PatternID)
	if full <= 0 {
		return false, nil
	}
	rows, err := inv.GetCharacterItems(p.CharServerID)
	if err != nil {
		return false, err
	}
	for _, r := range rows {
		if r.Pattern.PatternID != pattern.PatternID || r.Location != database.LocPack || r.EquipLoc >= 0 {
			continue
		}
		if r.Charges >= full {
			return true, nil
		}
		ok, err := rechargeRow(sess, p, inv, sessionInvList(sess), r, full)
		if err != nil || !ok {
			return false, err
		}
		log.Printf("Summon: %s's %q (row %d) refilled %d -> %d", p.Name, r.Pattern.ItemName, r.ItemID, r.Charges, full)
		return true, nil
	}
	return false, nil
}
