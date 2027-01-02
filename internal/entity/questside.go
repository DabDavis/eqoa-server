package entity

import (
	"log"

	"github.com/eqoa/server/internal/database"
)

// Which side an NPC's people are of (Jibrish, 2027-01-01: "on the map markers
// also note if the quest is evil, good or neutral - for example the level 17
// armor quests"): by who they turn away. Of every race, class and home city a
// character can start as (defaultcharacter), those of the evil side
// (EvilSide's rule, on the starting standings) and the good are each asked what
// they start at with the NPC's faction: a faction that refuses most of the
// evil (Kos) and not most of the good is good, the other way about evil, and
// one that refuses most of neither is neutral. Slagbreath's that day: Qeynos,
// Halas, Fayspires good; Neriak, Grobb, Zentar's Keep evil; Freeport,
// Highpass, Klick`Anon neutral. What a player's own deeds have made of a
// standing does not come into it.

// Side is a side of the world.
type Side byte

const (
	SideUnknown Side = iota // no faction, or one that refuses most of both
	SideGood
	SideEvil
	SideNeutral
)

// sideTable is the sides, worked out as the factions are loaded and read with
// no lock (the quest marks ask under the quests').
type sideTable struct {
	factions map[string]Side
	npcs     map[string][]npcFactionRow // by NPCClassKey (factionTable.npcs)
}

// evilStart is EvilSide for a character as it starts.
func (w *World) evilStartLocked(race, class, hum int) bool {
	evil, good := w.startForLocked(race, class, hum, evilCity), w.startForLocked(race, class, hum, goodCity)
	if evil == good {
		return class == classShadow || class == classNecro
	}
	return evil > good
}

// setSides works every faction's side out from the characters there can be.
func (w *World) setSides(people []database.StartSpot) {
	w.mu.Lock()
	defer w.mu.Unlock()
	t := &sideTable{factions: map[string]Side{}, npcs: w.factions.npcs}
	var all, refused [2]int // the good, the evil
	side := func(s database.StartSpot) int {
		if w.evilStartLocked(s.Race, s.Class, s.HumType) {
			return 1
		}
		return 0
	}
	for _, s := range people {
		all[side(s)]++
	}
	if w.factions.nStart == 0 || all[0] == 0 || all[1] == 0 {
		w.sides.Store(t)
		return
	}
	var n [SideNeutral + 1]int
	for f := range w.factions.byName {
		refused = [2]int{}
		for _, s := range people {
			if Kos(w.startForLocked(s.Race, s.Class, s.HumType, f)) {
				refused[side(s)]++
			}
		}
		good, evil := refused[0]*2 >= all[0], refused[1]*2 >= all[1]
		switch {
		case evil && !good:
			t.factions[f] = SideGood
		case good && !evil:
			t.factions[f] = SideEvil
		case !good && !evil:
			t.factions[f] = SideNeutral
		}
		n[t.factions[f]]++
	}
	w.sides.Store(t)
	log.Printf("Factions: %d good, %d evil, %d neutral, %d neither, by whom they turn away", n[SideGood], n[SideEvil], n[SideNeutral], n[SideUnknown])
}

// SideOf is the side of the NPCs of a name: their faction's; where those of the
// name are of different sides in different places, unknown. It takes no lock.
func (w *World) SideOf(name string) Side {
	t := w.sides.Load()
	if t == nil || name == "" {
		return SideUnknown
	}
	out := SideUnknown
	for i, r := range t.npcs[database.NPCClassKey(name)] {
		s := t.factions[r.faction]
		if i > 0 && s != out {
			return SideUnknown
		}
		out = s
	}
	return out
}
