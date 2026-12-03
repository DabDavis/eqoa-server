package handlers

import (
	"errors"
	"log"
	"regexp"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// Food and drink: the item menu's Use (UseItem(i, 0)) or an item quick slot's
// (UseItem(i, 1)) on a grocer's meal or drink, the 0x003E equip.go takes,
// eats or drinks one of it (F3 20261025-172627): its HoT (a meal) or PoT (a
// drink) is added to the player's regen for a minute and the effects channel
// shows it by the item's name and a buff's icon (entity/consumable.go); one
// leaves the stack as a used scroll does, by 0x003C (index, sound 0, one).
//
// Not the item's own icon: an item's (itempattern.itemicon) is an ITEMICON.ESF
// surface of 128x64, the inventory's whole tile, and VIWndInfluence blits an
// effect's icon whole at its own size into a cell 34 high, so a meal's tile
// covered the effects beside it. What lasts of a spell goes on 0x43 as the
// ability's own icon (the reference server's, claude-notes/casting-sandstorm-20261021.md),
// a UI.CSF surface of 32x32. The reference server showed a meal and a drink alike with
// the health-over-time one (lane-spellfx24, 2026-10-30: Elven Wine, Spiced
// Jerky and mine rations all 0x828563AF), and named a plain ration's effect
// "Food" where a grocer's meal or drink kept its item's name ("Elven Wine",
// "Spiced Jerky"). With the item taken it played its eating-and-drinking
// visual on the player (entity.Consumed: the cheer).
//
// A grocer's wares say what they are: every meal of the food line is "A
// hearty meal that will increase health regeneration." and every drink "A
// refreshing beverage that increases (aids in) power regeneration." The
// amount is the item's own HoT or PoT; an item that has none gives its level
// (tools/stock_grocers.py writes that into itempattern, so a GM sees and can
// change it). None of it is measured.
//
// A new character's rations are meals too (the user, 2026-10-29: "should be
// magic slot as usable"): the reference server's (tools/fix_start_item_records.py) are
// of CLIENT's usable type, 2 (the record's +0x4C: VIInfoText::IsUsable), and
// described as the food they are ("A slice of toasted bread with mushroom
// infused butter, ..."), with no stat and no words for what eating one does.
// An item of type 2 named a ration, cuisine or snacks (the ten: field, trail,
// mine, tundra, plains, jungle, thicket rations, Gnomish Ration, travel
// cuisine, toad snacks) is eaten as a meal: OURS. Its figures are its
// eater's (the user, 2026-11-06: "lets increase players starting rations to
// scale with level, and doesnt take too long to restore. Also start them
// with 99"): a tenth of the eater's most health a tick as HoT and a tenth of
// its most power as PoT (entity.RationRestore, worked out as it is eaten), so with the regen's own fiftieth a
// ration takes an empty bar to full within its minute, at any level; a new
// character starts with 99 (startitems, tools/fix_rations.py) and the
// Heirloom Outfitters give more for nothing.
//
// An item with both a HoT and a PoT gives both (EQOAEmu's workbook's Blessed
// Fish: the meal's slot, entity/consumable.go), and an item's foodeffect row
// (database/foodeffect.go, read at each use) gives it its own time and what
// ends it.
//
// A use is a 1 s cast (the owner, 2026-12-03; entity.ConsumeCastTime): the
// item is taken and the cast shown (Consumed) as it begins, the meal or drink
// on at its end, the next use 2 s after that end (entity.ConsumeCooldown),
// and a hostile act before then stops it, the item spent.

var (
	mealDesc   = regexp.MustCompile(`(?i)\bmeal\b.*\bhealth regeneration\b`)
	drinkDesc  = regexp.MustCompile(`(?i)\bbeverage\b.*\bpower regeneration\b`)
	rationName = regexp.MustCompile(`(?i)\b(rations?|cuisine|snacks)\b`)
)

// usableType is CLIENT's item type of the things it offers to use and the
// HUD's first two quick slots take: food, drink, potions (VIInfoText::IsUsable).
const usableType = database.ItemTypeUsable

// consumableEffectIcon is a meal's and a drink's effect icon, spellpattern.icon
// as it reaches the wire: Regenerative Aura's ("Increase HP per tic", the
// whole healing line's icon: Minor Healing, Healing, the Celebrations), as
// the reference server showed both (a drink here had Breeze's, 0xA2774C47, until
// 2026-10-30).
const consumableEffectIcon uint32 = 0x828563AF

// rationEffectName is what a plain ration's effect is called, as the reference server
// called a mine ration's.
const rationEffectName = "Food"

// Refusals. The level one is the line the reference server gives an item used below its
// level (scribe.go); the fight one is ours, a meal's alone: a meal ends in a
// fight (entity/consumable.go), so one taken in a fight would be gone at
// once. A drink is taken mid-fight, as the reference server took one.
const (
	consumeFighting = "You can't eat or drink that while you are fighting."
	consumeDueling  = "You can't use store-bought food or drink in a duel."
	consumeTooLow   = scribeTooLow
)

// isRation is whether an item is a plain ration (the starting rations): of
// CLIENT's usable type and named a ration, cuisine or snacks.
func isRation(p *database.ItemPatternRecord) bool {
	return p.EquipSlot == -1 && p.ProcAnim == usableType && rationName.MatchString(p.ItemName) &&
		!mealDesc.MatchString(p.ItemDesc) && !drinkDesc.MatchString(p.ItemDesc)
}

// consumableOf is the meal or drink an item is, if it is one: worn nowhere,
// and described as one.
func consumableOf(p *database.ItemPatternRecord) (entity.Consumable, bool) {
	if p.EquipSlot != -1 {
		return entity.Consumable{}, false
	}
	c := entity.Consumable{Name: p.ItemName}
	own := func(v *int) int {
		if v == nil {
			return 0
		}
		return *v
	}
	switch {
	case mealDesc.MatchString(p.ItemDesc):
		c.Icon, c.Amount, c.Also = consumableEffectIcon, own(p.HoT), max(own(p.PoT), 0)
	case p.ProcAnim == usableType && rationName.MatchString(p.ItemName):
		c.Name, c.Icon, c.Amount, c.Also = rationEffectName, consumableEffectIcon, own(p.HoT), max(own(p.PoT), 0)
	case drinkDesc.MatchString(p.ItemDesc):
		c.Drink, c.Icon, c.Amount, c.Also = true, consumableEffectIcon, own(p.PoT), max(own(p.HoT), 0)
	default:
		return entity.Consumable{}, false
	}
	if c.Amount <= 0 {
		c.Amount = max(1, p.LevelReq)
	}
	return c, true
}

// consume answers a Use of the meal or drink at list index idx (row): taken,
// or refused with a red line and kept.
func (h *EquipHandler) consume(sess *session.Session, player *entity.Player, idx int, row *database.CharInventoryEntry, c entity.Consumable) {
	refuse := func(text string) {
		log.Printf("Consume: %s, %q: %s", player.Name, row.Pattern.ItemName, text)
		SendColoredChat(sess, text, scribeRefusalRGB[0], scribeRefusalRGB[1], scribeRefusalRGB[2])
	}
	if player.Level < row.Pattern.LevelReq {
		refuse(consumeTooLow)
		return
	}
	if h.eat == nil {
		return
	}
	c.Ration = isRation(&row.Pattern)
	if h.inventoryStore != nil {
		merchant, genie, err := h.inventoryStore.FoodVendors(row.Pattern.PatternID)
		if err != nil {
			log.Printf("Consume: %s, %q: looking up merchant stock: %v", player.Name, row.Pattern.ItemName, err)
			refuse("That item could not be used. Try again.")
			return
		}
		c.Merchant, c.Genie = merchant, genie
		switch fe, ok, err := h.inventoryStore.FoodEffect(row.Pattern.PatternID); {
		case err != nil:
			log.Printf("Consume: %s, %q: its foodeffect row: %v", player.Name, row.Pattern.ItemName, err)
		case ok:
			c.Duration = time.Duration(fe.DurationS) * time.Second
			c.Rule = &entity.FoodRule{EndsOnCast: fe.EndsOnCast, EndsOnContact: fe.EndsOnContact}
		}
	}
	switch err := h.eat(sess, c, time.Now()); {
	case errors.Is(err, entity.ErrConsumeCooling):
		return // during the last cast or within ConsumeCooldown of its end: kept, and nothing said
	case errors.Is(err, entity.ErrConsumeDueling):
		refuse(consumeDueling)
		return
	case errors.Is(err, entity.ErrConsumeFighting):
		refuse(consumeFighting)
		return
	case err != nil:
		log.Printf("Consume: %s, %q: %v", player.Name, row.Pattern.ItemName, err)
		return
	}
	// The meal first: should taking it then fail, the player has had one
	// for nothing, rather than losing one for nothing.
	if err := h.takeOne(sess, player, idx, row); err != nil {
		log.Printf("Consume: %s, %q: taking one: %v (the meal stays on)", player.Name, row.Pattern.ItemName, err)
		return
	}
	queueReliable(sess, protocol.OpcodeRemoveInvItem, removeInvItemPayload(idx, 0, 1))
	// then, in the same moment, the reference server's eating-and-drinking visual: the
	// cheer, its sound and its particles (entity.Consumed)
	if h.consumed != nil {
		h.consumed(sess)
	}
}
