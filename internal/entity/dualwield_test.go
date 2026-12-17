package entity

import (
	"testing"
	"time"
)

// A one-handed weapon leaves a quad's other two strikes to the empty fist.
// The actual swing, not the character's potential to quad, decides this.
func TestQuadEmptySecondary(t *testing.T) {
	for _, class := range []int{0, 1, 4, 5, 6} {
		p := &Player{Class: class, Level: 60, Str: 400, Dex: 400, PrimaryType: 5}
		p.Swing = SwingFor(class, p.Level, [21]bool{14: true}, true, 5, 0)
		p.Gear = Gear{WeaponSlot: 14, WeaponDamage: 1012, WeaponCond: 1, MainProc: &WeaponProc{}}
		if len(swingHits(p.Swing.Kind)) != 4 {
			t.Fatalf("class %d lost its quad", class)
		}
		npc := &NPC{Level: 65}
		top := func(n int) int { return n - 1 }
		bare := &Player{Class: class, Level: 60, Str: 400, Dex: 400, Gear: Gear{BareHands: true, WeaponCond: 1}}
		weapon, fist := playerShotHit(p, npc, top), playerShotHit(bare, npc, top)
		if fist >= weapon {
			t.Fatalf("class %d: fist %d, weapon %d", class, fist, weapon)
		}
		t.Logf("class %d: weapon %d, fist %d", class, weapon, fist)
		for i, want := range []int{weapon, fist, weapon, fist} {
			p.RoundHits = i + 1
			got := playerShotHit(p, npc, top)
			if got != want || (handProcLocked(p, i+1) != nil) != (i%2 == 0) || (p.handType(i+1) == 5) != (i%2 == 0) {
				t.Errorf("class %d hit %d: got %d, type %d, proc %v; want %d", class, i+1, got, p.handType(i+1), handProcLocked(p, i+1) != nil, want)
			}
		}
	}
}

func TestDualWieldRollsByHand(t *testing.T) {
	main, off := &WeaponProc{Item: "blade"}, &WeaponProc{Item: "dagger"}
	p := &Player{Class: 6, Level: 60, Str: 400, Dex: 400, PrimaryType: 1}
	p.Swing = SwingFor(p.Class, p.Level, [21]bool{14: true, 15: true}, true, 1, 0)
	npc := &NPC{Level: 60}
	top := func(n int) int { return n - 1 }
	// Independent single-weapon rolls provide the expected hit from each hand.
	single := func(dmg int, cond float64) int {
		q := &Player{Class: 6, Level: 60, Str: 400, Dex: 400, Gear: Gear{WeaponSlot: 14, WeaponDamage: dmg, WeaponCond: cond}}
		return playerShotHit(q, npc, top)
	}
	for _, pair := range [][2]int{{1012, 163}, {163, 1012}, {1012, 1012}} {
		p.Gear = Gear{WeaponSlot: 14, WeaponDamage: pair[0], WeaponCond: 1, MainProc: main,
			OffArmed: true, OffType: 5, OffDamage: pair[1], OffCond: 0.5, OffProc: off}
		a, b := single(pair[0], 1), single(pair[1], 0.5)
		for i, want := range []int{a, b, a, b} {
			p.RoundHits = i + 1
			if got := playerShotHit(p, npc, top); got != want || handProcLocked(p, i+1) != []*WeaponProc{main, off}[i%2] {
				t.Errorf("%v hit %d: got %d, want %d with its own proc", pair, i+1, got, want)
			}
		}
	}
	// Swap only the off-hand type under a pierce debuff.
	npc.Effects = []*ActiveEffect{{Name: "Rakish Assault", Until: time.Now().Add(time.Minute), Mods: StatMods{Pierce: -50}}}
	for hit := 1; hit <= 4; hit++ {
		p.RoundHits = hit
		p.Gear.OffType = 1
		want := playerShotHit(p, npc, top)
		if hit%2 == 0 {
			want = want * 150 / 100
		}
		p.Gear.OffType = 5
		if got := playerShotHit(p, npc, top); got != want {
			t.Errorf("piercer hit %d: got %d, want %d", hit, got, want)
		}
	}
}

func TestQuadFistDoesNotWearPrimary(t *testing.T) {
	r := newWearRig(t)
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	p := r.p
	p.Swing = SwingFor(4, 60, [21]bool{14: true}, true, 1, 0)
	p.Gear.OffArmed, p.Gear.OffItem = false, 0
	before := r.hp(wearMainID)
	r.w.wearWeaponLocked(p, 2, 400)
	if r.hp(wearMainID) != before {
		t.Error("bare fist wore the primary")
	}
	r.w.wearWeaponLocked(p, 3, 400)
	if r.hp(wearMainID) >= before {
		t.Error("primary hit did not wear its weapon")
	}
}

func TestDualWieldFormulaAndPreview(t *testing.T) {
	w := NewWorld()
	writeFormulas(t, w, "formulas:\n  player_melee: 'weapon_dmg + weapon_cond * 100 + weapon_type * 10000'\n")
	p := &Player{Class: 4, Level: 60, PrimaryType: 1, Gear: Gear{WeaponDamage: 1012, WeaponSlot: 14, WeaponCond: 1,
		OffArmed: true, OffType: 5, OffDamage: 163, OffCond: 0.5}}
	p.Swing = SwingFor(4, 60, [21]bool{14: true, 15: true}, true, 1, 0)
	in := dmgIn{src: srcPlayer, kind: dkMelee, ap: p, dn: &NPC{Level: 60}}
	_, lo, hi, _, _, _ := playerFigures(p)
	for i, want := range []int{11112, 50213, 11112, 50213} {
		p.RoundHits = i + 1
		if got := w.formulaDamage(1, in); got != want {
			t.Errorf("formula hit %d: got %d, want %d", i+1, got, want)
		}
		if _, a, b, _, _, _ := playerFigures(p); a != lo || b != hi {
			t.Error("stat window followed the last swing")
		}
	}
	p.Gear = Gear{WeaponDamage: 1012, WeaponSlot: 14, WeaponCond: 1}
	if got, want := w.formulaDamage(1, in), handToHandDMG(60)+100; got != want {
		t.Errorf("fist formula got %d, want %d", got, want)
	}
}

func TestQuadAndShortRoundHands(t *testing.T) {
	for _, tc := range []struct{ class, level, slot, extra, hits int }{
		{4, 60, 14, 17, 2}, {4, 60, 14, 20, 2}, {4, 60, 16, 0, 2}, {4, 34, 14, 0, 2},
		{2, 60, 14, 0, 2}, {3, 60, 14, 0, 2}, {9, 60, 14, 0, 1}, {13, 60, 14, 0, 1},
	} {
		var worn [21]bool
		worn[tc.slot] = true
		if tc.extra != 0 {
			worn[tc.extra] = true
		}
		p := &Player{Class: tc.class, Level: tc.level, Gear: Gear{WeaponSlot: tc.slot, WeaponTwoHanded: tc.slot == 16, WeaponDamage: 700, WeaponCond: 1}}
		p.Swing = SwingFor(tc.class, tc.level, worn, true, 1, 0)
		if got := len(swingHits(p.Swing.Kind)); got != tc.hits {
			t.Errorf("%+v: %d hits", tc, got)
		}
		for hit := 1; hit <= tc.hits; hit++ {
			if d, _, _ := p.meleeWeaponAt(hit); d != 700 {
				t.Errorf("%+v: hit %d uses %d DMG", tc, hit, d)
			}
		}
	}
	p := &Player{Class: 4, Level: 60, Gear: Gear{BareHands: true, WeaponCond: 1}}
	p.Swing = SwingFor(4, 60, [21]bool{}, false, 0, 0)
	if len(swingHits(p.Swing.Kind)) != 4 {
		t.Fatal("unarmed monk lost quad")
	}
	for hit := 1; hit <= 4; hit++ {
		if d, _, _ := p.meleeWeaponAt(hit); d != handToHandDMG(60) {
			t.Errorf("bare hit %d uses %d DMG", hit, d)
		}
	}
}
