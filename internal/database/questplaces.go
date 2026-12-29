package database

import (
	"encoding/json"
	"fmt"
	"strings"
)

// questplaces.go — a reach step done at any of several places (queststeps.places).
//
// Live petition 7983 (2026-12-28): Magus Niska's four books, of the level 40
// ring of Madrias, lay in bookcases all over the world, each book in more than
// one town, and a player looked for them in any order. The old guide lists the
// towns (QuestMasters, "These books can be found at: Freeport: Caster's guild
// and Warrior's guild, Darvar Manor: Inside the house, Klick'Anon ...,
// Highbourne ..., Neriak ..., Qeynos ..."). A reach step knew one place, so
// each book lay in one town. With other places it is done at whichever of them
// the player comes to, and reach steps next to one another may be done in any
// order (AnyOrder), as steps at an NPC may.

// ReachRadius is how near a reach step's place counts as there when the place
// sets none.
const ReachRadius = 15

// stepPlaceJSON is a place as the places column has it; its note is for whoever
// reads the row.
type stepPlaceJSON struct {
	World  int     `json:"world"`
	X      float32 `json:"x"`
	Y      float32 `json:"y"`
	Z      float32 `json:"z"`
	Radius float32 `json:"radius"`
	Height float32 `json:"height"`
	Note   string  `json:"note"`
}

// ParseStepPlaces reads a places column: a JSON list of {"world", "x", "y",
// "z", "radius", "height", "note"}, one with no x and z left out; empty: none.
func ParseStepPlaces(s string) ([]QuestPlace, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	var raw []stepPlaceJSON
	if err := json.Unmarshal([]byte(s), &raw); err != nil {
		return nil, err
	}
	var out []QuestPlace
	for _, r := range raw {
		if r.X == 0 && r.Z == 0 {
			continue
		}
		out = append(out, QuestPlace{World: r.World, X: r.X, Y: r.Y, Z: r.Z, Radius: r.Radius, Height: r.Height})
	}
	return out, nil
}

// PlaceProblems is what is wrong with a places column on a step of a kind:
// unreadable JSON, other places on a step that is done at none, a place with no
// x and z or a negative radius or height.
func PlaceProblems(s, kind string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var raw []stepPlaceJSON
	if err := json.Unmarshal([]byte(s), &raw); err != nil {
		return []string{`its other places are not a list of {"world", "x", "y", "z", "radius", "height", "note"}: ` + err.Error()}
	}
	var out []string
	if kind != StepReach && len(raw) > 0 {
		out = append(out, fmt.Sprintf("a %s step has no other places (a reach step does)", kind))
	}
	for i, r := range raw {
		if r.X == 0 && r.Z == 0 {
			out = append(out, fmt.Sprintf("its other place %d is 0, 0", i+1))
		}
		if r.Radius < 0 || r.Height < 0 {
			out = append(out, fmt.Sprintf("its other place %d has a radius or height below 0", i+1))
		}
	}
	return out
}

// ReachPlaces is every place a reach step is done at: its own (none at 0, 0),
// then its others, each with the radius it counts at.
func (s *QuestStep) ReachPlaces() []QuestPlace {
	var out []QuestPlace
	if s == nil {
		return nil
	}
	if s.X != 0 || s.Z != 0 {
		out = append(out, QuestPlace{World: s.World, X: s.X, Y: s.Y, Z: s.Z, Radius: s.Radius, Height: s.Height})
	}
	out = append(out, s.Places...)
	for i := range out {
		if out[i].Radius <= 0 {
			out[i].Radius = ReachRadius
		}
	}
	return out
}

// ReachedAt is the place of a reach step a player at x, y, z in world stands
// at, nil when at none.
func (s *QuestStep) ReachedAt(world int, x, y, z float32) *QuestPlace {
	ps := s.ReachPlaces()
	for i := range ps {
		if ps[i].Within(world, x, y, z) {
			return &ps[i]
		}
	}
	return nil
}
