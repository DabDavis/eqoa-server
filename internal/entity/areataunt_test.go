package entity

import "testing"

// An AoE taunt (area.go's isAreaTaunt; the owner, 2026-11-17: "aoe taunt for
// wars should area of effect taunt all mobs within 10m"). Goading Shout as the
// workbook gives it and as Heirloom's spellarea row 701079 had it (centre 1,
// round its target, radius 10: the EQOAEmu import's "AoERadius 10 (Target)"),
// cast at a creature 9 east of the warrior: every creature within 10 of the
// warrior (twelve, more than AreaMaxTargets' eight) is taunted, each with the
// warrior on top of a hate another player held; a creature beside the target
// but 13 off the warrior and one 11 off the warrior are not touched. The
// control: the same row on a storm (no taunt) still lies round its target.
func TestAnAoETauntTakesEveryCreatureWithinTenOfTheWarrior(t *testing.T) {
	noResist(t)
	goading := func(row *AreaRule) CastSpell {
		s := wbSpell(701079, 55, 1, "Goading Shout", `{"v":1,"scope":"target","target_type":"Enemy","harmful":true,"stack":0,"level":55,"radius":10,
			"effects":[{"id":"081C","type":"Modify Hate","kind":"hate","amount":191,"scale":"str","scale_pct":16,"scope":"player_aoe"},
			{"id":"081D","type":"Modify Hate","kind":"hate","amount":954,"scale":"str","scale_pct":16}]}`)
		s.CastTime, s.Range = 0, 30
		if row != nil {
			s.Area = s.Area.With(*row)
		}
		return s
	}
	heirloomRow := &AreaRule{Centre: AreaRuleTarget, Radius: 10}
	for _, c := range []struct {
		name string
		row  *AreaRule
	}{{"the workbook's", nil}, {"Heirloom's row (round its target)", heirloomRow}} {
		r := newAreaRig(t)
		r.p.Class = 0 // a warrior
		me := r.p.ServerID
		r.player(1002, "Tmac", 1001, 1001)
		target := r.creature(2001, "fungal cavalier", 1009, 1000) // 9 east of the warrior
		var ring []*NPC
		for k := 0; k < 11; k++ { // eleven more round the warrior's west side, 3 to 9.5 off
			x, z := float32(1000-3-k/2), float32(1000-5+k)
			ring = append(ring, r.creature(EntityID(2100+k), "fungal hunter", x, z))
		}
		byTarget := r.creature(2201, "fungal hunter", 1013, 1000) // 4 beside the target, 13 off the warrior
		outside := r.creature(2202, "fungal hunter", 989, 1000)   // 11 west of the warrior
		all := append([]*NPC{target, byTarget, outside}, ring...)
		r.w.mu.Lock()
		for _, n := range all {
			n.HP, n.MaxHP = 500_000, 500_000
			r.w.updateAggro(n, 1002, 40_000) // a player on top of each
		}
		r.w.mu.Unlock()
		r.cast(t, goading(c.row), target.ServerID)
		for i, n := range append([]*NPC{target}, ring...) {
			if d := dist3(n.X, n.Y, n.Z, r.p.X, r.p.Y, r.p.Z); d > 10 {
				t.Fatalf("%s: the layout's creature %d stands %.1f off the warrior", c.name, i, d)
			}
			if n.CurrentEnemy != me || n.Threats[me] <= n.Threats[1002] {
				t.Errorf("%s: creature %d within 10 of the warrior: enemy %d, the warrior's threat %d against Tmac's %d",
					c.name, i, n.CurrentEnemy, n.Threats[me], n.Threats[1002])
			}
		}
		for _, n := range []*NPC{byTarget, outside} {
			if n.Threats[me] != 0 || n.CurrentEnemy != 1002 {
				t.Errorf("%s: %d (%.0f, %.0f), over 10 off the warrior, holds the warrior's threat %d (enemy %d)",
					c.name, n.ServerID, n.X, n.Z, n.Threats[me], n.CurrentEnemy)
			}
		}
	}

	// the control: a storm under the same row lies round its target
	r := newAreaRig(t)
	target := r.creature(2001, "fungal cavalier", 1009, 1000)
	byCaster := r.creature(2002, "fungal hunter", 997, 1000) // 3 off the caster, 12 off the target
	byTarget := r.creature(2003, "fungal hunter", 1013, 1000)
	storm := fireStorm()
	storm.Area = storm.Area.With(*heirloomRow)
	r.cast(t, storm, target.ServerID)
	if got := hits(byCaster, byTarget); !equalInts(got, []int{0, 36}) {
		t.Errorf("the storm under a target row: lost %v beside the caster and beside the target, want [0 36]", got)
	}
}

// isAreaTaunt: a harmful area of positive hate alone; not a storm, a hit with
// hate, a cone, a spell of one target, nor an area whose others take damage.
func TestWhatIsAnAreaTaunt(t *testing.T) {
	if s := tauntingShout(); !isAreaTaunt(&s) {
		t.Error("Taunting Shout is no area taunt")
	}
	for _, s := range []CastSpell{
		fireStorm(),
		spellOf(1, 1, "Sure Taunt", "Target, Increase Hate by 300"),
		spellOf(2, 1, "Hero's Shout", "Target, Decrease Hitpoints by 100, Increase Hate by 300, AOE"),
	} {
		if isAreaTaunt(&s) {
			t.Errorf("%q (%v) is an area taunt", s.Name, s.Area.Centre)
		}
	}
	cone := tauntingShout()
	cone.Area = cone.Area.With(AreaRule{Centre: AreaRuleCone})
	if isAreaTaunt(&cone) {
		t.Error("a cone is an area taunt")
	}
}

// A shout at a creature its caster cannot see is refused as any harmful spell
// is, its power and its cooldown kept (the owner, 2026-12-27: "taunted out of
// Line of sight and it took his power and put it on cooldown, but shouldnt
// work"): with nothing else within the shout, or nothing else in sight. With
// another creature in it and in sight it goes off for that one, and spares its
// target. The controls: the same target with no wall between them, and one
// whose own body stands over a low wall, are taunted.
func TestAShoutAtACreatureOutOfSightIsRefused(t *testing.T) {
	noResist(t)
	const target, other, human = 2001, 2002, uint32(0x70D898C6)
	SetModelRadii(map[uint32]float32{human: humanRadius})
	t.Cleanup(func() { SetModelRadii(nil) })
	low := sightBox{1002, -90000, -90000, 1002.5, 12.5, 90000} // over a man's head (11.7), under a giant's
	for _, c := range []struct {
		name        string
		ground      sightGround
		otherX      float32 // 0: no other
		size        float32
		begins      bool
		taunts, too bool // its target, the other
	}{
		{"behind a wall, alone", sightGround{wallAt(1002)}, 0, 1, false, false, false},
		{"behind a wall, another behind it too", sightGround{wallAt(1002)}, 1004, 1, false, false, false},
		{"behind a wall, another outside the shout", sightGround{wallAt(1002)}, 985, 1, false, false, false},
		{"behind a wall, another beside the warrior", sightGround{wallAt(1002)}, 996, 1, true, false, true},
		{"in sight, alone", sightGround{}, 0, 1, true, true, false},
		{"a giant over a low wall", sightGround{low}, 0, 12, true, true, false},
		{"a man behind a low wall", sightGround{low}, 0, 1, false, false, false},
	} {
		r := newAreaRig(t)
		r.p.Class = 0 // a warrior
		n := r.creature(target, "Deathfist prophet", 1006, 1000)
		n.ModelID, n.Size = int64(human), c.size
		var o *NPC
		if c.otherX != 0 {
			o = r.creature(other, "Deathfist slayer", c.otherX, 1000)
		}
		r.w.SetGround(c.ground)
		shout := tauntingShout()
		shout.CastTime, shout.PowerCost = 0, 90
		r.drain()
		power := r.p.Power
		began := r.w.StartCast(r.sess, shout, r.objectID(target), r.t0)
		if began != c.begins {
			t.Errorf("%s: began %v (body %.2f, told %q)", c.name, began, bodyScale(n), redLines(r.sess))
			continue
		}
		if !began {
			if r.p.Power != power || len(r.p.Lockouts) != 0 || r.p.Casting != nil {
				t.Errorf("%s: refused, and it cost %d power, %d lockouts, casting %v", c.name, power-r.p.Power, len(r.p.Lockouts), r.p.Casting != nil)
			}
			if red := redLines(r.sess); len(red) == 0 || red[len(red)-1] != castNotSeen {
				t.Errorf("%s: not told: %q", c.name, red)
			}
		}
		r.w.mu.Lock()
		r.w.castSystem(r.t0.Add(castLand))
		r.w.mu.Unlock()
		if got := n.Threats[r.p.ServerID] > 0; got != c.taunts {
			t.Errorf("%s: its target taunted: %v", c.name, got)
		}
		if got := o != nil && o.Threats[r.p.ServerID] > 0; got != c.too {
			t.Errorf("%s: the other taunted: %v", c.name, got)
		}
	}
}
