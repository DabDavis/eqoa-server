package entity

import (
	"testing"

	"github.com/eqoa/server/internal/database"
)

// An escape takes the members within EscapeRadius (20) of its caster, whatever
// its row's radius, and never one in another copy of an instanced place (the
// owner, 2026-12-25). A portal keeps its row's radius.
func TestAnEscapeTakesNearMembersOfTheSameCopy(t *testing.T) {
	const world = 250
	SetInstancedWorld(world, true)
	defer SetInstancedWorld(world, false)

	r, _, ps, _ := raidOfFours(t, 3)
	for i, q := range ps {
		s := r.w.SessionManager.CreateSession(r.sess.RemoteAddr(), uint32(50+i), 1, 1, 2, true)
		s.SetECSEntity(q)
		s.SetCharacterInWorld(true)
	}
	for _, p := range append([]*Player{r.p}, ps...) {
		p.World, p.Instance = world, 1
		p.Y, p.Z = r.p.Y, r.p.Z
	}
	near, edge, other := ps[0], ps[1], ps[2]
	near.X, edge.X, other.X = r.p.X+15, r.p.X+25, r.p.X+3
	other.Instance = 2

	names := func(g database.SpellGate) map[string]bool {
		out := map[string]bool{}
		for _, m := range r.w.gateTravellersLocked(r.p, g) {
			out[m.Name] = true
		}
		return out
	}
	escape := names(database.SpellGate{Spell: "nerius escape", Kind: database.GateGroup, Radius: 30})
	if !escape[near.Name] || escape[edge.Name] || escape[other.Name] || len(escape) != 2 {
		t.Errorf("an escape takes %v, want the caster and %s (15 off, the same copy)", escape, near.Name)
	}
	evac := names(database.SpellGate{Spell: "freeport evacuation", Kind: database.GateGroup, Radius: 30})
	if evac[edge.Name] || !evac[near.Name] {
		t.Errorf("an evacuation takes %v, want none past 20", evac)
	}
	portal := names(database.SpellGate{Spell: "sslathis portal", Kind: database.GateGroup, Radius: 30})
	if !portal[near.Name] || !portal[edge.Name] || portal[other.Name] {
		t.Errorf("a portal takes %v, want both near members of this copy", portal)
	}
}
