package entity

import (
	"log"
	"strings"
	"sync/atomic"
	"time"

	"github.com/eqoa/server/internal/session"
)

// wornshield.go — worn items that answer a creature's melee hit on their
// wearer, as a damage shield does (dshield.go). The user, 2026-11-05:
// "breastplate of the anointed isnt using its effect yet. it is like a damage
// shield, but heals on contact base starting at 25, max at 75 cha scales it",
// then "IoD Splendor paladin plate does 30 damage and heals 15 per hit. no
// scaling" and "Crown of the Jaguar all class all race head piece. 30 damage
// a hit, 15 heal no scale. also nightshade gloves are the same", and
// "Seraphic Planar Breatplate PoS SK breastplate 75 heal and damage. scales
// with int higher, one of the very best in the game", and "traitorous
// breastplate, worldbreaker breastplate, grundleskin 25 heal on contact
// only" (the three level 58 chest pieces of 401 AC); then a sheet of the
// named armour's procs (the user's photo of "Named/Unique Armor — Proc
// Verbiage (crowd-sourced, ungraded)", players' testimony), whose figures
// the rest are, and whose formula the Anointed's is (the user's choice:
// "procs 15 + 10% cha, so at 600 cha procs for 75"). This server holds no
// record of any of these effects (no itemeffect row, weaponproc 0); the
// rules are ours:
//   - each answers every melee hit a creature lands on its wearer while the
//     wearer stands after it (playerShieldsLocked's callers: a creature's
//     round, a class template's special, a dummy's hit), beside any spell
//     shield on it (an item's own effect, not one of a buff line); the
//     sheet's "proc" read as every hit, as the user read it ("25 heal on
//     contact"), and its element (AR, CR, FR, PR) as nothing: no shield's
//     damage is resisted here;
//   - its damage is the wearer's, as a damage shield's answer is (the 0x00B1
//     at the creature with the shields' visual, then spellHitLocked: the
//     figure, the hate, a kill's XP and faction), on undead alone for one
//     that says so (undeadLocked: npcundead, else the name); a range ("Ds
//     39-40") rolled each hit;
//   - its heal is the wearer's own hit points back (told with 0x00DB, whole,
//     as a heal is, when the wearer was short of its most), its power the
//     wearer's own power back ("mana proc 15 every hit"; no figure is told:
//     the stat channel carries it). Its heal credits the wearer with its full
//     amount on each creature already fighting the wearer;
//   - a heal by a stat's percent (the Anointed's 15 + 10% of CHA, no most)
//     takes the stat as the client shows it (StatNow: within its cap, 400 at
//     level 50 and up, more with the cap masteries); one in a line (the
//     Seraphic Planar's, the user's choice: 75 at none of its INT to 120 at
//     the wearer's INT cap, its damage the same; 225 until the user's "the
//     damage/heal shield should scale to 120 damage", 2026-11-08) goes from
//     its figure at none of the stat to its most at the cap.
// The sheet's rows with no figure (Imperial Breastplate, Shield of the Isle,
// Sandals of the Burning Sands), with no effect of these kinds (Tobrin's
// Eyepatch's anti-aggro, the Desecrated breastplate's arcane resist debuff)
// or with a figure of nothing
// said ("Imperial Forged: 120") are not read; nor are its items this server
// has no record of (Deathwall Shroud, Serrated breastplate, Sanctified
// Chestguard, Spiked chestguard, Isleguard Tunic, Thorned Belt).

// WornShield is what a worn item does at each creature's melee hit landed on
// its wearer. Item is the record's name, for the log.
type WornShield struct {
	Item string
	// Buff is an Ascended raid item's timed on-hit effect.
	Buff *CastSpell
	// Damage to the creature: Damage, or a roll from Damage to DamageTo; on
	// undead alone when Undead
	Damage, DamageTo int
	Undead           bool
	// Heal is hit points back to the wearer, Power power back
	Heal, Power int
	// Scale is the stat that raises them: with Line, Damage and Heal go in a
	// line to DamageMax and HealMax at the wearer's cap of the stat; else
	// HealPct percent of the stat is added to the heal, never past HealMax
	// (0: no most)
	Scale              Stat
	Line               bool
	DamageMax, HealMax int
	HealPct            int
	// HealResist is the resist of the creature that hit which lowers the heal
	// (StatNone: none does), in a line from Heal at none of it to ResistedHeal
	// at all of it (atResist). Damage is never resisted.
	HealResist   Stat
	ResistedHeal int
	// SelfCost is hit points the hit costs the wearer besides its own, for
	// which the wearer and its group near gain GroupHeal hit points and
	// GroupPower power (wornMartyrLocked)
	SelfCost, GroupHeal, GroupPower int
}

// wornShields are the items that do so, by their record's name in any case
// (both of the nightshade gloves' records: 3203 any class, 1214 a caster's;
// the Seraphic Planar's record is "seraphic planar chestplate", 8527, the
// Worldbreaker's "worldbreaker chestguard", 1019, and the grundleskin chest
// piece "Grundleskin Guard", 6513, each with the user's word for it beside
// it); wornShieldsByPattern are those keyed by their record, a name another
// record shares (the named Mithril Breastplate, 2251, and the crafted
// "mithril breastplate", 703150, a smith's, of no proc).
var wornShields = map[string]WornShield{
	"breastplate of the anointed": anointed,
	"splendor":                    {Damage: 30, Heal: 15},
	"crown of the jaguar":         {Damage: 30, Heal: 15},
	"nightshade gloves":           {Damage: 30, Heal: 15},
	"seraphic planar chestplate":  seraphicPlanar,
	"seraphic planar breastplate": seraphicPlanar,
	"traitorous breastplate":      {Heal: 25},
	"worldbreaker chestguard":     {Heal: 25},
	"worldbreaker breastplate":    {Heal: 25},
	// the Testing Heroes Vendor's weakened copy of it, at 70% of 25, half up, not
	// WeakenedPercent (the owner, 2026-12-08, work board 3032: "weakened should be
	// -30% everything but all/all")
	"weakened worldbreaker chestguard": {Heal: 18},
	"grundleskin guard":                {Heal: 25},
	"grundleskin breastplate":          {Heal: 25},
	// the sheet's
	"baleful hide chestguard":   {Damage: 23, DamageTo: 24},
	"coat of jagged rust":       {Damage: 39, DamageTo: 40},
	"golden spiked boots":       {Damage: 30},
	"oppressive boots":          {Damage: 25}, // the owner, 2026-12-01 (Heirloom petition 3785)
	"guard of the deep":         {Damage: 20},
	"rune crested gloves":       {Damage: 30},
	"stinging kite shield":      {Damage: 20},
	"thornlink":                 {Damage: 40},
	"positronian energy shield": {Damage: 125, Undead: true}, // 125 (Heirloom petition 2721; Cryptic Souls procingarmour.htm, 2009-10-25: "125 dmg shield proc"); 100 by board 1249, 200 before
	"marauder breastplate":      {Damage: 10, Heal: 5},
	"tower of woe":              {Damage: 90, Heal: 45},
	"mithron chestplate":        {Heal: 15, Power: 15}, // QuestMasters' 15 (the sheet's 10)
	"coralium chestguard":       {Power: 15},
	"coral tunic":               {Power: 25},
	"fathomsteel guard":         {Power: 15},
	"festertwig":                {Power: 15},
	// QuestMasters' list of procing items (2006, the owner's source 2026-11-12):
	// "Bracers of toxicity 64 dmg shield", "Golden spiked Gloves; 20 ds", and
	// "Boots of Burning Sand are all/all. Proc a 35 fire based DS", this server's
	// record of which is the all/all "Sandals of the Burning Sands" (the list's
	// other line of them: "Fire based damage shield", no figure)
	"bracers of toxicity": {Damage: 64},
	// the same wrist drop as the other classes' records of it (a GM's
	// Plane of Disease loot of 2026-11-12: the Vambracers for the knights'
	// and warriors' mask, the Wristguards for the priests' and casters'),
	// which carried no hit effect, so their wearers, and their Ascended
	// copies', got nothing (the owner, 2026-11-20: "ascended bracers of
	// toxicity ... dont proc but the regular bracers of toxicity do")
	"vambracers of toxicity":       {Damage: 64},
	"wristguards of toxicity":      {Damage: 64},
	"golden spiked gloves":         {Damage: 20},
	"sandals of the burning sands": {Damage: 35},
	// heroic Guk's tunic (a GM, 2026-11-13, work board 1312: "a stackable
	// with other gear and buffs 20 heal damage shield"); its old copies,
	// renamed "Legacy Fungal Spore Tunic", have none (the whole name keys)
	"fungal spore tunic": {Heal: 20},
	// the Storyteller's: a players' guide to his rewards (2010-07-31): "You take
	// 100 extra dmg a swing on top of the mobs normal damage and it gives 50
	// power 50 heal to the group per swing" (the owner's yes, 2026-12-17,
	// Heirloom petitions 4169 and 4820)
	"martyr's breastplate": {SelfCost: 100, GroupHeal: 50, GroupPower: 50},
	// Packmaster's own ring (Heirloom petition 3035, the owner: "Grant as
	// asked"): "a health proc like the Ascended Sepheric Planar Breastplate",
	// so the Ascended Seraphic Planar's answer as it is, 83 at none of the
	// wearer's INT to 132 at its cap, heal and damage alike
	"packmaster's band of darkness": seraphicPlanar.ascended(),
	// (the heirlooms' chest piece healed as the Anointed from 2026-11-06 04:00
	// to the next deploy: the user, "give it a healing effect per hit like the
	// breastplate of the anointed", then "lets turn off the healing effect on
	// hit from heirloom")

	// (a record named "Weakened <one of these>" is that one's at WeakenedPercent:
	// WornShieldOf; one listed here by its own name, as the weakened worldbreaker
	// chestguard, is as listed)
}

// ascendedAnointedPattern is the Ascended Breastplate of the Anointed's record, 980040.
const ascendedAnointedPattern = 980040

// ascendedAnointed is the Ascended Breastplate of the Anointed's: the Seraphic
// Planar's curve driven by CHA, 75 at none of it to 120 at its cap, its heal still
// hate (Heirloom petition 3210, the owner's word: "match the SK"). It is taken
// as written, not a tenth more (WornShieldOf).
var ascendedAnointed = WornShield{Heal: 75, HealMax: 120, Scale: StatCha, Line: true}

var wornShieldsByPattern = map[int]WornShield{
	2251: {Power: 15},  // Mithril Breastplate
	6655: {Damage: 40}, // Oppressive Breastplate (owner approval, work board 2829)
}

// liveWornShield is one of the Live shard's own worn items: its record's name,
// as its key in wornShields would be, and what it does there.
type liveWornShield struct {
	name   string
	shield WornShield
}

// liveWornShields are the items that do something else on the Live shard
// (SetWornShieldShard), by record and name both, so no copy, namesake or other
// record takes one (a GM, 2026-12-01, work board 2689 and 2691):
//   - the Firesheen shield's 25 is Cryptic Souls' (procingarmour.htm, 2009-10-25:
//     "25 Heal shield"); at every hit is ours;
//   - the Tower of Woe's 50 and 25 are the same page's ("25 heal proc/50 dmg
//     shield"). A players' list of 2006 (Allakhazam, "A List of PROCing Items")
//     has the heal at 5 against a creature of the most AR; from 25 at none, in a
//     line to it, and the rounding are ours.
var liveWornShields = map[int]liveWornShield{
	6069: {"firesheen shield", WornShield{Heal: 25}},
	6089: {"tower of woe", WornShield{Damage: 50, Heal: 25, HealResist: StatAR, ResistedHeal: 5}},
}

// wornShieldsLive is whether this server is the Live shard.
var wornShieldsLive atomic.Bool

// SetWornShieldShard says which shard this server is (gm.shard_id; unset is
// Heirloom's, as the GM panel's ownShard has it). Only Live's has items of its
// own (liveWornShields). Call it before any gear is read.
func SetWornShieldShard(id string) {
	live := strings.EqualFold(strings.TrimSpace(id), "live")
	wornShieldsLive.Store(live)
	if live {
		log.Printf("Worn shields: the Live shard's own (%d items)", len(liveWornShields))
	}
}

// liveWornShieldOf is the item's on the Live shard, false on any other and for
// an item with none of its own there.
func liveWornShieldOf(patternID int, itemName string) (WornShield, bool) {
	if !wornShieldsLive.Load() {
		return WornShield{}, false
	}
	l, ok := liveWornShields[patternID]
	if !ok || !strings.EqualFold(strings.TrimSpace(itemName), l.name) {
		return WornShield{}, false
	}
	l.shield.Item = itemName
	return l.shield, true
}

// anointed is the Breastplate of the Anointed's: 15 and a tenth of the wearer's CHA
// back at each hit, the heal's figure hate (the file's doc). It had a most of 75 from
// 2026-11-05 to 12-17 (the owner's yes to none, Heirloom petition 4829: 640 CHA heals 79).
var anointed = WornShield{Heal: 15, HealPct: 10, Scale: StatCha}

// WeakenedPrefix is what a weakened record's name is its base's after: the Testing
// Heroes Vendor's copies (petition 1471: "a nerfed version of
// breastplate of the annointed regular ... call it weakened BPOA"; 1516, the
// Seraphic Planar Breastplate's "weakened -50% stats including proc"), each a record
// of its own (tools/seed_testing_heroes.py, tools/heroes_more_20261111.py), whose
// hit effect is its base's by name at WeakenedPercent (WornShieldOf). The record's
// own figures are halved where it is written; this is only what no column holds.
const WeakenedPrefix = "Weakened "

// WeakenedPercent is what a weakened record's hit effect is of its base's: half
// (petition 1520: "they need to be 50% as effective now on proc and
// stats"; 70, "30% less", from petition 1471 until then).
const WeakenedPercent = 50

// weakened is the hit effect as a weakened record's worn item has it: its damage,
// heal and power figures at WeakenedPercent, in whole numbers, half up, as a copy's
// are scaled (ascended.go, imported.go): the Anointed's 15 + 10% of CHA is 8
// + 5%, the Seraphic Planar's 75 to 120 is 38 to 60.
func (s WornShield) weakened() WornShield {
	f := func(v int) int {
		if v <= 0 {
			return v
		}
		return (v*WeakenedPercent + 50) / 100
	}
	s.Damage, s.DamageTo, s.Heal, s.Power = f(s.Damage), f(s.DamageTo), f(s.Heal), f(s.Power)
	s.DamageMax, s.HealMax, s.HealPct = f(s.DamageMax), f(s.HealMax), f(s.HealPct)
	s.SelfCost, s.GroupHeal, s.GroupPower = f(s.SelfCost), f(s.GroupHeal), f(s.GroupPower)
	return s
}

// seraphicPlanar is the Plane of Sky's shadow knight breastplate's (its
// record "Seraphic Planar Breastplate" since 2026-11-08, the user's: "name is
// supposed to be breast plate not chest piece").
var seraphicPlanar = WornShield{Damage: 75, DamageMax: 120, Heal: 75, HealMax: 120, Scale: StatInt, Line: true}

// WornShieldOf is the item's, by its record (patternid), else by its name (a
// "Weakened <name>" its base's, weakened); false for an item that does nothing at
// a hit. A copy's is its base's: an import's damped (imported.go), an Ascended
// record's a tenth more (ascended.go), both for an import of an Ascended record.
// The Live shard's own items come first (liveWornShieldOf).
func WornShieldOf(patternID int, itemName string) (WornShield, bool) {
	if s, ok := liveWornShieldOf(patternID, itemName); ok {
		return s, true
	}
	record, lookup, imported, ascended := copyRecord(patternID, itemName)
	s, ok := wornShieldsByPattern[record]
	weak := false
	if !ok {
		key := strings.ToLower(strings.TrimSpace(lookup))
		s, ok = wornShields[key]
		if base, cut := strings.CutPrefix(key, strings.ToLower(WeakenedPrefix)); !ok && cut {
			s, ok = wornShields[strings.TrimSpace(base)]
			weak = ok
		}
	}
	if !ok && ascended {
		s.Buff = skyRaidWornBuff(record, imported)
		ok = s.Buff != nil
	}
	if patternID == ascendedAnointedPattern && record == 1076 && ascended {
		s, ok, ascended = ascendedAnointed, true, false
	}
	if ok {
		s.Item = itemName
		if weak {
			s = s.weakened()
		}
		if ascended {
			s = s.ascended()
		}
		if imported {
			s = s.imported()
		}
	}
	return s, ok
}

// lineScaled is a figure from lo at none of the stat to hi at its cap, v the
// wearer's (lo with no more than lo to go to).
func lineScaled(lo, hi, v, cap int) int {
	if hi <= lo || cap <= 0 {
		return lo
	}
	v = max(0, min(v, cap))
	return lo + (hi-lo)*v/cap
}

// forWearer is its damage, heal and power on p at a hit, its stat as the
// client shows it, a range rolled with intn.
func (s WornShield) forWearer(p *Player, intn func(int) int) (damage, heal, power int) {
	damage, heal, power = s.Damage, s.Heal, s.Power
	if s.DamageTo > s.Damage {
		damage += intn(s.DamageTo - s.Damage + 1)
	}
	if s.Scale == StatNone {
		return damage, heal, power
	}
	v := p.StatNow(s.Scale)
	if s.Line {
		cap := p.StatCapOf(s.Scale)
		return lineScaled(s.Damage, s.DamageMax, v, cap), lineScaled(s.Heal, s.HealMax, v, cap), power
	}
	heal += max(v, 0) * s.HealPct / 100
	if s.HealMax > 0 {
		heal = min(heal, s.HealMax)
	}
	return damage, heal, power
}

// atResist is a heal of heal (forWearer's) when what hit the wearer has pct
// percent of HealResist, 0 to npcResistMax: in a line down to ResistedHeal, to
// the nearest whole number. Any other item's heal is as it was.
func (s WornShield) atResist(heal, pct int) int {
	if s.HealResist == StatNone || heal <= s.ResistedHeal {
		return heal
	}
	pct = max(0, min(pct, npcResistMax))
	return roundHalfUp(float64(heal) - float64((heal-s.ResistedHeal)*pct)/float64(npcResistMax))
}

// wornShieldsLocked answers a creature's melee hit on a player with what its
// worn items do (Gear.Shields, handlers' wornGear): each one's damage, then
// its heal and power. It reports the creature's death. Must be called with
// the lock held, the player standing.
func (w *World) wornShieldsLocked(sess *session.Session, p *Player, npc *NPC, now time.Time) bool {
	died := false
	for _, s := range p.Gear.Shields {
		damage, n, power := s.forWearer(p, procIntn)
		n = s.atResist(n, creatureResistPct(s.HealResist, npc, now)) // before its damage, which may kill the creature
		if damage > 0 && !npc.Dead && (!s.Undead || w.undeadLocked(npc)) {
			w.broadcastCastLocked(p, npc.ServerID, 0, fxShieldHit)
			log.Printf("Shield: %s's %q answers %s for %d", p.Name, s.Item, npc.Name, damage)
			died = w.spellHitLocked(p, sess, npc, damage, numberProc) || died // a worn item's answer: a proc's (numbertags.go)
		}
		w.wornGiveLocked(p, sess, s, n, power)
		w.wornMartyrLocked(p, sess, npc, s, now)
	}
	return died
}

// wornGroupRange is how near its wearer a group member stands to gain by a worn
// item's hit: a group teleport's (the owner's yes, 2026-12-17).
const wornGroupRange = GateGroupRadius

// wornMartyrLocked is Martyr's Breastplate's answer to a creature's hit: its price off
// its wearer first, which may kill it, as a pact's may (a dummy's hit leaves it 1), then,
// the wearer standing, hit points and power to it and to each living player of its group
// within wornGroupRange and in its sight: players alone, as a proc's group heal is
// (procHealGroupLocked). A duel's hit sets off none of it (duelprocs.go). Must be called
// with the lock held.
func (w *World) wornMartyrLocked(p *Player, sess *session.Session, npc *NPC, s WornShield, now time.Time) {
	if p.IsDead() || (s.SelfCost <= 0 && s.GroupHeal <= 0 && s.GroupPower <= 0) {
		return
	}
	cost := s.SelfCost
	if npc.Dummy != NotDummy {
		cost = min(cost, p.HP-1)
	}
	if cost > 0 {
		p.HP = max(p.HP-cost, 0)
		p.StatsDirty = true
		w.tellAmountLocked(p, sess, p.ServerID, -cost, 0) // a price on the bearer: untagged (numbertags.go)
		if p.HP <= 0 {
			log.Printf("Shield: %s's %q costs it its last %d hit points", p.Name, s.Item, cost)
			p.setDeathCause(CauseSelf, s.Item) // hardcore.go
			w.playerDiedLocked(sess, p, now)
			return
		}
	}
	w.wornGiveLocked(p, sess, s, s.GroupHeal, s.GroupPower)
	given := 0
	for _, m := range w.groupMembersLocked(p) {
		if m == p || m.IsDead() || m.World != p.World || m.instanceKey() != p.instanceKey() || w.areaFoeLocked(p, m.ServerID) ||
			outOfRange(p, m.X, m.Y, m.Z, wornGroupRange) || !w.inSightLocked(p.World, p.X, p.Y, p.Z, m.X, m.Y, m.Z) {
			continue
		}
		w.healLocked(p, sess, m, s.GroupHeal, numberHeal)
		if gained := min(s.GroupPower, m.MaxPowerNow()-m.Power); gained > 0 {
			m.Power += gained
			m.StatsDirty = true
			w.dpsPowerLocked(p.ServerID, m.ServerID, gained)
		}
		given++
	}
	log.Printf("Shield: %s's %q costs it %d (HP %d): %d hit points and %d power to it and %d of its group",
		p.Name, s.Item, cost, p.HP, s.GroupHeal, s.GroupPower, given)
}

// wornGiveLocked is what a worn item gives its wearer at a hit: hit points, told as a
// heal is, and power, each given only when short of its most; the hit points' figure is
// told at the most too, as a proc's heal is (procHealLocked). Must be called with the lock
// held.
func (w *World) wornGiveLocked(p *Player, sess *session.Session, s WornShield, n, power int) {
	if p.IsDead() {
		return
	}
	if top := p.MaxHPNow(); n > 0 && p.HP < top {
		before := p.HP
		p.HP = min(p.HP+n, top)
		p.StatsDirty = true
		w.dpsWorthLocked(p.HP-before, func() { w.tellAmountLocked(p, sess, p.ServerID, n, numberHeal) }) // a worn item's heal at a hit: a heal's, as a proc's heal is (3022); the meter's (dpsheal.go)
		log.Printf("Shield: %s's %q heals it for %d (%d/%d)", p.Name, s.Item, n, p.HP, top)
	} else if n > 0 {
		w.dpsWorthLocked(0, func() { w.tellAmountLocked(p, sess, p.ServerID, n, numberHeal) })
	}
	w.healHateLocked(p.ServerID, p.ServerID, n)
	if top := p.MaxPowerNow(); power > 0 && p.Power < top {
		p.Power = min(p.Power+power, top)
		p.StatsDirty = true
		log.Printf("Shield: %s's %q gives it %d power (%d/%d)", p.Name, s.Item, power, p.Power, top)
	}
}
