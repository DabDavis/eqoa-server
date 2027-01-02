package entity

import (
	"errors"
	"fmt"
	"log"
	"math/rand"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
)

// potion.go — what using an item does: the alchemists' potions (F3
// 20261025-223151, -223841 and -223959, a GM's account of the live game; pass
// 5's 61b2f4e2: their summoning spells did nothing).
//
// An alchemist's spell summons the potions ("SELF Summon Watery Draught",
// "Summons Unstable Potion X3", EQOA-Data's words kept as spelleffect has
// them): at its landing the spell's words name an item, and the handlers give
// the caster that many of it (summonItemsLocked: the item by name, count the
// line's "xN", else three of a potion or of an item that stacks to three and
// one of anything else). Using one does what its row of table itemeffect says
// (database/itemeffect.go): a line in spelleffect's words, its first word
// whom it lands on.
//
//   - Drunk ("Self, ..."): a draught turns health into power (its health
//     taken at once, refused when that would kill), a speed potion is Spirit
//     of the Wolf and an invisibility potion invisibility, each on the effects
//     list by its own name and icon, a tonic a resist, a corrective or a
//     restorative takes harmful effects off ("Dispel Effect xN"), a returning
//     potion sends the drinker home, and a line that names a place sends it
//     there ("Self, Teleport to Surefall Glade", EQOAEmu's Surefall Potion,
//     2026-11-01): the spellgates row of that spell, else the first by its
//     spell whose place it is (gates.go), its drinker landed as a self
//     gate's caster; refused before anything is drunk when no row is that
//     place, or its world is one the drinker's game cannot load. A line
//     may cost an item and give one (handlers/potion.go: "Reagent X xN",
//     held to use it and taken with it, refused in red without; "Summon X",
//     given after it is used): Envar's gems (2026-11-01, EQOA-Data's
//     Envaric Ascension guide), each sending its user up one chamber of the
//     Prophet's tower and each needing the cracked gem the last one left
//     ("If you do not have that cracked version of the gem, you will not be
//     allowed to use the gem in the next chamber").
//   - Thrown ("Target, ..."): its hit and what lasts of it land on the
//     creature targeted, as a spell's would (landOnNPCLocked), within the
//     potion's throwing range, and on every creature within its splash
//     (itemeffect.area: the cocktails'); what its target alone takes beside
//     it is its row's target_line (a target-based area's first figure, the
//     workbook's HP1, the line its second, HP2: its legend's "AoE hits target
//     and also the radius from the target, including target a second time",
//     2026-11-01), so the target takes both and the rest of the splash the
//     line, what lasts of it on each once. A thrown potion is a ranged weapon
//     (F3 20261026-014336, a GM: "equips in the range attack slot, like a bow,
//     and fires as a range auto attack"): wear 16, a bow's, attack type 10,
//     worn in the ranged slot by Use, and each throw of the ranged
//     auto-attack is one of them, gone from the stack
//     (thrownPotionHitLocked). Use throws one only when it is worn nowhere
//     (a GM's potion; handlers/potion.go usesPotion). An auto-attack's throw
//     sets off its thrower's spell procs, the enchanter's line among them, as
//     a bow's shot does (jibrish, 2026-12-27: "alc thrown procs should work
//     with spell procs, like the enchanter proc line"): one roll a throw, on
//     the creature or foe thrown at and never on its splash, by the one proc
//     buff that works at a hit (procpick.go). A weapon's own proc and the
//     heroic ones stay melee's and a bow's (playerProcsLocked).
//
// A use may show a body (illusion.go; 2026-11-01, the user's "fix all these"
// of the potions that changed no body): its effect's name read as a spell's
// ("Illusion: Ogre", the Transformative Pill's) and its row's body (a CHAR.ESF
// CSprite's DictID as npcs.modelid holds it: the workbook's Alter Appearance
// sprite, the other way round). A drink shows its drinker in it as a spell's
// illusion does (a race's body of the drinker's own sex), a thrown potion the
// creature it hits, for what lasts of it (NPC.Body). Its line may give the body
// a size of its own ("Body Size 4.05": the Elixir of the Giant Gnome, petition
// 1471, a gnome as tall as a Hill Giant's player), in place of the body's own
// rule (a race's players' size).
//
// A drink may give training points ("Self, Increase Training Points by 5": the
// Tome of Heroic Training, petition 1471): unspent ones, told as a level's are
// (0x0036), kept apart from the levels' own (Player.BonusTP, training.go), and
// refused, nothing used, where the drinker's stats could not take them
// (TrainingRoom: the cap on unspent points).
//
// What ends one early is its row's: "attack" (a GM: a quickening "break[s] on
// any aggressive action done by the character": its auto-attack, a harmful
// cast or a throw), "damage" (a sublimation "drops on aggressive action ... or
// upon taking any damage": LastCombatTime, a hit taken or dealt, past its
// start), and wear, a percent chance each six-second tick (none's now: until
// 2026-12-28 the sublimations' 1%, our own). An effect's id is potionEffectBase
// less the item's id, so a second potion of a kind replaces the first and the
// rules come back after a logout.
//
// A line's time may be a least and a most ("Self, Invis, 5-10min"): one between
// them by chance at each drink, and what the drinker's timer shows (drawnTime).
// So the sublimations of the live game's alchemist guide (QuestMasters'
// "Alchemist 101", March 2006): "Invisibility Potion 1-10min", "Invisibility
// 5-10min", and the last's "set time: 10min".
//
// The numbers are EQOA-Data's where its lists give them (the "Mix Potion"
// lines are the thrown potions' hits) and ours elsewhere: the draughts mirror
// the alchemist's infusions of their levels, the tonics past the second rank
// and the throwing range are chosen (tools/seed_potions.py writes them, and a
// GM can change any of them).

// potionEffectBase is under every potion's effect id: the item's id is taken
// from it. No spell has a negative id, and food and drink's are -1001/-1002.
const potionEffectBase = -1_000_000

// PotionRange is how far a potion is thrown (the user, 2026-11-07: "alc pots range should be
// 30 max"); a thrown potion's swing goes by its record's range, 30 too (potion_range_20261107.py).
const PotionRange = 30

// PotionEffectID is the id of the effect an item's potion puts on.
func PotionEffectID(patternID int) int { return potionEffectBase - patternID }

// potionOfEffect is the item an effect id is a potion's, if it is one.
func potionOfEffect(id int) (int, bool) {
	if id > potionEffectBase {
		return 0, false
	}
	return potionEffectBase - id, true
}

// alchemistDraughtIntPct gives the Class Balancing mana bonus for the
// six Alchemist draughts a player can drink.
var alchemistDraughtIntPct = map[int]int{
	50023: 15,  // Watery Draught
	50024: 25,  // Weak Draught
	50025: 50,  // Draught
	50026: 85,  // Bitter Draught
	50027: 110, // Stout Draught
	50028: 150, // Infused Draught
}

func (ae *ActiveEffect) isPowerDraught() bool {
	patternID, potion := potionOfEffect(ae.SpellID)
	return potion && alchemistDraughtIntPct[patternID] > 0 && ae.PowerTick > 0 && ae.HPTick == 0
}

func (ae *ActiveEffect) draughtTicksLeft() bool {
	return ae.Ticks > 0 && ae.isPowerDraught()
}

// draughtTicksAtOnce is how many of a draught's mana ticks land as it is drunk.
const draughtTicksAtOnce = 2

// placePowerDraughtLocked sets the number of mana ticks before the effect
// replaces anything.
func (w *World) placePowerDraughtLocked(ae *ActiveEffect, now time.Time) {
	if ae.isPowerDraught() && ae.Ticks <= 0 {
		ae.Ticks = hotTicks(ae.Until.Sub(now))
	}
}

// tickDraughtAtOnceLocked gives the ticks a draught lands with after its
// first (addEffectLocked's): a player, July 2004, "When you drought you get 2
// immediate power recovery clicks and one slower one". A power over time on
// the drinker used to make all of them slow; the August 1, 2006 live notes
// ended that ("Draughts now hit on contact and stack properly with other PoT
// buffs on contact"). The rest come on the world's regen pulse (effectSystem).
func (w *World) tickDraughtAtOnceLocked(p *Player, ae *ActiveEffect, now time.Time) {
	if !ae.isPowerDraught() {
		return
	}
	for i := 1; i < draughtTicksAtOnce && ae.Ticks > 0; i++ {
		ae.NextTick, ae.atOnce = now, true
		w.tickEffectLocked(p, ae, now)
	}
}

// PotionEffect is what using an item does (an itemeffect row, read).
type PotionEffect struct {
	PatternID      int
	ItemName       string
	Name           string // on the effects list
	Icon           uint32 // its icon there
	Def            SpellDef
	Area           float32 // a thrown one's splash round its target
	BreaksOnAttack bool
	BreaksOnDamage bool
	WearPct        int
	Cures          int // harmful effects a drink takes off
	// Least is the least one use lasts when its line gives a least and a most
	// ("5-10min"; Def.Duration is the most), 0 for a set time (drawnTime)
	Least time.Duration
	// Body is the body it shows (its row's, SetBody), 0 none but its name's
	Body uint32
	// TargetShare is what a thrown one's target alone takes beside its line
	// (its row's target_line, SetTargetShare)
	TargetShare []SpellEffect
	// Cooldown is how long one who used it waits to use it again (its row's
	// cooldown; 0 none): the user, 2026-11-07, Reconstructive on the Heirloom
	// server, 15 minutes
	Cooldown time.Duration
	// MaxStack is its record's stack's most (itempattern.maxstack, 0 not
	// known): an alchemist merc brews a full stack of each potion it uses
	// (mercbrew.go)
	MaxStack int
	// Special is one of the Metal Moogie chain's uses its line names (moogieitems.go: PotionSnowball,
	// PotionInsight, PotionDeputy), "" for any other; SpecialFX a snowball's visual, SpecialSpell and
	// SpecialRadius a Deputy's Draught's spell and reach, and Grant that spell as the handler read its
	// record (nil: none, the draught refused)
	Special       string
	SpecialFX     uint32
	SpecialSpell  int
	SpecialRadius float32
	Grant         *CastSpell
	// Magic is an item used from the Magic tab, no thrown weapon (its record's
	// attack type not 10: the handlers set it, usePotion): its throw by Use
	// costs no power (petition 5166, Live: the magician's Lava
	// Stone "should not cost mana to use"). The power of a throw is the
	// alchemists' potions' (DefaultThrowPowerPct), every one a thrown weapon.
	Magic bool
	// FX is the visual its use plays (its line's "Visual 0x..." clause, readVisual; 0 none: a thrown one's
	// kind's stand-in, a drunk one nothing): Live petition 5173, of the magician's Lava Stone,
	// "should be a fire ball coming out of hand when thrown". Its stand-in, the damage one, is Fire Bolt's
	// (0xE78024D9: a cast and a hit at the target, no projectile, SPELLFX.CSF's caster list ending in a
	// PlayTargetInstant); Fingers of Flame's (0x889D7E79) casts from the hand and flies a fire projectile
	// (PlayTargetProjectile). A thrown one's 0x00B1 from its user to its target as a spell's (the Use's and
	// a worn one's auto-attack throws; a merc's throw is its own swing), a drunk one's on its drinker.
	FX uint32
}

// reVisual is a line's visual clause ("Target, Decrease Hitpoints by 214, Visual 0x889D7E79"): a 0x00B1
// DictID, hex or decimal, never the line's first clause. A parser before it read the clause as unread
// words and nothing more.
var reVisual = regexp.MustCompile(`(?i)\s*[,;]\s*visual\s+(0x[0-9a-f]{1,8}|\d{1,10})\s*\.?\s*([,;]|$)`)

// readVisual is the line's visual (0 none) and the line without its clause, for the spell-text reader.
func readVisual(line string) (uint32, string) {
	m := reVisual.FindStringSubmatchIndex(line)
	if m == nil {
		return 0, line
	}
	n := line[m[2]:m[3]]
	v, err := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(n), "0x"), base(n), 32)
	if err != nil {
		return 0, line
	}
	return uint32(v), line[:m[0]] + line[m[4]:m[5]] + line[m[1]:]
}

// reSpan is a line's time given as a least and a most ("1-10min"), a clause of
// its own.
var reSpan = regexp.MustCompile(`(?i)([,;]\s*)(\d+)\s*-\s*(\d+)\s*(sec|min)\b`)

// readSpan is the least a line's time may be (0: the line gives a set one) and
// the line with the most in its place, for the spell-text reader.
func readSpan(line string) (time.Duration, string) {
	m := reSpan.FindStringSubmatchIndex(line)
	if m == nil {
		return 0, line
	}
	unit := line[m[8]:m[9]]
	least, most := spellDuration(line[m[4]:m[5]], strings.ToLower(unit)), spellDuration(line[m[6]:m[7]], strings.ToLower(unit))
	return min(least, most), line[:m[4]] + strconv.Itoa(int(max(least, most)/spellDuration("1", strings.ToLower(unit)))) + unit + line[m[1]:]
}

// drawnTime is how long one drink of it lasts p: its line's time, or one
// between its least and its most by chance, in whole seconds. A bottle more
// never cuts short the one of its kind still on p.
func (pe *PotionEffect) drawnTime(p *Player, now time.Time) time.Duration {
	most := pe.Def.Duration
	if pe.Least <= 0 || pe.Least >= most {
		return most
	}
	d := pe.Least + time.Duration(rand.Int63n(int64((most-pe.Least)/time.Second)+1))*time.Second
	for _, ae := range p.Effects {
		if ae.SpellID == PotionEffectID(pe.PatternID) {
			d = max(d, ae.Until.Sub(now))
		}
	}
	return d
}

// reDispel is a cure's words in a line ("Dispel Effect x3"): spelltext.go
// leaves them unread.
var reDispel = regexp.MustCompile(`^(?:dispel|cure|remove)\s+(?:harmful\s+)?effects?(?:\s+x\s*(\d+))?$`)

// NewPotionEffect reads an itemeffect row.
func NewPotionEffect(patternID int, itemName, line, name string, icon uint32, breaks string, wear int, area float64) PotionEffect {
	fx, words := readVisual(line)
	least, words := readSpan(words)
	pe := PotionEffect{PatternID: patternID, ItemName: itemName, Name: name, Icon: icon,
		Def: ParseSpellText(words), Area: float32(area), WearPct: wear, Least: least, FX: fx}
	if strings.TrimSpace(pe.Name) == "" {
		pe.Name = itemName
	}
	for _, b := range strings.Split(strings.ToLower(breaks), ",") {
		switch strings.TrimSpace(b) {
		case "attack":
			pe.BreaksOnAttack = true
		case "damage":
			pe.BreaksOnDamage = true
		}
	}
	for _, u := range pe.Def.Unread {
		if m := reDispel.FindStringSubmatch(strings.TrimSpace(u)); m != nil {
			pe.Cures = 1
			if m[1] != "" {
				pe.Cures, _ = strconv.Atoi(m[1])
			}
		}
	}
	pe.readBody()
	pe.readMoogieUse(line) // the Metal Moogie chain's uses (moogieitems.go)
	return pe
}

// SetBody gives the use its row's body (itemeffect.body: a CHAR.ESF CSprite's
// DictID, 0 none).
func (pe *PotionEffect) SetBody(body uint32) {
	pe.Body = body
	pe.readBody()
}

// SetTargetShare gives a thrown use what its target alone takes beside its
// line (itemeffect.target_line, in the line's words; "" none): its hit, read
// as the line is, before the line's own.
func (pe *PotionEffect) SetTargetShare(line string) {
	pe.TargetShare = nil
	if strings.TrimSpace(line) != "" {
		pe.TargetShare = ParseSpellText(line).Effects
	}
}

// readBody gives the use the body its effect's name says as a spell's does
// ("Illusion: Ogre"; a glamour's too) or its row gives (Body; with both the
// row's, a race's body still its bearer's sex's: illusion.go): an illusion on
// a drinker, as a self illusion spell's, or on the creature a thrown one
// hits, for what lasts of it (ten minutes when its line gives no time, as an
// illusion spell's).
func (pe *PotionEffect) readBody() {
	var named SpellDef
	named.readIllusion(pe.Name, "")
	form := ""
	if named.FormKind == FormSelf || named.FormKind == FormGroup {
		form = named.Form
	}
	if form == "" && pe.Body == 0 {
		return
	}
	d := &pe.Def
	if !d.hasIllusion() {
		d.Effects = append(d.Effects, SpellEffect{Kind: EffectIllusion})
	}
	d.Form, d.FormModel = form, pe.Body
	if !pe.Thrown() {
		d.FormKind = FormSelf // a thrown one keeps its target (castTargetsLocked)
	}
	if d.Duration <= 0 {
		d.Duration = illusionDuration
	}
}

// Thrown is whether the potion is thrown at a target rather than drunk.
func (pe *PotionEffect) Thrown() bool { return pe.Def.Target != TargetSelf }

// duration is how long what lasts of it lasts, as lasting() takes it.
func (pe *PotionEffect) duration() time.Duration {
	if pe.Def.Duration > 0 {
		return pe.Def.Duration
	}
	for _, e := range pe.Def.Effects {
		if e.Kind == EffectHPTick || e.Kind == EffectPowerTick {
			return tickDuration
		}
	}
	return 0
}

// castSpell is the potion as a spell for the cast code's landing: its effect
// id, name and icon, its line, scope 0 (self) or 1 (target).
func (pe *PotionEffect) castSpell() CastSpell {
	s := CastSpell{SpellID: PotionEffectID(pe.PatternID), Name: pe.Name, Icon: pe.Icon, Def: pe.Def, FX: pe.FX, ItemCast: true}
	// "Target, Glorious Experience, 1hr" uses the ordinary timed buff path.
	if pe.Def.Target == TargetSingle && !pe.Def.Harmful && pe.Def.Duration > 0 && slices.Contains(pe.Def.Unread, "glorious experience") {
		s.SpellID = gloriousXPEffectID
	}
	if pe.Thrown() {
		s.Scope, s.Range = 1, PotionRange
	}
	return s
}

// SummonItemFunc gives a character count of the item named (0: the item's own
// count), summoned by the spell; it runs on its own goroutine, never under the
// World's lock (handlers/potion.go).
type SummonItemFunc func(sess *session.Session, charServerID uint32, item string, count int, spell string)

// ThrownPotionFunc takes one of the item off the character's thrown stack:
// an auto-attack threw it. Its own goroutine, as SummonItemFunc.
type ThrownPotionFunc func(sess *session.Session, charServerID uint32, patternID int)

// potionTable is the World's potions: every item's use, by its id, and the
// handlers' hooks.
type potionTable struct {
	byPattern map[int]*PotionEffect
	onSummon  SummonItemFunc
	onThrown  ThrownPotionFunc
	// throwPct is a throw's power, a percent of the thrower's most
	// (SetThrowPowerPct; throwPctSet false: DefaultThrowPowerPct)
	throwPct    int
	throwPctSet bool
}

// A throw's power (petition 1489, a player's alchemist notes: "No mana drain
// on pot throws", then "Can do 3 tests of 15% 20% or 25% of Total Power of
// Player per thrown Pot"): every potion thrown, by Use or as the ranged
// auto-attack's, at a creature or a foe, costs DefaultThrowPowerPct of its
// thrower's most power (world.throw_power_pct: a GM's test of 15 or 25; 0
// none), rounded, and is refused when its thrower has less: told in red
// (ThrowNoPower), nothing thrown and nothing used; an auto-attack's throw lets
// the fight go. Until then a throw cost none. An item whose use charms (the
// Puppet Strings) is no potion thrown: it costs none. 20% until petition 1581
// (a GM: "should take exactly 10% of the players maximum mana", as a
// ranged weapon's shot does now: rangedpower.go).
const DefaultThrowPowerPct = 10

// Mercenary draughts and other self-damaging items keep the original
// all-or-nothing poison roll from petition 1489.
const (
	DraughtResistMostPct = 65
	DraughtResistFull    = 315
	DraughtResisted      = "You resist the draught's poison."
)

var draughtResistRGB = [3]byte{255, 255, 255}

// draughtIntn is the original poison roll (a test sets it).
var draughtIntn = rand.Intn

func draughtResisted(pr int) bool {
	if pr <= 0 {
		return false
	}
	chance := DraughtResistMostPct * 100 * min(pr, DraughtResistFull) / DraughtResistFull // in hundredths of a percent
	return draughtIntn(10000) < chance
}

// ThrowNoPower is the refusal of a throw its thrower has not the power for
// (ours: the cast's "Not enough power." and what it was for).
const ThrowNoPower = "Not enough power to throw that."

// SetThrowPowerPct sets a throw's power, a percent of the thrower's most
// (world.throw_power_pct; 0 none, below 0 the default).
func (w *World) SetThrowPowerPct(pct int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.potions.throwPct, w.potions.throwPctSet = min(pct, 100), pct >= 0
}

// throwPowerCost is what a throw costs p now.
func (t *potionTable) throwPowerCost(p *Player) int {
	pct := DefaultThrowPowerPct
	if t.throwPctSet {
		pct = t.throwPct
	}
	most := p.MaxPowerNow() // under a ceiling, as a ranged shot's (rangedpower.go)
	if pct <= 0 || most <= 0 {
		return 0
	}
	return (most*pct + 50) / 100
}

// throwCostOf is what throwing pe costs p now: none for a magic item
// (PotionEffect.Magic), else throwPowerCost.
func (t *potionTable) throwCostOf(p *Player, pe *PotionEffect) int {
	if pe.Magic {
		return 0
	}
	return t.throwPowerCost(p)
}

// throwPayableLocked reports whether p's worn potion would be thrown now:
// thrownPotionHitLocked's own gates, asked with nothing taken (a snowball is
// no potion of a fight with a creature). True with none worn.
func (w *World) throwPayableLocked(p *Player) bool {
	if p.Swing.Potion == 0 {
		return true
	}
	pe := w.potions.byPattern[p.Swing.Potion]
	if pe == nil || !pe.Thrown() || pe.Special == PotionSnowball {
		return false
	}
	cost := w.potions.throwCostOf(p, pe)
	return cost <= 0 || p.Power >= cost
}

// throwPowerLocked takes a throw's power from p and reports true, or tells p
// it has not enough (sess nil: untold) and reports false, nothing taken. Must
// be called with the lock held.
func (w *World) throwPowerLocked(sess *session.Session, p *Player, pe *PotionEffect) bool {
	cost := w.potions.throwCostOf(p, pe)
	if cost <= 0 {
		return true
	}
	if p.Power < cost {
		log.Printf("Potion: %s has %d power, %q's throw costs %d: refused", p.Name, p.Power, pe.ItemName, cost)
		if sess != nil {
			w.sendColoredLocked(sess, ThrowNoPower, castRefusalRGB)
		}
		return false
	}
	p.Power -= cost
	p.StatsDirty = true
	return true
}

func (t *potionTable) note(pe PotionEffect) {
	if t.byPattern == nil {
		t.byPattern = make(map[int]*PotionEffect)
	}
	t.byPattern[pe.PatternID] = &pe
}

// SetPotionEffects is every item's use, loaded at the start.
func (w *World) SetPotionEffects(list []PotionEffect) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.potions.byPattern = make(map[int]*PotionEffect, len(list))
	for _, pe := range list {
		w.potions.note(pe)
	}
}

// NotePotionEffect keeps an item's use as read now (a GM may have changed it).
func (w *World) NotePotionEffect(pe PotionEffect) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.potions.note(pe)
}

// ThrownPotion is whether the item is a potion thrown at a target.
func (w *World) ThrownPotion(patternID int) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	pe := w.potions.byPattern[patternID]
	return pe != nil && pe.Thrown()
}

// OnSummonItem sets the hook that gives a spell's summoned items.
func (w *World) OnSummonItem(fn SummonItemFunc) {
	w.mu.Lock()
	w.potions.onSummon = fn
	w.mu.Unlock()
}

// OnPotionThrown sets the hook that takes a thrown potion off its stack.
func (w *World) OnPotionThrown(fn ThrownPotionFunc) {
	w.mu.Lock()
	w.potions.onThrown = fn
	w.mu.Unlock()
}

// The refusal Use answers a draught whose health would kill its drinker:
// ours, the game has no word for it.
const PotionTooWeak = "You are too weak to drink that."

// potionSpeedOn is what a bottle of speed says when it would only cut a longer one short
// (longerSpeedOn); it is not used up.
const potionSpeedOn = "You already have %s, which lasts longer."

// longerSpeedOn is the running speed on p that a drunk bottle of nothing but speed would cut short:
// one at least as fast with more time left than the bottle gives; nil lets the bottle do its work.
// Two speeds share no stat, so the line's rule (buffline.go) had the later take the older off however
// long it had left: a Faulty Alacrity Potion of a minute ended an Alacrity Potion's half hour (Live
// petition 7777). The original's alchemists: "The plus side is that you can use another bottle while
// alacrity or invisibility is in effect and it will not break those effects" (QuestMasters'
// "Alchemist 101", id15).
func longerSpeedOn(p *Player, pe *PotionEffect, now time.Time) *ActiveEffect {
	fast := -1
	for _, e := range pe.Def.Effects {
		if e.Kind != EffectSpeed {
			return nil // it does more than run
		}
		fast = max(fast, e.SowPct)
	}
	if fast < 0 {
		return nil
	}
	until := now.Add(pe.Def.Duration)
	for _, e := range p.Effects {
		if e.Speed && e.Rules.SowPct >= fast && (e.Until.IsZero() || e.Until.After(until)) {
			return e
		}
	}
	return nil
}

// potionCoolingLine refuses an item used again within its cooldown (ours): its
// name and the minutes and seconds left.
const potionCoolingLine = "You can use %s again in %d:%02d."

// potionCoolingLocked is the refusal of p's use of pe within its cooldown, ""
// when it may be used. Must be called with the lock held.
func (w *World) potionCoolingLocked(p *Player, pe *PotionEffect, now time.Time) string {
	if pe.Cooldown <= 0 {
		return ""
	}
	t, ok := p.potionReady[pe.PatternID]
	if !ok || !now.Before(t) {
		return ""
	}
	left := t.Sub(now)
	secs := int((left + time.Second - 1) / time.Second) // up, so "0:00" is never said
	return fmt.Sprintf(potionCoolingLine, pe.ItemName, secs/60, secs%60)
}

// potionUsedLocked starts pe's cooldown for p at a use. Must be called with
// the lock held.
func (w *World) potionUsedLocked(p *Player, pe *PotionEffect, now time.Time) {
	if pe.Cooldown <= 0 {
		return
	}
	if p.potionReady == nil {
		p.potionReady = map[int]time.Time{}
	}
	p.potionReady[pe.PatternID] = now.Add(pe.Cooldown)
}

// SetPotionCooldowns gives the player sess plays its items' cooldowns as its
// database row keeps them (handlers/character.go, at the login).
func (w *World) SetPotionCooldowns(sess *session.Session, ready map[int]time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || len(ready) == 0 {
		return
	}
	if p.potionReady == nil {
		p.potionReady = map[int]time.Time{}
	}
	for pid, t := range ready {
		p.potionReady[pid] = t
	}
}

// ErrPotionNoPlayer is UsePotion with no living player.
var ErrPotionNoPlayer = errors.New("no living player")

// UsePotion is a potion used: drunk, or thrown at the creature the client
// names. It answers the refusal (red, the cast's words where it has them:
// "No target.", "Target is friendly.", "Out of range."), "" when it was used
// and one is to be taken off the stack.
func (w *World) UsePotion(sess *session.Session, pe PotionEffect, targetObjectID uint32, now time.Time) (string, error) {
	refusal, gate, err := w.usePotion(sess, pe, targetObjectID, now)
	if gate != nil {
		w.runGates([]respawnDue{*gate})
	}
	return refusal, err
}

func (w *World) usePotion(sess *session.Session, pe PotionEffect, targetObjectID uint32, now time.Time) (string, *respawnDue, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || p.IsDead() {
		return "", nil, ErrPotionNoPlayer
	}
	if p.Class == classAlchemist && !pe.Thrown() {
		for _, effect := range p.Effects {
			if effect.Rules.BlockDrink && now.Before(effect.Until) {
				return "You are too weak to drink.", nil, nil
			}
		}
	}
	w.potions.note(pe)
	if refusal := w.potionCoolingLocked(p, &pe, now); refusal != "" {
		return refusal, nil, nil
	}
	if pe.Special != "" {
		return w.moogieUseLocked(sess, p, &pe, targetObjectID, now), nil, nil // moogieitems.go
	}
	spell := pe.castSpell()
	if pe.Thrown() {
		thanksgivingCharm := pe.IsYellingAtCousins()
		if thanksgivingCharm && (w.petStateLocked(p) != nil || w.sidePetOfLocked(p)) {
			return charmHavePet, nil, nil
		}
		targets, refusal := w.castTargetsLocked(sess, p, &spell, targetObjectID)
		if refusal != "" {
			return refusal, nil, nil
		}
		if m := w.moogieSparedAmongLocked(p.ServerID, targets, now); m != nil && !w.moogieAttackLocked(p, m, now) {
			return MoogieOutmatched, nil, nil // a throw at Mr. Moogie: an attack, the first warned (moogie.go)
		}
		if spell.SpellID == gloriousXPEffectID {
			target := w.Players[targets[0]]
			if target == nil || target.IsDead() || target.respawnPending() || !playersShare(p, target) {
				return "Target a living player.", nil, nil
			}
			if w.hcAidRefusedLocked(p, target, false) {
				return "You cannot use this potion on that player.", nil, nil
			}
		}
		// an item whose use charms (the Puppet Strings: petition 1426, transfer
		// 97): a charm spell's checks and landing (charm.go) on a creature, never a
		// player; a charge spent whether it holds or is resisted, none on a refusal
		if pe.Def.Charms() {
			npc := w.NPCs[targets[0]]
			if npc == nil {
				return charmCannot, nil, nil
			}
			if thanksgivingCharm {
				if why := w.thanksgivingCharmRefusalLocked(npc, &spell); why != "" {
					return why, nil, nil
				}
				w.broadcastCastLocked(p, npc.ServerID, 0, spell.visual())
				w.charmLocked(p, sess, npc, &spell, now)
				w.potionUsedLocked(p, &pe, now)
				return "", nil, nil
			}
			if spell.Def.CharmByCon {
				// a charm by consider colour (charmcon.go): the Toy Shoppe's
				// Puppet Strings, always taken when it may be
				if r := w.conCharmRefusalLocked(p, npc, &spell); r != "" {
					return r, nil, nil
				}
				w.conCharmLocked(p, sess, npc, &spell, now)
				w.potionUsedLocked(p, &pe, now)
				log.Printf("Potion: %s uses %q on %s (level %d, con %d): a charm by colour", p.Name, pe.ItemName, npc.Name,
					npc.Level, ConColor(p.Level, npc.Level))
				return "", nil, nil
			}
			if r := w.charmPetRefusalLocked(p, &spell); r != "" {
				return r, nil, nil
			}
			if r := w.charmStartLocked(&spell, targets[:1]); r != "" {
				return r, nil, nil
			}
			w.broadcastCastLocked(p, npc.ServerID, 0, spell.visual())
			w.charmLandLocked(&castState{spell: spell, caster: p.ServerID, targets: targets[:1]}, p, sess, npc, now)
			w.potionUsedLocked(p, &pe, now)
			log.Printf("Potion: %s uses %q on %s: a charm", p.Name, pe.ItemName, npc.Name)
			return "", nil, nil
		}
		// at a duel's or a PvP fight's foe (castTargetsLocked's duel and pvp halves)
		if t := w.Players[targets[0]]; t != nil && spell.duel {
			if p.Power < w.potions.throwCostOf(p, &pe) {
				return ThrowNoPower, nil, nil
			}
			w.throwPowerLocked(nil, p, &pe)
			w.broadcastCastLocked(p, t.ServerID, 0, spell.visual())
			w.throwAtFoeLocked(sess, p, &pe, t, now)
			w.potionUsedLocked(p, &pe, now)
			log.Printf("Potion: %s throws %q at %s", p.Name, pe.ItemName, t.Name)
			return "", nil, nil
		}
		// a helping use at a friend (work board 693 step 1, 1572: "Pronouns: In/Vis"):
		// castTargetsLocked has refused it at a creature ("Target is not friendly."),
		// at nothing, out of PotionRange and out of sight, none of which spends a
		// charge. It lands as a friendly cast on a player (the user included) or a
		// player's pet. The user's own invisibility is left on, so he can hide his
		// boxes and himself in any order.
		if !spell.Def.Harmful {
			if why := w.werePowerRefusalLocked(p, &spell, targets[:1]); why != "" {
				return why, nil, nil // werepower.go: nothing spent
			}
			cs := &castState{spell: spell, caster: p.ServerID, targets: targets[:1]}
			var on string
			if t := w.Players[targets[0]]; t != nil {
				w.broadcastCastLocked(p, t.ServerID, 0, spell.visual())
				w.landOnPlayerLocked(cs, p, sess, t, now)
				on = t.Name
			} else if npc := w.NPCs[targets[0]]; npc != nil && npc.Owner != 0 {
				w.broadcastCastLocked(p, npc.ServerID, 0, spell.visual())
				w.landOnPetLocked(cs, p, sess, npc, now)
				on = npc.Name
			} else {
				return castNoTarget, nil, nil
			}
			w.potionUsedLocked(p, &pe, now)
			log.Printf("Potion: %s uses %q on %s", p.Name, pe.ItemName, on)
			return "", nil, nil
		}
		npc := w.NPCs[targets[0]]
		if npc == nil {
			return castNoTarget, nil, nil
		}
		if p.Power < w.potions.throwCostOf(p, &pe) {
			return ThrowNoPower, nil, nil
		}
		w.throwPowerLocked(nil, p, &pe)
		// played as a spell's is: the thrower's own swing is the client's
		// only in an auto-attack
		w.broadcastCastLocked(p, npc.ServerID, 0, spell.visual())
		w.throwLocked(sess, p, &pe, npc, now)
		w.potionUsedLocked(p, &pe, now)
		log.Printf("Potion: %s throws %q at %s", p.Name, pe.ItemName, npc.Name)
		return "", nil, nil
	}

	if on := longerSpeedOn(p, &pe, now); on != nil {
		return fmt.Sprintf(potionSpeedOn, on.Name), nil, nil
	}
	if why := w.werePowerRefusalLocked(p, &spell, []EntityID{p.ServerID}); why != "" {
		return why, nil, nil // werepower.go: nothing drunk
	}
	cost := 0
	gate := false
	// a potion that takes its drinker to a named place: that gate's landing
	// (gates.go), or refused before anything is drunk
	var travel *GateTravel
	if place, ok := potionPlace(&pe.Def); ok {
		g, found := w.namedGateLocked(place)
		switch {
		case !found:
			return potionNoPlace, nil, nil
		case g.Kind == database.GateEvac:
			gate = true // an evacuation's place is its traveller's bind
		case !w.loadsLocked(sess, g.World):
			return fmt.Sprintf(gateCannotLoad, gatePlace(g)), nil, nil
		default:
			x, y, z := w.gateLandingLocked(g)
			travel = &GateTravel{Sess: sess, P: p, Spell: pe.Name,
				To: GateSpot{World: g.World, X: x, Y: y, Z: z, Place: gatePlace(g)}}
		}
	}
	for _, e := range pe.Def.Effects {
		switch {
		case e.Kind == EffectHP && e.Amount < 0:
			cost -= spellAmount(e, p)
		case e.Kind == EffectGate:
			gate = true
		}
	}
	if cost > 0 && p.HP <= cost {
		return PotionTooWeak, nil, nil
	}
	// training points its drinker's stats could not take are not given, and
	// nothing is drunk (training.go)
	gift := pe.Def.TrainingPoints()
	if refusal := trainingGiftRefusal(p, gift, pe.ItemName); refusal != "" {
		return refusal, nil, nil
	}
	intBonusPct := alchemistDraughtIntPct[pe.PatternID]
	draught := intBonusPct > 0
	resistLine := ""
	if cost > 0 && draught {
		pr := p.StatNow(StatPR)
		res := resolvePlayerElemental(playerElem{d0: cost, resist: pr})
		cost = res.Taken
		// Negative PR can raise the hit above the listed cost.
		if p.HP <= cost {
			return PotionTooWeak, nil, nil
		}
		if pr != 0 {
			resistLine = fmt.Sprintf("%s hits you for %d (%s).", pe.ItemName, cost, resistWords(res.Share, res.How))
		}
	}
	lasts := pe.drawnTime(p, now) // by what the last of its kind has left, before it goes
	// a potion drunk shows its drinker (the user, 2026-11-02: "potions should
	// still break it"), before its own effects land: an invisibility potion's
	// stays (invis.go)
	w.breakInvisLocked(p, "a potion")
	if resistLine != "" {
		w.sendColoredLocked(sess, resistLine, draughtResistRGB)
	}
	if cost > 0 && !draught && draughtResisted(p.StatNow(StatPR)) {
		log.Printf("Potion: %s's poison resist (%d) takes none of %q's %d health", p.Name, p.StatNow(StatPR), pe.ItemName, cost)
		w.sendColoredLocked(sess, DraughtResisted, draughtResistRGB)
		cost = 0
	}
	if cost > 0 {
		p.HP -= cost
		p.StatsDirty = true
		w.tellAmountLocked(p, sess, p.ServerID, -cost, 0) // its price on the drinker: untagged (numbertags.go)
	}
	if pe.Cures > 0 {
		w.curePlayerLocked(p, pe.Cures)
	}
	// its health is paid above, refused where it would kill: the landing (a
	// self spell's own price, cast.go ownPrice) takes it no second time
	drunk := spell
	drunk.Def.Duration = lasts
	drunk.Def.Effects = nil
	for _, e := range spell.Def.Effects {
		if e.Kind == EffectHP && e.Amount < 0 {
			continue
		}
		if draught && e.Kind == EffectPowerTick && e.Amount > 0 && e.ScalePct == 0 {
			e.Scale, e.ScalePct = StatInt, intBonusPct
		}
		drunk.Def.Effects = append(drunk.Def.Effects, e)
	}
	if pe.FX != 0 {
		w.broadcastCastLocked(p, p.ServerID, 0, pe.FX) // its line's visual on its drinker
	}
	cs := &castState{spell: drunk, caster: p.ServerID, targets: []EntityID{p.ServerID}}
	w.landOnPlayerLocked(cs, p, sess, p, now)
	if gift > 0 {
		p.giveBonusTraining(gift) // training.go
		SendTrainingPoints(sess, p.UnusedTP)
		log.Printf("Potion: %q gives %s %d training points (%d unspent, %d in all, %d of them past its levels')",
			pe.ItemName, p.Name, gift, p.UnusedTP, p.TotalTP, p.BonusTP)
	}
	w.potionUsedLocked(p, &pe, now)
	log.Printf("Potion: %s drinks %q (%d health)", p.Name, pe.ItemName, cost)
	if travel != nil {
		// the tick hands it to the travel hook (runTravels), as a gate's
		w.gates.due = append(w.gates.due, *travel)
		log.Printf("Potion: %q sends %s to %s (%.1f, %.1f, %.1f) world %d", pe.ItemName, p.Name, travel.To.Place,
			travel.To.X, travel.To.Y, travel.To.Z, travel.To.World)
	}
	if gate {
		return "", &respawnDue{sess: sess, p: p}, nil
	}
	return "", nil, nil
}

// throwLocked lands a thrown potion on npc, its own share first (TargetShare,
// two hits as the workbook's two figures are), and its line on every creature
// that may be fought within its splash. Throwing is an attack: what a potion
// of the thrower's own ends on an attack ends, invisibility too.
func (w *World) throwLocked(sess *session.Session, p *Player, pe *PotionEffect, npc *NPC, now time.Time) {
	cs := &castState{spell: pe.castSpell(), caster: p.ServerID, targets: []EntityID{npc.ServerID}}
	target := cs
	if len(pe.TargetShare) > 0 {
		own := *cs
		own.spell.Def.Effects = append(append([]SpellEffect(nil), pe.TargetShare...), cs.spell.Def.Effects...)
		target = &own
	}
	if npc.shadowOf == nil || pe.Area <= 0 {
		w.landOnNPCLocked(target, p, sess, npc, now)
	}
	if pe.Area > 0 {
		place := areaPlace{world: npc.World, caster: [3]float32{p.X, p.Y, p.Z}, centre: [3]float32{npc.X, npc.Y, npc.Z}, onOther: true}
		for _, id := range w.SpatialIndex.QueryRadius(npc.X, npc.Z, pe.Area) {
			o := w.NPCs[id]
			if o == nil || o == npc || o.Dead || o.World != npc.World || o.Owner != 0 || o.NPCType&0x80 != 0 || o.hiddenAt(now) ||
				challengeBars(o, p.ServerID) || moogieSpares(o, p.ServerID, now) || w.areaSparesLocked(o) {
				continue
			}
			if dist3(o.X, o.Y, o.Z, npc.X, npc.Y, npc.Z) > pe.Area || !w.reachesLocked(place, o.X, o.Y, o.Z) {
				continue
			}
			w.landOnNPCLocked(cs, p, sess, o, now)
		}
	}
	w.breakInvisLocked(p, "a throw")     // invis.go
	w.breakBoardWolfLocked(p, "a throw") // boardwolf.go
	w.ownHitLocked(p, "a throw")         // workbook.go: a run speed
	w.seenThroughLocked(p, "a throw")    // racefaction.go
	w.breakPotionsLocked(p, func(pe *PotionEffect) bool { return pe.BreaksOnAttack }, "a throw")
}

// throwAtFoeLocked lands a thrown potion on t, a duel's or a PvP fight's foe: its own share and
// its line through the fight's landing (duelfight.go's duelLandLocked), each hit at the fight's
// share, as a spell's harm on a foe lands (petition 1248: "Alchemist potions are
// only hitting for one on pvp characters, they should be hitting for 50% of their full damage like
// everything else": a throw at a foe was refused, and a worn one thrown in a round was the melee's
// 1). Its splash reaches creatures alone, as before. It reports whether the fight is over.
func (w *World) throwAtFoeLocked(sess *session.Session, p *Player, pe *PotionEffect, t *Player, now time.Time) bool {
	cs := &castState{spell: pe.castSpell(), caster: p.ServerID, targets: []EntityID{t.ServerID}}
	if len(pe.TargetShare) > 0 {
		cs.spell.Def.Effects = append(append([]SpellEffect(nil), pe.TargetShare...), cs.spell.Def.Effects...)
	}
	cs.spell.duel = true
	w.duelLandLocked(cs, p, sess, t, now)
	w.breakInvisLocked(p, "a throw")     // invis.go
	w.breakBoardWolfLocked(p, "a throw") // boardwolf.go
	w.ownHitLocked(p, "a throw")         // workbook.go: a run speed
	w.breakPotionsLocked(p, func(pe *PotionEffect) bool { return pe.BreaksOnAttack }, "a throw")
	return t.IsDead() || w.fightBetweenLocked(p, t) == nil
}

// thrownPotionAtFoeLocked is a duel round's throw of the potion worn as its thrown weapon at t: as
// thrownPotionHitLocked's at a creature, the potion landed on the foe (throwAtFoeLocked). It
// reports whether the fight ended.
func (w *World) thrownPotionAtFoeLocked(p *Player, t *Player, now time.Time) bool {
	pe := w.potions.byPattern[p.Swing.Potion]
	if pe == nil || !pe.Thrown() {
		p.disengage()
		return true
	}
	if pe.Special == PotionSnowball {
		return w.thrownSnowballAtFoeLocked(p, t, pe, now) // a snowball's hit alone (moogieitems.go)
	}
	sess := w.findSessionByEntityIDLocked(p.ServerID)
	if !w.throwPowerLocked(sess, p, pe) {
		return true // not enough power: the fight let go (the doc above)
	}
	if pe.FX != 0 {
		w.broadcastCastLocked(p, t.ServerID, 0, pe.FX) // its line's visual (the client's swing is its own)
	}
	over := w.throwAtFoeLocked(sess, p, pe, t, now)
	if d := w.fightBetweenLocked(p, t); !over && d != nil {
		over = w.duelProcsLocked(d, p, duelMark{t: t}, now) // its thrower's spell procs (duelprocs.go)
	}
	p.Swing.PotionLeft--
	if fn := w.potions.onThrown; fn != nil && sess != nil {
		go fn(sess, p.CharServerID, pe.PatternID)
	}
	if p.Swing.PotionLeft <= 0 {
		log.Printf("Potion: %s threw the last %q", p.Name, pe.ItemName)
		p.Swing.Potion = 0
		return true
	}
	return over
}

// thrownPotionHitLocked is an auto-attack's throw of the potion worn as its
// thrown weapon: the potion lands, one goes off the stack, and with the last
// thrown the fight is let go. It reports whether the fight ended.
func (w *World) thrownPotionHitLocked(sess *session.Session, p *Player, npc *NPC, objectID uint32) bool {
	pe := w.potions.byPattern[p.Swing.Potion]
	if pe == nil || !pe.Thrown() {
		p.disengage()
		return true
	}
	if pe.Special == PotionSnowball { // for players alone (moogieitems.go)
		w.snowballAtNPCLocked(sess, p, time.Now())
		p.disengage()
		return true
	}
	if !w.throwPowerLocked(sess, p, pe) {
		return true // not enough power: the fight let go (the doc above)
	}
	if pe.FX != 0 {
		w.broadcastCastLocked(p, npc.ServerID, 0, pe.FX) // its line's visual (the client's swing is its own)
	}
	w.throwLocked(sess, p, pe, npc, time.Now())
	p.Swing.PotionLeft--
	if fn := w.potions.onThrown; fn != nil {
		go fn(sess, p.CharServerID, pe.PatternID)
	}
	if p.Swing.PotionLeft <= 0 {
		log.Printf("Potion: %s threw the last %q", p.Name, pe.ItemName)
		p.Swing.Potion = 0
		return true
	}
	return npc.Dead || npc.HP <= 0
}

// reSummonItem is a summoning of an item in a line's unread words: "summon
// watery draught", "summons unstable potion x3" (after any "(sow)" is cut),
// and the game's own record's words as Allakhazam's archived pages give them,
// "Summon Item: foraged berries" (a ranger's Forage Berries, AK 209; a GM's
// bug report of 2026-10-27, RNG-1).
var (
	reSummonItem = regexp.MustCompile(`^summ[ou]ns?\s+(?:item\s*:?\s*)?(?:an?\s+|the\s+)?(.+?)(?:\s+x\s*(\d+))?$`)
	reParens     = regexp.MustCompile(`\s*\([^)]*\)`)
	// a creature's summoning the pet words miss ("Summons a zombie to your
	// aid", "Summons a familar creature"): no item
	reSummonCreature = regexp.MustCompile(`\b(?:to your aid|to aid|creature|familiar|familar)\b`)
)

// summonItemsLocked hands a spell's summoned items to the hook, at its
// landing. It reports whether the spell's words summon any.
func (w *World) summonItemsLocked(cs *castState, caster *Player, sess *session.Session) bool {
	d := &cs.spell.Def
	if d.Summons() {
		return false // a pet (pet.go)
	}
	found := false
	// the workbook's items, by name (spelljson.go)
	for _, it := range d.Items {
		found = true
		log.Printf("Cast: %s's %q makes %q (x%d)", caster.Name, cs.spell.Name, it.Name, it.Count)
		if fn := w.potions.onSummon; fn != nil && sess != nil {
			go fn(sess, caster.CharServerID, it.Name, it.Count, cs.spell.Name)
		}
	}
	for _, it := range unreadSummons(d) {
		found = true
		log.Printf("Cast: %s's %q summons %q (x%d)", caster.Name, cs.spell.Name, it.Name, it.Count)
		if fn := w.potions.onSummon; fn != nil && sess != nil {
			go fn(sess, caster.CharServerID, it.Name, it.Count, cs.spell.Name)
		}
	}
	return found
}

// unreadSummons is each summoning of an item in a line's unread words, its
// count the words' xN (0: the item's own, SummonItemFunc's).
func unreadSummons(d *SpellDef) []SpellItem {
	var out []SpellItem
	for _, u := range d.Unread {
		m := reSummonItem.FindStringSubmatch(strings.TrimSpace(reParens.ReplaceAllString(u, "")))
		if m == nil || reSummonCreature.MatchString(u) {
			continue
		}
		count, _ := strconv.Atoi(m[2])
		out = append(out, SpellItem{Name: m[1], Count: count})
	}
	return out
}

// Summons is what using the potion gives its user after it is used, as a
// spell's summoning does (handlers/potion.go): the items its line summons
// ("Summon Cracked Noble's Gem x1": one of Envar's gems leaves its cracked
// version), none for a line that makes a pet.
func (pe *PotionEffect) Summons() []SpellItem {
	if pe.Def.Summons() {
		return nil
	}
	return append(append([]SpellItem(nil), pe.Def.Items...), unreadSummons(&pe.Def)...)
}

// Reagent is the item using the potion costs and how many, "" for none: its
// line's "Reagent X xN", held to use it and taken with it (handlers/
// potion.go: Envar's gems, each needing the cracked gem the last one left).
func (pe *PotionEffect) Reagent() (string, int) {
	if pe.Def.Reagent == "" || pe.Def.ReagentCount <= 0 {
		return "", 0
	}
	return pe.Def.Reagent, pe.Def.ReagentCount
}

// rePotionPlace is the place a drunk potion's line takes its drinker to
// ("Teleport to Surefall Glade"), in the words the line reader leaves unread
// (spelltext.go).
var rePotionPlace = regexp.MustCompile(`^teleports?\s+(?:you\s+)?to\s+(?:the\s+)?(.+?)\.?$`)

// potionNoPlace refuses a potion whose line names a place no gate is: ours,
// as gates.go's refusals are.
const potionNoPlace = "That potion has no destination here."

// potionPlace is the place a potion's line names, if it names one.
func potionPlace(d *SpellDef) (string, bool) {
	for _, u := range d.Unread {
		if m := rePotionPlace.FindStringSubmatch(strings.TrimSpace(u)); m != nil {
			return strings.TrimSpace(m[1]), true
		}
	}
	return "", false
}

// namedGateLocked is the gate a potion's place names: the spellgates row of
// that spell ("Teleport to Jaggedpine Circle"), else the first, by its
// spell, whose place it is ("Teleport to Surefall Glade"). Must be called
// with the lock held.
func (w *World) namedGateLocked(place string) (database.SpellGate, bool) {
	if g, ok := w.gates.rows[database.SpellGateKey(place)]; ok {
		return g, true
	}
	var keys []string
	for k, g := range w.gates.rows {
		if strings.EqualFold(strings.TrimSpace(g.Place), strings.TrimSpace(place)) {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return database.SpellGate{}, false
	}
	sort.Strings(keys)
	return w.gates.rows[keys[0]], true
}

// curePlayerLocked takes up to n harmful effects off a player (a corrective's
// or a restorative's), the oldest first.
func (w *World) curePlayerLocked(p *Player, n int) {
	for _, ae := range append([]*ActiveEffect(nil), p.Effects...) {
		if n <= 0 {
			return
		}
		if !ae.Rules.NoCure && (ae.HPTick < 0 || ae.Root || ae.Snare || ae.Mods.harmful()) {
			w.removeEffectLocked(p, ae.SpellID)
			log.Printf("Potion: %q cured off %s", ae.Name, p.Name)
			n--
		}
	}
}

// harmful is whether the changes take anything off.
func (m StatMods) harmful() bool {
	for _, v := range []int{m.Str, m.Sta, m.Agi, m.Dex, m.Wis, m.Int, m.Cha, m.AC, m.MaxHP, m.MaxPower,
		m.FR, m.CR, m.PR, m.DR, m.LR, m.AR, m.HoT, m.PoT} {
		if v < 0 {
			return true
		}
	}
	return false
}

// breakPotionsLocked ends the player's potion effects that end on what
// happened.
func (w *World) breakPotionsLocked(p *Player, ends func(*PotionEffect) bool, why string) {
	for _, ae := range append([]*ActiveEffect(nil), p.Effects...) {
		id, ok := potionOfEffect(ae.SpellID)
		if !ok {
			continue
		}
		if pe := w.potions.byPattern[id]; pe != nil && ends(pe) {
			w.removeEffectLocked(p, ae.SpellID)
			log.Printf("Potion: %q ends on %s: %s", ae.Name, p.Name, why)
		}
	}
}

// potionSystem ends what potions put on when it ends early: an attack (auto-
// attack engaged, a harmful cast begun), a hit since it began, or its chance
// each six-second tick. Every tick; must be called with the lock held.
func (w *World) potionSystem(now time.Time) {
	if len(w.potions.byPattern) == 0 {
		return
	}
	for _, p := range w.Players {
		if len(p.Effects) == 0 {
			continue
		}
		attacking := p.Attacking() || (p.Casting != nil && p.Casting.spell.Def.Harmful && now.Before(p.Casting.lands))
		for _, ae := range append([]*ActiveEffect(nil), p.Effects...) {
			id, ok := potionOfEffect(ae.SpellID)
			if !ok {
				continue
			}
			pe := w.potions.byPattern[id]
			if pe == nil {
				continue
			}
			start := ae.began
			if start.IsZero() { // kept from before a start was (buffsave.go)
				start = ae.Until.Add(-pe.duration())
			}
			why := ""
			switch {
			case pe.BreaksOnAttack && attacking:
				why = "an attack"
			case pe.BreaksOnDamage && p.LastCombatTime.After(start):
				why = "a hit"
			case pe.WearPct > 0:
				if !ae.NextTick.After(start) {
					ae.NextTick = start.Add(effectTick)
				}
				if now.Before(ae.NextTick) {
					continue
				}
				ae.NextTick = ae.NextTick.Add(effectTick)
				if rand.Intn(100) < pe.WearPct {
					why = "it wore off"
				}
			}
			if why != "" {
				w.removeEffectLocked(p, ae.SpellID)
				log.Printf("Potion: %q ends on %s: %s", ae.Name, p.Name, why)
			}
		}
	}
}
