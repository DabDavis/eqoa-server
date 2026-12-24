package handlers

import (
	"strings"
	"unicode"

	"github.com/eqoa/server/internal/entity"
)

// coachgroups.go — Freeport's coach menu with the races' homes behind one entry
// (Heirloom petition 4299, board 1473; the owner's yes of 2026-12-10, board 1627):
// "group all the Homeland places as a secondary menu so the initial menu will be
// all the 'normal' locations along with 'Homelands' that when you click takes you
// to another menu with the additional choices". A coachman whose own stable is no
// race's home (Freeport's Ronks: the only town whose coach runs to the homes,
// entity/coachhomes.go) lists his towns, then one entry for each world of homes
// ("Homelands"), which opens those homes, the last entry of that menu going back
// to his towns. A home's own coachman lists them as before: his menu is mostly
// homes. The entry keeps a quest's " ?" when one of its homes has it.

// coachGroupBack is the last entry of a group's menu: back to the other stops.
const coachGroupBack = "Other stops"

// groupHomes is dests with its races' homes behind one entry each world (the
// file's doc), for a coachman whose stable is no home; tail (the entries that
// are no trip: coachledger.go) comes last, going back from a group too.
func groupHomes(npc *entity.NPC, dests []entity.CoachDest, tail ...entity.CoachDest) []entity.CoachDest {
	if town, _ := entity.CoachTown(npc); entity.IsCoachHome(town) {
		return append(dests, tail...)
	}
	var main []entity.CoachDest
	var order []string
	groups := map[string][]entity.CoachDest{}
	for _, d := range dests {
		w, home := entity.CoachHomeWorld(d.Name)
		if !home || d.Ledgers || d.Submenu != nil {
			main = append(main, d)
			continue
		}
		label := coachGroupLabel(w)
		if _, ok := groups[label]; !ok {
			order = append(order, label)
		}
		groups[label] = append(groups[label], d)
	}
	if len(order) == 0 {
		return append(dests, tail...)
	}
	starts := len(main)
	for _, label := range order {
		g := entity.CoachDest{Name: label, Submenu: groups[label]}
		for _, d := range groups[label] {
			g.QuestStop = g.QuestStop || d.QuestStop
		}
		main = append(main, g)
	}
	ends := len(main)
	main = append(main, tail...)
	// each group's menu ends going back to the stops (the whole menu again)
	for i := starts; i < ends; i++ {
		sub := append([]entity.CoachDest(nil), main[i].Submenu...)
		main[i].Submenu = append(sub, entity.CoachDest{Name: coachGroupBack, Submenu: main})
	}
	return main
}

// coachGroupLabel is a world of homes' entry: its name less a leading "the",
// capitalised ("the Homelands" is "Homelands").
func coachGroupLabel(world string) string {
	w := strings.TrimSpace(world)
	if l := strings.ToLower(w); strings.HasPrefix(l, "the ") {
		w = strings.TrimSpace(w[4:])
	}
	if w == "" {
		return "Homelands"
	}
	r := []rune(w)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}
