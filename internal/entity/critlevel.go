package entity

import "math"

// critlevel.go — a creature's crit at a low level (the user, 2026-12-02: "start it at 10 and make
// sure its scaled softly for low levels but eventually meets our higher level crit damage already
// in").
//
// A creature's special figured a level (its template's special_damage: the roamer's 7.4, its crit)
// hits for its level times that from CritFullLevel on, as ever. Below it, for that times its level
// over CritFullLevel, so it grows with the square of the level and meets the whole figure at
// CritFullLevel with no step: at 7.4 a level 10's 37 (it was 74), a level 15's 83 (111), a level
// 19's 134 (141), a level 20's 148 as before. 20 is the era's: "at LVL 20+ ... Mobs begin to crit
// seriously" (an Allakhazam post of about 2004). A fixed special (special_fixed) is a GM's figure,
// left whole; a player's pet's specials are its own (pettemplate.go).

// CritFullLevel is the level from which a creature's special hits for its whole figure a level.
const CritFullLevel = 20

// creatureSpecialFigure is a creature's special at level: specialFigure, softened below
// CritFullLevel (the file's doc); at least 1.
func creatureSpecialFigure(t *ClassTemplate, level int) int {
	if t.SpecialFixed > 0 || level >= CritFullLevel {
		return specialFigure(t, level)
	}
	return max(int(math.Round(float64(level)*t.SpecialDamage*float64(level)/CritFullLevel)), 1)
}
