package handlers

import (
	"log"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// Auto Weapon Swap (jibrish, 2026-12-07: "turns on an option to automatically
// equip a weapon of the type required by the ability, if its on one of their
// ... equipment hot bars ... it will find the highest priority (aka how early
// on the weapon bar"; "If they use a bow skill, it will swap back"). Vanilla's
// Extended > Other > Combat > Auto Weapon Swap adds a byte to 0x0032 after the
// target: bit 0 asks for it. Without it (the option off, a PS2, any other
// client) an art whose required equipment the hands do not hold is refused, as
// the owner ruled on 2026-11-15 (entity/workbookmore.go equipRefusal), and the
// player swaps by hand.
//
// With it, when that alone would refuse the art (entity's CastWantsHands: its
// target, range, power and lockout all fine), the server takes up the player's
// own first weapon set that holds what the art names, in the bar's order (set
// 1 to 4, then bare hands for an art that wants empty hands), exactly as
// pressing that set does (takeUpSet, remembered for Weapon Swap Back), and the
// art goes on in them. A ranger on its blade set uses an arrow art: its bow set
// is taken up; a blade art then takes the blade set up again. Never an item
// that is in no set (petition 5161's Cleave took a No Dachi off for a club in
// the pack), never a set whose items the player may not wear (cannotWear) or
// no longer carries; with no set that fits, nothing moves and the art is
// refused as before. A set taken up counts toward gearSwapCooldown as a press
// does, so a character changes sets a quarter second apart at most.

// useSkillAutoSwap is 0x0032's byte after the target, bit 0: Auto Weapon Swap.
const useSkillAutoSwap = 1

// AutoSetFor takes up the player's first weapon set whose hands hold what an
// art's required equipment req names (the file's doc), and reports whether it
// took one up. The caller holds the session's item lists (a message's handler).
func (h *EquipHandler) AutoSetFor(sess *session.Session, player *entity.Player, req string) bool {
	if h.inventoryStore == nil || player == nil || req == "" {
		return false
	}
	serverID := player.CharServerID
	mem := h.gearSwapOf(serverID)
	mem.mu.Lock()
	defer mem.mu.Unlock()
	items, err := h.inventoryStore.GetCharacterItems(serverID)
	if err != nil {
		log.Printf("AutoWeaponSwap: loading items for serverID=%d: %v", serverID, err)
		return false
	}
	sets, err := h.inventoryStore.GearSetsOf(serverID)
	if err != nil {
		log.Printf("AutoWeaponSwap: serverID=%d: %v", serverID, err)
		return false
	}
	set := autoSetOf(inventoryRows(items), sets, player, req)
	if set < 0 {
		log.Printf("AutoWeaponSwap: %s has no weapon set that holds %q", player.Name, req)
		return false
	}
	if !mem.due(h.clock()) {
		log.Printf("AutoWeaponSwap: %s's set %d for %q within %v of the last set taken up: let go", player.Name, set, req, gearSwapCooldown)
		return false
	}
	log.Printf("AutoWeaponSwap: %s takes up set %d for %q", player.Name, set, req)
	h.takeUpRemembered(sess, player, serverID, mem, items, set)
	return true
}

// autoSetOf is the first weapon set, in the bar's order, whose hands would
// hold what req names (entity.HandsFit), bare hands after the four for an art
// that names None; -1 for none. A set is looked at as takeUpSet would put it
// on: its main hand the row it was made with or another of its item, its off
// hand likewise (none for a knight's weapon there: offHandWeaponBarred), and
// passed over when its main hand is not carried or either hand may not be
// worn by the player (cannotWear).
func autoSetOf(inv []*database.CharInventoryEntry, sets [database.GearSets]database.GearSet, player *entity.Player, req string) int {
	for i, g := range sets {
		main := findSetItem(inv, g.MainItem, g.MainPattern, -1)
		if main == nil || cannotWear(player, &main.Pattern) != "" {
			continue
		}
		var off *database.CharInventoryEntry
		if g.OffItem >= 0 {
			off = findSetItem(inv, g.OffItem, g.OffPattern, main.ItemID)
		}
		if off != nil && off.Pattern.EquipSlot == wearEitherHand && offHandWeaponBarred(player.Class) {
			off = nil // takeUpSet leaves a knight's off hand empty
		}
		if off != nil && cannotWear(player, &off.Pattern) != "" {
			continue
		}
		primary, secondary, shield := byte(main.Pattern.AttackType), byte(0), false
		if off != nil {
			if off.Pattern.EquipSlot == wearShieldItem {
				shield = true
			} else {
				secondary = byte(off.Pattern.AttackType)
			}
		}
		if entity.HandsFit(req, primary, secondary, shield) {
			return i
		}
	}
	if entity.HandsFit(req, 0, 0, false) {
		return bareHands
	}
	return -1
}

// wearShieldItem is a shield's wear slot (itempattern.equipslot 13), worn in
// equip slot 17 (offSlotFor).
const wearShieldItem = 13
