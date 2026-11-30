package entity

import (
	"fmt"
	"io"
	"log"
	"math/rand"
	"net"
	"sort"
	"sync"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
)

// balancesim.go — one fight at a time, fought out by the World's own
// systems, for tuning the game's balance (balance.go) and holding it to its
// targets (balancesim_test.go; cmd/balancesim prints the tables).
//
// A player of a class, level and kit meets an NPC made as the server makes
// one (NPCFromRecord: its hit points, class and swing), and the fight runs
// tick by tick through aiSystem, attackSystem, petSystem, castSystem,
// effectSystem, regenSystem and npcRegenSystem: the rounds (rounds.go),
// the reference server's rolls (offence.go, defence.go), the spells as their lines
// read (cast.go), the pets (pet.go), the regeneration (regen.go,
// npcregen.go) and the balance's scaling,
// with the dice seeded. What is the simulator's own is only the player's
// hands (simPlay): the attack button held, which spell it casts and when.
//
// It swaps the package's dice and silences the log while it runs: a tool's
// and a test's, never a running server's.

// SimPlayer is the player a fight is fought with.
type SimPlayer struct {
	Class, Race, Level int
	// Base is its base stats, STR..CHA, before what it wears
	Base [7]int
	Gear Gear
	// Worn is the equip slots worn (14 main hand, 15 off hand, 16 both
	// hands, 17 shield, 18 ranged, 19 and 20 held), for its swing
	// (GetSwing), and AttackType the swinging item's (1-6 melee), 0 for
	// bare hands
	Worn       [21]bool
	AttackType int
	// SecondaryType is the other hand's attack type as the server's worn
	// look gives it (a second weapon's, a bow's 7), -1 a held item; 0 none
	// given (newSimFight then reads it off Worn)
	SecondaryType int
	// Hands is what its hands may hold (SimKitFromDB): the first the hands it
	// fights with (Gear, Worn and the types above are those, on its Body),
	// the others what it switches to for an art the hands it holds do not
	// fit (a ranger's bow for its arrows, its blades back for its blade
	// arts), as a player switches by hand (the server switched itself
	// until 2026-11-15, handlers/takeoff.go): its swing and its DMG are then those of what it holds. Nil: it holds
	// what Gear and Worn say, the whole fight
	Hands []SimHands
	// Body is what it wears but its hands, with Hands
	Body Gear
	// CMs is what its masteries give, by the mastery window's slots
	CMs [CMSlots]int
	// Spells is its book: what it may cast
	Spells []CastSpell
	Play   SimPlay
	// Pets is the server's pet templates and necromancer's taps, its pet's
	// as the server's are (pettemplate.go; SimKitFromDB's); nil, a pet as
	// pet.go has one with no template, and no tap
	Pets *SimPets
	// FXLand is table fxland's hits by visual (fxland.go; SimKitFromDB's): an animated art's cast lands
	// and frees the next as the server's does. Nil: every cast lands castLand after its cast time
	FXLand map[uint32]time.Duration
}

// SimPets is what a simulated pet fights by: the server's pet templates by
// summoning, the weapon versions, and the necromancer's taps.
type SimPets struct {
	pets   map[database.PetTemplateKey]*petTemplate
	weapon map[int]bool
	taps   []PetTap
	sheets map[int]*petSheet // the workbook's pets (petstats.go)
}

// SimPetsFromDB reads the pet templates and the taps out of a database, as
// LoadClassTemplates and LoadPetTaps give them to the server's world.
func SimPetsFromDB(db *database.SQLiteDB) (*SimPets, error) {
	w := NewWorld()
	if _, err := w.LoadClassTemplates(db); err != nil {
		return nil, err
	}
	if _, err := w.LoadPetTaps(db); err != nil {
		return nil, err
	}
	return &SimPets{pets: w.templates.pets, weapon: w.templates.weapon, taps: w.petTaps, sheets: w.templates.sheets}, nil
}

// simPetsCache is SimPetsFromDB once a database (SimKitFromDB).
var simPetsCache sync.Map // *database.SQLiteDB -> *SimPets

// SimPlay is how the simulated player fights.
type SimPlay struct {
	// Melee: it holds the attack button from the start
	Melee bool
	// Buffs: before the fight it casts every lasting beneficial spell of its
	// book on itself (each its best of a line is not looked for: all of
	// them), then rests to full
	Buffs bool
	// Spells: in the fight it casts its harmful spells at the NPC as they
	// come up (the most damage a second of lockout first), and heals itself
	// below HealAt of its hit points (0: half)
	Spells bool
	HealAt float64
	// Pet: before the fight it summons the highest pet of its book (or the
	// summoning PetSpell names, by its id), which takes the NPC on first;
	// its owner stands off and casts (Melee is then the owner's too)
	Pet      bool
	PetSpell int
	// Root: it fights as a rooting caster does (root.go's reason): from
	// simRootRange off it (or a step inside its root's reach: simRootAt)
	// opens with its highest root (of those that hold through a hit, when it
	// has one: simRootBefore), and whenever the NPC is free (resisted,
	// broken, worn off) it roots it again before anything else; once the NPC
	// is held it steps back to that distance (the walk's
	// time spent casting nothing) and casts its spells from there, none of
	// more than simRootLongCast
	Root bool
	// Charm: before the fight it charms a creature CharmDiff levels from its
	// own with the best charm of its book that takes that level (a
	// necromancer's undead charm a skeleton; a resisted one is let be and
	// another tried), which then fights for it as a summoned pet does (Pet's
	// play): the creature's own numbers, as charm.go keeps them. Its book's
	// weapon procs (an enchanter's Chaotic line, its Rune of Animation) go on
	// the creature once it is charmed, not on itself (the user, 2026-11-02:
	// "the Damage proc enchanter buff should help"), unless CharmProcsOff
	Charm     bool
	CharmDiff int
	// CharmTemplate is the class template the charmed creature fights by, as
	// an npccharm row's template gives it one (charm.go, pettemplate.go: its
	// casts spending its power); nil, it fights as itself
	CharmTemplate *ClassTemplate
	// CharmProcsOff keeps the book's procs on the player in a charm's play
	// (Buffs), as before 2026-11-02: what they add, measured
	CharmProcsOff bool
}

// SimNPC is the NPC: a row as the server spawns it.
type SimNPC struct {
	Name   string
	Level  int
	Class  int // npcclass's: 0 a warrior's swing
	Weapon bool
	Shield bool
	// Template is the class template it fights by (classtemplate.go: its
	// class, stat profile, special, timed special and abilities), nil none;
	// SimTemplatesFromDB reads a database's
	Template *ClassTemplate
}

// SimTemplatesFromDB is a database's class templates as the world fights by
// them (classtemplate.go), by name: for SimNPC.Template.
func SimTemplatesFromDB(db *database.SQLiteDB) (map[string]*ClassTemplate, error) {
	w := NewWorld()
	if _, err := w.LoadClassTemplates(db); err != nil {
		return nil, err
	}
	return w.templates.byName, nil
}

// SimResult is how a fight went.
type SimResult struct {
	Won, Died       bool // the NPC died; the player did
	Time            time.Duration
	HP, MaxHP       int
	Power, MaxPower int
	NPCHP, NPCMaxHP int
	// HadPet: a pet fought; PetDied: it died; its hit points at the end, and
	// PetLowHP the fewest it had in the fight (a pet that heals itself or is
	// healed ends higher than it was taken down to)
	HadPet, PetDied bool
	PetHP, PetMaxHP int
	PetLowHP        int
	PetLevel        int
	Casts           int
	// Debuffs is how many of Casts were pure debuffs (simDebuffs)
	Debuffs int
	// LowHP is the fewest hit points the player had in the fight (the
	// user's "take you down to less than a third hp": a class that heals
	// itself ends a fight higher than it was taken down to)
	LowHP int
}

// HPShare is the player's hit points left, a share of its most.
func (r SimResult) HPShare() float64 {
	if r.MaxHP <= 0 {
		return 0
	}
	return float64(r.HP) / float64(r.MaxHP)
}

// LowShare is the fewest hit points the player had in the fight, a share of
// its most.
func (r SimResult) LowShare() float64 {
	if r.MaxHP <= 0 {
		return 0
	}
	return float64(r.LowHP) / float64(r.MaxHP)
}

const (
	simTick    = 100 * time.Millisecond
	simMe      = 0x00AA0001 // the player's object id
	simFoeID   = 0x00BB0001 // the NPC's on the player's channel 0
	simCharmID = 0x00CC0001 // a creature to charm, on the player's channel 1
	simPetID   = 0x00DD0001 // the summoned pet, on the player's channel 2 (petShields)
	// the creatures it charms, by kind (charm(): undead for an undead charm)
	simCharmBeast    = "a sim beast"
	simCharmSkeleton = "a sim skeleton"
	simPlayer        = EntityID(1001)
	simFoe           = EntityID(5001)
	simApart         = 2.0  // how far apart a melee fight starts
	simOwnerAt       = 7.0  // how far off its NPC a pet's owner stands
	simRootRange     = 18.0 // how far off its NPC a rooting caster stands
	simRootNear      = 8.0  // the nearest it stands, for a root of a short reach (simRootAt)
	// simRootLongCast is the longest cast a rooting caster starts: one longer
	// (a wizard's Phoenix Glory, 15 s) would hold its hands through a break
	simRootLongCast = 5 * time.Second
)

// simLogTo is where a simulated fight's log goes (a test's, to read one
// fight by); nil: nowhere.
var simLogTo io.Writer

// simMu keeps one simulation at a time: the dice and the log are the
// package's.
var simMu sync.Mutex

// SimulateFight fights one fight under the balance (nil: none), the dice
// seeded with seed, for at most limit (a fight still on then is neither won
// nor lost).
func SimulateFight(pl SimPlayer, foe SimNPC, b *Balance, seed int64, limit time.Duration) SimResult {
	simMu.Lock()
	defer simMu.Unlock()
	rng := rand.New(rand.NewSource(seed))
	restore := simDice(rng)
	defer restore()
	out := log.Writer()
	if simLogTo != nil {
		log.SetOutput(simLogTo)
	} else {
		log.SetOutput(io.Discard)
	}
	defer log.SetOutput(out)

	f := newSimFight(pl, foe, b)
	return f.run(limit)
}

// simDice puts the simulator's seeded dice in every roll a fight makes, and
// gives back what puts the package's own back.
func simDice(rng *rand.Rand) func() {
	melee, spell, proc, tap, charm, resist, root := meleeIntn, spellIntn, procIntn, petTapIntn, charmIntn, resistRand, rootIntn
	tmpl := templateIntn
	meleeIntn, spellIntn, procIntn, petTapIntn, charmIntn, resistRand, rootIntn = rng.Intn, rng.Intn, rng.Intn, rng.Intn, rng.Intn, rng.Float64, rng.Intn
	templateIntn = rng.Intn
	return func() {
		meleeIntn, spellIntn, procIntn, petTapIntn, charmIntn, resistRand, rootIntn = melee, spell, proc, tap, charm, resist, root
		templateIntn = tmpl
	}
}

// simFight is one fight's world.
type simFight struct {
	w    *World
	sess *session.Session
	p    *Player
	npc  *NPC
	pl   SimPlayer
	now  time.Time
	t0   time.Time

	nukes, heals, petHeals []CastSpell
	debuffs                []CastSpell // the book's pure debuffs worth its while, the highest of each line (simDebuffs, sortBook)
	debuffCasts            int
	debuffed               map[int]bool // the debuffs cast this fight, by spell id
	nextDebuff             time.Time    // no debuff before then (simDebuffEvery)
	roots                  []CastSpell  // the book's roots, one that holds through a hit first, then the highest (SimPlay.Root)
	reserve                int          // power kept for a heal
	casts                  int
	hands                  int       // the kit's Hands it holds
	back                   int       // the Hands a switch to a ranged weapon took off, for the way back (handsBack)
	took                   bool      // the Hands it holds are that switch's ranged weapon, nothing changed since
	moveUntil              time.Time // a rooting caster stepping back: no cast till then
	rootAt                 float32   // how far off its NPC a rooting caster stands (simRootAt)
	rootLands              time.Time // a rooting caster's root in flight lands then
	charmObj               uint32    // the charmed creature's object id on the player's channel (charm)
	// mates is the group a member fights in (balancegroup.go), itself
	// included, in the group's order; nil for a player alone
	mates []*simFight
	index int
}

func newSimFight(pl SimPlayer, foe SimNPC, b *Balance) *simFight {
	w := NewWorld()
	w.balance = b
	w.fxLand = pl.FXLand // an animated art's hit (fxland.go)
	if pl.Pets != nil {  // the server's pets (pettemplate.go, pettap.go)
		w.templates.pets, w.templates.weapon, w.petTaps = pl.Pets.pets, pl.Pets.weapon, pl.Pets.taps
		w.templates.sheets = pl.Pets.sheets
	}
	mgr := session.NewManager()
	w.SessionManager = mgr
	sess := mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 9, 9, 9), Port: 7000}, 1, 1, 1, 2, true)
	p := &Player{ServerID: simPlayer, Name: "Simmer", Class: pl.Class, Race: pl.Race, Level: pl.Level,
		Speed: 8.833333, X: 10000, Y: 0, Z: 10000, World: 0}
	p.BaseStr, p.BaseSta, p.BaseAgi, p.BaseDex = pl.Base[0], pl.Base[1], pl.Base[2], pl.Base[3]
	p.BaseWis, p.BaseInt, p.BaseCha = pl.Base[4], pl.Base[5], pl.Base[6]
	simDress(p, &pl, 0)
	p.CMEffects = pl.CMs
	p.RecalcStats(true)
	w.Players[p.ServerID] = p
	w.SpatialIndex.Insert(p.ServerID, p.X, p.Z)
	sess.SetECSEntity(p)
	sess.SetCharacterInWorld(true)
	sess.SetPlayerObjectID(simMe)

	name := foe.Name
	if name == "" {
		name = "a sim creature"
	}
	apart := float32(simApart)
	if pl.Play.Root {
		apart = simRootAt(pl.Spells)
	}
	rec := &database.NPCRecord{ID: int(simFoe), NPCName: name, NPCLevel: foe.Level, NPCType: 0x0100,
		XCoord: p.X + apart, YCoord: p.Y, ZCoord: p.Z, Size: 1}
	if foe.Weapon {
		rec.PrimaryWeapon = 1
	}
	if foe.Shield {
		rec.Shield = 1
	}
	npc := NPCFromRecord(rec, foe.Class, nil)
	w.applyNPCSettingsLocked(npc) // as LoadNPCs makes it: the balance's hit points (balance.go)
	if t := foe.Template; t != nil {
		// its name's npctemplate row, as LoadClassTemplates gives one (the
		// pets' templates and taps above kept: a pet fights by its own)
		w.templates.byName = map[string]*ClassTemplate{t.Name: t}
		w.templates.use = map[string]string{database.NPCClassKey(npc.Name): t.Name}
		w.applyTemplateLocked(npc)
	}
	if t := pl.Play.CharmTemplate; t != nil && pl.Play.Charm {
		// the creature it charms by an npccharm row's template (charm())
		if w.templates.byName == nil {
			w.templates.byName = make(map[string]*ClassTemplate)
		}
		w.templates.byName[t.Name] = t
		rule := database.CharmRule{Charmable: true, Template: t.Name}
		w.charmRules = map[string]database.CharmRule{simCharmBeast: rule, simCharmSkeleton: rule}
	}
	w.putNPCLocked(npc)
	w.SpatialIndex.Insert(npc.ServerID, npc.X, npc.Z)
	vs := GetOrCreateVisibility(sess)
	vs.ChannelEntity[0] = npc.ServerID
	vs.ChannelObjectID[0] = simFoeID

	f := &simFight{w: w, sess: sess, p: p, npc: npc, pl: pl, t0: time.Unix(1_900_000_000, 0), rootAt: apart}
	f.sortBook()
	// the hands a switch took off back after its cast, as the server's hook
	// puts a player's back (cast.go handsBackLocked): each member's own
	w.onHandsBack = func(s *session.Session, _ *Player) {
		ms := f.mates
		if ms == nil {
			ms = []*simFight{f}
		}
		for _, m := range ms {
			if m.sess == s {
				m.handsBack()
			}
		}
	}
	return f
}

// simDress puts the kit's hands i on the player (Hands), on what it wears
// but its hands, else its Gear; and its hands' attack types, for a spell's
// required equipment (workbookmore.go): the kit's weapon, a shield (17), an
// off-hand weapon (15) or a bow (20); a kit that names its other hand
// (SimKitFromDB) as it does.
func simDress(p *Player, pl *SimPlayer, i int) {
	if len(pl.Hands) > 0 {
		h := &pl.Hands[i]
		p.Gear = pl.Body.with(h.Gear)
		p.PrimaryType, p.SecondaryType, p.Shield = h.Primary, h.Secondary, 0
		if h.Worn[17] {
			p.Shield = 1
		}
		return
	}
	p.Gear = pl.Gear
	p.PrimaryType = byte(pl.AttackType)
	if pl.Worn[17] {
		p.Shield = 1
	}
	switch {
	case pl.SecondaryType > 0:
		p.SecondaryType = byte(pl.SecondaryType)
	case pl.SecondaryType < 0: // a held item: no weapon
	case pl.Worn[15]:
		p.SecondaryType = 1
	case pl.Worn[20]:
		p.SecondaryType = 7
	}
}

// swing is the swing the player makes with the hands it holds (SwingFor on
// them; a kit with no Hands its Worn's).
func (f *simFight) swing() Swing {
	if len(f.pl.Hands) == 0 {
		return SwingFor(f.p.Class, f.p.Level, f.pl.Worn, f.pl.AttackType != 0, f.pl.AttackType, 0)
	}
	h := &f.pl.Hands[f.hands]
	return SwingFor(f.p.Class, f.p.Level, h.Worn, h.AttackType != 0, h.AttackType, h.Range)
}

// hold switches the player's hands to the kit's Hands i, as a player's
// switch by hand does (the server's own until 2026-11-15, handlers/takeoff.go):
// what they add and their attack types, its stats from them, and a fight's swing from its next round
// (HandsChanged). Any change of hands forgets a switch's ranged weapon (took),
// as the server's applyPlan does; handsFor sets it again after its own.
func (f *simFight) hold(i int) {
	w, p := f.w, f.p
	w.mu.Lock()
	simDress(p, &f.pl, i)
	p.RecalcStats(false)
	w.mu.Unlock()
	f.hands, f.took = i, false
	w.HandsChanged(f.sess, f.swing())
}

// handsFor is a player's switch by hand for a spell its hands do not fit
// (the server made it itself until 2026-11-15, handlers/takeoff.go), when
// that alone would refuse it (CastWantsHands): the first of the kit's other
// Hands that fits it (a kit's first Hands, the ones a switch took off, first). A switch to a ranged weapon from hands
// that held anything remembers them for the way back (back, took: handsBack)
// and marks the spell (CastSpell.HandsBack: a self cast's own switch), as
// the server's does.
func (f *simFight) handsFor(s *CastSpell, target uint32) {
	if len(f.pl.Hands) < 2 || s.Def.ReqEquip == "" || !f.w.CastWantsHands(f.sess, *s, target, f.now) {
		return
	}
	for i := range f.pl.Hands {
		if i != f.hands && f.pl.Hands[i].fits(s.Def.ReqEquip) {
			from := f.hands
			f.hold(i)
			if f.pl.Hands[i].Worn[18] && f.pl.Hands[from].holds() {
				f.back, f.took, s.HandsBack = from, true, true
			}
			return
		}
	}
}

// handsBack is the way back after a cast that wants a ranged weapon (the
// server's own until 2026-11-15, handlers/takeoff.go): the hands a switch
// took off to take up the one it holds taken up again, while it holds that weapon still, nothing
// else changed since (took).
func (f *simFight) handsBack() {
	if f.took && f.pl.Hands[f.hands].Worn[18] {
		f.hold(f.back)
	}
}

// tick is one of the World's ticks, the systems a fight lives in, in the
// tick's order (systems.go tickLocked), then the hands a cast's switch took
// off put back with the lock let go, as Tick does (runHandsBack).
func (f *simFight) tick() {
	f.now = f.now.Add(simTick)
	w := f.w
	w.mu.Lock()
	w.TickCount++
	w.critLandSystem(f.now) // the specials' hits first (critswing.go)
	w.aiSystem(f.now)
	w.templateSystem(f.now) // a templated foe's casts landing (classtemplate.go)
	w.homeSystem(f.now)
	w.attackSystem(f.now)
	w.petSystem(f.now)
	w.castSystem(f.now)
	w.effectSystem(f.now)
	w.regenSystem(f.now)
	w.npcRegenSystem(f.now) // pets', and a creature's out of its fight (npcregen.go)
	w.mu.Unlock()
	w.runHandsBack()
	f.sess.Queue().GetPending() // what was sent: no one reads it
}

func (f *simFight) run(limit time.Duration) SimResult {
	w, p, npc := f.w, f.p, f.npc
	// before the fight: its buffs and its pet, then a rest to full, timed
	// to end as the fight begins (a two-minute buff is still on)
	f.now = f.t0.Add(-f.prepTime() - time.Second)
	if f.pl.Play.Buffs {
		f.castBuffs()
	}
	var pet *NPC
	switch {
	case f.pl.Play.Charm:
		if pet = f.charm(); pet != nil && f.pl.Play.Buffs {
			f.buffCharmed()
		}
	case f.pl.Play.Pet:
		if pet = f.summon(); pet != nil && f.pl.Play.Buffs {
			f.buffPet(pet)
		}
	}
	for f.now.Before(f.t0) {
		f.tick()
	}
	if f.hands != 0 {
		f.hold(0) // a buff's switch: its fighting hands taken up again for the pull
	}
	w.mu.Lock()
	p.HP, p.Power = p.MaxHPNow(), p.MaxPowerNow()
	if pet != nil {
		pet.HP = pet.MaxHP
		// the pet beside the NPC; an owner that does not fight hand to hand
		// stands off
		ox, oz := pet.X, pet.Z
		pet.X, pet.Y, pet.Z = npc.X+3, npc.Y, npc.Z
		w.SpatialIndex.Update(pet.ServerID, ox, oz, pet.X, pet.Z)
		if !f.pl.Play.Melee {
			ox, oz = p.X, p.Z
			p.X = npc.X + simOwnerAt
			w.SpatialIndex.Update(p.ServerID, ox, oz, p.X, p.Z)
		}
	}
	w.mu.Unlock()

	// the pull: the NPC fights whoever opens (a rooting caster's root is
	// its pull)
	opener := p.ServerID
	if pet != nil {
		opener = pet.ServerID
		w.PetCommand(f.sess, petCmdAttack, simFoeID, f.now)
	}
	if !f.pl.Play.Root {
		w.mu.Lock()
		w.addThreatLocked(npc, opener, 1)
		w.mu.Unlock()
	}
	if f.pl.Play.Melee {
		f.engage()
	}
	maxHP := npc.MaxHP
	low, petLow := p.HP, 0
	if pet != nil {
		petLow = pet.HP
	}
	for f.now.Sub(f.t0) < limit {
		f.tick()
		w.mu.RLock()
		done := npc.Dead || p.IsDead()
		low = min(low, max(p.HP, 0))
		if pet != nil {
			petLow = min(petLow, max(pet.HP, 0))
		}
		w.mu.RUnlock()
		if done {
			break
		}
		f.play(pet)
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	r := SimResult{Won: npc.Dead, Died: p.IsDead(), Time: f.now.Sub(f.t0), HP: p.HP, MaxHP: p.MaxHPNow(),
		Power: p.Power, MaxPower: p.MaxPowerNow(), NPCHP: npc.HP, NPCMaxHP: maxHP, Casts: f.casts, Debuffs: f.debuffCasts, LowHP: low}
	if pet != nil {
		r.HadPet, r.PetDied, r.PetHP, r.PetMaxHP, r.PetLevel = true, pet.Dead || pet.HP <= 0, pet.HP, pet.MaxHP, pet.Level
		r.PetLowHP = petLow
	}
	return r
}

// SimReset is a fight broken off (SimulateReset): the NPC's and the
// player's shares of their hit points then, how long the NPC took to be
// whole again (0: never in the time given), and the player's share then.
type SimReset struct {
	Ended                bool // the fight ended (a death) before the break
	NPCShare, HPShare    float64
	Whole                time.Duration
	HPShareWhenNPCWhole  float64
	PowerShareWhenWhole  float64
	PowerShareAtTheBreak float64
}

// SimulateReset fights as SimulateFight for after, then the player runs
// out of the NPC's reach for good (past npcGiveUp: it gives up, goes home
// and heals out of its fight, npcregen.go) and rests; it reports how long
// the NPC took to be whole again, at most limit.
func SimulateReset(pl SimPlayer, foe SimNPC, b *Balance, seed int64, after, limit time.Duration) SimReset {
	simMu.Lock()
	defer simMu.Unlock()
	rng := rand.New(rand.NewSource(seed))
	restore := simDice(rng)
	defer restore()
	out := log.Writer()
	log.SetOutput(io.Discard)
	defer log.SetOutput(out)

	f := newSimFight(pl, foe, b)
	f.run(after)
	w, p, npc := f.w, f.p, f.npc
	w.mu.Lock()
	r := SimReset{Ended: npc.Dead || p.IsDead(), NPCShare: float64(npc.HP) / float64(max(npc.MaxHP, 1)),
		HPShare: float64(p.HP) / float64(max(p.MaxHPNow(), 1)), PowerShareAtTheBreak: float64(p.Power) / float64(max(p.MaxPowerNow(), 1))}
	if r.Ended {
		w.mu.Unlock()
		return r
	}
	p.disengage()
	p.AutoAttack = false
	ox, oz := p.X, p.Z
	p.X += 2 * npcGiveUp
	w.SpatialIndex.Update(p.ServerID, ox, oz, p.X, p.Z)
	w.mu.Unlock()
	start := f.now
	for f.now.Sub(start) < limit {
		f.tick()
		w.mu.RLock()
		whole := npc.HP >= npc.MaxHP
		w.mu.RUnlock()
		if whole {
			r.Whole = f.now.Sub(start)
			break
		}
	}
	w.mu.RLock()
	r.HPShareWhenNPCWhole = float64(p.HP) / float64(max(p.MaxHPNow(), 1))
	r.PowerShareWhenWhole = float64(p.Power) / float64(max(p.MaxPowerNow(), 1))
	w.mu.RUnlock()
	return r
}

// castLands is how long from its start the player's cast of the spell takes to land: its cast time and
// castLand, or its visual's fxland hit (fxland.go) as the server's StartCast times it.
func (f *simFight) castLands(s *CastSpell) time.Duration {
	f.w.mu.RLock()
	defer f.w.mu.RUnlock()
	return s.CastTime + f.w.landAfterLocked(f.p, s)
}

// castSpan is how long the simulator waits on a cast it began: its landing (castLands) and castBusy.
func (f *simFight) castSpan(s *CastSpell) time.Duration { return f.castLands(s) + castBusy }

// prepTime is how long the buffs and the pet take to cast before the fight.
func (f *simFight) prepTime() time.Duration {
	var d time.Duration
	if f.pl.Play.Buffs {
		for _, s := range f.buffs() {
			d += f.castSpan(&s) + simTick
		}
	}
	if f.pl.Play.Pet {
		var pet time.Duration
		for i := range f.pl.Spells {
			if s := &f.pl.Spells[i]; simRole(s) == roleSummon {
				pet = max(pet, f.castSpan(s)+simTick)
			}
		}
		d += pet
		if f.pl.Play.Buffs {
			for _, s := range f.petMarks() {
				d += f.castSpan(&s) + simTick
			}
		}
	}
	if f.pl.Play.Charm {
		if s := f.charmSpell(); s != nil {
			d += f.castSpan(s) + simTick
		}
	}
	return d
}

// charmSpell is the book's best charm for a creature of CharmDiff levels from
// the player: the highest whose cap takes it, nil for none.
func (f *simFight) charmSpell() *CastSpell {
	level := max(f.p.Level+f.pl.Play.CharmDiff, 1)
	var best *CastSpell
	for i := range f.pl.Spells {
		s := &f.pl.Spells[i]
		if s.Def.Charms() && s.Level <= f.p.Level && charmMaxLevel(s) >= level && (best == nil || s.Level > best.Level) {
			best = s
		}
	}
	return best
}

// SimCharmable is whether the kit's book has a charm that takes a creature
// diff levels from its own.
func SimCharmable(pl SimPlayer, diff int) bool {
	f := &simFight{p: &Player{Level: pl.Level}, pl: pl}
	f.pl.Play.CharmDiff = diff
	return f.charmSpell() != nil
}

// charm charms a creature of CharmDiff levels from the player beside it
// (SimPlay.Charm) and gives back the pet it makes: nil when no charm takes
// it or eight in a row are resisted.
func (f *simFight) charm() *NPC {
	best := f.charmSpell()
	if best == nil {
		return nil
	}
	w, p := f.w, f.p
	name := simCharmBeast
	if best.Def.undeadOnly() {
		name = simCharmSkeleton // undead by its name (undead.go)
	}
	level := max(p.Level+f.pl.Play.CharmDiff, 1)
	vs := GetOrCreateVisibility(f.sess)
	for try := range 8 {
		id := EntityID(6001 + try)
		rec := &database.NPCRecord{ID: int(id), NPCName: name, NPCLevel: level, NPCType: 0x0100,
			XCoord: p.X - 3, YCoord: p.Y, ZCoord: p.Z, Size: 1}
		w.mu.Lock()
		c := NPCFromRecord(rec, 0, nil)
		w.applyNPCSettingsLocked(c)
		w.putNPCLocked(c)
		w.SpatialIndex.Insert(c.ServerID, c.X, c.Z)
		vs.ChannelEntity[1], vs.ChannelObjectID[1] = c.ServerID, simCharmID+uint32(try)
		p.Power = p.MaxPowerNow()
		w.mu.Unlock()
		if !w.StartCast(f.sess, *best, simCharmID+uint32(try), f.now) {
			return nil
		}
		for range int(f.castSpan(best) / simTick) {
			f.tick()
		}
		w.mu.Lock()
		pet := w.petOfLocked(p)
		if pet == nil {
			// resisted: it comes at its caster; let it be (gone) and try
			// another, the charm's lockout waited out (time not counted)
			w.dropAggroLocked(c.ServerID)
			w.removeNPCLocked(c)
			p.HP = p.MaxHPNow()
			p.Lockouts = nil
		}
		w.mu.Unlock()
		if pet != nil {
			f.charmObj = simCharmID + uint32(try)
			return pet
		}
	}
	return nil
}

// engage presses the attack button at the NPC, and holds it.
func (f *simFight) engage() {
	f.w.EngageAttack(f.sess, simFoeID, f.swing(), f.now)
	f.w.mu.Lock()
	f.p.AutoAttack = true
	f.w.mu.Unlock()
}

// spellRole is what the simulated player uses a spell for.
type spellRole int

const (
	roleNone spellRole = iota
	roleNuke
	roleHeal
	rolePetHeal
	roleBuff
	roleSummon
	roleDebuff
)

// simRole is what a spell is to the simulator: a harmful spell at a target
// that does damage is a nuke (a damage over time one too, a life tap); one
// that does none but lowers a stat that counts in a creature's fights a
// debuff (simDebuffs); a beneficial one that gives hit points a heal (scope
// 3: the pet's); a lasting beneficial one with no form, gate, summoning,
// invisibility or price a buff; a summoning a pet's.
func simRole(s *CastSpell) spellRole {
	d := &s.Def
	if d.Summons() {
		return roleSummon
	}
	if d.Charms() || d.FormKind != FormNone || d.Resurrects() > 0 || d.UndeadOnly {
		return roleNone
	}
	var damage, heal, lasting, bad bool
	for _, e := range d.Effects {
		switch e.Kind {
		case EffectHP, EffectHPTick:
			if e.Self && e.Amount < 0 {
				bad = true // a pact's price
			} else if e.Amount < 0 {
				damage = true
			} else if e.Amount > 0 {
				heal = true
			}
		case EffectGate, EffectInvis, EffectPowerCap, EffectIllusion, EffectEndIllusion, EffectHPCap, EffectStatPin:
			bad = true
		case EffectStat, EffectShield, EffectDefProc, EffectProc:
			lasting = true
		}
	}
	switch {
	case d.Harmful:
		if damage && s.Scope == 1 {
			return roleNuke
		}
		if s.Scope == 1 && simDebuffs(d) {
			return roleDebuff
		}
	case bad:
	case heal && s.Scope == 3:
		return rolePetHeal
	case heal && s.Scope != 3 && (d.Duration <= 0 || !lasting):
		return roleHeal
	case lasting && d.Duration >= 30*time.Second && s.Scope != 3:
		return roleBuff
	}
	return roleNone
}

// simDebuffs is whether a harmful spell's lasting part lowers its target's
// stats that count in a creature's fights (the user, 2026-11-01: "make the
// sim cast pure debuffs too"; pet.go's creatureMods): STR, DEX, AGI, AC, its
// maximum hit points, a resist (its caster's nukes then land more often:
// workbook.go's npcResistKindPct) or a melee kind (workbookmore.go). Not STA,
// WIS, INT or CHA, which count for nothing on a creature, nor a pact's price
// on its caster.
func simDebuffs(d *SpellDef) bool {
	if d.Duration <= 0 {
		return false
	}
	for _, e := range d.Effects {
		if e.Kind != EffectStat || e.Self || e.Amount >= 0 {
			continue
		}
		if e.Drain != DrainNone {
			return true // a drain: its caster gains what its target loses (lifetap.go), whatever the stat
		}
		switch e.Stat {
		case StatStr, StatDex, StatAgi, StatAC, StatMaxHP, StatFR, StatCR, StatPR, StatDR, StatLR, StatAR,
			StatPierce, StatBlunt, StatSlash, StatRanged:
			return true
		}
	}
	return false
}

// simDamage is what a cast of the spell does to its target from this
// caster, on average: its hit, and its ticks over its duration.
func simDamage(s *CastSpell, p *Player) float64 {
	var n float64
	for _, e := range s.Def.Effects {
		if e.Self || e.Amount >= 0 || (e.Kind != EffectHP && e.Kind != EffectHPTick) {
			continue
		}
		v := -float64(e.Amount+e.AmountMax) / 2
		if e.Scale != StatNone && e.ScalePct != 0 {
			v += float64(p.StatNow(e.Scale) * e.ScalePct / 100)
		}
		if e.Cap > 0 {
			v = min(v, float64(e.Cap))
		}
		if e.Kind == EffectHPTick {
			v *= float64(simTicks(s))
		}
		n += v
	}
	return n
}

// simHeal is what a cast heals, on average, as simDamage.
func simHeal(s *CastSpell, p *Player) float64 {
	var n float64
	for _, e := range s.Def.Effects {
		if e.Self || e.Amount <= 0 || (e.Kind != EffectHP && e.Kind != EffectHPTick) {
			continue
		}
		v := float64(e.Amount+e.AmountMax) / 2
		if e.Scale != StatNone && e.ScalePct != 0 {
			v += float64(p.StatNow(e.Scale) * e.ScalePct / 100)
		}
		if e.Kind == EffectHPTick {
			v *= float64(simTicks(s))
		}
		n += v
	}
	return n
}

// simTicks is how many ticks a spell's per-tick part lands.
func simTicks(s *CastSpell) int {
	if s.Def.Ticks > 0 {
		return s.Def.Ticks
	}
	dur := s.Def.Duration
	if dur <= 0 {
		dur = tickDuration
	}
	return max(int(dur/effectTick), 1)
}

// lockoutOf is how long a cast keeps the spell from being cast again.
func lockoutOf(s *CastSpell) time.Duration {
	return s.CastTime + s.Recast + castLockoutExtra
}

// sortBook sorts the book into what the player's hands use: the nukes by
// damage a second of their lockout, the heals by what they heal.
func (f *simFight) sortBook() {
	p := f.p
	for _, s := range f.pl.Spells {
		switch simRole(&s) {
		case roleNuke:
			f.nukes = append(f.nukes, s)
		case roleHeal:
			f.heals = append(f.heals, s)
		case rolePetHeal:
			f.petHeals = append(f.petHeals, s)
		case roleDebuff:
			f.debuffs = append(f.debuffs, s)
		}
	}
	// the highest of each debuff's line (only the best of a line counts on a
	// creature: creatureMods), the highest lines first
	sort.SliceStable(f.debuffs, func(i, j int) bool { return f.debuffs[i].Level > f.debuffs[j].Level })
	best := f.debuffs[:0]
	for _, s := range f.debuffs {
		line, dup := BuffLine(&s), false
		for _, b := range best {
			if sameLine(BuffLine(&b), line) {
				dup = true
				break
			}
		}
		if !dup {
			best = append(best, s)
		}
	}
	// only what helps this player (debuffHelps), so that it spends no power
	// or cast time on what changes nothing in its fight
	f.debuffs = best[:0]
	for _, s := range best {
		if f.debuffHelps(&s) {
			f.debuffs = append(f.debuffs, s)
		}
	}
	for _, s := range f.pl.Spells {
		if simRoots(&s) {
			f.roots = append(f.roots, s)
		}
	}
	sort.SliceStable(f.roots, func(i, j int) bool { return simRootBefore(&f.roots[i], &f.roots[j]) })
	rate := func(s *CastSpell) float64 { return simDamage(s, p) / lockoutOf(s).Seconds() }
	sort.SliceStable(f.nukes, func(i, j int) bool { return rate(&f.nukes[i]) > rate(&f.nukes[j]) })
	sort.SliceStable(f.heals, func(i, j int) bool { return simHeal(&f.heals[i], p) > simHeal(&f.heals[j], p) })

	sort.SliceStable(f.petHeals, func(i, j int) bool { return simHeal(&f.petHeals[i], p) > simHeal(&f.petHeals[j], p) })
	if len(f.heals) > 0 {
		f.reserve = f.heals[0].PowerCost
	}
}

// simBuffLine is a buff's line as the server takes it (buffline.go: only
// the best of a line counts), else what its effects change.
func simBuffLine(s *CastSpell) string {
	if l := BuffLine(s); l != "" {
		return l
	}
	var keys []string
	for _, e := range s.Def.Effects {
		keys = append(keys, fmt.Sprintf("%d.%d", e.Kind, e.Stat))
	}
	sort.Strings(keys)
	return fmt.Sprint(s.Scope == 3, keys)
}

// SimBuffLines is a book's buff lines (BuffLine) and the spells of each, by
// level: what only the best of counts.
func SimBuffLines(book []CastSpell) map[string][]CastSpell {
	out := map[string][]CastSpell{}
	for _, s := range book {
		if l := BuffLine(&s); l != "" {
			out[l] = append(out[l], s)
		}
	}
	for _, ss := range out {
		sort.SliceStable(ss, func(i, j int) bool { return ss[i].Level < ss[j].Level })
	}
	return out
}

// buffs is the book's buffs, the highest of each line.
func (f *simFight) buffs() []CastSpell {
	best := map[string]int{}
	var out []CastSpell
	for _, s := range f.pl.Spells {
		if simRole(&s) != roleBuff {
			continue
		}
		k := simBuffLine(&s)
		if i, ok := best[k]; ok {
			if s.Level >= out[i].Level {
				out[i] = s
			}
			continue
		}
		best[k] = len(out)
		out = append(out, s)
	}
	return out
}

// castBuffs casts the buffs on the player, one after another (a charm's
// procs wait for the creature: procsForCharm; a damage shield for another,
// in a pet's play, waits for the pet: petShield).
func (f *simFight) castBuffs() {
	for _, s := range f.buffs() {
		if f.procsForCharm(&s) || f.petShield(&s) {
			continue
		}
		f.w.mu.Lock()
		f.p.Power = f.p.MaxPowerNow()
		f.w.mu.Unlock()
		target := uint32(0xFFFFFFFF)
		if s.Scope == 1 {
			target = simMe
		}
		f.handsFor(&s, target)
		if f.w.StartCast(f.sess, s, target, f.now) {
			for range int(f.castSpan(&s) / simTick) {
				f.tick()
			}
		}
	}
}

// petShield is whether a buff of the book goes on the summoned pet rather
// than on the player: a damage shield cast on another (its target's) in a
// pet's play, as a magician puts its Searing Aura on the pet that tanks. On
// its owner, standing off, it answers only the hits that come to it, each
// a hit of the owner's and its hate (dshield.go), which pulls the creature
// off the pet: at every hit (the workbook's damage shields as shields,
// 2026-11-04) a magician of 60 with its pet then lost even fights it had
// won every time.
func (f *simFight) petShield(s *CastSpell) bool {
	return f.pl.Play.Pet && s.Scope == 1 && !s.Def.Harmful && s.Def.hasShield()
}

// petMarks is the book's pet buffs with a damage shield, the highest of
// each line: a magician's Marks, which it puts on its pet (a pet's own
// spell, Scope 3; the simulator casts no other pet buff, simRole leaving
// them out of roleBuff, so every other class's fit stands as it was).
func (f *simFight) petMarks() []CastSpell {
	if !f.pl.Play.Pet {
		return nil
	}
	best := map[string]int{}
	var out []CastSpell
	for _, s := range f.pl.Spells {
		if s.Scope != 3 || s.Level > f.p.Level || s.Def.Harmful || !s.Def.hasShield() || s.Def.Duration < 30*time.Second {
			continue
		}
		k := simBuffLine(&s)
		if i, ok := best[k]; ok {
			if s.Level >= out[i].Level {
				out[i] = s
			}
			continue
		}
		best[k] = len(out)
		out = append(out, s)
	}
	return out
}

// buffPet casts the book's damage shields for another (petShield) and its
// pet buffs with one (petMarks) on the pet the summoning made, one after
// another, the pet on the player's channel 2 as simPetID.
func (f *simFight) buffPet(pet *NPC) {
	vs := GetOrCreateVisibility(f.sess)
	f.w.mu.Lock()
	vs.ChannelEntity[2], vs.ChannelObjectID[2] = pet.ServerID, simPetID
	f.w.mu.Unlock()
	var on []CastSpell
	for _, s := range f.buffs() {
		if f.petShield(&s) {
			on = append(on, s)
		}
	}
	for _, s := range append(on, f.petMarks()...) {
		f.w.mu.Lock()
		f.p.Power = f.p.MaxPowerNow()
		f.w.mu.Unlock()
		if f.w.StartCast(f.sess, s, simPetID, f.now) {
			for range int(f.castSpan(&s) / simTick) {
				f.tick()
			}
		}
	}
}

// procsForCharm is whether a buff of the book goes on the charmed creature
// rather than on the player: a weapon proc that can be cast on another (its
// own target's or a group's) in a charm's play (SimPlay.Charm, unless
// CharmProcsOff), which a player who stands off would never use.
func (f *simFight) procsForCharm(s *CastSpell) bool {
	return f.pl.Play.Charm && !f.pl.Play.CharmProcsOff && s.Scope != 0 && s.Def.hasProc()
}

// buffCharmed casts the book's procs on the creature it charmed, as an
// enchanter puts its Chaotic line on its charm: at the creature (a group's
// form reaches it too, enchanter.go's groupProcPetsLocked), one after
// another.
func (f *simFight) buffCharmed() {
	for _, s := range f.buffs() {
		if !f.procsForCharm(&s) {
			continue
		}
		f.w.mu.Lock()
		f.p.Power = f.p.MaxPowerNow()
		f.w.mu.Unlock()
		target := f.charmObj
		if s.Scope != 1 {
			target = 0xFFFFFFFF
		}
		if f.w.StartCast(f.sess, s, target, f.now) {
			for range int(f.castSpan(&s) / simTick) {
				f.tick()
			}
		}
	}
}

// summon casts the highest summoning of the book and gives back its pet.
func (f *simFight) summon() *NPC {
	var best *CastSpell
	for i := range f.pl.Spells {
		s := &f.pl.Spells[i]
		if f.pl.Play.PetSpell != 0 {
			if s.SpellID == f.pl.Play.PetSpell {
				best = s
			}
			continue
		}
		if simRole(s) == roleSummon && s.Level <= f.p.Level && (best == nil || s.Level > best.Level) {
			best = s
		}
	}
	if best == nil {
		return nil
	}
	// a body for it to wear: the creature it names, its class's stand-in
	f.w.mu.Lock()
	for i, name := range []string{best.Name, petSpellName(best.Name), best.Def.Pet, petClassStandIn[f.p.Class]} {
		if name == "" {
			continue
		}
		id := EntityID(7000 + i)
		f.w.putNPCLocked(&NPC{ServerID: id, Name: name, Level: 1, ModelID: 0x1BBB898C, Size: 1, NPCType: 0x80, X: 40000, Z: 40000})
	}
	f.p.Power = f.p.MaxPowerNow()
	f.w.mu.Unlock()
	if !f.w.StartCast(f.sess, *best, 0xFFFFFFFF, f.now) {
		return nil
	}
	for range int(f.castSpan(best) / simTick) {
		f.tick()
	}
	f.w.mu.RLock()
	defer f.w.mu.RUnlock()
	return f.w.petOfLocked(f.p)
}

// ready is whether the spell is out of its lockout and paid for, with
// keep power left over.
func (f *simFight) ready(s *CastSpell, keep int) bool {
	p := f.p
	if p.Power < s.PowerCost+keep {
		return false
	}
	for _, l := range p.Lockouts {
		if l.spellID == s.SpellID && f.now.Before(l.until) {
			return false
		}
	}
	return true
}

// onFoe is whether the spell's lasting part is still on the NPC.
func (f *simFight) onFoe(s *CastSpell) bool {
	for _, ae := range f.npc.Effects {
		if ae.SpellID == s.SpellID && f.now.Before(ae.Until) {
			return true
		}
	}
	return false
}

// debuffHelps is whether a debuff changes something in this player's fight,
// as a player picks what to cast: STR, DEX or the maximum always (the
// creature's hits, its hit points), AC, AGI or a melee kind only when the
// creature is hit in melee (the player, its pet or its group), a resist only
// when one of the player's own nukes rolls on it.
func (f *simFight) debuffHelps(s *CastSpell) bool {
	melee := f.pl.Play.Melee || f.pl.Play.Pet || len(f.mates) > 1
	for _, e := range s.Def.Effects {
		if e.Kind != EffectStat || e.Self || e.Amount >= 0 {
			continue
		}
		if e.Drain != DrainNone {
			return true // what it drains is its caster's (the user: shadow knights "buff and debuff")
		}
		switch e.Stat {
		case StatStr, StatDex, StatMaxHP:
			return true
		case StatAC, StatAgi, StatPierce, StatBlunt, StatSlash, StatRanged:
			if melee {
				return true
			}
		case StatFR, StatCR, StatPR, StatDR, StatLR, StatAR:
			for _, n := range f.nukes {
				for _, ne := range n.Def.Effects {
					if ne.Resist == e.Stat {
						return true
					}
				}
			}
		}
	}
	return false
}

// castDebuff casts the first debuff of the book that is worth it now
// (debuffNow) and whose line is not on the NPC, and reports whether it
// began.
func (f *simFight) castDebuff(pet *NPC, cast func(CastSpell, uint32) bool) bool {
	w := f.w
	for _, s := range f.debuffs {
		if f.pl.Play.Root && s.CastTime > simRootLongCast {
			continue
		}
		w.mu.RLock()
		ok := f.debuffNow(&s) && f.ready(&s, f.reserve) && !f.lineOnFoe(&s) && f.keepsHate(pet, &s)
		w.mu.RUnlock()
		if ok && cast(s, simFoeID) {
			f.debuffCasts++
			if f.debuffed == nil {
				f.debuffed = map[int]bool{}
			}
			f.debuffed[s.SpellID] = true
			f.nextDebuff = f.now.Add(simDebuffEvery)
			return true
		}
	}
	return false
}

// simDebuffEvery is how long a player lets its nukes go between two debuffs
// (one resisted too): a player weaves them in, and a fight that is a race of
// taps is not spent on them (ours).
const simDebuffEvery = 12 * time.Second

// A fight is a long one, worth a player's debuffs, when at the pace the NPC
// has lost its hit points since the fight began (seen from simDebuffLook
// on) what it has left takes simLongFight or more; a race (a shadow
// knight's taps against a yellow, over in 12 s) is not spent on them. Ours:
// no record of how players debuffed.
const (
	simDebuffLook = 10 * time.Second
	simLongFight  = 45 * time.Second
)

// longFight is whether the fight has simLongFight left at its pace so far.
func (f *simFight) longFight() bool {
	if len(f.debuffs) == 0 || f.now.Before(f.nextDebuff) {
		return false
	}
	el := f.now.Sub(f.t0)
	if el < simDebuffLook {
		return false
	}
	w := f.w
	w.mu.RLock()
	defer w.mu.RUnlock()
	lost := f.npc.MaxHP - f.npc.HP
	if lost <= 0 {
		return true // nothing taken off it yet: a long fight
	}
	left := time.Duration(float64(el) * float64(f.npc.HP) / float64(lost))
	return left >= simLongFight
}

// debuffNow is whether the player casts a debuff now, as a player spends
// its power: only on a foe of a higher level
// (an even, blue or green fight is over before a debuff pays), once, and
// again when it has worn off only while the player has half its power and
// the foe half its hit points left. Ours: no record of how players debuffed.
func (f *simFight) debuffNow(s *CastSpell) bool {
	if f.npc.Level <= f.p.Level {
		return false
	}
	if !f.debuffed[s.SpellID] {
		return true
	}
	return f.p.Power*2 >= f.p.MaxPowerNow() && f.npc.HP*2 >= f.npc.MaxHP
}

// lineOnFoe is whether the spell's lasting part, or another of its line, is
// on the NPC (a debuff's: only the best of a line counts on a creature).
func (f *simFight) lineOnFoe(s *CastSpell) bool {
	if f.onFoe(s) {
		return true
	}
	line := BuffLine(s)
	for _, ae := range f.npc.Effects {
		if sameLine(ae.Line, line) && f.now.Before(ae.Until) {
			return true
		}
	}
	return false
}

// play is the player's hands for a tick: a heal when low, else in a long
// fight (longFight) a debuff of its book whose line is not on the NPC when
// it is worth it (debuffNow), else its best nuke that is up, else nothing
// (the attack button stays held).
func (f *simFight) play(pet *NPC) {
	if !f.pl.Play.Spells {
		return
	}
	w, p := f.w, f.p
	w.mu.RLock()
	busy := p.Casting != nil && f.now.Before(p.Casting.ends)
	low := float64(p.HP) <= f.healAt()*float64(p.MaxHPNow())
	petLow := pet != nil && !pet.Dead && pet.HP*2 <= pet.MaxHP
	w.mu.RUnlock()
	if busy {
		return
	}
	cast := func(s CastSpell, target uint32) bool {
		f.handsFor(&s, target) // the server's switch for its required equipment
		if w.StartCast(f.sess, s, target, f.now) {
			f.casts++
			return true
		}
		return false
	}
	healOn := uint32(simMe)
	if f.mates != nil {
		// in a group: the member lowest on hit points (balancegroup.go)
		w.mu.RLock()
		healOn, low = f.lowestMate()
		w.mu.RUnlock()
	}
	if low {
		for _, s := range f.heals {
			w.mu.RLock()
			ok := f.ready(&s, 0)
			w.mu.RUnlock()
			if ok && cast(s, healOn) {
				return
			}
		}
	}
	if petLow {
		for _, s := range f.petHeals {
			w.mu.RLock()
			ok := f.ready(&s, 0)
			w.mu.RUnlock()
			if ok && cast(s, 0xFFFFFFFF) {
				return
			}
		}
	}
	if pet != nil && f.now.Sub(f.t0) < 3*time.Second {
		return // the pet's hate first
	}
	if f.pl.Play.Root && f.rootPlay(cast) {
		return
	}
	if f.longFight() && f.castDebuff(pet, cast) {
		return // a long fight's debuffs first (debuffNow, longFight)
	}
	for _, s := range f.nukes {
		if f.pl.Play.Root && s.CastTime > simRootLongCast {
			continue // a rooting caster keeps its hands free for the next root
		}
		w.mu.RLock()
		ok := f.ready(&s, f.reserve) && !f.onFoe(&s) && f.keepsHate(pet, &s)
		w.mu.RUnlock()
		if ok && cast(s, simFoeID) {
			return
		}
	}
}

// simRoots is whether a spell roots its target: cast at one, its line's
// root.
func simRoots(s *CastSpell) bool {
	if !s.Def.Harmful || s.Scope != 1 {
		return false
	}
	for _, e := range s.Def.Effects {
		if e.Kind == EffectRoot {
			return true
		}
	}
	return false
}

// simRootBefore is whether a rooting caster takes root a before b: one that
// holds through a hit first (the workbook's roots end on contact: a rooting
// caster's own nuke frees the creature, so it would root again at every
// cast, 210 power a time for a wizard's Arcane Shackles at 45), then the
// highest.
func simRootBefore(a, b *CastSpell) bool {
	if a.Def.DispelOnContact != b.Def.DispelOnContact {
		return b.Def.DispelOnContact
	}
	return a.Level > b.Level
}

// simRootAt is how far off its NPC a rooting caster stands: simRootRange,
// or a step inside the reach of its farthest-reaching root that holds
// through a hit when none reaches that far (a wizard's Arcane Bindings-Wiz,
// 15: the one of its roots that holds); a root of no more than a melee
// reach (the alchemist's Adhesives, 4.5) is cast from where the caster is
// or not at all, never walked to.
func simRootAt(book []CastSpell) float32 {
	at := float32(0)
	for i := range book {
		if s := &book[i]; simRoots(s) && !s.Def.DispelOnContact && s.Range-1 >= simRootNear {
			at = max(at, min(simRootRange, s.Range-1))
		}
	}
	if at == 0 {
		return simRootRange
	}
	return at
}

// SimHasRoot is whether the kit's book has a root.
func SimHasRoot(pl SimPlayer) bool {
	for i := range pl.Spells {
		if simRoots(&pl.Spells[i]) {
			return true
		}
	}
	return false
}

// rootPlay is a rooting caster's hands for a tick (SimPlay.Root): it waits
// out its step back, roots a free NPC, and steps back from a held one that
// is near. It reports whether its hands were busy.
func (f *simFight) rootPlay(cast func(CastSpell, uint32) bool) bool {
	w, p, npc := f.w, f.p, f.npc
	if f.now.Before(f.moveUntil) {
		return true
	}
	w.mu.RLock()
	rooted := npc.rooted(f.now)
	d := distXZ(p.X, p.Z, npc.X, npc.Z)
	w.mu.RUnlock()
	if !rooted {
		if f.now.Before(f.rootLands) {
			return false // one on its way
		}
		for _, s := range f.roots {
			w.mu.RLock()
			ok := f.ready(&s, 0)
			w.mu.RUnlock()
			if ok && cast(s, simFoeID) {
				f.rootLands = f.now.Add(f.castLands(&s))
				return true
			}
		}
		return false // no root up: its spells, the NPC on its way
	}
	at := f.rootAt
	if d >= at-1 {
		return false
	}
	// held and near: back to its distance off it (simRootAt), at its run
	w.mu.Lock()
	ox, oz := p.X, p.Z
	if d < 0.01 {
		p.X = npc.X + at
	} else {
		p.X = npc.X + (p.X-npc.X)/d*at
		p.Z = npc.Z + (p.Z-npc.Z)/d*at
	}
	w.SpatialIndex.Update(p.ServerID, ox, oz, p.X, p.Z)
	speed := float64(p.SpeedNow())
	w.mu.Unlock()
	f.moveUntil = f.now.Add(time.Duration(float64(at-d) / max(speed, 1) * float64(time.Second)))
	return true
}

// keepsHate is whether a cast leaves its pet the NPC's foe, as a pet's owner
// plays (its hate under four fifths of the pet's after the spell's damage):
// a pet class lets its pet hold the NPC, and its spells wait for the pet's
// hate to build. With no pet alive, any cast does.
func (f *simFight) keepsHate(pet *NPC, s *CastSpell) bool {
	if pet == nil || pet.Dead {
		return true
	}
	mine := float64(f.npc.Threats[f.p.ServerID]) + simDamage(s, f.p)
	return mine <= 0.8*float64(f.npc.Threats[pet.ServerID])
}

func (f *simFight) healAt() float64 {
	if f.pl.Play.HealAt > 0 {
		return f.pl.Play.HealAt
	}
	return 0.5
}

// SimCell is the fights of one kit against NPCs Diff levels above it.
type SimCell struct {
	Class, Level, Diff int
	Pet                bool
	Fights, Won, Died  int
	// HPLeft is the mean share of hit points left in the fights won, Secs
	// the mean length of those fights; PetHPLeft the pet's share in them (a
	// pet that died 0): with a pet out the pet takes the fight's blows
	HPLeft, Secs float64
	PetHPLeft    float64
	// LowLeft is the mean of the least share of hit points the player had in
	// each fight won (its low point; SimResult.LowHP), PetLowLeft its pet's
	// (SimResult.PetLowHP; a pet that died 0)
	LowLeft, PetLowLeft float64
	PetDied             int
}

// WinShare is the share of the fights won.
func (c SimCell) WinShare() float64 {
	if c.Fights == 0 {
		return 0
	}
	return float64(c.Won) / float64(c.Fights)
}

// SimCellOf fights the kit against an NPC of its level plus diff, fights
// times, the seeds counting up from seed.
func SimCellOf(pl SimPlayer, foe SimNPC, diff int, b *Balance, fights int, seed int64, limit time.Duration) SimCell {
	c := SimCell{Class: pl.Class, Level: pl.Level, Diff: diff, Pet: pl.Play.Pet, Fights: fights}
	foe.Level = max(pl.Level+diff, 1)
	for i := range fights {
		r := SimulateFight(pl, foe, b, seed+int64(i), limit)
		if r.Won {
			c.Won++
			c.HPLeft += r.HPShare()
			c.LowLeft += r.LowShare()
			c.Secs += r.Time.Seconds()
			if r.HadPet && !r.PetDied && r.PetMaxHP > 0 {
				c.PetHPLeft += float64(r.PetHP) / float64(r.PetMaxHP)
				c.PetLowLeft += float64(r.PetLowHP) / float64(r.PetMaxHP)
			}
		}
		if r.Died {
			c.Died++
		}
		if r.PetDied {
			c.PetDied++
		}
	}
	if c.Won > 0 {
		c.HPLeft /= float64(c.Won)
		c.LowLeft /= float64(c.Won)
		c.Secs /= float64(c.Won)
		c.PetHPLeft /= float64(c.Won)
		c.PetLowLeft /= float64(c.Won)
	}
	return c
}

// ArchetypeName is a class's archetype as the defence and offence tables
// have it: tank, melee, priest or caster.
func ArchetypeName(class int) string {
	return [...]string{archTank: "tank", archMelee: "melee", archPriest: "priest", archCaster: "caster"}[archetypeOf(class)]
}

// SimHasPet is whether the kit's book has a summoning.
func SimHasPet(pl SimPlayer) bool {
	for i := range pl.Spells {
		if simRole(&pl.Spells[i]) == roleSummon {
			return true
		}
	}
	return false
}
