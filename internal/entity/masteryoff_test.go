package entity

import "testing"

func TestMasteryOffWeaponRolls(t *testing.T) {
	const classRogue = 6
	cat := &cmCatalog{byID: map[int]*CMRank{1: {ID: 1}, 2: {ID: 2}}}
	cat.byID[1].Effects[cmSlotOff] = 1
	cat.byID[2].Effects[cmSlotOff] = 3
	for _, class := range []int{classRanger, classMonk, classRogue, classWarrior} {
		p := &Player{Class: class, Level: 60, BaseStr: 175, BaseDex: 190, BaseWis: 180,
			Gear: Gear{WeaponDamage: 410, WeaponCond: 1}, CMs: map[int]int{1: 1, 2: 1}}
		p.refreshCMLocked(cat)
		p.RecalcStats(true)
		check := func(stage string, off int) {
			t.Helper()
			for _, kind := range []int{5, swingRange4} {
				if kind == swingRange4 && class != classRanger {
					continue
				}
				p.Swing.Kind = kind
				plain := &Player{Class: class, Level: p.Level, Str: p.Str, Dex: p.Dex, Wis: p.Wis, Gear: p.Gear, Swing: p.Swing}
				for _, roll := range []func(int) int{func(int) int { return 0 }, func(n int) int { return n - 1 }} {
					got := playerShotHit(p, &NPC{Level: 60}, roll)
					want := playerShotHit(plain, &NPC{Level: 60 - off}, roll)
					if got != want {
						t.Errorf("%s class %d swing %d: got %d, want %d for OFF %+d", stage, class, kind, got, want, off)
					}
				}
			}
		}
		check("two ranks", 4)
		p.Mods.OffMod = 2
		check("buff", 6)
		p.Mods.OffMod = -4
		check("cancelled", 0)
		delete(p.CMs, 2)
		p.refreshCMLocked(cat)
		check("rank removed", -3)
		p.Relive = &ReliveState{}
		p.refreshCMLocked(cat)
		check("masteries asleep", -4)
	}
}

func TestMasteryOffTargetLevels(t *testing.T) {
	p := &Player{Class: classWarrior, Level: 60, Gear: Gear{WeaponDamage: 410, WeaponCond: 1}}
	for _, n := range []*NPC{{Level: 1}, {Level: 45, Dummy: TrainingDummy}} {
		p.CMEffects[cmSlotOff] = 0
		f, l, h := playerMeleeRoll(p, n)
		p.CMEffects[cmSlotOff] = 8
		if floor, low, high := playerMeleeRoll(p, n); floor != f || low != l || high != h {
			t.Errorf("level %d: OFF changed fixed roll %d/%d/%d to %d/%d/%d", n.Level, f, l, h, floor, low, high)
		}
	}
}

func TestMasteryOffDamagePaths(t *testing.T) {
	w := NewWorld()
	p := &Player{Class: classRanger, Level: 50, Gear: Gear{WeaponDamage: 320, WeaponCond: 1}}
	p.CMEffects[cmSlotOff], p.Mods.OffMod = 3, 2
	n := &NPC{Level: 50}
	top := func(k int) int { return k - 1 }
	plain := &Player{Class: p.Class, Level: p.Level, Gear: p.Gear}
	want := playerMeleeHit(plain, &NPC{Level: 45}, top)
	hit := func() int {
		raw, parts, arrows := playerShotParts(p, n, top)
		return w.playerShotFormulaLocked(p, n, raw, raw, parts, arrows)
	}
	writeFormulas(t, w, "formulas:\n  npc_melee: 17\n")
	w.SetDamageFormulaMode(FormulaLive)
	if got := hit(); got != want {
		t.Errorf("NPC-only file: got %d, want %d", got, want)
	}
	writeFormulas(t, w, "formulas:\n  player_melee: '100 * a_cm_offmod + a_effect_offmod'\n")
	w.SetDamageFormulaMode(FormulaShadow)
	if got := hit(); got != want {
		t.Errorf("shadow: got %d, want %d", got, want)
	}
	w.SetDamageFormulaMode(FormulaLive)
	if got := hit(); got != 302 {
		t.Errorf("custom inputs: got %d, want 302", got)
	}
}
