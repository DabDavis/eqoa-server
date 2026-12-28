package entity

import (
	"log"
	"math"
	"slices"
	"sort"
	"time"
)

// merccast.go — a merc's spells and arts (merc.go): its class's book up to
// its level (the kit's: SimBookFromDB, every spell its levels give a player of
// the class, no mastery's, epic's or master class's), each cast as a player
// casts it: its own cast time, landing castLand after it, its lockout (cast
// time, recast and castLockoutExtra from its start) before it is cast again,
// the arts' global cooldown (balance.go) between two arts, its power paid as
// it begins, its 0x00B1 from the merc to everyone who sees it, its figures a
// player's of the merc's stats and level (cast.go's spellAmount on its body).
//
// Each turn the merc not already casting looks, in order, for:
//   - a heal (mercHealTurnLocked): what it heals is its owner's alone
//     (mercOwnTeamLocked): itself, its owner and its owner's other mercs,
//     alive in its world, never another player of its owner's group or raid,
//     nor their mercs, unless it is aggressive (GM ticket 2025, merccall.go:
//     its heals reach its group mates and their mercs, in a raid those of its
//     owner's group number); its buffs reach its whole group on assist too
//     (the buff's turn below) (the owner, 2026-11-13: "the mercs that belong to a
//     player only can effect that player and their mercs, not the whole
//     raid"; from 2026-11-12 to then its heals went to the whole raid, "let
//     mercs heal raid members"); a healer heals one below mercHurtPct of
//     its hit points (a heal over time it has not put on it, else a heal; a
//     group heal when two or more are in its reach), one below
//     mercEmergencyPct first with its biggest heal; any other class with a
//     heal in its book (a paladin's, a ranger's) only one below
//     mercEmergencyPct. The one it heals is the worst off of those its heals
//     reach and it sees (sight.go, as a player's heal: petition 1243), the
//     next when one is out of reach or sight. A heal lands only on one it
//     still sees, a group heal on those of its own in reach it sees (its
//     buffs are not held to its sight). A beneficial spell of a merc lands on
//     those it may be cast for alone (mercLandLocked, mercHelpLocked:
//     mercSpellTeamLocked); a player's group spell still reaches the mercs of
//     the caster's group (groupMercsLocked). Never a player in a duel, in Mr.
//     Moogie's challenge or flagged for PvP (ownfight.go: no help in a fight
//     that is a player's own). Pets: its own pet it tends (mercpetbuff.go);
//     its owner's pet and its owner's other mercs' pets are its owner's, so
//     the rule allows them, but it has never tended them and still does not;
//   - a power gift (mercPowerTurnLocked: the enchanter's Boon path, Power
//     Jet to Power Boon and Ahrianna's Blessed Boon, a bard's Power Ballad):
//     power now for the one of its heals' team (mercHealTeamLocked, itself
//     left out: the line is power for others) lowest in its share of power,
//     under mercPowerGiftPct, a body with no power never; its best gift that
//     is ready and reaches it, in its sight, held while its heals are held
//     (Heirloom petition 2551, Kang: "boon path Enchanter Merc does not have
//     any of the boon spells. Probly why it sucks at giving power"); a
//     group's gift first with two or more low, then an enchanter's power
//     burst (mercpower.go);
//   - with no pet of its own out, its summoning (mercpet.go);
//   - its pet's heal when it is hurt, then its pet's buffs, the best of
//     each line kept on it (mercpetbuff.go);
//   - out of a fight, a buff (mercBuffTurnLocked): the best rank of each line
//     its book holds of what lasts mercBuffLasts or more, on itself (a self
//     buff, or one of a target's its owner already has), its owner (one of a
//     target's), its owner's other mercs, then on assist or aggressive, in a
//     group that is no raid, its group's other players and their mercs (one
//     of a target's, after itself: mercMateLacksLocked, Heirloom petition
//     2904; a GM's request of 2026-11-28, merccall.go) or its group (one of
//     the group's that any of those lacks), while half its power or more is
//     left; each line's best alone, the kinds of line across (mercBestBuffs),
//     none far beneath its level (mercBuffFloor), none another merc's cast (or
//     its own) already brings (mercBuffComingLocked: the mercs of one owner,
//     or of one group, buff each of it once), and none again within
//     mercMateBuffAgain on one past its owner's own;
//   - a tank's taunt (mercTauntTurnLocked): its target's hate on itself by
//     its book's taunts (a hate line: Taunt, Provoke, the Pillars), the best
//     that is ready, while its target fights another than itself (one of its
//     team, or none yet); and when its target already fights it, the nearest
//     creature fighting another of its team, which it takes on and taunts
//     (the owner: "if tank they taunt"). A target that fights it already is
//     held: no taunt, its power for its attacks (the owner, 2026-11-11: "lets
//     make melee/tanks use their damage abilities also"; until then a tank
//     taunted on every cooldown, and its taunts, Bait to Rage of Zek, ran its
//     power out: a level 60 warrior's 5,650 in a minute, its strikes waiting);
//     with the taunt setting above 0 a holding tank keeps a lead, and its
//     attacks and debuffs leave a round of its quick taunts' power
//     (mercholdtaunt.go);
//   - a group power tap (mercTapTurnLocked: the necromancer's Power path),
//     only with one of its team low on power, before its debuffs and its
//     attacks (mercpower.go);
//   - its attacks at its target (mercAttackTurnLocked): its damage over time
//     kept up (cast again only once the one it put on is about to run out),
//     then its biggest hit that is ready. A healer casts them only when
//     offensive (/merc offensive; defensive, the default, it heals and buffs
//     alone: the owner, 2026-11-12), with no team mate hurt (its heal turn
//     comes first) and mercHealerSpare of its power left; a caster keeps its
//     power for its best: a lesser spell only while what is left after it
//     pays for the best one (the owner: "casters keep their power for their
//     best spells (don't spam to empty)"). A caster or a healer below
//     mercThriftyBelow of its power casts the hit that does the most for its
//     power instead (mercThrifty: the owner, 2026-11-11, "magician mercs need
//     to cast spells for damage like the necro").
//
// What a merc's book holds that it never casts (mercSkips): a summoning, a
// charm, an illusion, a gate or a trip, a resurrection, invisibility, a run
// speed, a size, a cure, a stance, a power ceiling, a pickpocket, a lull, a
// call of a player, a reagent's or an item's, a backstab, a spell for animals
// or summoned creatures alone, a harmful area spell (it pulls what its owner
// did not ask for), a pet's and a corpse's spell; and a harmful spell that
// hits nothing but holds (a root, a snare alone). A spell for undead alone goes
// only at undead.
//
// A debuff (useDebuff: a stat, armour or a resist taken down for its time, no
// hit; Heirloom petition 3704, Tims: "sha mystic mercs dont get mca debuff",
// the owner, 2026-11-30: "yes to tim"), until then never cast (the Mystic's
// Umbral Curse, the shaman's Crippled Arms, the enchanter's Paralytic line):
// the merc keeps it up on its target (mercDebuffTurnLocked) after its heals and
// a tank's taunt, before its attacks, defensive or not, as a healer while
// mercHealerSpare of its power is left; once on a target, and again only when
// it is about to run out, and never while the target carries it or a stronger
// one of its line from anyone (mercDebuffUpLocked).

// The merc's heal thresholds and spare power (ours: EverQuest's mercenaries
// heal a little below three quarters).
const (
	// mercHurtPct is the share of its hit points below which a healer heals
	// a team mate
	mercHurtPct = 70
	// mercEmergencyPct is the share below which any merc with a heal heals,
	// a healer first with its biggest
	mercEmergencyPct = 40
	// mercHealerSpare is the share of its power a healer keeps for its heals:
	// it casts at its owner's foe only above it (70 until 2026-11-11, when a
	// cleric that had buffed and healed never had it in a fight again: none
	// of its hits in a minute's fight at 30 or 60)
	mercHealerSpare = 40
	// mercBuffSpare: a merc buffs out of a fight only with this share of its
	// power or more
	mercBuffSpare = 50
	// mercPowerGiftPct is the share of its power below which a merc gives one
	// of its team its power gift (mercPowerTurnLocked)
	mercPowerGiftPct = 60
)

// mercBuffLasts is the least a buff lasts for a merc to keep it up out of a
// fight: a long one (a 30 minute AC buff, a 10 minute skin), not a fight's
// two minutes.
const mercBuffLasts = 5 * time.Minute

// mercUse is what a merc casts a spell for.
type mercUse uint8

const (
	useNone      mercUse = iota
	useNuke              // a hit at a creature: an art or a spell
	useDoT               // damage over time at a creature
	useTaunt             // hate at a creature (its damage too)
	useHeal              // a heal of one
	useHoT               // a heal over time of one
	useGroupHeal         // a heal of the group, now or over time
	useBuff              // what lasts on a friend: itself, one or the group
	usePower             // power now for one of its team, or its group
	useSelfPower         // power now for itself alone (a wizard's Harvest): mercSelfPowerTurnLocked
	useDebuff            // what lasts on a creature and hurts nothing: a stat, armour or resist taken down (mercDebuffTurnLocked)
	usePowerTap          // a creature's power drained to the group, no damage: mercTapTurnLocked
)

// MercUseName is what a merc casts a spell for, in words ("" for a spell it
// never casts): the handlers' real-data test's.
func MercUseName(s *CastSpell) string {
	return mercUseOf(s).name()
}

// name is the use in words, "" for useNone.
func (u mercUse) name() string {
	return [...]string{useNone: "", useNuke: "hit", useDoT: "damage over time", useTaunt: "taunt", useHeal: "heal",
		useHoT: "heal over time", useGroupHeal: "group heal", useBuff: "buff", usePower: "give power",
		useSelfPower: "own power", useDebuff: "debuff", usePowerTap: "power tap"}[u]
}

// MercBuffsKept is the buffs a merc of the kit keeps up, as its book holds
// them (mercBook: each line's best, none far beneath its level): the
// handlers' real-data test's.
func MercBuffsKept(kit MercKit) []*CastSpell {
	ms := &mercState{kit: kit, body: newMercBody(1, &kit)}
	var out []*CastSpell
	for _, sp := range ms.mercBook() {
		if sp.use == useBuff {
			out = append(out, sp.s)
		}
	}
	return out
}

// atFoe is whether the use is cast at a creature.
func (u mercUse) atFoe() bool {
	return u == useNuke || u == useDoT || u == useTaunt || u == useDebuff || u == usePowerTap
}

// mercSkips is whether a merc never casts the spell (the file's doc).
func mercSkips(s *CastSpell) bool {
	d := &s.Def
	switch {
	case s.Travel != nil || s.Familiar != nil || d.Summons() || d.Charms() || d.FormKind != FormNone || d.Resurrects() > 0,
		d.Reagent != "" || d.Backstab || d.TargetKind != "" || d.Stance || len(d.Items) > 0,
		s.Scope == 3 || s.Scope == 4,
		d.Harmful && s.Area.Centre != AreaNone && !(s.MercSplash && s.Area.Centre == AreaOnTarget):
		return true
	}
	for _, e := range d.Effects {
		switch e.Kind {
		case EffectGate, EffectSummon, EffectCharm, EffectIllusion, EffectEndIllusion, EffectResurrect, EffectInvis, EffectHide,
			EffectSpeed, EffectSize, EffectSummonPlayer, EffectPickpocket, EffectForget, EffectLull, EffectCure, EffectPowerCap,
			EffectBreath, EffectDisguise, EffectMarkHeal, EffectRaiment, EffectHPCap, EffectStatPin, EffectXPBonus, EffectNoXP:
			return true
		}
	}
	return false
}

// mercUseOf is what a merc casts the spell for, useNone for a spell it never
// casts.
func mercUseOf(s *CastSpell) mercUse {
	if mercSkips(s) {
		return useNone
	}
	d := &s.Def
	var hate, hit, tap, tick, heal, hot, lasting, gift, selfGift bool
	// a debuff: a stat (armour, a resist) taken down on the target for the
	// spell's time; held: what holds or slows its moving (a root, a snare) or
	// takes its hate away, which a merc never casts (mercSkips' doc)
	var debuff, held bool
	for _, e := range d.Effects {
		// power now for the caster alone, as its own line gives it (a self
		// spell's, or one marked to Self): the wizard's Harvest and Bountiful
		// Harvest (Heirloom petition 3431: "WIZ mercenaries are missing the
		// self power replenish lines")
		if e.Kind == EffectPower && e.Amount > 0 && e.Drain == DrainNone && !e.Set && (e.Self || s.Scope == 0) {
			selfGift = true
		}
		if e.Self {
			continue
		}
		switch e.Kind {
		case EffectRoot, EffectSnare, EffectForget, EffectCancel:
			held = true
		}
		if e.Kind == EffectStat && e.Amount < 0 {
			debuff = true
		}
		switch e.Kind {
		case EffectHate:
			hate = hate || e.Amount > 0
		case EffectHP:
			hit = hit || e.Amount < 0
			heal = heal || e.Amount > 0 && e.Drain == DrainNone
		case EffectPower:
			// a foe's power drained to the caster's group (the necromancer's
			// Power path: Power Gale to Power Vortex), cast at a foe
			// (Heirloom petition 2302, 2026-11-17: "I picked power path
			// and they have no power path spells"): a hit only with hit
			// points taken too, else a power tap (mercpower.go)
			tap = tap || e.Amount < 0 && e.Drain == DrainGroup
			// power given now to a friend (the enchanter's Boon path: Power
			// Jet to Power Boon; Heirloom petition 2551, Kang: "boon path
			// Enchanter Merc does not have any of the boon spells")
			gift = gift || e.Amount > 0 && e.Drain == DrainNone && !e.Set
		case EffectHPTick:
			tick = tick || e.Amount < 0
			hot = hot || e.Amount > 0
		case EffectStat, EffectShield, EffectDefProc, EffectProc, EffectMitigate, EffectProcHeal:
			lasting = lasting || e.Kind != EffectStat || e.Amount > 0
		case EffectPowerTick:
			lasting = lasting || e.Amount > 0
		}
	}
	// a friendly spell whose lasting part is a proc the spell casts of its own
	// (SpellDef.ProcSpells: a defensive proc that heals over time, which no
	// Effects row carries) is a buff kept up as any proc's (Heirloom petition
	// 4590: the shaman's Elder Tribal Ward never on an Elder merc's spell list);
	// but one put on another whose proc moves hate (the enchanter's Visages,
	// Innoruuk's Aura) is left as it was: a merc buffs whoever it buffs, and
	// hate on the wrong team mate pulls the fight off its tank
	if !d.Harmful && len(d.ProcSpells) > 0 && (s.Scope == 0 || !procMovesHate(d.ProcSpells)) {
		lasting = true
	}
	if d.Harmful {
		switch {
		case s.Scope != 1:
			return useNone // a self's or a group's line read as harmful (a price, a stance's stat): not at a foe
		case hate && isTaunt(s): // taunt.go: not a hit whose damage outweighs its hate (Hero's Blow)
			return useTaunt
		case hit:
			return useNuke
		case tap:
			return usePowerTap
		case tick:
			return useDoT
		case debuff && !held && !hate && d.lasts():
			return useDebuff // Heirloom petition 3704 (the owner, 2026-11-30: "yes to tim")
		}
		return useNone
	}
	if selfGift && s.Scope == 0 && !heal && !hot && !lasting && !hit && !hate {
		return useSelfPower
	}
	switch {
	case hot && !heal && lasting && d.lasts() && (s.Scope == 1 || s.Scope == 2):
		// a heal over time that carries a lasting effect (armour, stats,
		// power over time) is a buff kept up, not a heal for the hurt alone
		// (Heirloom petition 2660: a bard merc holding Marr's Blessing, a
		// group's HoT and +200 AC for two minutes, never cast it, its team
		// never under mercEmergencyPct); a merc that keeps no buff that
		// short casts it as the heal it was (mercBook, mercHealUseOf)
		return useBuff
	case (heal || hot) && s.Scope == 2:
		return useGroupHeal
	case heal && s.Scope == 1:
		return useHeal
	case hot && s.Scope == 1:
		return useHoT
	case (heal || hot || lasting) && d.lasts():
		return useBuff
	case gift && !hit && (s.Scope == 1 || s.Scope == 2):
		return usePower
	}
	return useNone
}

// procMovesHate is whether any of the procs adds or takes hate.
func procMovesHate(procs []ProcSpell) bool {
	for _, p := range procs {
		for _, e := range p.Effects {
			if e.Kind == EffectHate {
				return true
			}
		}
	}
	return false
}

// mercHealUseOf is the heal a buff that heals over time is for a merc that
// does not keep it up (mercBook): its group's heal (scope 2) or one's heal
// over time (scope 1); useNone for any other.
func mercHealUseOf(s *CastSpell) mercUse {
	if mercUseOf(s) != useBuff {
		return useNone
	}
	for _, e := range s.Def.Effects {
		if !e.Self && e.Kind == EffectHPTick && e.Amount > 0 {
			switch s.Scope {
			case 2:
				return useGroupHeal
			case 1:
				return useHoT
			}
		}
	}
	return useNone
}

// mercSpell is a spell of the merc's book as it casts it: what for, and what
// it is worth to it (mercWorth).
type mercSpell struct {
	s     *CastSpell
	use   mercUse
	worth float64
	// short: a buff that lasts under mercBuffLasts, kept in a bard's book
	// (its songs) and an enchanter's (its power bursts) alone (mercsongs.go)
	short bool
	// fight: a self buff of its Master Class's that lasts under
	// mercBuffLasts, put up in a fight (mercfightbuff.go), never out of one
	fight bool
}

// mercBook is the merc's book as it casts it, its spells' worth on its body
// as it was made: made again with each kit (a new body).
func (ms *mercState) mercBook() []mercSpell {
	if ms.book != nil && ms.bookOf == ms.body {
		return ms.book
	}
	var out []mercSpell
	for i := range ms.kit.Spells {
		s := &ms.kit.Spells[i]
		u := mercUseOf(s)
		if u == useNone || slices.Contains(ms.kit.SpellsOff, s.SpellID) || !ms.slotted(s.SpellID) {
			continue // one its hirer turned off (mercmenu.go), or left off its ten slots (mercloadout.go)
		}
		if ms.mercThrowsPotions() && mercPotionSpell(s) {
			continue // an alchemist's potion spell is thrown, not cast (mercthrow.go)
		}
		if mercBardSongHeal(ms.kit.Class, s, u) {
			u = useBuff // a bard's heal song kept up as its other songs (mercsongs.go)
		}
		short, fight := false, false
		if u == useBuff {
			if s.Def.Duration < mercBuffLasts {
				switch {
				case mercKeepsShort(ms.kit.Class, s):
					short = true
				case ms.mercFightBuff(s):
					fight = true // its Master Class's Enrage, Battle Regeneration (mercfightbuff.go)
				case mercHealUseOf(s) != useNone:
					u = mercHealUseOf(s) // a fight's buff that heals over time: the heal it was (mercUseOf)
				default:
					continue // a fight's buff
				}
			} else if s.Level*mercBuffFloor < ms.kit.Level && mercPlainBuff(s) && !mercResistBuff(s) {
				continue // far beneath it: a level 1 +1 INT at 60 (mercBuffFloor)
			}
		}
		out = append(out, mercSpell{s: s, use: u, worth: mercWorth(s, u, ms.body), short: short, fight: fight})
	}
	out = mercBestBuffs(out)
	// the biggest first: each turn takes the first of its kind it may cast
	sort.SliceStable(out, func(i, j int) bool { return out[i].worth > out[j].worth })
	ms.book, ms.bookOf = out, ms.body
	return out
}

// mercBuffFloor: a merc keeps up no buff (not a song or a burst: short) of a
// level under a mercBuffFloor-th of its own (ours, 2026-11-12: a level 60
// cleric merc cast Divine Wisdom, +1 INT, and Minor Blessing, +1 CHA, both of
// level 1 to 3, the owner: "buffs are stacking on a GM from mercs that
// normally shouldn't").
const mercBuffFloor = 3

// mercPlainBuff is whether a buff only changes stats or shields its bearer
// (a damage shield): what mercBuffFloor holds to. A proc, power or a heal
// over time is kept at any level.
func mercPlainBuff(s *CastSpell) bool {
	for _, e := range s.Def.Effects {
		switch e.Kind {
		case EffectStat, EffectShield, EffectDefProc:
		default:
			return false
		}
	}
	return len(s.Def.Effects) > 0
}

// mercResistBuff is whether a buff raises a resist (FR to AR): the floor
// (mercBuffFloor) is not held to it. A class's resist line may be one spell of
// a low level that is still the class's at 60 (Heirloom petition 3095: the
// enchanter's Endure Arcane, level 7, AR 25 + 5% CHA, its only arcane resist
// buff, was left out of every enchanter merc's book past level 21); a
// stronger one of its line still takes it out (mercBestBuffs).
func mercResistBuff(s *CastSpell) bool {
	for _, e := range s.Def.Effects {
		if e.Kind == EffectStat && !e.Self && e.Amount > 0 && e.Stat >= StatFR && e.Stat <= StatAR {
			return true
		}
	}
	return false
}

// mercBestBuffs is the book with each buff line's best alone (the owner,
// 2026-11-12): a buff goes when another of the book is of its line
// (sameLine, the kinds across: buffline.go) and outranks it (spellOutranks:
// the stronger, then the higher rank; of one, the first kept), or of a nested line that covers it (covers, by the
// figures: staticMods), so a lower one, which would only be refused or take
// off the better, is never cast (the cleric's Disease, Poison, Flame and Ice
// Ward under Lightning Ward; Minor Blessing beside Blessing). Of two short
// buffs of one line (songs) the bigger figure goes first, the rank only
// between two as big (mercSongFigure: petition 1993).
func mercBestBuffs(book []mercSpell) []mercSpell {
	out := book[:0:0]
	for i, a := range book {
		if a.use != useBuff && a.use != useDebuff {
			out = append(out, a)
			continue
		}
		la, ra := EffectLine(a.s), lineRank(a.s)
		if a.short {
			la = mercSongLine(a.s) // a heal song's slot for its line (mercsongs.go)
		}
		beaten := false
		for j, b := range book {
			if j == i || b.use != a.use || b.short != a.short || la == "" {
				continue
			}
			lb, rb := EffectLine(b.s), lineRank(b.s)
			if b.short {
				lb = mercSongLine(b.s)
			}
			if a.short && mercSameSongLine(la, lb) {
				// two songs of one line: the bigger figure wins, its rank
				// only between two as big (mercSongFigure)
				if fa, fb := mercSongFigure(a.s), mercSongFigure(b.s); fa != fb {
					// the weaker stays to fill the stronger's gaps while the
					// stronger cannot hold the line up alone (its recast
					// longer than it lasts): the power path's songs, 24 s on a
					// 48 s recast, sung in turn (mercsongs.go)
					if fb > fa && mercSongHolds(b.s) {
						beaten = true
						break
					}
					continue
				}
			}
			if sameLine(la, lb) && spellOutranks(b.s, a.s, rb, ra, j < i) || nestedLines(la, lb) && spellCovers(b.s, a.s) {
				beaten = true
				break
			}
		}
		if !beaten {
			out = append(out, a)
		}
	}
	return out
}

// mercSongFigure is what a short buff (a bard's song, an enchanter's burst)
// gives a tick, its stats' figures summed: of two songs of one line the merc
// keeps the bigger (mercBestBuffs). By rank alone a level 60 bard's power
// path songs never sang (a player's petition 1993: "Bard merc doesn't seem to
// be using power path spells (at 60)"): Power Vibe (the path's level 49
// song, PoT 134 a tick for 24 s) and Harmony (level 55, PoT 30 a tick for
// 150 s) are one workbook line (stack 3, +PoT), so Harmony's rank took Power
// Vibe out of the book, and Harmony on the team would have refused it
// anyway (lineVerdict). The path's songs give the most, so they are the ones
// kept; Harmony, which would refuse them, goes.
func mercSongFigure(s *CastSpell) int {
	n := 0
	for _, e := range s.Def.Effects {
		if !e.Self && e.Amount > 0 && (e.Kind == EffectStat || e.Kind == EffectPowerTick || e.Kind == EffectHPTick) {
			n += e.Amount
		}
	}
	return n
}

// mercWorth is what a spell is worth to the merc: a hit's or a heal's
// figure as its body would roll it on average (a tick's times its ticks), a
// taunt's hate and hit, a power gift's power, a buff's level.
func mercWorth(s *CastSpell, u mercUse, b *Player) float64 {
	if u == useBuff || u == useDebuff {
		return float64(s.Level)
	}
	// a tick's figure counts each time it ticks: its "N ticks", else every
	// effectTick of its time from its landing on (a line with no time lasts
	// tickDuration: cast.go)
	ticks := math.Floor(float64(tickDuration)/float64(effectTick)) + 1
	switch {
	case s.Def.Ticks > 0:
		ticks = float64(s.Def.Ticks)
	case s.Def.Duration > 0:
		ticks = math.Floor(float64(s.Def.Duration)/float64(effectTick)) + 1
	}
	v := 0.0
	for _, e := range s.Def.Effects {
		if e.Self {
			continue
		}
		mean := math.Abs(float64(e.Amount)+float64(max(e.AmountMax, e.Amount))) / 2
		bonus := float64(levelShare(e, b.Level)) // cast.go
		if e.Scale != StatNone && e.ScalePct != 0 {
			bonus += float64(b.StatNow(e.Scale) * e.ScalePct / 100)
		}
		n := mean + bonus
		if e.Cap > 0 {
			n = min(n, float64(e.Cap))
		}
		switch e.Kind {
		case EffectHP:
			v += n
		case EffectPower:
			if e.Drain == DrainGroup || u == usePower && e.Amount > 0 && e.Drain == DrainNone {
				v += n // the group's power, worth its hit points' figure (mercUseOf); a gift's power
			}
		case EffectHPTick:
			v += n * ticks
		case EffectHate:
			if u == useTaunt {
				v += n
			}
		}
	}
	return v
}

// mercReady is whether the merc may begin the spell now: its lockout over,
// the arts' cooldown for an art, its power.
func (ms *mercState) mercReady(s *CastSpell, now time.Time) bool {
	return ms.npc.Power >= s.PowerCost && mercAffordsPrice(ms, s) && ms.mercOffLockout(s, now)
}

// mercOffLockout is mercReady but for its power.
func (ms *mercState) mercOffLockout(s *CastSpell, now time.Time) bool {
	if until, ok := ms.ready[s.SpellID]; ok && now.Before(until) {
		return false
	}
	if isArt(s) && now.Before(ms.artReady) {
		return false
	}
	return s.Def.ReqEquip == "" || equipFits(ms.body, s.Def.ReqEquip)
}

// mercReaches is whether the spell reaches from the merc to a place: its
// range, a creature's allowance for its size, 0 no limit.
func mercReaches(m *NPC, s *CastSpell, x, y, z, extra float32) bool {
	return s.Range <= 0 || dist3(m.X, m.Y, m.Z, x, y, z) <= s.Range+extra
}

// mercCastTurnLocked is the merc's cast this turn, if any (the file's doc):
// a heal, else a power gift or burst, else its pet's summoning, heal or buff,
// else out of a fight a buff, else a tank's taunt, else a power tap, a debuff
// or an attack. It reports a cast begun. Must be called with the lock held.
func (w *World) mercCastTurnLocked(ms *mercState, t *NPC, now time.Time) bool {
	if w.mercHealTurnLocked(ms, now) || w.mercPowerTurnLocked(ms, now) || w.mercBurstTurnLocked(ms, now) ||
		w.mercSelfPowerTurnLocked(ms, now) {
		return true
	}
	// an alchemist's draught for its power, its Master Class's buff and heal
	// potions (mercselfpotion.go), a grocer's drink it carries (mercmeal.go),
	// its meal out of a fight (mercbrew.go)
	if w.mercDrinkTurnLocked(ms, now) || w.mercSelfPotionTurnLocked(ms, now) || w.mercGrocerDrinkTurnLocked(ms, now) ||
		w.mercEatTurnLocked(ms, now) {
		return true
	}
	if w.mercSummonTurnLocked(ms, now) { // its pet, when it has none out (mercpet.go)
		return true
	}
	if w.mercPetCareTurnLocked(ms, now) { // its pet's heal, then its pet's buffs (mercpetbuff.go)
		return true
	}
	// a bard's songs kept up, an enchanter's procs and lasting power on its
	// team, in a fight or out of one (mercsongs.go)
	if w.mercSongTurnLocked(ms, now) || w.mercTeamBuffTurnLocked(ms, now) {
		return true
	}
	if t == nil {
		if w.mercInFightLocked(ms) {
			return false
		}
		return w.mercBuffTurnLocked(ms, now)
	}
	// nothing harmful across the water's edge, nor at a creature held at its edge
	// out of the merc's reach: a taunt, a tap, a debuff, a throw or an attack
	// (water.go)
	if w.npcsApartLocked(ms.npc, t) {
		return false
	}
	if foe := w.NPCs[ms.target]; foe != nil && foe != t && w.npcsApartLocked(ms.npc, foe) {
		return false
	}
	// nothing harmful at a creature out of the merc's sight, as a player's
	// harmful spell is refused before it begins (cast.go; the owner,
	// 2026-11-13): Heirloom petition 4677, Cucumber's necromancer mercs on
	// stay round a corner began their power taps at Chimareon the Tyrant, out
	// of their sight (his Frost Burst's own line: "out of sight ... Kardi")
	if !w.npcSeesCreatureLocked(ms.npc, t) {
		return false
	}
	if foe := w.NPCs[ms.target]; foe != nil && foe != t && !w.npcSeesCreatureLocked(ms.npc, foe) {
		return false
	}
	if ms.role == roleTank && w.mercTauntTurnLocked(ms, t, now) {
		return true
	}
	if w.mercFightBuffTurnLocked(ms, now) { // its Master Class's short self buffs (mercfightbuff.go)
		return true
	}
	if w.mercTapTurnLocked(ms, w.NPCs[ms.target], now) { // its team low on power (mercpower.go)
		return true
	}
	if w.mercDebuffTurnLocked(ms, w.NPCs[ms.target], now) { // its debuffs kept up on its target
		return true
	}
	if w.mercThrowTurnLocked(ms, w.NPCs[ms.target], now) { // an alchemist's potion (mercthrow.go)
		return true
	}
	return w.mercAttackTurnLocked(ms, w.NPCs[ms.target], now)
}

// mercInFightLocked reports the merc, or its owner, in a fight: a creature
// fighting either, or its owner swinging. Must be called with the lock held.
func (w *World) mercInFightLocked(ms *mercState) bool {
	if ms.owner.Attacking() {
		return true
	}
	o, m := ms.owner, ms.npc
	for _, id := range w.mercAroundLocked(ms, petAssist) { // round its camp too (merccamp.go)
		npc := w.NPCs[id]
		if npc != nil && !npc.Dead && (npc.CurrentEnemy == o.ServerID || npc.CurrentEnemy == m.ServerID) {
			return true
		}
	}
	return false
}

// mercMate is one of a merc's team: a player, or an NPC (itself, another's
// merc).
type mercMate struct {
	p *Player
	n *NPC
}

func (mm mercMate) id() EntityID {
	if mm.p != nil {
		return mm.p.ServerID
	}
	return mm.n.ServerID
}

func (mm mercMate) hp() (hp, top int) {
	if mm.p != nil {
		return mm.p.HP, mm.p.MaxHPNow()
	}
	return mm.n.HP, mm.n.MaxHP
}

func (mm mercMate) place() (x, y, z float32) {
	if mm.p != nil {
		return mm.p.X, mm.p.Y, mm.p.Z
	}
	return mm.n.X, mm.n.Y, mm.n.Z
}

func (mm mercMate) effects() []*ActiveEffect {
	if mm.p != nil {
		return mm.p.Effects
	}
	return mm.n.Effects
}

// mercTeamLocked is the merc's team: itself, its owner, and its owner's
// group's other players and mercs, alive and in its world; a player in a duel,
// in Mr. Moogie's challenge or flagged for PvP left out (ownfight.go). It is
// whom the merc fights for (a tank's taunt off them: mercLooseFoeLocked); what
// it helps is mercOwnTeamLocked's alone. Must be called with the lock held.
func (w *World) mercTeamLocked(ms *mercState) []mercMate {
	m := ms.npc
	out := []mercMate{{n: m}}
	add := func(p *Player) {
		if p != nil && !p.IsDead() && !p.respawnPending() && p.World == m.World && !w.ownFightLocked(p) {
			out = append(out, mercMate{p: p})
		}
	}
	add(ms.owner)
	g := w.groups[ms.owner.GroupID]
	if ms.owner.GroupID == 0 || g == nil {
		return out
	}
	for _, id := range g.Members {
		if id == ms.owner.ServerID || id == m.ServerID {
			continue
		}
		if p := w.Players[id]; p != nil {
			add(p)
			continue
		}
		if o := w.NPCs[id]; o.isMerc() && !o.Dead && o.World == m.World {
			out = append(out, mercMate{n: o})
		}
	}
	return out
}

// mercOwnTeamLocked is the merc's own: itself, its owner, and its owner's
// other mercs, alive and in its world; its owner left out in a duel, in Mr.
// Moogie's challenge or flagged for PvP (ownfight.go). Its beneficial spells
// land on these on any stance; which land on others is merccall.go's
// (mercSpellTeamLocked). Must be called with the lock held.
func (w *World) mercOwnTeamLocked(ms *mercState) []mercMate {
	m, o := ms.npc, ms.owner
	out := []mercMate{{n: m}}
	if o != nil && !o.IsDead() && !o.respawnPending() && o.World == m.World && !w.ownFightLocked(o) {
		out = append(out, mercMate{p: o})
	}
	for _, om := range w.mercsOfLocked(o) {
		if n := om.npc; n != m && n.isMerc() && !n.Dead && n.World == m.World {
			out = append(out, mercMate{n: n})
		}
	}
	return out
}

// mercMayHelpLocked reports id one of the merc's own, which any beneficial
// spell of its may land on: itself, its owner, or another merc of its owner
// (mercOwnTeamLocked; its own pet is mercPetLandLocked's). Must be called with
// the lock held.
func (w *World) mercMayHelpLocked(ms *mercState, id EntityID) bool {
	o := ms.owner
	return id == ms.npc.ServerID || o != nil && (id == o.ServerID || w.mercHiredByLocked(id, o.ServerID))
}

// mercHealTurnLocked is a heal the merc casts now, if any (the file's doc).
// It reports a cast begun. Must be called with the lock held.
func (w *World) mercHealTurnLocked(ms *mercState, now time.Time) bool {
	book := ms.mercBook()
	has := false
	for _, sp := range book {
		if sp.use == useHeal || sp.use == useHoT || sp.use == useGroupHeal {
			has = true
			break
		}
	}
	if !has {
		return false
	}
	hurtPct := mercEmergencyPct
	if ms.role == roleHealer {
		hurtPct = mercHurtPct
	}
	type hurt struct {
		mm    mercMate
		share float64
	}
	var hurts []hurt
	for _, mm := range w.mercHealTeamLocked(ms) { // an aggressive merc's group mates too (merccall.go)
		hp, top := mm.hp()
		if top <= 0 || hp <= 0 || hp*100 >= top*hurtPct {
			continue
		}
		hurts = append(hurts, hurt{mm, float64(hp) / float64(top)})
	}
	if len(hurts) == 0 || w.mercHealHeldLocked(ms) { // its owner's fight not called yet (merccall.go)
		return false
	}
	sort.SliceStable(hurts, func(i, j int) bool { return hurts[i].share < hurts[j].share })
	m := ms.npc
	// two or more hurt in a group heal's reach, in its sight: the group heal
	if len(hurts) >= 2 && ms.role == roleHealer {
		for _, sp := range book {
			if sp.use != useGroupHeal || !ms.mercReady(sp.s, now) {
				continue
			}
			n := 0
			for _, h := range hurts {
				if w.mercGroupReachesLocked(ms, sp.s, h.mm) {
					n++
				}
			}
			if n < 2 {
				continue
			}
			w.mercCastLocked(ms, sp.s, m.ServerID, true, now)
			return true
		}
	}
	// the worst off its heals reach and it sees, the next when one is out of
	// reach or sight (the file's doc)
	pick := func(low hurt, use mercUse) bool {
		x, y, z := low.mm.place()
		for _, sp := range book {
			if sp.use != use || !ms.mercReady(sp.s, now) {
				continue
			}
			if use == useGroupHeal {
				if !w.mercGroupReachesLocked(ms, sp.s, low.mm) {
					continue
				}
				w.mercCastLocked(ms, sp.s, m.ServerID, true, now)
				return true
			}
			if !mercReaches(m, sp.s, x, y, z, 0) {
				continue
			}
			if low.mm.id() == m.ServerID && selfPriced(sp.s) {
				continue // a heal its caster pays for is for another (Sacrifice)
			}
			if !mercPactSpares(ms, sp.s, low.share) {
				continue // a pact that would leave it lower than the one it heals (mercpact.go)
			}
			if use == useHoT && buffOn(low.mm.effects(), sp.s) {
				continue // its heal over time on it already
			}
			w.mercCastLocked(ms, sp.s, low.mm.id(), false, now)
			return true
		}
		return false
	}
	for _, low := range hurts {
		if !ms.mercAnyReaches(book, low.mm, now, useHeal, useHoT, useGroupHeal) || !w.mercSeesLocked(ms, low.mm) {
			continue
		}
		if low.share*100 < mercEmergencyPct {
			if pick(low, useHeal) || pick(low, useGroupHeal) || pick(low, useHoT) {
				return true
			}
			continue
		}
		if pick(low, useHoT) || pick(low, useHeal) || pick(low, useGroupHeal) {
			return true
		}
	}
	return false
}

// mercPowerTurnLocked is a power gift the merc casts now, if any (the file's
// doc): at the one of its heals' team lowest in its share of power, under
// mercPowerGiftPct, not itself, nor one with no power, nor one its gift is on
// its way to; its best gift (mercBook's order) that is ready and reaches it,
// the next lowest when none reaches or it is out of sight (Heirloom petition
// 2551, Kang: "boon path Enchanter Merc does not have any of the boon
// spells"). It reports a cast begun. Must be called with the lock held.
func (w *World) mercPowerTurnLocked(ms *mercState, now time.Time) bool {
	book := ms.mercBook()
	if !slices.ContainsFunc(book, func(sp mercSpell) bool { return sp.use == usePower }) {
		return false
	}
	m := ms.npc
	type low struct {
		mm    mercMate
		share float64
	}
	var lows []low
	for _, mm := range w.mercHealTeamLocked(ms) {
		if mm.id() == m.ServerID {
			continue // power for others (archivistpaths.go's Boon path)
		}
		pw, top := mm.power()
		if top <= 0 || pw*100 >= top*mercPowerGiftPct || w.mercGiftComingLocked(ms, mm.id()) {
			continue
		}
		lows = append(lows, low{mm, float64(pw) / float64(top)})
	}
	if len(lows) == 0 || w.mercHealHeldLocked(ms) { // held as its heals are (merccall.go)
		return false
	}
	if s := w.mercGroupGiftLocked(ms, now); s != nil { // two or more low (mercpower.go)
		w.mercCastLocked(ms, s, m.ServerID, true, now)
		return true
	}
	sort.SliceStable(lows, func(i, j int) bool { return lows[i].share < lows[j].share })
	for _, lo := range lows {
		if !ms.mercAnyReaches(book, lo.mm, now, usePower) || !w.mercSeesLocked(ms, lo.mm) {
			continue
		}
		x, y, z := lo.mm.place()
		for _, sp := range book {
			if sp.use != usePower || !ms.mercReady(sp.s, now) {
				continue
			}
			if sp.s.Scope == 2 {
				if !w.mercGroupReachesLocked(ms, sp.s, lo.mm) {
					continue
				}
				w.mercCastLocked(ms, sp.s, m.ServerID, true, now)
				return true
			}
			if !mercReaches(m, sp.s, x, y, z, 0) {
				continue
			}
			w.mercCastLocked(ms, sp.s, lo.mm.id(), false, now)
			return true
		}
	}
	return false
}

// mercSelfPowerBelowPct is the share of its power under which a merc casts
// its own power spell (useSelfPower), in a fight or out of one.
const mercSelfPowerBelowPct = 40

// mercSelfPowerTurnLocked is the merc's own power spell (a wizard's Harvest:
// Heirloom petition 3431) cast at itself now, if any: under
// mercSelfPowerBelowPct of its power, its best of them (mercBook's order)
// that is ready. After its team's heals and power gifts, before its attacks.
// It reports a cast begun. Must be called with the lock held.
func (w *World) mercSelfPowerTurnLocked(ms *mercState, now time.Time) bool {
	m := ms.npc
	if m.MaxPower <= 0 || m.Power*100 >= m.MaxPower*mercSelfPowerBelowPct {
		return false
	}
	for _, sp := range ms.mercBook() {
		if sp.use != useSelfPower || !ms.mercReady(sp.s, now) {
			continue
		}
		w.mercCastLocked(ms, sp.s, m.ServerID, false, now)
		return true
	}
	return false
}

// mercGiftComingLocked reports a power gift of the merc's on its way to id
// (its group's to any). Must be called with the lock held.
func (w *World) mercGiftComingLocked(ms *mercState, id EntityID) bool {
	for _, c := range w.mercCasts {
		if c.ms == ms && c.life == ms.life && (c.group || c.target == id) && mercUseOf(&c.spell) == usePower {
			return true
		}
	}
	return false
}

// selfPriced reports a heal its caster pays hit points for (the Doomseeker's
// Sacrifice: "Target, Increase Hitpoints by 20000, Decrease Hitpoints by
// 20000 to Self"): a merc never casts it on itself (Heirloom petition 2277,
// Hammy: "my merc doomseeker is not using his sacrifice mca, the doomseeker
// let another merc die without sacrificing himself"). Cast at itself, the
// worst off of its team as its own hit points ran low, it spent the
// ability's hour-long recast healing itself, and a mate dying after had none.
func selfPriced(s *CastSpell) bool {
	for _, e := range s.Def.Effects {
		if e.Self && e.Kind == EffectHP && e.Amount < 0 {
			return true
		}
	}
	return false
}

// mercSeesLocked reports a line of sight from the merc to one of its team
// (sight.go): itself always. Must be called with the lock held.
func (w *World) mercSeesLocked(ms *mercState, mm mercMate) bool {
	m := ms.npc
	if mm.id() == m.ServerID {
		return true
	}
	x, y, z := mm.place()
	return w.inSightLocked(m.World, m.X, m.Y, m.Z, x, y, z)
}

// mercGroupReach is whether the merc's group spell reaches one of its team by
// distance alone: its share radius, else its range, 0 no limit.
func mercGroupReach(m *NPC, s *CastSpell, mm mercMate) bool {
	reach := s.Range
	if s.Def.ShareRadius > 0 {
		reach = s.Def.ShareRadius
	}
	x, y, z := mm.place()
	return reach <= 0 || dist3(m.X, m.Y, m.Z, x, y, z) <= reach
}

// mercGroupReachesLocked reports one of the merc's team in its group spell's
// reach (mercGroupReach) and in its sight, as the spell lands
// (mercLandLocked). Must be called with the lock held.
func (w *World) mercGroupReachesLocked(ms *mercState, s *CastSpell, mm mercMate) bool {
	return mercGroupReach(ms.npc, s, mm) && w.mercSeesLocked(ms, mm)
}

// mercAnyReaches reports a ready spell of book, of one of uses, that reaches
// one of the merc's team by distance alone, as the turn that casts it asks. It
// is asked before the line of sight to that one: an aggressive merc's team has
// no distance limit (a raid member back at its bind point, half a world away),
// and a line of sight is looked for through everything in the box between its
// ends, so a line that long holds up the whole world, and the turn asked one
// for each low member out of reach, every turn.
func (ms *mercState) mercAnyReaches(book []mercSpell, mm mercMate, now time.Time, uses ...mercUse) bool {
	x, y, z := mm.place()
	for _, sp := range book {
		if !slices.Contains(uses, sp.use) || !ms.mercReady(sp.s, now) {
			continue
		}
		if sp.use == useGroupHeal || sp.use == usePower && sp.s.Scope == 2 {
			if mercGroupReach(ms.npc, sp.s, mm) {
				return true
			}
		} else if mercReaches(ms.npc, sp.s, x, y, z, 0) {
			return true
		}
	}
	return false
}

// mercBuffTurnLocked is a buff the merc puts up out of a fight, if any (the
// file's doc). It reports a cast begun. Must be called with the lock held.
func (w *World) mercBuffTurnLocked(ms *mercState, now time.Time) bool {
	m, o := ms.npc, ms.owner
	if m.MaxPower <= 0 || m.Power*100 < m.MaxPower*mercBuffSpare || o.IsDead() || w.ownFightLocked(o) {
		return false
	}
	ownerNear := o.World == m.World
	team := w.mercBuffTeamLocked(ms) // its whole group, on assist or aggressive (merccall.go)
	for _, sp := range ms.mercBook() {
		if sp.use != useBuff || sp.short || sp.fight || !ms.mercReady(sp.s, now) {
			continue
		}
		s := sp.s
		mine := !buffOn(m.Effects, s) && !w.mercBuffComingLocked(ms, s, m.ServerID)
		theirs := ownerNear && !buffOn(o.Effects, s) && (s.Def.MinLevel <= 0 || o.Level >= s.Def.MinLevel) &&
			mercReaches(m, s, o.X, o.Y, o.Z, 0) && !w.mercBuffComingLocked(ms, s, o.ServerID)
		switch s.Scope {
		case 0:
			if mine {
				w.mercCastLocked(ms, s, m.ServerID, false, now)
				return true
			}
		case 1:
			if theirs {
				w.mercCastLocked(ms, s, o.ServerID, false, now)
				return true
			}
			proc := mercGivesProc(s) // a merc's swings run no procs (mercsongs.go): the players' alone
			if mine && !proc {
				w.mercCastLocked(ms, s, m.ServerID, false, now)
				return true
			}
			if id := w.mercMateLacksLocked(ms, team, s, s.Range, proc, now); id != 0 {
				w.mercCastLocked(ms, s, id, false, now)
				return true
			}
		case 2:
			reach := s.Range
			if s.Def.ShareRadius > 0 {
				reach = s.Def.ShareRadius
			}
			if mine || theirs || w.mercMateLacksLocked(ms, team, s, reach, false, now) != 0 {
				w.mercCastLocked(ms, s, m.ServerID, true, now)
				return true
			}
		}
	}
	return false
}

// mercMateLacksLocked is the first of team (mercBuffTeamLocked) past the merc
// and its owner, a player alone when playersOnly, within reach of the merc (0:
// no limit) that lacks s and is to be given it, 0 when none: its owner's other
// mercs (Heirloom petition 2904: a shaman merc buffed its owner and itself,
// never his other two mercs), then its group's other players and their mercs
// (a GM's request of 2026-11-28, merccall.go). The one it names is noted as
// given it (mercMateBuffAgain): the caller casts s for it. Must be called with
// the lock held.
func (w *World) mercMateLacksLocked(ms *mercState, team []mercMate, s *CastSpell, reach float32, playersOnly bool, now time.Time) EntityID {
	m := ms.npc
	for _, mm := range team {
		id := mm.id()
		if id == m.ServerID || id == ms.owner.ServerID || playersOnly && mm.p == nil {
			continue
		}
		x, y, z := mm.place()
		if reach > 0 && dist3(m.X, m.Y, m.Z, x, y, z) > reach {
			continue
		}
		if mm.tooLow(s) || ms.mateBuffHeld(s, id, now) || buffOn(mm.effects(), s) || w.mercBuffComingLocked(ms, s, id) {
			continue
		}
		w.mercMateBuffedLocked(ms, s, id, now)
		return id
	}
	return 0
}

// mercMateBuffAgain is the least time between two casts of one buff for one of
// the merc's group past its owner's own: one it did not take on there (a
// stronger heal over time or power over time of another's on it) or that the
// player took off is not cast again turn after turn until the merc's power is
// spent, as mercSelfPotionAgain is for its potions (ours).
const mercMateBuffAgain = time.Minute

// mercMateBuff is a buff and the one of the merc's group it was cast for.
type mercMateBuff struct {
	spell int
	id    EntityID
}

// mateBuffHeld reports s cast for id within mercMateBuffAgain
// (mercMateBuffedLocked).
func (ms *mercState) mateBuffHeld(s *CastSpell, id EntityID, now time.Time) bool {
	at, ok := ms.mateBuffs[mercMateBuff{s.SpellID, id}]
	return ok && now.Sub(at) < mercMateBuffAgain
}

// mercMateBuffedLocked notes s cast for id, one of the merc's group past its
// owner's own (those are cast for as ever), and drops the notes past their
// time. Must be called with the lock held.
func (w *World) mercMateBuffedLocked(ms *mercState, s *CastSpell, id EntityID, now time.Time) {
	if w.mercMayHelpLocked(ms, id) {
		return
	}
	if ms.mateBuffs == nil {
		ms.mateBuffs = map[mercMateBuff]time.Time{}
	}
	for k, at := range ms.mateBuffs {
		if now.Sub(at) >= mercMateBuffAgain {
			delete(ms.mateBuffs, k)
		}
	}
	ms.mateBuffs[mercMateBuff{s.SpellID, id}] = now
}

// tooLow reports one below the level s takes: a player as its landing has it
// (belowLowestLevel), a merc below its lowest level.
func (mm mercMate) tooLow(s *CastSpell) bool {
	if mm.p != nil {
		return belowLowestLevel(s, mm.p.Level)
	}
	return s.Def.MinLevel > 0 && mm.n.Level < s.Def.MinLevel
}

// mercBuffComingLocked is whether a merc's buff of s's line (or one that would
// keep s off) is on its way to id, one of the merc's buffs' team: cast at it,
// or a group's cast by a merc of the same owner (its team) or by one that
// buffs the whole of this merc's group (mercBuffsGroupLocked); its own cast
// too (a 5 s cast's landing comes after its busy time ends). Three mercs of one owner each began
// the same buff on him within a second, none landed yet to be seen
// (2026-11-12, a GM's three clerics: Group Resist Affliction landed
// on him three times over); since then the first cast stands for all.
// Must be called with the lock held.
func (w *World) mercBuffComingLocked(ms *mercState, s *CastSpell, id EntityID) bool {
	if len(w.mercCasts) == 0 {
		return false
	}
	line := EffectLine(s)
	for _, c := range w.mercCasts {
		if c.target != id && !(c.group && (c.ms.owner == ms.owner || c.ms.owner.GroupID == ms.owner.GroupID && w.mercBuffsGroupLocked(c.ms))) {
			continue
		}
		if mercUseOf(&c.spell) != useBuff {
			continue
		}
		cl := EffectLine(&c.spell)
		if c.spell.SpellID == s.SpellID || sameLine(cl, line) && !spellOutranks(s, &c.spell, lineRank(s), lineRank(&c.spell), false) ||
			nestedLines(cl, line) && spellCovers(&c.spell, s) {
			return true
		}
	}
	return false
}

// mercLooseFoeLocked is the nearest creature within petAssist of the merc's
// owner fighting another of its team (a player, its pet, its merc) that its
// owner (or, aggressive, a group mate) called it to (merccall.go), for a tank already holding its own target. Must be called with the lock held.
func (w *World) mercLooseFoeLocked(ms *mercState) *NPC {
	m, o := ms.npc, ms.owner
	team := map[EntityID]bool{}
	for _, mm := range w.mercTeamLocked(ms) {
		if mm.n != m {
			team[mm.id()] = true
		}
	}
	if pet := w.petOfLocked(o); pet != nil {
		team[pet.ServerID] = true
	}
	var best *NPC
	var bestD float32
	mates := w.mercGroupMatesLocked(ms)                    // an aggressive merc's (GM ticket 2025)
	for _, id := range w.mercAroundLocked(ms, petAssist) { // round its camp too (merccamp.go)
		npc := w.NPCs[id]
		if npc == nil || !mercMayFight(m, npc) || !team[npc.CurrentEnemy] || !w.mercCalledForLocked(ms, mates, npc) {
			continue
		}
		if d := distXZ(m.X, m.Z, npc.X, npc.Z); best == nil || d < bestD {
			best, bestD = npc, d
		}
	}
	return best
}

// mercTauntTurnLocked is a tank's taunt (the file's doc). It reports a cast
// begun. Must be called with the lock held.
func (w *World) mercTauntTurnLocked(ms *mercState, t *NPC, now time.Time) bool {
	m := ms.npc
	if t.CurrentEnemy == m.ServerID && ms.ordered == 0 {
		if o := w.mercLooseFoeLocked(ms); o != nil {
			ms.target, t = o.ServerID, o
			m.endRound()
		}
	}
	if t.CurrentEnemy == m.ServerID {
		if w.mercHoldsLocked(ms, t) {
			return w.mercHoldTauntLocked(ms, t, now) // a lead kept with the setting above 0 (mercholdtaunt.go)
		}
		return false // it holds it: its power for its attacks (the owner, 2026-11-11)
	}
	for _, sp := range ms.mercBook() {
		if sp.use != useTaunt || !ms.mercReady(sp.s, now) || !mercReaches(m, sp.s, t.X, t.Y, t.Z, npcReachExtra(t)) ||
			!w.petUndeadMayLocked(sp.s, t) {
			continue
		}
		w.mercCastLocked(ms, sp.s, t.ServerID, false, now)
		return true
	}
	return false
}

// mercAttackTurnLocked is the merc's attack at t (the file's doc). It reports
// a cast begun. Must be called with the lock held.
func (w *World) mercAttackTurnLocked(ms *mercState, t *NPC, now time.Time) bool {
	if t == nil || t.Dead {
		return false
	}
	if !ms.mercReactedLocked(t, now) {
		return false // a moment before it turns on a new foe (mercoffbeat.go)
	}
	m := ms.npc
	if ms.role == roleHealer && (!ms.kit.Offensive || m.Power*100 < m.MaxPower*mercHealerSpare) {
		return false // defensive, its default: heals and buffs alone (MercKit.Offensive)
	}
	if ms.kit.Class == classBard && m.Power*100 < m.MaxPower*mercBardSpare {
		return false // its power for its songs (mercsongs.go)
	}
	book := ms.mercBook()
	// a caster or a healer short of power casts thriftily (mercThrifty)
	thrifty := (ms.role == roleCaster || ms.role == roleHealer) && m.Power*100 < m.MaxPower*mercThriftyBelow
	// what a caster keeps its power for: its best hit's cost
	reserve := 0
	if ms.role == roleCaster && !thrifty {
		for _, sp := range book {
			if sp.use == useNuke && w.petUndeadMayLocked(sp.s, t) {
				reserve = sp.s.PowerCost
				break
			}
		}
	}
	// a tank's round of quick taunts (mercholdtaunt.go), a power spell its
	// team waits for (mercpower.go)
	keep := max(w.mercTauntKeepLocked(ms, t), w.mercPowerKeepLocked(ms, t, now))
	can := func(sp mercSpell, best bool) bool {
		s := sp.s
		if !ms.mercReady(s, now) || !mercReaches(m, s, t.X, t.Y, t.Z, npcReachExtra(t)) || !w.petUndeadMayLocked(s, t) {
			return false
		}
		if mercKeepsFor(m, s, keep) {
			return false
		}
		if ms.mercArtAwayLocked(s, t) {
			return false // its melee art from its target's side (mercfight.go)
		}
		return best || m.Power-s.PowerCost >= reserve
	}
	// its damage over time kept up
	for _, sp := range book {
		if sp.use == useDoT && can(sp, false) && !w.mercDoTUpLocked(ms, sp.s, t, now) {
			w.mercCastLocked(ms, sp.s, t.ServerID, false, now)
			return true
		}
	}
	if thrifty {
		if sp := mercThrifty(book, func(sp mercSpell) bool { return sp.use == useNuke && can(sp, true) }); sp != nil {
			w.mercCastLocked(ms, sp.s, t.ServerID, false, now)
			return true
		}
		return false
	}
	first := true
	for _, sp := range book {
		if sp.use != useNuke {
			continue
		}
		if can(sp, first && sp.s.PowerCost == reserve) {
			w.mercCastLocked(ms, sp.s, t.ServerID, false, now)
			return true
		}
		first = false
	}
	// a melee fighter's taunt that hits too (a Hero's Blow), on cooldown
	if ms.role == roleMelee {
		for _, sp := range book {
			if sp.use == useTaunt && can(sp, false) {
				w.mercCastLocked(ms, sp.s, t.ServerID, false, now)
				return true
			}
		}
	}
	return false
}

// mercThriftyBelow is the share of its power below which a caster or a
// healer casts its hits thriftily (mercThrifty).
const mercThriftyBelow = 25

// mercThrifty is the hit of the book a merc short of power casts (the owner,
// 2026-11-11: "magician mercs need to cast spells for damage like the
// necro"): of those ok allows, the one that does the most for its power (its
// worth over its cost; a free one first), the bigger of two as good. A
// magician's book is hits alone, each to be cast again 3 s on: cast biggest
// first it emptied its power in half a minute and then cast one Blaze in
// every 25 s of its power's return, where a necromancer's damage over time,
// its pacts and its life taps kept it casting. Its power's return is what it
// casts with then, and the hit that does most for it does the most damage.
func mercThrifty(book []mercSpell, ok func(mercSpell) bool) *mercSpell {
	var best *mercSpell
	var bestEff float64
	for i := range book {
		sp := &book[i]
		if !ok(*sp) {
			continue
		}
		eff := sp.worth / float64(max(sp.s.PowerCost, 1))
		if sp.s.PowerCost <= 0 {
			eff = math.Inf(1)
		}
		if best == nil || eff > bestEff || eff == bestEff && sp.worth > best.worth {
			best, bestEff = sp, eff
		}
	}
	return best
}

// mercDoTUpLocked is whether the merc's damage over time s is up on t: on its
// way, or on it with more than its cast's time and landing to run. Must be
// called with the lock held.
func (w *World) mercDoTUpLocked(ms *mercState, s *CastSpell, t *NPC, now time.Time) bool {
	for _, c := range w.mercCasts {
		if c.ms == ms && c.target == t.ServerID && c.spell.SpellID == s.SpellID {
			return true
		}
	}
	lead := s.CastTime + castLand
	for _, e := range t.Effects {
		if e.SpellID == s.SpellID && e.merc == ms.npc.ServerID && e.Until.Sub(now) > lead {
			return true
		}
	}
	return false
}

// mercCast is a merc's cast on its way to landing (mercCastSystemLocked).
type mercCast struct {
	ms     *mercState
	life   uint64 // the hire that cast it
	spell  CastSpell
	target EntityID // the creature, the one helped, or the merc for its group
	group  bool     // a group's: its team in the spell's reach
	lands  time.Time
}

// mercCastLocked begins the merc's cast of s at target: its power, its
// lockout, the arts' cooldown, its busy time, and its 0x00B1 with its cast
// time and visual to everyone who sees it. Must be called with the lock held.
func (w *World) mercCastLocked(ms *mercState, s *CastSpell, target EntityID, group bool, now time.Time) {
	m := ms.npc
	m.Power = max(m.Power-s.PowerCost, 0)
	ms.ready[s.SpellID] = now.Add(s.CastTime + s.Recast + castLockoutExtra + mercRecastLag(s))
	if isArt(s) {
		ms.artReady = now.Add(w.balance.ArtCooldown(m.Level))
	}
	ms.busy = now.Add(s.CastTime + castBusy)
	w.mercCasts = append(w.mercCasts, &mercCast{ms: ms, life: ms.life, spell: *s, target: target, group: group,
		lands: now.Add(s.CastTime + castLand)})
	if target != m.ServerID && w.NPCs[target] != nil {
		breakNPCInvis(m, "a swing")
	}
	w.broadcastNPCSwingLocked(m, target, uint32(s.CastTime/time.Millisecond), s.visual())
	log.Printf("Merc: %s's %q begins %q (spell %d) on %s: %v cast, %d power (%d left)", ms.owner.Name, m.Name, s.Name, s.SpellID,
		w.entityNameLocked(target), s.CastTime, s.PowerCost, m.Power)
}

// mercCastSystemLocked lands every merc's cast whose time has come, by a merc
// still out, alive, of the hire that cast it. Every tick (mercSystem); must be
// called with the lock held.
func (w *World) mercCastSystemLocked(now time.Time) {
	if len(w.mercCasts) == 0 {
		return
	}
	var due []*mercCast
	keep := w.mercCasts[:0]
	for _, c := range w.mercCasts {
		if now.Before(c.lands) {
			keep = append(keep, c)
		} else {
			due = append(due, c)
		}
	}
	for i := len(keep); i < len(w.mercCasts); i++ {
		w.mercCasts[i] = nil
	}
	w.mercCasts = keep
	for _, c := range due {
		ms := c.ms
		if ms.npc.Dead || !w.mercLiveLocked(ms) || ms.life != c.life {
			continue
		}
		w.mercLandLocked(c, now)
	}
}

// mercLandLocked lands a merc's cast: at a creature its harm (mercHarmLocked),
// on a friend what a player's cast of it does (cast.go: landOnPlayerLocked on
// a player, landOnPetLocked on a merc), on its team in reach for a group's.
// Must be called with the lock held.
func (w *World) mercLandLocked(c *mercCast, now time.Time) {
	ms, s, m := c.ms, &c.spell, c.ms.npc
	if s.Def.Charms() {
		if t := w.NPCs[c.target]; t != nil && t.shadowOf != nil && s.Area.Centre != AreaNone {
			return
		}
		w.mercCharmLandLocked(ms, s, c.target, now) // /merc charm (mercharm.go)
		return
	}
	if s.Def.Summons() {
		w.mercSummonLandLocked(ms, s, now) // its pet (mercpet.go)
		return
	}
	if mercUseOf(s).atFoe() {
		t := w.NPCs[c.target]
		if t == nil || t.Dead || t.World != m.World || !mercMayFight(m, t) {
			return
		}
		splash := w.mercSplashLocked(ms, s, t, now) // found before the target's hit may kill it
		w.mercPayPriceLocked(ms, s, now)            // its price, once a cast (mercpact.go)
		if t.shadowOf == nil || s.Area.Centre == AreaNone {
			w.mercHarmLocked(ms, s, t, now)
		}
		if len(splash) > 0 {
			other := *s
			if len(s.Area.Effects) > 0 {
				other.Def.Effects = s.Area.Effects // what its others take
			}
			for _, o := range splash {
				if !o.Dead && w.mercLiveLocked(ms) {
					w.mercHarmLocked(ms, &other, o, now)
				}
			}
		}
		return
	}
	heal := mercHeals(s)
	if !c.group {
		if heal && !w.mercSeesIDLocked(ms, c.target) {
			log.Printf("LoS: %s's %q spares %s with %q, out of its sight", ms.owner.Name, m.Name, w.entityNameLocked(c.target), s.Name)
			return
		}
		w.mercPayPriceLocked(ms, s, now) // a pact's price, once a cast (mercpact.go)
		w.mercHelpLocked(ms, s, c.target, now)
		return
	}
	w.mercPayPriceLocked(ms, s, now) // once a cast, before its team (mercpact.go)
	reach := s.Range
	if s.Def.ShareRadius > 0 {
		reach = s.Def.ShareRadius
	}
	// its own team, and its group mates and their mercs as its stance has it:
	// a group heal's on aggressive, a buff's or song's on assist too
	// (merccall.go)
	for _, mm := range w.mercSpellTeamLocked(ms, s, true) {
		if heal && !w.mercGroupReachesLocked(ms, s, mm) {
			continue // a group heal: its reach and its sight
		}
		x, y, z := mm.place()
		if reach <= 0 || dist3(m.X, m.Y, m.Z, x, y, z) <= reach {
			w.mercHelpToLocked(ms, s, mm.id(), true, now)
		}
	}
}

// mercSplashLocked is the creatures a merc's Master Class hit splashes
// (CastSpell.MercSplash) round its target t: those within its area's radius
// that already fight its team, the merc may fight and it reaches, nearest t
// first, up to the area's cap with t counted; none for any other spell.
// Must be called with the lock held.
func (w *World) mercSplashLocked(ms *mercState, s *CastSpell, t *NPC, now time.Time) []*NPC {
	if !s.MercSplash || s.Area.Centre != AreaOnTarget {
		return nil
	}
	m := ms.npc
	r := s.Area.radiusFor(true)
	team := w.mercTeamIDsLocked(ms)
	place := areaPlace{world: t.World, caster: [3]float32{m.X, m.Y, m.Z}, centre: [3]float32{t.X, t.Y, t.Z}, onOther: true}
	var out []*NPC
	for _, id := range w.SpatialIndex.QueryRadius(t.X, t.Z, r) {
		o := w.NPCs[id]
		if o == nil || o == t || o.Dead || o.World != t.World || !mercMayFight(m, o) || o.NPCType&0x80 != 0 || o.hiddenAt(now) ||
			!team[o.CurrentEnemy] || w.areaSparesLocked(o) {
			continue // what fights its team alone: it pulls nothing (nor npcnoarea's: noarea.go)
		}
		if dist3(o.X, o.Y, o.Z, t.X, t.Y, t.Z) > r || !w.reachesLocked(place, o.X, o.Y, o.Z) {
			continue
		}
		out = append(out, o)
	}
	sort.Slice(out, func(i, j int) bool {
		return dist3(out[i].X, out[i].Y, out[i].Z, t.X, t.Y, t.Z) < dist3(out[j].X, out[j].Y, out[j].Z, t.X, t.Y, t.Z)
	})
	if most := s.Area.most() - 1; len(out) > most {
		out = out[:max(most, 0)]
	}
	return out
}

// mercHeals is whether s is one of the merc's heals (a heal, a heal over time,
// a group's) or a power gift, which go where its heals go (mercHealTeamLocked)
// and which its sight holds as they land (the file's doc); its buffs are not
// held to it, as before.
func mercHeals(s *CastSpell) bool {
	u := mercUseOf(s)
	return u == useHeal || u == useHoT || u == useGroupHeal || u == usePower
}

// mercSeesIDLocked reports a line of sight from the merc to the body of id
// (sight.go): itself, and one it cannot find, always (mercHelpLocked finds
// none). Must be called with the lock held.
func (w *World) mercSeesIDLocked(ms *mercState, id EntityID) bool {
	m := ms.npc
	if id == m.ServerID {
		return true
	}
	if p := w.Players[id]; p != nil {
		return w.mercSeesLocked(ms, mercMate{p: p})
	}
	if n := w.NPCs[id]; n != nil {
		return w.mercSeesLocked(ms, mercMate{n: n})
	}
	return true
}

// mercHelpLocked lands a merc's beneficial spell on one: a player as a
// player's cast lands on it (its heal told to it from the merc, its buff's
// line and its heal over time's rules), a merc as on a pet (its buffs its
// stats: syncMercBody). The merc's body is the caster: its stats scale the
// figures. Must be called with the lock held.
func (w *World) mercHelpLocked(ms *mercState, s *CastSpell, id EntityID, now time.Time) {
	w.mercHelpToLocked(ms, s, id, false, now)
}

// mercHelpToLocked is mercHelpLocked, for one of a group's cast (group) or
// not: who takes it is mercSpellTeamLocked's. Must be called with the lock
// held.
func (w *World) mercHelpToLocked(ms *mercState, s *CastSpell, id EntityID, group bool, now time.Time) {
	defer w.dpsBySetLocked(ms.npc.ServerID)() // its figures on its meter line (dpsmerc.go)
	cs := &castState{spell: *s, caster: ms.npc.ServerID, targets: []EntityID{id}}
	cs.spell.figures = figuresMerc                                   // a merc's figures to a client that colours them (numbertags.go)
	cs.spell.Def.Effects = mercHelpEffects(ms, cs.spell.Def.Effects) // its class's share of its heals and power (mercHelpPct)
	// its own pet (mercpetbuff.go)
	if w.mercPetLandLocked(ms, cs, id, now) {
		return
	}
	// its own, and those of its group its stance has the spell reach
	// (merccall.go): a cast at another (one who left the group since it was
	// begun) lands on no one
	if !w.mercMayHelpLocked(ms, id) && !mercTeamHas(w.mercSpellTeamLocked(ms, s, group), id) {
		return
	}
	if p := w.Players[id]; p != nil {
		// not on one whose fight became its own while the cast was on its way
		// (ownfight.go, petition 1491)
		if !p.IsDead() && !p.respawnPending() && !w.ownFightLocked(p) {
			w.landOnPlayerLocked(cs, ms.body, nil, p, now)
		}
		return
	}
	if n := w.NPCs[id]; n.isMerc() && !n.Dead {
		w.landOnPetLocked(cs, ms.body, nil, n, now)
		syncMercBody(n.merc)
	}
}

// mercSpellPct is the share, in percent, of its spells' damage a merc of
// the class deals: a wizard's 50 (a GM's petition 1907: "Nerf the
// damage per cast on the mercenary wizard by 35%", 65; then his petition 1954:
// "The wizard mercenary is still too powerful. Reduce its damage by an
// additional 15% across the board", 15 more off), every other class's whole.
// mercMeleePct is the same for its melee and its shots: a wizard's 85 (1954's
// "across the board": the 15 alone, 1907 was its casts'). A player wizard is
// untouched.
//
// mercHelpPct is the share, in percent, of what its heals and its power
// spells give that a merc of the class gives: a bard's 90 (the owner,
// 2026-12-09: "the minstrel and bard in general merc is way overtuned, nerf
// its healing and mana regen spells output by 10% overall": a bard of the
// Minstrel Master Class or none), every other class's whole. Its songs that
// heal and give power over time, now and each tick, on its team and on
// itself, a tap's take too. A player bard is untouched.
var (
	mercSpellPct = map[int]int{13: 50}
	mercMeleePct = map[int]int{13: 85}
	mercHelpPct  = map[int]int{classBard: 90}
)

// mercHelpShare is n, a merc's heal or power given outside a spell's landing
// (a tap's take), after its class's share (mercHelpPct): at least 1 of one
// that gave any.
func mercHelpShare(ms *mercState, n int) int {
	return mercShare(mercHelpPct, ms, n)
}

// mercHelpEffects is a merc's spell's effects as they land, its class's share
// (mercHelpPct) on each that heals or gives power, now or over time (a HoT or
// PoT stat too): SpellEffect.SharePct, which spellAmount takes off its figure
// above 0, its scale and cap included. A price or a hit (a figure below 0),
// and every other part, land whole; the book's spell is unchanged.
func mercHelpEffects(ms *mercState, effects []SpellEffect) []SpellEffect {
	pct, ok := mercHelpPct[ms.kit.Class]
	if !ok {
		return effects
	}
	var out []SpellEffect
	for i, e := range effects {
		if !mercRestores(e) {
			continue
		}
		if out == nil {
			out = slices.Clone(effects)
		}
		out[i].SharePct = pct
	}
	if out == nil {
		return effects
	}
	return out
}

// mercRestores is whether an effect restores hit points or power: now, each
// tick, or as a HoT or PoT stat. Set (a figure set, not added) is not.
func mercRestores(e SpellEffect) bool {
	if e.Set {
		return false
	}
	switch e.Kind {
	case EffectHP, EffectHPTick, EffectPower, EffectPowerTick:
		return true
	case EffectStat:
		return e.Stat == StatHoT || e.Stat == StatPoT
	}
	return false
}

// mercSpellShare is n, a merc's spell damage (a hit or a tick), after its
// class's share: at least 1 of a hit that did any.
func mercSpellShare(ms *mercState, n int) int {
	return mercShare(mercSpellPct, ms, n)
}

// mercMeleeShare is n, a merc's melee hit or shot, after its class's share: at
// least 1 of a hit that did any.
func mercMeleeShare(ms *mercState, n int) int {
	return mercShare(mercMeleePct, ms, n)
}

func mercShare(pcts map[int]int, ms *mercState, n int) int {
	pct, ok := pcts[ms.kit.Class]
	if !ok || n <= 0 {
		return n
	}
	return max(n*pct/100, 1)
}

// mercHarmLocked lands a merc's harmful spell on t: its share on itself (a
// taunt's AC: mercSelfShareLocked), each hit a player's figure of its body
// less what the creature resists, through the balance as a player's spell
// (dealtLocked), its life tap's take back on it; its hate; what lasts (a
// damage over time, whose ticks are its hits: mercTickLocked; a nuke's
// debuff) as a player's lands on a creature. Must be called with the lock
// held.
func (w *World) mercHarmLocked(ms *mercState, s *CastSpell, t *NPC, now time.Time) {
	m, b := ms.npc, ms.body
	if !w.petUndeadMayLocked(s, t) {
		return
	}
	w.mercSelfShareLocked(ms, s, now)
	angered := false
	for _, e := range s.Def.Effects {
		if e.Self {
			continue
		}
		switch e.Kind {
		case EffectHP:
			if e.Amount >= 0 {
				continue
			}
			n := creatureResists(e.Resist, t, arcaneDebuffed(e.Resist, t, debuffScaled(e, t, spellAmount(e, b), now), now), now)
			if n >= 0 {
				continue
			}
			dealt := mercSpellShare(ms, w.dealtLocked(t, b, -n))
			killed, took := w.mercHitTookAsLocked(ms, t, dealt, numberSpell, resistClass(e.Resist), now)
			angered = true
			if e.Drain != DrainNone {
				w.mercDrainHPLocked(ms, s, e, drainShare(e, t.tapTake(dealt, took))) // a life tap's take, whole though it killed (lifetap.go; dpsmerc.go)
			}
			if killed {
				return
			}
		case EffectPower:
			// the necromancer's Power path (Power Gale to Power Vortex): the
			// foe's power drained to the merc's team, as a player's cast gives
			// its group (Heirloom petition 3134: none was given; dpsmerc.go)
			if e.Amount < 0 && e.Drain == DrainGroup {
				w.mercDrainPowerLocked(ms, s, drainShare(e, -spellAmount(e, b)))
				angered = true
			}
		case EffectHate:
			// a taunt puts the merc at the top of its target's hate, as a pet's
			// taunt does (pet.go's petTopHateLocked), its line's hate on top:
			// a tank holds what it taunts, as a player's taunt does since
			// 2026-11-11 (taunt.go); a hit's hate (Hero's Blow) is added alone
			if add := w.tauntAddPct; isTaunt(s) && add > 0 && t.Dummy == NotDummy && t.challenge == nil {
				// tauntadd.go: a player's taunt of its class, its hate added alone; no raise or
				// hold, and none left from before
				t.taunt = tauntHold{}
				w.updateAggro(t, m.ServerID, int(pctOf(pctOf(int64(playerTauntHate(max(spellAmount(e, b), 1))), add), playerTauntHatePct(b.Class))))
			} else if isTaunt(s) {
				w.petTopHateLocked(m, t)
				if t.Dummy == NotDummy && t.challenge == nil {
					t.taunt = tauntHold{by: m.ServerID, until: holdNow().Add(tauntHoldFor)} // taunthold.go
				}
				w.updateAggro(t, m.ServerID, max(spellAmount(e, b), 1))
			} else {
				w.updateAggro(t, m.ServerID, spellAmount(e, b))
			}
			angered = true
		}
	}
	if !angered {
		w.updateAggro(t, m.ServerID, 1) // a spell that only lasts angers it all the same
	}
	// what lasts of it on the creature, its own parts alone
	rest := *s
	rest.Def.Effects = nil
	for _, e := range s.Def.Effects {
		if !e.Self {
			rest.Def.Effects = append(rest.Def.Effects, e)
		}
	}
	cs := &castState{spell: rest, caster: m.ServerID, targets: []EntityID{t.ServerID}}
	ae := lasting(cs, b, now)
	if ae != nil && t.raidBossCombat() {
		ae.clearRootAndSnare()
	}
	if ae != nil && s.Def.hasIllusion() && w.bossKeepsFormLocked(t) {
		w.bossKeepsFormMarkLocked(s.Name, t, ae) // bossform.go: a merc's thrown potion's mark too
	}
	if ae == nil || !(ae.HPTick < 0 || ae.Mods != (StatMods{}) || ae.Root || ae.Snare) {
		return
	}
	ae.merc, ae.Caster = m.ServerID, m.ServerID
	ae.HPTick = min(ae.HPTick, 0) // a heal over time on a creature is no merc's
	// a debuff's line is its class's (buffline.go)
	ae.Line, ae.Rank = creatureLine(&rest, m.Class), lineRank(&rest)
	keep := t.Effects[:0]
	for _, e := range t.Effects {
		if e.SpellID != s.SpellID || e.merc != m.ServerID {
			keep = append(keep, e)
		}
	}
	for i := len(keep); i < len(t.Effects); i++ {
		t.Effects[i] = nil
	}
	t.Effects = append(keep, ae)
	t.syncEffectMaxHP()
	if w.affected == nil {
		w.affected = make(map[EntityID]*NPC)
	}
	w.affected[t.ServerID] = t
	if ae.Root || ae.Snare {
		t.stopMoving()
	}
	log.Printf("Merc: %s's %q puts %q on %s for %v (%d a tick)", ms.owner.Name, m.Name, s.Name, t.Name, ae.Until.Sub(now), -ae.HPTick)
	w.tickNPCEffectLocked(t, ae, now)
}

// mercSelfShareLocked puts a harmful spell's share on its caster on the merc
// (a taunt's "Increase AC by 500 to Self" for the spell's time: the Pillars),
// as a player's own share is its own (lifetap.go's landOnCasterLocked): its
// stats as an effect of its own, its heal now. A price (hit points taken) is
// left unpaid. Must be called with the lock held.
func (w *World) mercSelfShareLocked(ms *mercState, s *CastSpell, now time.Time) {
	m, b := ms.npc, ms.body
	var mods StatMods
	stats := false
	for _, e := range s.Def.Effects {
		if !e.Self {
			continue
		}
		switch n := spellAmount(e, b); e.Kind {
		case EffectStat:
			mods.add(e.Stat, n)
			stats = true
		case EffectHP:
			if n > 0 {
				heal := mercHelpShare(ms, n)
				m.HP = min(m.HP+heal, m.MaxHP)
				w.healHateLocked(m.ServerID, m.ServerID, heal)
			}
		}
	}
	if !stats || s.Def.Duration <= 0 {
		return
	}
	ae := &ActiveEffect{SpellID: -s.SpellID, Name: s.Name, Icon: s.Icon, Caster: m.ServerID, Until: now.Add(s.Def.Duration), Mods: mods}
	putOnPetLocked(m, s, ae) // its own effect (its id negative), apart from what the spell puts on its target
	syncMercBody(ms)
}

// spellOutranks is buffline.go's lineOutranks for two spells by their figures
// (staticMods): a gives more of the stats their lines share, or as much and
// is of a higher rank (ra, rb), or of one rank when first is true.
func spellOutranks(a, b *CastSpell, ra, rb int, first bool) bool {
	ea := &ActiveEffect{Line: EffectLine(a), Mods: staticMods(a)}
	eb := &ActiveEffect{Line: EffectLine(b), Mods: staticMods(b)}
	if sa, sb := lineStrength(ea, eb), lineStrength(eb, ea); sa != sb {
		return sa > sb
	}
	return ra > rb || ra == rb && first
}

// mercDebuffTurnLocked is a debuff the merc puts on its target now, if one is
// due (the file's doc). It reports a cast begun. Must be called with the
// lock held.
func (w *World) mercDebuffTurnLocked(ms *mercState, t *NPC, now time.Time) bool {
	if t == nil || t.Dead {
		return false
	}
	m := ms.npc
	if (ms.role == roleHealer || ms.kit.Class == classBard) && m.Power*100 < m.MaxPower*mercHealerSpare {
		return false // its power for its heals, its songs
	}
	if !ms.mercReactedLocked(t, now) {
		return false // a moment before it turns on a new foe (mercoffbeat.go)
	}
	keep := w.mercTauntKeepLocked(ms, t) // a tank's round of quick taunts (mercholdtaunt.go)
	for _, sp := range ms.mercBook() {
		s := sp.s
		if sp.use != useDebuff || !ms.mercReady(s, now) || !mercReaches(m, s, t.X, t.Y, t.Z, npcReachExtra(t)) ||
			!w.petUndeadMayLocked(s, t) || w.mercDebuffUpLocked(ms, s, t, now) || mercKeepsFor(m, s, keep) {
			continue
		}
		w.mercCastLocked(ms, s, t.ServerID, false, now)
		return true
	}
	return false
}

// mercDebuffUpLocked is whether the debuff s is up on t, from anyone: a
// merc's cast of it (or of its line) on its way to t, or on t with more than
// its cast's time and landing to run, or one of its line on t that ranks with
// it or above (creatureLine, as a merc's lands: mercHarmLocked). Must be
// called with the lock held.
func (w *World) mercDebuffUpLocked(ms *mercState, s *CastSpell, t *NPC, now time.Time) bool {
	line, rank := creatureLine(s, ms.npc.Class), lineRank(s)
	for _, c := range w.mercCasts {
		if c.target != t.ServerID {
			continue
		}
		if c.spell.SpellID == s.SpellID || line != "" && sameLine(creatureLine(&c.spell, c.ms.npc.Class), line) {
			return true
		}
	}
	lead := s.CastTime + castLand
	for _, e := range t.Effects {
		if e.Until.Sub(now) <= lead {
			continue
		}
		if oneSpell(e.SpellID, s.SpellID) || line != "" && e.Line != "" && sameLine(e.Line, line) && e.Rank >= rank {
			return true
		}
	}
	return false
}
