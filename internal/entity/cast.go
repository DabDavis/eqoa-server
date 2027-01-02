package entity

import (
	"fmt"
	"log"
	"math"
	"strings"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/content"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// cast.go — casting a spell.
//
// The client's request is Send0032 (0x0032): the ability stamp, the bar slot,
// the target (handlers/spellbook.go resolves the slot's spell and its line).
// What the server does with one, its wire as the reference server's (recorded with eqoa
// harvest on 2026-10-21, a druid of 23: claude-notes/casting-sandstorm-20261021.md)
// but for its timings, which are the original game's as players remember them
// (petition 2184, 2026-11-15; the reference server's 1.4 s landing and 300 ms lockout
// extra before):
//
//   - started, in one datagram: 0x00CD (the ability's display index, stamp 0,
//     a lockout of cast time + recast), 0x00B1 (caster, target, no
//     others, the cast time in ms, the spell's visual), and the stat channel
//     with the power cost already taken;
//   - landed castLand (0.5 s) after the cast time: a heal or a hit is a 0x00DB
//     (caster, the amount signed, target) — a heal only when the target was
//     short of its maximum, and for the whole amount — and an effect with a
//     duration goes on the effects channel (0x43) as the ability's front icon
//     and name, a recast one moved to the end;
//   - the lockout over: 0x00CD again, with 0;
//   - refused, one line of 0x0A7B in (255, 63, 63): "No target.", "Target is
//     friendly." (a harmful spell on a friend, the caster too), "Target is
//     not friendly." (a heal on a creature), "Out of range.", "Not enough
//     power.";
//   - a cast sent during another's cast time or within 0.4 s of its start: nothing at all;
//   - a cast sent into its own recovery, its cast time over: the red line
//     "Recovery time for that ability has not been met. (34 seconds remaining)"
//     (the live game's words, filmed twice with no time in them; the time left
//     added for Heirloom petitions 2763/2764: recoveryLeftWords) and the player's own 0x00B1 at itself, cast 0, the lockout cloud 0x9EC7854A,
//     at most one about every 1.25 s (recoveryAnswerLocked).
//
// What a spell does comes from its line (spelltext.go); a line this cannot
// read lands as nothing, the cast itself (power, lockout, animation) as any
// other.

// castLand is how long after its cast time a spell lands: half a second, as the
// original game's players remember it (petition 2184: "2 cast, the 0.5 delay for dmg
// to land"; 1.4 s before, a reading of another server's captures).
const castLand = 500 * time.Millisecond

// castBusy is the minimum between accepted player cast starts. It runs
// alongside the cast time and each ability's own lockout.
const castBusy = 400 * time.Millisecond

// castLockoutExtra is what a lockout adds to the cast time and the recast: none,
// the ability ready again at cast time + recast (petition 2184: "5s total for it to
// ungrey"; 300 ms before, a reading of another server's captures).
const castLockoutExtra = 0

// castLockoutLeast is the shortest lockout a cast's 0x00CD tells: the cast's
// busy time (castBusy), in which no other cast starts anyway. A spell of no
// cast time and no recast (the rogue's Agony, Halting Strike, Wounding) was
// told a lockout of 0 from petition 2184's castLockoutExtra of 0, and CLIENT
// greys no button for that (petition 2197: "Agony rogue spell no
// longer darkens spell icon to indicate it being cast. should darken"); 300 ms
// before, the extra.
const castLockoutLeast = castBusy

// castLockoutOf is the lockout a player's cast of the spell begins (0x00CD's,
// and its recovery): its cast time and recast, an art's at least the arts'
// cooldown (artCooldown, balance.go: no art is taken before it), and never less
// than castLockoutLeast.
func castLockoutOf(spell *CastSpell, artCooldown time.Duration) time.Duration {
	lockout := spell.CastTime + spell.Recast + castLockoutExtra
	if isArt(spell) && !isTaunt(spell) {
		lockout = max(lockout, artCooldown)
	}
	return max(lockout, castLockoutLeast)
}

// effectTick is a "per tic" effect's tick: six seconds, so the lists' 24 s
// heals tick four times ("63 x4").
const effectTick = 6 * time.Second

// tickDuration is how long a per-tick effect lasts when its line gives no
// duration ("Group, Increase HP per tic by 76 ; Increase 10% based on CHA"):
// the lists' usual, Minor Healing's, Healing's and Light Healing's 24 s. A
// guess for the lines that leave it out.
const tickDuration = 24 * time.Second

// speedBuff is what a movement buff makes of the run speed: the reference server's 8.83
// became 11.48 under Spirit of the Wolf.
const speedBuff = 1.3

// RunSpeed is a player's run speed with nothing on it: what the reference server's dump
// and its 0x00F8 carry in every capture (0x410D5555, 8.833333), and CLIENT's
// own m_speed before a dump. 1.3 times it is 0x4137BBBB, Spirit of the Wolf's
// 0x00F8 there to the bit. It was 20 until 2026-10-23 (since the first
// import), so a PS2 here ran 2.3 times the reference server's speed; the Rust client
// kept its own 8.83 and took no speed from a server, which is why a speed
// buff did nothing in it. It takes them now.
var RunSpeed = math.Float32frombits(0x410D5555)

// The refusals' words, as the reference server's.
const (
	castNoTarget    = "No target."
	castFriendly    = "Target is friendly."
	castNotFriendly = "Target is not friendly."
	castOutOfRange  = "Out of range."
	castNoPower     = "Not enough power."
	// a cast at a creature just killed, its name still in the target box:
	// the live game's red line (a 2012 tape, twice; board 759)
	castDeadTarget = "You can't cast abilities on dead creatures."
	// a pet's spell with no pet: CLIENT's own word for it (1021), which it
	// shows itself for a pet command with none
	castNoPet = "You do not have a pet."
)

var castRefusalRGB = [3]byte{255, 63, 63}

// A cast into its own recovery: the live game's red line, as filmed twice
// (2012 and an EQOA: Forever tape: "...has not been met." and nothing after
// it, so no time left), and, as the reference server answered four spells
// spammed (lane-spellfx24, 2026-10-30: Rockskin, Minor Healing, Roar and
// Focus), the player's own
// CastingCombat at itself, cast 0, the lockout cloud (SPELLFX.CSF's effect
// 216: a puff of dust at the feet with a sound), sent as a cast is, so those
// around see it too (an alchemist spamming beside the recorder was seen so).
// A send in the cast time itself got nothing; after it, the reference server answered at
// most one about every 1.25 s (1.03-1.40 s apart, mostly 1.25, to sends 0.25 s
// apart) and dropped the rest: recoveryAnswerGap.
const (
	castRecoveryWords        = "Recovery time for that ability has not been met."
	fxLockoutCloud    uint32 = 0x9EC7854A
	recoveryAnswerGap        = 1200 * time.Millisecond
)

// recoveryAnswerLocked answers a cast sent into its own recovery (left of it
// to go), unless one was answered less than recoveryAnswerGap ago.
func (w *World) recoveryAnswerLocked(sess *session.Session, p *Player, spell *CastSpell, left time.Duration, now time.Time) {
	if !p.recoveryAnswered.IsZero() && now.Sub(p.recoveryAnswered) < recoveryAnswerGap {
		log.Printf("Cast: %s casts %q, locked out for %v: not answered (%v after the last answer)", p.Name, spell.Name,
			left.Round(time.Millisecond), now.Sub(p.recoveryAnswered).Round(time.Millisecond))
		return
	}
	p.recoveryAnswered = now
	text := castRecoveryWords + " (" + recoveryLeftWords(left) + ")"
	log.Printf("Cast: %s casts %q, locked out for %v: %q", p.Name, spell.Name, left.Round(time.Millisecond), text)
	w.sendColoredLocked(sess, text, castRefusalRGB)
	w.broadcastCastLocked(p, p.ServerID, 0, fxLockoutCloud)
}

// recoveryLeftWords is the time left of a recovery as the red line adds it (Heirloom
// petitions 2763/2764: "it should show how much time is remaining ... (34 secs)", "i
// think it was spelled out 'seconds remaining'"): whole seconds rounded up, minutes and
// seconds from a minute on ("34 seconds remaining", "2 minutes 5 seconds remaining").
func recoveryLeftWords(left time.Duration) string {
	secs := int((left + time.Second - 1) / time.Second)
	if secs < 1 {
		secs = 1
	}
	unit := func(n int, one string) string {
		if n == 1 {
			return "1 " + one
		}
		return fmt.Sprintf("%d %ss", n, one)
	}
	if secs < 60 {
		return unit(secs, "second") + " remaining"
	}
	m, s := secs/60, secs%60
	if s == 0 {
		return unit(m, "minute") + " remaining"
	}
	return unit(m, "minute") + " " + unit(s, "second") + " remaining"
}

// The visuals the reference server's recorded casts named, as the stand-ins for spells
// with none recorded: a heal's (Minor Healing's and Healing's), a strike's
// (Fiery Burst's) and a buff's (Rockskin's).
const (
	fxHeal   uint32 = 0xC2B700FA
	fxDamage uint32 = 0xE78024D9
	fxBuff   uint32 = 0x1DAEB5B6
)

// CastSpell is a spell as the caster has it: its ability record's fields,
// its line read, its visual.
type CastSpell struct {
	SpellID      int
	DisplayIndex int    // its place in the book: 0x00CD names it
	Level        int    // the ability's level (abilitylvl): a summoned pet's (pet.go)
	Scope        int    // VIAbility's: 0 self, 1 target, 2 group, 3 pet, 4 corpse
	Name         string // the effect's name on channel 0x43
	Icon         uint32 // the ability's front icon: the effect's icon
	CastTime     time.Duration
	Recast       time.Duration
	PowerCost    int
	Range        float32
	Def          SpellDef
	FX           uint32    // 0x00B1's visual; 0 for the stand-in of its kind
	Area         SpellArea // what it lands on beside its target (area.go)
	// MercSplash: a merc's Master Class hit with an area round its target
	// (the Sorcerer's Furies, Blade Dance), which a merc casts at its target
	// and whose splash lands only on what already fights its team (merc
	// casting's mercSplashLocked: it pulls nothing), where any other harmful
	// area spell is one a merc never casts (mercSkips)
	MercSplash bool
	// HandsBack is the handlers' switch of hands for the cast having taken
	// up a ranged weapon in place of the hands it took off
	// (the balance's simulated switch, balancesim.go): a self cast's landing gives them back, the
	// bow borrowed for it (handsBackLocked; a cast at a creature gives back
	// a switch's hands by its reach, marked or not)
	HandsBack bool
	// Travel is where an item's cast sends its caster as it lands (the Rock
	// of Freeport, handlers/rockfreeport.go), nil for a spell: the caster
	// alone, handed to the travel hook as a gate's traveller is (gates.go),
	// and nothing else lands. It is no ability of the book, so it has no
	// lockout and no 0x00CD; while one is on its way, begun and not landed,
	// another is let go unanswered (StartCast).
	Travel *GateSpot
	// Familiar is the familiar an item's cast calls as it lands (familiar.go),
	// nil for a spell: its caster's, and nothing else lands; no ability of the
	// book, as Travel's
	Familiar *FamiliarDef
	// ItemCast: an item's Use casts it (handlers/itemspell.go: table itemspell, the
	// Rune of Defilement's; a potion's: potion.go), its spell's own landing in every
	// other way; no ability of the book, as Travel's: no lockout and no 0x00CD
	ItemCast bool
	// NoAmmo is the kind of ammunition a bow's or a crossbow's attack art
	// shoots (ArtAmmo, ammo.go) when its caster's pack holds none of it: the
	// cast is refused. 0 for every other. The handlers', which read the pack
	// (handlers/cast.go)
	NoAmmo int
	// RecastGroup is the spell's recast group, "" for none, and GroupMates
	// the spells of it with their places in the caster's book (recastgroup.go):
	// the handlers' (handlers/cast.go), from table spellrecastgroup
	RecastGroup string
	GroupMates  []GroupMate
	// resist is the resist that cuts a templated NPC's spell's hit on a
	// player, by its element (classtemplate.go); a player's spell has none
	resist Stat
	// unresistable is a templated NPC's spell no resist cuts: its line says so
	// (the Earth Primeval's "huge unresistable nuke")
	unresistable bool
	// duel is set when a duel aimed the cast at its caster's opponent or the
	// opponent's pet (duelSpellTargetLocked): its landing is the duel's
	// alone (duelLandLocked)
	duel bool
	// figures is whose its figures are to a client that colours its numbers
	// (numbertags.go): its caster's spell, or a proc's, a pet's, a gift's
	figures castFigures
}

// SpellOf is an ability record as the World casts it: handlers' castSpell
// for a player's book (displayIndex its place there), a templated NPC's
// (classtemplate.go) with none. The record gives cast time and recast in
// seconds (Minor Healing's 2 and 1 are a 3000 ms lockout), the
// front icon the effects channel shows, the range as writeAbilityRecord
// sends it; its line is read with its name, which says what an illusion is
// (illusion.go) and gives a line where the database has none, and its area
// as the line reads (area.go: a spellarea row goes over it, With).
func SpellOf(sp *database.SpellPatternRecord, displayIndex int, line string, fx uint32) CastSpell {
	return SpellOfRow(sp, displayIndex, line, "", fx)
}

// SpellOfRow is SpellOf with the spell's workbook effects (spelleffect.effects,
// JSON; "" for none), which when there are any are what it does
// (SpellDefFrom, spelljson.go).
func SpellOfRow(sp *database.SpellPatternRecord, displayIndex int, line, effects string, fx uint32) CastSpell {
	def := SpellDefFrom(sp.SpellName, line, sp.SpellDesc, effects)
	return CastSpell{
		SpellID:      sp.SpellID,
		DisplayIndex: displayIndex,
		Level:        sp.AbilityLvl,
		Scope:        sp.Scope,
		Name:         sp.SpellName,
		Icon:         uint32(sp.Icon),
		CastTime:     time.Duration(sp.CastTime) * time.Second,
		Recast:       time.Duration(sp.Recast) * time.Second,
		PowerCost:    sp.Power,
		Range:        math.Float32frombits(sp.RangeBits()),
		Def:          def,
		FX:           fx,
		Area:         ReadSpellArea(sp.SpellName, line, def),
		unresistable: strings.Contains(strings.ToLower(line), "unresistable"),
	}
}

// visual is the spell's 0x00B1 visual.
func (s *CastSpell) visual() uint32 {
	if s.FX != 0 {
		return s.FX
	}
	fx, _ := StandInVisual(s.Def)
	return fx
}

// StandInVisual is the visual a spell with none of its own plays, by what it
// does, and its kind: a heal's ("heal"), a harmful spell's ("damage"),
// anything else a buff's ("buff").
func StandInVisual(d SpellDef) (uint32, string) {
	for _, e := range d.Effects {
		if (e.Kind == EffectHP || e.Kind == EffectHPTick) && e.Amount > 0 && !e.Self {
			return fxHeal, "heal"
		}
	}
	if d.Harmful {
		return fxDamage, "damage"
	}
	return fxBuff, "buff"
}

// StandInVisuals are the stand-ins by kind.
func StandInVisuals() map[string]uint32 {
	return map[string]uint32{"heal": fxHeal, "damage": fxDamage, "buff": fxBuff}
}

// castState is one cast, from its start to its landing.
type castState struct {
	spell   CastSpell
	caster  EntityID
	targets []EntityID
	others  []EntityID // an area spell's others (area.go)
	// from is a totem whose pulse this is (totem.go): its area's centre and
	// the place its sight is looked at from, its caster its owner
	from           *NPC
	ends           time.Time // earliest next cast start
	lands          time.Time
	castEnds       time.Time // the cast time itself over
	heroicProcUsed *bool
	// bearerProc: a pet's or merc's proc, cast as its owner; its resists are
	// not told the owner, who cast nothing (Heirloom petition 4856: a merc
	// Shadow Knight's Shroud of Death proc's "resisted" on its owner's bard)
	bearerProc bool
	// heals: the spell heals its target, though this area's share of it has no
	// heal of its own but a HoT stat (Divinity's group: heroicmarks.go)
	heals        bool
	playerAction bool // a player's accepted spell or art
	// hatePet is the pet that casts it on its owner, 0 none: what lasts of it
	// ticks as the pet's hate (hothate.go)
	hatePet EntityID
}

// castLockout is one ability's lockout: 0x00CD again when it is over.
type castLockout struct {
	spellID      int
	displayIndex int
	until        time.Time
}

// ActiveEffect is a spell's effect on a player or creature, from its landing
// for its duration.
type ActiveEffect struct {
	SpellID   int
	Name      string
	Icon      uint32
	Caster    EntityID
	Until     time.Time
	NextTick  time.Time
	HPTick    int // each tick, signed
	PowerTick int
	// TickDrain is whom a damage tick's take goes to (a drain over time:
	// Infernal Bond's "Decrease HP per tic by 240, give to self"), DrainNone
	// for nobody; TickRange the spell's range, for a group's share.
	TickDrain DrainTo
	TickRange float32
	// began is when it landed: a potion's hit "since it began" (potionSystem),
	// whose time need not be its line's (drawnTime). Kept for a potion's alone
	// (buffsave.go), zero for one kept from before
	began time.Time
	// togetherHit and togetherFired are a together proc's one roll for the
	// hit numbered togetherHit (proc.go's procTogether)
	togetherHit   uint64
	togetherFired bool

	// ticking is set while the effect's own tick lands: its hit is no
	// contact for itself (contactNPCLocked), as Caltrops' tick ended its own
	// snare at its landing
	ticking bool
	Mods    StatMods
	Root    bool
	Snare   bool
	Speed   bool
	Invis   bool
	// Proc is a proc's damage (proc.go): what the bearer's melee hits may do
	// more, 0 for none; ProcMax the top of its range.
	Proc, ProcMax int
	// spellLevel is its spell's level (the ability's), for a damage
	// formula's spell_level at its ticks (dmgformula.go)
	spellLevel int
	// ProcScale and ProcScalePct: a proc whose scale is its bearer's
	// (SpellEffect.ScaleBearer) adds that share of the bearer's stat at each
	// proc; ProcCap is the most a proc does, 0 for no cap.
	ProcScale    Stat
	ProcScalePct int
	ProcCap      int
	// ProcUndead: the proc fires on undead creatures alone (Smite Undead's)
	ProcUndead bool
	// MoreProcs are its offensive procs past the first (Proc's), each rolled
	// and resisted on its own (proc.go); nil for a buff of one proc
	MoreProcs []MoreProc
	// WereBase is a were form's full figures, and wereLevel the level its Mods
	// are scaled to (werescale.go); nil for any other effect.
	WereBase  *StatMods
	wereLevel int
	// Form is the body an illusion shows its bearer in (illusion.go), 0 for
	// none; FormSize its scale, 0 for the bearer's own.
	Form     uint32
	FormSize float32
	// Overhead is the icon a client draws over the bearer's head while the
	// effect lasts (npcoverhead.go), 0 none: a form a boss kept (bossform.go).
	Overhead uint32
	// Ticks is how many ticks a heal over time on a player has left
	// (hot.go); 0 for an effect that ticks until it ends (a creature's, a
	// pet's, one kept from before ticks were counted).
	Ticks int
	// HoTSlot is a heal over time's slot (hot.go): only the strongest of a
	// slot ticks
	HoTSlot int
	// atOnce: a heal over time on a player whose first tick is the landing's,
	// at once; its next is the next regular tick however near (hot.go
	// advanceTickLocked). Not kept: a kept effect's tick is a regular one.
	atOnce bool
	// Shield is a damage shield or a defensive proc (dshield.go), nil for
	// none
	Shield *Shield
	// PowerCap is the most the bearer's maximum power is while it lasts,
	// when PowerCapped (powercap.go: the ranger's Eye line, "Set Maximum
	// Power to 0")
	PowerCap    int
	PowerCapped bool
	// Food is a meal's or a drink's rule (consumable.go), nil for every
	// other effect and for one with no foodeffect row
	Food *FoodRule
	// powerBack is its bearer's power as a player's harmful cap on its power
	// landed on it (Harass in a duel or a PvP fight: duelfight.go), given back
	// as it comes off (removeEffectLocked); powerBackSet that there is one
	powerBack    int
	powerBackSet bool
	// duelFoe is the duel opponent that put a harmful effect on a player
	// (duelfight.go), 0 for every other effect: it alone holds and slows a
	// player (SpeedNow), comes off at the duel's end and is never kept over
	// a logout (buffsave.go)
	duelFoe EntityID
	// Pet and duel DoTs keep each damage component and its element for every tick.
	damageTicks []*effectPart
	// npcFoe is the creature whose damage over time it is on a player (a
	// template's debuff whose spell has a damage tick: classtemplate.go), 0 for
	// every other effect: each tick hurts as the creature's spell does
	// (npcTickLocked), at its element's resist (npcResist); never kept over a
	// logout (buffsave.go)
	npcFoe    EntityID
	npcResist Stat
	// npcAtCap is the share of each tick of a creature's damage over time a
	// resist at the cap takes in place of ResistCapShare (0: that), the same
	// proportion below it (a boss's sethp tick, bossmoments.go: the
	// dreadnaught's 650 at no CR, about 80 at the cap); bossDoT is such a tick
	// on a creature, which lands with no hate (bossmoments.go)
	npcAtCap float64
	bossDoT  bool
	// petBound is a pet's buff on its owner that lasts only while the pet is out
	// (TemplateAbility.WhileOut, pet.go petBuffsGoLocked): never kept over a logout
	// (buffsave.go), the pet giving it again
	petBound bool
	// hatePet is the pet whose buff on its owner this is, 0 for every other
	// effect: its heal's ticks are the pet's hate (hothate.go)
	hatePet EntityID
	// pet is the pet whose damage over time it is on a creature (a pet
	// template's AbilityDoT, pettemplate.go; Caster its owner), 0 for every
	// other effect: each tick is one of the pet's hits (petTickLocked)
	pet EntityID
	// npcCaster is the creature whose damage over time it is on the creature
	// it fights (a template's AbilityDoT, creaturedot.go), 0 for every other
	// effect: each tick lands as that fight's hit (npcDoTTickLocked)
	npcCaster EntityID
	// merc is the merc whose damage over time or debuff it is on a creature
	// (merccast.go; Caster the merc too), 0 for every other effect: each tick
	// is one of the merc's hits (mercTickLocked)
	merc EntityID
	// Line and Rank are a beneficial spell's line and its level on a player
	// (buffline.go): only the best of a line counts; "" for none
	Line string
	Rank int
	// Exclusive is its spell's named set, "" none (exclusive.go)
	Exclusive string
	// Rules are what the workbook's effects say beside their numbers
	// (workbook.go): kept over a logout
	Rules EffectRules
	// parts are what each of its lasting parts puts on, when a hit, its
	// bearer's cast or its own action may end some and not the others
	// (parts.go): kept over a logout; nil for one that ends whole
	parts []*effectPart
	// ProcSpells are its procs that cast more than a hit (workbookmore.go)
	ProcSpells []ProcSpell
	// figures is whose its ticks' figures are (numbertags.go): its cast's
	figures castFigures
	// Stacks is a count the buff window draws on its icon (BuffWindowLine.Stacks):
	// a Sky Twin's hardening (skytwinsshow.go); 0 for every other effect
	Stacks int
}

// StatMods is what effects add to a player's stats (kept over a logout as
// JSON, the stats it changes only).
type StatMods struct {
	Str      int `json:",omitempty"`
	Sta      int `json:",omitempty"`
	Agi      int `json:",omitempty"`
	Dex      int `json:",omitempty"`
	Wis      int `json:",omitempty"`
	Int      int `json:",omitempty"`
	Cha      int `json:",omitempty"`
	AC       int `json:",omitempty"`
	MaxHP    int `json:",omitempty"`
	MaxPower int `json:",omitempty"`
	FR       int `json:",omitempty"`
	CR       int `json:",omitempty"`
	PR       int `json:",omitempty"`
	DR       int `json:",omitempty"`
	LR       int `json:",omitempty"`
	AR       int `json:",omitempty"`
	// HoT and PoT are added to the six-second regen (regen.go): food and
	// drink's (consumable.go)
	HoT int `json:",omitempty"`
	PoT int `json:",omitempty"`
	// Melee is added to every melee hit the bearer lands (offence.go's
	// playerMeleeHit): Frenzy's damage per hit (vampire.go)
	Melee int `json:",omitempty"`
	// the workbook's melee resists (a creature's debuff of each: negative),
	// hit point factor and off and def mods (workbookmore.go)
	Pierce   int `json:",omitempty"`
	Blunt    int `json:",omitempty"`
	Slash    int `json:",omitempty"`
	HPFactor int `json:",omitempty"`
	OffMod   int `json:",omitempty"`
	DefMod   int `json:",omitempty"`
}

func (m *StatMods) add(st Stat, n int) {
	switch st {
	case StatStr:
		m.Str += n
	case StatSta:
		m.Sta += n
	case StatAgi:
		m.Agi += n
	case StatDex:
		m.Dex += n
	case StatWis:
		m.Wis += n
	case StatInt:
		m.Int += n
	case StatCha:
		m.Cha += n
	case StatAC:
		m.AC += n
	case StatMaxHP:
		m.MaxHP += n
	case StatMaxPower:
		m.MaxPower += n
	case StatFR:
		m.FR += n
	case StatCR:
		m.CR += n
	case StatPR:
		m.PR += n
	case StatDR:
		m.DR += n
	case StatLR:
		m.LR += n
	case StatAR:
		m.AR += n
	case StatMelee:
		m.Melee += n
	case StatHoT:
		m.HoT += n
	case StatPoT:
		m.PoT += n
	case StatPierce, StatRanged: // the workbook's "ranged" was pierce (its known issues)
		m.Pierce += n
	case StatBlunt:
		m.Blunt += n
	case StatSlash:
		m.Slash += n
	case StatHPFactor:
		m.HPFactor += n
	case StatOffMod:
		m.OffMod += n
	case StatDefMod:
		m.DefMod += n
	}
}

// get is m's change of st (StatRanged is Pierce's, as add has it).
func (m StatMods) get(st Stat) int {
	switch st {
	case StatStr:
		return m.Str
	case StatSta:
		return m.Sta
	case StatAgi:
		return m.Agi
	case StatDex:
		return m.Dex
	case StatWis:
		return m.Wis
	case StatInt:
		return m.Int
	case StatCha:
		return m.Cha
	case StatAC:
		return m.AC
	case StatMaxHP:
		return m.MaxHP
	case StatMaxPower:
		return m.MaxPower
	case StatFR:
		return m.FR
	case StatCR:
		return m.CR
	case StatPR:
		return m.PR
	case StatDR:
		return m.DR
	case StatLR:
		return m.LR
	case StatAR:
		return m.AR
	case StatMelee:
		return m.Melee
	case StatHoT:
		return m.HoT
	case StatPoT:
		return m.PoT
	case StatPierce, StatRanged:
		return m.Pierce
	case StatBlunt:
		return m.Blunt
	case StatSlash:
		return m.Slash
	case StatHPFactor:
		return m.HPFactor
	case StatOffMod:
		return m.OffMod
	case StatDefMod:
		return m.DefMod
	}
	return 0
}

// take takes o's changes back off m (an effect's parts that end apart:
// parts.go's takeOff).
func (m *StatMods) take(o StatMods) {
	m.Str -= o.Str
	m.Sta -= o.Sta
	m.Agi -= o.Agi
	m.Dex -= o.Dex
	m.Wis -= o.Wis
	m.Int -= o.Int
	m.Cha -= o.Cha
	m.AC -= o.AC
	m.MaxHP -= o.MaxHP
	m.MaxPower -= o.MaxPower
	m.FR -= o.FR
	m.CR -= o.CR
	m.PR -= o.PR
	m.DR -= o.DR
	m.LR -= o.LR
	m.AR -= o.AR
	m.HoT -= o.HoT
	m.PoT -= o.PoT
	m.Melee -= o.Melee
	m.Pierce -= o.Pierce
	m.Blunt -= o.Blunt
	m.Slash -= o.Slash
	m.HPFactor -= o.HPFactor
	m.OffMod -= o.OffMod
	m.DefMod -= o.DefMod
}

func (m *StatMods) sum(o StatMods) {
	m.Str += o.Str
	m.Sta += o.Sta
	m.Agi += o.Agi
	m.Dex += o.Dex
	m.Wis += o.Wis
	m.Int += o.Int
	m.Cha += o.Cha
	m.AC += o.AC
	m.MaxHP += o.MaxHP
	m.MaxPower += o.MaxPower
	m.FR += o.FR
	m.CR += o.CR
	m.PR += o.PR
	m.DR += o.DR
	m.LR += o.LR
	m.AR += o.AR
	m.HoT += o.HoT
	m.PoT += o.PoT
	m.Melee += o.Melee
	m.Pierce += o.Pierce
	m.Blunt += o.Blunt
	m.Slash += o.Slash
	m.HPFactor += o.HPFactor
	m.OffMod += o.OffMod
	m.DefMod += o.DefMod
}

// StatNow is a stat as the client sees it: the player's own, plus effects,
// STR to CHA within its cap, the level's and what its masteries raise it by
// (mastery.go); a resist with its WIS's share (gear.go's wisResist) of the
// WIS it has now.
func (p *Player) StatNow(st Stat) int {
	m := &p.Mods
	if st >= StatStr && st <= StatCha {
		if n, ok := p.statPin(st); ok { // hpcap.go: held whatever else adds
			return n
		}
	}
	if p.GMTankProfile != 0 {
		agi, ac, resist := TankProfileStats(p.GMTankProfile)
		switch {
		case st == StatAgi && agi != 0:
			return agi
		case st == StatAC && ac != 0:
			return ac
		case st >= StatFR && st <= StatAR && resist != 0:
			return resist
		}
	}
	switch st {
	case StatStr:
		return p.capStat(StatStr, p.Str+m.Str)
	case StatSta:
		return p.capStat(StatSta, p.Sta+m.Sta)
	case StatAgi:
		return p.capStat(StatAgi, p.Agi+m.Agi)
	case StatDex:
		return p.capStat(StatDex, p.Dex+m.Dex)
	case StatWis:
		return p.capStat(StatWis, p.Wis+m.Wis)
	case StatInt:
		return p.capStat(StatInt, p.Int+m.Int)
	case StatCha:
		return p.capStat(StatCha, p.Cha+m.Cha)
	case StatAC:
		return p.AC + m.AC
	case StatMaxHP:
		return p.MaxHPNow()
	case StatMaxPower:
		return p.MaxPowerNow()
	case StatFR:
		return p.FireR + m.FR + p.wisResistNow()
	case StatCR:
		return p.ColdR + m.CR + p.wisResistNow()
	case StatPR:
		return p.PoisonR + m.PR + p.wisResistNow() + p.sporePR
	case StatDR:
		return p.DiseaseR + m.DR + p.wisResistNow()
	case StatLR:
		return p.LightningR + m.LR + p.wisResistNow() - p.sporePR
	case StatAR:
		return p.ArcaneR + m.AR + p.wisResistNow()
	}
	return 0
}

// MaxHPNow is the maximum hit points with effects: what they add, and what
// their stamina adds through the class's formula.
func (p *Player) MaxHPNow() int {
	n := p.MaxHP + p.Mods.MaxHP + p.Mods.HPFactor*p.Level // a hit point factor's (workbookmore.go)
	if sta := p.StatNow(StatSta); sta != p.Sta {
		n += p.maxHPFor(sta) - p.maxHPFor(p.Sta)
	}
	if top, ok := p.hpCap(); ok { // hpcap.go
		n = min(n, top)
	}
	return max(n, 1)
}

// MaxPowerNow is the maximum power with effects, as MaxHPNow, and at most
// the lowest ceiling an effect puts on it (powercap.go).
func (p *Player) MaxPowerNow() int {
	n := p.MaxPower + p.Mods.MaxPower
	m := p.Mods
	if _, pinned := p.statPin(StatNone); pinned || m.Str|m.Sta|m.Agi|m.Dex|m.Wis|m.Int|m.Cha != 0 {
		n += CalculateMaxPower(p.Level, p.Class, p.StatNow(StatStr), p.StatNow(StatSta), p.StatNow(StatAgi), p.StatNow(StatDex),
			p.StatNow(StatWis), p.StatNow(StatInt), p.StatNow(StatCha)) -
			CalculateMaxPower(p.Level, p.Class, p.Str, p.Sta, p.Agi, p.Dex, p.Wis, p.Int, p.Cha)
	}
	if top, ok := p.powerCap(); ok {
		n = min(n, top)
	}
	return max(n, 0)
}

// Invisible is whether an effect hides the player (entity state byte 154,
// which the reference server's Camouflage set on the caster's own channel).
func (p *Player) Invisible() bool {
	if p.GMHidden {
		return true
	}
	for _, e := range p.Effects {
		if e.Invis {
			return true
		}
	}
	return false
}

// The movement rate, as the players' own formula thread gives it
// (eqoa.forumotion.com t279 "Calculations", 2010): "Normal running = movement
// rate of 20, Spirit of the Wolf = movement rate of 100 ... various movement
// cms will increase the basic movement rate of 20, but only SoW gives 100.
// 100 is the maximum the move-rate can be." It names no speed, so 20 is the
// run speed (the reference server's 8.833333) and 100 the reference server's measured Spirit of the
// Wolf, speedBuff times it, linear between (the user's choice, 2026-10-25;
// read literally, 100 would run five times as fast).
const (
	moveRateBase = 20
	moveRateMax  = 100
)

// MoveRate is the player's movement rate now: 20 and what movement masteries
// add (MoveRateBonus: the masteries bought, cmbuy.go), 100 under a movement buff,
// never more than 100, so speed buffs and masteries never stack past it.
func (p *Player) MoveRate() int {
	r := moveRateBase + p.MoveRateBonus
	if p.seaSpeed { // a sea folk race in water (seaspeed.go)
		r = moveRateMax
	}
	for _, e := range p.Effects {
		if e.Speed {
			r = moveRateMax
		}
	}
	return min(r, moveRateMax)
}

// SpeedNow is the run speed with effects (0x00F8): the movement rate as a
// speed, 20 the run speed and 100 Spirit of the Wolf's to the bit.
func (p *Player) SpeedNow() float32 {
	if p.Frozen {
		return 0 // a GM's freeze (gmchannel.go)
	}
	if p.tourRide != nil {
		return 0 // aboard a tour (npctour.go): it walks nowhere
	}
	slow := float32(1)
	for _, e := range p.Effects {
		// a hold: a duel opponent's (duelfight.go), or one of the player's
		// own or a friend's cast puts on it (the druid's Spirit Form, the
		// paladin's barriers: the user, 2026-11-01, "yes hold the tree form");
		// no other harm lands on a player (classtemplate.go puts nothing
		// lasting on one). Told as a run speed of 0 (0x00F8), as a duel's
		// hold is, and the run speed again at its end
		if e.Root {
			return 0
		}
		if e.duelFoe != 0 && e.Snare { // a duel opponent's slow
			slow = duelSnare
		}
	}
	if p.gukEffects != nil {
		slow *= p.gukSpeed()
	}
	if p.buggupMud != 0 {
		// Mud uses the client walker's walk speed (3) in place of its base run speed.
		slow *= 3 / RunSpeed
	}
	slow *= p.slowFactor()                 // a buff's own slow (workbook.go)
	worn := float32(p.Gear.SpeedPct / 100) // the worn items' own speed, beside the rest (itemspeed.go)
	switch r := p.MoveRate(); {
	case r <= moveRateBase:
		if worn == 0 {
			return p.Speed * slow
		}
		return p.Speed * (1 + worn) * slow
	case r >= moveRateMax:
		if worn == 0 {
			return p.Speed * speedBuff * p.sowFactor() * slow // a speed of its own past the buff's (hpcap.go)
		}
		return p.Speed * (speedBuff*p.sowFactor() + worn) * slow
	default:
		f := 1 + (speedBuff-1)*float64(r-moveRateBase)/float64(moveRateMax-moveRateBase)
		return p.Speed * (float32(f) + worn) * slow
	}
}

// GateFunc is the hook that sends a player home (Return Home's landing):
// handlers' teleport to where a login starts.
type GateFunc func(sess *session.Session, p *Player)

// OnGate sets the gate hook.
func (w *World) OnGate(fn GateFunc) {
	w.mu.Lock()
	w.onGate = fn
	w.mu.Unlock()
}

// StartCast is the server's half of a 0x0032: the cast checked, then begun
// as the reference server begins one, or refused with its line, or let go unanswered
// (another cast on, the ability locked out). It reports whether it began.
func (w *World) StartCast(sess *session.Session, spell CastSpell, targetObjectID uint32, now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || p.IsDead() {
		return false
	}
	if content.FeatureSpellLocked(p.CharServerID, int64(spell.SpellID)) {
		// a locked pack's were or vampire ability (contentfeature.go): nothing spent
		log.Printf("Cast: %s casts %q, whose content pack is locked: refused", p.Name, spell.Name)
		w.sendColoredLocked(sess, featureCastLine, castRefusalRGB)
		return false
	}
	TotemRecast(p, &spell) // a totem's recast mastery (totem.go)
	switch wait, until := p.castWaitFor(&spell, now); wait {
	case castDuring:
		log.Printf("Cast: %s casts %q before the next cast is ready: not answered", p.Name, spell.Name)
		return false
	case castLocked:
		w.recoveryAnswerLocked(sess, p, &spell, until.Sub(now), now)
		return false
	case castCooling:
		log.Printf("Cast: %s uses %q %v before the arts' cooldown ends: not answered", p.Name, spell.Name, p.artReady.Sub(now).Round(time.Millisecond))
		return false
	}
	if spell.Travel != nil && w.travelOnItsWayLocked(p) {
		log.Printf("Cast: %s uses %q while a travel of its own is on its way: not answered", p.Name, spell.Name)
		return false
	}
	if why := w.reliveCastRefusalLocked(p, &spell); why != "" {
		// a Relive's: no power spent, no lockout (marks.go)
		log.Printf("Cast: %s casts %q while reliving at %d: refused", p.Name, spell.Name, p.Level)
		w.sendColoredLocked(sess, why, castRefusalRGB)
		return false
	}
	reliveScaleSpell(p, &spell) // above the Relive level: its figures scaled down to it (relivescale.go)
	targets, refusal, fizzle := w.castRefusalLocked(sess, p, &spell, targetObjectID, now, true)
	if refusal == MoogieOutmatched {
		// a harmful spell at Mr. Moogie: the first warned, one within MoogieAgainWindow after it
		// begins (petition 3331; moogie.go)
		if m := w.moogieSparedAmongLocked(p.ServerID, targets, now); m != nil && w.moogieAttackLocked(p, m, now) {
			targets, refusal, fizzle = w.castRefusalLocked(sess, p, &spell, targetObjectID, now, true)
		}
	}
	if refusal != "" {
		log.Printf("Cast: %s casts %q on %#x: %s", p.Name, spell.Name, targetObjectID, refusal)
		if fizzle {
			target := p.ServerID
			if len(targets) > 0 {
				target = targets[0]
			}
			w.broadcastCastLocked(p, target, charmFizzle, spell.visual())
		}
		w.sendColoredLocked(sess, refusal, castRefusalRGB)
		return false
	}

	p.Power -= spell.PowerCost
	p.StatsDirty = true
	// a taunt lands at once, then holds every ability tauntLockout (taunt.go); else the arts' cooldown
	// after an art, the cast's busy time and its landing (castLand); an animated art's visual with a
	// fxland row lands at its hit, nothing else cast before it, an art's cooldown run to it (fxland.go)
	taunt := isTaunt(&spell)
	var hold time.Duration
	land := castLand
	hit, animated := w.fxLandFor(p, &spell)
	if taunt {
		hold, land = tauntLockout, 0
	} else if animated {
		hold, land = hit, hit
	} else if instantHeal(&spell) {
		land = 0 // a heal of no cast time lands at once (fxland.go instantHeal)
	}
	if isArt(&spell) {
		switch {
		case taunt:
			p.artReady = now.Add(tauntLockout)
		case animated:
			p.artReady = now.Add(max(w.balance.ArtCooldown(p.Level), spell.CastTime+hit))
		default:
			p.artReady = now.Add(w.balance.ArtCooldown(p.Level))
		}
	}
	w.pvpCastBegunLocked(p, &spell, targets, now) // pvp.go: an attack given
	w.breakInvisLocked(p, "a spell cast")         // invis.go
	// no sign of life for an away tag: the client's auto-cast sends the casts a press does (afk.go)
	if spell.Def.Harmful {
		w.foodHostileLocked(p, "a harmful spell")    // consumable.go: a hostile act ends food and drink
		w.breakBoardWolfLocked(p, "a harmful spell") // boardwolf.go
		for _, id := range targets {
			if w.NPCs[id] != nil {
				w.seenThroughLocked(p, "a harmful spell") // racefaction.go
				break
			}
		}
	}
	w.dispelOnCastLocked(p, spell.Def.Harmful) // workbook.go: what ends at a cast (a run speed only at a harmful one)
	lockout := castLockoutOf(&spell, w.balance.ArtCooldown(p.Level))
	if spell.Travel == nil && spell.Familiar == nil && !spell.ItemCast { // an item's travel, familiar or cast is no ability: nothing to lock out
		p.Lockouts = append(p.Lockouts, castLockout{spellID: spell.SpellID, displayIndex: spell.DisplayIndex, until: now.Add(lockout)})
		w.lockRecastGroupLocked(sess, p, &spell, now, now.Add(lockout)) // recastgroup.go: its group's spells too
	}
	busy := max(castBusy, spell.CastTime+hold)
	cs := &castState{spell: spell, caster: p.ServerID, targets: targets, ends: now.Add(busy), lands: now.Add(spell.CastTime + land),
		castEnds: now.Add(spell.CastTime), playerAction: !spell.ItemCast}
	w.areaStartLocked(p, cs, now) // area.go: an area spell's others
	p.Casting = cs
	w.endFoodOnCastLocked(p) // consumable.go: a meal or drink a cast ends
	w.casts = append(w.casts, cs)

	if spell.Travel == nil && spell.Familiar == nil && !spell.ItemCast {
		sendCooldown(sess, spell.DisplayIndex, lockout)
	}
	target := p.ServerID
	if len(targets) > 0 {
		target = targets[0]
	}
	fx := p.castVisual(&spell)
	impact := w.spellImpactLocked(p.ServerID, target, cs.spell.Area.Centre, fx)
	w.broadcastCastVisualLocked(p, target, spell.CastTime, fx, impact, cs.others...)
	log.Printf("Cast: %s begins %q (spell %d) on %#x: %v cast, %d power (%d left), lands in %v",
		p.Name, spell.Name, spell.SpellID, targetObjectID, spell.CastTime, spell.PowerCost, p.Power, spell.CastTime+land)
	return true
}

// TravelBusy reports whether a travel cast (CastSpell.Travel) the session's
// player began now would be let go before its checks: dead or gone, within
// another cast's time, or a travel of its own on its way. Its handler asks
// first, so a quick slot pressed over and over looks for no place
// (handlers/rockfreeport.go: Dabrish is found by a walk over every NPC).
func (w *World) TravelBusy(sess *session.Session, now time.Time) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || p.IsDead() {
		return true
	}
	if p.castBusyAt(now) {
		return true
	}
	return w.travelOnItsWayLocked(p)
}

// travelOnItsWayLocked reports a travel cast of the player's (CastSpell.Travel)
// begun and not yet landed. Must be called with the lock held.
func (w *World) travelOnItsWayLocked(p *Player) bool {
	for _, cs := range w.casts {
		if cs.caster == p.ServerID && cs.spell.Travel != nil {
			return true
		}
	}
	return false
}

// castWait is what StartCast does with a cast before its checks.
type castWait int

const (
	castGoes    castWait = iota // on to its checks (castRefusalLocked)
	castDuring                  // within another cast: not answered
	castLocked                  // the ability locked out: its recovery's answer
	castCooling                 // an art within the arts' cooldown: not answered
)

// The 400 ms minimum starts with the cast. Taunt and animation holds are
// separate and must not extend this minimum when a spell lands early.
func (cs *castState) minimumEnd() time.Time {
	start := cs.castEnds.Add(-cs.spell.CastTime)
	return start.Add(castBusy)
}

func (p *Player) castBusyAt(now time.Time) bool {
	return now.Before(p.castHoldUntil) || p.Casting != nil && now.Before(p.Casting.ends)
}

// castWaitFor is what StartCast does with the player's cast before its
// checks, and when the ability's lockout ends for one locked out.
func (p *Player) castWaitFor(spell *CastSpell, now time.Time) (castWait, time.Time) {
	// Once its cast time ends the same ability gets its recovery answer.
	// Other presses during the cast stay silent.
	floor := p.castHoldUntil
	if cs := p.Casting; cs != nil && now.Before(cs.ends) {
		if cs.spell.SpellID != spell.SpellID || now.Before(cs.castEnds) {
			return castDuring, time.Time{}
		}
		floor = cs.minimumEnd()
	}
	for _, l := range p.Lockouts {
		if l.spellID == spell.SpellID && now.Before(l.until) {
			return castLocked, l.until
		}
	}
	// Also covers casts without an ability lockout, including item casts.
	if now.Before(floor) {
		return castDuring, time.Time{}
	}
	if isArt(spell) && now.Before(p.artReady) { // the arts' global cooldown (balance.go)
		return castCooling, time.Time{}
	}
	return castGoes, time.Time{}
}

// castRefusalLocked is a cast's checks after its waits, in StartCast's
// order: whom it lands on, or the line refusing it and whether it fizzles.
// With hands false its required equipment is left out (CastWantsHands).
// Must be called with the lock held.
func (w *World) castRefusalLocked(sess *session.Session, p *Player, spell *CastSpell, targetObjectID uint32, now time.Time,
	hands bool) (targets []EntityID, refusal string, fizzle bool) {
	// Bat Form and Mist Form cast no ability but the vampires' own (vampireforms.go)
	if refusal = p.vampireFormRefusal(spell, now); refusal != "" {
		return nil, refusal, false
	}
	// a charm while a pet is out is refused before anything is looked at,
	// whatever is targeted (charm.go)
	refusal = w.charmPetRefusalLocked(p, spell)
	if refusal == "" {
		targets, refusal = w.castTargetsLocked(sess, p, spell, targetObjectID)
	}
	if refusal == "" {
		refusal = w.werePowerRefusalLocked(p, spell, targets) // werepower.go: an illusion of stats under a were's power
	}
	if refusal == "" && spell.Def.Harmful && w.moogieSparedAmongLocked(p.ServerID, targets, now) != nil {
		refusal = MoogieOutmatched // Mr. Moogie, not yet consented to: StartCast's first warns (moogie.go)
	}
	if refusal == "" && spell.Def.Harmful {
		refusal = w.waterRefusalLocked(p, targets) // water.go
	}
	if refusal == "" && spell.Def.undeadOnly() {
		refusal, fizzle = w.undeadStartLocked(targets) // undead.go
	}
	if refusal == "" && spell.Def.TargetKind != "" {
		refusal, fizzle = w.targetKindStartLocked(&spell.Def, targets) // workbookmore.go
	}
	if refusal == "" && hands && spell.Def.ReqEquip != "" {
		refusal = equipRefusal(p, spell.Def.ReqEquip, spell.Name) // workbookmore.go
	}
	if refusal == "" && hands && spell.NoAmmo != 0 {
		refusal = ammoRefusalLine(spell.NoAmmo, spell.Name) // ammo.go
	}
	if refusal == "" && spell.Def.Backstab {
		refusal = w.backstabRefusalLocked(p, targets) // backstab.go
	}
	if refusal == "" && spell.Def.Harmful {
		for _, id := range targets {
			if w.playerWalledOffLocked(p, w.NPCs[id], "cast of "+spell.Name) {
				refusal = castNotSeen // a quest wall between (questwallfight.go, petition 2198)
				break
			}
		}
	}
	if refusal == "" && spell.Def.Charms() {
		refusal = w.charmStartLocked(spell, targets) // charm.go
	}
	if refusal == "" {
		refusal = w.pickStartLocked(spell, targets) // workbookmore.go
	}
	if refusal == "" && spell.Def.Resurrects() > 0 {
		refusal, fizzle = w.rezStartLocked(p, spell, targets, now) // resurrect.go
	}
	if refusal == "" {
		refusal = w.gateStartLocked(sess, p, spell) // gates.go
	}
	if refusal == "" && p.Power < spell.PowerCost {
		refusal = castNoPower
	}
	return targets, refusal, fizzle
}

// CastWantsHands reports a cast its required equipment alone would refuse:
// the spell names weapons the player's hands do not hold (the workbook's
// required equipment, workbookmore.go), and nothing else (its target, its
// range, power, the ability's lockout, the arts' cooldown, another cast on)
// would refuse it or let it go. The balance's simulated fights act on it
// (balancesim.go handsFor: a player who switches by hand), and so does a
// player's Auto Weapon Swap (handlers/gearauto.go: one of its own weapon sets
// taken up); otherwise the server never switches a player's hands for a cast
// since 2026-11-15 (handlers/takeoff.go), StartCast refuses it (equipRefusal).
func (w *World) CastWantsHands(sess *session.Session, spell CastSpell, targetObjectID uint32, now time.Time) bool {
	if spell.Def.ReqEquip == "" {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || p.IsDead() || equipFits(p, spell.Def.ReqEquip) {
		return false
	}
	if wait, _ := p.castWaitFor(&spell, now); wait != castGoes {
		return false
	}
	_, refusal, _ := w.castRefusalLocked(sess, p, &spell, targetObjectID, now, false)
	return refusal == ""
}

// HandsBackFunc is the hook that puts back the hands a switch took off for
// a cast (the balance's simulated fights' alone since 2026-11-15: the
// handlers set none, handlers/takeoff.go). It runs with the World's lock
// let go, after the tick that landed the cast (runHandsBack).
type HandsBackFunc func(sess *session.Session, p *Player)

// OnHandsBack sets the hands-back hook.
func (w *World) OnHandsBack(fn HandsBackFunc) {
	w.mu.Lock()
	w.onHandsBack = fn
	w.mu.Unlock()
}

// handsBackLocked is a cast's hands at its landing. Any cast whose required
// equipment is a ranged weapon (wantsRanged: an arrow art) hands its caster
// to the hands-back hook (runHandsBack), which gives back the hands a switch
// took off to take up the bow it holds (the balance's simulated switch, balancesim.go: whenever that
// was, a pull at range's arrow art too), when the caster stands within its
// melee reach of the cast's target: CLIENT's TargetInRange for bare hands or
// a melee weapon (meleeReach, a creature's allowance for its size: npcReach,
// reach.go). So a ranger's arrow art used in melee leaves it on its blades
// and one shot from further keeps the bow, its auto-attack shooting on (asked
// whether the server should "switch back to the blades by itself right after
// an arrow art used in melee range", of a ranger left swinging its bow until
// a blade art, the user, 2026-11-01: "lets fix all these"; a pull at range
// included, the coordinator's ruling of the same day). A self cast's target
// is its caster: the bow its own switch took up (CastSpell.HandsBack) is
// borrowed for it and goes back, and with a switch's bow already in hand its
// reach is the one to the creature it fights (none, the bow kept), so a buff
// at range keeps a shooting ranger's bow. Never while another cast is on
// (begun after this one's busy time: Casting), which has its own hands. Must
// be called with the lock held.
func (w *World) handsBackLocked(cs *castState, caster *Player) {
	if !wantsRanged(cs.spell.Def.ReqEquip) || caster.Casting != nil || caster.IsDead() || len(cs.targets) == 0 {
		return
	}
	target := cs.targets[0]
	if target == caster.ServerID {
		if cs.spell.HandsBack {
			w.queueHandsBackLocked(caster) // the bow its own switch took up: borrowed
			return
		}
		target = caster.AttackTarget // the creature it fights, if any
	}
	var x, y, z float32
	reach := float32(meleeReach)
	switch {
	case target == 0:
		return // no fight: the bow kept
	case w.Players[target] != nil:
		x, y, z = w.Players[target].GetPosition()
	case w.NPCs[target] != nil:
		npc := w.NPCs[target]
		x, y, z = npc.GetPosition()
		reach = npcReach(npc)
	default:
		return // gone: no reach to stand in
	}
	if outOfRange(caster, x, y, z, reach) {
		if cs.spell.HandsBack { // its own switch's bow (said once a switch, not at every shot)
			log.Printf("Hands: %s's %q landed %.1f from its target (melee reach %.1f): the ranged weapon kept", caster.Name, cs.spell.Name,
				dist3(caster.X, caster.Y, caster.Z, x, y, z), reach)
		}
		return
	}
	w.queueHandsBackLocked(caster)
}

// queueHandsBackLocked queues the caster for the hands-back hook
// (runHandsBack). Must be called with the lock held.
func (w *World) queueHandsBackLocked(caster *Player) {
	if sess := w.findSessionByEntityIDLocked(caster.ServerID); sess != nil {
		w.handsBack = append(w.handsBack, respawnDue{sess: sess, p: caster})
	}
}

// runHandsBack hands each player whose hands go back (handsBackLocked) to
// the hands-back hook, one that began a cast or died since left as it is.
// Must be called WITHOUT the lock.
func (w *World) runHandsBack() {
	w.mu.Lock()
	back, fn := w.takeHandsBackLocked()
	w.mu.Unlock()
	handPlayers(back, fn)
}

// takeHandsBackLocked empties the hands-back queue: those whose hands go back
// (no cast begun, not dead) and the hook. Must be called with the lock held.
func (w *World) takeHandsBackLocked() ([]respawnDue, HandsBackFunc) {
	due, fn := w.handsBack, w.onHandsBack
	w.handsBack = nil
	back := due[:0]
	for _, d := range due {
		if d.p.Casting == nil && !d.p.IsDead() {
			back = append(back, d)
		}
	}
	return back, fn
}

// castTargetsLocked is whom a cast will land on, or the line refusing it.
// The ability's scope decides, as CLIENT words it (VITargetWord): a self
// spell lands on the caster whatever is targeted (the reference server answered one
// sent with no target, and one sent at a creature, on the caster), a group
// one on the caster's group within its range, anything else on the target.
func (w *World) castTargetsLocked(sess *session.Session, p *Player, spell *CastSpell, targetObjectID uint32) ([]EntityID, string) {
	if spell.Def.Harmful && w.introHeldLocked(p.World, p.Instance) {
		return nil, introWaitLine
	}
	if spell.Scope == 0 {
		return []EntityID{p.ServerID}, ""
	}
	d := &spell.Def
	// the remaining illusions go by their names (illusion.go)
	switch d.FormKind {
	case FormSelf:
		if d.IllusionNamed && spell.Scope == 1 {
			return w.illusionTargetsLocked(sess, p, spell, targetObjectID)
		}
		return []EntityID{p.ServerID}, ""
	case FormEnd:
		return []EntityID{p.ServerID}, ""
	case FormGroup:
		// a glamour picks one of its caster's group; a form that is the group's
		// (scope 2: "Group Wolf Form", "Halfling Heroism") goes on all of it,
		// with whatever else the spell gives, as any group spell below
		if spell.Scope != 2 {
			return w.glamourTargetsLocked(sess, p, spell, targetObjectID)
		}
	}
	// a resurrection whose line says Self goes on its caster, whatever its
	// record's scope (resurrect.go: the paladin's self-rez)
	if d.Target == TargetSelf && d.Resurrects() > 0 {
		return []EntityID{p.ServerID}, ""
	}
	// Call of the Hero goes on its caster, whatever its record's scope: it
	// asks its far group as it lands (callhero.go)
	if d.callsHero() {
		return []EntityID{p.ServerID}, ""
	}
	switch spell.Scope {
	case 3:
		// the caster's pet, whatever is targeted: CLIENT sends its target as
		// it is and never puts the pet in its place (pet.go)
		pet := w.petOfLocked(p)
		if pet == nil {
			return nil, castNoPet
		}
		if outOfRange(p, pet.X, pet.Y, pet.Z, spell.Range) {
			return nil, refuseOutOfRange(p, spell, pet.Name, pet.X, pet.Y, pet.Z, spell.Range)
		}
		if !w.helpSeenLocked(p, d, pet.World, pet.X, pet.Y, pet.Z, false) { // sight.go
			return nil, castNotSeen
		}
		return []EntityID{pet.ServerID}, ""
	case 2:
		ids := []EntityID{p.ServerID}
		unseen := songNeedsNoSight(p, spell) // bardsong.go
		members := w.spellGroupLocked(p)     // in a raid its group of four (raidgroupspells.go)
		if d.Resurrects() > 0 {
			members = w.groupMembersLocked(p) // a group's rez is the whole raid's
		}
		for _, m := range members {
			// the members its caster can see (sight.go)
			if m != p && !m.IsDead() && m.World == p.World && !outOfRange(p, m.X, m.Y, m.Z, spell.Range) &&
				(unseen || w.helpSeenLocked(p, d, m.World, m.X, m.Y, m.Z, false)) {
				ids = append(ids, m.ServerID)
			}
		}
		if d.hasProc() {
			ids = w.groupProcPetsLocked(p, ids, spell.Range) // enchanter.go
		}
		ids = w.groupMercsLocked(p, ids, spell.Range) // a merc is a member (mercgroup.go)
		// the pets and mercs its caster can see, as its players (sight.go)
		seen := ids[:0]
		for _, id := range ids {
			if n := w.NPCs[id]; n != nil && !unseen && !w.helpSeenLocked(p, d, n.World, n.X, n.Y, n.Z, false) {
				continue
			}
			seen = append(seen, id)
		}
		return seen, ""
	}
	if targetObjectID == 0 || targetObjectID == 0xFFFFFFFF {
		return nil, castNoTarget
	}
	var ent Entity
	if targetObjectID == sess.PlayerObjectID() {
		ent = p
	} else if e, ok := w.findEntityByObjectIDLocked(sess, targetObjectID); ok {
		ent = e
	} else {
		return nil, castNoTarget
	}
	if ids, why, ok := w.duelSpellTargetLocked(p, spell, ent); ok { // a duel's (duelfight.go)
		return ids, why
	}
	if ids, why, ok := w.pvpSpellTargetLocked(p, spell, ent); ok { // two flagged players' (pvp.go)
		return ids, why
	}
	switch t := ent.(type) {
	case *Player:
		// a hate-reducer may be aimed at another player, to take his hate off what fights him (hatedrop.go)
		if d.Harmful && (t == p || !hateDropAtFriend(spell)) {
			return nil, castFriendly
		}
		if t != p && outOfRange(p, t.X, t.Y, t.Z, spell.Range) {
			return nil, refuseOutOfRange(p, spell, t.Name, t.X, t.Y, t.Z, spell.Range)
		}
		if !w.helpSeenLocked(p, d, t.World, t.X, t.Y, t.Z, t == p) { // sight.go
			return nil, castNotSeen
		}
		return []EntityID{t.ServerID}, ""
	case *NPC:
		if t.Dead {
			return nil, castDeadTarget // the live game's words (filmed, board 759)
		}
		if r := w.icetombQueenLocked(t); r != nil {
			if !r.queenHealing() || p.visitsRaid(t.Instance) || !w.npcSharesLocked(t, p) || !icetombHealingSpell(d) {
				return nil, castNotFriendly
			}
			if outOfRange(p, t.X, t.Y, t.Z, spell.Range) {
				return nil, refuseOutOfRange(p, spell, t.Name, t.X, t.Y, t.Z, spell.Range)
			}
			if !w.helpSeenLocked(p, d, t.World, t.X, t.Y, t.Z, false) {
				return nil, castNotSeen
			}
			return []EntityID{t.ServerID}, ""
		}
		if t.Owner != 0 {
			// a pet is on the players' side: helped, never harmed (pet.go)
			if d.Harmful {
				return nil, castFriendly
			}
			if outOfRange(p, t.X, t.Y, t.Z, spell.Range) {
				return nil, refuseOutOfRange(p, spell, t.Name, t.X, t.Y, t.Z, spell.Range)
			}
			if !w.helpSeenLocked(p, d, t.World, t.X, t.Y, t.Z, false) { // sight.go
				return nil, castNotSeen
			}
			return []EntityID{t.ServerID}, ""
		}
		if !d.Harmful && siegeHelps(t, p.ServerID) {
			// a siege's King, helped by his defenders as a pet by its master (siege.go)
			if outOfRange(p, t.X, t.Y, t.Z, spell.Range) {
				return nil, refuseOutOfRange(p, spell, t.Name, t.X, t.Y, t.Z, spell.Range)
			}
			if !w.helpSeenLocked(p, d, t.World, t.X, t.Y, t.Z, false) { // sight.go
				return nil, castNotSeen
			}
			return []EntityID{t.ServerID}, ""
		}
		if !d.Harmful {
			return nil, castNotFriendly
		}
		if t.NPCType&0x80 != 0 {
			return nil, castFriendly // not attackable (CLIENT's own test, +0x25A & 0x80)
		}
		if line := challengeRefusal(t, p.ServerID); line != "" {
			return nil, line // another's duel (metalmoogie.go)
		}
		if t.challenge != nil && d.Charms() {
			return nil, duelLine(MetalLineCharm, t)
		}
		if reach := spell.Range + npcReachExtra(t); outOfRange(p, t.X, t.Y, t.Z, reach) {
			return nil, refuseOutOfRange(p, spell, t.Name, t.X, t.Y, t.Z, reach)
		}
		// a harmful spell at a creature its caster cannot see is refused before
		// it begins: no power spent, no casting shown (the owner, 2026-11-13:
		// "casters that cast from behind a barrier ... still drains mana and
		// visually casts but no damage, should just say no line of sight, no
		// cast"); the landing still spares one moved out of sight (sight.go)
		// (an area round its caster goes off where its caster stands: with
		// another creature in it, it begins, and spares what is out of sight;
		// with nothing else to take it is refused as the rest: a warrior's
		// shout at a creature behind a wall "took his power and put it on
		// cooldown, but shouldnt work", the owner, 2026-12-27)
		if !w.seesCreatureLocked(p, t) && !w.shoutTakesOthersLocked(p, spell, t.ServerID) { // its body, as big as it is (petition 2202)
			log.Printf("LoS: %s's %q at %s refused before it began, out of sight", p.Name, spell.Name, t.Name)
			return nil, castNotSeen
		}
		return []EntityID{t.ServerID}, ""
	}
	return nil, castNoTarget
}

// outOfRange is whether a place is beyond a spell's range from the caster:
// centre to centre in three dimensions, as CLIENT's TargetInRange measures a
// melee reach (0x00BDC4B8), so a target of the caster's height 3 ahead is in
// a reach of 4.5 and one 3.4 above or below it at that distance is not. A
// range of 0 is no limit: Renew's record has one, and it is cast at a corpse.
func outOfRange(p *Player, x, y, z, r float32) bool {
	if r <= 0 {
		return false
	}
	dx, dy, dz := p.X-x, p.Y-y, p.Z-z
	return float32(math.Sqrt(float64(dx*dx+dy*dy+dz*dz))) > r
}

// refuseOutOfRange is castOutOfRange, the distance logged as it was measured
// (across and up or down), so a refusal at a target that looked near is told
// from the log (a GM's quest walk of 2026-10-30: Rapid Strike refused at a
// dummy #spawn had put 3 ahead).
func refuseOutOfRange(p *Player, spell *CastSpell, target string, x, y, z, r float32) string {
	dx, dy, dz := float64(p.X-x), float64(p.Y-y), float64(p.Z-z)
	log.Printf("Cast: %s's %q at %s: %.2f off (%.2f across, %.2f up or down), its reach %.2f",
		p.Name, spell.Name, target, math.Sqrt(dx*dx+dy*dy+dz*dz), math.Hypot(dx, dz), math.Abs(dy), r)
	return castOutOfRange
}

// groupMembersLocked is GroupMembers without taking the lock.
func (w *World) groupMembersLocked(p *Player) []*Player {
	g := w.groups[p.GroupID]
	if p.GroupID == 0 || g == nil {
		return nil
	}
	var out []*Player
	for _, id := range g.Members {
		if m := w.Players[id]; m != nil {
			out = append(out, m)
		}
	}
	return out
}

// broadcastCastLocked sends 0x00B1 to the caster and to everyone who sees
// it, each with the ids it knows the caster and the target by, and an area
// spell's others it sees (area.go).
func (w *World) broadcastCastLocked(caster *Player, target EntityID, castTime time.Duration, fx uint32, others ...EntityID) {
	w.broadcastCastVisualLocked(caster, target, castTime, fx, 0, others...)
}

func (w *World) broadcastCastVisualLocked(caster *Player, target EntityID, castTime time.Duration, fx, impact uint32, others ...EntityID) {
	if w.SessionManager == nil {
		return
	}
	ms := uint32(castTime / time.Millisecond)
	w.SessionManager.ForEach(func(s *session.Session) bool {
		if !s.CharacterInWorld() {
			return true
		}
		c := w.objectIDSeenByLocked(s, caster.ServerID)
		if c == 0 {
			return true
		}
		t := w.objectIDSeenByLocked(s, target)
		visual := fx
		if impact != 0 {
			visual = impact
			if t == 0 {
				t = ^uint32(0) // no target actor on this client
			}
		} else if t == 0 {
			t = c
		}
		w.sendCastingCombat(s, c, t, ms, visual, w.areaSeenLocked(s, others)...)
		return true
	})
}

// objectIDSeenByLocked is the id session s knows an entity by: its own
// player's, else the visibility system's (0 when it does not see it).
func (w *World) objectIDSeenByLocked(s *session.Session, id EntityID) uint32 {
	if p := w.sessionPlayerLocked(s); p != nil && p.ServerID == id {
		return s.PlayerObjectID()
	}
	return w.objectIDForEntityLocked(s, id)
}

// castsLeavingLocked drops the casts of a player leaving the world, unlanded:
// a logout ends a cast as it did on the live game (Live petition 5125,
// a player, 2026-11-15: "Return Home used to be able to be cancelled if you
// logged out before it went off"; her Return Home began, she logged out and
// in 26 s later, and it landed on the new login, its caster found by the same
// ServerID). Must be called with the lock held.
func (w *World) castsLeavingLocked(p *Player) {
	keep := w.casts[:0]
	for _, cs := range w.casts {
		if cs.caster == p.ServerID {
			log.Printf("Cast: %s's %q ends unlanded: its caster left the world", p.Name, cs.spell.Name)
			continue
		}
		keep = append(keep, cs)
	}
	for i := len(keep); i < len(w.casts); i++ {
		w.casts[i] = nil
	}
	w.casts = keep
	p.Casting = nil
}

// castSystem lands every cast whose time has come, and ends the lockouts
// that are over. Every tick; must be called with the lock held. It returns
// the players a gate sends home, for the gate hook.
func (w *World) castSystem(now time.Time) []respawnDue {
	var gates []respawnDue
	keep := w.casts[:0]
	for _, cs := range w.casts {
		if now.Before(cs.lands) {
			keep = append(keep, cs)
			continue
		}
		caster := w.Players[cs.caster]
		if caster == nil {
			continue
		}
		if caster.Casting == cs {
			// An instant heal can land on the first tick. Carry the original
			// minimum forward without restarting it at the landing.
			if now.Before(cs.ends) {
				caster.castHoldUntil = cs.minimumEnd()
			}
			caster.Casting = nil
		}
		if caster.IsDead() {
			continue
		}
		if g := w.landLocked(cs, caster, now); g {
			gates = append(gates, respawnDue{sess: w.findSessionByEntityIDLocked(caster.ServerID), p: caster})
		}
		w.handsBackLocked(cs, caster) // the hands its switch took off, back in melee reach
	}
	for i := len(keep); i < len(w.casts); i++ {
		w.casts[i] = nil
	}
	w.casts = keep

	for _, p := range w.Players {
		var over []castLockout
		left := p.Lockouts[:0]
		for _, l := range p.Lockouts {
			if now.Before(l.until) {
				left = append(left, l)
				continue
			}
			over = append(over, l)
		}
		p.Lockouts = left
		for i, l := range over {
			if lockoutReplaced(left, over[:i], l) {
				continue
			}
			if sess := w.findSessionByEntityIDLocked(p.ServerID); sess != nil {
				sendCooldown(sess, l.displayIndex, 0)
			}
		}
	}
	return gates
}

// lockoutReplaced is whether a lockout l that is over must not be told over
// (0x00CD 0): a newer one of the same spell on the same ability is still
// running (left), and CLIENT's Msg00CD, which sets the ability's one lockout
// by its display index, would end that one early; or one of them was told over
// already this tick (told).
func lockoutReplaced(left, told []castLockout, l castLockout) bool {
	for _, o := range left {
		if o.spellID == l.spellID && o.displayIndex == l.displayIndex {
			return true
		}
	}
	for _, o := range told {
		if o.spellID == l.spellID && o.displayIndex == l.displayIndex {
			return true
		}
	}
	return false
}

// landLocked is one cast landing on each of its targets still there. It
// reports a gate for the caster.
func (w *World) landLocked(cs *castState, caster *Player, now time.Time) (gate bool) {
	d := &cs.spell.Def
	casterSess := w.findSessionByEntityIDLocked(caster.ServerID)
	if d.Harmful && !cs.spell.ItemCast && cs.spell.figures != figuresProc && len(caster.heroicRelicBuffs()) > 0 {
		used := false
		cs.heroicProcUsed = &used
	}
	if to := cs.spell.Travel; to != nil { // an item's travel: its caster sent, nothing else lands
		if casterSess != nil {
			w.gates.due = append(w.gates.due, GateTravel{Sess: casterSess, P: caster, To: *to, Spell: cs.spell.Name})
			log.Printf("Cast: %s's %q lands: to %s (%.1f, %.1f, %.1f) world %d", caster.Name, cs.spell.Name, to.Place, to.X, to.Y, to.Z, to.World)
		}
		return false
	}
	if f := cs.spell.Familiar; f != nil { // an item's familiar: its caster's, nothing else lands (familiar.go)
		w.summonFamiliarLocked(caster, casterSess, f, now)
		return false
	}
	if t := TotemDefOf(cs.spell.SpellID); t != nil && cs.from == nil { // a totem's spell: one more totem, nothing else lands (totem.go)
		w.plantTotemLocked(caster, casterSess, t, now)
		return false
	}
	for _, e := range d.Effects {
		if e.Kind == EffectGate {
			gate = true
		}
	}
	if w.summonItemsLocked(cs, caster, casterSess) && len(d.Effects) == 0 { // potion.go
		return gate
	}
	// a gate's line may read as its price alone ("Set Maximum Power to 0"),
	// which is its caster's (gates.go), never its travellers'
	if w.gateLandLocked(cs, caster, casterSess) && (len(d.Effects) == 0 || d.onlyPowerCaps()) { // gates.go
		return gate
	}
	if len(d.Effects) == 0 {
		log.Printf("Cast: %s's %q lands: nothing read in its line %v", caster.Name, cs.spell.Name, d.Unread)
	}
	// what it does to its caster, once (lifetap.go: a pact's price); the
	// targets get the rest
	cs = w.landOnCasterLocked(cs, caster, casterSess, now)
	d = &cs.spell.Def
	if d.Summons() {
		w.summonPetLocked(cs, caster, casterSess, now)
		return gate
	}
	for _, id := range cs.targets {
		if t := w.Players[id]; t != nil {
			if w.duelLandLocked(cs, caster, casterSess, t, now) { // harm on a player: a duel's (duelfight.go)
				continue
			}
			if t != caster && d.Harmful && hateDropAtFriend(&cs.spell) {
				if !t.IsDead() {
					w.landHateDropLocked(cs, caster, t) // a hate-reducer on a friend (hatedrop.go)
				}
				continue
			}
			if w.formLeftGroupLocked(cs, caster, casterSess, t) { // illusion.go: a form's target gone from the group
				continue
			}
			w.rezLandLocked(cs, caster, casterSess, t, now) // resurrect.go: on the dead too
			// a heal or a buff's sight was its caster's as it began (sight.go):
			// one gone behind something since still has it (petition 2494)
			if !t.IsDead() {
				w.landOnPlayerLocked(cs, caster, casterSess, t, now)
			}
			continue
		}
		if npc := w.NPCs[id]; npc != nil && !npc.Dead {
			if npc.shadowOf != nil && cs.spell.Area.Centre != AreaNone {
				continue
			}
			if r := w.icetombQueenLocked(npc); r != nil {
				w.icetombHealQueenLocked(cs, caster, casterSess, npc, now, r)
				continue
			}
			if d.Charms() && w.icetombIgnoresThreatLocked(npc) {
				continue
			}
			if d.Charms() {
				w.charmLandLocked(cs, caster, casterSess, npc, now) // charm.go
				continue
			}
			if npc.Owner != 0 {
				if songPassesPet(cs, caster, npc) { // bardsong.go
					continue
				}
				if w.duelLandPetLocked(cs, caster, npc, now) { // harm on a pet: a duel's (duelfight.go)
					continue
				}
				w.landOnPetLocked(cs, caster, casterSess, npc, now) // its sight was as it began (sight.go)
				continue
			}
			if w.areaOwnSparedLocked(caster, cs, npc) { // area.go: behind a rock from its caster
				log.Printf("LoS: %s's %q spares its target %s at (%.1f, %.1f, %.1f), from (%.1f, %.1f, %.1f)", caster.Name, cs.spell.Name, npc.Name, npc.X, npc.Y, npc.Z, caster.X, caster.Y, caster.Z)
				continue
			}
			w.landOnNPCLocked(cs, caster, casterSess, npc, now)
		}
	}
	if d.callsHero() {
		return gate // its call is its caster's alone: no area's others (callhero.go)
	}
	w.landOthersLocked(cs, caster, casterSess, now) // area.go: an area spell's others
	return gate
}

// spellAmount is one effect's amount from this caster: a roll in its range,
// plus its percent of the caster's stat, signed as the effect is.
func spellAmount(e SpellEffect, caster *Player) int {
	n := rollAmount(e)
	bonus := 0
	if e.Scale != StatNone && e.ScalePct != 0 {
		bonus = caster.StatNow(e.Scale) * e.ScalePct / 100
	}
	// the workbook's level scaling: the caster's level times its share
	bonus += levelShare(e, caster.Level)
	if n < 0 {
		n -= bonus
	} else {
		n += bonus
	}
	n = capAmount(n, e.Cap)
	if n > 0 {
		n = sharedAmount(n, e.SharePct)
		n += e.HealBonus
	}
	return n
}

// sharedAmount is n, a heal's or a gift's figure, at its share (SpellEffect.SharePct):
// whole at 0, else at least 1.
func sharedAmount(n, pct int) int {
	if pct <= 0 || n <= 0 {
		return n
	}
	return max(n*pct/100, 1)
}

// spellAmountOf is spellAmount for a lasting part of the spell id: its share of
// the caster's stat leaves out what that spell's own running effect on the
// caster adds to it (its id, or its caster share's negated id). Until then a
// buff scaled on a stat it raises counted itself at every recast while still
// on: Anthem of Hope (+35 STR, STA and CHA, and 20% of the bard's STA) settled
// about a quarter above its figure (Live petition 5729; the owner, 2026-11-30:
// fix it, for every such buff).
func spellAmountOf(e SpellEffect, caster *Player, id int) int {
	if e.Scale == StatNone || e.ScalePct == 0 || id == 0 {
		return spellAmount(e, caster)
	}
	own := 0
	for _, a := range caster.Effects {
		if a.SpellID == id || a.SpellID == -id {
			own += a.Mods.get(e.Scale)
		}
	}
	if own <= 0 {
		return spellAmount(e, caster)
	}
	n := rollAmount(e)
	bonus := max(caster.StatNow(e.Scale)-own, 0) * e.ScalePct / 100
	bonus += levelShare(e, caster.Level)
	if n < 0 {
		n -= bonus
	} else {
		n += bonus
	}
	n = capAmount(n, e.Cap)
	if n > 0 {
		n = sharedAmount(n, e.SharePct)
		n += e.HealBonus
	}
	return n
}

// levelShare is what an effect's level scaling adds for a caster of this
// level, in size (spellAmount signs it as the effect is): the level times
// LevelPct/100, or, when the effect bounds its levels (LevelFrom, LevelTo),
// only the levels past LevelFrom and up to LevelTo count, so its Amount is
// its figure at LevelFrom and below; with AmountTo each of those levels adds
// its even share of the way from Amount to AmountTo, the figure at LevelTo
// and above. SOE's revamped Glamours (2006-08-01): Glamour: Human's 50 HP at
// level 20 and below, 250 at 60 and the levels between in step, is
// {"amount": 50, "amount_to": 250, "level_from": 20, "level_to": 60}.
func levelShare(e SpellEffect, level int) int {
	if e.LevelFrom <= 0 && e.LevelTo <= 0 {
		return level * e.LevelPct / 100
	}
	l := max(level, e.LevelFrom)
	if e.LevelTo > 0 {
		l = min(l, max(e.LevelTo, e.LevelFrom))
	}
	if e.AmountTo != 0 && e.LevelTo > e.LevelFrom {
		from, to := e.Amount, e.AmountTo
		if from < 0 {
			from = -from
		}
		if to < 0 {
			to = -to
		}
		way := to - from
		return way * (l - e.LevelFrom) / (e.LevelTo - e.LevelFrom)
	}
	return (l - e.LevelFrom) * e.LevelPct / 100
}

// forBearer is the cast as one bearer takes it: its parts for its caster
// alone (SelfOnly) left out unless that bearer is the caster (own). The
// cast itself is given back when it has no such part.
func (cs *castState) forBearer(own bool) *castState {
	if own {
		return cs
	}
	n := 0
	for _, e := range cs.spell.Def.Effects {
		if e.SelfOnly {
			n++
		}
	}
	if n == 0 {
		return cs
	}
	rest := make([]SpellEffect, 0, len(cs.spell.Def.Effects)-n)
	for _, e := range cs.spell.Def.Effects {
		if !e.SelfOnly {
			rest = append(rest, e)
		}
	}
	out := *cs
	out.spell.Def.Effects = rest
	return &out
}

// rollAmount is one effect's figure before any caster's stat: a roll in its
// range, signed as the effect is.
func rollAmount(e SpellEffect) int {
	n := e.Amount
	if e.AmountMax > e.Amount {
		n += spellIntn(e.AmountMax - e.Amount + 1)
	}
	return n
}

// capAmount is n held to cap either way (an effect's "max N"); cap 0 holds
// nothing.
func capAmount(n, cap int) int {
	if cap <= 0 {
		return n
	}
	return max(min(n, cap), -cap)
}

// lasting is the part of a spell that stays on its target for the
// duration, from this caster, or nil when nothing does; with what each of
// its lasting parts puts on when some may end apart (partsOf, parts.go).
func lasting(cs *castState, caster *Player, now time.Time) *ActiveEffect {
	ae := lastingParts(cs, caster, now)
	if ae != nil {
		ae.parts = partsOf(cs, caster, now, ae)
	}
	return ae
}

// lastingParts is lasting's effect of the spell's parts as they are.
func lastingParts(cs *castState, caster *Player, now time.Time) *ActiveEffect {
	d := &cs.spell.Def
	dur := d.Duration
	if dur <= 0 {
		for _, e := range d.Effects {
			if e.Kind == EffectHPTick || e.Kind == EffectPowerTick {
				dur = tickDuration
			}
		}
	}
	if dur <= 0 {
		return nil
	}
	dur += lullBonus(d, caster.StatNow(StatCha)) // a lull's CHA share (workbook.go)
	ae := &ActiveEffect{SpellID: cs.spell.SpellID, Name: cs.spell.Name, Icon: cs.spell.Icon, Caster: caster.ServerID,
		Until: now.Add(dur), NextTick: now, Ticks: d.Ticks, began: now}
	ae.Rules = rulesOf(d) // workbook.go
	ae.ProcSpells = d.ProcSpells
	ae.figures = cs.spell.figures  // its ticks told as its cast's figures (numbertags.go)
	ae.hatePet = cs.hatePet        // its heal's ticks the pet's hate (hothate.go)
	ae.spellLevel = cs.spell.Level // its ticks' spell_level in a damage formula (dmgformula.go)
	any := false
	for _, e := range d.Effects {
		if ae.workbookLasting(e, d, caster) { // workbook.go: its own kinds
			any = true
			continue
		}
		switch e.Kind {
		case EffectHPTick:
			n := spellAmountOf(e, caster, cs.spell.SpellID)
			if cs.spell.duel {
				// A hostile effect can only damage its opponent. Keep the rolled
				// figure with the part so a later dispel removes that same figure.
				n = min(n, 0)
				part := &effectPart{HPTick: n, tickResist: cs.spell.duelResist(e.Resist), Contact: e.EndsOnContact, Cast: e.EndsOnCast}
				if e.Drain != DrainNone && e.Amount < 0 {
					part.TickDrain, part.TickRange = e.Drain, cs.spell.Range
				}
				ae.damageTicks = append(ae.damageTicks, part)
			}
			ae.HPTick += n
			if e.Drain != DrainNone && e.Amount < 0 {
				ae.TickDrain, ae.TickRange = e.Drain, cs.spell.Range
			}
		case EffectPowerTick:
			ae.PowerTick += spellAmountOf(e, caster, cs.spell.SpellID)
		case EffectStat:
			if !e.Set { // a stat set is its bearer's to measure (setStatsLocked)
				ae.Mods.add(e.Stat, e.ownCutOf(spellAmountOf(e, caster, cs.spell.SpellID))) // ownresist.go
			}
		case EffectRoot:
			ae.Root = true
		case EffectSnare:
			ae.Snare = true
		case EffectSpeed:
			ae.Speed = true
			ae.Rules.SowPct = max(ae.Rules.SowPct, e.SowPct) // a speed of its own (hpcap.go)
		case EffectHPCap:
			if !ae.Rules.HPCapped || e.Amount < ae.Rules.HPCap {
				ae.Rules.HPCap, ae.Rules.HPCapped = max(e.Amount, 1), true
			}
		case EffectStatPin:
			ae.Rules.StatPin, ae.Rules.StatPinned = max(e.Amount, 0), true
		case EffectXPBonus:
			ae.Rules.XPPct = max(ae.Rules.XPPct, e.Amount) // xpforms.go
		case EffectNoXP:
			ae.Rules.NoXP = true // xpforms.go
		case EffectInvis:
			ae.Invis = true
		case EffectProc:
			element := cs.spell.petSpellResist(e)
			if ae.Proc > 0 {
				// a second proc of the buff is its own, rolled and resisted apart
				// (proc.go's MoreProc; petition 5645: it overwrote the first)
				more := moreProcOf(e, caster, ae.Rules.Resist)
				more.PetResist = &element
				ae.MoreProcs = append(ae.MoreProcs, more)
				ae.Rules.ProcDebuffedPct = max(ae.Rules.ProcDebuffedPct, e.DebuffedPct)
				break
			}
			ae.Rules.PetProcResist = &element
			// the line's damage as it is (a GM: "Damage has no mod"), and a
			// line's own scale: its caster's (enchanter.go: Stormlord's Rune),
			// or its bearer's at each proc (proc.go), its level's part added
			// now (petition 8724: Flametongue's 2 a level was left out)
			if e.ScaleBearer {
				share := procLevelShare(e, caster)
				ae.Proc, ae.ProcMax = e.Amount+share, max(e.AmountMax, e.Amount)+share
				ae.ProcScale, ae.ProcScalePct = e.Scale, e.ScalePct
			} else {
				bonus := procBonus(e, caster)
				ae.Proc, ae.ProcMax = e.Amount+bonus, max(e.AmountMax, e.Amount)+bonus
			}
			ae.ProcCap = e.Cap
			ae.ProcUndead = e.Undead
			ae.Rules.ProcFX, ae.Rules.ProcFXAt = e.ProcFX, e.ProcFXAt // its own look at each proc (proc.go)
			ae.Rules.ProcDebuffedPct = max(ae.Rules.ProcDebuffedPct, e.DebuffedPct)
			if e.Cap > 0 && !e.ScaleBearer {
				ae.Proc, ae.ProcMax = min(ae.Proc, e.Cap), min(ae.ProcMax, e.Cap)
			}
		case EffectIllusion:
			// its body is its bearer's to choose (landIllusionLocked)
		case EffectShield, EffectDefProc:
			ae.Shield = ae.Shield.with(e, cs, caster) // dshield.go
		case EffectPowerCap:
			if !ae.PowerCapped || e.Amount < ae.PowerCap {
				ae.PowerCap, ae.PowerCapped = e.Amount, true
			}
		case EffectSize:
			ae.Rules.Grow += e.Amount // the body's scale (Player.Body)
		default:
			continue
		}
		any = true
	}
	if !any {
		// a duration over nothing that lasts (a hit with "30sec"): shown,
		// as the reference server shows Minor Healing's, and gone at its end
		ae.NextTick = time.Time{}
	}
	if IsWereForm(cs.spell.Name) {
		ae.scaleWereForm(caster.Level) // its stats by its bearer's level (werescale.go)
	}
	return ae
}

// landOnPlayerLocked is a beneficial spell on a player: its instant part,
// then what lasts, on the effects channel.
func (w *World) landOnPlayerLocked(cs *castState, caster *Player, casterSess *session.Session, t *Player, now time.Time) {
	if w.hcAidRefusedLocked(caster, t, len(cs.targets) <= 1) { // hcrules.go: no aid to or from a Hardcore character outside its group
		return
	}
	if w.tooLowLocked(caster, casterSess, t, &cs.spell) { // workbook.go: below its lowest level
		return
	}
	if w.werePowerHoldsLocked(cs, caster, casterSess, t) { // werepower.go: no illusion of stats over a were's power
		return
	}
	w.mercCallHelpLocked(caster, t.ServerID, t.World, t.X, t.Z) // a help on one fought calls the caster's mercs (merccall.go)
	cs = heroicHealCast(cs, caster)                             // heroicmarks.go
	cs = cs.forBearer(t == caster)                              // a part for its caster alone (Glamour: Brownie's speed)
	cs = w.ownResistCastLocked(cs, t, casterSess, caster)       // ownresist.go: a resist-tagged loss cut by its bearer's resist
	illusion := false
	// a spell that raises the maximum heals after the raise (spellnotes.go),
	// or a target at full health would get none of it
	raises := cs.spell.Def.RaisesMaxHP()
	// a self spell's lost hit points are its caster's price, paid in full
	// (lifetap.go selfCostLocked): a price that kills lands nothing more
	ownPrice := cs.spell.ownPrice(caster, t)
	beforeHP := t.HP
	supportsFight := false
	var heals []int
	for _, e := range cs.spell.Def.Effects {
		switch e.Kind {
		case EffectHP:
			n := spellAmount(e, caster)
			if n < 0 && ownPrice {
				if w.selfCostLocked(cs.spell.Name, caster, casterSess, -n, true, now) {
					return
				}
				continue
			}
			if raises {
				heals = append(heals, n)
				continue
			}
			w.healLocked(caster, casterSess, t, n, cs.spell.healKind())
		case EffectPower:
			was := t.Power
			if e.Set { // the workbook's power set to a figure (spelljson.go)
				t.Power = min(max(e.Amount, 0), t.MaxPowerNow())
				t.StatsDirty = true
			} else if n := spellAmount(e, caster); n > 0 {
				t.Power = min(t.Power+n, t.MaxPowerNow())
				t.StatsDirty = true
			}
			w.dpsPowerByLocked(caster, t.ServerID, t.Power-was) // the meter's power given (dpsheal.go)
			if t.Power > was && cs.spell.figures != figuresProc {
				w.noteBuffedLocked(caster.ServerID, t.ServerID) // fightshare.go
			}
		case EffectPowerCap:
			// lasting no time, the ceiling is a price paid now (powercap.go);
			// one that lasts holds the power down as it goes on
			if !cs.spell.Def.lasts() && t.Power > e.Amount {
				t.Power = max(e.Amount, 0)
				t.StatsDirty = true
			}
		case EffectHPCap:
			// lasting no time, the ceiling is hit points taken down now (hpcap.go)
			if !cs.spell.Def.lasts() && t.HP > max(e.Amount, 1) {
				t.HP = max(e.Amount, 1)
				t.StatsDirty = true
			}
		case EffectEndIllusion:
			w.endFormsLocked(t) // illusion.go: a buff with a body keeps the buff
		case EffectRaiment:
			// a form of its own: another form off first, its own again
			// refreshed (wispform.go)
			w.makeRoomForIllusionLocked(t, &cs.spell)
		case EffectIllusion:
			illusion = true
		case EffectCure:
			w.cureLocked(cs, t) // workbook.go
		case EffectCancel:
			w.cancelSpellLocked(cs, t, e.Spell) // workbook.go
		case EffectSummonPlayer:
			if t == caster {
				w.heroCallLandLocked(cs, caster, casterSess) // callhero.go: the far group asked
			}
		}
	}
	if ae := lasting(cs, caster, now); ae != nil && w.lineTakesLocked(caster, casterSess, t, &cs.spell, ae, now) && // buffline.go
		(ae.HPTick <= 0 || w.placeHoTOfLocked(t, ae, &cs.spell, now)) && // hot.go
		w.placeClarityLocked(caster, casterSess, t, ae, now) { // enchanter.go
		w.placePowerDraughtLocked(ae, now) // potion.go
		w.dropLineLocked(t, ae)            // its line's lower ranks off (buffline.go)
		if illusion {
			w.landIllusionLocked(cs, t, ae) // illusion.go
		}
		setStatsLocked(&cs.spell.Def, t, ae) // vampire.go: "Set STR to 500"
		w.addEffectLocked(t, ae, now)
		w.tickDraughtAtOnceLocked(t, ae, now) // potion.go
		supportsFight = cs.playerAction && ae.zaoranCombatSupport()
		if cs.spell.figures != figuresProc && !cs.spell.Def.Harmful {
			w.noteBuffedLocked(caster.ServerID, t.ServerID) // fightshare.go
		}
	}
	for _, n := range heals {
		w.healLocked(caster, casterSess, t, n, cs.spell.healKind())
	}
	if cs.playerAction && (t.HP > beforeHP || supportsFight) {
		w.noteZaoranSupportLocked(caster, t)
	}
	log.Printf("Cast: %s's %q lands on %s (%d/%d HP, %d effects)", caster.Name, cs.spell.Name, t.Name, t.HP, t.MaxHPNow(), len(t.Effects))
}

// healLocked restores n hit points to t; the amount is told (0x00DB, whole,
// as the reference server tells it, kind to the caster: tellAmountLocked) whatever t
// was short of: what the heal was worth, not what it filled (petition 2016,
// a player, owner-approved 2026-11-15: "can we see the green healing numbers
// when full hp? hard to test healing abilities when you dont know what they
// do"; until then a full target was told nothing). Its hate uses the full
// heal amount (healHateLocked).
func (w *World) healLocked(caster *Player, casterSess *session.Session, t *Player, n int, kind numberKind) {
	w.healHatedLocked(caster, casterSess, t, n, kind, caster.ServerID)
}

// healHatedLocked is healLocked with the heal's hate hater's: the caster's own,
// or its pet's for a tick of the pet's buff on it (hothate.go).
func (w *World) healHatedLocked(caster *Player, casterSess *session.Session, t *Player, n int, kind numberKind, hater EntityID) {
	if n <= 0 {
		return
	}
	top := t.MaxHPNow()
	if t.HP >= top {
		w.dpsWorthLocked(0, func() { w.tellAmountLocked(caster, casterSess, t.ServerID, n, kind) }) // the meter's: nothing restored (dpsheal.go)
		w.healHateLocked(hater, t.ServerID, n)
		return
	}
	before := t.HP
	t.HP = min(t.HP+n, top)
	t.StatsDirty = true
	filled := t.HP - before
	if owner, merc := w.dpsMercBodyLocked(caster); merc && kind.tagged() {
		// a merc's heal: its owner's healing, its merc's share, wherever it
		// landed (told as the merc's to its owner alone: dpsheal.go)
		w.dpsAddByLocked(owner, dpsHeal, filled, numberByMerc, w.dpsMercOfLocked(owner, caster.ServerID), dpsMeterNow())
		filled = 0
	}
	w.dpsWorthLocked(filled, func() { w.tellAmountLocked(caster, casterSess, t.ServerID, n, kind) }) // the meter's: what it restored (dpsheal.go)
	w.healHateLocked(hater, t.ServerID, n)
	if t.ServerID == hater {
		w.healAggroLocked(caster) // a creature it is green to comes now (aggro.go)
	}
}

// tellAmountLocked sends 0x00DB (caster, amount, target) to the caster, told
// as kind (what made it, numbertags.go: 0 for a figure none of the caster's
// made), and, when the target is another player, to it as a figure another
// made on it (untagged), but for its own merc's (the caster a merc's body,
// kind the merc's: told as kind).
func (w *World) tellAmountLocked(caster *Player, casterSess *session.Session, target EntityID, amount int, kind numberKind) {
	told := false
	if casterSess != nil {
		if tid := w.objectIDSeenByLocked(casterSess, target); tid != 0 {
			w.sendDamageIndication(casterSess, casterSess.PlayerObjectID(), amount, tid, kind)
			told = true
		}
	}
	if !told {
		w.dpsUntoldLocked(caster, target, amount, kind) // the meter counts it all the same (dpsmeter.go)
	}
	if target == caster.ServerID {
		return
	}
	// a merc's heal on its owner is its owner's merc's figure (numbertags.go);
	// any other's on the player, another's making
	var tk numberKind
	if kind&numberByMerc != 0 && w.mercHiredByLocked(caster.ServerID, target) {
		tk = kind
	}
	if ts := w.findSessionByEntityIDLocked(target); ts != nil {
		if cid := w.objectIDSeenByLocked(ts, caster.ServerID); cid != 0 {
			w.sendDamageIndication(ts, cid, amount, ts.PlayerObjectID(), tk)
		}
	}
}

// addEffectLocked puts an effect on a player: a recast replaces its old one
// and goes to the end of the list, as on the reference server. The run speed compared is
// the one after the old one comes off, as that told the client it: taken before,
// a recast of a run speed still on told the client the slower speed and never
// the faster again (petition 1111: "SoW when cast on self does not seem to
// work? my dual box character runs so far ahead").
func (w *World) addEffectLocked(t *Player, ae *ActiveEffect, now time.Time) {
	if featureEffectLocked(t, ae) {
		return // a locked pack's form, whatever cast it (contentfeature.go)
	}
	w.takeEffectOffLocked(t, ae.SpellID, true)
	speed := t.SpeedNow()
	t.Effects = append(t.Effects, ae)
	if ae.Name != "" && len(t.Buffs) < MaxEffects {
		t.Buffs = append(t.Buffs, BuffSlot{Icon: ae.Icon, Name: ae.Name})
	}
	w.effectsChangedLocked(t, speed)
	w.tickEffectLocked(t, ae, now)
}

// removeEffectLocked takes spell's effect off a player, and its slot off
// the effects channel.
func (w *World) removeEffectLocked(t *Player, spellID int) bool {
	return w.takeEffectOffLocked(t, spellID, false)
}

// Replacement removes a rank or a previous cast just before addEffectLocked
// installs its successor. Clamping against the gap would drain HP and power
// even on an identical refresh. The new effect clamps both before its tick.
func (w *World) takeEffectOffLocked(t *Player, spellID int, replacing bool) bool {
	for i, e := range t.Effects {
		if e.SpellID != spellID {
			continue
		}
		speed := t.SpeedNow()
		t.Effects = append(t.Effects[:i], t.Effects[i+1:]...)
		for j, b := range t.Buffs {
			if b.Name == e.Name && b.Icon == e.Icon {
				t.Buffs = append(t.Buffs[:j], t.Buffs[j+1:]...)
				break
			}
		}
		if replacing && !e.powerBackSet {
			w.effectSpeedChangedLocked(t, speed)
			return true
		}
		w.effectsChangedLocked(t, speed)
		if e.powerBackSet && !t.IsDead() { // a player's cap on its power given back (duelfight.go)
			t.Power = max(t.Power, min(e.powerBack, t.MaxPowerNow()))
			t.StatsDirty = true
		}
		return true
	}
	return false
}

// effectsChangedLocked sums the effects' stat changes again, keeps the hit
// points and power within the maximums they make, and tells the client of a
// new run speed. speed is the run speed before the change.
func (w *World) effectsChangedLocked(t *Player, speed float32) {
	t.Mods = sumEffectMods(t.Effects) // buffline.go: a stat nested lines share counts once

	t.HP = min(t.HP, t.MaxHPNow())
	t.Power = min(t.Power, t.MaxPowerNow())
	t.StatsDirty = true
	w.effectSpeedChangedLocked(t, speed)
}

func (w *World) effectSpeedChangedLocked(t *Player, speed float32) {
	if s := t.SpeedNow(); s != speed {
		if sess := w.findSessionByEntityIDLocked(t.ServerID); sess != nil {
			sendPlayerSpeed(sess, s)
		}
	}
}

// tickEffectLocked runs an effect's tick on a player when one is due.
func (w *World) tickEffectLocked(t *Player, ae *ActiveEffect, now time.Time) {
	if ae.NextTick.IsZero() || now.Before(ae.NextTick) || (ae.HPTick == 0 && ae.PowerTick == 0) {
		return
	}
	if hotHeldLocked(t, ae, now) || clarityWaits(t, ae, now) { // a stronger heal of its slot ticks, or power (buffwait.go): this one waits (hot.go)
		ae.NextTick = w.nextRegularTick(ae.NextTick, now)
		return
	}
	w.advanceTickLocked(ae, now) // hot.go
	if !t.IsDead() {
		w.runTickLocked(t, ae, now) // once: no tick lands twice (hot.go's doc, jibrish 2026-12-08)
	}
}

// runTickLocked is one tick of an effect on a player.
func (w *World) runTickLocked(t *Player, ae *ActiveEffect, now time.Time) {
	if ae.HPTick < 0 {
		w.duelTickLocked(t, ae, now) // a duel's damage over time (duelfight.go)
		w.npcTickLocked(t, ae, now)  // a creature's (classtemplate.go)
		// the bearer's own spell losing hit points each tick (Cursed Flesh's
		// "Decrease HP per tic by 800"): its price, until it wears off, or a
		// Remove Illusion or True Form ends its look, or it kills its bearer
		// (lifetap.go selfCostLocked), the tick doing no more
		if ae.Caster == t.ServerID && ae.duelFoe == 0 && ae.npcFoe == 0 &&
			w.selfCostLocked(ae.Name, t, w.findSessionByEntityIDLocked(t.ServerID), -ae.HPTick, false, now) {
			return
		}
	}
	if ae.HPTick > 0 && !w.helperTickHeldLocked(t, ae) { // a merc's heal over time waits out its bearer's own fight (ownfight.go)
		// the caster may be gone (logged out, or the effect kept over a
		// logout): the figure is then the target's own, as the reference server's first
		// tick after a login was, and none of its making (numbertags.go: a
		// player's own effect has the player for its caster, there while it
		// ticks)
		caster, kind := w.Players[ae.Caster], ae.tickKind(true)
		if caster == nil {
			caster, kind = t, 0
			// a merc's on its owner (its caster the merc, no player): its
			// owner's merc's figure (numbertags.go)
			if ae.figures == figuresMerc && w.mercHiredByLocked(ae.Caster, t.ServerID) {
				kind = ae.tickKind(true)
			}
		}
		w.dpsByLocked(ae.Caster, func() {
			hater := caster.ServerID
			if by := w.hotHaterLocked(ae, t.ServerID); by != ae.Caster {
				hater = by // a pet's buff on its owner: the pet's (hothate.go)
			}
			w.healHatedLocked(caster, w.findSessionByEntityIDLocked(caster.ServerID), t, ae.HPTick, kind, hater)
		}) // a merc's tick: its meter line (dpsmerc.go)
	}
	if ae.PowerTick > 0 && t.Power < t.MaxPowerNow() {
		was := t.Power
		t.Power = min(t.Power+ae.PowerTick, t.MaxPowerNow())
		t.StatsDirty = true
		w.dpsPowerLocked(ae.Caster, t.ServerID, t.Power-was) // the meter's power given (dpsheal.go)
	}
}

// landOnNPCLocked is a harmful spell on a creature: its hit, its hate, and
// what lasts (a damage tick; a hold, a slow or a stat change is kept, though
// no creature moves or uses its stats yet).
func (w *World) landOnNPCLocked(cs *castState, caster *Player, casterSess *session.Session, npc *NPC, now time.Time) {
	if w.introHeldLocked(npc.World, npc.Instance) || challengeBars(npc, caster.ServerID) || moogieSpares(npc, caster.ServerID, now) {
		return // another's duel: nothing of the spell lands (metalmoogie.go); Mr. Moogie, but a consented player's (moogie.go)
	}
	cs = cs.forBearer(false) // its caster's parts alone are not a creature's
	caster.LastCombatTime = now
	if cs.spell.Def.NoSocial { // none of its own comes to its help (socialaggro.go)
		w.socialQuiet = true
		defer func() { w.socialQuiet = false }()
	}
	// a taunt (taunt.go), as its record is, before a resist takes a part; a proc's hate (an offensive
	// or defensive proc's, figuresProc) is added as a hit's
	taunt := cs.spell.figures != figuresProc && isTaunt(&cs.spell)
	if cs.playerAction && (taunt || cs.spell.Def.Harmful && len(cs.spell.Def.Effects) > 0) {
		w.noteZaoranActionLocked(caster, npc)
	}
	if d := &cs.spell.Def; cs.spell.figures != figuresProc && (taunt || d.Harmful && len(d.Effects) > 0) && !d.lulls() && !d.picks() && !d.forgets() {
		w.noteFoughtLocked(npc, caster.ServerID) // fightshare.go
	}
	cs, took := w.resistLocked(cs, caster, casterSess, npc, now) // workbook.go: its resists
	if !took {
		w.updateAggro(npc, caster.ServerID, 1) // resisted, it is angered all the same
		return
	}
	w.swarmBreakLocked(npc, caster, cs.spell.Name, now) // a Harass on a boss rooted for its swarm (swarm.go)
	for _, e := range cs.spell.Def.Effects {
		switch e.Kind {
		case EffectHP:
			if n := creatureResists(e.Resist, npc, arcaneDebuffed(e.Resist, npc, meleeArtDebuffed(&cs.spell.Def, e, caster, npc, debuffScaled(e, npc, spellAmount(e, caster), now), now), now), now); n < 0 {
				killed, took := w.spellHitHateLocked(caster, casterSess, npc, -n, e.HateOff, cs.spell.hitKind(),
					&dmgIn{spell: &cs.spell, resist: e.Resist})
				// a life tap's heal (lifetap.go): what landed, after the
				// con's cut (balance.go); on a sky twin, all its hit did
				w.drainLocked(cs, caster, casterSess, e, npc.tapTake(w.spellDealtLocked(npc, caster, -n, cs.spell.SpellID), took), now)
				if killed {
					return
				}
			}
		case EffectHate:
			if taunt {
				w.tauntHateLocked(npc, caster.ServerID, playerTauntHate(spellAmount(e, caster)), playerTauntHatePct(caster.Class), caster.Level) // taunt.go: the top of its hate, x1.45 (SOE 2009; pettaunttank.go: at least a pet's margin)
			} else {
				w.updateAggro(npc, caster.ServerID, spellAmount(e, caster))
			}
		case EffectForget:
			w.forgetLocked(npc, caster) // vampire.go: Vampiric Gaze
		case EffectPickpocket:
			w.pickpocketLocked(caster, casterSess, npc, cs.spell.Level, now) // workbookmore.go
		default:
			// a drained stat or power is the caster's (lifetap.go)
			w.drainLocked(cs, caster, casterSess, e, -spellAmount(e, caster), now)
		}
	}
	if cs.spell.Def.forgets() {
		return // the gaze angers nothing: what lasts of it, and its hate of 1, are not given
	}
	// a spell that only holds or slows still angers it, a resisted root too
	// (root.go): hate of 1, as a resisted charm's, since a hate of none makes
	// no enemy (addThreatLocked takes the highest above 0); a lull that took
	// angers nothing (workbook.go). It comes before what lasts of the spell
	// goes on: the anger is a contact (contactNPCLocked), which ends what was
	// on the creature that ends at a hit, and until 2026-11-01 it came after,
	// so every root and snare that ends at contact ended at its own landing
	// (Root, Arcane Bindings, Caltrops, Enshrouding darkness: the user's
	// "until hit")
	if !cs.spell.Def.lulls() && !cs.spell.Def.picks() { // a pickpocket angers only when caught (workbookmore.go)
		w.updateAggro(npc, caster.ServerID, 1)
	}
	ae := lasting(cs, caster, now)
	if ae != nil && cs.spell.Def.hasIllusion() {
		if w.bossKeepsFormLocked(npc) {
			w.bossKeepsFormMarkLocked(cs.spell.Name, npc, ae) // bossform.go: its debuffs, not the body
		} else {
			w.landNPCIllusionLocked(cs, npc, ae) // illusion.go: a thrown potion's body on the creature
		}
	}
	if ae != nil && w.rootResistLocked(caster, casterSess, npc, ae, now) { // root.go
		for i, old := range npc.Effects {
			if old.SpellID == ae.SpellID {
				refreshNPCDoT(old, ae, now)
				npc.Effects = append(npc.Effects[:i], npc.Effects[i+1:]...)
				break
			}
		}
		ae.Line, ae.Rank = creatureLine(&cs.spell, caster.Class), lineRank(&cs.spell) // only the best of a line counts (pet.go's creatureMods; a debuff's line: buffline.go)
		npc.Effects = append(npc.Effects, ae)
		npc.syncEffectMaxHP() // a maximum's debuff (pet.go's creatureMods)
		if w.affected == nil {
			w.affected = make(map[EntityID]*NPC)
		}
		w.affected[npc.ServerID] = npc
		w.tickNPCEffectLocked(npc, ae, now)
	}
	if !npc.Dead && cs.takeHeroicSpellRoll() {
		caster.heroicDamageProcs(true, func(amount int, element string) bool {
			return w.heroicDamageLocked(casterSess, caster, npc, amount, element, now)
		})
	}
}

// refreshNPCDoT is a recast of a damage over time over the one of the same
// spell still ticking on the creature (Heirloom petition 3353: Arryl recasts
// Strangling Hold): the new one replaces it, its time renewed, but its first
// tick is the old one's next, so a recast lands no tick at once and never
// ticks faster than every 6 s, however often it is cast.
func refreshNPCDoT(old, ae *ActiveEffect, now time.Time) {
	if old.HPTick >= 0 || ae.HPTick >= 0 || old.NextTick.IsZero() || ae.NextTick.IsZero() ||
		!now.Before(old.Until) || !old.NextTick.After(now) {
		return
	}
	ae.NextTick = old.NextTick
}

// spellHitLocked is a spell's damage on a creature: the figure to the
// caster (told as kind: numbertags.go), the hate, and on a kill the XP and
// the faction hits. It reports the kill.
func (w *World) spellHitLocked(caster *Player, casterSess *session.Session, npc *NPC, n int, kind numberKind) bool {
	killed, _ := w.spellHitHateLocked(caster, casterSess, npc, n, 0, kind, nil)
	return killed
}

// spellHitClass is a player's spell hit's side (hitClass): a proc's and a damage shield's a spell's; any
// other's melee when its resist is pierce, slash, blunt or ranged (an ability's: a knight's, a warrior's,
// a rogue's strikes), or none on a backstab (meleeArtDebuffed), else a spell's.
func spellHitClass(kind numberKind, fi *dmgIn) hitClass {
	switch kind &^ (numberByPet | numberByMerc) {
	case numberProc, numberShield:
		return hitSpell
	}
	if fi.resist == StatNone && fi.spell != nil && fi.spell.Def.Backstab {
		return hitMelee
	}
	return resistClass(fi.resist)
}

// spellHitHateLocked is spellHitLocked with hateOff percent of the damage
// dealt making no hate (SpellEffect.HateOff): the rest is the hate, and the
// hit angers the creature all the same (updateAggro's contact, its kind
// called, its companion), so a hit of no hate still makes a fight. The
// figure is the balance's (dealtLocked), then the operator's formula's for
// the hit's kind (dmgformula.go: player_spell, player_dot, player_proc,
// player_shield), what it knows of the spell in fi (nil: nothing). It reports
// the damage too, not cut to the hit points left (tapTake).
func (w *World) spellHitHateLocked(caster *Player, casterSess *session.Session, npc *NPC, n, hateOff int, kind numberKind, fi *dmgIn) (killed bool, took int) {
	raw := n
	if fi == nil {
		fi = &dmgIn{}
	}
	n = w.spellDealtLocked(npc, caster, n, fi.balanceSpellID()) // balance.go (a dummy's figure as it is: unbalanced)
	fi.src, fi.kind, fi.ap, fi.dn, fi.raw = srcPlayer, dmgKindOf(kind), caster, npc, raw
	n = w.formulaDamage(n, *fi)
	if npc.Dummy != NotDummy {
		// told, taken off nothing (dummy.go)
		w.tellAmountLocked(caster, casterSess, npc.ServerID, -n, kind)
		w.dummyEngagedLocked(npc, caster.ServerID, n, time.Now())
		w.notePetDamageLocked(caster, npc, n)
		return false, n
	}
	if npc.duelHeld() {
		return false, 0 // a Metal Moogie's countdown: nothing lands (metalmoogie.go, petition 1623)
	}
	if npc.gukProp != nil {
		if n > 0 && kind == numberSpell {
			w.hitGukLockLocked(caster, npc, time.Now())
		}
		return false, 0
	}
	if npc.gukMini != nil || caster.gukEffects != nil {
		n = w.gukPlayerHitLocked(caster, npc, n, kind, time.Now())
	}
	n = w.npcTakesAsLocked(npc, n, time.Now(), spellHitClass(kind, fi)) // nothing while held at 1 (deathhold.go)
	w.tallyDamageLocked(npc, caster, min(n, npc.HP))                    // killcredit.go
	if kind != numberProc && kind != numberShield {
		w.noteFoughtLocked(npc, caster.ServerID) // a spell's hit or tick; what answers by itself counts by its share (fightshare.go)
	}
	npc.HP = max(npc.HP-n, 0)
	w.notePetDamageLocked(caster, npc, n)
	w.tellAmountLocked(caster, casterSess, npc.ServerID, -n, kind)
	w.updateAggro(npc, caster.ServerID, n-n*hateOff/100)
	w.rootBreakLocked(npc, caster.Level) // root.go
	log.Printf("Cast: %s's spell hit %s for %d (HP %d/%d)", caster.Name, npc.Name, n, npc.HP, npc.MaxHP)
	if npc.HP > 0 {
		w.hitLandedLocked(npc, n, casterSess, caster.ServerID) // its heal at every hit that lands, its ward's answer (hitheal.go, ward.go)
		return false, n
	}
	npc.Effects = nil
	w.killNPC(npc)
	w.awardNPCKillLocked(casterSess, caster, npc)
	if caster.AttackTarget == npc.ServerID {
		caster.disengage()
	}
	return true, n
}

// tickNPCEffectLocked runs a damage tick on a creature when one is due.
func (w *World) tickNPCEffectLocked(npc *NPC, ae *ActiveEffect, now time.Time) {
	if ae.NextTick.IsZero() || now.Before(ae.NextTick) || ae.HPTick == 0 {
		return
	}
	if ae.pet != 0 {
		w.petTickLocked(npc, ae, now) // a pet's damage over time (pettemplate.go)
		return
	}
	if ae.npcCaster != 0 {
		w.npcDoTTickLocked(npc, ae, now) // a creature's on the creature it fights (creaturedot.go)
		return
	}
	if ae.merc != 0 {
		w.mercTickLocked(npc, ae, now) // a merc's (mercfight.go)
		return
	}
	if ae.HPTick > 0 {
		if r := w.icetombQueenLocked(npc); r != nil {
			p := w.Players[ae.Caster]
			if !r.queenHealing() || p == nil || p.visitsRaid(npc.Instance) || !w.npcSharesLocked(npc, p) {
				ae.Until = now
				return
			}
		}
		// a heal over time cast on it as a charmed pet, kept once it went
		// free (charm.go); a pet's own tick in petEffectsLocked
		if npc.Owner == 0 && !npc.Dead {
			ae.NextTick = ae.NextTick.Add(effectTick)
			npc.HP = min(npc.HP+ae.HPTick, npc.MaxHP)
		}
		return
	}
	ae.NextTick = ae.NextTick.Add(effectTick) // one hit a tick (Heirloom petition 3353)
	ae.ticking = true
	defer func() { ae.ticking = false }()
	{
		if caster := w.Players[ae.Caster]; caster != nil && !npc.Dead {
			if !w.socialQuiet && w.goneFromLocked(npc, caster) { // no one comes to its help against one who has left (socialaggro.go)
				w.socialQuiet = true
				defer func() { w.socialQuiet = false }()
			}
			sess := w.findSessionByEntityIDLocked(caster.ServerID)
			hit := -creatureResists(ae.Rules.Resist, npc, arcaneDebuffed(ae.Rules.Resist, npc, ae.HPTick, now), now)
			died, took := w.spellHitHateLocked(caster, sess, npc, hit, 0, ae.tickKind(false),
				&dmgIn{spellID: ae.SpellID, spellLevel: ae.spellLevel, resist: ae.Rules.Resist})
			hit = npc.tapTake(hit, took) // on a sky twin, what the tick did
			// a drain over time: each tick's figure to the caster (or its
			// group), whole, as a tap's is though it killed (lifetap.go)
			if ae.TickDrain != DrainNone && !caster.IsDead() {
				for _, p := range w.tickDrainersLocked(caster, ae) {
					w.healLocked(caster, sess, p, hit, ae.tickKind(true))
				}
				if ae.TickDrain == DrainGroup {
					w.drainToPetLocked(caster, sess, ae.TickRange, hit, ae.tickKind(true)) // lifetap.go
				}
			}
			if died {
				return
			}
		}
	}
}

// effectSystem runs the effects' ticks and takes off the ones that are over.
// Every tick; must be called with the lock held.
func (w *World) effectSystem(now time.Time) {
	regenTick := w.regenTickDue()
	for _, p := range w.Players {
		if len(p.Effects) == 0 {
			continue
		}
		for _, ae := range append([]*ActiveEffect(nil), p.Effects...) {
			// The remaining draught ticks are paid on the world's regen pulse,
			// even when a late pulse pushes them past the duration.
			if ae.draughtTicksLeft() {
				if regenTick {
					ae.NextTick = now
					w.tickEffectLocked(p, ae, now)
				}
				if ae.Ticks > 0 {
					continue
				}
			}
			if now.Before(ae.Until) && !w.endTimedPartsOnPlayerLocked(p, ae, now) {
				continue // its parts' own times all up (parts.go)
			}
			if !now.Before(ae.Until) {
				if ae.Ticks > 0 {
					w.tickEffectLocked(p, ae, now) // a heal's last tick due as it ends (hot.go)
				}
				w.removeEffectLocked(p, ae.SpellID)
				log.Printf("Cast: %q wears off %s", ae.Name, p.Name)
				if ae.SpellID == RewardXPEffectID {
					w.rewardXPEndedLocked(p) // its bearer told (gmrewardxp.go)
				}
				continue
			}
			w.tickEffectLocked(p, ae, now)
		}
	}
	// only the creatures a spell is on: there are tens of thousands
	for id, npc := range w.affected {
		if len(npc.Effects) == 0 || npc.Dead || w.NPCs[id] != npc {
			npc.Effects = nil
			if !npc.Dead && (npc.effMaxHP != 0 || npc.heldMaxHP != 0) {
				was := npc.MaxHP
				npc.syncEffectMaxHP() // its last maximum's effect ended (pet.go)
				if npc.MaxHP > was {
					w.wakeNPCLocked(npc) // short of its maximum: the regeneration's (npcsets.go)
				}
			}
			delete(w.affected, id)
			continue
		}
		left := npc.Effects[:0]
		for _, ae := range npc.Effects {
			if now.Before(ae.Until) && endTimedPartsOnNPC(npc, ae, now) { // a part's own time (parts.go)
				left = append(left, ae)
			}
		}
		npc.Effects = left
		was := npc.MaxHP
		npc.syncEffectMaxHP() // a maximum's effect that ended taken back (pet.go)
		if npc.MaxHP > was {
			w.wakeNPCLocked(npc) // short of its maximum: the regeneration's (npcsets.go)
		}
		for _, ae := range append([]*ActiveEffect(nil), npc.Effects...) {
			w.tickNPCEffectLocked(npc, ae, now)
			if npc.Dead {
				break
			}
		}
	}
}

// clearSpellsLocked ends a dead player's cast and takes its effects off, all
// but a town's boon and a GM's reward, which outlive a death (boon.go, gmrewardxp.go).
func (w *World) clearSpellsLocked(p *Player) {
	p.Casting = nil
	for _, ae := range append([]*ActiveEffect(nil), p.Effects...) {
		if !outlivesDeath(ae.SpellID) {
			w.removeEffectLocked(p, ae.SpellID)
		}
	}
}

// runGates hands each player a gate sent home to the gate hook. Must be
// called WITHOUT the lock.
func (w *World) runGates(due []respawnDue) {
	if len(due) == 0 {
		return
	}
	w.mu.RLock()
	fn := w.onGate
	w.mu.RUnlock()
	for _, d := range due {
		if fn != nil && d.sess != nil {
			fn(d.sess, d.p)
		}
	}
}

// sendCooldown is 0x00CD: the ability's display index, stamp 0, the lockout
// in ms (zigzag), 0 when it is over. A lockout of no index (-1: its spell
// left the book, bookchange.go) is shown on nothing, and nothing is sent.
func sendCooldown(sess *session.Session, displayIndex int, lockout time.Duration) {
	if displayIndex < 0 {
		return
	}
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeCooldownTimer)
	w := buffer.NewWriter(msg.Span())
	w.WriteUint16(uint16(protocol.OpcodeCooldownTimer))
	w.WriteByte(byte(displayIndex))
	w.WriteUint32(0)
	w.Write7BitEncodedInt64(int64(lockout / time.Millisecond))
	msg.SetSize(w.Position())
	sess.Queue().AddWithSequence(msg)
}

// sendPlayerSpeed is 0x00F8: the run speed, a float.
func sendPlayerSpeed(sess *session.Session, speed float32) {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodePlayerSpeed)
	w := buffer.NewWriter(msg.Span())
	w.WriteUint16(uint16(protocol.OpcodePlayerSpeed))
	w.WriteUint32(math.Float32bits(speed))
	msg.SetSize(w.Position())
	sess.Queue().AddWithSequence(msg)
}

// sendColoredLocked is 0x0A7B: a line in a colour.
func (w *World) sendColoredLocked(sess *session.Session, text string, rgb [3]byte) {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeColoredChat)
	wr := buffer.NewWriter(msg.Span())
	wr.WriteUint16(uint16(protocol.OpcodeColoredChat))
	protocol.WriteWideString(wr, text)
	wr.WriteByte(rgb[0])
	wr.WriteByte(rgb[1])
	wr.WriteByte(rgb[2])
	msg.SetSize(wr.Position())
	sess.Queue().AddWithSequence(msg)
}
