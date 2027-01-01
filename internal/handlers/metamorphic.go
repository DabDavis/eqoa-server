package handlers

import (
	"fmt"
	"log"
	"strings"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// metamorphic.go — the Metamorphic Box (Heirloom petition 3466, Dimipots: "ALC epic
// 49qst, I picked the robes and was supposed to receive the box to change the robe
// resist type and never got that"; jibrish's board #435, owner-approved 2026-11-28:
// "build the Metamorphic Box, both shards. It comes with the robe and switches it
// between 30 PR, 30 FR, 30 LR or 30 CR"). QuestMasters' Robes list has the four
// Metamorphic Robes, each STA 10, WIS 20, HP 80, AC 35 and 30 of one resist; no page
// says how the box was used, so its use is jibrish's choice: each Use reshapes the
// Metamorphic Robes in the pack into the next ward, poison, fire, lightning, cold and
// round again. The box is never spent.
//
// The four records are known by their names (tools/metamorphic_box_20261128.py makes
// them): "Metamorphic Robes" wards off poison (the quest's own record, kept under its
// name so the quest data still finds it), and "Metamorphic Robes (Fire)", "(Lightning)"
// and "(Cold)" the others; an Ascended robe's are the same names after "Ascended ",
// and stay Ascended. The robe must be in the pack, not worn: a worn robe's look and
// figures are the equip code's, and a swap under it is not worth the risk.

// MetamorphicBoxName is the box's record's name, and odansWardrobe its other:
// the quest's record, where the December 26 quest-reward sweep renamed it
// (petition 8913: the box did nothing under it).
const (
	MetamorphicBoxName = "Metamorphic Box"
	odansWardrobe      = "Odan's Wardrobe"
)

// metamorphicRobes is the robe's base name; metamorphicWards its forms in the box's
// order, the first the base name itself.
const metamorphicRobes = "Metamorphic Robes"

var metamorphicWards = []struct{ suffix, ward string }{
	{"", "poison"},
	{" (Fire)", "fire"},
	{" (Lightning)", "lightning"},
	{" (Cold)", "cold"},
}

// The box's lines (ours).
const (
	metamorphicNoRobe = "The box turns in your hands, but you carry no Metamorphic Robes in your pack."
	metamorphicWorn   = "Take off your Metamorphic Robes and put them in your pack first: the box reshapes them there."
	metamorphicFailed = "The box will not open. Try again in a moment."
	metamorphicDone   = "The box shifts its shape, and your Metamorphic Robes shift with it: they now ward off %s."
)

// IsMetamorphicBox is whether an item record is the box: worn nowhere and so named.
func IsMetamorphicBox(p *database.ItemPatternRecord) bool {
	if p == nil || p.EquipSlot != -1 {
		return false
	}
	n := strings.TrimSpace(p.ItemName)
	return strings.EqualFold(n, MetamorphicBoxName) || strings.EqualFold(n, odansWardrobe)
}

// metamorphicForm is which form a record's name is (its ward's index) and whether
// it is Ascended; ok false for any other name.
func metamorphicForm(name string) (form int, ascended, ok bool) {
	n := strings.TrimSpace(name)
	if len(n) > len("Ascended ") && strings.EqualFold(n[:len("Ascended ")], "Ascended ") {
		n, ascended = strings.TrimSpace(n[len("Ascended "):]), true
	}
	for i, w := range metamorphicWards {
		if strings.EqualFold(n, metamorphicRobes+w.suffix) {
			return i, ascended, true
		}
	}
	return 0, false, false
}

// metamorphicName is the record name of a form.
func metamorphicName(form int, ascended bool) string {
	n := metamorphicRobes + metamorphicWards[form].suffix
	if ascended {
		n = "Ascended " + n
	}
	return n
}

// useMetamorphicBox reshapes the first Metamorphic Robes in the pack into the next
// form: that robe taken, the next form's record given in its place. items is the
// character's list as HandleInteractItem read it.
func (h *EquipHandler) useMetamorphicBox(sess *session.Session, player *entity.Player, items []database.CharInventoryEntry) {
	if player == nil || h.inventoryStore == nil {
		return
	}
	l := sessionInvList(sess)
	idx, worn := -1, false
	var row database.CharInventoryEntry
	form, ascended := 0, false
	for _, it := range items {
		f, asc, ok := metamorphicForm(it.Pattern.ItemName)
		if !ok || it.Pattern.EquipSlot < 0 {
			continue
		}
		if it.EquipLoc >= 0 || it.Location != database.LocPack {
			worn = worn || it.EquipLoc >= 0
			continue
		}
		i := -1
		if l != nil {
			for k, id := range l.itemIDs() {
				if id == it.ItemID {
					i = k
				}
			}
		}
		if i < 0 {
			continue
		}
		idx, row, form, ascended = i, it, f, asc
		break
	}
	if idx < 0 {
		if worn {
			SendClientMessage(sess, metamorphicWorn)
		} else {
			SendClientMessage(sess, metamorphicNoRobe)
		}
		return
	}
	next := (form + 1) % len(metamorphicWards)
	pat, err := h.metamorphicRecord(metamorphicName(next, ascended))
	if err != nil || pat == nil {
		log.Printf("Metamorphic Box: %s: no record %q (%v)", player.Name, metamorphicName(next, ascended), err)
		SendClientMessage(sess, metamorphicFailed)
		return
	}
	if title, locked := itemLockedFor(player.CharServerID, pat.PatternID); locked { // before the old form is taken
		SendClientMessage(sess, fmt.Sprintf(lockedLine, pat.ItemName, title))
		return
	}
	if err := h.takeOne(sess, player, idx, &row); err != nil {
		log.Printf("Metamorphic Box: %s: %q not taken: %v", player.Name, row.Pattern.ItemName, err)
		SendClientMessage(sess, metamorphicFailed)
		return
	}
	if n, err := GiveItemNow(sess, h.gameWorld, h.inventoryStore, *pat, 1); err != nil || n < 1 {
		// put the old form back
		log.Printf("Metamorphic Box: %s: %q not given (%d, %v): the old form given back", player.Name, pat.ItemName, n, err)
		if _, err := GMGiveItemNow(sess, h.gameWorld, h.inventoryStore, row.Pattern, 1); err != nil {
			log.Printf("Metamorphic Box: %s: %q could not be given back: %v", player.Name, row.Pattern.ItemName, err)
		}
		SendClientMessage(sess, metamorphicFailed)
		return
	}
	log.Printf("Metamorphic Box: %s's %q became %q", player.Name, row.Pattern.ItemName, pat.ItemName)
	SendClientMessage(sess, fmt.Sprintf(metamorphicDone, metamorphicWards[next].ward))
}

// metamorphicRecord is the robe record of that name (ItemPatternByName: the case not
// counted, the lowest id of several), worn somewhere.
func (h *EquipHandler) metamorphicRecord(name string) (*database.ItemPatternRecord, error) {
	p, ok, err := h.inventoryStore.ItemPatternByName(name)
	if err != nil {
		return nil, err
	}
	if !ok || p.EquipSlot < 0 {
		return nil, fmt.Errorf("no robe record %q", name)
	}
	return &p, nil
}
