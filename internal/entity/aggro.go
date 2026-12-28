package entity

import (
	"fmt"
	"log"
	"math"
	"sync"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
)

// Aggro: a creature attacks a player who comes near it (the user, 2026-10-25:
// "we also need aggro from mobs that are red faced and within level range").
// Until then a creature fought only when it was attacked (chase.go).
//
// What the player sees is what attacks: the target box's face (0x0010's
// disposition, handlers/target.go) is TargetFace, and a creature attacks on
// sight the players it shows the red face to (threatensLocked): the
// Aggressive (0), which is also what a creature that attacks shows, whatever
// its standing band (CLIENT's VIWndGame::DrawTarget draws the Dubious, 1,
// alike, so no NPC shows it: a red face is one that attacks). All but those it
// is green to (ConColor; the user, 2026-10-30: "if a mob is green to a player
// it should not aggro even if red face"): it shows a green player the red face
// and leaves it alone on sight, until that player heals itself within its
// radius ("it will aggro if you heal yourself near it though":
// healAggroLocked, from healLocked, any heal that restores some of the
// player's own hit points, a tap's drain and a heal over time's tick
// included). A GM trigger's spawn attacks green players too (gmtriggers.go).
//
// An NPC of a faction (npcfaction, faction.go) attacks a player on sight when
// the player's standing with it is in a red band (-350 or below, FactionKOSAt:
// Aggressive below -700, Dubious from there),
// at any level it is not green to (a city's guards defend it whatever comes
// that is not far below them: ours, and the user's of 2026-10-30), and never on
// sight otherwise, whatever its body: Neriak's ghoul servant, a creature's
// body 52 from the nearest dark elf, killed a new dark elf by the coach
// (2026-10-29) until it was of Citizens of Neriak. Its face is the standing's
// disposition (StandingDisposition). The NPC bit still means it never
// attacks, and a GM's npcaggro row for its name still decides as below;
// world.faction_aggro false leaves factions out of both (the rules below).
//
// Measured on the reference server (faces off 0x0010's replies, levels off the entity
// channels; claude-notes/aggro-20261025.md):
//   - pcaps/ps2_sandstorm_1min10secs.pcap, a level-51 player among Tunaria's
//     wildlife: the level 18 and 19 creatures (a Black Bear Cub, a
//     Lavacrawler, a Young Lioness) showed the red face, the level 17 ones
//     (two Young Bears and a Black Bear Cub) the white, every one of them
//     green to the player. One kind both ways (Black Bear Cub 18 red, 17
//     white): it is the level, not the kind.
//   - The white level-17 Black Bear Cub came within 7.1 of that player and did
//     not attack; the red ones came no nearer than 38.9 and did not either.
//   - pcaps/breath_capture.pcap, a level-1 player in Neriak: a level-7 Fire Bat
//     passed within 8.0 and tavern rats within 23.5 without attacking, and a
//     level-2 Cave Minnow showed the white face. A town's creatures attack no
//     one.
//   - Con colours (calcConColor) agree with every reply the captures hold.
//
// Chosen, where no capture says more:
//   - the level range: a creature attacks a player below three times its
//     level (inAggroLevels), but for one a GM's aggressive rule names: every
//     level (the owner, 2026-11-28). It fits the level-51 cut at 17/18; a window of 33
//     levels below the player fits it as well, and only another player level
//     would tell them apart;
//   - who is hostile by nature (hostileNatureLocked): an attackable creature
//     (no NPC bit 0x80) with a body that is not a players' race's, spawned
//     outside the towns (towns.go); townsfolk, guards, and bandits with
//     players' bodies are not, unless a GM's rule says so (table npcaggro, by
//     name: AggroRule; tools/seed_npc_aggro.py seeds the players' pets the
//     NPC rows hold and the Cave Minnow). The npc_type bits the loader reads
//     as hostile (FactionHostile) count for nothing here: the production server's 22
//     such NPCs hold a human yeoman at Freeport's gate (0x800, the big
//     creature's reach) and players' pets. With no race models (an empty
//     charactermodel) nothing attacks but by a GM's rule;
//   - the radius: the creature's AggroRadius, 18 (DefaultAggroRadius), a GM's
//     per name;
//   - a line of sight to the player (sight.go), so no one is noticed through a
//     wall, a floor or a ceiling; and no social pull on sight: the NPCs of a
//     creature's own come only when a player attacks it (socialaggro.go);
//   - an NPC of no faction attacks by the rules above alone: until 2026-10-29
//     every character started with one gnome's capture (Qeynos -2000,
//     faction.go), so standings would have set Qeynos's guards on every
//     player; they come into it now through npcfaction, with each race,
//     class and city's own starts (factionstart).
//
// The fight it starts is a hit's (addThreatLocked), so the chase, the leash and
// the way home are the fight's own (chase.go). A creature already fighting,
// or on its way home after a fight, looks for no one.

// DefaultAggroRadius is how near a creature notices a player it attacks on
// sight when nothing else says: every NPC's AggroRadius from the loader. It was
// 30, under the 38.9 a red-faced creature stood off without attacking (the
// file's doc); 30% off that, 21 (petition 1123: "Lower the hostile
// mob agro radius by a blanket 30%. It is far too long right now."); and 18
// since 2026-11-29, under the 20 Lull and Calm reach, so a lull can be cast on
// a creature from outside its sight (Live petition 5726: "When I get in range
// to cast they pull. Make's lull pointless."; the owner chose 18 for every
// creature). A GM's per-name radius (npcaggro) still takes the place of it.
const DefaultAggroRadius float32 = 18

// aggroScanTicks: the creatures near each player look for it every this many
// ticks (half a second at the world's 100 ms).
const aggroScanTicks = 5

// The periodic passes keep off each other's ticks, so no tick of a second holds
// them all (F3 petition 7144, 2026-12-26: at 500 players the tenth ran past the
// 100 ms tick about once a second). The visibility pass runs on 0 and 5 of the
// ten (VisibilityTickInterval); the aggro, guard and werehunter looks on 1 and 6,
// the roamers found again on 3; the weather is spread over all ten.
const (
	aggroScanPhase   = 1
	roamRefreshPhase = 3
)

// The target box's faces for an NPC of no faction (0x0010's disposition, as
// faction.go's DispAggressive..DispAllied; VIWndGame::DrawTarget draws 0-1
// the red face, 2-3 the white, 4-6 the blue).
const (
	FaceHostile byte = 0 // red: it attacks you on sight, or fights you
	FaceNeutral byte = 2 // white: indifferent
	faceDefault byte = 3
	FaceAmiable byte = 4 // blue: a merchant (the NPC bit and 0x01)
	FaceAlly    byte = 5 // blue: a player, or a player's pet
)

// AggroRule is a GM's word on the creatures of one name (table npcaggro):
// whether they attack a player on sight, and how near (0: their own radius);
// how far they follow from where a fight began (Leash, 0: DefaultLeash). NoWord:
// the row says nothing of aggro (aggressive -1: a row for its leash alone), so
// the world's rules decide it as for a name with no row.
type AggroRule struct {
	Aggressive bool
	Radius     float32
	Leash      float32
	NoWord     bool
	// Holding is an item: the rule is for the players holding it alone, every
	// other left alone (questwalls.go; the Estate's Guardian and Cazic's Scent)
	Holding int
	// SeeInvis: they notice an invisible player (npcaggro's see_invis, petition
	// 1814): on sight, at its self-heal and in their area spells, as a seen one
	SeeInvis bool
	// Holds: in a fight they stand where they are, as a rooted creature (npcaggro's
	// holds; chase.go)
	Holds bool
	// Greens: they attack on sight a player they are green to as well (npcaggro's greens; the owner, 2026-11-28:
	// "make the bandits attack green players too"), as a GM trigger's spawn does
	Greens bool
	// PetName: the seed's row for a player's pet's name (database.NPCAggroRule's
	// PetName), which a dungeon's creature of that name is not (aggroRuleLocked)
	PetName bool
}

// aggroState is the world's aggro: off (SetAggro), factions left out of it
// (SetFactionAggro), the GMs' rules by name, their generation (a creature's
// kept nature is looked at again when it changes), the farthest any creature
// looks, and the characters a GM's #aggro off leaves alone (by character id,
// until #aggro on: the handlers keep it over restarts, gmnoaggro.go, and a
// restart that keeps the players carries it, keepgm.go).
//
// A rule is for its name as npcclass keys one (database.NPCClassKey: any case,
// trimmed, no trailing $), so one row covers every spelling the imports gave
// a name ("Cave Minnow" the reference server's, the lake's "cave minnow" Return Home's);
// byName keeps each spelling's lookup, made once: a *aggroLookup by the name (a
// sync.Map: many ask at once, under the World's read lock and on the tick's
// workers, and none waits on another).
type aggroState struct {
	off        bool
	factionOff bool
	rules      map[string]AggroRule    // by NPCClassKey
	leash      map[string]float32      // by NPCClassKey: the rows' leashes, NoWord's too
	seeInvis   map[string]bool         // by NPCClassKey: the rows' see_invis, NoWord's too
	holds      map[string]bool         // by NPCClassKey: the rows' holds, NoWord's too
	places     map[string][]aggroPlace // by NPCClassKey: npcaggroplace's rows (SetAggroPlaces)
	gen        uint32
	reach      float32
	ignored    map[uint32]bool
	safe       map[uint32]bool // the players' /testinvis (safemode.go)
	byName     sync.Map
	looks      []aggroLook // aggroSystem's, its room kept
}

// aggroLookup is a spelling's rule, or none, and its leash (0: none).
type aggroLookup struct {
	rule     AggroRule
	ok       bool
	leash    float32
	seeInvis bool
	holds    bool
}

// ruleFor is the GMs' rule for an NPC of this name, if any.
func (a *aggroState) ruleFor(name string) (AggroRule, bool) {
	if len(a.rules) == 0 {
		return AggroRule{}, false
	}
	l := a.lookup(name)
	return l.rule, l.ok
}

// aggroRuleLocked is ruleFor for npc: the GMs' rule for its name, but not a
// peaceful seed rule for a player's pet's name on an instanced dungeon's
// creature, which is a raid's foe as the dungeon's others are (ticket 2380,
// a player: Collonridge's basement Decaying Flesh, L64, stood neutral; 77 of
// world 14's creatures share a pet's name: Companion and Kindred Spirits,
// Decaying and Wilting Flesh, Fire Elemental, Howling Death, Swarming Bones).
//
// Nor does it hold for a creature a GM's place row of npcfaction names (a radius, its faction any or none):
// Heirloom petition 2508 (2026-11-20, "The elementals in Grundle's cave should all be aggressive"): the cave's
// Earth, Fire and Water Elementalkin stand alone, no one's pet, yet the seed's rows for the magicians' pets'
// names left them peaceful; a place row says these are creatures, and their nature decides as any creature's.
//
// A GM's place row for its name (npcaggroplace, SetAggroPlaces) holding where it spawned has the last word on
// whether it attacks on sight, the rest of the name's rule kept (Heirloom petition 3508: the Unkempt Woods'
// werewolves attack, the name's rule leaving every other werewolf peaceful). A place row with aggressive -1
// has no word on it and is no rule here at all: the result is exactly what it would be without that row (a
// rule turns off the creature's faction aggro, and one that isn't aggressive stops it attacking on sight).
func (w *World) aggroRuleLocked(npc *NPC) (AggroRule, bool) {
	r, ok := w.aggro.ruleFor(npc.Name)
	// a creature's own pet (creaturepets.go: petOf its owner) is no player's pet
	// of its name either (Live petition 5734: a spiritfeather aviak's Kindred
	// Spirit showed white, held by the seed's row for a player's Kindred Spirit,
	// while its owner showed red)
	if ok && r.PetName && !r.Aggressive && (IsDungeonWorld(npc.World) || w.placedCreatureLocked(npc) || npc.petOf != 0) {
		r, ok = AggroRule{}, false
	}
	if pl, found := w.aggro.placeFor(npc, placeAggroWord); found {
		if !ok {
			r = AggroRule{}
		}
		r.Aggressive, r.NoWord, r.PetName = pl.aggressive, false, false
		return r, true
	}
	return r, ok
}

// aggroPlace is a row of npcaggroplace: the creatures of its name that spawned
// within r of (x, z) in world attack on sight, or never (aggroWord: the row's
// aggressive is 1 or 0, not -1), and see invisible players, or don't
// (invisWord: its see_invis is 1 or 0, not -1).
type aggroPlace struct {
	world      uint8
	x, z, r    float32
	aggroWord  bool
	aggressive bool
	invisWord  bool
	seeInvis   bool
}

// placeAggroWord and placeInvisWord pick the place rows with a word on one
// setting (placeFor): each setting is decided apart.
func placeAggroWord(pl aggroPlace) bool { return pl.aggroWord }
func placeInvisWord(pl aggroPlace) bool { return pl.invisWord }

// placeFor is the smallest place row of npc's name holding where it spawned
// that has a word on the setting has picks. Places go by the creature's world,
// its current name and where it spawned, so one pulled out of the circle is
// still its place's.
func (a *aggroState) placeFor(npc *NPC, has func(aggroPlace) bool) (aggroPlace, bool) {
	if len(a.places) == 0 {
		return aggroPlace{}, false
	}
	var best aggroPlace
	found := false
	for _, pl := range a.places[database.NPCClassKey(npc.Name)] {
		if !has(pl) || npc.World != pl.world || distXZ(npc.SpawnX, npc.SpawnZ, pl.x, pl.z) > pl.r {
			continue
		}
		if !found || pl.r < best.r {
			best, found = pl, true
		}
	}
	return best, found
}

// SetAggroPlaces sets the GMs' place rows (table npcaggroplace): at the start
// and when a GM edits one. Every creature's nature is looked at again.
func (w *World) SetAggroPlaces(rows []database.NPCAggroPlace) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var places map[string][]aggroPlace
	for _, r := range rows {
		if r.Radius <= 0 || r.World < 0 || r.World > 255 {
			continue
		}
		if places == nil {
			places = make(map[string][]aggroPlace)
		}
		k := database.NPCClassKey(r.Name)
		places[k] = append(places[k], aggroPlace{
			world: uint8(r.World), x: float32(r.X), z: float32(r.Z), r: float32(r.Radius),
			aggroWord: !r.AggroNoWord, aggressive: r.Aggressive && !r.AggroNoWord,
			invisWord: r.SeeInvisWord, seeInvis: r.SeeInvisWord && r.SeeInvis,
		})
	}
	w.aggro.places = places
	w.aggro.gen++
}

// placedCreatureLocked reports an NPC an npcfaction row of a place (a radius) holds: a GM's word that the
// creatures of its name standing there are creatures (aggroRuleLocked).
func (w *World) placedCreatureLocked(npc *NPC) bool {
	for _, r := range w.factions.npcRows(npc.Name) {
		if r.r > 0 && r.holds(npc) {
			return true
		}
	}
	return false
}

// leashFor is the GMs' leash for an NPC of this name, 0 none (npcaggro's
// leash, petition 1535).
func (a *aggroState) leashFor(name string) float32 {
	if len(a.leash) == 0 {
		return 0
	}
	return a.lookup(name).leash
}

// holdsFor is whether NPCs of this name hold their post in a fight (npcaggro's
// holds).
func (a *aggroState) holdsFor(name string) bool {
	if len(a.holds) == 0 {
		return false
	}
	return a.lookup(name).holds
}

// lookup is a spelling's rule and leash, looked up once.
func (a *aggroState) lookup(name string) aggroLookup {
	if l, seen := a.byName.Load(name); seen {
		return *l.(*aggroLookup)
	}
	k, l := database.NPCClassKey(name), aggroLookup{}
	l.rule, l.ok = a.rules[k]
	l.leash = a.leash[k]
	l.seeInvis = a.seeInvis[k]
	l.holds = a.holds[k]
	a.byName.Store(name, &l)
	return l
}

// NeutralWildlifeLevel is the highest level of wildlife (wildlife.go: an
// animal by its name, not undead) that never attacks on sight: neutral, it
// fights back and starts nothing, whatever its faction or body (the user,
// 2026-10-29: "the wildlife level 5 and under should not be attacking, but
// neutral"; a level 1 city cat at the edge of Neriak had set on a level 2
// dark elf). A GM's npcaggro row for its name still decides first.
const NeutralWildlifeLevel = 5

// inAggroLevels reports a player within a creature's level range: below three
// times its level (the file's doc: a level-51 player saw the red face on level
// 18 and 19 creatures and the white on level 17).
func inAggroLevels(npcLevel, playerLevel int) bool {
	return npcLevel*3 > playerLevel
}

// hostileNatureLocked reports a creature that attacks on sight (the file's
// doc), its level range aside. Must be called with the lock held.
func (w *World) hostileNatureLocked(npc *NPC) bool {
	if npc.NPCType&0x80 != 0 {
		return false // the NPC bit: no one may attack it, so it attacks no one
	}
	if IsDungeonWorld(npc.World) {
		// an instanced dungeon's creature's own pet (companion.go) is of its master's nature, before
		// any rule for its name: the seed's npcaggro rows for pets' names (Howling Death, Companion
		// Spirit, ...: "a player's pet recorded beside its owner") left Rubbip's Howling Death neutral
		// beside him in Guk's instance (ticket 2009)
		if m := w.companionMasterLocked(npc); m != nil && m != npc {
			return w.hostileNatureLocked(m)
		}
	}
	if r, ok := w.aggroRuleLocked(npc); ok {
		return r.Aggressive
	}
	if IsDungeonWorld(npc.World) {
		// the instanced dungeons' creatures (dungeons.go) are a raid's foes, whatever their
		// bodies: Guk's Maerik N'Toxis, a dark elf's body, showed the white face and let
		// players pass (ticket 2005), as did the dungeons' Teir`Dal, bandits,
		// bishops and thralls of players' races; the warden (the NPC bit) is above
		return true
	}
	if len(w.playerModels) == 0 {
		// no race models (charactermodel empty): a townsperson cannot be
		// told from a creature, so none attacks but by a GM's rule (a local
		// database without the table set every townsperson on its players)
		return false
	}
	if npc.ModelID == 0 || w.playerModels[uint32(npc.ModelID)] {
		return false // townsfolk, guards and bandits: a players' race's body
	}
	return !w.inTownLocked(npc.World, npc.SpawnX, npc.SpawnZ)
}

// AggroSummary is a line for the server's start: the rule, its GM rules,
// whether it can tell a townsperson from a creature, and the factions' part.
func (w *World) AggroSummary() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	var s string
	switch {
	case w.aggro.off:
		return "none attacks a player on sight (world.aggro false)"
	case len(w.playerModels) == 0:
		s = fmt.Sprintf("no race models (charactermodel is empty), so only the %d names of the GMs' rules (npcaggro) attack a player on sight", len(w.aggro.rules))
	default:
		s = fmt.Sprintf("a hostile one attacks a player below three times its level within %.0f (%d GM rules by name); "+
			"wildlife of level %d and under never does", DefaultAggroRadius, len(w.aggro.rules), NeutralWildlifeLevel)
	}
	switch {
	case w.aggro.factionOff:
		s += "; factions count for nothing (world.faction_aggro false)"
	case w.factions.nNPC > 0:
		s += fmt.Sprintf("; an NPC of a faction (%d npcfaction rows) attacks only a player whose standing with it is at or below %d, at any level", w.factions.nNPC, FactionKOSAt)
	}
	return s
}

// factionAggroLocked is the faction an NPC attacks for (the file's doc): its
// npcfaction faction, when factions count, it has no NPC bit and no GM's
// npcaggro row names it; false: the rules of no faction. Must be called with
// the lock held.
func (w *World) factionAggroLocked(npc *NPC) (string, bool) {
	if w.aggro.factionOff || npc.NPCType&0x80 != 0 {
		return "", false
	}
	if _, ok := w.aggroRuleLocked(npc); ok {
		return "", false
	}
	f := w.npcFactionLocked(npc)
	return f, f != ""
}

// SetFactionAggro lets factions count in aggro and the target face, or leaves
// them out (world.faction_aggro false: the rules of no faction for every NPC).
func (w *World) SetFactionAggro(on bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.aggro.factionOff = !on
}

// hostileLocked is hostileNatureLocked, kept on the creature until the GMs'
// rules change. The NPC bit is looked at every time: a trigger's untouchable
// spawn (MarkSpawn) gets it after its copy took the original's kept nature, and
// it then attacked on sight what could not hurt it (the Khal Viceroy a raid hails,
// Heirloom 2026-12-09). It is kept as not hostile, as a nature first judged with
// the bit on always was, so one whose bit is cleared later (MakeAttackable) still
// attacks no one on sight. Must be called with the lock held.
func (w *World) hostileLocked(npc *NPC) bool {
	if npc.NPCType&0x80 != 0 {
		if npc.nature != -1 || npc.natureGen != w.aggro.gen {
			npc.nature, npc.natureGen = -1, w.aggro.gen // the NPC bit: no one may attack it, so it attacks no one
		}
		return false
	}
	if npc.nature == 0 || npc.natureGen != w.aggro.gen {
		npc.nature, npc.natureGen = -1, w.aggro.gen
		if w.hostileNatureLocked(npc) {
			npc.nature = 1
		}
	}
	return npc.nature > 0
}

// natureKnownLocked reports hostileLocked's answer for npc kept already: asked of
// it then, nothing is written, as the tick's workers must have it
// (lookNearLocked). Must be called with the lock held.
func (w *World) natureKnownLocked(npc *NPC) bool {
	if !(npc.natureGen == w.aggro.gen && (npc.nature == -1 || npc.nature == 1 && npc.NPCType&0x80 == 0)) {
		return false
	}
	o := w.summonerLocked(npc)
	return o == nil || w.natureKnownLocked(o) // threatensLocked asks its owner too
}

// summonerLocked is the living creature whose own pet npc is (creaturepets.go);
// nil for any other, for one whose owner is dead or gone, and for a protected
// owner's (gukProtected: its pets are held as it is). Must be called with the lock
// held.
func (w *World) summonerLocked(npc *NPC) *NPC {
	if npc.petOf == 0 {
		return nil
	}
	if o := w.NPCs[npc.petOf]; o != nil && o.petOf == 0 && !o.Dead && !o.gukProtected {
		return o
	}
	return nil
}

// threatensLocked reports a creature that attacks p on sight: alive, its own
// (no owner, not a dummy), and either of a faction p's standing with is
// Aggressive, or of none, hostile by nature and p within its level range;
// a GM trigger's hostile spawn attacks every player (gmtriggers.go).
// Whether it has noticed p is aggroSystem's. Must be called with the lock
// held.
func (w *World) threatensLocked(npc *NPC, p *Player) bool {
	if w.introHeldLocked(p.World, p.Instance) || npc.gukProtected || npc.Dead || npc.Owner != 0 || npc.Dummy != NotDummy {
		return false
	}
	if npc.challenge != nil {
		return !npc.challenge.held && npc.challenge.player == p.ServerID // its challenger alone, after the countdown (metalmoogie.go)
	}
	if npc.siege != nil {
		return false // a siege's King notices no one on sight: he fights those who strike him (siege.go)
	}
	if npc.reserve != nil && !npc.reserve.may[p.ServerID] {
		return false // another party's woken creature notices no one but its party (reserve.go)
	}
	if o := w.summonerLocked(npc); o != nil && !w.threatensLocked(o, p) {
		// a creature's own pet leaves alone whom its owner does: a spirit given to a bear a quest has its
		// callers talk to killed every one that came (Live petition 7960)
		return false
	}
	if npc.EventAggro {
		return true
	}
	if r, ok := w.aggroRuleLocked(npc); ok && r.Holding > 0 {
		// for the holders of an item alone (questwalls.go): "will become KoS
		// and attack you if you have Cazic's Scent on you" (t196)
		return r.Aggressive && w.holdsLocked(p, r.Holding)
	}
	if barrowCultistName(npc.Name) && p.inFirstWereForm() {
		return false // the barrow's cultists leave a werebeast in its first form be (wereownbody.go)
	}
	if druidPeaceLocked(npc, p) {
		return false // the animals and kin of Surefall Glade and Sycamore Joy's Rest, and all of its dome, leave a druid be (druidpeace.go)
	}
	if npc.Level <= NeutralWildlifeLevel {
		if r, ruled := w.aggroRuleLocked(npc); ruled {
			if !r.Aggressive {
				return false
			}
		} else if _, wild := w.wildlifeLocked(npc); wild {
			return false
		}
	}
	// Frogloks in Heroic Guk follow the dungeon's aggro rules regardless of standing.
	if f, ok := w.factionAggroLocked(npc); ok && !w.froglokInHeroicGukLocked(p, npc) {
		if w.disguisedLocked(p, time.Now()) {
			return false // a disguise: no faction attacks it on sight (workbookmore.go)
		}
		return Kos(w.npcStandingLocked(p, npc, f))
	}
	if r, ok := w.aggroRuleLocked(npc); ok && r.Aggressive {
		// a GM's aggressive rule for its name: the red face to every level, no level window (the owner,
		// 2026-11-28: "yes show red face to every level"; Garrak, 60, saw level 18-20 skeletons white). Still no
		// attack on sight on a player it is green to (the caller's ConColor rule).
		return w.hostileLocked(npc)
	}
	return inAggroLevels(npc.Level, p.Level) && w.hostileLocked(npc)
}

// TargetFace is the face p's target box shows for npc (0x0010's
// disposition): the Aggressive red for a creature that attacks p on sight or
// fights it, the players' for a pet (the red for a PvP foe's: pvp.go), else for an NPC of a faction p's
// standing's disposition (never Aggressive: it does not attack), else by its
// kind: a merchant's blue, everyone else's white. p nil: as no player in
// particular sees it.
func (w *World) TargetFace(p *Player, npc *NPC) byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.targetFaceLocked(p, npc)
}

func (w *World) targetFaceLocked(p *Player, npc *NPC) byte {
	switch {
	case npc.Owner != 0 && p != nil && w.pvpFoePetLocked(p, npc) != nil:
		return FaceHostile // a flagged foe's pet (pvp.go)
	case npc.Owner != 0:
		return FaceAlly
	case npc.isFamiliar() || npc.isTotem() || npc.isCloud():
		return FaceAlly // a player's familiar (Healbot) is a pet to see, not a creature (petition 2378)
	case p != nil && !npc.Dead && npc.CurrentEnemy == p.ServerID:
		return FaceHostile
	case p != nil && w.threatensLocked(npc, p):
		return FaceHostile
	case p != nil && !npc.Dead && p.inWereForm() && w.isWerehunterLocked(npc):
		return FaceHostile // it attacks a were form on sight (werehunter.go, petition 7169)
	}
	if p != nil && !w.aggro.factionOff {
		if f := w.npcFactionLocked(npc); f != "" {
			return max(StandingDisposition(w.npcStandingLocked(p, npc, f)), DispDubious)
		}
	}
	switch npc.Faction {
	case FactionFriendly:
		return FaceAmiable
	case FactionNeutral, FactionHostile:
		return FaceNeutral
	}
	return faceDefault
}

// aggroRadiusLocked is how near a player must come for npc to notice it: a
// GM's radius for its name, else its own, else DefaultAggroRadius. Must be
// called with the lock held.
func (w *World) aggroRadiusLocked(npc *NPC) float32 {
	if r, ok := w.aggroRuleLocked(npc); ok && r.Radius > 0 {
		return r.Radius
	}
	if npc.AggroRadius > 0 {
		return npc.AggroRadius
	}
	return DefaultAggroRadius
}

// noticeableLocked reports a player a creature may notice: alive, in the
// world and not loading one (its state channels held), not invisible
// (invis.go) and not a GM who turned aggro off. Must be called with the lock
// held.
func (w *World) noticeableLocked(p *Player) bool {
	return !p.Invisible() && w.noticeableSeenLocked(p)
}

// noticeableByLocked is noticeableLocked for one creature: one that sees
// invisibility (seesInvisLocked) notices an invisible player too. Must be
// called with the lock held.
func (w *World) noticeableByLocked(npc *NPC, p *Player) bool {
	if p.Invisible() && !w.seesInvisLocked(npc, p) {
		return false
	}
	return w.noticeableSeenLocked(p)
}

// seesInvisLocked reports npc seeing p through its invisibility. Creatures
// in the Heroic Guk test encounter always see it. Elsewhere the smallest
// GM place row of its name holding where it spawned with a word on see_invis
// (npcaggroplace's 1 or 0) decides first; with none, its name's npcaggro row
// says see_invis (petition 1814: "make all moth larva npc in the game see
// through invisibility"). A GM hidden by Toggle Invis is never seen. Being seen
// leaves the invisibility on; a hit ends it (invis.go). Must be called with the
// lock held.
func (w *World) seesInvisLocked(npc *NPC, p *Player) bool {
	if npc == nil || p.GMHidden {
		return false
	}
	// Use the current instance so creatures summoned during a fight see
	// invisibility just like its original spawns. A warded boss is still a mob.
	if npc.World == 14 && npc.Owner == 0 && dungeonKillable(npc) {
		if in := w.dungeons.insts[npc.Instance]; in != nil && w.dungeons.defs[in.def].Key == gukTestKey {
			return true
		}
	}
	if pl, ok := w.aggro.placeFor(npc, placeInvisWord); ok {
		return pl.seeInvis
	}
	return len(w.aggro.seeInvis) > 0 && w.aggro.lookup(npc.Name).seeInvis
}

// SeesInvisible reports whether npc sees invisible players (seesInvisLocked,
// for a player who is no hidden GM): for the GM panel's checks and tests.
func (w *World) SeesInvisible(npc *NPC) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.seesInvisLocked(npc, &Player{})
}

// noticeableSeenLocked is noticeableLocked but for invisibility. Must be
// called with the lock held.
func (w *World) noticeableSeenLocked(p *Player) bool {
	return !w.aggro.ignored[p.CharServerID] && w.presentLocked(p)
}

// presentLocked reports p there to be taken at all: alive, not on the way
// back from a death, in the world and not loading one (its state channels
// held). Must be called with the lock held.
func (w *World) presentLocked(p *Player) bool {
	if p.IsDead() || p.respawnPending() {
		return false
	}
	if w.SessionManager == nil {
		return true
	}
	sess := w.findSessionByEntityIDLocked(p.ServerID)
	return sess != nil && !sess.StateChannelsHeld()
}

// aggroSystem is the creatures' first move (the file's doc): every
// aggroScanTicks, the creatures within reach of each player it may notice
// look at it, and one that attacks it on sight, free and near enough, starts
// a fight with it as a hit would. Must be called with the lock held.
func (w *World) aggroSystem(now time.Time) {
	if w.aggro.off || w.TickCount%aggroScanTicks != aggroScanPhase || w.SpatialIndex == nil {
		return
	}
	// the look is each player's own, of the world only read, so a worker's; what
	// it found sets on its player after, one player after another, each asked
	// again: a creature two players drew is the first one's
	looks := w.aggro.looks[:0]
	for _, p := range w.Players {
		// a player in safe mode (/testinvis, safemode.go) draws none on sight
		// an invisible one is looked at too, by the creatures that see it (drawsLocked)
		if w.noticeableSeenLocked(p) && !w.safeLocked(p) {
			looks = append(looks, aggroLook{p: p})
		}
	}
	looks = w.petLooksLocked(looks, now) // after the players: one both draw is the player's (petaggro.go)
	workers := 1
	if len(looks) >= tickParMin {
		workers = TickWorkers()
	}
	if workers > 1 { // made now, for the workers to only read
		w.factions.ensure()
	}
	near := make([][]EntityID, workers)
	parallelFor(workers, len(looks), 4, func(k, i int) {
		near[k] = w.lookNearLocked(&looks[i], near[k], now)
	})
	for i := range looks {
		for _, npc := range looks[i].drawn {
			if !w.lookDrawsLocked(npc, &looks[i], now) {
				continue
			}
			if pet := looks[i].pet; pet != nil {
				w.petDrawLocked(npc, pet, looks[i].p)
			} else {
				w.drawLocked(npc, looks[i].p, true)
			}
		}
	}
	clear(looks)
	w.aggro.looks = looks[:0]
}

// aggroLook is a player's look round for the creatures it draws (aggroSystem),
// or, with a pet, its pet's (petaggro.go).
type aggroLook struct {
	p     *Player
	pet   *NPC
	drawn []*NPC
}

// lookNearLocked finds the creatures l's player draws on sight; one whose nature
// is not known yet is taken for one, as only the tick's own thread may learn it
// (hostileLocked). It is a worker's: of the world it only reads. near is its
// room for the query, given back. Must be called with the lock held.
func (w *World) lookNearLocked(l *aggroLook, near []EntityID, now time.Time) []EntityID {
	x, z := l.p.X, l.p.Z
	if l.pet != nil {
		x, z = l.pet.X, l.pet.Z
	}
	near = w.SpatialIndex.appendRadius(near[:0], x, z, w.aggroReachLocked())
	for _, id := range near {
		if npc := w.NPCs[id]; npc != nil && (!w.natureKnownLocked(npc) || w.lookDrawsLocked(npc, l, now)) {
			l.drawn = append(l.drawn, npc)
		}
	}
	return near
}

// aggroReachLocked is how far off the farthest creature to attack on sight may
// stand.
func (w *World) aggroReachLocked() float32 { return max(w.aggro.reach, DefaultAggroRadius) }

// healAggroLocked: p healed itself (healLocked), so every free creature near
// it that shows it the red face sets on it, the green ones too, which leave it
// alone on sight (the file's doc). Must be called with the lock held.
func (w *World) healAggroLocked(p *Player) {
	if w.aggro.off || w.SpatialIndex == nil || !w.noticeableSeenLocked(p) || w.safeLocked(p) {
		return
	}
	w.drawNearLocked(p, time.Now(), false)
}

// drawNearLocked sets on p the free creatures within their aggro radius of it
// and in sight of it (sight.go) that show it the red face: on sight (onSight),
// all but those green to it (a GM trigger's spawn whatever its colour); as it
// heals itself, every one.
// Must be called with the lock held.
func (w *World) drawNearLocked(p *Player, now time.Time, onSight bool) {
	for _, id := range w.SpatialIndex.QueryRadius(p.X, p.Z, w.aggroReachLocked()) {
		if npc := w.NPCs[id]; npc != nil && w.drawsLocked(npc, p, now, onSight) {
			w.drawLocked(npc, p, onSight)
		}
	}
}

// drawsLocked reports a creature p draws now (drawNearLocked). Must be called
// with the lock held.
func (w *World) drawsLocked(npc *NPC, p *Player, now time.Time, onSight bool) bool {
	return w.npcSharesLocked(npc, p) &&
		w.drawsAtLocked(npc, p, p.Invisible(), p.World, p.X, p.Y, p.Z, now, onSight)
}

// drawsAtLocked is drawsLocked for a body of p's at (x, y, z) in world, its own
// or its pet's (petaggro.go), invisible or not, already known to share npc's
// place: whether npc attacks it is p's standing, level and form. Must be called
// with the lock held.
func (w *World) drawsAtLocked(npc *NPC, p *Player, invisible bool, world uint8, x, y, z float32, now time.Time, onSight bool) bool {
	if npc.CurrentEnemy != 0 || npc.chase.returning || npc.hiddenAt(now) || npc.lulledAt(now) || now.Before(npc.questHeld) {
		return false
	}
	if invisible && !w.seesInvisLocked(npc, p) { // invisible, to all but those that see it
		return false
	}
	if !w.threatensLocked(npc, p) || onSight && !w.attacksGreensLocked(npc) && greenTo(npc, p) {
		return false
	}
	r := w.aggroRadiusLocked(npc)
	if aggroDist2(npc, x, y, z) > r*r || !w.inSightLocked(npc.World, npc.X, npc.Y, npc.Z, x, y, z) {
		return false
	}
	// a creature of the water takes up no one out on the land (water.go;
	// petition 2190), and one with a port no one across the edge (port.go)
	return !(w.staysInWaterLocked(npc) || npc.porter()) || !w.apartAtLocked(world, x, y, z, npc)
}

// aggroDist2 is the square of how far npc stands from (x, y, z).
func aggroDist2(npc *NPC, x, y, z float32) float32 {
	dx, dy, dz := x-npc.X, y-npc.Y, z-npc.Z
	return dx*dx + dy*dy + dz*dz
}

// drawLocked sets npc on p, who drew it (drawsLocked). Must be called with the
// lock held.
func (w *World) drawLocked(npc *NPC, p *Player, onSight bool) {
	away := math.Sqrt(float64(aggroDist2(npc, p.X, p.Y, p.Z)))
	// a hit's own entry, but no one else told: the NPCs of its own come
	// only to a player's attack (socialaggro.go)
	w.addThreatLocked(npc, p.ServerID, 1)
	w.companionJoinLocked(npc, p.ServerID) // its pet, or its owner, with it (companion.go)
	why := "attacks"
	if !onSight {
		why = "is drawn by the self-heal of"
	}
	log.Printf("Aggro: %s (level %d) %s %s (level %d) from %.1f away",
		npc.Name, npc.Level, why, p.Name, p.Level, away)
}

// SetAggro turns the creatures' attacks on sight on or off (world.aggro).
func (w *World) SetAggro(on bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.aggro.off = !on
}

// AggroOff reports the creatures' attacks on sight turned off (world.aggro
// false).
func (w *World) AggroOff() bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.aggro.off
}

// SetAggroRules sets the GMs' rules by NPC name (table npcaggro): at the start
// and when a GM edits one. Every creature's nature is looked at again.
func (w *World) SetAggroRules(rules map[string]AggroRule) {
	w.mu.Lock()
	defer w.mu.Unlock()
	// by NPCClassKey; two spellings of one name: the peaceful rule wins (the
	// GMs' rows agree on the production server, every spelling pair of them)
	// a NoWord row is its leash alone; two spellings' leashes: the longer
	keyed := make(map[string]AggroRule, len(rules))
	var leash map[string]float32
	var seeInvis map[string]bool // any spelling's see_invis
	var holds map[string]bool    // any spelling's holds
	for name, r := range rules {
		k := database.NPCClassKey(name)
		if r.Holds {
			if holds == nil {
				holds = make(map[string]bool)
			}
			holds[k] = true
		}
		if r.SeeInvis {
			if seeInvis == nil {
				seeInvis = make(map[string]bool)
			}
			seeInvis[k] = true
		}
		if r.Leash > 0 && r.Leash > leash[k] {
			if leash == nil {
				leash = make(map[string]float32)
			}
			leash[k] = r.Leash
		}
		if r.NoWord {
			continue
		}
		if o, dup := keyed[k]; dup && !o.Aggressive && r.Aggressive {
			continue
		} else if dup && !o.Aggressive && !r.Aggressive {
			r.PetName = r.PetName && o.PetName // a pet's name only when every peaceful spelling is
		}
		keyed[k] = r
	}
	w.aggro.rules = keyed
	w.aggro.leash = leash
	w.aggro.seeInvis = seeInvis
	w.aggro.holds = holds
	w.aggro.byName.Clear()
	w.aggro.gen++
	w.aggro.reach = DefaultAggroRadius
	for _, r := range rules {
		if r.Aggressive && !r.NoWord && r.Radius > w.aggro.reach {
			w.aggro.reach = r.Radius
		}
	}
}

// LoadAggroRules reads table npcaggro (database.NPCAggroRules) into the world:
// at the start and after a GM's edit. Call it without the database held. It
// reports how many rules it read.
func (w *World) LoadAggroRules(db *database.SQLiteDB) (int, error) {
	rows, err := db.NPCAggroRules()
	if err != nil {
		return 0, fmt.Errorf("npcaggro: %w", err)
	}
	rules := make(map[string]AggroRule, len(rows))
	for _, r := range rows {
		rules[r.Name] = AggroRule{Aggressive: r.Aggressive, Radius: float32(r.Radius), Leash: float32(r.Leash), NoWord: r.NoWord, Holding: r.Holding, SeeInvis: r.SeeInvis, Holds: r.Holds, PetName: r.PetName, Greens: r.Greens}
	}
	w.SetAggroRules(rules)
	places, err := db.NPCAggroPlaces()
	if err != nil {
		return len(rules), fmt.Errorf("npcaggroplace: %w", err)
	}
	w.SetAggroPlaces(places)
	return len(rules), nil
}

// AggroIgnored reports whether creatures leave the session's character alone
// (a GM's #aggro off), and its name; ok false out of the world.
func (w *World) AggroIgnored(sess *session.Session) (ignored bool, name string, ok bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return false, "", false
	}
	return w.aggro.ignored[p.CharServerID], p.Name, true
}

// SetAggroIgnored is a GM's #aggro: ignored, no creature attacks the session's
// character on sight until it is set back (the handlers keep it over
// restarts: gmnoaggro.go); a fight already on goes on. It reports false out
// of the world.
func (w *World) SetAggroIgnored(sess *session.Session, ignored bool) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return false
	}
	if ignored {
		if w.aggro.ignored == nil {
			w.aggro.ignored = make(map[uint32]bool)
		}
		w.aggro.ignored[p.CharServerID] = true
	} else {
		delete(w.aggro.ignored, p.CharServerID)
	}
	return true
}

// healHateLocked puts the full amount of a heal, including overheal, on each
// creature already fighting the healed target. A healer who is not by the
// creature (foeGoneLocked: a heal over time ticking on long after its caster
// left) gets none: it would turn to one it cannot find, give the fight up and
// come home whole (Live petition 7825). The caller holds the world lock.
func (w *World) healHateLocked(healer, target EntityID, amount int) {
	if healer == 0 || amount <= 0 {
		return
	}
	player, companion := w.Players[target], w.NPCs[target]
	if player == nil && companion == nil {
		return
	}
	w.syncNPCSetsLocked()
	for _, npc := range w.sets.ai.m {
		if npc.Dead || npc.Owner != 0 || npc.Dummy != NotDummy ||
			npc.CurrentEnemy == 0 || npc.chase.returning {
			continue
		}
		if _, fighting := npc.Threats[target]; !fighting {
			continue
		}
		if !w.npcSharesLocked(npc, player) && !w.npcsShareLocked(npc, companion) {
			continue
		}
		if w.foeGoneLocked(npc, healer) {
			continue
		}
		only := !npc.struckBy(healer) // on its list for what it healed alone, if at all (healonly.go)
		w.addThreatLocked(npc, healer, amount)
		if only {
			npc.noteHealOnly(healer)
		}
		if caster := w.Players[healer]; caster != nil && player != nil {
			w.turkeyHealedLocked(npc, caster, player) // thanksgiving.go
		}
	}
}

// statHoTHateLocked credits each active spell's contribution to a regen tick.
func (w *World) statHoTHateLocked(target EntityID, effects []*ActiveEffect) {
	for _, part := range statHoTParts(effects, 0) {
		w.healHateLocked(part.caster, target, part.n)
	}
}

// healHateReach is the search radius for nearby fights in mercenary calls and kill credit.
const healHateReach = 100

// attacksGreensLocked reports a creature that attacks on sight the players it is green to as well: a GM trigger's
// spawn (EventAggro), or one whose GM rule says greens (AggroRule.Greens; the owner, 2026-11-28, of bandits). Must be
// called with the lock held.
func (w *World) attacksGreensLocked(npc *NPC) bool {
	if npc.EventAggro {
		return true
	}
	r, ok := w.aggroRuleLocked(npc)
	return ok && r.Aggressive && r.Greens
}
