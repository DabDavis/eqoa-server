package entity

import (
	"slices"
	"testing"
	"time"
)

// A bard's song reaches a group member behind a wall within its radius, and
// none past it (Slagbreath petition 7735). The controls: another class's group
// buff, a bard's healing song and one an item casts still need sight. Each is
// cast whole, with a radius and (radius 0) by the record's range alone.
func TestABardsSongNeedsNoSight(t *testing.T) {
	power := []SpellEffect{{Kind: EffectPower, Amount: 100}}
	heal := []SpellEffect{{Kind: EffectHP, Amount: 100}}
	for _, c := range []struct {
		name    string
		class   int
		effects []SpellEffect
		item    bool
		x       float32
		want    bool
	}{
		{"a bard's power song, behind a wall", classBard, power, false, 1010, true},
		{"a bard's power song, out of range", classBard, power, false, 1040, false},
		{"another class's group buff, behind a wall", classBard + 1, power, false, 1010, false},
		{"a bard's healing song, behind a wall", classBard, heal, false, 1010, false},
		{"an item's group spell, behind a wall", classBard, power, true, 1010, false},
	} {
		for _, radius := range []float32{30, 0} {
			r := newAreaRig(t)
			r.p.Class = c.class
			friend := r.player(1002, "Ally", c.x, 1000)
			r.w.groups = map[uint32]*Group{7: {ID: 7, Members: []EntityID{r.p.ServerID, friend.ServerID}}}
			r.p.GroupID, friend.GroupID = 7, 7
			r.w.SetGround(sightGround{wallAt(1005)})
			spell := CastSpell{SpellID: 164, Name: "Test Song", Scope: 2, Range: 30, CastTime: time.Second, ItemCast: c.item,
				Def: SpellDef{Effects: c.effects}}
			if radius > 0 {
				spell.Area = SpellArea{Centre: AreaOnCaster, Radius: radius}
			}
			r.w.mu.Lock()
			targets, refused := r.w.castTargetsLocked(r.sess, r.p, &spell, 0)
			cs := &castState{spell: spell, caster: r.p.ServerID, targets: targets}
			r.w.areaStartLocked(r.p, cs, r.t0)
			r.w.mu.Unlock()
			if refused != "" {
				t.Errorf("%s: refused, %q", c.name, refused)
			}
			if got := slices.Contains(append(cs.targets, cs.others...), friend.ServerID); got != c.want {
				t.Errorf("%s (radius %v): reached %v, want %v", c.name, radius, got, c.want)
			}
		}
	}
}
