package entity

import (
	"testing"
	"time"
)

// A master class's OFF MOD and DEF MOD (cmcatalog's passives, CMEffects)
// count in the melee as a spell's do: the same figure from a mastery or a
// buff moves the player's roll on a creature, and a creature's on the
// player, alike, and the two add. None (the control) is as before.
func TestMasteryOffDefModsCountInMelee(t *testing.T) {
	npc := &NPC{Level: 40}
	mk := func() *Player { return &Player{Class: 0, Level: 40, Gear: Gear{WeaponDamage: 300, WeaponCond: 1}} }

	base := mk()
	_, _, high := playerMeleeRoll(base, npc)
	buff, cm, both := mk(), mk(), mk()
	buff.Mods.OffMod = 4
	cm.CMEffects[cmSlotOff] = 4
	both.Mods.OffMod, both.CMEffects[cmSlotOff] = 2, 2
	_, _, hb := playerMeleeRoll(buff, npc)
	_, _, hc := playerMeleeRoll(cm, npc)
	_, _, h2 := playerMeleeRoll(both, npc)
	if hb <= high || hc != hb || h2 != hb {
		t.Errorf("OFF 4: none %d, a buff's %d, a mastery's %d, 2+2 %d; want the three equal and above none", high, hb, hc, h2)
	}

	top := npcMeleeRollFor(npc, base).Top
	buff.Mods.DefMod = 3
	cm.CMEffects[cmSlotDef] = 3
	both.Mods.DefMod, both.CMEffects[cmSlotDef] = 1, 2
	tb, tc, t2 := npcMeleeRollFor(npc, buff).Top, npcMeleeRollFor(npc, cm).Top, npcMeleeRollFor(npc, both).Top
	if tb >= top || tc != tb || t2 != tb {
		t.Errorf("DEF 3: the creature's top none %v, a buff's %v, a mastery's %v, 1+2 %v; want the three equal and below none", top, tb, tc, t2)
	}

	// the figures a stat window and #stats show are the rolls'
	_, _, fhi, _, _, dhi := playerFigures(cm)
	_, _, bhi, _, _, bdhi := playerFigures(base)
	if fhi <= bhi || dhi >= bdhi {
		t.Errorf("figures with the mastery's mods: melee high %d (none %d), defence high %d (none %d)", fhi, bhi, dhi, bdhi)
	}
}

// An OFF or DEF mod on a creature counts in the melee (Expose's "Decrease
// Defensive Mod by 2"): a DEF mod of -2 on it raises the player's roll on it
// as the player's own OFF mod of 2 does, and a pet's hit; an OFF mod of -3
// lowers its roll on a player as the player's DEF mod of 3 does. A measured
// training dummy keeps its defence. None (the control) is as before.
func TestCreatureOffDefModsCountInMelee(t *testing.T) {
	until := time.Now().Add(time.Hour)
	p := &Player{Class: 0, Level: 40, Gear: Gear{WeaponDamage: 30, WeaponCond: 1}}
	plain := &NPC{Level: 40}
	exposed := &NPC{Level: 40, Effects: []*ActiveEffect{{SpellID: 901841, Until: until, Mods: StatMods{DefMod: -2}}}}

	_, low0, high0 := playerMeleeRoll(p, plain)
	_, low1, high1 := playerMeleeRoll(p, exposed)
	off := &Player{Class: 0, Level: 40, Gear: Gear{WeaponDamage: 30, WeaponCond: 1}, Mods: StatMods{OffMod: 2}}
	_, low2, high2 := playerMeleeRoll(off, plain)
	if high1 <= high0 || high1 != high2 || low1 != low2 {
		t.Errorf("on the exposed creature %d-%d, on a plain one %d-%d, with an OFF mod of 2 %d-%d; want the 2nd and 3rd equal, above the 1st", low1, high1, low0, high0, low2, high2)
	}
	if npcMeleeRollFor(exposed, p).Top != npcMeleeRollFor(plain, p).Top {
		t.Error("a DEF mod on a creature moved its own melee")
	}

	pet := &NPC{Level: 40, Owner: 1}
	last := func(n int) int { return n - 1 }
	if a, b := petMeleeHit(pet, plain, last), petMeleeHit(pet, exposed, last); b <= a {
		t.Errorf("a pet's top hit on the exposed creature %d, on a plain one %d", b, a)
	}

	weak := &NPC{Level: 40, Effects: []*ActiveEffect{{SpellID: 2, Until: until, Mods: StatMods{OffMod: -3}}}}
	def := &Player{Class: 0, Level: 40, Mods: StatMods{DefMod: 3}}
	if a, b, c := npcMeleeRollFor(plain, p).Top, npcMeleeRollFor(weak, p).Top, npcMeleeRollFor(plain, def).Top; b >= a || b != c {
		t.Errorf("the creature's top: plain %v, with an OFF mod of -3 %v, on a DEF mod of 3 %v; want the 2nd and 3rd equal, below the 1st", a, b, c)
	}
	if r := npcMeleeRoll(weak); r.Level != 40 {
		t.Errorf("its roll's level %d; want its own 40 (its con)", r.Level)
	}
	if a, b := npcHitOnPet(plain, pet, last), npcHitOnPet(weak, pet, last); b >= a {
		t.Errorf("its top hit on a pet: plain %d, weakened %d", a, b)
	}

	// a pet's own effects are not a creature's (creatureMods): nothing moves
	buffedPet := &NPC{Level: 40, Owner: 1, Effects: []*ActiveEffect{{SpellID: 3, Until: until, Mods: StatMods{OffMod: 5, DefMod: 5}}}}
	if buffedPet.attackLevel() != 40 || buffedPet.meleeDefenceAt(0) != targetDefence(buffedPet) {
		t.Error("a pet's effects moved it as a creature's")
	}

	dummy := &NPC{Level: 45, Dummy: TrainingDummy, Effects: []*ActiveEffect{{SpellID: 901841, Until: until, Mods: StatMods{DefMod: -2, OffMod: -2}}}}
	clean := &NPC{Level: 45, Dummy: TrainingDummy}
	_, _, hd := playerMeleeRoll(p, dummy)
	_, _, hc := playerMeleeRoll(p, clean)
	if hd != hc || npcMeleeRoll(dummy).Top != npcMeleeRoll(clean).Top {
		t.Errorf("a measured dummy under the mods: high %d, without %d", hd, hc)
	}
}

// Expose as a spell: a harmful def_mod of -2 lands on the creature and the
// caster's melee on it rolls higher than before it landed.
func TestExposeLandsAndCounts(t *testing.T) {
	noResist(t)
	c := newCaster(t)
	c.p.Class, c.p.Level = 0, 40
	c.p.Gear = Gear{WeaponDamage: 30, WeaponCond: 1}
	c.npc.Level, c.npc.HP, c.npc.MaxHP = 40, 5000, 5000
	_, _, before := playerMeleeRoll(c.p, c.npc)
	sp := wbSpell(9841, 40, 1, "Test Expose", `{"v":1,"scope":"target","target_type":"Enemy","harmful":true,"duration_s":30,"level":40,
		"effects":[{"id":"0001","kind":"def_mod","amount":-2}]}`)
	sp.Recast = 0
	c.land(t, sp, c.npcO, 0)
	if m := c.npc.creatureMods(); m.DefMod != -2 {
		t.Fatalf("the creature's DEF mod %+d; want -2", m.DefMod)
	}
	if _, _, after := playerMeleeRoll(c.p, c.npc); after <= before {
		t.Errorf("the caster's high on it %d, before Expose %d", after, before)
	}
}
