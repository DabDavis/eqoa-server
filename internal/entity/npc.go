package entity

import "time"

// NPC is a flat struct containing all NPC fields.
// Replaces 11+ ECS components with direct field access.
type NPC struct {
	// What every player's view reads of each NPC near it (viewCandidatesLocked)
	// comes first, in two of the processor's 64-byte lines: the views read some
	// hundred thousands of NPCs a second out of 61,000, few of them in its cache, and
	// each line more is another wait. TestNPCFirstLines holds it there.

	ServerID EntityID
	X, Y, Z  float32
	Facing   float32
	// Owner is the player whose pet it is (pet.go), 0 for any other NPC.
	Owner EntityID
	// Instance is the copy of an instanced world it stands in (homes.go), 0 every copy (the yard's board); an
	// NPC with an owner stands in its owner's
	Instance uint32
	// World is the world index this NPC lives in (0=Tunaria … 8=Guk), from the
	// npcs.world column. Until Guk there was exactly one world and nothing
	// needed to ask; now an NPC at Guk's (1200, 0, 1000) and a Tunarian at the
	// same coordinates are different places, so visibility has to filter on it.
	World uint8
	Dead  bool
	// Temporary is a GM's /spawn (devspawn.go): it has no database row, and
	// once dead it leaves the world after its corpse time instead of
	// respawning.
	Temporary bool
	// SpawnOnly keeps it out of the world for good (spawnonly.go, table
	// npcspawnonly): the original a quest's spawn event copies, in no view,
	// fighting no one, standing on its spawn. Its copies are not.
	SpawnOnly bool
	// contentHeld keeps it out of every view while a locked content pack names
	// it (contenthold.go).
	contentHeld bool
	// wardDown is a door's ward held out of the world while its guardian is dead
	// (doorwards.go)
	wardDown bool
	// offHours is an NPC of a time of day (npctime.go) held out of the world
	// outside it
	offHours bool
	gukProp  *gukMini // temporary cue owned by a pull
	// HiddenUntil keeps it out of every view until then (gmlive.go): an NPC
	// the GM panel changed leaves each client's channels and comes back as
	// a new entity, made from its new record.
	HiddenUntil time.Time
	Name        string
	// Title is a line over its name (npctitle.go, table npctitle by its
	// row): "" none.
	Title   string
	ModelID int64
	NPCType int

	// What the channels' pass reads of every creature on a client each tick
	// (putNPCUpdate, fillChanEntryLocked, plainLocked), side by side, then what
	// the wander reads of every one near a player (roam.go), on 64-byte lines of
	// their own: lookLines and roamLines ask for them ahead, many creatures' at
	// once (npctouch.go), and TestNPCLines holds them there. Until 2026-12-28 they
	// lay on some twenty of an NPC's forty lines, and waiting for those, one after
	// another, was most of both passes' time (the owner: "optimize the ticks ...
	// for the server to hold many more"). What its fights, its loot and the
	// scripts use comes after.

	// key is NPCClassKey(Name) as classKey last made it (npckey.go)
	key npcKey
	// Model (ModelID is among the first)
	Size float32
	// Art is a player's pet's look past any body CHAR.ESF holds (a mastery
	// rank's PetArt: a zone's prop, a player's catapult; cmpetlook.go), sent
	// in place of ModelID to a client that draws it (decorlights.go's
	// petArtViewLocked); 0 none
	Art uint32
	// CopyOf is the npcs row a copy (Temporary: a spawn's, SpawnNPCCopy) was
	// made from, 0 for any other NPC (npcrow.go): a table's row key ("#n")
	// holds for the copies of that row too.
	CopyOf EntityID
	// CurrentEnemy is whom it fights, 0 for none; DummyTarget the one a training
	// dummy fights: a player, or a player's pet or mercenary (Dummy)
	CurrentEnemy EntityID
	DummyTarget  EntityID
	// Scripted targets can set the client's reach bit independently of their model.
	reachOverride uint16
	// WornMask is the pieces of WornPieces with a record (below), 0 but for a mercenary
	WornMask uint16
	// Health
	HP, MaxHP int
	Level     int
	// Effects is the spells on it (cast.go): damage ticks, holds, slows.
	Effects  []*ActiveEffect
	shadowOf *NPC // image of the heroic Guk assassin
	// tmpl is the class template it fights by (classtemplate.go), nil for
	// none; tfight its fight by it (its abilities' clocks, its cast's time, its
	// special), nil out of one: tens of thousands of NPCs, a handful fighting by one.
	tmpl        *ClassTemplate
	tfight      *templateFight
	dungeonLook *dungeonActorLook // recipe-owned actor dyes and piece auras
	// challenge is the duel Mr. Moogie's challenge stood it in (metalmoogie.go):
	// the one player it fights and the one alone who may hurt it, and whose its
	// corpse's loot is; nil for every other NPC. Its corpse keeps it.
	challenge *npcChallenge
	// siege marks a siege's King or gate (siege.go): its match, the one side
	// that may hurt it; nil for every other NPC. Its corpse keeps it.
	siege *npcSiege
	// add is its tie to the creature whose summon called it (summon.go): whose
	// fight it joined, and its share of that creature's figures; nil for every
	// other NPC. Its corpse keeps it (a corpse of nothing: handlers' loot).
	add *addTie
	// merc is a hired mercenary's (merc.go: Owner its hirer's); nil for every other NPC
	merc *mercState
	// monkey is a Barrel of Monkeys' monkey's (monkeys.go: never owned)
	monkey *monkeyState
	// totem is a Totemcaller's totem's (totem.go: never owned)
	totem *totemState
	// cloud is the cloud a body standing in one is of (groundcloud.go: never a target)
	cloud *groundCloud
	// NPCEquipment; the two hands' attack types are npcHandTypes'
	PrimaryWeapon   int
	SecondaryWeapon int
	Shield          int
	Torso           int
	Tint            int // its armour's tint (npcs.unk_o): the channel's 99-104, $Tints' 0-14
	Forearm         int
	NPCGloves       int
	NPCLegs         int
	Feet            int
	Head            int
	HairColor       int
	HairLength      int
	HairStyle       int
	Face            int
	RobeStyle       string
	Race            string
	// swing is its npcswing rule (npcswing.go): the attack types a GM set for its hands
	swing         npcSwingSet
	PrimaryType   byte
	SecondaryType byte
	buggupShell   bool
	shutakiMist   bool
	gukTest       bool // spawned in the test board instance
	gukProtected  bool // held passive and unattackable while its instance's Guk ward stands
	// stepPlaced is a creature a step placed in a dungeon's instance (SpawnNPCCopyIn: a
	// heroic raid's trigger spawn), not one its opening made: on its own spawn, with
	// what the step made of it, which a keep restart carries (keepdungeon.go)
	stepPlaced bool
	// NoSelect: no client may select it (npctitle's noselect, npctitle.go):
	// its channel's byte 26 bit 0 clear, as a decoration's.
	NoSelect bool
	// Dummy is a training dummy's kind (dummy.go), by its name
	Dummy DummyKind
	// nature is whether it attacks on sight (aggro.go's hostileLocked): 0
	// not looked at, 1 it does, -1 it does not; natureGen the GMs' rules it
	// was looked at under.
	nature    int8
	natureGen uint32
	// guardHit: a town guard has engaged it since its fight began, so its
	// kill is the guards' (guards.go); townGuard: it is a town's guard, as
	// looked at under the social rules of generation guardGen.
	guardHit  bool
	townGuard bool
	guardGen  uint32

	// Movement on the state channel (npcmove.go): the velocity in units a
	// second (bytes 40-42) and the animation CLIENT plays (byte 58, a
	// VICSpriteAnimID: 0 stand, 1 walk, 3 run; a corpse's 14 is written by
	// the channel). All zero for an NPC standing still, as before.
	VelX, VelY, VelZ float32
	Loco             byte
	// petPaired: it is a creature's own pet, who walks with its owner, and
	// ownsPets one that has such pets (companion.go's pairs, linkCompanionsLocked)
	petPaired, ownsPets bool
	// inWorld: it is the world's own under its id, so who keeps a pointer to it
	// need not ask the map (npcsets.go's inWorldLocked)
	inWorld bool
	// roam is its wander round its spawn (roam.go), and spots the places it
	// wanders between, with the ways between them it has tried (roam.go's
	// leg cache; nil until it first wanders on the ground). spots outlives
	// roam: a death, a fight or no player near leaves them.
	// moveKind is what the tables say of its walk, kept (movement.go), and dice
	// its wander's own random source (wanderdice.go); roamPass is
	// the last look for the creatures near players that found it (World.roamPass).
	roam roamState
	// SpawnPoint
	SpawnX, SpawnY, SpawnZ float32
	SpawnFacing            float32
	moveKind               moveKind
	spots                  *wanderSpots
	dice                   wanderDice
	roamPass               uint32
	// RoamRadius is how far from its spawn a creature wanders (roam.go); 0 for none.
	RoamRadius float32
	// wereHunt is a werehunter's hunt of a player in a were form and its clock
	// (werehunter.go), nil for an NPC that never hunted.
	wereHunt *wereHuntNPC
	// onGround: it spawned on the terrain of the world's ground, so its moves
	// take its floor (groundnpc.go); groundKnown once that was looked at;
	// spawnLift how far above that terrain it spawned (a house's floor over
	// the street: Neriak's tavern's 0.77), which its wander is tested for
	// walls above too (movement.go). spawnPlaced: the floor it spawned on is
	// something placed's (a mausoleum's slab, a tower's floor: a ground that
	// is Stands, groundnpc.go), so its wander may keep to such floors;
	// spawnDeck: that floor is further over the terrain than spawnedAbove,
	// where it stood off the ground before the ground knew placed floors, and
	// does not wander, as then (movement.go's movementLocked). spawnFloor:
	// the floor it spawned on, the slime's surface it keeps to for a
	// creature of the water in the slime (water.go's keepsInLocked).
	groundKnown, onGround  bool
	spawnPlaced, spawnDeck bool
	spawnLift              float32
	spawnFloor             float32
	// under: where it stands another floor is over its own within its body
	// (groundnpc.go's movedUnderLocked), wasUnder before its last grounding
	under, wasUnder bool
	// diving is a creature of the water off its own depth after its enemy (waterdepth.go)
	diving bool
	// swimming: it is at the water's surface, swimming (water.go's
	// swimLocked); surface the height of that surface, found last
	swimming  bool
	surface   float32
	gukMini   *gukMini // original encounter spawn
	gukBraced bool     // Trub's knights
	// portBound is a quest's bind on it (port.go): rooted, no port, for this
	// life; a hit never frees it
	portBound bool
	// petOf is the creature whose own pet this is, made beside it from its npcpets rule (creaturepets.go): a copy
	// (Temporary) of the rule's template row, paired with it alone. 0 for any other NPC.
	petOf EntityID
	// Charm is a charm's hold on it (charm.go): what it was before, put
	// back when the charm ends or it comes back after dying; nil for a
	// creature no one charmed.
	Charm *charmHold
	// GMSpawn is a GM's spawn (#spawn, the panel's spawn_npc: SpawnGMCopy) or one
	// of the companions it brought: a keep restart carries it alive
	// (keepgmspawn.go). gmCompanionOf is the GM's spawn whose companion it is
	// (gmcompanions.go), 0 none.
	GMSpawn       bool
	gmCompanionOf EntityID
	// questHeld is when it is set on its quest's player, attacking no one
	// before (questwait.go); zero for no wait.
	questHeld time.Time
	// chase is a fight's movement: its chase, its leash and the way home
	// (chase.go).
	chase chaseState
	// AggroState
	Threats map[EntityID]int64

	sceneDown bool // a temporary trigger actor held at one HP during dialogue
	duelist   bool // a duel's or PvP's stand-in for a player or its pet (duelStandIn)
	// picks is how many pickpockets took from it this life, all rogues' (workbookmore.go)
	picks int

	// gmScaleBase is its size before a GM's /scale (gmscale.go), 0 when unscaled.
	gmScaleBase float32

	// NPCInfo (NPCType is among the first)
	NPCID int

	// WornPieces, and WornMask above: the item records a mercenary wears on the
	// pieces an aura can be on (MercLook's; pieceaura.go), none for others
	WornPieces [AuraSlots]int
	// WornItems: the copies a mercenary holds (MercLook's), none for others
	WornItems [AuraSlots]int
	// HiddenParts: the parts of a mercenary's look its hirer hides (MercLook's
	// Hidden: /merc helm off), their auras too; none for others
	HiddenParts uint16
	// kit is what its row holds in the hands and on the arm, of which
	// PrimaryWeapon, SecondaryWeapon and Shield carry what this spawn's roll
	// gave it (heldgear.go)
	kit npcKit
	// levelDraw is how far over its row's level (under it, below 0) the Level of
	// this life of its is (levelroll.go: ownLevel)
	levelDraw int

	LastCombatTime time.Time
	// Power is a pet's (summoned or charmed), regenerated as a player's
	// (npcregen.go); a creature that is nobody's pet keeps none
	Power, MaxPower int

	// Core stats
	Speed   float32
	Faction byte

	// Class is the NPC's class (WAR=0 ... ALC=14), from the npcclass table
	// by its name; it picks the NPC's melee swing (rounds.go).
	Class int

	// effMaxHP is what a pet's effects add to its maximum hit points now,
	// MaxHP holding it (syncEffectMaxHP, pet.go).
	effMaxHP int
	// heldMaxHP is what a sethp's ceiling takes off a pet's maximum now
	// (cap_pets: bossmoments.go), MaxHP without it (setEffectMaxHP).
	heldMaxHP int

	// Combat — computed from level via SOE formulas
	OffMod       int
	DefMod       int
	WeaponDamage int

	// RespawnTime is how long after its corpse goes (corpse.go) it comes back; with
	// RespawnMax above it, the shortest of a window, each death's time drawn in it
	// (respawnDue, respawnwindow.go).
	RespawnTime time.Duration
	RespawnMax  time.Duration
	DeathTime   time.Time
	// CorpseGone is when its corpse left the world: emptied and closed, or
	// decayed (corpse.go). Zero while it is alive or its corpse still lies.
	CorpseGone time.Time
	// returnHeld keeps a dead one from coming back before then: a trigger's hide
	// over what its fighters killed (HoldDeadNPCsIn, gmtriggers.go); zero none.
	returnHeld time.Time
	// corpseHeld keeps its corpse lying until then at least: a raid's loot rolls and
	// its winners' time (corpse.go's HoldCorpse); zero none.
	corpseHeld time.Time
	// soloDecay is its corpse's time under the rule outside a raid (corpsesolo.go: 10
	// minutes, no lingering copy, its return counted from its going), set at the death
	// of a lootable corpse and taken off at a raid's kill; zero the older rule.
	// corpseChecks is how many openings have put its decay back (at most
	// world.corpse_checks_max).
	soloDecay    time.Duration
	corpseChecks int

	// lowRun is its run from its enemy near death (lowhealthrun.go)
	lowRun lowRun

	// way is a pet's or a mercenary's way round what stands between it and
	// whom it goes to (petwalk.go).
	way petWay

	// fslot is a follower's place round whom it follows (followslot.go).
	fslot followSlotCache
	// fstuck is a pet's watch on its way to whom it follows (followstuck.go).
	fstuck followStuck
	// fightStuck is when a pet fighting a target on another floor, with no way
	// to it, began to stand so (followstuck.go fightUnstuckLocked); zero: not
	// standing so
	fightStuck time.Time
	// petPulled is a creature a player's pet has fought in this fight, pullStuck its watch on
	// its way to its enemy (petpull.go)
	petPulled bool
	pullStuck pullStuck

	// path is where it is on the path a GM gave it (path.go).
	path pathState

	// AggroBehavior (RoamRadius is among the wander's)
	AggroRadius float32
	LeashRadius float32

	// damageBy is the damage each player made on it this life, its pets' and mercs' counted to it (killcredit.go)
	damageBy map[EntityID]int64
	// fought is the characters that acted against it in this fight, themselves or by what is theirs;
	// helped, by helper, whom each healed or buffed in it (fightshare.go)
	fought map[uint32]bool
	helped map[uint32]map[uint32]bool
	// petDamage is what of it pets and mercs made (attend.go)
	petDamage int64
	// Zaoran Plateau rewards require one direct player action by the winning group.
	zaoranGroups    map[int64]bool
	zaoranResetAt   time.Time
	zaoranUnclaimed bool // this death earned no lootable corpse
	// hcHate is every holder of its hate this life, as a Hardcore character's
	// kill reads it (hcrules.go)
	hcHate     map[EntityID]hcHolder
	healOnly   map[EntityID]bool // on its hate list for healing what it fights, and nothing else (healonly.go)
	hurt       map[EntityID]bool // whom it has damaged in its fight, players and pets (petwait.go)
	LastCombat time.Time

	// QuestSpawn is a Temporary copy a quest step's spawn event placed
	// (SpawnForQuest): the quests take it away when the step is done.
	QuestSpawn bool
	lava       *lavaSpawn
	lavaWave   bool
	// questWeakenHP is the ordinary maximum of a quest spawn still eligible
	// for its pre-pull potion; cleared when weakened or when engaged.
	questWeakenHP int
	// questWeakened: its pre-pull potion took (WeakenQuestSpawn), so a later
	// carrier is told so rather than nothing.
	questWeakened bool
	// EventAggro is a GM trigger's hostile spawn (gmtriggers.go): it
	// attacks any player on sight, in a town too, whatever their levels.
	EventAggro bool
	// campBat is a bat of a vampires' bat camp, batCarrier the one of them whose
	// death infects (batcamp.go)
	campBat, batCarrier bool
	gukRally            *gukMini // the captain whose drum reached this creature
	// castsAt is the NPC a trigger's sic set it on to fight by its whole class
	// template (SetNPCOn's casts, classtemplate.go): its casts and specials land
	// on that NPC too, where a fight between two NPCs is their melee alone. 0 none.
	castsAt EntityID
	// keptEvent is a trigger's spawn or a GM's (keeptrigger.go, keepgmspawn.go) a
	// keep restart made again under its id: the clients' slots go on describing it
	// (keep.go's RestoreView)
	keptEvent bool
	// corpseLeft is a corpse a row's creature left where it fell (corpselinger.go)
	// whose loot the handlers have not taken over yet: no one's to open until then
	corpseLeft bool
	// keptMoved is a creature a keep restart put on its row's new place, a data step
	// having moved its spawn (keepnpc.go): every client that had it in view is made to
	// let go of it (RestoreView), so it comes in again where it stands, not sliding there
	keptMoved bool

	// Its melee round (rounds.go): when it began, how many of its hits
	// have landed, and at whom
	RoundStart  time.Time
	RoundHits   int
	RoundTarget EntityID
	// roundTurned: its enemy changed since its round began (turnRoundLocked)
	roundTurned bool

	// dummyHate is what each one in a dummy's reach has been told on it, a
	// player, a pet or a mercenary: it fights the one with the most (dummy.go)
	dummyHate map[EntityID]int64
	// DummyHits is how many times as hard a sparring dummy hits, its hits and
	// its element's strike, by its name ("Sparring Dummy x2": DummyHitsOf); 1
	// for every other
	DummyHits int

	// kindRow is the npcs row of the kind a camp's spawn or a placeholder stands
	// as, 0 when that is its own row's (makeKindLocked)
	kindRow EntityID
	// TitleColor is its title plate's colour, CLIENT's NameColors index: 0
	// an NPC's gold, 1 blue, 2 green (npctitle.go).
	TitleColor uint8
	// RareRow is the npcs row of the rare an npcrare placeholder stands as
	// (npcrare.go), 0 for any other NPC: while it stands so, row() is the
	// rare's row and every table keyed by row ("#n") gives it the rare's
	// rules, not its placeholder's. Its ServerID (its spot, respawn, rule,
	// spawn-only check and kept state) stays the placeholder's.
	RareRow EntityID

	// GenieOf is the player whose lamp brought it (genie.go): never a pet
	// (Owner 0), 0 for any other NPC.
	GenieOf EntityID
	// PortalOf is the player whose item opened it (summonportal.go): never a
	// pet (Owner 0), 0 for any other NPC.
	PortalOf EntityID

	// CorpseDecay is how long its corpse lies when not the world's
	// (`world.corpse_decay`, corpse.go): a pet's (pet.go); 0 the world's.
	CorpseDecay time.Duration

	// SwingFixed makes SwingKind its swing whatever its class and level
	// (rounds.go): an enchanter's pet's (pet.go), a necromancer's zombie's,
	// mummy's and spectre's (petrotation.go). SwingRound is its round's
	// length when not the swing's delay (the spectre's 5.2 s), 0 for that.
	SwingFixed bool
	SwingKind  int
	SwingRound time.Duration

	// A sparring dummy's element (an index of SparElements), the rounds it
	// has swung in its fight and the start of the round it last struck with
	// that element in (sparring.go).
	SparElement int
	SparRounds  int
	SparStruck  time.Time

	// charmDied: it died charmed (charm.go releaseCharmLocked), its corpse one
	// of nothing (CorpseOfNothing) until it comes back, in charmHome, the world
	// it was charmed in (respawnNPCLocked).
	charmDied bool
	charmHome uint8

	// regenAt is when it next heals out of a fight (npcregen.go), zero with
	// no clock running: in a fight, whole, or not yet seen out of one. Any
	// threat, hit or damage over time zeroes it. healing: it has begun to
	// heal and is not yet whole (for the log's one line a fight).
	regenAt time.Time
	healing bool

	// GMHeld keeps it from coming back after its death: a GM's Kill
	// Spawner (gmchannel.go), until Unkill Spawner or a cold restart (one
	// that keeps the sessions keeps it too: keepnpc.go).
	GMHeld bool

	// tbase is what it was without its class template (tmpl), kept while it has one
	tbase templateBase
	// mythic is the scripted fight it is the boss of (mythicnagafen.go), nil for none
	mythic   *mythicFight
	skyTwins *skyTwinsFight
	// kinIdleNext is when its heal of its kin out of its own fights may come
	// next (kinheal.go)
	kinIdleNext time.Time
	// abilityReady is when each of its template's abilities with a cooldown
	// may be cast again, by abilityKey (abilitytimes.go): on the creature, not
	// its fight, so a fight's end and its death leave it; a restart that keeps
	// the sessions carries it (keepnpc.go). nil for none.
	abilityReady map[string]time.Time
	// wereReady is when a were's infection ability is ready again (werecrit.go:
	// zero, ready), on the creature and not its fight, and spawnGen its spawn's
	// generation: a death and a new spawn make it ready and count one more
	// (respawnNPCLocked); a restart that keeps the sessions carries both
	// (keepnpc.go)
	wereReady time.Time
	spawnGen  uint32
	// lootSeed is a copy's or a temporary's own loot seed (spawnloot.go), 0 until
	// asked: a row's comes of the world's salt, its id and spawnGen
	lootSeed uint64
	// lootAsk is this spawn's ask for its loot and, once rolled, the loot
	// (spawnlook.go); nil for a creature that shows its kit as it is. lootShown
	// is the hands (heldPrimary ...) whose look that loot set, and lootWithout
	// those of them its kit's roll had left empty
	lootAsk                *spawnLootAsk
	lootShown, lootWithout uint8

	// sheet is a workbook pet's petstats row (petstats.go), nil for every
	// other NPC
	sheet *petSheet
	// A summoned pet without a workbook sheet can have a creature resist
	// profile on its combat template. Its wild NPC AI stays detached.
	petResists *ClassTemplate

	// moogieWarned and moogieOK are Mr. Moogie's own (moogie.go, Heirloom petition 3331): the players
	// he has warned off ("You are outmatched", when) and those who attacked him again after it, each with
	// the time its consent lasts to once off his hate list; nil for every other NPC
	moogieWarned, moogieOK map[EntityID]time.Time
	// taunt is the last taunt that took it, a player's or a merc's (taunthold.go): who, and until when
	// it fights the taunter whatever the others' hate
	taunt tauntHold
	// noHeal: nothing heals it (Metal Moogie V5 after his malfunction: metalv5.go); selfHealed: a heal of
	// its template's own has landed on it this life (V5's Self Repair, his script's)
	noHeal, selfHealed   bool
	coldImmune           bool // the Red Queen's authored immunity
	icetombKing          bool // faster run and immunity to roots and snares
	listedRaidBoss       bool // the shard's curated raidbosslist
	icetombQueenMeleePct uint8
	// turkeyWaves is the summons the event's Turkey King called in his fights before this one, his
	// templateFight.summoned kept as his hurt is (thanksgiving.go's turkeyKeepsHurt); 0 for every other NPC
	turkeyWaves uint32

	// reserve keeps it for the party that woke it (reserve.go): no one else may hurt it, and it
	// notices no one else; nil for every other NPC
	reserve *npcReserve

	// withMaster: it died with its master (masterdeath.go), its body lying
	// petDismissedLies, a corpse of nothing; its next life clears it
	withMaster bool
	// masterPet: a creature's own pet (companion.go's pairs, a GM trigger's resummoned spawn:
	// MarkMasterPet), set at its death (killNPC), a corpse of nothing whichever of it and its master died
	// first (ticket 2008); its next life clears it
	masterPet bool
	// NoLoot: a GM trigger's spawn of a corpse of nothing (its step's noloot: the Erych
	// Arbiter's first two lives, the shard and keys on her last)
	NoLoot bool
	// EmptyCorpse opens for removal on close, but never carries rewards.
	EmptyCorpse bool
	// familiar is a familiar's (familiar.go: never owned); nil for every other NPC
	familiar *familiarState
	// mercPet is the merc whose pet this is (mercpet.go: Owner its merc's
	// hirer's), nil for every other NPC
	mercPet *mercState
	// racialPet: summoned by a racial ability (racialpet.go), its hit points the
	// same whatever its owner's class
	racialPet bool
}

// isMerc reports a hired mercenary.
func (n *NPC) isMerc() bool { return n != nil && n.merc != nil }

// IsMerc reports a hired mercenary (its Owner is its hirer).
func (n *NPC) IsMerc() bool { return n.isMerc() }

// isFamiliar reports a familiar (familiar.go).
func (n *NPC) isFamiliar() bool { return n != nil && n.familiar != nil }

// GetEntityID returns the NPC's entity ID.
func (n *NPC) GetEntityID() EntityID {
	return n.ServerID
}

// GetPosition returns the NPC's world position.
func (n *NPC) GetPosition() (x, y, z float32) {
	return n.X, n.Y, n.Z
}

// IsPlayerEntity returns false for NPCs.
func (n *NPC) IsPlayerEntity() bool {
	return false
}

// IsDead returns true if the NPC is dead.
func (n *NPC) IsDead() bool {
	return n.Dead
}
