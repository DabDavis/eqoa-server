package entity

// Pets on the operator's melee formulas (dmgformula.go; the file's options:
// pets: formula), asked for by Jibrish, 2026-12-22.
//
// A file that says so has its npc_melee run on a creature's melee hit on a
// pet or a mercenary, and its player_melee on a pet's or a mercenary's melee
// hit on a creature (unless it has a pet_melee or merc_melee of its own), so
// that all of them fight by the rule players do. What those formulas read of
// a petstats pet is its row's: weapon_dmg its weapon's (its second weapon's
// on every other hit), its stats and AC with what its effects add, its OFF
// and DEF MOD as a_cm_offmod and d_cm_defmod. A charmed creature hits as the
// creature it is: npc_melee. The formula's figure takes the built-in's place,
// and with it every share of the balance and of the pet's row (melee_pct).
//
// Without the option (pets: builtin, or none) all of it is as it was.

const (
	petsBuiltin = "builtin"
	petsFormula = "formula"
)

// coverPets gives a pet's and a merc's melee the player's formula, in a set
// whose file has pets on the formulas, where they have none of their own.
func (set *dmgFormulaSet) coverPets() {
	if !set.pets {
		return
	}
	for _, s := range []dmgSource{srcPet, srcMerc} {
		if set.paths[s][dkMelee] == nil {
			set.paths[s][dkMelee] = set.paths[srcPlayer][dkMelee]
		}
	}
}

// formulaOnPet is a creature's melee hit of n on a pet or a mercenary under
// the operator's npc_melee; n when the file leaves pets to the built-in.
func (w *World) formulaOnPet(npc, pet *NPC, n int) int {
	in := dmgIn{src: srcNPC, kind: dkMelee, an: npc, dn: pet, raw: n}
	if pet.isMerc() {
		in.dp = pet.merc.body // its class, level, armour and stats, as a player's
	}
	return w.formulaPets(n, &in)
}

// formulaByCharmed is a charmed creature's melee hit of n on a creature, as
// formulaOnPet.
func (w *World) formulaByCharmed(pet, t *NPC, n int, owner *Player) int {
	return w.formulaPets(n, &dmgIn{src: srcNPC, kind: dkMelee, an: pet, dn: t, owner: owner, raw: n})
}

// formulaPetInDuel is a pet's melee hit of n in a duel or a fight between
// players, on the stand-in of its foe's level that the built-in hit has too
// (duelStandIn): the duel's own share comes after it, as after the built-in.
func (w *World) formulaPetInDuel(owner *Player, pet *NPC, level, n int) int {
	foe := duelStandIn(level)
	if pet.Charm != nil {
		return w.formulaByCharmed(pet, foe, n, owner)
	}
	return w.formulaPets(n, &dmgIn{src: srcPet, kind: dkMelee, an: pet, dn: foe, owner: owner, raw: n})
}

func (w *World) formulaPets(n int, in *dmgIn) int {
	sn := w.formulaSnap()
	if sn.set == nil || !sn.set.pets {
		return n
	}
	x, rec := w.formulaBeginOn(sn, n, in)
	w.formulaFinish(rec, x, mitSnap{})
	return x
}

// petWeapon is the damage of the weapon a petstats pet's hit is with, its
// second one's on the 2nd and 4th hits of a round (sheetMeleeHit's); 0 for
// anything else.
func petWeapon(n *NPC) int {
	if n == nil || n.sheet == nil {
		return 0
	}
	if n.sheet.Wpn2Dmg > 0 && n.RoundHits%2 == 0 && n.RoundHits > 0 {
		return n.sheet.Wpn2Dmg
	}
	return n.sheet.Wpn1Dmg
}

// petSheetStat is whether a petstats pet's row has the stat (petStat).
func petSheetStat(s Stat) bool {
	switch s {
	case StatStr, StatSta, StatAgi, StatDex, StatWis, StatInt, StatCha, StatAC:
		return true
	}
	return false
}

// sideOwnMods is the OFF and DEF MOD a side has of its own beside its
// effects': a player's masteries' (sideCMMods), a petstats pet's row's.
func sideOwnMods(p *Player, n *NPC) (off, def int) {
	if p == nil && n != nil && n.sheet != nil {
		return n.sheet.OffMod, n.sheet.DefMod
	}
	return sideCMMods(p)
}

// defenderStat is the defender's stat (sideStat). A creature with no numbers
// of its own that a creature hits (a charmed one, a guard's foe) stands with
// what the built-in gives it: ten AC a level and its level in AGI
// (npcHitOnPet), and what its effects add.
func (in *dmgIn) defenderStat(s Stat) int {
	n := sideStat(in.dp, in.dn, s)
	if in.src != srcNPC || in.dp != nil || in.dn == nil || in.dn.sheet != nil {
		return n
	}
	switch s {
	case StatAC:
		return n + 10*in.dn.Level
	case StatAgi:
		return n + in.dn.Level
	}
	return n
}
