package entity

import (
	"fmt"
	"log"
)

// mercstock.go — a merc says when it runs low on what it was given to eat, drink
// or throw (Heirloom petition 4278, board 1448: "Can the mercs make an
// announcement when they run low on inventory consumables we give them";
// the owner's yes of 2026-12-10, board 1627). Its carried consumables (/merc give:
// MercCarried) are of three kinds, its food, its drinks and its potions (anything
// else it carries is used as a potion is: mercbrew.go, mercthrow.go). When one it
// uses leaves mercLowStock or fewer of that kind, it says so to its owner's group,
// once until it has more again; when it uses the last, it says it is out. The line
// goes as its low-power word does (mercmeal.go's mercGroupLineLocked: group chat,
// its owner alone out of a group). The owner's shared stock (mercSupply) is not its
// carried stock and says nothing. The threshold and the words are ours.

// mercLowStock is how few of a kind left is low.
const mercLowStock = 3

// The kinds of a merc's carried consumables, as bits of mercState.lowStockSaid.
const (
	mercStockFood uint8 = 1 << iota
	mercStockDrink
	mercStockPotion
)

// mercStockNames are the kinds as the merc names them.
var mercStockNames = map[uint8]string{mercStockFood: "food", mercStockDrink: "drink", mercStockPotion: "potions"}

// The merc's words (ours).
const (
	mercLowStockLine = "%s tells the group: I'm running low on %s: %d left."
	mercOutStockLine = "%s tells the group: I'm out of %s!"
)

// carriedKind is a carried consumable's kind.
func carriedKind(c MercCarried) uint8 {
	switch {
	case c.Food:
		return mercStockFood
	case c.Drink:
		return mercStockDrink
	}
	return mercStockPotion
}

// mercStockLeftLocked is how many of a kind the merc carries.
func mercStockLeftLocked(ms *mercState, kind uint8) int {
	n := 0
	for _, c := range ms.kit.Carried {
		if carriedKind(c) == kind {
			n += max(c.Count, 0)
		}
	}
	return n
}

// mercStockWordLocked is the merc's word after it used one of a kind (the file's
// doc). Must be called with the lock held.
func (w *World) mercStockWordLocked(ms *mercState, kind uint8) {
	if ms.npc == nil || ms.owner == nil {
		return
	}
	left := mercStockLeftLocked(ms, kind)
	name := mercStockNames[kind]
	switch {
	case left > mercLowStock:
		ms.lowStockSaid &^= kind // more again: it may say so again
	case left == 0:
		ms.lowStockSaid &^= kind
		w.mercGroupLineLocked(ms, fmt.Sprintf(mercOutStockLine, ms.npc.Name, name))
		log.Printf("Merc: %s's %q is out of %s", ms.owner.Name, ms.npc.Name, name)
	case ms.lowStockSaid&kind == 0:
		ms.lowStockSaid |= kind
		w.mercGroupLineLocked(ms, fmt.Sprintf(mercLowStockLine, ms.npc.Name, name, left))
		log.Printf("Merc: %s's %q is low on %s (%d left)", ms.owner.Name, ms.npc.Name, name, left)
	}
}
