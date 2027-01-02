package entity

import (
	"fmt"
	"log"
	"math"
	"math/rand"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
	"github.com/eqoa/server/internal/weather"
)

// EntityEnterCallback is called when a new entity enters a player's visibility.
// sess = the observing player's session, objectID = the assigned object ID,
// ent = the entity that just became visible.
type EntityEnterCallback func(sess *session.Session, objectID uint32, ent Entity)

// World is the game world state. All mutations go through methods that
// acquire the mutex internally.
type World struct {
	// stuckNext is when each character may use /stuck again (stuck.go), kept past a relog
	stuckNext          map[EntityID]time.Time
	icetombRelicReturn func(*session.Session, uint32, int) bool
	// chanScratch is the channel passes' buffers (visibility.go)
	chanScratch chanScratch
	// chanCache is entityChannelSyncSystem's pass's entities' own parts
	// (chancache.go)
	chanCache chanCache
	// par is the tick's split passes' state (tickpar.go, tickpar_passes.go)
	par tickPar
	// a tick's route searches (chaseroute.go): its tick, the points they
	// tried, and the floors a leg found
	routeTick    uint64
	routeSpent   int
	routeHeights []float32
	// routeDry is a search for a creature of the land on its way home, its
	// legs' length in the water counted into routeWet (landwater.go)
	routeDry bool
	// routeSees is a search for a pet sent at a creature, over with it: its way
	// ends where it can strike that creature from (petwalk.go)
	routeSees bool
	routeWet  float32

	// the Wisps in a mortal form, for the race looks (wispform.go)
	wispLooks wispLooks

	mu sync.RWMutex
	// attend.go: the unattended rule, the accounts it passes over, and what
	// each character has earned unattended; the stretches ended since taken
	afkRule AFKRule
	// autogroup.go: world.auto_group, and when its queue runs next
	autoGroupOn    bool
	autoGroupNext  time.Time
	afkExempt      map[int]bool
	afkStretches   map[uint32]*AFKStretch
	afkEnded       []AFKStretch
	Players        map[EntityID]*Player
	NPCs           map[EntityID]*NPC
	SpatialIndex   *QuadTree
	wardIDs        map[EntityID]string // the door wards, by row, and their guardians (doorwards.go)
	SessionManager *session.Manager
	TickCount      uint64
	nextEntityID   EntityID

	guilds      map[uint32]*Guild // guild.go
	nextGuildID uint32
	guildStore  GuildStore                        // guild.go: where every change is kept; nil: memory alone
	guildFallen map[uint32]bool                   // guildfall.go: fallen Hardcore characters, never handed a guild's lead
	genies      map[EntityID]EntityID             // the lamps' genies standing, by their owners (genie.go)
	portals     map[EntityID]*portalState         // the Summoning Portals standing, by their NPCs (summonportal.go)
	metal       *metalDuel                        // the Metal Moogie standing and his duel (metalmoogie.go), nil none
	adds        []*NPC                            // the adds creatures' summons called, standing (summon.go)
	metalTold   map[EntityID]time.Time            // when each player was last told he is another's (metalmoogie.go)
	reserved    map[EntityID]*NPC                 // the creatures a trigger reserved for the party that woke them (reserve.go)
	reserveNext time.Time                         // the reservations' next look (reserve.go)
	buffers     []*bufferCast                     // Buffer's casts on their way to landing (buffer.go)
	leaving     []func(*Player)                   // OnPlayerLeaving
	entered     []func(*session.Session, *Player) // OnPlayerEntered
	respawn     RespawnFunc                       // OnPlayerRespawn (respawn.go)
	rezOffer    RezOfferFunc                      // OnRezOffer (resurrect.go)
	rezBox      uint32                            // the last self rez's question's number (resurrect.go)
	announced   map[*Player]bool                  // guildAnnounceSystem: told its guild at login
	// guildfinder.go: the applications waiting on each guild
	guildApplicants map[uint32]int
	// OnEntityEnter is called when a new entity enters a player's visibility range.
	// Set by the handler layer to send FullEntityCreate (0x00B3) reliable opcodes.
	OnEntityEnter EntityEnterCallback

	// Groups (group.go)
	groups      map[uint32]*Group
	nextGroupID uint32
	invites     map[EntityID]map[EntityID]groupAsk // invitee -> inviters
	listings    map[EntityID]*groupListing         // the group finder's, by who listed (groupfinder.go)
	looking     map[EntityID]*FinderLook           // the players looking for a group (groupfinderlook.go)
	finderPast  map[[2]EntityID]*finderPast        // a leader's and another's (groupfinderlook.go)
	finderNext  time.Time                          // when the group finder looks again
	raids       raidWorld                          // the kicked members' loot claims (raidrules.go)

	// dpsFight is the last damage meter fight's number given (dpsmeter.go)
	dpsFight uint32
	// dpsLive is every damage meter fight under way, the system's to end
	dpsLive []*dpsFight
	// dpsWorth is what the heal figures told now count on the damage meter
	// at most, while dpsWorthOn (dpsheal.go: dpsWorthLocked)
	dpsWorth   int
	dpsWorthOn bool
	// dpsBy is the merc whose figures are told now, while dpsByLocked runs
	// them: the damage meter's merc line they count on (dpsmerc.go)
	dpsBy EntityID
	// dpsByPet is the merc whose own pet's figures are told now, while
	// dpsByPetLocked runs them: they count on that merc's line, as its pet's
	// share (dpsmerc.go)
	dpsByPet EntityID

	// Buddy and ignore lists (social.go), in memory only
	social socialLists

	// The item catalog's ranged weapons by model (NPCStore.RangedModels),
	// for an NPC's hand types: set once by LoadNPCs, never changed after.
	rangedModels map[uint32]byte

	// Casts on their way to landing, and the hook a gate sends home with
	// (cast.go)
	casts    []*castState
	onGate   GateFunc
	onPurse  PurseFunc         // a purse changed here saved (workbookmore.go)
	pickDay  pickDay           // what each account pickpocketed today (picklimit.go)
	affected map[EntityID]*NPC // creatures with a spell's effect on them
	// The players whose hands go back after a cast, and the hook that puts
	// them back (cast.go handsBackLocked)
	handsBack   []respawnDue
	onHandsBack HandsBackFunc
	// The game's balance (balance.go): nil, none
	balance *Balance
	// When an animated art's hit lands, by its visual: table fxland (fxland.go); nil, none
	fxLand map[uint32]time.Duration
	// Stock to target-anchored visual IDs, from the served patch art.
	targetSpellImpacts map[uint32]uint32
	// The spells that send players to a named place, table spellgates, and
	// those on their way (gates.go)
	gates gateState
	// closedAreas are the closed raid stages', read with the NPCs (closedareas.go)
	closedAreas database.ClosedAreas
	// Call of the Hero's members to ask (callhero.go)
	calls heroCallState
	// The teleport orbs, table orbs (orbs.go)
	orbs orbState
	// hazards are the places that hurt a player standing in them (hazards.go)
	hazards hazardState
	// placeTexts is the areas that open a text as a player walks in (placetexts.go)
	placeTexts placeTextState
	lava       LavaRule  // lava.go: what the lava does (zero: nothing)
	wear       wearState // durability.go: what wears worn items, and their writes
	// noRoam is the ground no wandering creature walks into (noroam.go)
	noRoam noRoamState
	// roads is the drawn roads wildlife usually keeps off (roads.go)
	roads roadState
	// kickZones are the creatures whose template guards the ground round them (kickzone.go)
	kickZones map[EntityID]*kickZoneState
	// clouds are the clouds on the ground creatures' bursts left (groundcloud.go)
	clouds []*groundCloud
	// kinHealers are the creatures whose template heals their kin, for their
	// heals out of their own fights (kinheal.go)
	kinHealers map[EntityID]*NPC
	kinHurt    []*NPC // kinHurtLocked's room
	// regenAt is when the last regen tick fell (regenSystem): the regular
	// tick a heal over time's ticks after its first keep to (hot.go)
	regenAt time.Time
	// How the sun treats vampires (vampire.go)
	vampireSun VampireSun
	// Weather is the regional weather (weather.go, internal/weather); nil
	// when world.weather is false: nothing sent
	Weather *weather.Engine
	// weatherKeys is the weather system's own scratch: a 0x7E94's key
	weatherKeys []byte
	// What the towns' boards' boon gives and for how long (boon.go)
	boon Boon
	// boonNoCrafts leaves tradeskills out of it (SetBoonTradeskills)
	boonNoCrafts bool
	// boonOG has it for [OG] characters too (SetBoonOG)
	boonOG bool
	// craftFirstMakeXP is how many times a make's XP a recipe's first make pays
	// (SetCraftFirstMakeXP), 0 unset
	craftFirstMakeXP int
	// craftProgress is whether a craft that gave XP says how far the next rank is
	// (world.craft_progress)
	craftProgress bool
	// craftRankXP and craftCaps are the server's crafting pace (SetCraftPace)
	craftRankXP [database.CraftSkills]int
	craftCaps   []int
	// boardNoWolf leaves the boards' Spirit of the Wolf out (SetBoardWolf), and
	// boardReturnEvery is the wait between a sign's ways back (boardreturn.go)
	boardNoWolf      bool
	boardReturnEvery time.Duration
	// tauntAddPct is the server's player taunt rule (tauntadd.go): 0 the taunts' raise and hold,
	// else the percent of a taunt's hate that is added; read under the lock
	tauntAddPct int
	// raidSpellsOfFour is whether a group spell in a raid reaches its caster's group number
	// alone (raidgroupspells.go); read under the lock
	raidSpellsOfFour bool

	// Corpses (corpse.go): how long one lies unlooted, how long after it
	// goes its creature comes back, and the hook told which went.
	corpseDecay  time.Duration
	respawnAfter time.Duration
	// corpseOpenAfter is how long after its death a non-raid kill's corpse is anyone's
	// (corpseopen.go); 0 or below never
	corpseOpenAfter time.Duration
	respawnRows     map[EntityID]RespawnRule // a GM's by the npcs row (corpse.go, table npcrespawn)
	onCorpseGone    CorpseGoneFunc
	raidLoot        RaidLootFunc // raidclose.go
	// onCorpseLeft hears the corpses left as copies, and corpsesLeft are those left
	// in a tick, told after it (corpselinger.go); corpseLinger is how long a lootable
	// corpse lies from its death
	onCorpseLeft CorpseLeftFunc
	corpsesLeft  []CorpseLeft
	corpseLinger time.Duration
	// the corpse rule outside a raid (corpsesolo.go): its decay (0 or below: off), when
	// it is anyone's and how many openings put its decay back
	corpseDecaySolo time.Duration
	corpseOpenSolo  time.Duration
	corpseChecksMax int

	// Creatures' wandering (roam.go): how far from its spawn one goes, those
	// near a player (the ones that move), the players' race models (whose
	// NPCs are townsfolk and stand) and the random source the creatures' own
	// dice are thrown from (wanderdice.go).
	roamRadius float32
	roamers    []*NPC
	roamPass   uint32      // findRoamersLocked's looks so far, and the rest its room kept
	roamPoints []nearPoint // the players
	roamLook   nearSearch
	roamFound  []*NPC
	roamSpare  []*NPC     // the roamers before
	roamTurns  []roamTurn // roamSplitLocked's, its room kept
	// npcLen is the map's size as putNPCLocked and dropNPCLocked left it (inWorldLocked)
	npcLen       int
	returning    []*NPC   // NPCs on their way home after a fight (chase.go)
	towns        townGrid // the towns' people, for the wander to keep out of (towns.go); nil until first asked
	townFolk     int
	ground       Ground // where creatures stand (groundnpc.go); nil: their own heights
	groundGen    uint32 // raised at each SetGround and SetEnv: what a creature's spots were found on (roam.go)
	playerModels map[uint32]bool
	moveGen      uint64             // raised at each set of the tables an NPC's moveKind is read of (movement.go)
	bodyWalks    map[uint32]float32 // each body's own walking pace at size 1 (bodywalk.go); nil: a man's for all
	modelSex     map[uint32]int     // a players' race body's sex (charactermodel): 0 male, 1 female
	modelRace    map[uint32]int     // and its race: the voice its NPC speaks in (dialog.go)
	townRaces    townRaceCache      // each town's own races, its speakers' (dialog.go)
	roamRnd      *rand.Rand
	wanderSeed   uint64 // the creatures' dice's (wanderdice.go)

	// The paths GMs gave creatures, and those walking back from one (path.go)
	paths pathTable

	// questWaits is the quests' attackers standing before they attack (questwait.go)
	questWaits []questWait
	// The GMs' camps: their spawns, the rows their kinds are made from, their
	// grounds the wander keeps out of (campspawn.go)
	camps      campTable
	campLoadMu sync.Mutex // serialize rule reloads without holding the world lock during database I/O
	// The rare spawns on placeholders: by the placeholder's row, its own row and
	// the rare's, and the chance (npcrare.go)
	rares map[EntityID]*rareRule
	// What a monster carries of its row's weapons and shield at a spawn (heldgear.go)
	held heldGearState
	// lootSalt makes each spawn's loot seed (spawnloot.go), kept over a keep restart
	lootSalt uint64
	// spawnLoot is the spawns waiting for their loot's roll, and its roller (spawnlook.go)
	spawnLoot spawnLootState
	// rareCycles: the NPCs only sometimes there, by row (npcrarecycle.go)
	rareCycles map[EntityID]*rareCycle
	// batCamps: the vampires' bat camps (batcamp.go)
	batCamps batCamps
	// times: the NPCs that stand only by day or only by night (npctime.go)
	times npcTimes

	// Each player race's two bodies by race and sex (charactermodel), the
	// bodies a race's illusion shows (illusion.go)
	raceModels map[raceSex]uint32
	// and each race's body size, table racesize (racesize.go)
	raceSizes map[int]float32

	// Summoned pets by their owners' ids (pet.go)
	pets map[EntityID]*petState
	// Recent exchanges of damage between a player and a mob, for Aggressive pets.
	petDamage map[petDamagePair]uint64
	// petsWait is whether a defensive pet waits until someone is hurt
	// (world.defensive_pets_wait, petwait.go)
	petsWait bool
	// petFoes are the creatures a pet can be called to, listed for the pets' turn (petfoes.go)
	petFoes petFoes
	// sidePets are the animals a stacking charm (Cat Magnetism) keeps beside
	// those pets, by their owners' ids (stackcharm.go)
	sidePets map[EntityID]*petState

	// Hired mercenaries by their owners' ids (merc.go), their casts on their
	// way to landing (merccast.go), what became of them this tick for the
	// handlers (runMercNotes), and a count telling one hire from the next
	mercs     map[EntityID][]*mercState // by owner, by slot (merc.go)
	ambient   ambientState              // the NPCs' unprompted lines (ambient.go)
	mercCasts []*mercCast
	// mercCalls: the creatures each owner called his mercs onto (merccall.go)
	mercCalls  map[EntityID]map[EntityID]bool
	mercNotes  []MercNote
	onMercNote MercNoteFunc
	mercLife   uint64
	// mercSupply is the alchemists' potion stocks by owner, the rates they
	// brew at and the floor a draught keeps (mercbrew.go)
	mercSupply mercSupply
	// Percentage removed from melee and caster mercenary damage after the combat formula.
	mercDPSReductionPct int
	// mercBench is each owner's mercs on standby (mercbench.go), mercBenchSeq
	// the order they stepped out in
	mercBench    map[EntityID][]*mercBenched
	mercBenchSeq uint64
	// mercAskHeld: the handlers bring an owner's mercs back at once, its
	// group box asked for all of them after (mercgroup.go's HoldMercAsk)
	mercAskHeld map[EntityID]bool
	// what the clients that asked are told of the mercs and of their group
	// search standing, last done at uiTold (uitold.go); the characters whose
	// "Allow anyone in my group to invite" is off (groupinvites.go)
	uiTold           time.Time
	groupInvitesShut map[uint32]bool
	// the new year counted down to, hourly, and the hour last told (newyear.go)
	newYear, newYearTold time.Time
	// Familiars by their owners' ids (familiar.go)
	familiars map[EntityID]*familiarState
	// totems are each player's totems standing, oldest first (totem.go)
	totems map[EntityID][]*totemState
	// Barrels of Monkeys' monkeys by their owners' ids (monkeys.go)
	monkeys map[EntityID][]*monkeyState
	// Pegasus Plushies' winged horses by their owners' ids (plushie.go)
	plushies map[EntityID]*monkeyState
	// Gusts out, by their wielders' ids (gust.go)
	gusts map[EntityID]*gustState
	// monkeyThrown is when each player was last hit by a snowball of each
	// owner's monkeys, by owner (monkeythrow.go)
	monkeyThrown map[EntityID]map[EntityID]time.Time
	// Automatic Snowball Launchers switched on, by their owners' ids
	// (snowlauncher.go)
	launchers map[EntityID]*launcherState
	// the snowball bosses, by their rows' ids, their counts' writer and
	// their season's off (snowboss.go)
	snow       map[EntityID]*snowBoss
	snowSave   snowBossSaveFunc
	snowMelted func(season string)

	// Duels, asked and on (duel.go), and their wagers' writes (duelpurse.go)
	duels     duelTable
	duelPurse duelPurse
	// ready: the groups' ready checks (readycheck.go)
	ready readyChecks

	// pvpAllowed is world.pvp: whether players may flag themselves (pvp.go)
	pvpAllowed bool
	// ctf is the arena game the ctf functions act on, game ctfCur (GameCTF or GameSiege), and ctfOther the
	// other one: capture the flag in its arena's world and the siege in its own, each its queue and its match
	// (ctf.go; ctfgames.go swaps them, under the write lock alone)
	ctf      ctfState
	ctfOther ctfState
	ctfCur   ArenaGame
	// ctfMatchSeq numbers both games' matches: a player's match id names its game's
	ctfMatchSeq uint32
	// homes are the players' homes in their instanced world (homes.go)
	homes homesState
	// dungeons are the instanced raid dungeons in their world (dungeons.go)
	dungeons       dungeonsState
	gukTestBoard   EntityID
	gukWardEnabled bool
	// testReturns holds the GM-issued scroll's marks and cooldowns by character.
	testReturns map[uint32]testReturn
	// jumpsAllowed is world.jump: whether players may jump (jump.go)
	jumpsAllowed bool
	// vampireFemaleBody is world.vampire_female_body (illusion.go): 0, the human woman's
	vampireFemaleBody uint32

	// The combat records' counts waiting to be written (combatrecord.go)
	records combatRecords
	// bestiary is the creatures each player meets and kills, for its writer (bestiary.go)
	bestiary bestiaryState
	// The characters whose level and experience wait to be written (progresssave.go)
	progress progressSaves

	// The life taps a necromancer's pets cast, by level (pettap.go)
	petTaps []PetTap

	// The NPCs' class templates and the names that fight by them, and the
	// templated NPCs' casts on their way to landing (classtemplate.go)
	templates classTemplates
	npcCasts  []*npcCast
	// wereHunters are the werehunters on a hunt, or with their NPC bit to give
	// back after one (werehunter.go)
	wereHunters []*NPC
	// genericCrits: the creatures of no template crit and rampage by the roamer's (genericcrit.go)
	genericCrits bool
	// lowHealthRun: humanoids near death turn and run (lowhealthrun.go)
	lowHealthRun bool
	// critStrikes are the creatures' specials under way, their hits to land (critswing.go), critSeq
	// the last one's id; swingNPCs the creatures with swings waiting to be shown (swingqueue.go)
	critStrikes []critStrike
	critSeq     uint64
	swingNPCs   []*NPC
	// the templated pets' casts on their way to landing (pettemplate.go)
	petCasts []*petCast

	// The factions' starting standings and what a kill does (faction.go)
	factions factionTable
	sides    atomic.Pointer[sideTable] // questside.go
	// heroes is the Testing Heroes: the switch and the loot's raid bosses (heroes.go)
	heroes heroesState
	// petHealGroup is world.pet_heal_group (petmemberheal.go)
	petHealGroup bool

	// Who hears every credited kill (questhooks.go: the quests)
	onKill []KillFunc
	// onLevelUp hears a player's level rise (questhooks.go)
	onLevelUp []LevelUpFunc
	// killMarks hears each sharer's chance of an Heirloom Mark at a kill, reliveSave writes a
	// Relive's row (marks.go); nil none
	killMarks  KillMarksFunc
	reliveSave ReliveSaveFunc
	// onInfection hears a were's bite that infects (wereinfect.go)
	onInfection []InfectionFunc

	// Creatures attacking a player on sight (aggro.go)
	aggro aggroState

	// mercsHidden is the characters that hid other players' mercenaries
	// from their own view, /hide mercs (hidemercs.go), by CharServerID
	mercsHidden map[uint32]bool

	// The GMs' undead tags by NPC name, table npcundead (undead.go)
	undead map[string]bool
	// spellRanks is each spell's master class, epic and level, by spell id, for the
	// one-proc rule (procpick.go)
	spellRanks map[int]database.SpellRank
	// noArea is table npcnoarea's names: no area touches them (noarea.go)
	noArea map[string]bool
	// npcSwing is table npcswing's rules: the attack types a GM set for creatures' hands (npcswing.go)
	npcSwing npcSwingState
	// armorBodies is each race's body for the armour on its chest (armorbody.go)
	armorBodies map[int]map[ArmorKind]uint32
	// The GMs' charm rules by NPC name, table npccharm (charm.go)
	charmRules map[string]database.CharmRule
	// The NPC names that stand out of the world, there only for the quests'
	// and triggers' spawns that copy them, table npcspawnonly (spawnonly.go)
	spawnOnly map[string]bool
	// spawnStands: npcs rows that stand in the world though their names are
	// in npcspawnonly, table npcstands (a GM's /place of such a name)
	spawnStands map[EntityID]bool
	// talkReach: npcs rows talked to only from nearer than InteractRange, table
	// npctalkreach (talkreach.go)
	talkReach map[EntityID]database.TalkReach
	// levels is how far the camps' creatures' levels go from their rows', drawn
	// each life: world.level_spread, table npclevelrange (levelroll.go)
	levels levelRolls
	// contentPending: NPCs of a locked content pack, fighting, charmed or dead
	// when it was locked, still to be held out of the world (contenthold.go)
	contentPending map[EntityID]bool
	// qwalls is the quests' walls and what each character passes and holds
	// (questwalls.go)
	qwalls questWallState
	// qdoors is the doors an NPC keeps, by its npcs row (questdoors.go)
	qdoors map[EntityID]database.QuestDoor
	// qhead is the quest marks over the NPCs' heads each character's client
	// is shown, as the quest engine last worked them out (questheadmarks.go)
	qhead map[uint32]*QuestHeadMarks
	// The NPCs' body tints by name, table npctint, as the clients that draw
	// them are told (npctint.go)
	npcTints npcTintState
	// The decoration lights of the seasons that are on, as the clients that
	// draw them are told (decorlights.go)
	decorLights decorLightState
	tours       tourState // the NPCs' tours and walk-ons (npctour.go)
	// petDyeAreas is table petdyeareas, by body (petdyes.go): read at the
	// start and at a GM's edit, read by the pet dyes' sync without the lock
	petDyeAreas atomic.Pointer[map[uint32]database.PetDyeArea]
	// The worn pieces' auras by item, table itemaura (pieceaura.go)
	itemAuras itemAuraState
	// The masteries a character may buy, table cmcatalog (cmbuy.go)
	cms          *cmCatalog
	heroicMarks  bool
	heroicTaunts map[int][]SpellEffect
	// NPCs coming to the help of their own (socialaggro.go)
	npcSocial npcSocialState
	// socialQuiet: a NoSocial spell is landing (landOnNPCLocked), so no creature comes to help
	socialQuiet bool
	// companions are the creatures' own pets by owner, companionOf each pet's
	// owner, read off the NPCs when companionsAt (their number then) changes
	// (companion.go)
	companions   map[EntityID][]EntityID
	companionOf  map[EntityID]EntityID
	companionsAt int
	// triggerPets are the GM triggers' resummons as pairs (gmcompanions.go):
	// a pet's name (NPCClassKey) to the name of the spawn that calls it back
	triggerPets map[string]string
	// companionRules is companionPetRuleLocked's answer by name, made again
	// when triggerPets changes; companionScratch the relink's fighters, kept
	// for the next (companion.go)
	companionRules   map[string]companionRule
	companionScratch []*NPC
	paired           []*NPC // the pairs' NPCs, their petPaired and ownsPets set
	// cpets are the pets creatures summon (table npcpets) and those made (creaturepets.go)
	cpets creaturePetsState
	// Every item's use, and the hooks that give and take potions (potion.go)
	potions potionTable
	// A ranged weapon's shot's power (rangedpower.go)
	rangedPower rangedPower
	onAmmoSpent AmmoSpentFunc // takes a shot's ammunition off its stack (ammo.go)
	// Where the water is (water.go), and how the creatures of a name move,
	// table npcmove (movement.go)
	env            Env
	moveRules      map[string]database.NPCMoveRule
	ghosts         map[EntityID]*ghostNPC // what some accounts are shown and no system sees, by id (ghost.go)
	ghostList      []*ghostNPC            // and in their order
	ghostView      map[int]bool           // the accounts whose ghost switch is on, /review (ghost.go)
	rowWander      map[EntityID]float32   // npcwander: a row's own wander, its radius (movement.go)
	npcTitles      map[EntityID]string    // npctitle: a line over an NPC's name, by its row (npctitle.go)
	npcTitleColors map[EntityID]uint8     // npctitle's color: its NameColors index, by its row (npctitle.go)
	npcNoSelect    map[EntityID]bool      // npctitle's noselect: rows no client may select (npctitle.go)
	apartToldAt    map[EntityID]time.Time // when a player was last told its melee crossed the water's edge
	// Whether each NPC name is wildlife's (wildlife.go), a *wildKind worked
	// out once a name; a sync.Map, as the GM panel reads under the World's read
	// lock, and the tick's workers many at once
	wildCache sync.Map

	// The NPCs each per-tick NPC system has work for (npcsets.go)
	sets npcSets

	// The NPCs by their names and by where they spawn (npcfind.go)
	find npcFind
	// Who was near the last place asked of (quadtree.go's nearbyLocked)
	nearLast nearMemo
	// How long the tick's systems take (ticktime.go)
	ticks tickTimer

	// beside is the work the tick hands on without waiting for it (beside.go)
	beside besideWork
	// The operator's damage formulas, combat.formula_file (dmgformula.go)
	dmgf dmgFormulaState
}

// NewWorld creates and initializes a new game world.
func NewWorld() *World {
	w := &World{
		Players:         make(map[EntityID]*Player),
		NPCs:            make(map[EntityID]*NPC),
		SpatialIndex:    NewQuadTree(Bounds{X: 0, Y: 0, Width: 50000, Height: 50000}),
		nextEntityID:    1000, // Reserve IDs below 1000
		corpseDecay:     DefaultCorpseDecay,
		respawnAfter:    DefaultRespawnAfter,
		corpseOpenAfter: DefaultCorpseOpenAfter,
		corpseLinger:    DefaultCorpseLinger,
		roamRadius:      DefaultRoamRadius,
		vampireSun:      DefaultVampireSun,
		boon:            DefaultBoon,
	}
	w.onLevelUp = append(w.onLevelUp, w.levelToBuddies) // social.go
	log.Println("Entity World initialized")
	return w
}

// allocID returns a new unique entity ID. Must be called with lock held.
func (w *World) allocID() EntityID {
	w.nextEntityID++
	return w.nextEntityID
}

// CreatePlayer creates a new player entity from a database record and links it to the session.
func (w *World) CreatePlayer(sess *session.Session, record *database.CharacterRecord) *Player {
	// Character-based dedup: if the same character is already in-world from an old session,
	// flag that session for termination. This handles PS2 reconnects without killing
	// different characters from the same IP (e.g. headless client).
	if w.SessionManager != nil && sess != nil {
		w.SessionManager.RemoveSessionForCharacter(uint32(record.ServerID), sess.InstanceID())
	}

	// Tag this session with the character's serverID for future dedup lookups
	if sess != nil && record != nil {
		sess.SetCharacterServerID(uint32(record.ServerID))
		sess.SetCharacterName(record.CharName)
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if record == nil {
		log.Println("Entity CreatePlayer: nil record")
		return nil
	}

	id := EntityID(record.ServerID)
	// Remove existing player with same serverID (ghost from old session).
	// Only the same character's: a character whose serverID is an NPC row's
	// is given a free id (below), which can be another character's serverID,
	// and that character's login took it for this one's ghost (Heirloom
	// petition 2817, the 2026-11-23 23:24 keep restart: three players were
	// removed so, their sessions left on their old Player while the dump
	// (PlayerSnapshot) and every move (ApplyClientUpdate), looked up by id,
	// went to the other character: a client sent another character's dump,
	// in another world, and that character driven by both clients). The
	// newcomer takes a free id instead.
	if existing, exists := w.Players[id]; exists {
		if existing.CharServerID == uint32(record.ServerID) {
			w.SpatialIndex.Remove(id, existing.X, existing.Z)
			delete(w.Players, id)
			log.Printf("Entity CreatePlayer: removed ghost player '%s' (serverID=%d)", existing.Name, id)
		} else {
			log.Printf("Entity CreatePlayer: id %d is '%s''s (character %d): '%s' (character %d) takes a free one",
				id, existing.Name, existing.CharServerID, record.CharName, record.ServerID)
			id = w.allocFreeIDLocked()
		}
	}
	if _, exists := w.NPCs[id]; exists {
		id = w.allocFreeIDLocked()
	}

	// Look up race/class base stats (C# DefaultCharacter table)
	bs := LookupBaseStats(record.Race, record.TClass)
	str := bs.Str + record.TPStrength
	sta := bs.Sta + record.TPStamina
	agi := bs.Agi + record.TPAgility
	dex := bs.Dex + record.TPDexterity
	wis := bs.Wis + record.TPWisdom
	intel := bs.Int + record.TPIntel
	cha := bs.Cha + record.TPCharisma

	level := record.Level
	if level < 1 {
		level = 1
	}

	// Use DB position if it's been saved (non-zero), otherwise use default spawn
	posX := float32(25285.0)
	posY := float32(54.12)
	posZ := float32(15720.0)
	posFacing := float32(3.15526)
	storedY := posY // where it stood when saved, before any lift
	if record.X != 0 || record.Z != 0 {
		posX = record.X
		posY = record.Y
		posZ = record.Z
		posFacing = record.Facing
		storedY = posY

		// In a world that is not on every disc, spawn a little ABOVE the
		// stored height rather than exactly on it, and let the client's floor
		// snap settle the last few units: there a stored height was measured
		// low. In the disc's own worlds the stored height is where the client
		// stood, and is where it lands (SpawnLift, SpawnLifted).
		//
		// A character already at the world floor is not lifted: they are not
		// a rounding error away from the ground, they are in the void, and
		// three units does not reach it. Their row needs fixing, and pretending
		// otherwise would just hide it.
		if posY > WorldFloorY && SpawnLifted(record.World) {
			posY += SpawnLift
		}
	}

	p := &Player{
		ServerID:     id,
		Name:         record.CharName,
		X:            posX,
		Y:            posY,
		Z:            posZ,
		Facing:       posFacing,
		World:        coherentWorldOnLoad(record.CharName, uint8(record.World), posX, posZ),
		ModelID:      record.ModelID,
		Size:         w.raceSizeLocked(record.Race), // racesize.go
		Race:         record.Race,
		Sex:          record.Sex,
		HumType:      record.HumType,
		HairColor:    record.HairColor,
		HairLength:   record.HairLength,
		HairStyle:    record.HairStyle,
		FaceOption:   record.FaceOption,
		AccountID:    record.AccountID,
		CharServerID: record.ServerID,
		Class:        record.TClass,
		Level:        level,
		XPInLevel:    XPInLevel(level, record.TotalXP),
		TotalXP:      TotalXP(level, XPInLevel(level, record.TotalXP)),
		Debt:         capDebt(int(record.Debt)),
		Speed:        RunSpeed,
		Faction:      FactionFriendly,
		Str:          str,
		Sta:          sta,
		Agi:          agi,
		Dex:          dex,
		Wis:          wis,
		Int:          intel,
		Cha:          cha,
		UnusedTP:     record.UnusedTP,
		TotalTP:      record.TotalTP,
		Tunar:        StartingTunar(record),
		BankTunar:    record.BankTunar,
		Breath:       BreathFull,

		// Base stats (before equipment) for combat formulas
		BaseStr: str, BaseSta: sta, BaseAgi: agi, BaseDex: dex,
		BaseWis: wis, BaseInt: intel, BaseCha: cha,
	}
	// the maxima and the combat modifiers from the stats; the worn items
	// come with SetGear
	p.RecalcStats(true)
	// where it was saved standing is where it stands until a report says
	// otherwise: a lift's height is a fall, not a place (SpawnLift)
	p.noteStood()
	p.StoodY = storedY

	w.rejoinGuildLocked(p)
	w.rejoinGroupLocked(p)
	p.Instance = w.homeInstanceOnLoadLocked(p.CharServerID, p.World) // a home's (homes.go)
	if w.inDungeonsLocked(p) {
		p.Instance = w.dungeonInstanceOnLoadLocked(p) // a dungeon's (dungeons.go)
	}
	w.Players[id] = p
	w.SpatialIndex.Insert(id, p.X, p.Z)

	if sess != nil {
		sess.SetECSEntity(p)
	}

	log.Printf("Entity: created player entity for '%s' (serverID=%d)", record.CharName, record.ServerID)
	return p
}

// RemovePlayer removes a player entity from the world.
func (w *World) RemovePlayer(id EntityID) {
	w.mu.Lock()

	p, ok := w.Players[id]
	if !ok {
		w.mu.Unlock()
		return
	}
	w.finderGoneLocked(p) // groupfinder.go
	w.leaveGroupLocked(p)
	w.SpatialIndex.Remove(id, p.X, p.Z)
	delete(w.Players, id)
	fns := w.leavingLocked(p)
	w.mu.Unlock()
	log.Printf("Entity: removed player ID=%d", id)
	for _, fn := range fns {
		fn(p)
	}
	w.tellBuddies(p, false)
}

// RemovePlayerBySession removes the player entity associated with a session.
func (w *World) RemovePlayerBySession(sess *session.Session) {
	if sess == nil {
		return
	}
	p := w.SessionPlayer(sess)
	if p == nil {
		return
	}
	// Only while the map still holds THIS session's player. A character that
	// logged in again has a new Player under the same ServerID (CreatePlayer
	// replaced the old one), and the old session timing out later must not
	// take the new one with it: that left the live session with no map entry,
	// so UpdatePosition dropped every move and the visibility and interact
	// range checks kept the spawn point.
	w.mu.Lock()
	if cur, ok := w.Players[p.ServerID]; !ok || cur != p {
		w.mu.Unlock()
		return
	}
	// nor once another login took it over (takeover.go): the session let go
	// of it, and its player is the new session's now
	if w.sessionPlayerLocked(sess) != p {
		w.mu.Unlock()
		return
	}
	w.finderGoneLocked(p) // groupfinder.go
	w.leaveGroupLocked(p)
	w.SpatialIndex.Remove(p.ServerID, p.X, p.Z)
	delete(w.Players, p.ServerID)
	fns := w.leavingLocked(p)
	w.mu.Unlock()
	for _, fn := range fns {
		fn(p)
	}
	w.tellBuddies(p, false)
}

// OnPlayerLeaving registers fn to run as a player leaves the world, after its
// entity goes, without the World lock held (the guild shows it offline and
// lapses its invitations there).
func (w *World) OnPlayerLeaving(fn func(p *Player)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.leaving = append(w.leaving, fn)
}

// OnPlayerEntered registers fn to run when a session's client says it is in
// the world (its first 0x0014), without the World lock held (the mail tells
// of grams waiting there).
func (w *World) OnPlayerEntered(fn func(sess *session.Session, p *Player)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.entered = append(w.entered, fn)
}

// PlayerEntered runs the OnPlayerEntered hooks for sess's player.
func (w *World) PlayerEntered(sess *session.Session) {
	w.mu.RLock()
	p := w.sessionPlayerLocked(sess)
	fns := make([]func(*session.Session, *Player), len(w.entered))
	copy(fns, w.entered)
	w.mu.RUnlock()
	if p == nil {
		return
	}
	for _, fn := range fns {
		fn(sess, p)
	}
}

// leavingLocked forgets the player's guild announcement, its genie and its
// portal, and returns the departure hooks to run once the lock is let go.
func (w *World) leavingLocked(p *Player) []func(*Player) {
	w.dropIntroViewerLocked(p)
	delete(w.announced, p)
	w.dropGenieLocked(p)    // its genie goes with it (genie.go)
	w.dropPortalLocked(p)   // its portal too (summonportal.go)
	w.duelLeavingLocked(p)  // its invitation lapses, its duel is forfeit (duel.go)
	w.metalLeavingLocked(p) // its Metal Moogie leaves (metalmoogie.go)
	w.pvpLeavingLocked(p)   // what it put on foes goes (pvp.go)
	w.ctfLeavingLocked(p)   // off the queue, out of its match, its banner dropped (ctf.go)

	w.mercLeavingLocked(p)     // its merc goes, its hire kept (merc.go)
	w.familiarLeavingLocked(p) // its familiar goes (familiar.go)
	w.totemsLeavingLocked(p)   // its totems go (totem.go)
	w.monkeysLeavingLocked(p)  // its monkeys go back into the barrel (monkeys.go)
	w.plushieLeavingLocked(p)  // its plushie goes home (plushie.go)
	w.gustLeavingLocked(p)     // its weapon's Gust goes (gust.go)
	w.launcherLeavingLocked(p) // its snowball launcher stops (snowlauncher.go)
	w.castsLeavingLocked(p)    // its casts on their way go unlanded (cast.go)
	w.tourLeavingLocked(p)     // off its tour, set down beside the vehicle's home (npctour.go)
	fns := make([]func(*Player), len(w.leaving))
	copy(fns, w.leaving)
	return fns
}

// PlayerByName is the online player of that name, compared without case, or
// nil.
func (w *World) PlayerByName(name string) *Player {
	name = PlainName(name) // a drawn name's tags (ogtag.go)
	if name == "" {
		return nil
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	for _, p := range w.Players {
		if strings.EqualFold(p.Name, name) {
			return p
		}
	}
	return nil
}

// UpdatePosition moves an entity: for a player, a server-side move (a
// teleport, a GM command), which arrives standing still. A client's own 0x40
// goes through ApplyClientUpdate, with the walker's velocity.
func (w *World) UpdatePosition(id EntityID, x, y, z, facing float32) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if p, ok := w.Players[id]; ok {
		oldX, oldZ := p.X, p.Z
		p.VelX, p.VelY, p.VelZ = 0, 0, 0
		p.X = x
		p.Y = y
		p.Z = z
		if facing != 0 {
			p.Facing = facing
		}
		p.noteStood()
		w.SpatialIndex.Update(id, oldX, oldZ, x, z)
		return
	}

	if n, ok := w.NPCs[id]; ok {
		oldX, oldZ := n.X, n.Z
		n.X = x
		n.Y = y
		n.Z = z
		if facing != 0 {
			n.Facing = facing
		}
		w.SpatialIndex.Update(id, oldX, oldZ, x, z)
	}
}

// SetAnimation updates a player's animation byte (from client position update).
func (w *World) SetAnimation(id EntityID, animation byte) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if p, ok := w.Players[id]; ok {
		p.Animation = animation
	}
}

// SetTarget sets a player's target object ID.
func (w *World) SetTarget(id EntityID, targetObjectID uint32) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if p, ok := w.Players[id]; ok {
		p.TargetObjectID = targetObjectID
	}
}

// ProcessAttack lands one swing at once, in melee range: the GM kill command.
// A player's 0x000F engages a fight instead (EngageAttack, attack.go).
func (w *World) ProcessAttack(sess *session.Session, targetObjectID uint32, damage int) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if sess == nil {
		return
	}

	attacker := w.sessionPlayerLocked(sess)
	if attacker == nil {
		return
	}

	targetEntity, found := w.findEntityByObjectIDLocked(sess, targetObjectID)
	if !found {
		log.Printf("Combat: target objectID %d not found", targetObjectID)
		return
	}

	// Must be an NPC
	npc, ok := targetEntity.(*NPC)
	if !ok {
		log.Printf("Combat: target objectID %d is not an NPC", targetObjectID)
		return
	}

	// Must be in melee range
	if !InRange(attacker, npc, MeleeRange) {
		return
	}

	// Must not be unattackable (NPCType flag 0x80)
	if npc.NPCType&0x80 != 0 {
		log.Printf("Combat: target objectID %d is unattackable (type=0x%X)", targetObjectID, npc.NPCType)
		return
	}

	// Must not be dead
	if npc.Dead {
		log.Printf("Combat: target objectID %d is already dead", targetObjectID)
		return
	}

	// One swing, as the auto-attack loop lands it (attack.go): the SOE retail
	// formula, the damage figure without a 0x00B1 (a client plays its own
	// swing), the NPC's threat, the kill and XP.
	w.playerHitLocked(sess, attacker, npc, targetObjectID)
}

// KillNPCByObjectID is the GM's #kill: the NPC the session knows by that id
// dead at once (no swing, no XP, but the kill's faction hits, so a GM can try
// a factionhits row). It reports the NPC's name, or false when the id names
// no living NPC.
func (w *World) KillNPCByObjectID(sess *session.Session, objectID uint32) (string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	ent, found := w.findEntityByObjectIDLocked(sess, objectID)
	if !found {
		return "", false
	}
	npc, ok := ent.(*NPC)
	if !ok || npc.Dead {
		return "", false
	}
	npc.HP = 0
	w.killNPC(npc)
	npc.zaoranUnclaimed = false // a GM's explicit test kill grants faction and loot credit
	w.factionKillLocked(sess, w.sessionPlayerLocked(sess), npc)
	return npc.Name, true
}

// LoadNPCs loads all NPCs from the database into the world.
func (w *World) LoadNPCs(npcStore *database.NPCStore) {
	w.readClosedAreas(npcStore)
	w.mu.Lock()
	defer w.mu.Unlock()

	npcs, err := npcStore.GetAllNPCs()
	if err != nil {
		log.Printf("Entity LoadNPCs: failed to load NPCs: %v", err)
		return
	}
	w.towns = nil // found again among the NPCs loaded (towns.go)
	if len(npcs) == 0 {
		log.Println("Entity LoadNPCs: no NPCs found in database")
		return
	}

	// each name's class (npcclass), for its melee swing
	classes, err := npcStore.NPCClasses()
	if err != nil {
		log.Printf("Entity LoadNPCs: NPC classes: %v (every NPC a warrior)", err)
	}
	// the catalog's ranged weapons, for the hands' attack types
	if w.rangedModels, err = npcStore.RangedModels(); err != nil {
		log.Printf("Entity LoadNPCs: ranged weapons: %v (every NPC weapon a melee one)", err)
	}

	count := 0
	hands := map[byte]int{} // the held items' attack types, both hands
	// one array of them, as they stay for the server's life: an NPC alone is
	// rounded up to its size class, 104 bytes each over 61,139 of them; each on
	// lines of its own (npctouch.go)
	slab := make([]npcCell, len(npcs))
	// and each spelling once: a name is shared by a kind's every creature
	spellings := map[string]string{}
	once := func(s string) string {
		if t, ok := spellings[s]; ok {
			return t
		}
		spellings[s] = s
		return s
	}
	for i, rec := range npcs {
		rec.NPCName, rec.RobeStyle, rec.Race = once(rec.NPCName), once(rec.RobeStyle), once(rec.Race)
		npc := &slab[i].NPC
		npc.fromRecord(rec, classes[database.NPCClassKey(rec.NPCName)], w.rangedModels)
		w.applyNPCSettingsLocked(npc)
		w.putNPCLocked(npc)
		w.SpatialIndex.Insert(npc.ServerID, npc.X, npc.Z)
		if npc.PrimaryWeapon != 0 {
			hands[npc.PrimaryType]++
		}
		if npc.SecondaryWeapon != 0 {
			hands[npc.SecondaryType]++
		}
		count++
	}

	log.Printf("Entity LoadNPCs: loaded %d NPCs into world; held items by attack type %v (%d ranged weapon models)", count, hands, len(w.rangedModels))
}

// NPCFromRecord is the NPC a row of npcs spawns, at full health on its spawn
// point; class is the row's npcclass entry (a warrior when it has none), and
// ranged the catalog's ranged weapons (NPCStore.RangedModels), for its hands'
// attack types. The one constructor for a row: LoadNPCs at startup and the GM
// panel's edits (gmlive.go) both build through it, so an NPC edited live is
// the NPC the next restart would load.
func NPCFromRecord(rec *database.NPCRecord, class int, ranged map[uint32]byte) *NPC {
	n := new(NPC)
	n.fromRecord(rec, class, ranged)
	return n
}

// fromRecord makes n the NPC a row of npcs spawns (NPCFromRecord).
func (n *NPC) fromRecord(rec *database.NPCRecord, class int, ranged map[uint32]byte) {
	posX := float32(rec.XCoord)
	posY := float32(rec.YCoord)
	posZ := float32(rec.ZCoord)
	facing := float32(rec.Facing) / 256.0 * 2.0 * math.Pi

	// Faction from NPCType bits:
	//   0x80 = non-hostile (interactable NPC)
	//   0x01 = merchant/vendor
	//   0x80 + 0x01 = friendly merchant → FactionFriendly
	//   0x80 only   = neutral NPC (coachman, patron) → FactionNeutral
	//   0x00         = town NPC without flags (guards, named) → FactionNeutral
	//   Other without 0x80 = hostile mob → FactionHostile
	faction := FactionNeutral
	if rec.NPCType&0x80 != 0 {
		if rec.NPCType&0x01 != 0 {
			faction = FactionFriendly // merchants, vendors, bankers
		} else {
			faction = FactionNeutral
		}
	} else if rec.NPCType != 0 {
		// Non-zero NPCType without 0x80 bit = likely hostile
		faction = FactionHostile
	}
	// NPCType == 0: defaults to FactionNeutral (town guards, named NPCs)

	primaryType, secondaryType := npcHandTypes(rec.NPCName, uint32(rec.PrimaryWeapon), uint32(rec.SecondaryWeapon), ranged)
	dummy := DummyKindOf(rec.NPCName)
	*n = NPC{
		ServerID:        EntityID(rec.ID),
		Name:            rec.NPCName,
		X:               posX,
		Y:               posY,
		Z:               posZ,
		Facing:          facing,
		World:           uint8(rec.World),
		ModelID:         int64(rec.ModelID),
		Size:            NPCSize(rec.Size),
		NPCID:           rec.NPCID,
		NPCType:         rec.NPCType,
		PrimaryWeapon:   rec.PrimaryWeapon,
		SecondaryWeapon: rec.SecondaryWeapon,
		PrimaryType:     primaryType,
		SecondaryType:   secondaryType,
		Shield:          rec.Shield,
		Torso:           rec.Torso,
		Tint:            rec.Tint,
		Forearm:         rec.Forearm,
		NPCGloves:       rec.Gloves,
		NPCLegs:         rec.Legs,
		Feet:            rec.Feet,
		Head:            rec.Head,
		HairColor:       rec.HairColor,
		HairLength:      rec.HairLength,
		HairStyle:       rec.HairStyle,
		Face:            rec.Face,
		RobeStyle:       rec.RobeStyle,
		Race:            rec.Race,
		HP:              NPCMaxHP(rec.NPCLevel),
		MaxHP:           NPCMaxHP(rec.NPCLevel),
		Level:           rec.NPCLevel,
		Speed:           8.0,
		Faction:         faction,
		SpawnX:          posX,
		SpawnY:          posY,
		SpawnZ:          posZ,
		SpawnFacing:     facing,
		RespawnTime:     DefaultRespawnAfter,
		AggroRadius:     DefaultAggroRadius,
		LeashRadius:     DefaultLeash,
		RoamRadius:      DefaultRoamRadius,

		// SOE combat stats — estimated from level
		OffMod:       NPCOffMod(rec.NPCLevel),
		DefMod:       NPCDefMod(rec.NPCLevel),
		WeaponDamage: NPCWeaponDamage(rec.NPCLevel),

		Dummy: dummy,
		Class: class,
	}
	// what its row holds, which it carries all of until a spawn's roll (heldgear.go)
	n.kit = npcKit{Primary: rec.PrimaryWeapon, Secondary: rec.SecondaryWeapon, PrimaryType: primaryType,
		SecondaryType: secondaryType, Shield: rec.Shield}
	if dummy == SparringDummy {
		// it quads at any level (sparring.go), as hard as its name says
		n.SwingFixed, n.SwingKind = true, sparSwing
		n.DummyHits = DummyHitsOf(rec.NPCName)
	}
}

// FindEntityByObjectID resolves a runtime objectID to an Entity.
func (w *World) FindEntityByObjectID(sess *session.Session, objectID uint32) (Entity, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.findEntityByObjectIDLocked(sess, objectID)
}

// findEntityByObjectIDLocked resolves an id the sender's client gave: its
// own player's, an object id from ITS visibility channels, or a group
// stand-in (entitySeenByLocked). Object ids are per session, each table
// counting its own from 100001, so no other session's table is read. Until
// 2026-10-23 every session's was, the first with the id taken: with two
// players online one's 0x0010 could name what the other calls by that
// number, and the target's details, a fight's 0x000F, Q's talk and a
// merchant went to that creature instead. Must be called with the lock held.
func (w *World) findEntityByObjectIDLocked(sess *session.Session, objectID uint32) (Entity, bool) {
	if sess == nil {
		return nil, false
	}
	e := w.entitySeenByLocked(sess, objectID)
	return e, e != nil
}

// SessionPlayer extracts the *Player from a session's ECS entity field.
func (w *World) SessionPlayer(sess *session.Session) *Player {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.sessionPlayerLocked(sess)
}

// LivePlayerOf is the session's player while it is the world's current one
// for its ServerID (SessionPlayer and IsLivePlayer under one lock), else nil.
func (w *World) LivePlayerOf(sess *session.Session) *Player {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || w.Players[p.ServerID] != p {
		return nil
	}
	return p
}

// IsLivePlayer reports whether p is the world's current Player for its
// ServerID — false for the Player of a session whose character logged in
// again (CreatePlayer replaced it).
func (w *World) IsLivePlayer(p *Player) bool {
	if p == nil {
		return false
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	cur, ok := w.Players[p.ServerID]
	return ok && cur == p
}

// LivePosition is where the character's player stands while some session
// still has it in the world, with savePlayerPosition's guards applied (a
// fall keeps the stored height prevY, a world that does not contain the
// position is world 0's), and whether there is a live one to take it from.
// A dead player has none: its place is not where the next login starts.
func (w *World) LivePosition(id EntityID, prevY float32) (x, y, z, facing float32, world uint8, ok bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p, found := w.Players[id]
	if !found || p.IsDead() {
		return 0, 0, 0, 0, 0, false
	}
	y, _ = SafeSaveHeight(p.Y, prevY)
	world, _ = CoherentWorld(p.World, p.X, p.Z)
	return p.X, y, p.Z, p.Facing, world, true
}

// LiveProgress is the level, the kept total experience (totalXP) and the
// experience debt of the character's player while some session still has it
// in the world, dead or not: a death takes a place away from the next login,
// not a level.
func (w *World) LiveProgress(id EntityID) (level, totalXP, debt int, ok bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p, found := w.Players[id]
	if !found {
		return 0, 0, 0, false
	}
	level, totalXP, debt = p.SavedProgress() // a Relive's true ones (marks.go)
	return level, totalXP, debt, true
}

// sessionPlayerLocked extracts the *Player from a session. Must be called with lock held.
func (w *World) sessionPlayerLocked(sess *session.Session) *Player {
	if sess == nil {
		return nil
	}
	val := sess.ECSEntity()
	if val == nil {
		return nil
	}
	if p, ok := val.(*Player); ok {
		return p
	}
	return nil
}

// ForEachPlayer iterates all players calling fn for each. Holds read lock.
func (w *World) ForEachPlayer(fn func(p *Player)) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	for _, p := range w.Players {
		fn(p)
	}
}

// PlayerCount returns the number of player entities.
func (w *World) PlayerCount() int {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return len(w.Players)
}

// NPCCount returns the number of NPC entities.
func (w *World) NPCCount() int {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return len(w.NPCs)
}

// FindSessionByEntityID finds the session for a given entity ID.
func (w *World) FindSessionByEntityID(id EntityID) *session.Session {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.findSessionByEntityIDLocked(id)
}

// findSessionByEntityIDLocked finds the session for a given entity ID.
// Must be called with lock held.
func (w *World) findSessionByEntityIDLocked(id EntityID) *session.Session {
	for _, s := range w.SessionManager.OfEntity(uint32(id)) {
		if p := w.sessionPlayerLocked(s); p != nil && p.ServerID == id && s.CharacterInWorld() {
			return s
		}
	}
	return nil
}

// --- Combat helpers (must be called with lock held) ---

// killNPC marks an NPC as dead: a fresh corpse (corpse.go), standing where
// it fell (a walk's velocity would carry the corpse on on every client).
func (w *World) killNPC(npc *NPC) {
	if npc.shadowOf != nil {
		w.popShadowLocked(npc, time.Now())
		return
	}
	w.endAssassinBossLocked(npc)
	w.mercForgetCallsLocked(npc.ServerID) // its owners' calls onto it (merccall.go)
	w.petSentDiesLocked(npc.ServerID)     // and pets' orders to attack it (petroute.go)
	w.siegeNPCDownLocked(npc)             // a siege's gate broken or its King slain, while its hate still says by whom (siege.go)
	w.markCompanionPetLocked(npc)         // a creature's own pet carries nothing, whoever died first (masterdeath.go)
	npc.Dead = true
	npc.DeathTime = time.Now()
	npc.zaoranUnclaimed = npc.inZaoranPlateau()
	w.gukWardDeathLocked(npc)
	w.gukMiniDeathLocked(npc)
	w.hoptorDeathLocked(npc)
	npc.CorpseGone = time.Time{}
	npc.corpseChecks = 0
	npc.soloDecay = w.soloDecayLocked(npc) // the rule outside a raid; a raid's kill takes it off (corpsesolo.go)
	npc.Threats = nil
	npc.CurrentEnemy = 0
	npc.regenAt, npc.healing = time.Time{}, false // its clock out of a fight dies with it (npcregen.go)
	npc.taunt = tauntHold{}                       // taunthold.go
	npc.stopMoving()
	npc.roam = roamState{}
	w.wakeNPCLocked(npc) // a corpse, and its fight to put away (npcsets.go)
	if npc.skyTwins != nil {
		w.skyTwinDiedLocked(npc)
	}

	log.Printf("Combat: NPC '%s' killed (entity ID=%d)", npc.Name, npc.ServerID)
	w.companionsDieLocked(npc, npc.DeathTime) // its own pets die with it (companion.go)
	w.addsDieLocked(npc, npc.DeathTime)       // and the adds its summons called (summon.go)
}

// updateAggro adds or updates threat on an NPC: a hit or another hostile act
// on it (a spell landing, a resisted charm), so the NPCs of its own that see
// it come to its help (socialaggro.go). A creature noticing a player on its
// own (aggro.go) takes addThreatLocked alone.
func (w *World) updateAggro(npc *NPC, attackerID EntityID, damage int) {
	if npc.gukProtected || npc.gukProp != nil {
		return
	}
	if w.icetombIgnoresThreatLocked(npc) {
		if npc.NPCType&0x80 == 0 && damage >= 0 {
			w.mercCallLocked(w.Players[attackerID], npc)
		}
		return
	}
	if npc.Dummy != NotDummy {
		return // a dummy holds no grudge: it fights its one player (dummy.go)
	}
	if damage < 0 && npc.Threats[attackerID] <= 0 {
		return // a hate taken away from one not on its list: nothing to take, and no fight begun (hatefloor.go)
	}
	contactNPCLocked(npc)                        // a lull ends at a hit or a hostile act (workbook.go)
	w.mercCallLocked(w.Players[attackerID], npc) // a player's hostile act calls his mercs (merccall.go)
	if w.Players[attackerID] == nil {
		w.noteFoughtLocked(npc, attackerID) // a pet's or a merc's hostile act is its owner's (fightshare.go)
	}
	w.addThreatLocked(npc, attackerID, damage)
	if npc.challenge != nil || npc.siege != nil {
		return // a duel: no one comes to a Metal Moogie's help (metalmoogie.go), nor to a siege's (siege.go)
	}
	w.socialAssistLocked(npc, attackerID)
	w.companionJoinLocked(npc, attackerID) // its pet, or its owner, with it (companion.go)
}

// addThreatLocked is threat on an NPC and its enemy the highest: a fight
// begun or kept up, and no one else told of it. Must be called with the lock
// held.
func (w *World) addThreatLocked(npc *NPC, attackerID EntityID, damage int) {
	if npc.gukProtected || npc.gukProp != nil {
		return
	}
	opening := npc.Instance != 0 && npc.CurrentEnemy == 0
	if opening && damage == 0 {
		in := w.dungeons.insts[npc.Instance]
		vanishing := in != nil && in.assassin != nil && in.assassin.boss == npc && !in.assassin.reveal.IsZero()
		if vanishing || w.isHoptorLocked(npc) || (npc.tfight != nil && npc.tfight.chareek != nil && npc.tfight.chareek.pending) {
			damage = 1
		}
	}
	w.addSingleThreatLocked(npc, attackerID, damage)
	if opening && npc.CurrentEnemy != 0 && w.isHoptorLocked(npc) && npc.fight().hoptor == nil {
		w.openHoptorLocked(npc)
	}
	if opening && npc.CurrentEnemy != 0 {
		w.joinGukCourtLocked(npc, npc.CurrentEnemy)
		if npc.gukMini != nil {
			w.pullGukMiniLocked(npc.gukMini, time.Now())
		}
	}
}

func (w *World) addSingleThreatLocked(npc *NPC, attackerID EntityID, damage int) {
	if w.icetombIgnoresThreatLocked(npc) {
		return
	}
	if w.introHeldLocked(npc.World, npc.Instance) || npc.Dummy != NotDummy || challengeBars(npc, attackerID) {
		return // a dummy's one player (dummy.go), a Metal Moogie's challenger (metalmoogie.go)
	}
	if s := npc.siege; s != nil {
		if s.hits == nil {
			s.hits = map[EntityID]int64{}
		}
		s.hits[attackerID] += int64(damage) // who struck it, for the last blow's count (siege.go)
		if !s.king {
			return // a siege's gate holds no hate: it never fights
		}
	}
	if w.isFamiliarIDLocked(attackerID) {
		return // a familiar draws no one's hate (familiar.go)
	}
	if damage < 0 && npc.Threats[attackerID] <= 0 {
		return // nothing on its list to take from (hatefloor.go)
	}
	npc.questWeakenHP = 0                           // an encounter's pre-pull potion is too late
	w.wakeNPCLocked(npc)                            // a fight, and its regeneration's count after it (npcsets.go)
	npc.regenAt, npc.healing = time.Time{}, false   // in a fight: its clock out of one starts again after it (npcregen.go)
	w.noteHateLocked(npc, attackerID)               // who held its hate, for a Hardcore character's kill (hcrules.go)
	w.moogieHateLocked(npc, attackerID, time.Now()) // a consent to fight Mr. Moogie kept on (moogie.go)
	if npc.Threats == nil {
		npc.newHateList(0)
	}
	w.petPullsLocked(npc, attackerID)                                  // petpull.go: before its hate is written
	npc.Threats[attackerID] = addHate(npc.Threats[attackerID], damage) // never below 0 (hatefloor.go)
	delete(npc.healOnly, attackerID)                                   // more than a heal of its foe, unless healHateLocked says so (healonly.go)
	npc.LastCombat = time.Now()

	// its enemy the highest threat, or a preferred foe of its on the list (prefer.go)
	if id := w.pickEnemyLocked(npc); id != 0 {
		npc.CurrentEnemy = id
		if npc.CopyOf == chareekRow && w.isChareekLocked(npc) {
			w.stepChareekLocked(npc)
		}
	}
	if npc.skyTwins != nil {
		w.skyTwinsEngageLocked(npc)
	}
}

// awardXP grants XP to a player, handles level-ups, and sends GrantXP. Half
// of it pays an experience debt while one is owed, and the rest goes to
// mastery points alone at the level cap, else by the mastery points window's
// share (splitXP, mastery.go); each point made is told as CLIENT's Recv03 is
// (0x1402 sub-op 3), the debt left as 0x00D9 (CLIENT's mark on the player's
// own target bar while it is above 0), and a level that changes the stat cap
// tells it (0x001C). A level gained fills hit points and power (fillOnDing).
// A town's boon on the player multiplies the whole award
// first (boon.go), and its lines say so.
func (w *World) awardXP(sess *session.Session, player *Player, xp int) {
	pct, tag := w.xpPctLocked(player) // a boon's, a GM's reward's (gmrewardxp.go)
	if pct <= 0 {
		// a form that stops experience (xpforms.go): none of the award, the debt untouched
		if sess != nil {
			w.sendChatToSession(sess, fmt.Sprintf(noXPLine, tag))
		}
		return
	}
	xp = xp * pct / 100
	boon := ""
	if tag != "" {
		boon = " (" + tag + ")"
	}
	shares := splitXP(player.Mastery, masteryLevel(player), player.Debt, xp)
	if player.Relive != nil {
		// a Relive's masteries sleep: all of it the Relive level's (marks.go)
		shares.Level += shares.Mastery
		shares.Mastery = 0
	}
	levelXP, cmXP := shares.Level, shares.Mastery
	if shares.Lost > 0 {
		log.Printf("XP: %s's %d goes nowhere: all to the masteries, %d points held at level %d's cap (petition 2726)",
			player.Name, shares.Lost, player.Mastery.Points+player.Mastery.Spent, player.Level)
	}
	made := gainMastery(&player.Mastery, cmXP, masteryLevel(player)) // the level splitXP was given
	if shares.Debt > 0 {
		player.Debt = max(0, player.Debt-shares.Debt)
		sendExpDebt(sess, player.Debt)
	}
	statCap := player.TrainerCap()
	startLevel := player.Level
	player.TotalXP += levelXP
	player.XPInLevel += levelXP

	// Process level-ups (a Relive's to ReliveTop, its bar held full there: marks.go)
	if player.Relive != nil {
		for player.Level < ReliveTop {
			threshold := CharXPDict[player.Level]
			if threshold <= 0 || player.XPInLevel < threshold {
				break
			}
			player.XPInLevel -= threshold
			player.Level++
			player.RecalcStats(false)
			w.sendChatToSession(sess, fmt.Sprintf("You have reached level %d!", player.Level))
		}
		if t := CharXPDict[player.Level]; player.Level >= ReliveTop && t > 0 && player.XPInLevel >= t {
			player.XPInLevel = t - 1
		}
		w.queueProgressLocked(player) // its Relive's row written at the next tick (marks.go)
	} else if top := PlayerTop(player); player.Level < top {
		for {
			threshold, ok := CharXPDict[player.Level]
			if !ok || threshold <= 0 {
				break
			}
			if player.XPInLevel < threshold {
				break
			}
			player.XPInLevel -= threshold
			player.Level++
			player.RecalcStats(false)
			log.Printf("Combat: player %s leveled up to %d!", sess.RemoteAddr(), player.Level)
			w.sendChatToSession(sess, fmt.Sprintf("You have reached level %d!", player.Level))
			if player.Level >= top {
				break
			}
		}
		// what the ding to the top level left over is the masteries', as all
		// experience past it is (splitXP), not lost in a level that holds
		// none (XPInLevel)
		if over := player.XPInLevel; player.Level >= top && over > 0 {
			player.XPInLevel = 0
			player.TotalXP -= over
			levelXP -= over
			if player.Mastery.Points+player.Mastery.Spent < MasteryCap {
				cmXP += over
				made += gainMastery(&player.Mastery, over, masteryLevel(player))
			}
		}
	}

	if t := player.TrainerCap(); t != statCap {
		SendStatCap(sess, t)
	}
	if player.Level > startLevel {
		player.fillOnDing()
	}
	if player.Level != startLevel {
		w.queueProgressLocked(player) // written at the next tick, not at the logout alone (progresssave.go)
		for _, fn := range w.onLevelUp {
			fn(sess, player)
		}
	}
	// each level left gives its training points (training.go)
	if player.TopUpTrainingPoints() > 0 {
		SendTrainingPoints(sess, player.UnusedTP)
	}
	w.sendGrantXP(sess, player.Level, player.BarXP()) // mastery.go: the level's, or the next mastery point's
	// "You receive N XP." for a kill and a quest alike (the reference server's
	// words, recorded by questrec16, claude-notes/quests-sandstorm-20261025.md;
	// the live game's too, a quest's "You receive 36500 XP." filmed), and for
	// the masteries' share "You received N class mastery XP." alone when it is
	// all of it (a level 60's session in a client report's chat, F3
	// 20261025-225337); a boon's share named after them (ours). An award that
	// pays a debt says the live game's one line instead of the first, the
	// whole award, what of it paid the debt and the debt before it: "You
	// received 2195 XP. 1097 was paid towards your debt of 2195." (filmed on
	// three live tapes; board 789); the masteries' line stays after it.
	if shares.Debt > 0 {
		w.sendChatToSession(sess, fmt.Sprintf("You received %d XP%s. %d was paid towards your debt of %d.",
			levelXP+cmXP+shares.Debt, boon, shares.Debt, player.Debt+shares.Debt))
	} else if levelXP > 0 || cmXP == 0 {
		w.sendChatToSession(sess, fmt.Sprintf("You receive %d XP%s.", levelXP, boon))
	}
	if cmXP > 0 {
		w.sendChatToSession(sess, fmt.Sprintf("You received %d class mastery XP%s.", cmXP, boon))
	}
	if made > 0 {
		SendMasteryPoints(sess, player.Mastery)
		logMastery(player.Name, made, player.Mastery)
	}
	log.Printf("Combat: awarded %d XP to %s (level %d, xpInLevel: %d/%d; %d to the level, %d to masteries, %d to the debt, %d owed; share %d%%)",
		xp, sess.RemoteAddr(), player.Level, player.XPInLevel, CharXPDict[player.Level], levelXP, cmXP, shares.Debt, player.Debt, pct)
}

// sendExpDebt sends 0x00D9: the experience debt as one raw u32 into CLIENT's
// player record (+0x2C, m_p2C), which marks the player's own target bar with
// a debt icon while it is above 0 (viwndgame.cpp DrawTarget).
func sendExpDebt(sess *session.Session, debt int) {
	if sess == nil {
		return
	}
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeExpDebt)
	writer := buffer.NewWriter(msg.Span())
	writer.WriteUint16(uint16(protocol.OpcodeExpDebt))
	writer.WriteUint32(uint32(max(0, debt)))
	msg.SetSize(writer.Position())
	sess.Queue().AddWithSequence(msg)
}

// sendGrantXP sends OpcodeGrantXP (0x0020).
func (w *World) sendGrantXP(sess *session.Session, level, xpInLevel int) {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeGrantXP)
	writer := buffer.NewWriter(msg.Span())

	writer.WriteUint16(uint16(protocol.OpcodeGrantXP))
	writer.Write7BitEncodedInt64(int64(level))
	writer.Write7BitEncodedInt64(int64(xpInLevel))

	msg.SetSize(writer.Position())
	sess.Queue().AddWithSequence(msg)
}

// sendDamageIndication sends a visual damage/heal pop-up (0x00DB).
// Wire format: opcode(2) + uint32(sourceObjectID) + 7BitEncodedInt64(amount) + uint32(targetObjectID)
// Negative amount = damage, positive = healing. kind is what made it when the
// session's player or its pet did (numbertags.go), 0 for any other figure: a
// session that asked for its figures' tags (NumberTags) is sent it as one
// byte more, any other the retail body alone. Damage of a kind is the
// player's own and counts on the damage meters of its group (dpsmeter.go),
// whoever asked for tags; a heal of a kind (a positive amount) the same, as its
// healing, at what it restored (dpsheal.go).
func (w *World) sendDamageIndication(sess *session.Session, sourceObjectID uint32, amount int, targetObjectID uint32, kind numberKind) {
	w.sendDamageIndicationAs(sess, sourceObjectID, amount, targetObjectID, kind, kind)
}

// sendDamageIndicationAs is sendDamageIndication, the meters counting the
// figure as kind and the client told it as told (a merc's own pet's damage:
// numbertags.go).
func (w *World) sendDamageIndicationAs(sess *session.Session, sourceObjectID uint32, amount int, targetObjectID uint32, kind, told numberKind) {
	if amount < 0 && targetObjectID == sess.PlayerObjectID() {
		w.dpsTakenFigureLocked(w.sessionPlayerLocked(sess), -amount) // damage taken (dpstaken.go)
	}
	if amount < 0 && kind.tagged() {
		w.dpsFigureLocked(sess, -amount, kind, targetObjectID)
	} else if amount > 0 && kind.tagged() {
		w.dpsHealFigureLocked(sess, amount, kind) // dpsheal.go
	}
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeDamageIndication)
	writer := buffer.NewWriter(msg.Span())

	writer.WriteUint16(uint16(protocol.OpcodeDamageIndication))
	writer.WriteUint32(sourceObjectID)
	writer.Write7BitEncodedInt64(int64(amount))
	writer.WriteUint32(targetObjectID)
	if b, ok := told.wireByte(sess.NumberTagsLayout()); ok {
		writer.WriteByte(b)
	}

	msg.SetSize(writer.Position())
	sess.Queue().AddWithSequence(msg)
}

// actionDrowning is the action the reference server plays on a drowning player with
// 0x0775: pcaps/breath_capture.pcap carries fifteen (self, 34).
const actionDrowning = 34

// sendEntityAction sends opcode 0x0775, which CLIENT reads as u32 id + u8
// action (dispatcher case 0x0775): it finds the entity and, if its sprite is
// a character sprite, plays the action on it -- for the player's own entity
// only action 34. It is not a resource update: the zigzag amount this used to
// write reached a PS2 as action 1 or 3 and did nothing, and the breath bar is
// the client's own.
func (w *World) sendEntityAction(sess *session.Session, objectID uint32, action byte) {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeEntityAction)
	writer := buffer.NewWriter(msg.Span())

	writer.WriteUint16(uint16(protocol.OpcodeEntityAction))
	writer.WriteUint32(objectID)
	writer.WriteByte(action)

	msg.SetSize(writer.Position())
	sess.Queue().AddWithSequence(msg)
}

// sendCastingCombat sends opcode 0x00B1 — combat action (melee swing or spell cast).
// Wire format: opcode(2) + casterObjID(4) + targetObjID(4) + unk(1) + timerMs(2) + pad(2) + animHash(4).
// Timer >= 3000 = auto-attack, timer > 0 && < 4000 = spell cast.
// sendCastingCombat sends opcode 0x00B1 — combat action.
// PS2 func_00BD1F10: source(u32) + target(u32) + addlCount(u8) + addlCount
// targets(u32) + castTimeMS(u32) + spellFXDictID(u32)
func (w *World) sendCastingCombat(sess *session.Session, casterObjectID, targetObjectID uint32, castTimeMS uint32, spellFXDictID uint32, others ...uint32) {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeCastingCombat)
	writer := buffer.NewWriter(msg.Span())

	writer.WriteUint16(uint16(protocol.OpcodeCastingCombat))
	writer.WriteUint32(casterObjectID)
	writer.WriteUint32(targetObjectID)
	// the additional targets: an area spell's others, seven at most, all
	// CLIENT holds (area.go)
	if len(others) > areaShown {
		others = others[:areaShown]
	}
	writer.WriteByte(byte(len(others)))
	for _, o := range others {
		writer.WriteUint32(o)
	}
	writer.WriteUint32(castTimeMS)    // uint32 (PS2 raw(4,1))
	writer.WriteUint32(spellFXDictID) // spell effect DictID

	msg.SetSize(writer.Position())
	sess.Queue().AddWithSequence(msg)
}

// sendCharacterDied sends opcode 0x005E — player death notification.
func (w *World) sendCharacterDied(sess *session.Session) {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeCharacterDied)
	writer := buffer.NewWriter(msg.Span())
	writer.WriteUint16(uint16(protocol.OpcodeCharacterDied))
	msg.SetSize(writer.Position())
	sess.Queue().AddWithSequence(msg)
}

// objectIDForEntityLocked finds the objectID assigned to an entity for a given session.
// Returns 0 if the entity is not visible to the session.
// Must be called with lock held.
func (w *World) objectIDForEntityLocked(sess *session.Session, entityID EntityID) uint32 {
	vis := sess.VisibilityState()
	if vis == nil {
		return 0
	}
	vs, ok := vis.(*VisibilityState)
	if !ok {
		return 0
	}
	for i := range vs.ChannelEntity {
		if vs.ChannelEntity[i] == entityID {
			return vs.ChannelObjectID[i]
		}
	}
	return 0
}

// sendChatToSession sends a chat message to a specific session.
func (w *World) sendChatToSession(sess *session.Session, message string) {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeClientMessage)
	writer := buffer.NewWriter(msg.Span())

	writer.WriteUint16(uint16(protocol.OpcodeClientMessage))
	protocol.WriteWideString(writer, message)

	msg.SetSize(writer.Position())
	sess.Queue().AddWithSequence(msg)
}

// coherentWorldOnLoad rescues a character whose saved world its position
// contradicts, and says so loudly — a silent correction here would hide the
// failed world load that caused it.
func coherentWorldOnLoad(name string, world uint8, x, z float32) uint8 {
	fixed, ok := CoherentWorld(world, x, z)
	if !ok {
		log.Printf("Entity CreatePlayer: '%s' saved in world %d at (%.1f, %.1f) "+
			"which is outside that world — a world change must have failed to "+
			"load. Placing in world %d so they are not stranded.",
			name, world, x, z, fixed)
	}
	return fixed
}

// sortDests puts a destination list in a STABLE order.
//
// Both destination lists are built by ranging over w.NPCs, and Go RANDOMISES
// map iteration order on every call — while the player picks by INDEX. Caught
// live on 2026-08-06: two lists built one second apart came out
// [Odus (control) Guk] then [Guk Odus (control)], and a player aiming for Odus
// was teleported to guk instead.
//
// It is worse than it looks. The pick stays internally consistent with the
// list that was last sent, so the server logs a perfectly sensible teleport to
// a place the player did not choose and nothing anywhere reports an error —
// the only symptom is arriving somewhere else.
//
// Sorting by the DISPLAYED label is what makes the menu answer to what the
// player actually read.
func sortDests(d []CoachDest) {
	sort.Slice(d, func(i, j int) bool { return d[i].Name < d[j].Name })
}

// IsCoachman returns true if the NPC name indicates a coachman/coachwoman.
func IsCoachman(name string) bool {
	return strings.HasPrefix(name, "Coachman ") || strings.HasPrefix(name, "Coachwoman ")
}

// coachmanKey is whether any name filed under key (npcNameKey) may be a
// coachman's (IsCoachman, which its asker still asks of the name).
func coachmanKey(key string) bool {
	return strings.HasPrefix(key, "coachman") || strings.HasPrefix(key, "coachwoman")
}

// warpLocationNames maps warp NPC names to the place they stand in.
//
// Gatekeepers and Harbormasters are the CROSS-WORLD travel NPCs; coachmen only
// move you around within a world, but for the one route the coach network runs
// across worlds (Oggok to Dark Solace: coachnetwork.go). That distinction is the whole reason a world
// change needs one: a coach destination is an (x,y,z) in the world you are
// already in, whereas another world means changing the world index the client
// loads from. Only a client whose table has that world is offered it
// (GetWarpDestinations' loadable; handlers.LoadableWorlds).
var warpLocationNames = map[string]string{
	"Harbormaster Thand": "Freeport",
	// World 8 was guk while worlds came off the memory card (sql/guk_gatekeeper.sql);
	// it is our hard-disk loader's hdd:world8.ESF now, and the real Guk is in
	// Tunaria. Labelled "Guk" until 2026-10-25, which sent a GM's "Guk" to
	// world 8 (F3 20261025-000749).
	"Gatekeeper Krup": "World 8 (HDD)",
	// Odus is a RETAIL world on the disc. It was added as a control for the
	// world-change path (sql/odus_control_gatekeeper.sql) and labelled
	// "Odus (control)"; the path is settled and players use it, so it is Odus.
	"Gatekeeper Sulon": "Odus",
	// World 7 (`secrets2`) — a control that needs no patch deploy at all.
	// The reference server's table entry 7 is a verbatim duplicate of entry 5 (`secrets`),
	// i.e. a DISC world at a high index, already inside the bound our SD raised
	// from 6 to 9. If world 7 crashes the same way world 8 does, the fault is in
	// the world-change path rather than the memory-card loader, and we learn
	// that without shipping anything. See sql/secrets2_control_gatekeeper.sql.
	"Gatekeeper Rilis": "Secrets (world 7 control)",
	// World 9 — Tunaria zone 127 (Widows Peak) lifted whole by cmd/zonelift and
	// streamed off the PS2 HARD DISK. Not authored content: the Zone record is
	// byte-identical to retail's, so this route is the disk backend on trial,
	// not the geometry. See sql/world9_harbormaster.sql.
	"Harbormaster Machado": "Widows Peak (world 9, HDD)",
	// World 22 — an AUTHORED world, one zone, streamed off the hard disk and
	// FETCHED ON DEMAND: nothing describes it to the client but the file in the
	// server's worlds/ directory, since slot 22 already names hdd:world22.ESF.
	// This label is the whole of what a player sees, so rename it here when the
	// world gets a name of its own. See sql/world22_harbormaster.sql.
	"Harbormaster Deuces": "World 22 (authored, HDD)",
	// Gerntar Mines' gatekeeper (EQOA-Data's map: "Gatekeeper Furyfoot to SP",
	// "Gatekeeper Kuggin to GM"): handlers' wayRoutes send him to Kuggin.
	"Gatekeeper Furyfoot": "Gerntar Mines",
	// and the other pair ("Gatekeeper Warvar - Oggok Gate", beside "Door to Oggok
	// Gate" in the Rathe): Threm stands at Tunaria's end of that road.
	// named for its land, so it isn't taken for Oggok's own south gate in the Rathe (Live petition 5584, 2026-11-24:
	// a player sent here looked for Merchant Zogog, who stands at Oggok's gate; the owner: "rename the Oggok Gate destination")
	"Gatekeeper Threm": "Oggok Gate (Tunaria)",
}

// warpOfferedBy is a warp NPC only one other offers, for a route that is a pair
// and no part of the network (a GM's own list, with no one asking, has it too).
var warpOfferedBy = map[string]string{
	"Gatekeeper Furyfoot": "Gatekeeper Kuggin",
	"Gatekeeper Threm":    "Gatekeeper Wavar",
}

// IsWarpNPC returns true if the NPC name indicates a cross-world travel NPC.
func IsWarpNPC(name string) bool {
	return strings.HasPrefix(name, "Gatekeeper ") || strings.HasPrefix(name, "Harbormaster ")
}

// warpNPCKey is whether any name filed under key (npcNameKey) may be a warp
// NPC's (IsWarpNPC, which its asker still asks of the name).
func warpNPCKey(key string) bool {
	return strings.HasPrefix(key, "gatekeeper") || strings.HasPrefix(key, "harbormaster")
}

// GetWarpDestinations returns every warp NPC except the one named excludeName,
// each as a destination at that NPC's own spawn point and world, of the worlds
// loadable takes (nil: all of them).
//
// Mirrors GetCoachDestinations deliberately: routes are discovered from the
// NPCs that exist rather than kept in a second table that could disagree with
// them. Adding a Gatekeeper to a new world therefore wires it up in both
// directions with no code change — which is exactly what connects Freeport and
// the hard-disk worlds here, since Harbormaster Thand was already standing in
// Freeport. A world the asking client cannot load is not offered: picked, it
// moved nothing on the client while the server filed the player under it.
func (w *World) GetWarpDestinations(excludeName string, loadable func(world uint8) bool) []CoachDest {
	w.mu.RLock()
	defer w.mu.RUnlock()

	// a homeland's gatekeeper (one standing in a world the server composed)
	// flies its own people out by its quest, one way: it offers no trips, so
	// a new player who talks to it before the starter quests flies nowhere
	// (its quest answers first, its own lines after: handlers/interact.go)
	if excludeName != "" {
		home := false
		w.eachNamedLocked(excludeName, true, func(npc *NPC) { // npcfind.go
			home = home || npc.Name == excludeName && Composed(npc.World)
		})
		if home {
			return nil
		}
	}

	var dests []CoachDest
	w.eachNamedLikeLocked(warpNPCKey, true, func(npc *NPC) {
		if !IsWarpNPC(npc.Name) || npc.Name == excludeName {
			return
		}
		if by, only := warpOfferedBy[npc.Name]; only && excludeName != "" && excludeName != by {
			return
		}
		// a homeland's gatekeeper (a world the server composed) flies its own
		// people out by its quest, one way: no other warp NPC offers it (a
		// GM's own list, with no one asking, has it)
		if excludeName != "" && Composed(npc.World) {
			return
		}
		if loadable != nil && !loadable(npc.World) {
			return
		}
		label := npc.Name
		if friendly, ok := warpLocationNames[npc.Name]; ok {
			label = friendly
		}
		dests = append(dests, CoachDest{
			Name:   label,
			X:      npc.SpawnX,
			Y:      npc.SpawnY,
			Z:      npc.SpawnZ,
			Facing: npc.SpawnFacing,
			World:  npc.World,
		})
	})
	sortDests(dests)
	return dests
}

// GetCoachDestinations returns all coachman destinations except the one named
// excludeName, restricted to coachmen standing in world `inWorld`.
// Each destination uses the coachman's spawn position as the teleport target.
//
// The world filter is not currently load-bearing — every coachman is in
// Tunaria — but a coach route carries no world change, so an out-of-world
// coachman appearing in this list would teleport the player to another world's
// coordinates while leaving them in this one. Cheaper to exclude than to debug.
func (w *World) GetCoachDestinations(excludeName string, inWorld uint8) []CoachDest {
	return w.coachDestinations(excludeName, func(n *NPC) bool { return n.World == inWorld })
}

// GetCoachDestinationsEveryWorld is GetCoachDestinations of every world: what a
// coachman on the network picks his neighbours from (CoachMenu), as Oggok's run
// to Dark Solace across worlds.
func (w *World) GetCoachDestinationsEveryWorld(excludeName string) []CoachDest {
	return w.coachDestinations(excludeName, func(*NPC) bool { return true })
}

// coachLandOut is how far in front of a coachman (along his facing) a coach
// sets its rider down: on his own spot the rider stood in the coach beside him
// (Live petition 5131, 2026-11-15: "Spawning inside of coaches
// instead of in front of them").
const coachLandOut float32 = 5

// coachLandDrop is the most a coach's rider is set down above the floor
// under it.
const coachLandDrop float32 = 3

// coachFloorLocked reports a floor at (x, z) within coachLandDrop under y, or
// above it within a step: where a rider set down at y stands. With no ground
// it is taken that there is. Heirloom petition 2229 ("hit 'guk'
// on fp coach and fell through the floor while loading"): Coachman Inkcap
// stands in the Homelands' Guk at y -2 on a floor that ends within
// coachLandOut of him, the ground above at 59; set down in front of him, the
// rider had nothing under him and fell to the bottom of the world (-1000).
// Must be called with the lock held.
func (w *World) coachFloorLocked(world uint8, x, y, z float32) bool {
	if w.ground == nil {
		return true
	}
	h, ok := w.ground.Floor(world, x, y, z)
	return ok && y-h <= coachLandDrop
}

func (w *World) coachDestinations(excludeName string, keep func(*NPC) bool) []CoachDest {
	w.mu.RLock()
	defer w.mu.RUnlock()

	var dests []CoachDest
	w.eachNamedLikeLocked(coachmanKey, true, func(npc *NPC) { // npcfind.go
		if IsCoachman(npc.Name) && npc.Name != excludeName && keep(npc) {
			dests = append(dests, w.coachDestLocked(npc))
		}
	})
	sortDests(dests)
	return dests
}

// coachLandAround is where around a coachman a rider may be set down, in turn:
// in front of him, then at his right, his left and behind him (turns of his
// facing), each coachLandOut out.
var coachLandAround = [...]float64{0, math.Pi / 2, -math.Pi / 2, math.Pi}

// coachDestLocked is the stop a coachman's stable is in the other coachmen's
// menus: his town, and where a rider is set down (in front of him; where there
// is no floor in front, beside or behind him; with floor at none of those, his
// own spot). Set down around him, the rider faces him, the camera behind
// (CLIENT's Respawn: SetLocation with the 0x00B2's heading, then
// SetOrbitAngleBehind), so his menu is a press away (Heirloom petition 3091:
// "when you arrive at a coach you are not facing the coachman"); on his own
// spot, his way, as before. Heirloom petition 3301 (2026-11-26: "when i coach
// to guk im inside the coachman ... stuck between him and the mushroom"): the
// Homelands' Guk's Coachman Inkcap has no floor in front of him (petition
// 2229), so his riders were set down on his own spot, inside him (a creature is
// solid: creature-collision-20261024.md), and walked out behind him into the
// mushroom; now beside him where the floor is. Must be called with the lock
// held.
func (w *World) coachDestLocked(npc *NPC) CoachDest {
	label, _ := coachLabel(npc)
	x, z, facing := npc.SpawnX, npc.SpawnZ, npc.SpawnFacing
	for i, turn := range coachLandAround {
		f := float64(npc.SpawnFacing) + turn
		ax, az := npc.SpawnX+coachLandOut*float32(math.Sin(f)), npc.SpawnZ+coachLandOut*float32(math.Cos(f))
		// in front is taken unless the floor is missing there but under his own
		// spot (as before); around him only where the floor is
		if (i == 0 && !w.coachFloorLocked(npc.World, npc.SpawnX, npc.SpawnY, npc.SpawnZ)) || w.coachFloorLocked(npc.World, ax, npc.SpawnY, az) {
			x, z, facing = ax, az, faceBack(float32(math.Mod(f+4*math.Pi, 2*math.Pi)))
			break
		}
	}
	return CoachDest{
		Name:     label,
		X:        x,
		Y:        npc.SpawnY,
		Z:        z,
		Facing:   facing,
		World:    npc.World,
		Coachman: npc.ServerID,
	}
}

// faceBack is the heading that looks back at one facing h from in front of
// it: h turned half round, in [0, 2pi).
func faceBack(h float32) float32 {
	b := math.Mod(float64(h)+math.Pi, 2*math.Pi)
	if b < 0 {
		b += 2 * math.Pi
	}
	return float32(b)
}

// sendPlayerDied sends OpcodeCharacterDied (0x005E).
func (w *World) sendPlayerDied(sess *session.Session) {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeCharacterDied)
	writer := buffer.NewWriter(msg.Span())
	writer.WriteUint16(uint16(protocol.OpcodeCharacterDied))
	msg.SetSize(writer.Position())
	sess.Queue().AddWithSequence(msg)
	sess.SetSelfDown(true) // StandSelf, at the respawn
}

// sameNPCName reports two NPC names the same but for case and the spaces at
// their ends: a name the code holds (a #tele place's NPC, a camp's creature in
// camps.go) names the NPCs of the database however their case was made
// (tools/fix_npc_name_case.py lowercases a generic name: "Goblin Excavator"
// is "goblin excavator" now).
func sameNPCName(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// SpawnOfNPC returns the spawn point and world of the NPC of this name
// (sameNPCName), or ok=false if no such NPC is loaded. Of several of the name
// it is a row's before a copy's, the lowest id's of those (it was whichever the
// map's random order gave first).
//
// It reports the SPAWN rather than the live position deliberately: a wandering
// or pushed NPC would otherwise make a named teleport land somewhere new every
// time it was used, and the spawn is the point the DB row actually asserts.
func (w *World) SpawnOfNPC(name string) (x, y, z, facing float32, world uint8, ok bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	var found *NPC
	w.eachNamedLocked(name, true, func(npc *NPC) { // npcfind.go
		if !sameNPCName(npc.Name, name) {
			return
		}
		if found == nil || npc.Temporary == found.Temporary && npc.ServerID < found.ServerID || !npc.Temporary && found.Temporary {
			found = npc
		}
	})
	if found == nil {
		return 0, 0, 0, 0, 0, false
	}
	return found.SpawnX, found.SpawnY, found.SpawnZ, found.SpawnFacing, found.World, true
}

// SpawnOfNPCNear is the spawn of the NPC of that name (sameNPCName) in the
// world whose spawn is nearest (x, z), within reach of it: one of a camp's many creatures
// of a name (a #tele camp's anchor), not a namesake across the world. A GM's
// temporary copy is not one.
func (w *World) SpawnOfNPCNear(name string, world uint8, x, z, reach float32) (sx, sy, sz, facing float32, wld uint8, ok bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	best, bestID := reach*reach, EntityID(0)
	w.eachNamedLocked(name, false, func(npc *NPC) { // npcfind.go
		if !sameNPCName(npc.Name, name) || npc.World != world || npc.Temporary {
			return
		}
		dx, dz := npc.SpawnX-x, npc.SpawnZ-z
		// the nearest, the lower id of two as near (they are asked in no order)
		if d := dx*dx + dz*dz; d < best || (d == best && (!ok || npc.ServerID < bestID)) {
			best, bestID = d, npc.ServerID
			sx, sy, sz, facing, wld, ok = npc.SpawnX, npc.SpawnY, npc.SpawnZ, npc.SpawnFacing, npc.World, true
		}
	})
	return
}

// GetNPCsInRadius returns NPCs within radius of (x,z).
func (w *World) GetNPCsInRadius(x, z, radius float32) []*NPC {
	w.mu.RLock()
	defer w.mu.RUnlock()

	r2 := radius * radius
	var result []*NPC
	for _, npc := range w.NPCs {
		dx := npc.X - x
		dz := npc.Z - z
		if dx*dx+dz*dz <= r2 {
			result = append(result, npc)
		}
	}
	return result
}

// BeginWarp commits a player's destination world and hands back the next
// teleport counter, under the world lock.
//
// IT EXISTS BECAUSE OF WHO CALLS IT. `player.World = x` and
// `player.TeleportCounter++` are written directly all over the handlers, which
// is safe there because those run on the goroutine the UDP listener serialises.
// The account pages run on an HTTP goroutine and race the tick loop, so the same
// two writes have to be one locked operation — and the counter especially, since
// an increment read-modify-writes.
//
// `worldChanged` is reported rather than recomputed by the caller for the same
// reason: comparing before and after outside the lock is the race this closes.
// `facing` comes back so a caller with no opinion can keep the one the player
// already has without a second locked read.
func (w *World) BeginWarp(id EntityID, world byte) (facing float32, counter uint32, worldChanged, ok bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	p, found := w.Players[id]
	if !found {
		return 0, 0, false, false
	}
	if world == DuelArenaWorld && w.duels.arenaMove != nil && p.arenaStay == nil {
		return 0, 0, false, false
	}
	if p.World != world && worldLockedFor(p, world) { // a locked content pack's (contenthold.go)
		return 0, 0, false, false
	}
	worldChanged = p.World != world
	w.raidPlacementLocked(p, world)
	p.World = world
	p.TeleportCounter++
	return p.Facing, p.TeleportCounter, worldChanged, true
}

// WarpPoint is one cross-world travel NPC, identified by its own NAME rather
// than by its label.
//
// GetWarpDestinations returns labels because a dialogue box shows labels and
// nothing has to refer to a route afterwards. Something outside the game has to
// name a destination back to the server, and a label is display text — it is
// renamed the moment a world gets a real name, and every saved link would break.
// The NPC name is the thing that already keys the rest of this system.
type WarpPoint struct {
	NPC             string
	Label           string
	World           uint8
	X, Y, Z, Facing float32
}

// WarpPoints lists every cross-world travel NPC of the worlds loadable takes
// (nil: all of them), in the same order and with the same friendly labels a
// Harbormaster's own menu uses.
//
// No exclusion: a Harbormaster leaves ITSELF out because a player standing in
// front of one cannot usefully travel to it. A caller who is not standing
// anywhere wants the whole set, Freeport included.
func (w *World) WarpPoints(loadable func(world uint8) bool) []WarpPoint {
	w.mu.RLock()
	defer w.mu.RUnlock()

	var out []WarpPoint
	w.eachNamedLikeLocked(warpNPCKey, true, func(npc *NPC) { // npcfind.go
		if !IsWarpNPC(npc.Name) {
			return
		}
		// a homeland's gatekeeper is no route a player could ask a
		// Harbormaster for (GetWarpDestinations)
		if Composed(npc.World) {
			return
		}
		if loadable != nil && !loadable(npc.World) {
			return
		}
		label := npc.Name
		if friendly, ok := warpLocationNames[npc.Name]; ok {
			label = friendly
		}
		out = append(out, WarpPoint{
			NPC: npc.Name, Label: label, World: npc.World,
			X: npc.SpawnX, Y: npc.SpawnY, Z: npc.SpawnZ, Facing: npc.SpawnFacing,
		})
	})
	sort.Slice(out, func(i, j int) bool {
		if out[i].World != out[j].World {
			return out[i].World < out[j].World
		}
		return out[i].Label < out[j].Label
	})
	return out
}

// SetBind sets player id's bind point (spiritmaster.go in handlers).
func (w *World) SetBind(id EntityID, b Bind) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.Players[id]
	if p == nil {
		return false
	}
	p.Bind = b
	return true
}

// BindOf is player id's bind point, if it has one.
func (w *World) BindOf(id EntityID) (Bind, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.Players[id]
	if p == nil || !p.Bind.Set {
		return Bind{}, false
	}
	return p.Bind, true
}

// EachSessionPlayer calls fn with every session in the world and its player.
// fn must not call back into the World.
func (w *World) EachSessionPlayer(fn func(s *session.Session, p *Player)) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.SessionManager == nil {
		return
	}
	w.SessionManager.ForEach(func(s *session.Session) bool {
		if s.CharacterInWorld() {
			if p := w.sessionPlayerLocked(s); p != nil {
				fn(s, p)
			}
		}
		return true
	})
}
