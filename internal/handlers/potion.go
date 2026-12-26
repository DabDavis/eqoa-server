package handlers

import (
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// Potions (entity/potion.go; F3 20261025-223151, -223841, -223959): an item
// with a row in itemeffect is used, not worn. The item menu's Use
// (UseItem(i, 0)) or an item quick slot's (UseItem(i, 1)) drinks one; one
// leaves the stack by 0x003C as a used scroll does. A thrown potion is a
// ranged weapon (F3 20261026-014336, a GM: "equips in the range attack slot,
// like a bow, and fires as a range auto attack. Currently its a useable
// potion"): wear 16, a bow's (and the rusty throwing knife's), so every Use
// wears it in the ranged slot and takes the hands off as a bow does, and the
// ranged auto-attack throws it; no Use throws one. Only a thrown potion worn
// nowhere (a GM's) is thrown by Use, at the client's target (0x003E carries
// m_target).
//
// An alchemist's spell gives potions at its landing (summonItem), as a
// merchant's sale gives an item (GiveItemNow, 0x003B), three of a potion
// (a GM: "stacks of 3"); an auto-attack's throw takes one off the worn stack
// (potionThrown).
//
// A potion's line may cost an item and give one (entity's PotionEffect
// Reagent and Summons): "Reagent X xN" is held, carried (reagent.go, as a
// cast's), or the Use is refused in red with nothing used; it is taken with
// the potion (0x003C each), and what "Summon X" names is given after, as a
// spell's summoning gives it. Envar's gems (tools/fix_eqoaemu_places.py):
// each sends its user up one chamber of the Prophet's tower, takes the
// cracked gem the last one left and leaves its own cracked one ("If you do
// not have that cracked version of the gem, you will not be allowed to use
// the gem in the next chamber. Thus people may not simply coth into the
// tower", EQOA-Data's Envaric Ascension guide).

// potionOf is the item's use, if it has one: its itemeffect row, read now, so
// a GM's change counts at the next use.
func (h *EquipHandler) potionOf(p *database.ItemPatternRecord) (entity.PotionEffect, bool) {
	if h.inventoryStore == nil {
		return entity.PotionEffect{}, false
	}
	r, ok, err := h.inventoryStore.ItemEffect(p.PatternID)
	if err != nil {
		log.Printf("Potion: item %d's use: %v", p.PatternID, err)
		return entity.PotionEffect{}, false
	}
	if !ok {
		return entity.PotionEffect{}, false
	}
	return potionFromRow(r, p.ItemName), true
}

func potionFromRow(r database.ItemEffectRow, itemName string) entity.PotionEffect {
	pe := entity.NewPotionEffect(r.PatternID, itemName, r.Line, r.Name, r.Icon, r.Breaks, r.Wear, r.Area)
	pe.SetBody(r.Body)              // the body it shows (entity/illusion.go)
	pe.SetTargetShare(r.TargetLine) // a thrown one's target's own share
	pe.Cooldown = time.Duration(r.Cooldown * float64(time.Second))
	pe.MaxStack = r.MaxStack // a stack's most: what an alchemist merc brews to (entity/mercbrew.go)
	return pe
}

// usesPotion is whether this Use is the potion's use rather than the wear: a
// potion drunk is used from the item menu and a quick slot alike; a thrown
// one is a ranged weapon, worn by every Use (the ranged auto-attack throws
// it), unless it is worn nowhere. interaction (the menu's 0, a quick slot's
// 1) changes nothing, but for a snowball (entity/moogieitems.go; petition
// 2204): CLIENT's ranged auto-attack never swings at a player outside a duel
// or a PvP fight, so a worn one is thrown by Use, at another player targeted
// (atPlayer) from the menu or a quick slot, and at anything from a quick slot
// (the snowball's refusal for no player); from the menu with no other player
// targeted it is worn or taken off, the Equipment list's Equip and Unequip
// being the same 0x003E as the usable list's Use.
func usesPotion(pe *entity.PotionEffect, p *database.ItemPatternRecord, interaction byte, atPlayer bool) bool {
	if pe.Special == entity.PotionSnowball {
		return p.EquipSlot < 0 || interaction == 1 || atPlayer
	}
	return !pe.Thrown() || p.EquipSlot < 0
}

// snowballAtPlayer is whether a Use of the item is a snowball's at another
// player (usesPotion's atPlayer): false for any other item.
// A snowball boss is its mark too (entity/snowboss.go).
func (h *EquipHandler) snowballAtPlayer(sess *session.Session, pe *entity.PotionEffect, target uint32) bool {
	return pe.Special == entity.PotionSnowball && h.gameWorld != nil &&
		(h.gameWorld.TargetsOtherPlayer(sess, target) || h.gameWorld.TargetsSnowBoss(sess, target))
}

// usePotion answers a Use of the potion at list index idx (row): used and one
// taken off the stack (none of a kept heirloom's, neverSpent), or refused with
// a red line and kept. It reports whether it was used.
func (h *EquipHandler) usePotion(sess *session.Session, player *entity.Player, idx int, row *database.CharInventoryEntry, pe entity.PotionEffect, target uint32) bool {
	refuse := func(text string) {
		log.Printf("Potion: %s, %q: %s", player.Name, row.Pattern.ItemName, text)
		SendColoredChat(sess, text, scribeRefusalRGB[0], scribeRefusalRGB[1], scribeRefusalRGB[2])
	}
	if player.Level < row.Pattern.LevelReq {
		refuse(scribeTooLow)
		return false
	}
	if h.gameWorld == nil {
		return false
	}
	// a toy illusion's item (one with an outfit: entity/outfit.go) used while its
	// body is on takes it off, nothing spent and no cooldown begun
	if h.gameWorld.EndItemForm(sess, row.Pattern.PatternID, strings.TrimSpace(row.Pattern.ItemName), time.Now()) {
		return true
	}
	// a vampire drinks no invisibility or speed potion (entity/vampire.go)
	if text := h.gameWorld.VampirePotionRefusal(sess, pe); text != "" {
		refuse(text)
		return false
	}
	// what using it costs (its line's "Reagent X xN": one of Envar's gems,
	// the cracked gem the last one left): held first, taken with it
	var held []database.CharInventoryEntry
	reagent, needs := pe.Reagent()
	if reagent != "" {
		var ok bool
		if held, ok = reagentHeld(h.inventoryStore, sess, player, "Potion", row.Pattern.ItemName, &pe.Def); !ok {
			return false
		}
	}
	if pe.Special == entity.PotionDeputy && pe.Grant == nil {
		pe.Grant = h.grantSpell(pe.SpecialSpell) // the spell a Deputy's Draught lands (entity/moogieitems.go)
	}
	// an item of the Magic tab, no thrown weapon (the magician's Lava Stone):
	// its throw costs no power (entity's PotionEffect.Magic)
	pe.Magic = row.Pattern.AttackType != 10
	used := time.Now()
	refusal, err := h.gameWorld.UsePotion(sess, pe, target, used)
	switch {
	case errors.Is(err, entity.ErrPotionNoPlayer):
		return false
	case err != nil:
		log.Printf("Potion: %s, %q: %v", player.Name, row.Pattern.ItemName, err)
		return false
	case refusal != "":
		refuse(refusal)
		return false
	}
	// training points it gave (entity/potion.go), kept at once with how many of
	// the character's no level gave: before the charge is spent, so a stop
	// between the two leaves the item, never takes it for nothing
	if pe.Def.TrainingPoints() > 0 {
		h.keepTraining(player, row.Pattern.ItemName, used)
	}
	if pe.Cooldown > 0 { // kept over a logout and a restart (database/potioncooldown.go)
		if err := h.inventoryStore.SetPotionCooldown(int(player.CharServerID), row.Pattern.PatternID, used.Add(pe.Cooldown)); err != nil {
			log.Printf("Potion: %s, %q: keeping its cooldown: %v", player.Name, row.Pattern.ItemName, err)
		}
	}
	switch {
	case neverSpent(&row.Pattern) || pe.Def.Unlimited:
		// a kept heirloom (the Heirloom Jar of Breath, jarofbreath.go), or an
		// item whose line says "Unlimited Uses" (the Tester Pro): its use
		// takes nothing
	case row.Charges > 0:
		if err := h.spendCharge(sess, player, idx, row); err != nil {
			log.Printf("Potion: %s, %q: a charge: %v", player.Name, row.Pattern.ItemName, err)
			return false
		}
		if row.Charges <= 1 && pe.Def.Charms() {
			// a charm item's last charge takes it (the Puppet Strings: the
			// owner, 2026-11-17, "the charm has 10 charges then disappears")
			if !pe.IsYellingAtCousins() {
				SendClientMessage(sess, fmt.Sprintf(charmItemSnaps, strings.TrimSpace(row.Pattern.ItemName)))
			}
			log.Printf("Potion: %s's %q: its last charge, the item gone", player.Name, row.Pattern.ItemName)
		}
	default:
		if err := h.takeOne(sess, player, idx, row); err != nil {
			log.Printf("Potion: %s, %q: taking one: %v", player.Name, row.Pattern.ItemName, err)
			return false
		}
		queueReliable(sess, protocol.OpcodeRemoveInvItem, removeInvItemPayload(idx, 0, 1))
		if row.EquipLoc >= 0 {
			// a worn snowball thrown by Use (entity/moogieitems.go): the swing's count of
			// the worn stack, and with the last the hands, as potionThrown's
			h.wornChanged(sess, player, player.CharServerID)
		}
	}
	if reagent != "" {
		// the stack the potion came off is one less now, if it is one of them
		// (no potion is its own reagent: Envar's gems take another item)
		left := held[:0]
		for _, r := range held {
			if r.ItemID == row.ItemID {
				r.StackLeft--
			}
			if r.StackLeft > 0 {
				left = append(left, r)
			}
		}
		takeStacks(h.inventoryStore, sess, player, "Potion", left, needs)
	}
	// and what its line gives after it (a gem's cracked version)
	for _, it := range pe.Summons() {
		h.summonItem(sess, player.CharServerID, it.Name, it.Count, row.Pattern.ItemName)
	}
	return true
}

// charmItemSnaps is said as a charm item's last charge takes it.
const charmItemSnaps = "Your %s snap."

// trainingKeeper keeps a character's training points with those an item gave
// it (database.SQLiteCharacterStore).
type trainingKeeper interface {
	SetBonusTraining(serverID uint32, unused, total, bonus int, at time.Time) error
}

// keepTraining writes the player's training points as the World holds them
// after an item gave it some (characters.unusedTP and totalTP, charbonustp).
func (h *EquipHandler) keepTraining(player *entity.Player, item string, at time.Time) {
	if h.training == nil || h.gameWorld == nil {
		return
	}
	unused, total, bonus, ok := h.gameWorld.LiveBonusTraining(player.ServerID)
	if !ok {
		return
	}
	if err := h.training.SetBonusTraining(player.CharServerID, unused, total, bonus, at); err != nil {
		log.Printf("Potion: %s, %q: keeping its training points (%d unspent, %d in all, %d past its levels'): %v",
			player.Name, item, unused, total, bonus, err)
	}
}

// spendCharge takes one of the item's charges (itemeffect.charges, the record's
// remaincharge), telling the client with 0x003E {u8 list index, u8 1}: CLIENT's
// Msg003E counts its copy down (VIItemList::UseCharge) and takes the item at 0, so
// the last one takes the record here too.
func (h *EquipHandler) spendCharge(sess *session.Session, player *entity.Player, idx int, row *database.CharInventoryEntry) error {
	if row.Pattern.GibletStack() && row.StackLeft == 2 && row.FrontCharges() == 1 {
		next, err := h.inventoryStore.FinishGibletCopy(player.CharServerID, *row)
		if err != nil {
			return err
		}
		l := sessionInvList(sess)
		if next == 1 {
			l.took(idx, 1)
			queueReliable(sess, protocol.OpcodeRemoveInvItem, removeInvItemPayload(idx, 0, 1))
		} else {
			// Replace the record so the client displays the spare's own charges.
			l.took(idx, 2)
			queueReliable(sess, protocol.OpcodeRemoveInvItem, removeInvItemPayload(idx, 0, 2))
			out := wireRecord(*row)
			out.StackLeft, out.Charges = 1, next
			key, _ := l.add(row.ItemID, row.Pattern.PatternID, 1, row.Pattern.MaxStack)
			queueReliable(sess, protocol.OpcodeAddInvItem, addInvItemPayload(&out, key, readsCapes(sess)))
			slots, err := h.inventoryStore.QuickSlotsOf(player.CharServerID)
			if err != nil {
				log.Printf("Potion: %s's quick slots: %v", player.Name, err)
			} else if pos, ok := slots[row.ItemID]; ok {
				queueReliable(sess, protocol.OpcodePrepareItem, buildPrepareItem(l.index(key), pos))
			}
		}
		return nil
	}
	var err error
	if row.Charges <= 1 {
		err = h.takeOne(sess, player, idx, row)
	} else {
		err = h.inventoryStore.SetItemCharges(player.CharServerID, row.ItemID, row.Charges-1)
	}
	if err != nil {
		return err
	}
	queueReliable(sess, protocol.OpcodeInteractItem, useChargePayload(idx))
	return nil
}

// useChargePayload is 0x003E to the client: a charge used on the item at the list
// index (Msg003E's second byte; 0 would take the item whole).
func useChargePayload(index int) []byte {
	return build(protocol.OpcodeInteractItem, 8, func(w *buffer.Writer) {
		w.WriteByte(byte(index))
		w.WriteByte(1)
	})
}

// LoadPotions gives the World every item's use (at the start).
func (h *EquipHandler) LoadPotions() {
	if h.inventoryStore == nil || h.gameWorld == nil {
		return
	}
	rows, err := h.inventoryStore.ItemEffects()
	if err != nil {
		log.Printf("Potion: loading the items' uses: %v", err)
		return
	}
	list := make([]entity.PotionEffect, 0, len(rows))
	for _, r := range rows {
		list = append(list, potionFromRow(r, r.ItemName))
	}
	h.gameWorld.SetPotionEffects(list)
	log.Printf("Potion: %d items have a use", len(list))
}

// thrownPotion is whether a worn item is a potion an auto-attack throws: as
// the World knows it, else as its itemeffect row says now (a GM's new potion),
// which the World then keeps.
func thrownPotion(gw *entity.World, inv *database.InventoryStore, p *database.ItemPatternRecord) bool {
	if gw == nil {
		return false
	}
	if gw.ThrownPotion(p.PatternID) {
		return true
	}
	if inv == nil || p.AttackType != 10 {
		return false
	}
	r, ok, err := inv.ItemEffect(p.PatternID)
	if err != nil || !ok {
		return false
	}
	pe := potionFromRow(r, p.ItemName)
	gw.NotePotionEffect(pe)
	return pe.Thrown()
}

// summonItem gives a character the items a spell summoned (entity's
// SummonItemFunc): the item by the name the spell's words give, else by the
// spell's own name (a database seeded before 2026-10-27 has Neriak Cocktail's
// "Grobb Cocktail", as its words and the game's own record name it, under the
// spell's name: tools/fix_archived_spells.py renames it); count the words'
// xN, else summonCount's.
func (h *EquipHandler) summonItem(sess *session.Session, charServerID uint32, item string, count int, spell string) {
	if h.inventoryStore == nil || h.gameWorld == nil {
		return
	}
	pattern, ok, err := h.inventoryStore.ItemPatternByName(item)
	if err == nil && !ok && spell != "" {
		pattern, ok, err = h.inventoryStore.ItemPatternByName(spell)
	}
	if err != nil {
		log.Printf("Potion: %q summons %q: %v", spell, item, err)
		return
	}
	if !ok {
		log.Printf("Potion: %q summons %q: no item of that name", spell, item)
		return
	}
	if pattern.PatternID == database.TestReturnScrollID {
		return
	}
	if count <= 0 {
		_, potion := h.potionOf(&pattern)
		count = summonCount(&pattern, potion)
	}
	p := h.gameWorld.SessionPlayer(sess)
	if p == nil || p.CharServerID != charServerID {
		return // gone, or another character on the session now
	}
	// a LORE item of charges carried already: refilled, not given twice (lizzlen.go)
	if refilled, err := refillHeld(sess, p, h.inventoryStore, pattern); err != nil {
		log.Printf("Potion: %q refills %q for %s: %v", spell, pattern.ItemName, p.Name, err)
		return
	} else if refilled {
		return
	}
	n, err := GiveItemNow(sess, h.gameWorld, h.inventoryStore, pattern, count)
	if err != nil {
		log.Printf("Potion: %q summons %d %q for %s: %v", spell, count, pattern.ItemName, p.Name, err)
		return
	}
	log.Printf("Potion: %q summons %d of %d %q for %s", spell, n, count, pattern.ItemName, p.Name)
	if n < count {
		saySummonShort(sess, &pattern, n, count)
	}
}

// Why fewer of a summon's items came than it makes (saySummonShort).
const (
	summonStackFull = "Your stack of %s is full: %d of %d made."
	summonPackFull  = "Your inventory is full: %d of %d %s made."
)

// saySummonShort tells the summoner why (Live petition 7267, 2026-12-26: a
// potion cast on a full stack took its power and said nothing). A Lore item
// already held has been told (loreLine).
func saySummonShort(sess *session.Session, p *database.ItemPatternRecord, n, count int) {
	l := sessionInvList(sess)
	if p.Lore != 0 && l.loreHeld(p.PatternID) {
		return
	}
	if p.MaxStack >= 2 && l.held(p.PatternID) > 0 {
		SendClientMessage(sess, fmt.Sprintf(summonStackFull, p.ItemName, n, count))
		return
	}
	SendClientMessage(sess, fmt.Sprintf(summonPackFull, n, count, p.ItemName))
}

// summonCount is how many of an item a spell summons when its words say no
// number: three of a potion (an item with a use: a GM, "a stack of 3" of a
// draught, a quickening or a sublimation, and of the thrown mixtures, "It
// also should come in stacks of 3, not one", F3 20261026-014336) or of
// anything else that stacks to three, one of anything else (the magician's
// Phase Staff).
func summonCount(p *database.ItemPatternRecord, potion bool) int {
	if potion || p.MaxStack == 3 {
		return 3 // GiveItemNow makes three of an item that does not stack
	}
	return 1
}

// potionThrown takes one of a thrown potion off the character's worn stack
// (entity's ThrownPotionFunc): an auto-attack threw it.
func (h *EquipHandler) potionThrown(sess *session.Session, charServerID uint32, patternID int) {
	if h.inventoryStore == nil || h.gameWorld == nil {
		return
	}
	p := h.gameWorld.SessionPlayer(sess)
	if p == nil || p.CharServerID != charServerID {
		return
	}
	items, err := h.inventoryStore.GetCharacterItems(charServerID)
	if err != nil {
		log.Printf("Potion: %s's thrown %d: %v", p.Name, patternID, err)
		return
	}
	pick := -1
	for i := range items {
		e := &items[i]
		if e.Pattern.PatternID != patternID || e.Location != 0 {
			continue
		}
		if pick < 0 || e.EquipLoc >= 0 {
			pick = i // the worn stack first
		}
	}
	if pick < 0 {
		log.Printf("Potion: %s threw %d and holds none", p.Name, patternID)
		return
	}
	row := &items[pick]
	idx := -1
	if l := sessionInvList(sess); l != nil {
		idx = l.indexOfItem(row.ItemID)
	}
	if idx < 0 {
		log.Printf("Potion: %s's thrown %q is not in the client's list", p.Name, row.Pattern.ItemName)
		return
	}
	if err := h.takeOne(sess, p, idx, row); err != nil {
		log.Printf("Potion: %s's thrown %q: %v", p.Name, row.Pattern.ItemName, err)
		return
	}
	queueReliable(sess, protocol.OpcodeRemoveInvItem, removeInvItemPayload(idx, 0, 1))
	if row.EquipLoc >= 0 && row.StackLeft <= 1 {
		h.wornChanged(sess, p, charServerID) // the last of the worn stack: the hands empty (a monk's bare again)
	}
}

// grantSpell is the spell of the id as the World lands it on a player (a Deputy's Draught's: entity/
// moogieitems.go), nil when the server has no record of it.
func (h *EquipHandler) grantSpell(id int) *entity.CastSpell {
	if h.spells == nil || id <= 0 {
		return nil
	}
	sp, err := h.spells.SpellPattern(id)
	if err != nil || sp == nil {
		log.Printf("Potion: spell %d: %v", id, err)
		return nil
	}
	row, found, err := h.spells.SpellEffectRow(id)
	if err != nil {
		log.Printf("Potion: spell %d's effects: %v", id, err)
		return nil
	}
	if !found {
		row = database.SpellEffectRow{}
	}
	s := entity.SpellOfRow(sp, 0, row.Line, row.Effects, row.FX)
	return &s
}
