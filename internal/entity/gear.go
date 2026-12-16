package entity

// Gear is what the worn items add, by the stat ids an item's stat list
// carries (handlers' itemPatternStats): the client's GetStatTotal sums them
// the same way, over every item whose equip slot is not -1, onto the stat
// channel's base half. On the reference server the stat channel's totals (bytes 0-27,
// 56, 88-111) are the base stats plus exactly these plus the spells', the
// maximum hit points the base maximum plus the worn items' hit points
// (stat 8), and the maximum power the power of all the stats plus the
// worn items' (stat 10), measured 2026-10-21.
type Gear struct {
	Str, Sta, Agi, Dex, Wis, Int, Cha int
	MaxHP, MaxPower                   int // stats 8 and 10
	AC                                int // 14
	// PoTItems and HoTItems are each worn item's PoT and HoT (13, 12: CLIENT's
	// stat ids, handlers' itemPatternStats), as ItemCredit counts them
	// (regen.go), not summed
	PoTItems, HoTItems     []int
	PR, DR, FR, CR, LR, AR int // 22-27
	// WeaponDamage is the swinging weapon's itempattern.weapondamage (the
	// tooltip's DMG), 0 for none: the main hand's or the two-hander's, else
	// the ranged weapon's (handlers' wornGear); WeaponCond its condition (hit
	// points over their most, 1 when the item holds none) and
	// WeaponTwoHanded whether it takes both hands. WeaponSlot is the equip
	// slot it is worn in (14, 16 or 18; 0 none) and WeaponType its attack
	// type. The player's melee rolls on them (offence.go).
	WeaponDamage    int
	WeaponCond      float64
	WeaponTwoHanded bool
	WeaponSlot      int
	WeaponType      int
	// RangedDamage and RangedType are the item in the ranged slot's (18)
	// itempattern.weapondamage and attack type, 0 for none, whatever the
	// hands hold (a bow's shot rolls on WeaponDamage: offence.go; these are
	// the damage formulas' inputs alone, dmgformula.go)
	RangedDamage, RangedType int
	// BareHands: no weapon in the hands (equip slots 14, 15 and 16; a shield
	// or an item held is none) and nothing in the ranged slot (18), where a
	// monk's melee rolls on its hand to hand (offence.go)
	BareHands bool
	// Shields are the worn items that answer a creature's melee hit on their
	// wearer (wornshield.go: the Breastplate of the Anointed, Splendor)
	Shields []WornShield
	// MainProc is the swinging weapon's proc (weaponproc.go), OffProc the off
	// hand's (equip slot 15), nil for none; OffArmed: a weapon in the off
	// hand, which makes every second hit of a round; OffType that weapon's
	// attack type (its hits' melee kind: workbookmore.go handType)
	MainProc, OffProc *WeaponProc
	OffArmed          bool
	OffType           int
	// Armor is the kind of armour on the chest (a robe: cloth), for a race shown in another body
	// by it (armorbody.go)
	Armor ArmorKind
	// SpeedPct is the worn items' own run speed, a percent of the base run
	// (itemspeed.go)
	SpeedPct float64
	// HeroicRelics are the equipped reward patterns.
	HeroicRelics []int
	// Pieces are the worn items one by one, with their hit points and what
	// they list (durability.go: the sums above are theirs at their worth);
	// WeaponItem and OffItem the rows (charinventory.itemid) of the swinging
	// weapon and of the off hand's weapon, 0 for none
	Pieces              []WornPiece
	WeaponItem, OffItem int
}

// Add puts one worn item's stats, by stat id, into the sums.
func (g *Gear) Add(id, v int) {
	switch id {
	case 0:
		g.Str += v
	case 1:
		g.Sta += v
	case 2:
		g.Agi += v
	case 3:
		g.Dex += v
	case 4:
		g.Wis += v
	case 5:
		g.Int += v
	case 6:
		g.Cha += v
	case 8:
		g.MaxHP += v
	case 10:
		g.MaxPower += v
	case 12: // HoT (CLIENT's word 240)
		if v > 0 {
			g.HoTItems = append(g.HoTItems, v)
		}
	case 13: // PoT (word 241)
		if v > 0 {
			g.PoTItems = append(g.PoTItems, v)
		}
	case 14:
		g.AC += v
	case 22:
		g.PR += v
	case 23:
		g.DR += v
	case 24:
		g.FR += v
	case 25:
		g.CR += v
	case 26:
		g.LR += v
	case 27:
		g.AR += v
	}
}

// RecalcStats puts the player's stats back together from the base stats,
// the worn items and the level: the stats it has (base and gear, each
// within the level's stat cap, StatCap; what spells add stays in Mods), the
// maxima from them (CalculateMaxHP of all the stamina, CalculateMaxPower of
// all the stats, each with the gear's own), the AC and the resists (a
// player's base, PlayerBaseResist, and the gear's, the masteries' and the
// WIS's, wisResist). Hit
// points and power are kept, within the new maxima; fill brings them to the
// maxima (a login).
func (p *Player) RecalcStats(fill bool) {
	p.rescaleWereForms() // a were form's stats by the level (werescale.go)
	g := &p.Gear
	c := &p.CMEffects // what its masteries give (cmbuy.go)
	p.Str = p.capStat(StatStr, p.BaseStr+g.Str+c[0])
	p.Sta = p.capStat(StatSta, p.BaseSta+g.Sta+c[1])
	p.Agi = p.capStat(StatAgi, p.BaseAgi+g.Agi+c[2])
	p.Dex = p.capStat(StatDex, p.BaseDex+g.Dex+c[3])
	p.Wis = p.capStat(StatWis, p.BaseWis+g.Wis+c[4])
	p.Int = p.capStat(StatInt, p.BaseInt+g.Int+c[5])
	p.Cha = p.capStat(StatCha, p.BaseCha+g.Cha+c[6])
	p.MaxHP = p.maxHPFor(p.Sta) + g.MaxHP + c[cmSlotHP]
	p.MaxPower = CalculateMaxPower(p.Level, p.Class, p.Str, p.Sta, p.Agi, p.Dex, p.Wis, p.Int, p.Cha) + g.MaxPower + c[cmSlotPower]
	p.AC = g.AC + c[cmSlotAC]
	wr := wisResist(p.Wis) // every 7 WIS, 1 to each resist (wisResist)
	if !p.mercBody {
		wr += PlayerBaseResist // a player's base, not a merc's
	}
	p.PoisonR, p.DiseaseR, p.FireR = g.PR+c[cmSlotPR]+wr, g.DR+c[cmSlotDR]+wr, g.FR+c[cmSlotFR]+wr
	p.ColdR, p.LightningR, p.ArcaneR = g.CR+c[cmSlotCR]+wr, g.LR+c[cmSlotLR]+wr, g.AR+c[cmSlotAR]+wr
	// The old OFF/DEF placeholders (stats.go), which nothing rolls on any
	// more: an NPC's melee is defence.go's on the AC and AGI, the player's
	// offence.go's on the worn weapon (Gear). A mastery's OFF/DEF MOD shows
	// here and counts in the melee as a spell's does (workbookmore.go
	// meleeOffMod).
	p.OffMod = CalculateOffMod(p.BaseStr, p.BaseDex, p.Level) + c[cmSlotOff]
	p.DefMod = CalculateDefMod(50, p.BaseAgi, p.Level) + c[cmSlotDef]
	p.WeaponDamage = p.Level / 3
	if fill {
		p.HP, p.Power = p.MaxHPNow(), p.MaxPowerNow()
	} else {
		p.HP, p.Power = min(p.HP, p.MaxHPNow()), min(p.Power, p.MaxPowerNow())
	}
}

// PlayerBaseResist is every player's own share of each of the six resists,
// before its WIS's, gear's, masteries' and spells' (the owner, 2026-12-10,
// Heirloom 4337: "set it to 35 base for players (of 315), and then their
// wisdom applies on top of the base aka 7wis = 1 to all resists"). The
// resists still count to ResistCap (resist.go). Players alone: a merc's body
// (newMercBody), tuned on its gear (MercTankResists), has none. Until then a player had no
// base: the character sheet's 40 (CLIENT adds 40 and a seventh of WIS to
// every resist it shows) was the client's alone, which the stat channel's
// words have taken back out since 2026-12-06 (statesync.go).
const PlayerBaseResist = 35

// wisResistPer is the WIS that adds a point to every resist: the beta's stat
// sheet's (betaformula.webp, adopted by the owner 2026-11-11: "Every 7 points
// of Wisdom adds 1 to all of your resistance").
const wisResistPer = 7

// wisResist is what a WIS adds to each of the six resists: a point for each
// whole wisResistPer (WIS 100: 14; 300: 42). The resists then count to
// ResistCap as any (resist.go).
func wisResist(wis int) int {
	return max(wis, 0) / wisResistPer
}

// wisResistNow is what the WIS the player has now adds to each resist beyond
// what its own WIS (base, gear and masteries: RecalcStats's) puts in the
// resists: a WIS buff's or debuff's share (StatNow).
func (p *Player) wisResistNow() int {
	return wisResist(p.StatNow(StatWis)) - wisResist(p.Wis)
}

// BaseMaxHP is the stat channel's base maximum hit points (byte 148) as
// the reference server sends it: what all the stamina gives, the worn and the spells'
// included, without anything's own hit points.
func (p *Player) BaseMaxHP() int {
	return p.maxHPFor(p.StatNow(StatSta))
}

// maxHPFor is CalculateMaxHP for the player with a stamina, its masteries'
// HP FACTOR on the class's (Hearty: "Hearty increases your hit points").
func (p *Player) maxHPFor(sta int) int {
	return calculateMaxHPFactor(p.Level, hpFactor(p.Class)+p.CMEffects[cmSlotHPFactor], sta)
}

// BaseMaxPower is the stat channel's base maximum power (byte 156) as
// the reference server sends it: what the base stats alone give.
func (p *Player) BaseMaxPower() int {
	return CalculateMaxPower(p.Level, p.Class, p.BaseStr, p.BaseSta, p.BaseAgi, p.BaseDex, p.BaseWis, p.BaseInt, p.BaseCha)
}

// SetGear gives the player what its worn items add and recalculates its
// stats (fill: hit points and power to the maxima, as at a login).
func (w *World) SetGear(id EntityID, g Gear, fill bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if p, ok := w.Players[id]; ok {
		speed := p.SpeedNow()
		if !w.heroicMarks {
			g.HeroicRelics = nil
		}
		w.mergeWearLocked(p, &g) // its items' wear not written yet (durability.go)
		p.Gear = g
		p.RecalcStats(fill)
		p.ArmorBody = w.armorBodyLocked(p) // armorbody.go
		if s := p.SpeedNow(); s != speed { // a worn item's own speed on or off (itemspeed.go)
			if sess := w.findSessionByEntityIDLocked(p.ServerID); sess != nil {
				sendPlayerSpeed(sess, s)
			}
		}
	}
}

// fillOnDing fills hit points and power to their maxima now (buffs counted)
// and sends the stat channel at the next tick, as a level gained did in the
// live game (the owner, 2026-11-11: "if you ding'd you went full hp and
// mana"). A dead player is left as it is. Only a real level gain calls it,
// never mastery points at the cap.
func (p *Player) fillOnDing() {
	if p.HP <= 0 {
		return
	}
	p.HP, p.Power = p.MaxHPNow(), p.MaxPowerNow()
	p.StatsDirty = true
}
