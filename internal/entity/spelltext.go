package entity

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// spelltext.go — what a spell does, read out of the text that says so.
//
// A spell's ability record (spellpattern) says how it is cast, never what it
// does. The numbers are in the per-class spell lists of the EQOA-Data
// project (external/EQOA-Data, Information/databases/spells), one line a
// spell: "Target, Increase AC by 150, Max Power by 60, MaxHP by 30, HP by 30,
// 30min". tools/import_spell_effects.py copies each line into spelleffect by
// the spell's name; this reads it.
//
// The reference server agrees with those lines where it was measured (a druid of 23,
// 2026-10-21, claude-notes/casting-sandstorm-20261021.md): Rockskin gave AC
// +150, max power +60, max HP +30; Minor Healing's tick was 35 with CHA 60
// ("20 ; Increase 25% based on CHA"), Healing's 140 ("125", the same 25%).
// Not everywhere: Nature's Wisdom gave WIS +12 where its line says 1, and
// Fiery Burst hit for 36 where "26 ; Increase 8% based on DEX" makes 34 at
// DEX 105. What the lines leave out is not guessed at here.

// SpellTarget is whom a spell lands on: its line's first word.
type SpellTarget int

const (
	TargetSingle SpellTarget = iota // "Target": the caster's target
	TargetSelf                      // "Self": the caster, whatever is targeted
	TargetGroup                     // "Group": the caster's group around them
	TargetPet                       // "Pet": the caster's pet (pet.go)
	TargetUndead                    // "Target undead": the target, harmful
)

// EffectKind is one thing a spell does.
type EffectKind int

const (
	EffectHP          EffectKind = iota // hit points now (Amount < 0: damage)
	EffectHPTick                        // hit points each tick of the duration
	EffectPower                         // power now
	EffectPowerTick                     // power each tick
	EffectStat                          // a stat changed for the duration
	EffectRoot                          // can not move, for the duration
	EffectSnare                         // moves slower
	EffectSpeed                         // runs faster (Spirit of the Wolf: "Sow")
	EffectInvis                         // unseen
	EffectGate                          // back to the bind point
	EffectHate                          // the target's hate for the caster
	EffectSummon                        // a pet (pet.go): SpellDef.Pet names it
	EffectProc                          // the bearer's melee hits may do Amount more (proc.go)
	EffectCharm                         // the target becomes the caster's pet (charm.go)
	EffectIllusion                      // the bearer shown in another body (illusion.go): SpellDef.Form
	EffectEndIllusion                   // the bearer's own body back (illusion.go)
	EffectResurrect                     // Amount% of the latest death's debt given back (resurrect.go)
	EffectShield                        // a creature's melee hit on the bearer takes Amount back (dshield.go)
	EffectDefProc                       // a creature's melee hit on the bearer may take Amount back (dshield.go)
	EffectPowerCap                      // the bearer's maximum power at most Amount while it lasts; lasting no time, its power taken down to it (powercap.go)
	EffectForget                        // the target forgets its hate for the caster (vampire.go: Vampiric Gaze)
	// the workbook's (spelljson.go, workbook.go)
	EffectCure     // harmful effects off the target, SpellDef.Removes's
	EffectMitigate // Amount% of each melee hit on the bearer not taken, AmountMax at most over its time (0: no limit)
	EffectLull     // the creature neither notices nor comes to help while it lasts
	EffectBreath   // the bearer does not run out of breath
	EffectHide     // unseen (EffectInvis) as a rogue hides
	EffectProcHeal // the bearer's proc heals it Amount (Defense: when hit, else when hitting)
	// the rest of the workbook's (workbookmore.go)
	EffectPickpocket   // a rogue's hand in the creature's pockets
	EffectSummonPlayer // the target brought to the caster (Call of the Hero)
	EffectDisguise     // the factions do not attack the bearer on sight while it lasts
	EffectMarkHeal     // a mark on a creature: each weapon hit landed on it heals its hitter Amount (markheal.go)
	// EffectSize shows the bearer Amount percent bigger (smaller, negative) while it lasts: its body's
	// scale on the state channel, every client's to draw ("Increase Size by 50%": Mr. Moogie's Duelist's
	// Favor, metalmoogie.go)
	EffectSize
	// EffectTrainingPoints gives Amount unspent training points ("Increase Training Points by 5"):
	// an item's use alone gives them (potion.go: the Tome of Heroic Training, petition 1471); a
	// spell's cast with the words lands none
	EffectTrainingPoints
	// EffectRaiment shows a Wisp in its own form in all it wears while it lasts (wispform.go: the
	// Trickster Flame's Wisp's Raiment, the owner, 2026-11-11); ended as an illusion is (Remove
	// Illusion, a glamour)
	EffectRaiment
	// EffectHPCap holds the bearer's maximum hit points at Amount at most while it lasts, its hit
	// points with them; lasting no time, its hit points taken down to it ("Set Maximum HP to 1":
	// hpcap.go, the Tester Pro, petition 1725)
	EffectHPCap
	// EffectStatPin holds each of the bearer's seven stats (STR to CHA) at Amount while it lasts,
	// whatever else adds to them ("Set All Stats to 1": hpcap.go)
	EffectStatPin
	// EffectCancel takes every active effect of the spell named Spell (any
	// case) off the target at the landing, as a cure takes one off ("Cancel
	// Sacred Shield": Take a Shield Break, board 875); its recast untouched
	EffectCancel
	// EffectXPBonus makes each experience award to its bearer Amount percent more while it
	// lasts (xpforms.go: the bard's Song of Ages, a group's 5% for 30 minutes)
	EffectXPBonus
	// EffectNoXP: its bearer earns no experience while it lasts (xpforms.go: the Rune of the
	// White Wolf's form)
	EffectNoXP
)

// Stat names the stat an EffectStat changes, and the one an amount scales
// with.
type Stat int

const (
	StatNone Stat = iota
	StatStr
	StatSta
	StatAgi
	StatDex
	StatWis
	StatInt
	StatCha
	StatAC
	StatMaxHP
	StatMaxPower
	StatFR
	StatCR
	StatPR
	StatDR
	StatLR
	StatAR
	// StatMelee is what the bearer's every melee hit does more ("Increase
	// Damage per Hit by 500": Frenzy, vampire.go); no stat channel shows it
	StatMelee
	// StatHoT and StatPoT are added to the six-second regen (regen.go), as a
	// meal's and a drink's are: the workbook's HoT and PoT (spelljson.go)
	StatHoT
	StatPoT
	// the workbook's melee resists (a resist basis, a debuff's stat): no
	// creature or player has one yet
	StatPierce
	StatBlunt
	StatSlash
	StatRanged
	// StatHPFactor is maximum hit points a level more; StatOffMod and
	// StatDefMod the levels the bearer's melee counts as above its foe's, and
	// its foe's melee below its own (workbookmore.go)
	StatHPFactor
	StatOffMod
	StatDefMod
	// StatMind is the mind resist (ours, a GM's ask of 2026-12-02): a hidden
	// resist for tuning creatures and abilities by hand. An effect, or a
	// template's ability, proc or damage shield, that names it ("resist":
	// "mind"; MIND) lands as if no resist were there: no creature resists it
	// whole by its level (a resist debuff put on it always lands), none takes
	// less of it but one whose template names MIND (resist_kind,
	// taken_resist), and no player, pet or merc has any (a hit of it lands
	// whole and its line names no resist). It is no stat: nothing raises or
	// lowers it. Last, so no other Stat's number moves (saved effects and the
	// formula's "resist" input carry the numbers)
	StatMind
)

// SpellEffect is one effect of a spell as its line gives it: Amount, plus
// ScalePct percent of the caster's Scale stat ("; Increase 25% based on
// CHA"), up to AmountMax when the line gives a range ("by 50 to 60").
type SpellEffect struct {
	Kind      EffectKind
	Stat      Stat // EffectStat
	Amount    int  // signed: a decrease is negative
	AmountMax int  // a range's top, else Amount
	Scale     Stat
	ScalePct  int
	// Self is an effect on the caster, whoever the spell lands on: a
	// pact's price ("Decrease Hitpoints by 50 to Self"), "Increase AC by
	// 25 Self", "Increase Caster HP by 1160" (lifetap.go)
	Self bool
	// ShareGroup is a Self effect the workbook gives the caster's group (a
	// shadow knight's scream's AC): the caster's alone, its group's in the
	// spell's radius only when a mastery rank adds the spell (the user,
	// 2026-11-01: "SK drain should land on themself by default, CM may allow
	// group"; lifetap.go's landOnCasterLocked)
	ShareGroup bool
	// ShareAll makes a ShareGroup the group's whatever adds the spell: a
	// self spell's part for the group, its caster among them (the bard's
	// Chant of Battle; the user, 2026-11-01: "yes reach the group";
	// Celedonicus' Grand Finale's power too: "include bard in the +5000")
	ShareAll bool
	// Drain is where what the target loses goes: a life tap's damage heals
	// its caster (or the caster's group), a drained stat or power is the
	// caster's (lifetap.go)
	Drain DrainTo
	// DrainPct is the percent of a drained effect's take that reaches the
	// caster (or the group); 0 is all of it (the workbook's "give_pct")
	DrainPct int
	// DrainFlat is a fixed amount a drained effect gives the caster (or each
	// of the group) at every take that lands, whatever its size, in place of
	// DrainPct's share; a take of nothing (all resisted, no damage) gives
	// nothing (the effects JSON's "give_flat": Vampiric Strike's flat heal)
	DrainFlat int
	// ScaleBearer: the scale is its bearer's stat, taken each time it is
	// used ("; Increase 20% based on bearer's STR"): a proc's, the stat of
	// the one whose hits proc it, not its caster's at its landing (proc.go)
	ScaleBearer bool
	// Cap is the most the effect does, its scale included ("max 250"); 0
	// for no cap
	Cap int
	// HealBonus is what a worn relic adds to a heal, past its Cap: set only
	// as a cast lands, on that landing's effects (heroicmarks.go)
	HealBonus int
	// SharePct is the percent of what a heal or a gift gives (its figure
	// above 0, its scale and Cap included, a relic's HealBonus not) that
	// lands: 0 is all of it. Set only as a merc's cast lands, on that
	// landing's effects (merccast.go's mercHelpEffects)
	SharePct int
	// ProcFX is an offensive proc's own look on what each of its procs hits (a SPELLFX.CSF
	// DictID, the effects JSON's proc_fx: spelljson.go); 0, the stand-in of its kind (proc.go)
	ProcFX uint32
	// DebuffStat and DebuffPct: a hit on a creature that grows by DebuffPct
	// percent for every point its resist of DebuffStat is lowered by, the
	// largest such debuff on it (npcResistDebuff): the rogue's Agony, each of
	// its three hits half again as hard after Rakish Assault's 100 off pierce
	// (petition 1036: "550ishx3 scaling to around 800ishx3 with
	// rakish"; the spelleffect row's debuff_scale)
	DebuffStat Stat
	DebuffPct  float64
	// DebuffedPct is a proc's percent more, its damage and its heal, at a hit on a
	// creature that carries a lasting harmful spell of its bearer's (proc.go: the
	// Undead Servant's lifetap, 80 and 160 on what its shadow knight has
	// debuffed, petition 1805; the effects JSON's debuffed_pct); 0, as it is
	DebuffedPct int
	// Spell is the spell an EffectCancel takes off, by name (lower case)
	Spell string
	// ProcHealGroup is a proc heal's group reach: each member of its bearer's
	// group within it is healed too (0: the bearer alone; board 1659)
	ProcHealGroup float32
	// Rune is an EffectMitigate that stops each hit whole and lets 1 hit point
	// through (workbook.go mitigateSnapLocked; board 1350)
	Rune bool
	// MitigateStat and MitigateStatPct are an EffectMitigate's cap by its caster's
	// stat: MitigateStatPct percent of it, worked out as the effect lands
	// (workbookLasting; the effects JSON's mitigation max_stat and max_pct: Forest's
	// Might, 764% of AGI); with AmountMax too, the lower holds. 0, none
	MitigateStat    Stat
	MitigateStatPct int
	// MitigateAll is an EffectMitigate that takes its share off a creature's
	// every hit, not its melee alone (the effects JSON's mitigation all;
	// workbook.go mitigateAllLocked)
	MitigateAll bool
	// MitigateIncoming is an EffectMitigate that takes its share off every hit
	// as it lands (the effects JSON's mitigation incoming; workbook.go
	// mitigateIncomingLocked)
	MitigateIncoming bool
	BlockDrink       bool // this mitigation prevents an alchemist from drinking or using a draught
	// HateOff is the percent of a hit's damage that makes no hate on the
	// creature it lands on (the workbook JSON's hate_pct, 100 less it): 0, all
	// of it is hate, as every hit's is; 100, none (a player's Merciless
	// Blizzard and Inferno, petition 1372). The hit still angers it: a fight
	// begun, its kind called, a lull ended (cast.go's spellHitHateLocked)
	HateOff int
	// Undead: a shield that answers undead attackers alone (dshield.go), or
	// a proc that fires on undead creatures alone (proc.go, workbook.go)
	Undead bool
	// Set: the stat is set to Amount, not changed by it ("Set STR to 500"):
	// the difference from the bearer's own stat as the spell lands
	// (vampire.go's setStatsLocked)
	Set bool
	// LevelPct: the caster's level times LevelPct/100 more, signed as the
	// effect is (the workbook's "Level Scaling?", spelljson.go)
	LevelPct int
	// LevelFrom and LevelTo bound the caster's levels that scale it (the
	// effects JSON's level_from, level_to): Amount is the figure at
	// LevelFrom and below; each level past it adds LevelPct/100, or, with
	// AmountTo, the even share of the way to AmountTo, the figure at LevelTo
	// and above (0: no top). Both 0, the whole of the caster's level counts by
	// LevelPct, as it always has (levelShare, cast.go). SOE's revamped
	// enchanter Glamours of 2006-08-01: tier 1 grows from level 20 to 60,
	// tier 2 from 30, tier 3 from 40, tier 4 from 50
	LevelFrom, LevelTo int
	// AmountTo is the figure at LevelTo (the effects JSON's amount_to), its
	// size as Amount's is signed; 0, none
	AmountTo int
	// SelfOnly: this part lands only when the spell's bearer is its caster
	// (the effects JSON's self_only; cast.go forBearer): the Glamour:
	// Brownie's run speed, its caster's alone, the rest of it on whoever it
	// is cast on
	SelfOnly bool
	// Resist is the resist a harmful effect is resisted by (the workbook's
	// "Resist Basis", workbook.go); StatNone for none
	Resist Stat
	// An explicit "none" resist basis on a pet spell component
	// suppresses the normal fallback to the spell's element.
	Unresistable bool
	// ownKeep is the share of this part a beneficial spell's bearer kept
	// after its own resist cut it (ownresist.go: a form's resist-tagged stat
	// loss), rolled once a landing; ownCut marks it rolled
	ownKeep float64
	ownCut  bool
	// SowPct is an EffectSpeed's run speed in percent of the movement buff's
	// (hpcap.go: "Run Speed 2x Spirit of the Wolf" is 200); 0 the buff's own
	SowPct int
	// ID is the workbook's EffectID, "" for a line's effect: effects of one
	// ID are resisted together
	ID string
	// Chance is a proc's chance in percent (the workbook's defensive procs:
	// 100); 0 for its kind's
	Chance int
	// Defense: a proc heal set off by a hit on the bearer, not by its own
	Defense bool
	// EndsOnContact and EndsOnCast: the workbook marks this part
	// dispel_on_contact or dispel_on_cast (spelljson.go): a hit on its
	// bearer, or its bearer's cast, ends it, and the spell's parts not
	// marked stay (parts.go)
	EndsOnContact, EndsOnCast bool
	// Duration is this part's own time where the workbook gives the spell's
	// parts different times (an effect's duration_s beside the spell's:
	// Umbral Curse's 18 s disease resist debuff and 120 s STR, DEX and INT
	// debuffs); 0, the spell's Duration. Set only on a spell whose parts
	// differ (spelljson.go partDurations), whose Duration is then its
	// longest part's: the parts that end sooner end apart (parts.go).
	Duration time.Duration
}

// SpellDef is a spell's line, read: whom it lands on, what it does, how
// long what lasts lasts, and whether it is cast at an enemy.
type SpellDef struct {
	// ProcChance and ProcRound are its proc's own chance and its most a round
	// (EffectRules, weaponproc.go's forms), 0 for the rule of every proc
	ProcChance, ProcRound int
	// ProcTogether: its offensive procs fire together, on one roll a hit, each
	// still resisted on its own (the proc effect's "together": proc.go)
	ProcTogether bool
	// Exclusive is the named set its record puts it in, "" none: one spell of
	// a set at a time on a bearer (exclusive.go)
	Exclusive string
	// ProcStacks: its offensive procs work beside the strongest proc buff on
	// its bearer, which alone works of the rest (the proc effect's "stacks":
	// procpick.go); a weapon's form's (weaponproc.go)
	ProcStacks bool
	// ProcOnce: its first defensive proc (a spell proc or a heal proc set off
	// by a hit on its bearer) ends it whole (the proc effect's "once":
	// proconce.go)
	ProcOnce bool
	// ProcChanceFrom and ProcChanceMost are its proc's chance by its bearer's DEX in place of ProcChance (a form's of
	// a weapon whose chance DEX raises: WeaponProc.ChanceFrom), 0 none
	ProcChanceFrom, ProcChanceMost int
	// ShareRadius is how far a group's share reaches the caster's group
	// (ShareGroup: the workbook's radius of the spell), 0 its range
	ShareRadius float32
	Target      SpellTarget
	Effects     []SpellEffect
	// Unlimited: an item's use whose line says "Unlimited Uses" ("Infinite
	// Charges", "Never Spent") takes nothing of the item (handlers' usePotion:
	// the Tester Pro, petition 1725); a spell's cast reads nothing of it
	Unlimited bool
	// RaceFaction: a race illusion whose line says "Race Faction" shows its
	// bearer's standings as the race's (racefaction.go)
	RaceFaction bool
	Duration    time.Duration // 0: it all happens when it lands
	Harmful     bool
	// NoSocial: landing on a creature (or resisted by it) calls none of its own to its help
	// (socialaggro.go): the necromancer's taps single-pull one out of a pack (jibrish
	// 2026-12-07, board jib #1254 item 44; Live petition 5872)
	NoSocial bool
	// Pet is the creature a summoning line names ("Summons an Iron Golem to
	// your defense": "iron golem"), "" when it names none ("Summons a pet").
	Pet string
	// Unread is the part of the line this does not act on (procs, cures...),
	// for the log.
	Unread []string
	// Ignored is what the line says that is read and left alone on purpose
	// (spellnotes.go): a group spell's radius, a buff's hate, an epic list's
	// power cost, cast and recast.
	Ignored []string
	// CharmMax is the highest level a charm takes when its line or
	// description says ("Charms up to level 54 mobs", "Charm up to level
	// 54"); 0: the spell's own level (charm.go).
	CharmMax int
	// CharmMin is the lowest level a charm takes when its line or description
	// says ("Charm from level 41 up to level 52": the Puppet Strings, petition
	// 1426 and transfer 97: "Charms mobs from 41+ but oor at 53"); 0: none.
	CharmMin int
	// CharmByCon: a charm that takes a creature by its consider colour to the
	// user, not by level ("Charm up to light blue": the Toy Shoppe's Puppet
	// Strings, the owner 2026-11-17: "charms the target if light blue or
	// lower"; charmcon.go): one that cons CharmCon or lower (ConLightBlue: light
	// blue or green) and no resist roll; false for every other charm.
	CharmByCon bool
	CharmCon   byte
	// NoRecharge: an item's use whose line says "No Recharge": its charges are
	// never restored (Master Lizzlen leaves it: handlers/lizzlen.go), so the
	// last one takes the item for good.
	NoRecharge bool
	// Form is the body an illusion shows its bearer in, as the spell's name
	// gives it ("troll", "clay golem"), and FormKind whom it lands on
	// (illusion.go); "" and FormNone for every other spell.
	Form     string
	FormKind FormKind
	// IllusionNamed: the spell is named "Illusion: <form>" (illusion.go). With
	// a target scope (1) it lands on the chosen player, not only its caster
	// (the owner, 2026-11-18, Live petition 5253: "Make them targetable").
	IllusionNamed bool
	// UndeadOnly: the spell works on undead alone (undead.go), a "Target
	// undead" line or a charm its name or description says is for undead.
	UndeadOnly bool
	// Ticks is how many times what it gives over time ticks ("3 ticks"),
	// the first at its landing; 0: every six seconds for its duration.
	Ticks int
	// PetLevel is the level of the pet a summoning line makes when it says
	// ("Summons a pet, level 30"), at most the caster's; 0: the spell's own
	// (pet.go).
	PetLevel int
	// Reagent is the item a cast takes ReagentCount of from its caster's
	// inventory as it begins, refused without them ("Reagent Unit of Blood
	// x2": the vampires' abilities, vampire.go); "" for none.
	Reagent      string
	ReagentCount int

	// What only the workbook's effects say (spelljson.go): Workbook marks a
	// spell read from them.
	Workbook bool
	// Stack is the workbook's stack type (0 none) and StackLevel the level
	// it compares (buffline.go); MinLevel the lowest level a player may be to
	// receive it (workbook.go)
	Stack, StackLevel, MinLevel int
	// AlsoStack is a second stack type the spell's line is one with
	// (also_stack), 0 none: the bard's power dances (stack 3, the
	// enchanter's Empathies') are one power buff with the songs' too
	// (Live petition 6940, dab 2026-12-25)
	AlsoStack int
	// AltersLook marks a workbook spell of the sheet's "Alter Appearance"
	// type (a form's buff: Scorpion's Pestilence, Form of the Master), which
	// has no buff line as a form has none (buffline.go, petition 1529)
	AltersLook bool
	// Area is the workbook's area, nil for a line's (area.go reads the line)
	Area *SpellArea
	// SheetPetID is the workbook's pet a summoning makes, for the pets'
	// templates (the pets lane's); the pet itself is still by name (Pet)
	SheetPetID string
	// FormModel is an illusion's body by its sprite, 0 for one by name
	FormModel uint32
	// FormSize is the size an illusion's body is shown at when its line says
	// ("Body Size 4.05": the Elixir of the Giant Gnome, petition 1471), 0 for
	// the body's own rule (a race's players' size, a creature's: illusion.go)
	FormSize float32
	// Items are what it makes (potion.go's summoning of items)
	Items []SpellItem
	// Location is a teleport's place as the workbook writes it
	// ("Tunaria,21329.541,84.87512,7652.036"): read only through a
	// spellgates row of its name (gates.go)
	Location string
	// Removes is what a cure takes off, in the workbook's words
	Removes []string
	// CureMax is the most effects a cure takes off, in the order its bearer
	// came by them (Restorative's three: the user, 2026-11-01, "make it cure
	// up to 3 effects"; the order ours), 0 every one its words take.
	CureMax int
	// Stance is a warrior's stance: a self spell that raises stats and
	// carries the workbook's cure of "ID?", which ends the bearer's other
	// stances (the user, 2026-11-01: "make stances end each other"), where
	// it took every harmful effect off (the twelve of the Controlled,
	// Reckless, Furious, Frenzied, Frantic and Desperate lines).
	Stance bool
	// Backstab needs its caster behind its target (the workbook's backstab
	// effects; backstab.go)
	Backstab bool
	// DispelOnCast and DispelOnContact end what lasts of it when its bearer
	// casts, or is hit or harmed (workbook.go)
	DispelOnCast, DispelOnContact bool
	// ProcSpells are a proc buff's procs that do more than hit or heal: a
	// hate, a stat taken, a tick, power (workbookmore.go)
	ProcSpells []ProcSpell
	// ReqEquip is the weapons a cast needs held, as the workbook writes
	// them ("1HS,2HS", "Range", "Shield", "None"); "" any (workbookmore.go)
	ReqEquip string
	// TargetKind is the creatures alone it works on beside the undead:
	// "animal" or "summoned" (workbookmore.go); "" any
	TargetKind string
	// Unsupported is what the workbook says that the engine has no rule
	// for, for the log
	Unsupported []string
}

// Charms reports whether the spell makes its target the caster's pet.
func (d *SpellDef) Charms() bool {
	for _, e := range d.Effects {
		if e.Kind == EffectCharm {
			return true
		}
	}
	return false
}

// reCharmMax is a charm's level cap in its words.
var reCharmMax = regexp.MustCompile(`up to level (\d+)`)

// reCharmMin is a charm's lowest level in its words.
var reCharmMin = regexp.MustCompile(`from level (\d+)`)

// reCharmCon is a charm's highest consider colour in its words ("up to light
// blue": charmcon.go).
var reCharmCon = regexp.MustCompile(`up to (light blue|dark blue|green|white|yellow)\b`)

// charmConWords are reCharmCon's colours.
var charmConWords = map[string]byte{"green": ConGreen, "light blue": ConLightBlue, "dark blue": ConDarkBlue,
	"white": ConWhite, "yellow": ConYellow}

// reNoRecharge is an item's use whose charges are never restored.
var reNoRecharge = regexp.MustCompile(`^no\s+recharg(?:e|ing)$`)

// Summons reports whether the spell makes a pet.
func (d *SpellDef) Summons() bool {
	for _, e := range d.Effects {
		if e.Kind == EffectSummon {
			return true
		}
	}
	return false
}

// A line that summons a pet: a summoning ("Summons", "Summon", the lists'
// "Summuns") of a pet, of a creature "to aid you", "to your aid" or "to your
// defense", or of a familiar (the wizard's: "Summons a familar creature",
// the lists' spelling, read as "familiar"; the test lanes' report of
// 2026-10-29: Lesser Familiar and Lesser Guardian made nothing, Wilting
// Flesh's "to your aid" neither). The alchemists' "SELF Summons Unstable
// Potion" and Phase Ring's "Summons a ring to invis" make items, not pets,
// and say none of those.
var (
	reSummons  = regexp.MustCompile(`\bsumm[ou]ns?\b`)
	rePetLevel = regexp.MustCompile(`\blevel\s+(\d+)\b`)
	reSummonOf = regexp.MustCompile(`\bsumm[ou]ns?\s+(?:a\s+|an\s+|the\s+)?(.+?)\s+(?:to aid you|to your aid|to your defense|pet|creature)\b`)
	reFamiliar = regexp.MustCompile(`\bfamil(?:i)?ar\b`)
)

// summonLine reads a summoning line: whether it makes a pet, and the
// creature it names ("" for a bare "pet").
func summonLine(text string) (bool, string) {
	if !reSummons.MatchString(text) {
		return false, ""
	}
	text = reFamiliar.ReplaceAllString(text, "familiar")
	if !strings.Contains(text, "pet") && !strings.Contains(text, "to aid you") && !strings.Contains(text, "to your aid") &&
		!strings.Contains(text, "to your defense") && !strings.Contains(text, "familiar") {
		return false, ""
	}
	if m := reSummonOf.FindStringSubmatch(text); m != nil {
		if name := strings.TrimSpace(m[1]); name != "" && name != "a" && name != "an" {
			return true, name
		}
	}
	return true, ""
}

var (
	reDuration = regexp.MustCompile(`^(?:for\s+)?(\d+(?:\.\d+)?)\s*(sec|secs|second|seconds|s|min|mins|minute|minutes|hr|hrs|hour|hours)$`)
	reFor      = regexp.MustCompile(`\s+for\s+(\d+(?:\.\d+)?)\s*(sec|secs|second|seconds|s|min|mins|minute|minutes)$`)
	reScale    = regexp.MustCompile(`^(?:increase|modified|mod)?\s*(\d+)\s*%\s*(?:based on|mod by|modified by|by)\s+((?:bearer|wearer)'?s\s+)?([a-z]+)\.?$`)
	reCap      = regexp.MustCompile(`^(?:max|at most)\s+(\d+)$`)
	reTicks    = regexp.MustCompile(`^(\d+)\s+ticks?$`)
	reScaleIn  = regexp.MustCompile(`\s+(?:modified|mod)\s+(\d+)\s*%\s*(?:based on|by)\s+([a-z]+)\w*$`)
	reBy       = regexp.MustCompile(`^(.*?)\s+by\s+(\d+)(?:\s+to\s+(\d+))?(?:\s+x\d+)?$`)
	reVerb     = regexp.MustCompile(`^(increase|decrease|buff|debuff|drain|raise|lower|heal)\s+(.*)$`)
	reTail     = regexp.MustCompile(`\s+(\d+(?:\.\d+)?)\s*(sec|secs|seconds|min|mins|minutes)$`)
	reHate     = regexp.MustCompile(`^\+\s*(\d+)\s*hate$`)
	reReagent  = regexp.MustCompile(`^reagents?\s*:?\s+(.+?)\s+x\s*(\d+)$`)
	reSetStat  = regexp.MustCompile(`^set\s+(.+?)\s+to\s+(\d+)$`)
	reSplit    = regexp.MustCompile(`\s*(?:&|/|\band\b)\s*`)
)

// spellAliases rewrite a line's other ways of saying one thing.
var spellAliases = []struct{ from, to string }{
	{"decrease drain ", "drain "},
	{"hp via backstab by", "hp by"},
	{"damage by ", "decrease hitpoints by "},
	// the lists' typos and a monk's "Target Damage Hp by 16" (spellnotes.go)
	{"damage hp by ", "decrease hp by "},
	{"hitoints", "hitpoints"},
	{", ecrease ", ", decrease "},
	{"based on dext", "based on dex"},
}

// statWords are the stat names a line uses, longest first where one starts
// another.
var statWords = []struct {
	word string
	stat Stat
}{
	{"maximum hp", StatMaxHP}, {"max hp", StatMaxHP}, {"maxhp", StatMaxHP}, {"mhp", StatMaxHP},
	{"maximum power", StatMaxPower}, {"max power", StatMaxPower}, {"maxpower", StatMaxPower},
	{"str", StatStr}, {"sta", StatSta}, {"agi", StatAgi}, {"dex", StatDex},
	{"wis", StatWis}, {"int", StatInt}, {"cha", StatCha}, {"ac", StatAC},
	{"fr", StatFR}, {"cr", StatCR}, {"pr", StatPR}, {"dr", StatDR}, {"lr", StatLR}, {"ar", StatAR},
	{"resist arcane", StatAR}, {"resist fire", StatFR}, {"resist cold", StatCR},
	{"resist poison", StatPR}, {"resist disease", StatDR}, {"resist lightning", StatLR},
	// cold resist as Allakhazam's pages and the wizard's Element Guard word
	// it ("Increase Resist Fire & Ice by 45"; a GM's review, F3 pass 19)
	{"resist ice", StatCR},
	// a bearer's every melee hit (Frenzy's "Increase Damage per Hit")
	{"damage per hit", StatMelee},
}

func statWord(s string) (Stat, bool) {
	s = strings.TrimSpace(s)
	for _, w := range statWords {
		if s == w.word {
			return w.stat, true
		}
	}
	return StatNone, false
}

// defaultSpellLines are what a spell does when spelleffect holds no line
// for it (a GM's row there comes first). Arcane Beckon (F3 20261025-180443,
// a GM: "supposed to buff charisma"): an enchanter's level 15 self spell,
// "Fills you with an arcane presence, increasing charisma." No list, wiki
// or recording gives its numbers; CHA +15 for 30 minutes is ours.
var defaultSpellLines = map[string]string{
	"arcane beckon": "Self, Increase CHA by 15, 30min",
}

// DefaultSpellLine is the line a spell of this name has when the database
// gives none, "" when there is none.
func DefaultSpellLine(name string) string {
	return defaultSpellLines[strings.ToLower(strings.TrimSpace(name))]
}

// ParseSpellNamed is ParseSpell with what the spell's name says beside its
// line and description: a default line when it has none, and an illusion's
// body and whom it lands on.
func ParseSpellNamed(name, line, desc string) SpellDef {
	if strings.TrimSpace(line) == "" {
		line = DefaultSpellLine(name)
	}
	d := ParseSpell(line, desc)
	d.readIllusion(name, desc)
	d.readUndead(name, desc)  // undead.go
	d.readEnchanterProc(name) // enchanter.go
	d.healWithMaxHP(name)     // spellnotes.go
	d.readShield(name, desc)  // dshield.go
	return d
}

// ParseSpell reads a spell's line with its ability's description, which
// says what the line cannot: that its hit is a proc (proc.go), done to what
// the bearer hits in melee rather than to the target, and so cast at a
// friend. The enchanter's Chaotic Flux, Mark and Glyph are "Target,
// Decrease Hitpoints by 64, 5min" in EQOA-Data's lists, and "Imbues your
// attacks with chaotic arcane energy, giving them a chance to deal
// additional arcane damage" or "Arcane Offensive Proc" in their records.
func ParseSpell(line, desc string) SpellDef {
	d := ParseSpellText(line)
	if reProcDesc.MatchString(strings.ToLower(desc)) {
		d = d.asProc()
	}
	if d.Charms() && d.CharmMax == 0 {
		if m := reCharmMax.FindStringSubmatch(strings.ToLower(desc)); m != nil {
			d.CharmMax = atoi(m[1])
		}
	}
	if d.Charms() && d.CharmMin == 0 {
		if m := reCharmMin.FindStringSubmatch(strings.ToLower(desc)); m != nil {
			d.CharmMin = atoi(m[1])
		}
	}
	return d
}

var reProcDesc = regexp.MustCompile(`\bproc\b|chance to deal additional`)

// asProc makes the line's hit a proc: its damage (low to high) the proc's,
// nothing harmful left, the rest as it was. A line with no hit is left as
// it is.
func (d SpellDef) asProc() SpellDef {
	at := -1
	for i, e := range d.Effects {
		if e.Kind == EffectHP && e.Amount < 0 && !e.Self {
			at = i
			break
		}
	}
	if at < 0 {
		return d
	}
	hit := d.Effects[at]
	effects := append([]SpellEffect(nil), d.Effects...)
	// its scale stays its own (enchanter.go: Stormlord's Rune's DEX)
	effects[at] = SpellEffect{Kind: EffectProc, Amount: -hit.AmountMax, AmountMax: -hit.Amount, Scale: hit.Scale, ScalePct: hit.ScalePct,
		ScaleBearer: hit.ScaleBearer, Cap: hit.Cap}
	d.Effects = effects
	d.Harmful = false
	for _, e := range d.Effects {
		switch e.Kind {
		case EffectHP, EffectHPTick, EffectStat:
			d.Harmful = d.Harmful || (e.Amount < 0 && !e.Self)
		case EffectRoot, EffectSnare, EffectHate:
			d.Harmful = true
		}
	}
	return d
}

// ParseSpellText reads one spell line (see the file's comment).
func ParseSpellText(line string) SpellDef {
	var d SpellDef
	text := strings.ToLower(strings.TrimSpace(line))
	if text == "" {
		return d
	}
	// a line's hit "via backstab" needs its caster behind its target, as the
	// workbook's backstab effects do (backstab.go: the rogue's Assassinate)
	d.Backstab = strings.Contains(text, "via backstab")
	// A summoning line is the whole spell: a pet beside the caster.
	if ok, name := summonLine(text); ok {
		d.Target = TargetSelf
		d.Effects = []SpellEffect{{Kind: EffectSummon}}
		d.Pet = name
		if m := rePetLevel.FindStringSubmatch(text); m != nil {
			d.PetLevel, _ = strconv.Atoi(m[1])
		}
		return d
	}
	// An area spell's line names the target's share first: "Decrease
	// Hitpoints by 210 aoe Decrease Hitpoints by 90" (area.go reads the rest).
	text = targetsShare(text)
	for _, a := range spellAliases {
		text = strings.ReplaceAll(text, a.from, a.to)
	}
	text = joinStatLists(text) // spellnotes.go
	text = shieldWords(text)   // dshield.go
	// The verb a clause without one goes on with ("Increase AC by 12,
	// Maximum Power by 5"), and the effects a scale clause belongs to: the
	// last one, or every stat of the list it ends ("PR/DR by 15 ; Increase
	// 15% based on WIS" scales both; until the test lanes' report of
	// 2026-10-29 only DR was).
	verb := ""
	first, last := -1, -1
	for i, clause := range strings.Split(text, ",") {
		for j, part := range strings.Split(clause, ";") {
			part = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(part), "."))
			if part == "" {
				continue
			}
			if i == 0 && j == 0 {
				var rest string
				d.Target, rest = spellTarget(part)
				if rest == "" {
					continue
				}
				part = rest
			}
			if m := reDuration.FindStringSubmatch(part); m != nil {
				d.Duration = spellDuration(m[1], m[2])
				continue
			}
			if m := reScale.FindStringSubmatch(part); m != nil {
				if st, ok := statWord(m[3]); ok && last >= 0 {
					pct, _ := strconv.Atoi(m[1])
					for k := first; k <= last; k++ {
						d.Effects[k].Scale, d.Effects[k].ScalePct, d.Effects[k].ScaleBearer = st, pct, m[2] != ""
					}
					continue
				}
			}
			if m := reCap.FindStringSubmatch(part); m != nil && last >= 0 {
				d.Effects[last].Cap, _ = strconv.Atoi(m[1])
				continue
			}
			if m := reTicks.FindStringSubmatch(part); m != nil {
				d.Ticks, _ = strconv.Atoi(m[1])
				continue
			}
			if m := reReagent.FindStringSubmatch(part); m != nil {
				d.Reagent, d.ReagentCount = strings.TrimSpace(m[1]), atoi(m[2])
				continue
			}
			if spellNote(part) { // spellnotes.go
				d.Ignored = append(d.Ignored, part)
				continue
			}
			n := len(d.Effects)
			verb = d.parsePart(part, verb)
			if len(d.Effects) > n {
				first, last = statList(d.Effects, n), len(d.Effects)-1
			}
		}
	}
	// a resurrection's share of the latest death's debt (resurrect.go)
	d.readResurrect()
	// Cast at an enemy: what takes hit points or a stat, holds or slows, or
	// works on hate. Power is not counted: "Decrease Power by 1" is in Minor
	// Healing's line.
	for _, e := range d.Effects {
		switch e.Kind {
		case EffectHP, EffectHPTick, EffectStat:
			if e.Amount < 0 && !e.Self {
				d.Harmful = true
			}
		case EffectRoot, EffectSnare, EffectHate, EffectCharm, EffectForget:
			d.Harmful = true
		}
	}
	if d.Target == TargetUndead {
		d.Harmful = true
	}
	// and what is cast at an enemy though nothing here acts on it yet
	for _, u := range d.Unread {
		for _, w := range []string{"charm", "lull", "calm", "mesmer", "fear", "stun", "aggro", "pickpocket", "taunt"} {
			if strings.Contains(u, w) {
				d.Harmful = true
			}
		}
	}
	d.lineDefaults() // spellnotes.go: what a line leaves out
	return d
}

// statList is where the effects one part added from n begin when they are a
// list of stats by one number ("AGI/STA by 20", "STR & DEX by 9", "buff DR,
// PR, FR, CR by 100"): n, so a scale after them is all of theirs. Anything
// else is its last effect alone, as before.
func statList(effects []SpellEffect, n int) int {
	last := len(effects) - 1
	for k := n; k < last; k++ {
		e, l := effects[k], effects[last]
		if e.Kind != EffectStat || l.Kind != EffectStat || e.Amount != l.Amount || e.AmountMax != l.AmountMax ||
			e.Drain != l.Drain || e.Self != l.Self {
			return last
		}
	}
	return n
}

// spellTarget reads a line's first clause: the target word, and what
// follows it in the same clause ("Target Root", "Self Buff HP by 50").
func spellTarget(first string) (SpellTarget, string) {
	for _, t := range []struct {
		word   string
		target SpellTarget
	}{
		{"target undead", TargetUndead}, {"target", TargetSingle}, {"self", TargetSelf},
		{"group", TargetGroup}, {"pet", TargetPet},
	} {
		if first == t.word {
			return t.target, ""
		}
		if strings.HasPrefix(first, t.word+" ") {
			return t.target, strings.TrimSpace(first[len(t.word):])
		}
	}
	return TargetSingle, first
}

func spellDuration(n, unit string) time.Duration {
	v, _ := strconv.ParseFloat(n, 64)
	switch {
	case strings.HasPrefix(unit, "s"):
		return time.Duration(v * float64(time.Second))
	case strings.HasPrefix(unit, "m"):
		return time.Duration(v * float64(time.Minute))
	}
	return time.Duration(v * float64(time.Hour))
}

// parsePart reads one clause or the part of one between semicolons, adding
// what it says to d, and returns the verb a following part without one goes
// on with.
func (d *SpellDef) parsePart(part, verb string) string {
	// what goes to the caster: a tap's "give self", a pact's "to Self"
	// (lifetap.go); a clause of those words alone is the last effect's
	part, to, self := splitTransfer(part)
	if part == "" {
		d.transferFrom(len(d.Effects)-1, "", to, self)
		return verb
	}
	// A trailing "for 30 seconds" is the duration, and so is a bare "5min"
	// at the end of a clause the line did not cut off ("Target Invis 5min").
	if m := reFor.FindStringSubmatch(part); m != nil {
		d.Duration = spellDuration(m[1], m[2])
		part = strings.TrimSpace(part[:len(part)-len(m[0])])
	} else if m := reTail.FindStringSubmatch(part); m != nil && !strings.HasSuffix(strings.TrimSpace(part[:len(part)-len(m[0])]), " by") {
		d.Duration = spellDuration(m[1], m[2])
		part = strings.TrimSpace(part[:len(part)-len(m[0])])
	}
	if m := reHate.FindStringSubmatch(part); m != nil {
		d.Effects = append(d.Effects, SpellEffect{Kind: EffectHate, Amount: atoi(m[1]), AmountMax: atoi(m[1])})
		return verb
	}
	if e, ok := shieldPart(part); ok { // dshield.go
		d.Effects = append(d.Effects, e)
		return verb
	}
	if part == "race faction" { // a race illusion's standings (racefaction.go)
		d.RaceFaction = true
		return verb
	}
	if reUnlimited.MatchString(part) { // an item used without end (potion.go)
		d.Unlimited = true
		return verb
	}
	if reNoRecharge.MatchString(part) { // an item's charges never restored (handlers/lizzlen.go)
		d.NoRecharge = true
		return verb
	}
	if n, ok := hpCapPart(part); ok { // hpcap.go
		d.Effects = append(d.Effects, SpellEffect{Kind: EffectHPCap, Amount: n, AmountMax: n})
		return verb
	}
	if n, ok := statPinPart(part); ok { // hpcap.go
		d.Effects = append(d.Effects, SpellEffect{Kind: EffectStatPin, Amount: n, AmountMax: n})
		return verb
	}
	if pct, ok := sowSpeedPart(part); ok { // hpcap.go: a run speed of its own, a multiple of the movement buff's
		d.Effects = append(d.Effects, SpellEffect{Kind: EffectSpeed, SowPct: pct})
		return verb
	}
	if n, ok := powerCapPart(part); ok { // powercap.go
		d.Effects = append(d.Effects, SpellEffect{Kind: EffectPowerCap, Amount: n, AmountMax: n})
		return verb
	}
	if n, ok := sizePart(part); ok { // the body's scale ("Increase Size by 50%")
		d.Effects = append(d.Effects, SpellEffect{Kind: EffectSize, Amount: n, AmountMax: n})
		return verb
	}
	if v, ok := bodySizePart(part); ok { // an illusion's body at a size of its own ("Body Size 4.05")
		d.FormSize = v
		return verb
	}
	if n, ok := trainingPart(part); ok { // training points, an item's use alone to give (potion.go)
		d.Effects = append(d.Effects, SpellEffect{Kind: EffectTrainingPoints, Amount: n, AmountMax: n})
		return verb
	}
	// a spell's effects ended ("Cancel Sacred Shield": board 875; the
	// clause's words are ours, the live book says "Cancels the Sacred Shield
	// and/or Divine Shield abilities")
	if name, ok := strings.CutPrefix(part, "cancel "); ok && strings.TrimSpace(name) != "" {
		d.Effects = append(d.Effects, SpellEffect{Kind: EffectCancel, Spell: strings.ToLower(strings.TrimSpace(name))})
		return verb
	}
	// the target's hate for the caster gone (Vampiric Gaze, vampire.go)
	if part == "set aggro to 0" || part == "aggro to 0" {
		d.Effects = append(d.Effects, SpellEffect{Kind: EffectForget})
		return verb
	}
	// a stat set to a figure, not changed by one ("Set STR to 500")
	if m := reSetStat.FindStringSubmatch(part); m != nil {
		if st, ok := statWord(m[1]); ok && st != StatMaxHP && st != StatMaxPower && st != StatMelee {
			n := atoi(m[2])
			d.Effects = append(d.Effects, SpellEffect{Kind: EffectStat, Stat: st, Amount: n, AmountMax: n, Set: true})
			return verb
		}
	}
	scale, scalePct := StatNone, 0
	if m := reScaleIn.FindStringSubmatch(part); m != nil {
		if st, ok := statWord(m[2]); ok {
			scale, scalePct = st, atoi(m[1])
			part = strings.TrimSpace(part[:len(part)-len(m[0])])
		}
	}
	switch {
	case part == "root" || part == "roots" || strings.HasSuffix(part, " and roots") || strings.HasSuffix(part, " root"):
		d.Effects = append(d.Effects, SpellEffect{Kind: EffectRoot})
		part = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(part, "and roots"), "roots"), "root"))
		if part == "" {
			return verb
		}
	case part == "snare":
		d.Effects = append(d.Effects, SpellEffect{Kind: EffectSnare})
		return verb
	case part == "charm" || strings.HasPrefix(part, "charms ") || strings.HasPrefix(part, "charm "):
		// "Target, Charm ; Increase 25% based on CHA , 4min" (the scale clause
		// after it is the charm's), "Charms up to level 54 mobs, 1 hour"
		d.Effects = append(d.Effects, SpellEffect{Kind: EffectCharm})
		if m := reCharmMax.FindStringSubmatch(part); m != nil {
			d.CharmMax = atoi(m[1])
		}
		if m := reCharmMin.FindStringSubmatch(part); m != nil {
			d.CharmMin = atoi(m[1])
		}
		if m := reCharmCon.FindStringSubmatch(part); m != nil {
			d.CharmByCon, d.CharmCon = true, charmConWords[m[1]]
		}
		return verb
	case part == "sow" || part == "spirit of the wolf":
		d.Effects = append(d.Effects, SpellEffect{Kind: EffectSpeed})
		return verb
	case part == "invis" || part == "invisibility":
		d.Effects = append(d.Effects, SpellEffect{Kind: EffectInvis})
		return verb
	case part == "enduring breath":
		// the workbook's breath in a line's words (its "Enduring Breath"
		// lines: Hold Breath, the bards' ballads), so an item's line
		// (itemeffect: the Heirloom Jar of Breath) holds breath as they do
		d.Effects = append(d.Effects, SpellEffect{Kind: EffectBreath})
		return verb
	case strings.Contains(part, "bind point") || strings.Contains(part, "bind location"):
		d.Effects = append(d.Effects, SpellEffect{Kind: EffectGate})
		return verb
	}
	// "X by N and Y by M" (or "&"): two of one verb.
	for _, joint := range []string{" and ", " & "} {
		if pieces := strings.Split(part, joint); len(pieces) == 2 && strings.Contains(pieces[0], " by ") && strings.Contains(pieces[1], " by ") {
			n := len(d.Effects)
			v := d.parsePart(pieces[0], verb)
			v = d.parsePart(pieces[1], v)
			d.transferFrom(n, v, to, self)
			return v
		}
	}
	if m := reVerb.FindStringSubmatch(part); m != nil {
		verb, part = m[1], m[2]
	}
	m := reBy.FindStringSubmatch(part)
	if m == nil || verb == "" {
		d.Unread = append(d.Unread, part)
		return verb
	}
	subject, amount, top := strings.TrimSpace(m[1]), atoi(m[2]), atoi(m[3])
	sign := 1
	if verb == "decrease" || verb == "debuff" || verb == "drain" || verb == "lower" {
		sign = -1
	}
	subject = strings.TrimSuffix(subject, " via")
	if top < amount {
		top = amount
	}
	add := func(e SpellEffect) {
		e.Amount, e.AmountMax = sign*amount, sign*top
		if e.Amount > e.AmountMax {
			e.Amount, e.AmountMax = e.AmountMax, e.Amount
		}
		e.Scale, e.ScalePct = scale, scalePct
		e.Drain, e.Self = resolveTransfer(verb, sign, to, self)
		d.Effects = append(d.Effects, e)
	}
	switch subject {
	case "hitpoints", "hit points", "hp", "health":
		add(SpellEffect{Kind: EffectHP})
		return verb
	case "hp per tic", "hitpoints per tic", "hp per tick":
		add(SpellEffect{Kind: EffectHPTick})
		return verb
	case "power":
		add(SpellEffect{Kind: EffectPower})
		return verb
	case "power per tic", "power per tick":
		add(SpellEffect{Kind: EffectPowerTick})
		return verb
	case "hate":
		add(SpellEffect{Kind: EffectHate})
		return verb
	case "movement speed":
		if sign < 0 {
			add(SpellEffect{Kind: EffectSnare})
		} else {
			add(SpellEffect{Kind: EffectSpeed, SowPct: speedFigurePct(amount)})
		}
		return verb
	}
	// One stat or several: "STR & DEX", "AGI/STA", "FR & CR", "PR/DR", and
	// resists named once for all of them ("Resist Fire & Ice").
	var stats []Stat
	for i, w := range reSplit.Split(subject, -1) {
		st, ok := statWord(w)
		if !ok && i > 0 && strings.HasPrefix(subject, "resist ") {
			st, ok = statWord("resist " + w)
		}
		if !ok {
			d.Unread = append(d.Unread, part)
			return verb
		}
		stats = append(stats, st)
	}
	for _, st := range stats {
		add(SpellEffect{Kind: EffectStat, Stat: st})
	}
	return verb
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// reSize is a clause that makes its bearer bigger or smaller: "increase size by 50%", "decrease
// model size by 20 %" (lower case, as the line is read).
var reSize = regexp.MustCompile(`^(increase|decrease|raise|lower)\s+(?:(?:character|model|body)\s+)?size\s+by\s+(\d+)\s*%?$`)

// sizePart reads a size clause: the percent, signed (a decrease negative), at most 300 bigger and
// 90 smaller.
func sizePart(part string) (int, bool) {
	m := reSize.FindStringSubmatch(part)
	if m == nil {
		return 0, false
	}
	n := min(atoi(m[2]), 300)
	if m[1] == "decrease" || m[1] == "lower" {
		n = -min(n, 90)
	}
	return n, true
}

// reBodySize is a clause that gives an illusion's body a size of its own: "body size 4.05", "form
// size 2" (lower case, as the line is read).
var reBodySize = regexp.MustCompile(`^(?:body|form)\s+size\s+(\d+(?:\.\d+)?)$`)

// FormSizeMost and FormSizeLeast bound the size a line gives an illusion's body.
const (
	FormSizeMost  float32 = 10
	FormSizeLeast float32 = 0.1
)

// bodySizePart reads a body size clause: the scale its illusion's body is shown at (1 a body as
// CHAR.ESF authors it), within FormSizeLeast and FormSizeMost.
func bodySizePart(part string) (float32, bool) {
	m := reBodySize.FindStringSubmatch(part)
	if m == nil {
		return 0, false
	}
	v, err := strconv.ParseFloat(m[1], 32)
	if err != nil {
		return 0, false
	}
	return min(max(float32(v), FormSizeLeast), FormSizeMost), true
}

// reTraining is a clause that gives training points: "increase training points by 5", "increase
// unspent training points by 5" (lower case, as the line is read).
var reTraining = regexp.MustCompile(`^(?:increase|raise)\s+(?:unspent\s+)?training\s+points\s+by\s+(\d+)$`)

// TrainingGiftMost is the most training points one use of an item gives.
const TrainingGiftMost = 100

// trainingPart reads a training points clause: how many, at most TrainingGiftMost.
func trainingPart(part string) (int, bool) {
	m := reTraining.FindStringSubmatch(part)
	if m == nil {
		return 0, false
	}
	n := min(atoi(m[1]), TrainingGiftMost)
	return n, n > 0
}

// TrainingPoints is the training points the line gives (EffectTrainingPoints), 0 none.
func (d *SpellDef) TrainingPoints() int {
	n := 0
	for _, e := range d.Effects {
		if e.Kind == EffectTrainingPoints {
			n += e.Amount
		}
	}
	return n
}
