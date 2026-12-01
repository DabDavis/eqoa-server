package entity

import (
	"testing"
	"time"
)

// countedSight is a sightGround that counts the lines of sight asked of it.
type countedSight struct {
	sightGround
	looks *int
}

func (g countedSight) Sees(world uint8, x0, y0, z0, x1, y1, z1 float32) bool {
	*g.looks++
	return g.sightGround.Sees(world, x0, y0, z0, x1, y1, z1)
}

// An aggressive merc looks for a line of sight to a group mate only when a
// spell of its reaches that mate. Half a world away, as a raid member back at
// its bind point is, no line is drawn (one that long stalled the server). The
// controls, with the same mate as low: just past the spell's reach no line
// either; in reach one is, and the spell is begun; in reach behind a pillar
// one is, and nothing is begun.
func TestAMercLooksOnlyForWhomItsSpellsReach(t *testing.T) {
	turns := []struct {
		name  string
		class int
		spell CastSpell
		low   func(p *Player)
		turn  func(w *World, ms *mercState, now time.Time) bool
	}{
		{"heal", 9, mercHealSpell(), func(p *Player) { hurtTo(p, 20) }, (*World).mercHealTurnLocked},
		{"group heal", 9, mercGroupHealSpell(), func(p *Player) { hurtTo(p, 20) }, (*World).mercHealTurnLocked},
		{"power gift", classEnchanter, powerBoon(), func(p *Player) { p.Power = p.MaxPowerNow() / 5 }, (*World).mercPowerTurnLocked},
	}
	for _, tc := range turns {
		reach := tc.spell.Range
		if tc.spell.Def.ShareRadius > 0 {
			reach = tc.spell.Def.ShareRadius
		}
		if reach <= 0 {
			t.Fatalf("%s: the test's spell has no reach", tc.name)
		}
		for _, at := range []struct {
			name         string
			off          float32
			pillar       bool
			looks, casts bool
		}{
			{"half a world away", 9000, false, false, false},
			{"just past its reach", reach + 1, false, false, false},
			{"in reach", reach - 5, false, true, true},
			{"in reach, behind a pillar", reach - 5, true, true, false},
		} {
			t.Run(tc.name+", "+at.name, func(t *testing.T) {
				r := newMercRig(t)
				ms := r.hire(r.kit(tc.class, 0, 0, tc.spell), MercAggressive)
				_, b := r.player("Bea", classEnchanter, 0)
				r.group(b)
				r.run(0, time.Second)

				r.w.mu.Lock()
				defer r.w.mu.Unlock()
				m := ms.npc
				oldX, oldZ := b.X, b.Z
				b.X, b.Y, b.Z = m.X+at.off, m.Y, m.Z
				r.w.SpatialIndex.Update(b.ServerID, oldX, oldZ, b.X, b.Z)
				r.p.HP, r.p.Power = r.p.MaxHPNow(), r.p.MaxPowerNow()
				m.HP, m.Power = m.MaxHP, m.MaxPower
				b.HP, b.Power = b.MaxHPNow(), b.MaxPowerNow()
				tc.low(b)
				clear(ms.ready)
				r.w.mercCasts = nil
				looks := 0
				g := countedSight{looks: &looks}
				if at.pillar {
					g.sightGround = sightGround{pillarAt(b.X, b.Z)}
				}
				groundLocked(r.w, g)

				inTeam := false
				for _, mm := range r.w.mercHealTeamLocked(ms) {
					inTeam = inTeam || mm.id() == b.ServerID
				}
				if !inTeam {
					t.Fatal("the mate is not one the merc helps: the test shows nothing")
				}
				if cast := tc.turn(r.w, ms, r.at(2*time.Second)); cast != at.casts {
					t.Errorf("a cast begun: %v, want %v", cast, at.casts)
				}
				if (looks > 0) != at.looks {
					t.Errorf("%d lines of sight looked for, want any: %v", looks, at.looks)
				}
			})
		}
	}
}
