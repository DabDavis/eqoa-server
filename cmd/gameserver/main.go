package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/pprof"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/eqoa/server/internal/accountmail"
	"github.com/eqoa/server/internal/auth"
	"github.com/eqoa/server/internal/bootelf"
	"github.com/eqoa/server/internal/config"
	"github.com/eqoa/server/internal/content"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/debuglog"
	"github.com/eqoa/server/internal/economy"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/fallen"
	"github.com/eqoa/server/internal/formulamode"
	"github.com/eqoa/server/internal/gmweb"
	"github.com/eqoa/server/internal/ground"
	"github.com/eqoa/server/internal/handlers"
	"github.com/eqoa/server/internal/mapmarks"
	"github.com/eqoa/server/internal/network/tcp"
	"github.com/eqoa/server/internal/network/udp"
	"github.com/eqoa/server/internal/polls"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
	"github.com/eqoa/server/internal/spellfx"
	"github.com/eqoa/server/internal/tauntadd"
	"github.com/eqoa/server/internal/transfers"
	"github.com/eqoa/server/internal/weather"
	"github.com/eqoa/server/internal/worlds"
)

func main() {
	// Parse command line flags
	configPath := flag.String("config", "config.yaml", "Path to config file")
	flag.Parse()

	log.Println("EQOA Game Server starting...")

	// A restart that kept the sessions (udp/keep.go): the game socket the last
	// image held, still open, and what it wrote down. Taken first, and the
	// variables cleared, so no later image takes a descriptor it does not hold.
	keptConn, keptErr := udp.InheritedConn()
	if keptErr != nil {
		log.Printf("Keep: %v; the game port is bound anew", keptErr)
	}
	keptFile := os.Getenv(udp.KeepFileEnv)
	os.Unsetenv(udp.KeepFileEnv)

	// Load configuration
	cfg, err := config.LoadOrDefault(*configPath)
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}

	switch *role {
	case "", roleGame:
	case roleLogin:
		runLogin(cfg, *configPath)
		return
	case rolePanel:
		runPanel(cfg, *configPath)
		return
	default:
		log.Fatalf("-role %q: \"\", %q, %q or %q", *role, roleGame, roleLogin, rolePanel)
	}

	// What the restart kept, read now, and its clients sent a beat every
	// couple of seconds while the world loads (udp/keepbeat.go): CLIENT gives
	// up on a server silent 30 s, and the load and the characters' building
	// took longer than that with 30 players (2026-11-16)
	if keptConn != nil {
		if a, ok := keptConn.LocalAddr().(*net.UDPAddr); !ok || a.Port != cfg.Server.GamePort {
			log.Printf("Keep: the socket handed over is %s, not the game port %d: closed, the game port bound anew", keptConn.LocalAddr(), cfg.Server.GamePort)
			keptConn.Close()
			keptConn = nil
		}
	}
	keptBeats := udp.InheritedBeats()
	// A move to another machine that keeps the sessions (movekeep.go): the old
	// machine's process becomes the forwarder here and does not come back
	// unless the sessions stay its own; the new machine's takes the socket and
	// the snapshot, and claims the sessions once its world is loaded.
	forwardMoved(cfg, keptConn)
	if keptConn != nil && keptFile != "" {
		forwardMove(cfg, keptConn, keptFile, keptBeats)
	}
	link, moved := linkedStart(cfg, keptConn != nil)
	if moved != nil {
		keptConn, keptFile = moved.conn, ""
	}
	gameSocket := linkSocket(cfg, link, keptConn)
	var keptSnap *udp.Snapshot
	if keptFile != "" {
		if snap, err := udp.ReadSnapshot(keptFile, time.Now()); err != nil {
			log.Printf("Keep: no sessions resumed: %v", err)
		} else if keptConn == nil {
			log.Printf("Keep: %d sessions written down, but no socket came with them: none resumed", len(snap.Sessions))
		} else {
			snap.Beaten(keptBeats)
			keptSnap = snap
			if lc, ok := gameSocket.(*udp.LinkedConn); ok {
				lc.Linked(snap.Linked, snap.LinkedBy)
			}
			udp.StartSnapshotBeat(gameSocket, snap) // ResumeKept stops it
		}
	}
	if moved != nil {
		keptSnap = moved.snap
	}

	// How much memory the process holds beyond what it uses (config's words),
	// before the load makes any of it
	if cfg.Server.GCPercent > 0 {
		debug.SetGCPercent(cfg.Server.GCPercent)
		log.Printf("Memory: the heap may grow %d%% past what is live before a collection", cfg.Server.GCPercent)
	}
	// the tick's per-player passes on more than one core (entity/tickpar.go)
	entity.SetTickWorkers(cfg.Server.TickWorkers)
	log.Printf("Tick: per-player passes on %d workers (tick_workers %d; 1 is one thread)", entity.TickWorkers(), cfg.Server.TickWorkers)
	if a := cfg.Server.PprofAddr; a != "" {
		if !strings.HasPrefix(a, "127.0.0.1:") && !strings.HasPrefix(a, "localhost:") && !strings.HasPrefix(a, "[::1]:") {
			log.Printf("Profiler: %s is not a loopback address; not served", a)
		} else {
			// its own mux: the profiler never lands on a listener that serves the
			// default one
			mux := http.NewServeMux()
			mux.HandleFunc("/debug/pprof/", pprof.Index)
			mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
			mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
			mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
			go func() { log.Printf("Profiler: stopped: %v", http.ListenAndServe(a, mux)) }()
			log.Printf("Profiler: net/http/pprof on %s", a)
		}
	}
	if cfg.Server.NoHugePages {
		if err := disableHugePages(); err != nil {
			log.Printf("Memory: transparent huge pages stay as they are: %v", err)
		} else {
			log.Printf("Memory: no transparent huge pages")
		}
	}

	// Initialize SQLite database
	db, err := database.NewSQLite(cfg.Server.DBPath)
	if err != nil {
		log.Fatalf("Failed to initialize database: %v", err)
	}
	defer db.Close()
	log.Printf("SQLite database initialized (%s)", cfg.Server.DBPath)
	db.SetMemorialMinLevel(cfg.World.Hardcore.MemorialMinLevel)

	// Create database stores
	charStore := database.NewSQLiteCharacterStore(db)
	// What a new character starts with (for testing: world.start_level and
	// world.start_all_spells) and its purse (world.start_tunar: unset 5000);
	// the account page's store is given the same
	newRules := database.NewCharacterRules{Level: cfg.World.StartLevel, AllSpells: cfg.World.StartAllSpells,
		Tunar: cfg.World.StartingTunar()}
	charStore.SetNewCharacterRules(newRules)
	if cfg.World.StartLevel > 1 || cfg.World.StartAllSpells {
		log.Printf("New characters: level %d, all their class's spells: %v", max(1, min(60, cfg.World.StartLevel)), cfg.World.StartAllSpells)
	}
	log.Printf("New characters start with %d tunar (world.start_tunar)", newRules.Tunar)
	accountStore := database.NewSQLiteAccountStore(db)
	accountStore.SetStaffAccounts(cfg.Auth.StaffAccounts)
	if n := len(cfg.Auth.StaffAccounts); n > 0 {
		log.Printf("Auth: GM levels count here for %d account(s) alone (auth.staff_accounts %v); every other is a player", n, cfg.Auth.StaffAccounts)
	}
	inventoryStore := database.NewInventoryStore(db)
	spellbookStore := database.NewSpellbookStore(db)
	// the spell merchants vanilla's minimap colours (handlers/npcroles.go)
	handlers.SetNpcRoleStore(spellbookStore)

	// Initialize game world
	gameWorld := entity.NewWorld()

	// The guilds kept (database/guilds.go), read before any player (a kept
	// session's resumes below rejoin theirs), and every change written as it
	// is made: until 2026-11-06 guilds lived in memory alone.
	if rows, err := db.LoadGuilds(); err != nil {
		log.Printf("Guilds: %v (none read; changes are still kept)", err)
	} else {
		log.Printf("Guilds: %d kept", gameWorld.LoadGuilds(rows))
	}
	gameWorld.SetGuildStore(db)
	// the buddy and ignore lists (database/social.go): until 2026-12-23 they
	// lived in memory alone (petition 6551)
	gameWorld.SetSocialStore(db)
	// a guild whose master is a fallen Hardcore character hands the lead on;
	// no fallen member ever takes it (entity/guildfall.go, petition 2384)
	if ids, err := db.FallenIDs(); err != nil {
		log.Printf("Guilds: the fallen not read: %v", err)
	} else if n := gameWorld.FallenGuildLeads(ids); n > 0 {
		log.Printf("Guilds: %d led by a fallen Hardcore master handed to a member still playing", n)
	}

	// A creature's corpse, its return and its wander (entity/corpse.go,
	// entity/roam.go), set before the NPCs are loaded so each takes them.
	gameWorld.SetCorpseTimes(cfg.World.CorpseDecay, cfg.World.RespawnAfter)
	gameWorld.SetCorpseOpenAfter(cfg.World.CorpseOpenAfter) // a kill's corpse anyone's after it (entity/corpseopen.go)
	gameWorld.SetCorpseLinger(cfg.World.CorpseDecayAfter)   // a lootable corpse lies to it (entity/corpselinger.go)
	// outside a raid: 10 minutes, anyone's at 7, 10 openings (entity/corpsesolo.go)
	gameWorld.SetSoloCorpse(cfg.World.CorpseDecaySolo, cfg.World.CorpseOpenAfterSolo, cfg.World.CorpseChecksMax)
	// The server's own view of a player's moves (entity/movecheck.go)
	if m, err := entity.ParseMoveCheckMode(cfg.World.MoveCheck); err != nil {
		log.Printf("WARNING: world.%v; the movement check logs", err)
	} else {
		entity.SetMoveCheck(m)
	}
	log.Printf("Movement check: %s (world.movecheck, #movecheck)", entity.MoveCheck())
	if cfg.World.RoamRadius != 0 {
		gameWorld.SetRoamRadius(cfg.World.RoamRadius)
	}

	// Load NPCs from eqoa.db
	npcStore := database.NewNPCStore(db)
	if models, err := npcStore.PlayerModels(); err != nil {
		log.Printf("Entity world: the players' race models: %v (every NPC with a body wanders)", err)
	} else {
		gameWorld.SetPlayerModels(models)
	}
	// each race's two bodies, which a race's illusion shows (entity/illusion.go)
	if models, err := npcStore.RaceModels(); err != nil {
		log.Printf("Entity world: the races' bodies: %v (no illusion of a race shows)", err)
	} else {
		gameWorld.SetRaceModels(models)
	}
	// the races the game does not have (entity/race.go, table racedefs): before
	// anyone is put back in the world, whose race the wire asks about
	if err := entity.LoadRaceDefs(db); err != nil {
		log.Printf("Entity world: %v (no race past the game's)", err)
	}
	log.Printf("Entity world: custom races: %s", entity.RaceDefSummary())
	// the classes the game does not have (entity/class.go, table classdefs): as
	// the races, before anyone is put back in the world
	if err := entity.LoadClassDefs(db); err != nil {
		log.Printf("Entity world: %v (no class past the game's)", err)
	}
	log.Printf("Entity world: custom classes: %s", entity.ClassDefSummary())
	// the Totemcaller's totems (entity/totem.go, table totems)
	if err := entity.LoadTotems(db); err != nil {
		log.Printf("Entity world: %v (no totem)", err)
	}
	// what character creation takes past the game's own (entity/creation.go):
	// the froglok and the custom races, every class for every race
	creation := entity.CreationRules{Races: cfg.World.OpenRaces, AllClasses: cfg.World.AllClasses, Skins: cfg.World.SkinShades, Tattoos: cfg.World.Tattoos,
		Classes: cfg.World.CustomClasses}
	entity.SetCreationRules(creation)
	entity.SetGukFloorMarks(cfg.World.GukFloorMarks)
	log.Printf("Heroic Guk exposed-ground hatching: %v (world.guk_floor_marks)", cfg.World.GukFloorMarks)
	if creation.Skins {
		log.Printf("Character creation: the game's races' skin shades offered (world.skin_shades)")
	}
	if creation.Tattoos {
		log.Printf("Character creation: the barbarians' tattoo offered (world.tattoos)")
	}
	if creation.On() {
		names := []string{}
		for _, r := range entity.CreationRaces() {
			names = append(names, r.Name)
		}
		log.Printf("Character creation: races past the game's: %v; every class for every race: %v", names, creation.AllClasses)
	}
	// and each race's players' body size, on every client (entity/racesize.go,
	// table racesize: gnomes 0.9)
	if _, err := gameWorld.LoadRaceSizes(db); err != nil {
		log.Printf("Entity world: %v (every player at its race's own size)", err)
	}
	log.Printf("Entity world: player sizes: %s", gameWorld.RaceSizeSummary())
	// each body's sex, whom a town's line for a husband or a wife fits (entity/dialog.go)
	if sexes, err := npcStore.ModelSexes(); err != nil {
		log.Printf("Entity world: the bodies' sexes: %v (no line of town dialog asks for one)", err)
	} else {
		gameWorld.SetModelSexes(sexes)
	}
	// and its race, the voice its NPC speaks in: a guest of another town talks as its people do
	if races, err := npcStore.ModelRaces(); err != nil {
		log.Printf("Entity world: the bodies' races: %v (every speaker talks as its town)", err)
	} else {
		gameWorld.SetModelRaces(races)
	}
	gameWorld.LoadNPCs(npcStore)
	// The game's balance (entity/balance.go, tables balancelevel and
	// balancecon): the NPCs' hit points and what a fight's hits do
	if _, _, err := gameWorld.LoadBalance(db); err != nil {
		log.Printf("WARNING: the balance: %v; every NPC as the formulas alone make it", err)
	}
	// when an animated combat art's hit lands, by its visual (entity/fxland.go, table fxland)
	if n, err := gameWorld.LoadFXLand(db); err != nil {
		log.Printf("Entity world: %v (every cast lands half a second after its cast time)", err)
	} else {
		log.Printf("Entity world: %d animated arts' hit times (fxland)", n)
	}
	// The ground creatures stand on (internal/ground), baked from the game's
	// disc into <worlds>/ground by cmd/groundbake; without it they keep the
	// heights they have. What stands on it (<world>.walls, the same bake since
	// F3 pass 24) keeps their wander off the walls; without those files only
	// the terrain's own walls do.
	if g, err := ground.Open(filepath.Join(worlds.Dir(cfg.Patch.WorldsDir), "ground")); err == nil {
		g.SetKeep(cfg.World.GroundZones)
		gameWorld.SetGround(g)
		nw, nz := g.Worlds()
		ww, wp := g.Walls()
		kept := "every zone kept once read"
		if cfg.World.GroundZones > 0 {
			kept = fmt.Sprintf("at most %d kept (world.ground_zones)", cfg.World.GroundZones)
		}
		log.Printf("Creatures: the ground of %d worlds (%d zones), read a zone at a time, %s; what stands on it (walls) in %d worlds, %d placements", nw, nz, kept, ww, wp)
		if m, n := g.Mapped(); m == n {
			log.Printf("Creatures: the collision is mapped (%d files), one copy for every server on this machine", n)
		} else {
			log.Printf("Creatures: %d of %d collision files are mapped; the rest are decoded onto the heap a zone at a time (cmd/groundmap writes their maps)", m, n)
		}
	} else {
		log.Printf("Creatures: no ground (%v): they keep their heights as they move", err)
	}
	// Where the water is (entity/water.go): each world's BSP and its leaves'
	// flags, baked beside the ground (<world>.env, cmd/groundbake); without
	// them no creature keeps to or out of the water and damage crosses it.
	if e, err := ground.OpenEnv(filepath.Join(worlds.Dir(cfg.Patch.WorldsDir), "ground")); err != nil {
		log.Printf("WARNING: %v; no water known", err)
	} else if e.Worlds() > 0 {
		gameWorld.SetEnv(e)
	}
	// The bodies' sizes (entity/reach.go), baked from the disc by
	// cmd/modelbake into <worlds>/models.txt: a large creature is reached,
	// and reaches, from further off (CLIENT's TargetInRange +3 or +5).
	if m, err := entity.LoadModelRadii(filepath.Join(worlds.Dir(cfg.Patch.WorldsDir), "models.txt")); err == nil {
		entity.SetModelRadii(m)
		log.Printf("Creatures: the sizes of %d bodies: a large one is reached from further off", len(m))
	} else {
		log.Printf("Creatures: no bodies' sizes (%v): every creature is reached at 4.5, as before", err)
	}
	// The bodies' attack animations (entity/critswing.go), baked from the disc by
	// cmd/modelbake -swings into <worlds>/swings.txt: a creature's crit hits as
	// its last swing ends
	if m, err := entity.LoadBodySwings(filepath.Join(worlds.Dir(cfg.Patch.WorldsDir), "swings.txt")); err == nil {
		entity.SetBodySwings(m)
		log.Printf("Creatures: the swings of %d bodies: a crit hits as its last one ends", len(m))
	} else {
		log.Printf("Creatures: no bodies' swings (%v): every crit hits as a man's ends", err)
	}
	// The bodies' walking paces (entity/bodywalk.go), baked from the disc by
	// cmd/modelbake -walks into <worlds>/walks.txt: a rat walks at a rat's pace
	if m, err := entity.LoadBodyWalks(filepath.Join(worlds.Dir(cfg.Patch.WorldsDir), "walks.txt")); err == nil {
		gameWorld.SetBodyWalks(m)
		log.Printf("Creatures: the walks of %d bodies: each wanders at its own pace", len(m))
	} else {
		log.Printf("Creatures: no bodies' walks (%v): every creature wanders at a man's pace", err)
	}
	// The paths GMs gave creatures (entity/path.go, the GM panel's map)
	if recs, bad, err := database.NewNPCPathStore(db).All(); err != nil {
		log.Printf("Creatures: the paths: %v (none walked)", err)
	} else {
		for _, e := range bad {
			log.Printf("Creatures: %v (not walked)", e)
		}
		if n := gameWorld.LoadNPCPaths(recs); n > 0 {
			log.Printf("Creatures: %d walk the paths GMs gave them", n)
		}
	}
	// The camps GMs made in the game (entity/campspawn.go, table campspawns;
	// /camp): their spawns stand, pop one of their kinds each time they come
	// back, and keep the wander out; read before a restart's file is
	if _, err := gameWorld.LoadCampSpawns(db); err != nil {
		log.Printf("WARNING: the camps: %v; their spawns are as their rows make them", err)
	}
	log.Printf("Creatures: %s", gameWorld.CampSummary())
	// The rare spawns on placeholders (entity/npcrare.go, table npcrare): read
	// before a restart's file is, which may keep a placeholder as its rare
	if _, err := gameWorld.LoadRareSpawns(db); err != nil {
		log.Printf("WARNING: the rare spawns: %v; every placeholder comes back as itself", err)
	}
	log.Printf("Creatures: %s", gameWorld.RareSummary())
	// The NPCs only sometimes there (entity/npcrarecycle.go, table npcrarecycle):
	// the Siliskor quest's giver, Zaryn Boome
	if _, err := gameWorld.LoadRareCycles(db); err != nil {
		log.Printf("WARNING: the rare cycles: %v; every such NPC stands", err)
	}
	log.Printf("Creatures: %s", gameWorld.RareCycleSummary())
	// The vampires' bat camps (entity/batcamp.go, table batcamps)
	if n, err := gameWorld.LoadBatCamps(db); err != nil {
		log.Printf("WARNING: the bat camps: %v; none comes up", err)
	} else if n > 0 {
		log.Printf("Creatures: %d vampires' bat camps", n)
	}
	decay, respawn := gameWorld.CorpseTimes()
	log.Printf("Creatures: a corpse lies %v unless emptied, the creature back %v after it goes; wandering within %.0f of its spawn",
		decay, respawn, gameWorld.RoamRadius())
	// The factions' starting standings and what kills do to them
	if err := gameWorld.LoadFactions(db); err != nil {
		log.Printf("WARNING: %v; every faction at its default, no kill changes one", err)
	}
	// A GM's respawn times by the npcs row (entity/corpse.go, table npcrespawn)
	if _, err := gameWorld.LoadRespawnRules(db); err != nil {
		log.Printf("WARNING: %v; every NPC comes back at the world's time", err)
	}
	// Creatures attacking a player on sight, and the GMs' rules by name
	// (entity/aggro.go, table npcaggro)
	if cfg.World.Aggro != nil && !*cfg.World.Aggro {
		gameWorld.SetAggro(false)
	} else if _, err := gameWorld.LoadAggroRules(db); err != nil {
		log.Printf("WARNING: %v; creatures attack on sight by the rule alone", err)
	}
	if cfg.World.FactionAggro != nil && !*cfg.World.FactionAggro {
		gameWorld.SetFactionAggro(false)
	}
	// The regional weather (entity/weather.go, internal/weather): the ground
	// under each square from <worlds>/ground/<world>.profiles (cmd/groundbake
	// -only-profiles, read once), the GMs' tables (weatherprofiles,
	// weatherzones, weatherclimates)
	if cfg.World.Weather != nil && !*cfg.World.Weather {
		log.Printf("Weather: off (world.weather: false)")
	} else {
		gameWorld.Weather = weather.NewEngine()
		grids, err := weather.ReadProfilesDir(filepath.Join(worlds.Dir(cfg.Patch.WorldsDir), "ground"))
		if err != nil {
			log.Printf("WARNING: the weather's profile files: %v; no square has a climate but a weatherzones row's", err)
		}
		gameWorld.Weather.SetGrids(grids)
		if pr, zn, cl, err := gameWorld.LoadWeather(db); err != nil {
			log.Printf("WARNING: the weather's tables: %v; GM weather only", err)
		} else {
			log.Printf("Weather: the ground of %d worlds; %d profiles, %d zones, %d climates in the tables%s", len(grids), pr, zn, cl,
				map[bool]string{true: " (empty: no automatic weather, GM weather only)", false: ""}[pr == 0 && zn == 0])
		}
	}
	gameWorld.SetMercDPSReductionPct(cfg.World.MercDPSReductionPct)
	{ // an alchemist merc's stock and draughts (entity/mercbrew.go)
		every, most, floor := time.Duration(0), -1, -1
		if v := cfg.World.MercBrewSeconds; v != nil && *v > 0 {
			every = time.Duration(*v) * time.Second
		}
		if v := cfg.World.MercBrewCap; v != nil {
			most = max(*v, 0)
		}
		if v := cfg.World.MercDraughtHPFloorPct; v != nil {
			floor = max(*v, 0)
		}
		gameWorld.SetMercBrew(every, most, floor)
		batch, settle, stack := 0, time.Duration(0), 0
		if v := cfg.World.MercBrewBatch; v != nil {
			batch = *v
		}
		if v := cfg.World.MercBrewSettleSeconds; v != nil && *v > 0 {
			settle = time.Duration(*v) * time.Second
		}
		if v := cfg.World.MercBrewStack; v != nil {
			stack = *v
		}
		gameWorld.SetMercBrewBatch(batch, settle, stack)
	}
	if cfg.World.ThrowPowerPct != nil {
		gameWorld.SetThrowPowerPct(max(*cfg.World.ThrowPowerPct, 0)) // entity/potion.go
	}
	if cfg.World.RangedPowerPct != nil {
		gameWorld.SetRangedPowerPct(max(*cfg.World.RangedPowerPct, 0)) // entity/rangedpower.go
	}
	// The sun on vampires (entity/vampire.go, table charvampire)
	gameWorld.SetVampireSun(vampireSunOf(cfg.World))
	gameWorld.SetLava(entity.LavaRule{PctMaxHP: max(0, cfg.World.LavaPctMaxHP), Flat: max(0, cfg.World.LavaDamage),
		Every: cfg.World.LavaInterval, FireResist: cfg.World.LavaFireResist})
	log.Print(gameWorld.Lava())
	gameWorld.SetWear(entity.WearRule{On: cfg.World.ItemWear, Armour: max(0, cfg.World.ItemWearArmour),
		Weapon: max(0, cfg.World.ItemWearWeapon)}) // worn items' wear (entity/durability.go)
	log.Print(gameWorld.Wear())
	if n, err := db.Vampires(); err != nil {
		log.Printf("WARNING: the vampires: %v", err)
	} else {
		log.Printf("Vampires: %d; %s", n, gameWorld.VampireSun())
	}
	// The towns' boards' boon (entity/boon.go)
	gameWorld.SetBoon(boonOf(cfg.World))
	if on := cfg.World.BoonTradeskills; on != nil && !*on {
		gameWorld.SetBoonTradeskills(false)
		log.Printf("Boon: not for tradeskills (world.boon_tradeskills)")
	}
	if cfg.World.BoonOG {
		gameWorld.SetBoonOG(true)
		log.Printf("Boon: for [OG] characters too (world.boon_og)")
	}
	if n := cfg.World.CraftFirstMakeXP; n > 0 {
		gameWorld.SetCraftFirstMakeXP(n)
		log.Printf("Crafting: a recipe's first make pays %dx its XP (world.craft_first_make_xp)", n)
	}
	if r, caps := cfg.World.CraftRankXP.BySkill(), cfg.World.CraftLevelCaps; r != [6]int{} || len(caps) > 0 {
		gameWorld.SetCraftPace(r, caps)
		log.Printf("Crafting: a rank costs %v times 100 x level XP (weapon, armor, tailoring, jewel, carpentry, alchemy; 0: once); craft levels by character level %v", r, caps)
	}
	if cfg.World.CraftProgress {
		gameWorld.SetCraftProgress(true)
		log.Printf("Crafting: a craft that gives XP says how far the next rank is (world.craft_progress)")
	}
	// What else the towns' signs give (handlers/signs.go)
	if on := cfg.World.BoardWolf; on != nil && !*on {
		gameWorld.SetBoardWolf(false)
		log.Printf("Boards: no Spirit of the Wolf (world.board_wolf)")
	}
	if id := cfg.World.BoardInvisSpell; id > 0 {
		handlers.SetBoardInvisSpell(id)
		log.Printf("Boards: the invisibility offered is spell %d (world.board_invis_spell)", id)
	}
	if every := cfg.World.BoardReturnEvery; every > 0 {
		gameWorld.SetBoardReturnEvery(every)
		log.Printf("Signs: the way back to where one died once every %v (world.board_return_every)", every)
	}
	if n := cfg.World.PathSwitchTunar; n > 0 {
		handlers.SetPathSwitchPrice(n)
		handlers.SetPathSwitchFree(cfg.World.PathSwitchFree)
		log.Printf("Rehabilitators: an ordinary path changed for %d tunar, the first %d free (world.path_switch_tunar, path_switch_free)", n, max(0, cfg.World.PathSwitchFree))
	}
	if most := cfg.Auth.AccountCharacters; most > 0 {
		handlers.SetAccountLimit(most)
		log.Printf("Auth: at most %d of an account's characters in the game at once", most)
	}
	if pct := cfg.World.NPCACShelfPct; pct != 0 {
		if err := entity.SetNPCACShelfPct(pct); err != nil {
			log.Printf("world.npc_ac_shelf_pct: %v; 100 kept", err)
		}
	}
	if pct := cfg.World.NPCAgiEffPct; pct != 0 {
		if err := entity.SetNPCAgiEffPct(pct); err != nil {
			log.Printf("world.npc_agi_effectiveness_pct: %v; 100 kept", err)
		}
	}
	if pct := cfg.World.NPCMeleeVariancePct; pct != 0 {
		if err := entity.SetNPCMeleeVariancePct(pct); err != nil {
			log.Printf("world.npc_melee_variance_pct: %v; 0 kept", err)
		}
	}
	if name := cfg.World.NPCMeleeMitigation; name != "" {
		if err := entity.SetNPCMeleeMitigation(name); err != nil {
			log.Printf("world.npc_melee_mitigation: %v; builtin kept", err)
		}
	}
	log.Printf("Creatures' melee on players: mitigation %s (k1000.go)", entity.NPCMeleeMitigation())
	log.Printf("Creatures' melee on players: AC shelf %d%%, AGI effectiveness %d%% (acagi.go), variance %d%% either way (meleevary.go)",
		entity.NPCACShelfPct(), entity.NPCAgiEffPct(), entity.NPCMeleeVariancePct())
	afkRule := entity.AFKRule{Minutes: entity.DefaultAFKMinutes, BlockLoot: cfg.World.AFKLootBlock}
	if n := cfg.World.AFKMinutes; n != nil {
		afkRule.Minutes = *n
	}
	if err := gameWorld.SetAFKRule(afkRule); err != nil {
		log.Printf("world.afk_minutes: %v; %d kept", err, entity.DefaultAFKMinutes)
		afkRule.Minutes = entity.DefaultAFKMinutes
		gameWorld.SetAFKRule(afkRule)
	}
	log.Printf("Unattended players: after %d minutes, their corpses kept closed %v (attend.go)", afkRule.Minutes, afkRule.BlockLoot)
	log.Printf("Boon: %s", gameWorld.Boon())
	log.Printf("Creatures: %s", gameWorld.AggroSummary())
	// Nothing may attack a new character on sight where it first stands
	// (entity/faction.go: the dark elf the ghoul servant killed, 2026-10-29)
	if spots, err := db.StartSpots(); err != nil {
		log.Printf("WARNING: the start spots: %v", err)
	} else if !gameWorld.AggroOff() {
		for _, l := range gameWorld.StartThreatLines(spots) {
			log.Printf("Factions: %s", l)
		}
	}
	// The countdown to 2027, every hour to every player (entity/newyear.go)
	gameWorld.SetNewYearCountdown(time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC))
	// Which creatures are undead, for the spells that take nothing else
	// (entity/undead.go, table npcundead)
	if _, _, err := gameWorld.LoadUndeadTags(db); err != nil {
		log.Printf("WARNING: %v; undead by their names alone", err)
	}
	log.Printf("Creatures: %s", gameWorld.UndeadSummary())
	// Each spell's master class, epic and level, which rank proc buffs (entity/procpick.go)
	if masters, epics, err := gameWorld.LoadSpellRanks(db); err != nil {
		log.Printf("WARNING: %v; proc buffs ranked with no master class or epic known", err)
	} else {
		log.Printf("Spells: %d master class and %d epic abilities rank proc buffs", masters, epics)
	}
	// The creatures no area spell touches (entity/noarea.go, table npcnoarea)
	if n, err := gameWorld.LoadNoAreaNames(db); err != nil {
		log.Printf("WARNING: %v; every creature in reach of an area", err)
	} else if n > 0 {
		log.Printf("Creatures: %d names no area touches (npcnoarea)", n)
	}
	// Creatures' melee attack types set by hand (entity/npcswing.go, table npcswing; Live petition 5712)
	if n, err := gameWorld.LoadNPCSwing(db); err != nil {
		log.Printf("WARNING: %v; every creature swings as its own hands", err)
	} else if n > 0 {
		log.Printf("Creatures: %d npcswing rules (attack types set by hand)", n)
	}
	// The bodies a race wears for the armour on its chest (entity/armorbody.go, table
	// racearmorbody): the hill giant's in other giants' armoured bodies
	if n, err := gameWorld.LoadRaceArmorBodies(db); err != nil {
		log.Printf("WARNING: %v; every race in its own body", err)
	} else {
		log.Printf("Players: %d bodies by the armour on the chest (racearmorbody)", n)
	}
	// How the creatures of a name take a charm: uncharmable, a resist of
	// their own, the template a charmed one fights by (entity/charm.go, table
	// npccharm; its summary after the templates are read, below)
	if _, err := gameWorld.LoadCharmRules(db); err != nil {
		log.Printf("WARNING: %v; every creature takes a charm by its level alone", err)
	}
	// NPCs coming to the help of their own (entity/socialaggro.go, table
	// npcsocial), and creatures healing once a fight is over (npcregen.go)
	if _, err := gameWorld.LoadSocialRules(db); err != nil {
		log.Printf("WARNING: %v; no NPC comes to another's help", err)
	}
	log.Printf("Creatures: %s; %s", gameWorld.SocialSummary(), gameWorld.NPCRegenSummary())
	// How the creatures of a name move (entity/movement.go, table npcmove):
	// standing until pulled, their own radius, and the water they keep to
	if _, err := gameWorld.LoadMoveRules(db); err != nil {
		log.Printf("WARNING: %v; every creature wanders and keeps to where it spawned", err)
	}
	// A creature's own wander by its npcs row (entity/movement.go, table
	// npcwander): a camp's wanderers, a GM's "make them roam"
	if n, err := gameWorld.LoadRowWander(db); err != nil {
		log.Printf("WARNING: %v; no creature wanders by its own row", err)
	} else if n > 0 {
		log.Printf("Creatures: %d wander by their own rows (npcwander)", n)
	}
	log.Printf("Creatures: %s", gameWorld.MoveSummary())
	// A line over an NPC's name by its npcs row (entity/npctitle.go, table
	// npctitle): the Testing Heroes Vendor's "XP Grinding Rewards"
	if n, err := gameWorld.LoadNPCTitles(db); err != nil {
		log.Printf("WARNING: %v; no NPC shows a title", err)
	} else if n > 0 {
		log.Printf("NPCs: %d show a title over their names (npctitle)", n)
	}
	// The NPCs that stand out of the world, there only as the originals the
	// quests' and triggers' spawns copy (entity/spawnonly.go, table
	// npcspawnonly)
	if _, _, err := gameWorld.LoadSpawnOnly(db); err != nil {
		log.Printf("WARNING: %v; every NPC stands in the world", err)
	}
	// The NPCs talked to only from nearer than the rest (entity/talkreach.go)
	if n, err := gameWorld.LoadTalkReach(db); err != nil {
		log.Printf("WARNING: %v; every NPC is talked to from the usual range", err)
	} else if n > 0 {
		log.Printf("NPCs: %d talked to only from nearer (npctalkreach)", n)
	}
	// How far the camps' creatures' levels go from their rows' (entity/levelroll.go,
	// world.level_spread, table npclevelrange); drawn below, once what says which vary is read
	gameWorld.SetLevelSpread(cfg.World.LevelSpread)
	if _, err := gameWorld.LoadLevelRanges(db); err != nil {
		log.Printf("WARNING: %v; no name has a level range of its own", err)
	}
	if cfg.World.DefensivePetsWait {
		gameWorld.SetDefensivePetsWait(true)
		log.Printf("Pets: a defensive pet waits until it, its owner or their group is hurt (world.defensive_pets_wait)")
	}
	// The snowball bosses (entity/snowboss.go, tables snowboss and
	// snowbosshits): the Giant Snowman
	if n, err := gameWorld.LoadSnowBosses(db); err != nil {
		log.Printf("WARNING: %v; no snowball boss", err)
	} else if n > 0 {
		log.Printf("NPCs: %d snowball bosses (snowboss)", n)
	}
	// The content packs (package content, tables contentpacks and
	// contentlocks): what this shard keeps closed; none on a server with none
	if c, err := handlers.ReloadContent(db, gameWorld, nil); err != nil {
		log.Fatalf("Content packs: %v: not started, since what is locked would stand open", err)
	} else {
		if c.Held+c.Pending > 0 || content.Now() != nil {
			log.Printf("Content packs: locks in force, %d NPCs out of the world", c.Held)
		}
		for _, w := range c.Warnings {
			log.Printf("WARNING: content packs: %s", w)
		}
	}
	// the pets creatures summon (table npcpets, entity/creaturepets.go)
	if _, _, err := gameWorld.LoadCreaturePets(db); err != nil {
		log.Printf("Creature pets: %v (no creature summons a pet)", err)
	}
	log.Printf("Creatures: %s", gameWorld.SpawnOnlySummary())
	// The NPCs that stand only by day or only by night (entity/npctime.go,
	// table npctime): after a keep restart the clock decides again
	if _, _, err := gameWorld.LoadNPCTimes(db); err != nil {
		log.Printf("WARNING: %v; every NPC stands day and night", err)
	}
	log.Printf("Creatures: %s", gameWorld.NPCTimeSummary())
	// The quests' walls: invisible blockers a quest lets its characters
	// through (entity/questwalls.go, table questwalls)
	if n, err := gameWorld.LoadQuestWalls(db); err != nil {
		log.Printf("WARNING: %v; no quest wall lets anyone through", err)
	} else if n > 0 {
		log.Printf("Creatures: %d quest walls (questwalls)", n)
	}
	// The doors an NPC keeps, kept by the server too (entity/questdoors.go,
	// table questdoors)
	if n, err := gameWorld.LoadQuestDoors(db); err != nil {
		log.Printf("WARNING: %v; no NPC's door is kept by the server", err)
	} else if n > 0 {
		log.Printf("Creatures: %d doors an NPC keeps (questdoors)", n)
	}
	// The NPCs' body tints, for the clients that draw them (entity/npctint.go,
	// table npctint)
	if _, _, err := gameWorld.LoadNPCTints(db); err != nil {
		log.Printf("WARNING: %v; no NPC is tinted", err)
	}
	log.Printf("Creatures: %s", gameWorld.NPCTintSummary())
	// What a toy illusion's item dresses its bearer in (entity/outfit.go, table
	// itemoutfit: Santa's Elf's red and green)
	if n, err := gameWorld.LoadItemOutfits(db); err != nil {
		log.Printf("WARNING: %v; no item's illusion has an outfit", err)
	} else if n > 0 {
		log.Printf("Items: %d illusions with an outfit (itemoutfit)", n)
	}
	// The decoration lights of the seasons that are on, for the clients that
	// draw them (entity/decorlights.go, tables lighttemplates, lightstrings,
	// gmseasons)
	if _, _, _, problems, err := gameWorld.LoadDecorLights(db); err != nil {
		log.Printf("WARNING: %v; no decoration lights", err)
	} else {
		for _, p := range problems {
			log.Printf("WARNING: decoration lights: %s", p)
		}
	}
	log.Printf("Creatures: %s", gameWorld.DecorLightSummary())
	log.Printf("Creatures: %s", gameWorld.TourSummary()) // the NPCs' tours (entity/npctour.go)
	// The worn items' own run speeds (entity/itemspeed.go, table itemspeed)
	if n, err := entity.LoadItemSpeeds(db); err != nil {
		log.Printf("WARNING: %v; no worn item runs faster", err)
	} else if n > 0 {
		log.Printf("Items: %d records run their wearer faster (itemspeed)", n)
	}
	// The NPCs' dyes, by name (entity/npcdyes.go, table npcdyes)
	if n, err := gameWorld.LoadNPCDyes(db); err != nil {
		log.Printf("WARNING: %v; no NPC is dyed", err)
	} else if n > 0 {
		log.Printf("Creatures: %d NPC names dyed (npcdyes); a PS2 sees the nearest tints", n)
	}
	// The pet bodies' dye areas, the Pet Groomers' (entity/petdyes.go, table
	// petdyeareas)
	if n, err := gameWorld.LoadPetDyeAreas(db); err != nil {
		log.Printf("WARNING: %v; every pet is dyed in one area", err)
	} else if n > 0 {
		log.Printf("Pets: %d bodies dyed in two areas (petdyeareas), drawn by the clients that ask", n)
	}
	// The worn pieces' auras, by item (entity/pieceaura.go, table itemaura)
	if n, err := gameWorld.LoadItemAuras(db); err != nil {
		log.Printf("WARNING: %v; no worn piece shows an aura", err)
	} else if n > 0 {
		log.Printf("Items: %d with an aura on the worn piece (itemaura), drawn by the clients that ask", n)
	}
	// The necromancer's life taps its pets cast (entity/pettap.go)
	if _, err := gameWorld.LoadPetTaps(db); err != nil {
		log.Printf("WARNING: %v; no pet taps", err)
	}
	log.Printf("Pets: %s", gameWorld.PetTapSummary())
	// The NPCs' class templates and the names given them (entity/
	// classtemplate.go, tables classtemplates and npctemplate): with none
	// given, as the table is made, every NPC fights as before. A fighter of no
	// template of its own crits and rampages by the roamer's
	// (entity/genericcrit.go) unless world.creature_crits is false.
	gameWorld.SetGenericCrits(cfg.World.CreatureCrits == nil || *cfg.World.CreatureCrits)
	gameWorld.SetLowHealthRun(cfg.World.LowHealthRun) // entity/lowhealthrun.go
	if _, err := gameWorld.LoadClassTemplates(db); err != nil {
		log.Printf("WARNING: %v; no NPC fights by a class template", err)
	}
	for _, l := range gameWorld.ClassTemplateSummary() {
		log.Printf("Creatures: %s", l)
	}
	log.Printf("Creatures: %s", gameWorld.CharmSummary())
	if cfg.World.Dungeons.HeroicMarks {
		// a failure closes the marks, their shop and their relics, never the server
		if err := gameWorld.LoadHeroicMarks(db); err != nil {
			log.Printf("Heroic marks: OFF until the next start: %v", err)
		} else {
			log.Print("Heroic marks: enabled")
		}
	}
	// The class masteries a character may buy (entity/cmbuy.go, table
	// cmcatalog): with none, none is offered, and every stat cap is the
	// level's
	if _, err := gameWorld.LoadCMCatalog(db); err != nil {
		log.Printf("WARNING: %v; no mastery can be bought", err)
	}
	log.Printf("Characters: %s", gameWorld.CMSummary())
	// Imported gear's copies (database/imported.go): its procs and worn hit
	// effects damped, and "(Imported)" after its name when world.imported_tag
	if s := cfg.World.ImportedShare; s > 0 {
		database.SetImportedShare(s)
	}
	if n, err := database.SyncImportedCopies(db.DB, time.Now()); err != nil {
		log.Printf("WARNING: the imported copies not made their bases again: %v", err)
	} else if n > 0 {
		log.Printf("Items: %d imported copies made their bases again (a base changed)", n)
	}
	if m, err := database.ImportedMap(db.DB); err != nil {
		log.Printf("WARNING: %v; no imported gear is known", err)
	} else {
		entity.SetImportedItems(m)
		handlers.SetImportedTag(cfg.World.ImportedTag)
		log.Printf("Items: %d imported gear records at %.0f%% (tag shown: %v)", len(m), database.ImportedShare()*100, cfg.World.ImportedTag)
	}
	// Sync Ascended equipment before loading the proc catalog. Read the catalog
	// again every minute so the raid loot tools can still add drops live.
	ascendedSynced, ascendedSyncErr := database.SyncAscendedCopies(db.DB, time.Now())
	if ascendedSyncErr != nil {
		log.Printf("WARNING: the Ascended records not made their bases again: %v", ascendedSyncErr)
	} else if ascendedSynced > 0 {
		log.Printf("Items: %d Ascended records made their bases again (a base changed)", ascendedSynced)
	}
	if cfg.World.AscendedCrafting {
		if !strings.EqualFold(cfg.GM.ShardKind(), "heirloom") {
			log.Print("Ascended crafting: requires gm.shard_id=heirloom")
		} else if ascendedSyncErr != nil {
			log.Print("Ascended crafting: disabled because the item sync failed")
		} else if n, err := db.EnableAscendedCrafting(time.Now()); err != nil {
			log.Printf("Ascended crafting: disabled: %v", err)
		} else {
			log.Printf("Ascended crafting: %d recipes", n)
		}
	}
	if n, err := entity.LoadAscendedItems(db.DB); err != nil {
		log.Printf("WARNING: %v; no Ascended gear is known", err)
	} else {
		log.Printf("Items: %d Ascended gear records", n)
	}
	go func() {
		for range time.Tick(time.Minute) {
			if _, err := entity.LoadAscendedItems(db.DB); err != nil {
				log.Printf("Items: the Ascended records not read again: %v", err)
			}
		}
	}()
	// Where the gates, portals, circles and evacuations send (entity/gates.go,
	// table spellgates): with none, each is refused as it begins
	if _, err := gameWorld.LoadSpellGates(db); err != nil {
		log.Printf("WARNING: %v; every teleport spell is refused", err)
	}
	log.Printf("Spells: %s", gameWorld.SpellGatesSummary())
	// The teleport orbs (entity/orbs.go, table orbs): with none, a pad sends
	// no one (Highbourne's towers' starts stay in their towers)
	if _, err := gameWorld.LoadOrbs(db); err != nil {
		log.Printf("WARNING: %v; no teleport orb sends anyone", err)
	}
	log.Printf("World: %s", gameWorld.OrbsSummary())
	// The hazards (entity/hazards.go, table hazards): places that hurt a player standing in them
	if _, err := gameWorld.LoadHazards(db); err != nil {
		log.Printf("WARNING: %v; no hazard hurts anyone", err)
	}
	log.Printf("World: %s", gameWorld.HazardsSummary())
	// The place texts (entity/placetexts.go, table placetexts): a box as a player walks into an area
	if n, err := gameWorld.LoadPlaceTexts(db); err != nil {
		log.Printf("WARNING: %v; no place text opens", err)
	} else {
		log.Printf("World: %d place texts", n)
	}
	// The no-roam areas (entity/noroam.go, table noroam): ground no wandering creature walks into
	if _, err := gameWorld.LoadNoRoam(db); err != nil {
		log.Printf("WARNING: %v; wanderers walk anywhere", err)
	}
	log.Printf("World: %s", gameWorld.NoRoamSummary())
	// The drawn roads (entity/roads.go, table roads): wildlife usually keeps off them
	if _, err := gameWorld.LoadRoads(db); err != nil {
		log.Printf("WARNING: %v; wildlife wanders over the roads", err)
	}
	log.Printf("World: %s", gameWorld.RoadSummary())

	log.Printf("Entity world: %d players, %d NPCs", gameWorld.PlayerCount(), gameWorld.NPCCount())

	// Initialize session manager
	sessionMgr := session.NewManager()
	sessionMgr.SetOnReplaced(handlers.SendLoggedInElsewhere)
	sessionMgr.SetTimeouts(cfg.World.SessionTimeoutPre, cfg.World.SessionTimeoutGame)

	// Start session cleanup routine
	stopCleanup := sessionMgr.StartCleanupRoutine(cfg.World.SessionTimeoutPre)
	defer stopCleanup()

	// Initialize handler registry
	handlerRegistry := handlers.NewRegistry()
	if path := cfg.World.PollDB; path != "" {
		store, err := polls.Open(path, false)
		if err != nil {
			log.Printf("Account polls disabled: %v", err)
		} else {
			defer store.Close()
			handlerRegistry.SetPolls(store)
		}
	}
	handlers.RegisterDefaultHandlers(handlerRegistry, charStore, accountStore, sessionMgr, cfg.Server.ServerIP, gameWorld, inventoryStore, spellbookStore)
	if qe := handlers.Quests(); qe != nil && cfg.World.QuestNoTradeNeedsTaker {
		qe.SetNoTradeNeedsTaker(true)
		log.Printf("Quests: a No Trade quest item no player of a kill could ever use stays off its corpse (world.quest_no_trade_needs_taker)")
	}
	if qe := handlers.Quests(); qe != nil && cfg.World.FroglokRefugeeDialogue {
		if err := qe.EnableFroglokRefugeeDialogue(cfg.GM.ShardKind()); err != nil {
			log.Printf("Quests: Froglok refugee dialogue disabled: %v", err)
		}
	}
	shardChat := handlerRegistry.SetShardChat(cfg.GM.ShardID)
	shardPost := handlerRegistry.SetShardPost(cfg.GM.ShardID) // the mail and the Board of Memories both servers share
	// a temporary password a GM set (a password reset): the world says to set
	// one's own on the website (handlers/pwtemp.go), on every shard
	gameWorld.OnPlayerEntered(handlers.PasswordTempNotice(db, cfg.Auth.PasswordURL))

	// The server list every client is sent, and the kept items at a login
	// (world.heirlooms): a shard's two differences of code from another.
	shards, badShards := handlers.ShardList(cfg.Shards, cfg.Server.ServerIP, cfg.Server.GamePort)
	for _, e := range badShards {
		log.Printf("WARNING: %v; left out of the server list", e)
	}
	if len(shards) == 0 {
		shards, _ = handlers.ShardList(nil, cfg.Server.ServerIP, cfg.Server.GamePort)
	}
	handlerRegistry.SetServers(shards)
	onList := false
	for _, sh := range shards {
		log.Printf("Server list: %q on %s:%d (recommended: %v)", sh.Name, sh.IP, sh.Port, sh.Recommended != 0)
		if !handlers.ShardNameFits(sh.Name) {
			log.Printf("WARNING: shard %q draws %d pixels where the server list keeps %d on a line: the PS2 and vanilla cut it (handlers/server.go)",
				sh.Name, handlers.ShardNameWidth(sh.Name), 236)
		}
		if int(sh.Port) == cfg.Server.GamePort && !onList {
			handlers.SetCampfixShard(sh.Name) // the shard a camp report's board entry names (campfix.go)
		}
		onList = onList || int(sh.Port) == cfg.Server.GamePort
	}
	if !onList {
		log.Printf("WARNING: the server list does not name this server's game port %d: no login token signs in here", cfg.Server.GamePort)
	}
	gameWorld.SetPvP(cfg.World.PvP) // entity/pvp.go
	if cfg.World.PvP {
		log.Printf("PvP: players may flag themselves (world.pvp)")
	}
	entity.SetWornShieldShard(cfg.GM.ShardKind()) // entity/wornshield.go: the Live shard's own items

	entity.SetCapes(cfg.World.Capes) // entity/capes.go
	if cfg.World.Capes {
		log.Printf("Capes: worn in equip slot 22 by a client that draws them (world.capes)")
	}
	entity.SetCharSlots(cfg.World.MaxCharacters) // entity/charslots.go, handlers/charslots.go
	log.Printf("Characters: an account holds %d, listed whole to a client that scrolls them (vanilla); a PS2 is listed its %d most recently played (world.max_characters)",
		entity.CharSlots(), entity.ClientCharCap(false))
	entity.SetItemSlots(cfg.World.PackSlots, cfg.World.BankSlots) // entity/itemslots.go, handlers/itemlists.go
	if entity.ItemSlotsOffered() {
		pack, bank := entity.ItemSlots()
		log.Printf("Item lists: the pack holds %d and the bank %d for a client that holds them; a PS2 holds %d of each (world.pack_slots, world.bank_slots)",
			pack, bank, entity.ClientItemSlots)
	}
	entity.SetItemSlotsGrandfathered(cfg.World.GrandfatherPackSlots, cfg.World.GrandfatherBankSlots) // entity/itemslots.go
	if gPack, gBank := entity.ItemSlotsGrandfathered(); gPack > 0 || gBank > 0 {
		pack, bank := entity.ItemSlots()
		log.Printf("Item lists: grandfathered, pack %d (up to %d) and bank %d (up to %d): a character past the limit keeps what it holds, and takes no new record (world.grandfather_pack_slots, world.grandfather_bank_slots)",
			pack, gPack, bank, gBank)
	}
	entity.SetOGItemSlots(cfg.World.OGPackSlots, cfg.World.OGBankSlots) // entity/itemslots.go: an [OG] account's lists
	if p, b := entity.OGItemSlots(); p > 0 || b > 0 {
		pack, bank := entity.ItemSlotsFor(true)
		gPack, gBank := entity.ItemSlotsGrandfatheredFor(true)
		log.Printf("Item lists: an [OG] account's pack holds %d (up to %d held) and its bank %d (up to %d held); og_accounts %v (world.og_pack_slots, world.og_bank_slots)",
			pack, max(pack, gPack), bank, max(bank, gBank), cfg.World.OGAccounts)
	}
	upgradeSize := cfg.World.SlotUpgradeSize
	if upgradeSize == 0 {
		upgradeSize = 5
	}
	if err := handlers.SetSlotUpgrades(db, gameWorld, upgradeSize, cfg.World.SlotUpgradePrices); err != nil { // handlers/slotupgrade.go
		log.Printf("Item lists: no slots sold: %v", err)
	} else if n := len(cfg.World.SlotUpgradePrices); n > 0 {
		log.Printf("Item lists: %d upgrades of %d slots sold for the pack and the bank each, from Gardabrish (world.slot_upgrade_prices)", n, upgradeSize)
	}
	database.SetAccountBank(cfg.World.AccountBank, cfg.World.AccountBankSlots) // database/accountbank.go
	handlers.SetWikiCodes(cfg.World.WikiCodes)                                 // handlers/wikicode.go
	if err := handlers.SetChatFilter(db, cfg.GM.ShardID); err != nil {         // handlers/chatfilter.go: hate-speech slurs starred
		log.Printf("ChatFilter: the list could not be read: %v", err)
	}
	if handlers.WikiCodesOn() {
		log.Printf("Wiki: /wiki makes sign-in codes for the player wiki (world.wiki_codes)")
	}
	if database.AccountBankOn() {
		log.Printf("Bank: the account's, shared by its characters, %d records, shown a page at a time (world.account_bank)",
			database.AccountBankSlots())
	}
	// what a resist takes off elemental damage (entity/elemental.go): the model's version logged
	rm, err := entity.ParseResistModel(cfg.Combat.ResistModel, cfg.Combat.ResistMode, cfg.Combat.ResistFullChance, cfg.Combat.ResistPartial)
	if err != nil {
		log.Fatalf("Config: %v", err)
	}
	entity.SetResistModel(rm)
	entity.SetOutgoingV2(cfg.Combat.OutgoingV2)
	log.Printf("Players' melee and bows on creatures: outgoing_v2 %t (outgoing.go)", entity.OutgoingV2())
	log.Printf("Resists: model %s (combat.resist_model)", rm)
	// the operator's damage formulas (entity/dmgformula.go, docs/damage-formulas.md):
	// read now, again within a second of the file changing; never logged but by name
	if cfg.Combat.FormulaFile != "" {
		gameWorld.SetDamageFormulaFile(cfg.Combat.FormulaFile)
		go gameWorld.WatchDamageFormulas(nil)
	}
	// what a loaded formula does (off, live, shadow; entity/dmgshadow.go): the
	// config seeds the shard's row, a GM's /formula switches it (internal/formulamode)
	seedMode, err := entity.ParseFormulaMode(cfg.Combat.FormulaMode)
	if err != nil {
		log.Fatalf("Config: %v", err)
	}
	if err := gameWorld.SetDamageFormulaShadow(entity.ShadowLogConfig{Path: cfg.Combat.FormulaShadowLog,
		Sample: cfg.Combat.FormulaShadowSample, MaxBytes: int64(cfg.Combat.FormulaShadowMaxMB) << 20}); err != nil {
		log.Printf("Damage formulas: %v; shadow mode records nothing", err)
	}
	defer gameWorld.SetDamageFormulaShadow(entity.ShadowLogConfig{}) // its last records flushed
	formulaCtl, err := formulamode.New(db, gameWorld, cfg.Combat.FormulaShard, cfg.Combat.FormulaPeers, seedMode)
	if err != nil {
		log.Printf("Damage formulas: the mode's row: %v", err)
	}
	formulaCtl.SetTell(func(line string) { handlers.TellGMs(sessionMgr, accountStore, nil, line) })
	handlers.SetFormulaControl(formulaCtl, cfg.GM.AdminLevel)
	go formulaCtl.Watch(nil)
	// the taunt rule (world.player_taunt_add_pct, entity/tauntadd.go): this server's own,
	// an admin's change in the panel's settings or by /tauntadd (internal/tauntadd)
	tauntCtl, err := tauntadd.New(gameWorld, db, cfg, *configPath, tauntServerName(cfg))
	if err != nil {
		log.Printf("Taunts: %v", err)
	}
	tauntCtl.SetTell(func(line string) { handlers.TellGMs(sessionMgr, accountStore, nil, line) })
	handlers.SetTauntAddControl(tauntCtl, cfg.GM.AdminLevel)
	gameWorld.SetVampireFemaleBody(cfg.World.VampireFemaleBody) // entity/illusion.go
	gameWorld.SetRaidGroupSpellsOfFour(cfg.World.RaidGroupSpellsOfFour) // entity/raidgroupspells.go
	gameWorld.SetJumps(cfg.World.Jump)                          // entity/jump.go, handlers/jump.go
	handlers.SetJumps(cfg.World.Jump)
	if cfg.World.Jump {
		log.Printf("Jump: a client that can jumps (world.jump)")
	}
	handlers.SetQuestMarksBelow(cfg.World.QuestMarksBelow) // handlers/questmarks.go
	// a coachman's offer to sign every ledger at once (coachledger.go): off
	// unless world.coach_sign_all (petition 5114)
	handlers.SetCoachSignAll(cfg.World.CoachSignAll)
	if cfg.World.CoachSignAll {
		log.Printf("Coach: coachmen offer every stable's ledger at once (world.coach_sign_all)")
	}
	// the journal's pointers to a finished quest's next giver (questpointers.go)
	handlers.SetNextGiverPointer(cfg.Quests.NextGiverPointer == nil || *cfg.Quests.NextGiverPointer)
	if n := handlers.QuestMarksBelow(); n < 0 {
		log.Printf("Quest marks: every quest a player may take (world.quest_marks_below)")
	} else {
		log.Printf("Quest marks: quests down to %d levels below the player's (world.quest_marks_below)", n)
	}
	// the "!" and "?" over quest NPCs' heads (questheadmarks.go, petition 1813)
	if err := handlers.SetQuestHeadMarks(cfg.Quests.Markers); err != nil {
		log.Fatalf("quests.markers: %v", err)
	}
	log.Printf("Quest marks over heads: %s (quests.markers)", handlers.QuestHeadMarksMode())
	handlers.SetHeirloomsGiven(cfg.World.Heirlooms == nil || *cfg.World.Heirlooms)
	handlers.SetRewardXP(cfg.World.GMRewardXP) // #reward: the reward of experience (world.gm_reward_xp, the Live shard's)
	if cfg.World.GMRewardXP {
		log.Printf("GM reward: #reward gives 10%% more experience for 30 minutes (world.gm_reward_xp)")
	}
	if cfg.World.Heirlooms != nil && !*cfg.World.Heirlooms {
		log.Printf("Heirlooms: none given at a login (world.heirlooms: false)")
	}
	// the Rock of Freeport (world.rock_of_freeport): its record made now when
	// none is so named, given at a login, a cast to Freeport when used
	handlers.SetRockOfFreeport(cfg.World.RockOfFreeport)
	// Heirloom Marks (world.heirloom_marks, handlers/marks.go): off unless set
	handlers.SetHeirloomMarks(cfg.World.HeirloomMarks)
	if cfg.World.HeirloomMarks {
		log.Printf("Heirloom Marks: on (world.heirloom_marks): marks, Hot zones, the Heirloom Keeper, Relive")
	}
	// a level 60 epic's ability swapped at the rehabilitators
	// (world.epic_ability_swap, handlers/rehabepic.go): off unless set
	handlers.SetEpicAbilitySwap(cfg.World.EpicAbilitySwap)
	if cfg.World.EpicAbilitySwap {
		log.Printf("Rehabilitators: level 60 epic abilities swapped (world.epic_ability_swap)")
	}
	// /testinvis, every player's safe mode (handlers/safemode.go)
	handlers.SetTestInvis(cfg.World.TestInvis)
	// /noclip's GMs (handlers/noclip.go)
	handlers.SetNoclipAccounts(cfg.World.NoclipAccounts)
	// who may /mute and /suspend (handlers/enforcement.go)
	handlers.SetEnforcementAccounts(cfg.World.EnforcementAccounts, cfg.GM.AdminLevel)
	handlers.SetMuteAccounts(cfg.World.MuteAccounts)
	handlers.SetSuspendAccounts(cfg.World.SuspendAccounts)
	// /gminvis's GMs (handlers/gminvis.go)
	handlers.SetGMInvisAccounts(cfg.World.GMInvisAccounts)
	// /grpsummon's accounts that are no GM's, and their wait (handlers/grpsummon.go)
	grpSummonWait := -1 // the default, 60 s
	if cfg.World.GrpSummonCooldown != nil {
		grpSummonWait = *cfg.World.GrpSummonCooldown
	}
	handlers.SetGrpSummon(cfg.World.GrpSummonAccounts, grpSummonWait)
	// whose NPC row edits are written to the other shard's database too (handlers/npcmirror.go)
	handlers.SetNPCMirror(cfg.World.MirrorNPCEditsAccounts, cfg.World.MirrorNPCDB)
	handlers.SetTeleporter(cfg.World.Teleporter) // handlers/teleporter.go
	enchantPrice := -1                           // the default, 1 (handlers/enchanter.go)
	if cfg.World.EnchanterPrice != nil {
		enchantPrice = *cfg.World.EnchanterPrice
	}
	handlers.SetEnchanterPrice(enchantPrice, cfg.World.EnchanterToken, cfg.World.EnchanterTokenID)
	handlers.SetMercs(cfg.World.Mercs)           // the mercenaries (handlers/merc.go)
	handlers.SetQuestXPPct(cfg.World.QuestXPPct) // a one-time quest's experience (handlers/questxp.go)
	handlers.SetFamiliars(cfg.World.Familiars)   // the familiars (handlers/familiar.go)
	if cfg.World.Mercs || cfg.World.Familiars {
		log.Printf("Mercenaries %v, familiars %v (world.mercs, world.familiars)", cfg.World.Mercs, cfg.World.Familiars)
	}
	// the Testing Heroes (world.testing_heroes; entity/heroes.go, handlers/heroes.go):
	// a kill that gives experience credited with the faction, a raid boss's
	// five times (the loot's raid bosses read now and every minute, as a GM
	// makes one on the panel), and the vendor that sells for the standing
	// a magician's water pet's heals on the worst off of its group and raid
	// group (world.pet_heal_group; entity/petmemberheal.go)
	gameWorld.SetPetHealGroup(cfg.World.PetHealGroup)
	if cfg.World.PetHealGroup {
		log.Printf("Pet heals: a magician's water pet heals its mage first, else the worst off of its group and raid group (world.pet_heal_group)")
	}
	gameWorld.SetTestingHeroes(cfg.World.TestingHeroes)
	handlers.SetTestingHeroes(cfg.World.TestingHeroes)
	handlers.SetBugBoard(cfg.World.BugBoard) // the Bug Finder Leaderboard (handlers/bugboard.go)
	if cfg.World.TestingHeroes {
		n, err := gameWorld.LoadRaidBossNames(db)
		if err != nil {
			log.Printf("WARNING: %v; a raid boss is one by its class template alone", err)
		}
		log.Printf("Testing Heroes: on (world.testing_heroes): %d for a kill that gives experience, %d for a raid boss (a class template of %d%% hit points or more, or one of the loot's %d boss names); the faction in the table: %v",
			entity.HeroesKill, entity.HeroesBossKill, entity.RaidBossHPPct, n, gameWorld.HeroesOpen())
		go func() {
			for range time.Tick(time.Minute) {
				if _, err := gameWorld.LoadRaidBossNames(db); err != nil {
					log.Printf("Testing Heroes: the loot's raid bosses not read again: %v", err)
				}
			}
		}()
	}
	// the auction house's standing lots (handlers/auction_perpetual.go)
	handlers.SetPerpetualAuctions(cfg.World.PerpetualAuctions)
	if cfg.World.PerpetualAuctions {
		log.Printf("Auctions: the house's standing lots are up (world.perpetual_auctions)")
	}
	// a target's level, /con and vanilla's target box (handlers/conlevel.go)
	handlers.SetConLevel(cfg.World.ConLevel)
	if cfg.World.ConLevel {
		log.Printf("Con level: a target's level is shown (world.con_level)")
	}
	// the auto-group queue (entity/autogroup.go)
	gameWorld.SetAutoGroup(cfg.World.AutoGroup)
	if cfg.World.AutoGroup {
		log.Printf("Auto-group: the queue is open (world.auto_group)")
	}
	// the game's own UI: no quality-of-life offers, vanilla's own off
	// (handlers/vanillaui.go)
	handlers.SetVanillaUI(cfg.World.VanillaUI)
	if cfg.World.VanillaUI {
		log.Printf("Vanilla UI: no quality-of-life additions (world.vanilla_ui)")
	}
	// follow: any player, or group members only (handlers/vanillaui.go)
	handlers.SetFollowAnyPlayer(cfg.World.FollowAnyPlayer == nil || *cfg.World.FollowAnyPlayer)
	if !handlers.FollowAnyPlayer() {
		log.Printf("Follow: group members only (world.follow_any_player false)")
	}
	// what a client may do by itself (handlers/automation.go)
	if cfg.World.AutomationLimits {
		handlers.SetSmartButton(cfg.World.SmartButton)
		go handlers.SetAutomationLimits(db, gameWorld).Run()
		log.Printf("Automation: limited to own and pet buffs and recipes; no macro toggle or repeat (world.automation_limits)")
		if cfg.World.SmartButton {
			log.Printf("Automation: the Smart Button casts for every account (world.smart_button)")
		}
	}
	// [OG] characters: chosen when new, the game's own UI for their sessions,
	// drawn "[OG] Name" (handlers/ogaccount.go, database/ogchar.go)
	handlers.SetOGAccounts(cfg.World.OGAccounts)
	entity.SetMasteryCap(cfg.World.MasteryCap)
	log.Printf("Masteries: a character holds at most %d Combat Mastery points, spent and unspent (world.mastery_cap)", entity.MasteryCap)
	entity.SetMasteryXPFlatFrom(cfg.World.MasteryXPFlatFrom)
	if entity.MasteryXPFlatFrom > 0 {
		log.Printf("Masteries: from point %d on every point costs %d experience (world.mastery_xp_flat_from)", entity.MasteryXPFlatFrom, entity.CMPointXP(entity.MasteryXPFlatFrom))
	} else {
		log.Printf("Masteries: every point costs more than the one before, up to the cap (world.mastery_xp_flat_from unset)")
	}
	entity.SetMasteryPerLevel(cfg.World.MasteryPerLevel)
	if entity.MasteryPerLevel > 0 {
		log.Printf("Masteries: below level %d at most %d a level (world.mastery_per_level)", entity.MaxLevel, entity.MasteryPerLevel)
	} else {
		log.Printf("Masteries: no cap by level below %d (world.mastery_per_level 0)", entity.MaxLevel)
	}
	entity.SetDeathTunarPct(cfg.World.DeathTunarPct)
	log.Printf("Death: a PvE death takes %d%% of the carried tunar (world.death_tunar_pct)", entity.DeathTunarPct)
	entity.SetPickDailyMost(cfg.World.PickpocketDailyMost)
	log.Printf("Pickpocket: an account takes at most %d tunar a day, 0 for no limit (world.pickpocket_daily_most)", entity.PickDailyMost)
	if cfg.World.OGAccounts {
		log.Printf("OG characters: a new character may choose [OG]; an [OG] character plays with the game's own UI, drawn [OG] (world.og_accounts)")
	}
	// the old [OG] accounts' characters made [OG] characters, once per
	// database, only where [OG] means something (world.og_accounts); recorded
	// either way, so the account flag is never applied again
	if m, err := db.MigrateAccountOG(cfg.World.OGAccounts, time.Now()); err != nil {
		log.Printf("OG characters: the [OG] accounts' characters NOT migrated: %v", err)
	} else if m.Ran {
		log.Printf("OG characters: the [OG] accounts' characters migrated (applied %v): %d made [OG] characters", m.Applied, m.Characters)
	}
	if cfg.Auth.OGChoice {
		log.Printf("OG characters: auth.og_choice is retired and ignored: no account page offers [OG]; a character chooses it when new")
	}
	// [HC] Hardcore characters: the choice, the tag, a final death
	// (handlers/hardcore.go)
	handlers.SetHardcore(cfg.World.Hardcore)
	if cfg.World.Hardcore.Enabled {
		log.Printf("Hardcore: a Hardcore character is drawn [HC] and its first death is final (world.hardcore)")
	}
	// the post's fee for a gram that carries something (handlers/mailattach.go)
	handlers.SetMailPostage(cfg.World.MailPostage)
	// a monster's name and level on the talk button (handlers/mobinfo.go)
	handlers.SetMobInfo(cfg.World.MobInfo)
	handlers.SetMobDetails(cfg.World.MobDetails)
	if cfg.World.MobDetails {
		log.Printf("Mob details: a creature's details and loot chart on a client's ask (world.mob_details)")
	}
	if cfg.World.MobInfo {
		log.Printf("Mob info: a monster with nothing to say shows its name and level (world.mob_info)")
	}
	if cfg.World.RockOfFreeport {
		if id, made, err := handlers.EnsureRockOfFreeport(db); err != nil {
			log.Printf("WARNING: the Rock of Freeport's record: %v; none is given", err)
		} else {
			log.Printf("Rock of Freeport: record %d (made now: %v), given at a login to every character holding none (world.rock_of_freeport)", id, made)
		}
	}

	// Create UDP handler registry and register handlers.
	// Fallback to handlerRegistry for opcodes not explicitly bridged.
	udpHandlers := udp.NewHandlerRegistry()
	udpHandlers.SetFallback(handlerRegistry)

	// Register handlers with the UDP registry
	udpHandlers.Register(protocol.OpcodeAuthenticate, func(sess *session.Session, msg *protocol.Message) {
		handlerRegistry.Handle(sess, msg)
	})
	udpHandlers.Register(protocol.OpcodeAuthenticate2, func(sess *session.Session, msg *protocol.Message) {
		handlerRegistry.Handle(sess, msg)
	})
	udpHandlers.Register(protocol.OpcodeDiscVersion, func(sess *session.Session, msg *protocol.Message) {
		handlerRegistry.Handle(sess, msg)
	})
	udpHandlers.Register(protocol.OpcodeCreateCharacter, func(sess *session.Session, msg *protocol.Message) {
		handlerRegistry.Handle(sess, msg)
	})
	udpHandlers.Register(protocol.OpcodeSelectedChar, func(sess *session.Session, msg *protocol.Message) {
		handlerRegistry.Handle(sess, msg)
	})
	udpHandlers.Register(protocol.OpcodeRandomName, func(sess *session.Session, msg *protocol.Message) {
		handlerRegistry.Handle(sess, msg)
	})
	udpHandlers.Register(protocol.OpcodeCharacterInWorld, func(sess *session.Session, msg *protocol.Message) {
		handlerRegistry.Handle(sess, msg)
	})
	udpHandlers.Register(protocol.OpcodeClientSayChat, func(sess *session.Session, msg *protocol.Message) {
		handlerRegistry.Handle(sess, msg)
	})
	udpHandlers.Register(protocol.OpcodeClientShout, func(sess *session.Session, msg *protocol.Message) {
		handlerRegistry.Handle(sess, msg)
	})
	udpHandlers.Register(protocol.OpcodeChangeChatMode, func(sess *session.Session, msg *protocol.Message) {
		handlerRegistry.Handle(sess, msg)
	})
	udpHandlers.Register(protocol.OpcodeTarget, func(sess *session.Session, msg *protocol.Message) {
		handlerRegistry.Handle(sess, msg)
	})
	udpHandlers.Register(protocol.OpcodeClassicTargetInfo, func(sess *session.Session, msg *protocol.Message) {
		handlerRegistry.Handle(sess, msg)
	})
	udpHandlers.Register(protocol.OpcodeAttack, func(sess *session.Session, msg *protocol.Message) {
		handlerRegistry.Handle(sess, msg)
	})
	udpHandlers.Register(protocol.OpcodeInteract, func(sess *session.Session, msg *protocol.Message) {
		handlerRegistry.Handle(sess, msg)
	})
	udpHandlers.Register(protocol.OpcodeDialogueBoxOption, func(sess *session.Session, msg *protocol.Message) {
		handlerRegistry.Handle(sess, msg)
	})
	udpHandlers.Register(protocol.OpcodeWhoList, func(sess *session.Session, msg *protocol.Message) {
		handlerRegistry.Handle(sess, msg)
	})
	udpHandlers.Register(protocol.OpcodeUpdateTrainingPoints, func(sess *session.Session, msg *protocol.Message) {
		handlerRegistry.Handle(sess, msg)
	})
	udpHandlers.Register(protocol.OpcodeClientFaction, func(sess *session.Session, msg *protocol.Message) {
		handlerRegistry.Handle(sess, msg)
	})
	udpHandlers.Register(protocol.OpcodeFactionMessages, func(sess *session.Session, msg *protocol.Message) {
		handlerRegistry.Handle(sess, msg)
	})
	udpHandlers.Register(protocol.OpcodeLootMessages, func(sess *session.Session, msg *protocol.Message) {
		handlerRegistry.Handle(sess, msg)
	})

	// Seed the auth account table from config before the listener starts.
	tcp.SeedAccounts(accountStore, cfg.Auth.Accounts, cfg.Auth.BCryptCost)

	handlers.SetNPCText(cfg.World.NPCText)
	handlers.SetReportNotice(cfg.World.ReportNotice == nil || *cfg.World.ReportNotice)
	handlers.SetWelcomeGuide(cfg.World.WelcomeGuide == nil || *cfg.World.WelcomeGuide) // the welcome box and /tutorial (welcome.go)
	if !handlers.WelcomeGuideOn() {
		log.Printf("Welcome guide: off (world.welcome_guide false)")
	}
	handlers.SetCampfix(cfg.World.Campfix == nil || *cfg.World.Campfix) // the players' camp reports (campfix.go)
	if !handlers.CampfixOn() {
		log.Printf("Camp reports: off (world.campfix false)")
	}
	handlers.SetMaxEntitySlots(cfg.World.MaxEntitySlots)
	handlers.SetMaxViewDistance(cfg.World.MaxViewDistance)

	log.Printf("Entity view: up to %d within %d for a client that keeps more than 24 within 300",
		handlers.MaxEntitySlots(), handlers.MaxViewDistance())
	if len(cfg.World.NPCText) > 0 {
		log.Printf("NPC text: %d NPCs say their own words when talked to", len(cfg.World.NPCText))
	}

	// Tickets link the two halves of the handshake: the TCP auth server grants
	// one when a password checks out, and the UDP handlers require one. Without
	// that link the UDP path would still accept any username on its own.
	//
	// A shard whose accounts are another's (auth.shared_db): its players logged
	// in at the other process, whose tickets are not here, so every handshake
	// signs in by the password its token carries, whatever
	// auth.require_tcp_login says, and a sign-in leaves no ticket behind (a
	// ticket names a username alone).
	sharedAccounts := cfg.Auth.SharedDB != ""
	requireGameLogin := cfg.Auth.RequireTCPLogin || sharedAccounts || cfg.Auth.RequirePlayerTerms
	loginTickets := auth.NewTicketStore(cfg.Auth.TicketTTL)
	if requireGameLogin {
		handlerRegistry.SetLoginTickets(loginTickets)
	} else {
		log.Printf("WARNING: auth.require_tcp_login is off — the UDP handshake will " +
			"accept any username without a login. Do not expose this server.")
	}

	// Initialize the auth server (TCP port 9735), started below if it has a port
	authGrants := loginTickets
	if sharedAccounts {
		authGrants = nil
	}
	authHandler := tcp.NewAuthServer(cfg, accountStore, authGrants)
	// The operators' addresses and the server's own (the web relay's source,
	// every browser player's when the relay cannot name the page): one login
	// at a time does not apply to them by address, nor does the login limit.
	exempt := append([]string{cfg.Server.ServerIP}, cfg.Auth.OneLoginExempt...)
	if cfg.Auth.OneLogin {
		if err := authHandler.SetOneLogin(sessionMgr.LiveLogin, exempt); err != nil {
			log.Fatalf("auth.one_login_exempt: %v", err)
		}
		log.Printf("Auth: one login at a time per account, and per address except %v", exempt)
	}
	if cfg.Auth.RelayLookup != "" {
		addrs := []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}
		names := append([]string{cfg.Server.ServerIP}, cfg.Auth.RelayAddrs...)
		for _, a := range names {
			if ip := net.ParseIP(a); ip != nil {
				addrs = append(addrs, ip)
			}
		}
		authHandler.SetRelay(addrs, tcp.RelayLookup(cfg.Auth.RelayLookup))
		log.Printf("Auth: relayed players (from %v) named by %s", names, cfg.Auth.RelayLookup)
		if most := cfg.Auth.BrowserCharacters; most > 0 {
			authHandler.SetBrowserLimit(most, func(id int, from func(*net.UDPAddr) bool) int { return sessionMgr.LiveFrom(id, from, nil) })
			handlers.SetBrowserLimit(most, authHandler.Relayed)
			log.Printf("Auth: at most %d of an account's characters in the game in a browser", most)
		}
	}
	// One limit on guessing a password for every place one is checked: the
	// game's login here, the account pages and the GM panel (handed below).
	loginLimiter := auth.NewLimiter()
	if err := authHandler.SetLimiter(loginLimiter, exempt); err != nil {
		log.Fatalf("auth: %v", err)
	}
	defer tcp.WatchLogins(db, loginLimiter, "game")() // the GM panel's view of it, and its unlocks
	// who plays several characters, and a GM's rules on it (handlers/boxing.go)
	boxing := handlers.NewBoxing(db, gameWorld, authHandler.PlayerIP, authHandler.Relayed, gameWorld.TravelNow)
	boxing.SetStaffAccounts(cfg.Auth.StaffAccounts)
	go boxing.Run()
	handlers.PokerTables().SetPlayerIP(authHandler.PlayerIP) // one seat an address (handlers/poker.go)
	handlers.ChessTables().SetPlayerIP(authHandler.PlayerIP) // two players of one house play unrated
	go handlers.NewAFKXP(db, gameWorld).Run() // who earns with nobody there (entity/attend.go)
	log.Printf("Auth: at most %d failed logins an account and %d an address every %v (addresses %v not counted)",
		auth.FailsPerName, auth.FailsPerAddr, auth.FailWindow, exempt)
	if requireGameLogin {
		// a client back at the server list with no ticket (a restart since its
		// Station login, or the login older than auth.ticket_ttl) signs in by
		// the password its handshake token carries, checked as a login is
		handlerRegistry.SetPasswordChecker(authHandler)
	}
	if !sharedAccounts {
		authHandler.SetLoginTokens(db, db.LoginToken, cfg.Server.GamePort, true)
	}
	// The accounts of another shard's database, copied into this one's table
	// (database/accountmirror.go), which everything here goes on reading
	var mirror *database.AccountMirror
	if sharedAccounts {
		mirror = database.NewAccountMirror(db, cfg.Auth.SharedDB)
		if len(cfg.Auth.StaffAccounts) > 0 {
			mirror.KeepOwnRoles()
		}
		if ch, gone, n, err := mirror.Pull(); err != nil {
			log.Printf("WARNING: the shared accounts (%s): %v; signing in by the copy here until they can be read", cfg.Auth.SharedDB, err)
		} else {
			log.Printf("Accounts: %d kept in %s, %d changed and %d gone since this copy; a client signs in here by its token's password", n, cfg.Auth.SharedDB, ch, gone)
		}
		authHandler.SetAccountRefresh(mirror.PullOne)
		authHandler.SetLoginTokens(db, mirror.LoginToken, cfg.Server.GamePort, false) // the accounts' own process gives them
		stopMirror := mirror.Run(cfg.Auth.SharedRefresh)
		defer stopMirror()
	}
	// The GMs' own entries of the server list, and a server that is the GMs'
	// alone (handlers/gmonly.go), by the accounts as they stand here: with
	// shared_db, the mirror's copy, refreshed as each signs in. The accounts of
	// auth.gm_only_allow count with the GMs' here and at the gate alone
	gmOrAllowed := handlers.AllowToo(handlers.GMAccounts(accountStore.AccessLevel), cfg.Auth.GMOnlyAllow)
	handlerRegistry.SetServerListGM(gmOrAllowed)
	if n := len(cfg.Auth.GMOnlyAllow); n > 0 {
		log.Printf("Auth: %d account(s) of auth.gm_only_allow are let into GM-only servers and sent their entries", n)
	}
	gmGate := handlers.OpenFrom(gmOrAllowed, cfg.Auth.GMOnlyUntil)
	if cfg.Auth.GMOnly {
		if !requireGameLogin {
			log.Fatalf("auth.gm_only needs auth.require_game_login: without it a client names any account it likes")
		}
		handlerRegistry.SetGMOnly(gmGate)
		log.Printf("Auth: this server is the GMs' alone: every other account is refused (auth.gm_only)")
		if until := cfg.Auth.GMOnlyUntil; !until.IsZero() {
			log.Printf("Auth: it opens to every account at %s (auth.gm_only_until)", until.UTC().Format(time.RFC3339))
		}
		sweep := time.NewTicker(10 * time.Second)
		defer sweep.Stop()
		go func() {
			for range sweep.C {
				if until := cfg.Auth.GMOnlyUntil; !until.IsZero() && !time.Now().Before(until) {
					continue // open now: no one to send out
				}
				handlers.GMOnlySweep(sessionMgr, accountStore.AccessLevel, cfg.Auth.GMOnlyAllow...)
			}
		}()
	}
	// a locked content pack's NPCs out of their fights, its worlds emptied
	stopContent := make(chan struct{})
	defer close(stopContent)
	go handlers.RunContentSweep(gameWorld, sessionMgr, stopContent)
	var playerTermsAllowed func(int) bool
	if cfg.Auth.RequirePlayerTerms {
		readReceipt := db.HasPlayerTerms
		if mirror != nil {
			readReceipt = mirror.HasPlayerTerms
		}
		playerTermsAllowed = func(id int) bool {
			if id <= 0 {
				return false
			}
			ok, err := readReceipt(id, tcp.PlayerTermsVersion)
			if err != nil {
				log.Printf("Player Terms: cannot check acceptance: %v", err)
			}
			return err == nil && ok
		}
		authHandler.PlayerTermsAllowed = playerTermsAllowed
		handlerRegistry.SetPlayerTermsAllowed(playerTermsAllowed)
	}
	// The tunar ledger (internal/economy): every movement of tunar counted
	// where it happens, written once a minute, the wealth measured hourly,
	// for the GM panel's Economy page
	stopEconomy := economy.Run(db, time.Minute, max(cfg.GM.MinLevel, 1))
	defer stopEconomy()
	// A verified e-mail required (mail.require_verified, accountmail.Gate): past
	// mail.require_after an account without one is refused at the Station
	// login, with STATION's page saying why (tcp.EmailRefusalStatus), and at the
	// UDP handshake, by ticket or password, as a bad login. Every process holds
	// its players to it by its own accounts (a shard by its copy).
	emailGate, err := accountmail.NewGate(db, cfg.Mail)
	if errors.Is(err, accountmail.ErrNoBaseURL) {
		log.Printf("WARNING: mail.require_verified is set but %v: nothing is required until it is", err)
		emailGate, err = nil, nil
	}
	if err != nil {
		log.Fatalf("%v", err)
	}
	if emailGate != nil {
		refused := func(accountID int) bool { return emailGate.Refusal(accountID, time.Now()) != "" }
		authHandler.SetEmailRefusal(refused)
		handlerRegistry.SetEmailRefusal(refused)
	}

	// Initialize and start patch server
	if cfg.Server.PatchPort != 0 && *role != roleGame {
		patchServer := tcp.NewPatchServer(cfg)
		if impacts, err := patchServer.TargetSpellImpacts(); err != nil {
			log.Printf("Patch server: targeted spell effects unavailable: %v", err)
		} else if len(impacts) > 0 {
			gameWorld.SetTargetSpellImpacts(impacts)
			log.Printf("Patch server: %d targeted spell effects", len(impacts))
		}
		if err := patchServer.Start(); err != nil {
			log.Fatalf("Failed to start patch server: %v", err)
		}
		defer patchServer.Stop()

		// The Freeport technician talks to the SD payload with control strings the
		// payload's display hook is meant to swallow. Between the two SD passes there
		// is no payload to swallow them and the client draws them as question marks,
		// so the technician asks the patch server whether this console is in that
		// window and explains instead. The patcher is the only thing that knows.
		handlers.ConsoleMidSDRefresh = patchServer.ConsoleMidSDRefresh
	}

	// World ESF delivery to the in-game HDD stager. Separate from the patch
	// server's HTTP route because the consumer is different: by the time our SD
	// payload runs, the patcher module that owns the HTTP client has been
	// unloaded by CLIENT, so the stager speaks this datagram protocol instead.
	if cfg.Patch.WorldsUDPPort > 0 && *role != roleGame {
		worldUDP := udp.NewWorldServer(cfg.Patch.WorldsDir, cfg.Patch.WorldsUDPPort)
		// The same socket carries the payload's ANSWERS: what EQPREP did when
		// the Freeport technician was asked to prepare a hard disk. The
		// datagram identifies the console and nothing else, so the handlers
		// match it against the request they recorded when they sent the verb —
		// the console's address has to agree, but it is the recorded ACCOUNT
		// that decides who is told.
		worldUDP.OnStatus = func(ip string, rep udp.StatusReport) {
			log.Printf("HDD: %s reported verb=%d result=%#08x id=%d — %s",
				ip, rep.Verb, rep.Result, rep.ID, rep.Describe())
			handlers.ReportHDDStatus(sessionMgr, gameWorld, handlers.HDDReport{
				IP:       ip,
				Verb:     rune(rep.Verb),
				Token:    rep.Token,
				Describe: rep.Describe(),
			})
		}
		if err := worldUDP.Start(); err != nil {
			log.Fatalf("Failed to start world UDP server: %v", err)
		}
		defer worldUDP.Stop()
	}

	// The accounts' e-mail (internal/accountmail; mail.accounts, off unless
	// set): addresses verified by a mailed link, resets by one, an address asked
	// for where an account is made. The process that owns the accounts mails;
	// every shard holds its players to the requirement (mail.require_verified)
	// by its own copy of the accounts.
	var accountMail *accountmail.Service
	if cfg.Mail.Accounts && !sharedAccounts {
		if err := accountmail.Check(cfg.Mail, true); err != nil {
			log.Printf("WARNING: account e-mail NOT turned on (mail.accounts is set but %v): no link is mailed", err)
		} else {
			accountMail = accountmail.New(db, cfg.Mail, nil)
		}
	}
	if accountMail != nil {
		defer accountMail.Close()
		authHandler.SetAccountMail(accountMail, db)
		if cfg.Mail.Enabled {
			log.Printf("Accounts: e-mail on, sent through %s from %s; links to %s", accountmail.Filled(cfg.Mail).SMTP,
				accountmail.Filled(cfg.Mail).From, accountMail.PageURL())
		} else {
			log.Printf("Accounts: e-mail on, LOGGED ONLY (mail.enabled false); links to %s", accountMail.PageURL())
		}
	}
	if cfg.Server.AuthPort != 0 && *role != roleGame {
		authListener := tcp.NewListener(cfg, authHandler)
		if err := authListener.Start(); err != nil {
			log.Fatalf("Failed to start auth server: %v", err)
		}
		defer authListener.Stop()
	}
	if g := handlers.NewEmailGate(emailGate, sessionMgr); g != nil {
		gameWorld.OnPlayerEntered(g.Entered)
		stopRemind := g.Run()
		defer stopRemind()
		if emailGate.Cutoff.IsZero() {
			log.Printf("Accounts: a verified e-mail is required: reminded once a login, never refused")
		} else {
			log.Printf("Accounts: a verified e-mail is required: reminded once a login until %s, refused at the login from then",
				emailGate.Cutoff.Format(time.RFC3339))
		}
	} else if cfg.Mail.RequireVerified {
		log.Printf("WARNING: mail.require_verified is set but mail.accounts is not: nothing is required")
	}

	// Initialize and start account registration server
	var accountServer *tcp.AccountServer
	if cfg.Server.AccountPort != 0 && *role != roleGame {
		accountServer = tcp.NewAccountServer(db, cfg.Server.AccountPort, cfg.Auth.BCryptCost)
		if cfg.Auth.ServePlayerTerms() {
			if err := accountServer.EnablePlayerTerms(!sharedAccounts, cfg.Auth.RequirePlayerTerms, cfg.Auth.PlayerTermsContact); err != nil {
				log.Fatalf("Player Terms: %v", err)
			}
		}
		accountServer.BindAddress = cfg.Auth.BindAddress
		accountServer.Mail = accountMail
		if !sharedAccounts {
			accountServer.Station = authHandler.StationWeb
		}
		accountServer.TOTP = func(id int, code string) (bool, bool) {
			return gmweb.AccountTOTP(db, id, code)
		}
		accountServer.SetNewCharacterRules(newRules)
		accountServer.MaxCharacters = entity.CharSlots()
		// creation's rules (entity/creation.go): the game's races by their classes
		// unless every class is open, and races past the game's where it takes them
		accountServer.SetExtraRaces(handlers.NewCharRace)

		// The account pages can move a character on the logged-in account. Where the
		// destinations ARE depends on where their defining NPCs spawned, and moving a
		// character who is logged in has to happen in the world rather than in the
		// database, so both answers come from the game side rather than being
		// duplicated over there.
		accountServer.Destinations = func() []tcp.TeleportDest {
			// The same list Harbormaster Thand offers, plus Freeport itself — a
			// Harbormaster omits its own stop because a player standing at one
			// cannot usefully travel to it, which does not apply to a web page.
			src := handlers.WarpDestinations(gameWorld)
			out := make([]tcp.TeleportDest, 0, len(src))
			for _, d := range src {
				out = append(out, tcp.TeleportDest{Name: d.Name, Label: d.Label, World: d.World})
			}
			return out
		}
		accountServer.WorldNames = handlers.WorldNames
		accountServer.ResolveDest = func(name string) (float32, float32, float32, byte, string, bool) {
			return handlers.ResolveTeleDest(gameWorld, name)
		}
		accountServer.ValidatePlace = handlers.ValidateTeleport
		accountServer.TeleportLive = func(serverID uint32, x, y, z float32, world byte) bool {
			return handlers.TeleportOnlineCharacter(gameWorld, sessionMgr,
				entity.EntityID(serverID), x, y, z, world)
		}
		accountServer.SendOnly = handlers.IsSendOnlyWorld
		accountServer.CanLoad = func(serverID uint32, world byte) error {
			if err := handlers.HardcoreWebTeleport(db, serverID); err != nil {
				return err // a Hardcore character is moved by no web page (handlers/hcrules.go)
			}
			sess := handlers.SessionOfCharacter(gameWorld, sessionMgr, serverID)
			if handlers.CanLoadWorld(sess, world) {
				return nil
			}
			if sess == nil {
				return fmt.Errorf("a login starts only in the six worlds every game has, not in world %d", world)
			}
			return fmt.Errorf("this character's game cannot load world %d", world)
		}
		accountServer.EndSessions = sessionMgr.EndAccount
		// a character still in the game is never deleted (handlers.CharacterInWorld)
		accountServer.InWorld = func(serverID uint32) bool {
			return handlers.CharacterInWorld(gameWorld, sessionMgr, serverID, nil)
		}
		accountServer.Deleted = gameWorld.ForgetGuildMember
		accountServer.Limiter = loginLimiter
		// the community spell-visual page's list and form (internal/spellfx):
		// anyone may suggest a spell's visual; GMs accept one in the panel
		accountServer.SpellFX = spellfx.New(db)
		// the community map marks every vanilla map draws, and their suggestions
		accountServer.MapMarks = mapmarks.New(db)
		// the fallen Hardcore heroes' page, this shard's and world.hardcore.other_db's
		// (internal/fallen); a server with no Hardcore character shows none
		if fp := fallen.New(db, cfg.World.Hardcore); fp != nil {
			accountServer.Fallen = fp
		}
		// the character transfer page (internal/transfers): a player asks, a GM
		// decides in the panel, the next login applies it (handlers/transfers.go)
		charTransfers := transfers.New(db, accountServer.CheckLogin)
		// a password reset request from the Forgot password form
		// (tcp/accountpassword.go): online GMs are told, as of a transfer
		accountServer.PwResetTell = func(r database.PwReset, account string) {
			handlers.TellGMs(sessionMgr, accountStore, nil, fmt.Sprintf("[Password reset] #%d for account %s, on the GM panel's Password resets",
				r.ID, account))
		}
		charTransfers.Tell = func(t database.Transfer) {
			handlers.TellGMs(sessionMgr, accountStore, nil, fmt.Sprintf("[Transfer] #%d: %s (level %d %s, %s) for %s, on the GM panel's Character transfers",
				t.ID, t.FromName, t.FromLevel, t.FromClass, t.FromServer, t.CharName))
		}
		accountServer.Transfers = charTransfers
		if err := accountServer.Start(); err != nil {
			log.Fatalf("Failed to start account server: %v", err)
		}
		defer accountServer.Stop()
	}

	// Wire session manager into world for systems
	gameWorld.SessionManager = sessionMgr

	// Initialize UDP listener with game world
	udpListener := udp.NewListener(cfg, sessionMgr, udpHandlers, gameWorld)
	udpListener.PlayerTermsAllowed = playerTermsAllowed
	if cfg.Auth.GMOnly { // handlers/gmonly.go
		udpListener.GMOnly = gmGate
	}
	udpListener.SetCharStore(charStore)

	// The restart the GM panel's restart_server and a GM's #servdown (the live
	// client's /servdown, handlers/gmresets.go) run: everyone told and saved as
	// at a shutdown (the restart notice, then 0x07C0: without it each game sat
	// in a world that no longer answered until its own timeout), then this
	// process becomes the binary on disk again (a new build, if one was copied
	// in): every socket closes on exec and the new image opens them.
	restart := func() error {
		noticeRestart(cfg.World, sessionMgr)
		handlers.ChessTables().Hold(true) // its clocks kept and stopped, before anyone is dropped
		defer handlers.ChessTables().Hold(false)
		udpListener.NoticeShutdown()
		handlers.PokerTables().Hold(true) // the next process pays the seats
		defer handlers.PokerTables().Hold(false)
		udpListener.SaveAll()
		stopEconomy() // its last counts written before the exec
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		exe = strings.TrimSuffix(exe, " (deleted)")
		log.Printf("Restarting %s", exe)
		return syscall.Exec(exe, os.Args, os.Environ())
	}
	handlers.SetServerDown(restart, cfg.GM.AdminLevel)

	// The GM panel (internal/gmweb): a web page for GMs and the same tools
	// for an AI agent (MCP, OpenAPI), off unless gm.port is set. It edits the
	// database and the running world, so it is handed both, and the hooks
	// that change what main owns: the new-character rules (both creation
	// paths hold a copy), auto-registration, and a restart. With a front
	// (gm.front, -role panel) it is a port of this machine's own that takes
	// the front's calls.
	if cfg.GM.Port != 0 {
		var behind *config.GMConfig
		if cfg.GM.Front != nil && *role == roleGame {
			b, err := cfg.GM.Behind()
			if err != nil {
				log.Fatalf("GM panel: %v", err)
			}
			behind = &b
		}
		gm, err := gmweb.New(gmweb.Deps{
			Config: cfg, GM: behind, ConfigPath: *configPath, DB: db, World: gameWorld, Sessions: sessionMgr,
			Chat:       shardChat,
			Post:       shardPost,
			Characters: charStore, Accounts: accountStore, NPCs: npcStore, Boxing: boxing,
			ApplyNewCharacterRules: func(r database.NewCharacterRules) {
				charStore.SetNewCharacterRules(r)
				if accountServer != nil {
					accountServer.SetNewCharacterRules(r)
				}
			},
			SetAutoRegister: authHandler.SetAllowAutoRegister,
			AutoRegister:    authHandler.AllowAutoRegister,
			Limiter:         loginLimiter,
			Restart:         restart,
			// a shard whose accounts are another's: changed there alone. No
			// account pages here, so no transfer form feeding the panel's page.
			AccountsShared: sharedAccounts,
			NoTransfers:    accountServer == nil && *role != roleGame,
			Formula:        formulaCtl,
			TauntAdd:       tauntCtl,
			AccountMail:    accountMail,
		})
		if err != nil {
			log.Fatalf("GM panel: %v", err)
		}
		if err := gm.Start(); err != nil {
			log.Fatalf("GM panel: %v", err)
		}
		defer gm.Stop()
	}

	// The server's own worlds, built from the operator's disc by cmd/worldbuild
	// (worldN.ESF and its built recipe, worldN.json): offered to a client that
	// builds the same off its own disc (handlers/serverworlds.go). Before the
	// kept sessions are put back: a character standing in one resumes there only
	// when it is one of the server's (loginSpawn's resumable), and a keep
	// restart's every player in the Homelands went to Freeport's login spot while
	// they were read after.
	for _, b := range handlers.LoadServerWorlds(cfg.Patch.WorldsDir, cfg.World.ServerWorlds) {
		entity.SetComposedWorld(uint8(b.World), true)
	}
	// capture the flag in an arena of the server's own worlds (world.ctf;
	// handlers/ctf.go), before the kept sessions too: a player a restart carried
	// out of a match (none is kept) starts beside the herald (arenaLogin), and a
	// merc waiting outside the arena stays out while its owner stands there
	handlers.SetupCTF(gameWorld, cfg.World.CTF, cfg.Patch.WorldsDir)
	// and the siege of Zentar's Keep, the second arena game (world.siege; handlers/siege.go)
	handlers.SetupSiege(gameWorld, cfg.World.Siege, cfg.Patch.WorldsDir)
	// the players' homes in a world of the server's own (world.homes; handlers/homes.go), before the kept
	// sessions too: a player a restart carried out of its home goes back into it (homeLogin)
	handlers.SetupHomes(gameWorld, cfg.World.Homes, db)
	// the instanced raid dungeons in a world of the server's own (world.dungeons; handlers/dungeons.go), after the
	// NPCs are loaded (their rows there are the dungeons' templates) and before the kept sessions
	gameWorld.ConfigureGukWard(cfg.GM.ShardKind())
	handlers.SetupDungeons(gameWorld, cfg.World.Dungeons, db)
	handlers.SetupDuelArena(gameWorld)

	// Each camp creature's level for its first life, before its loot is asked for at that
	// level and before a kept file says what each had (entity/levelroll.go)
	gameWorld.RollLevels()
	// What each monster carries of its row's weapons and shield at this spawn, and the
	// spawn's loot it asks for to show (world.held_gear: entity/heldgear.go,
	// entity/spawnlook.go), once the templates, guards and rares are read and before a
	// kept file says what each carried; then table npcheld's rows made loot rows
	// (handlers/spawnloot.go), with the rules that say how often each was carried
	setupHeldGear(cfg.World, gameWorld, inventoryStore)
	if m, err := handlers.MoveHeldDropsToLoot(inventoryStore, gameWorld); err != nil {
		log.Printf("WARNING: npcheld: %v; its rows stay, dropping nothing until the next start", err)
	} else if m.Rows > 0 {
		log.Printf("Loot: %d npcheld rows made loot rows (%d tables, %d bindings); the rows are in npcheld_moved", m.Rows, m.Tables, m.Binds)
	}

	// The sessions a restart kept (udp/keep.go), put back before a datagram
	// is read: the clients' packets wait in the socket meanwhile
	if gameSocket != nil {
		udpListener.Adopt(gameSocket)
	}
	if moved != nil {
		claimMoved(link, moved, gameSocket)
	}
	if keptSnap != nil {
		snap := keptSnap
		resumed, told := udpListener.ResumeKept(snap, time.Now())
		log.Printf("Keep: %d of %d sessions resumed, %d told the server went down; written %v ago",
			resumed, len(snap.Sessions), told, time.Since(snap.Written).Round(time.Millisecond))
	}

	// The spawns' loot rolled for their looks (entity/spawnlook.go), once a kept file's
	// spawns and loot seeds are read (ResumeKept)
	stopSpawnLoot := handlers.StartSpawnLoot(gameWorld)
	defer stopSpawnLoot()

	// Start UDP listener
	if err := udpListener.Start(); err != nil {
		log.Fatalf("Failed to start UDP listener: %v", err)
	}
	defer udpListener.Stop()

	// Start session tick routine for keepalives and state updates; the saves and the
	// respawns are not waited for (entity/beside.go)
	gameWorld.SetWorkBesideTick(true)
	stopTick := udpListener.StartTickRoutine(cfg.World.TickRate)
	defer stopTick()

	// What the load made and let go back to the machine now, rather than as the
	// runtime's scavenger gets to it: it keeps all of it while the heap could
	// double, and an idle server's heap never does.
	debug.FreeOSMemory()

	if cfg.Server.AuthPort != 0 && *role != roleGame {
		log.Printf("Auth server ready on port %d", cfg.Server.AuthPort)
	}
	log.Printf("Game server ready on port %d", cfg.Server.GamePort)
	if cfg.Server.PatchPort != 0 && *role != roleGame {
		log.Printf("Patch server ready on port %d", cfg.Server.PatchPort)
	}
	if accountServer != nil {
		log.Printf("Account registration server ready on port %d", cfg.Server.AccountPort)
	}
	// Which of the client's own world slots this server can actually supply.
	// Printed because a missing world ESF otherwise surfaces three layers away,
	// as a console that fails to open a file nobody said was absent.
	//
	// Every slot listed is reachable on every boot: the SD's stager fetches
	// whichever "hdd:" world the client opens, so dropping worldN.ESF in here
	// is the whole of adding a world.
	if avail := worlds.Available(cfg.Patch.WorldsDir, 8, handlers.WorldCount); len(avail) > 0 {
		for slot := 8; slot < handlers.WorldCount; slot++ {
			if name, ok := avail[slot]; ok {
				log.Printf("World slot %d: serving %s", slot, name)
			}
		}
	} else {
		log.Printf("World slots 8-%d: no worldN.ESF in %q — the disc worlds still "+
			"work, but nothing can be streamed off the hard disk",
			handlers.WorldCount-1, worlds.Dir(cfg.Patch.WorldsDir))
	}

	// The loader a tester runs to play the retail disc against THIS server.
	//
	// It is the one file handed to players that cannot be the same bytes for
	// everybody: it patches the login address into SLUS before the game starts,
	// and the retail disc hardcodes that address where no card file redirects
	// it. So the distribution carries a template and the server aims it, at the
	// same server_ip that renders eqahosts.txt and the patch manifest — an
	// operator cannot hand out a loader that disagrees with the server it came
	// from, which is precisely the failure a prebuilt copy would ship.
	//
	// Nothing here when there is no players/ folder: that is a build from
	// source rather than an unpacked archive, and it has nowhere to put one.
	if p, err := bootelf.Stage("players", cfg.Server.ServerIP); err != nil {
		log.Printf("WARNING: could not aim the boot loader at %s (%v). "+
			"players/EQOABOOT.ELF is stale or absent — do NOT hand out the "+
			"template, it carries whichever address it was built with",
			cfg.Server.ServerIP, err)
	} else if p != "" {
		log.Printf("Testers' boot loader: %s aimed at %s", p, cfg.Server.ServerIP)
	}

	log.Printf("World tick rate: %v", cfg.World.TickRate)
	debuglog.SetPackets(cfg.Server.PacketLog)
	log.Printf("Packet log: %v (server.packet_log; a GM's #packetlog turns it on or off)", cfg.Server.PacketLog)
	log.Printf("Session pre-game timeout: %v", cfg.World.SessionTimeoutPre)
	log.Printf("Session in-game timeout: %v", cfg.World.SessionTimeoutGame)

	// Wait for shutdown signal; SIGUSR2 is a restart that keeps everyone in
	// the world (udp/keep.go, tools/swap_keep.sh): the same binary path run
	// again, a new build if one was copied there
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	if keepSignal != nil {
		signal.Notify(sigChan, keepSignal)
	}
	if keepWarnSignal != nil {
		signal.Notify(sigChan, keepWarnSignal)
	}

	for sig := range sigChan {
		if keepWarnSignal != nil && sig == keepWarnSignal {
			// the swap script's warning, a minute before its SIGUSR2; the line
			// below is what it reads to know who was told
			handlers.PokerTables().LastHands()
			log.Printf("Keep: the warning told to %d players", udpListener.WarnKeepRestart(keepWarning))
			continue
		}
		if keepSignal == nil || sig != keepSignal {
			break
		}
		log.Println("Keep: SIGUSR2, a restart that keeps the sessions")
		// nothing of this process writes the database once it is held: a swap
		// may put the file back from its copy
		handlers.PokerTables().Hold(true) // its hands played out first
		mirror.Hold(true)
		// the ledger's counts written now, then none until the exec (a
		// restart that fails holds them for the next minute's write)
		_ = economy.Default.Flush(db)
		economy.Default.Hold(true)
		handlers.ChessTables().Hold(true) // its clocks kept and stopped
		err := udpListener.KeepRestart(keepOptions(cfg))
		handlers.ChessTables().Hold(false)
		economy.Default.Hold(false)
		mirror.Hold(false)
		handlers.PokerTables().Hold(false)
		log.Printf("Keep: the restart did not happen: %v; the server goes on", err)
	}
	log.Println("Shutdown signal received, stopping server...")
	// Every client told first (0x07C0: the game back at its login with the
	// shutdown notice), then everyone in the world saved as at a logout: their
	// positions and their spell effects.
	noticeRestart(cfg.World, sessionMgr)
	udpListener.NoticeShutdown()
	handlers.PokerTables().Hold(true)
	handlers.ChessTables().Hold(true)
	udpListener.SaveAll()
	stopEconomy()

	log.Println("Server stopped")
}

// keepWarning is what every player in the world is told a minute before a
// restart that keeps the sessions (the user, 2026-11-07: "lets make the running
// reboot have a 1 minute warning before it happens"; tools/swap_keep.sh).
const keepWarning = "The server restarts for an update in 1 minute. You stay in the world, but fights, pets and casts end."

// keepNotice is what every player in the world is told as a restart that
// keeps the sessions begins (handlers.ResumeLine once it is over).
const keepNotice = "The server is updating. You stay in the world: it may stand still for a few seconds."

// keepOptions is how this server restarts keeping its sessions: the snapshot
// and the swap's handshake files beside the database (tools/swap_keep.sh),
// and this binary's path run again with the same arguments.
func keepOptions(cfg *config.Config) udp.KeepOptions {
	dir := filepath.Dir(cfg.Server.DBPath)
	exe, err := os.Executable()
	if err != nil {
		exe = os.Args[0]
	}
	return udp.KeepOptions{
		File:    filepath.Join(dir, "keep-sessions.json"),
		Notice:  keepNotice,
		Hold:    filepath.Join(dir, "keep.hold"),
		Saved:   filepath.Join(dir, "keep.saved"),
		HoldMax: 20 * time.Second,
		Exe:     strings.TrimSuffix(exe, " (deleted)"),
		Args:    os.Args,
		Env:     os.Environ(),
		Exec:    syscall.Exec,
	}
}

// noticeRestart sends world.restart_notice to everyone in the world, then
// waits world.restart_notice_wait while the server runs on (the line goes
// out with the next flush) so it can be read before NoticeShutdown takes
// each game back to its login. Nothing with no notice set or nobody there.
func noticeRestart(w config.WorldConfig, sm *session.Manager) {
	text := strings.TrimSpace(w.RestartNotice)
	if text == "" {
		return
	}
	handlers.PokerTables().LastHands()
	if handlers.RestartNotice(sm, text) == 0 {
		return
	}
	wait := w.RestartNoticeWait
	if wait <= 0 {
		wait = 5 * time.Second
	}
	log.Printf("Restart notice: waiting %v before the shutdown notice", wait)
	time.Sleep(wait)
}

// boonOf is world.boon_*, each unset one the default (entity.DefaultBoon:
// double experience for four hours).
func boonOf(w config.WorldConfig) entity.Boon {
	b := entity.DefaultBoon
	if w.BoonXPPct != nil {
		b.Percent = *w.BoonXPPct
	}
	if w.BoonDuration > 0 {
		b.Duration = w.BoonDuration
	}
	return b
}

// vampireSunOf is world.vampire_sun_*, each unset one the default
// (entity.DefaultVampireSun: the reference server's 50 every 6 s, shade sheltering, a
// GM's vampire burning).
func vampireSunOf(w config.WorldConfig) entity.VampireSun {
	r := entity.DefaultVampireSun
	if w.VampireSunDamage != nil {
		r.Damage = max(0, *w.VampireSunDamage)
	}
	if w.VampireSunInterval > 0 {
		r.Interval = w.VampireSunInterval
	}
	if w.VampireSunShade != nil {
		r.Shade = *w.VampireSunShade
	}
	if w.VampireSunGMs != nil {
		r.GMs = *w.VampireSunGMs
	}
	return r
}

// setupHeldGear sets the world's held gear rules from cfg (entity/heldgear.go)
// and rolls every monster's spawn, each asking for its loot to show
// (entity/spawnlook.go). What a creature holds drops nothing.
func setupHeldGear(cfg config.WorldConfig, w *entity.World, inv *database.InventoryStore) {
	r := entity.DefaultHeldGear
	if cfg.HeldGear != nil {
		r.On = *cfg.HeldGear
	}
	if cfg.HeldWeaponChance != nil {
		r.Default.Weapon = *cfg.HeldWeaponChance
	}
	if cfg.HeldShieldChance != nil {
		r.Default.Shield = *cfg.HeldShieldChance
	}
	if cfg.HeldNamedRows != nil {
		r.NamedRows = *cfg.HeldNamedRows
	}
	r.Names = map[string]entity.HeldChance{}
	for name, c := range cfg.HeldChances {
		hc := r.Default
		if c.Weapon != nil {
			hc.Weapon = *c.Weapon
		}
		if c.Shield != nil {
			hc.Shield = *c.Shield
		}
		r.Names[database.NPCClassKey(name)] = hc
	}
	if inv != nil {
		if p, err := inv.OwnLootProfiles(); err != nil {
			log.Printf("Held gear: the loot profiles: %v (no creature kept whole by its profile)", err)
		} else {
			r.Profiles = p
		}
	}
	w.SetHeldGear(r)
	w.ArmNPCs()
	if !r.On {
		log.Printf("Held gear: off (world.held_gear): every NPC carries its row's weapons and shield, and none shows its loot")
	}
}

// tauntServerName is this server's name in the taunt setting's lines: the GM panel's label for it
// (gm.shard_label), else its id (gm.shard_id), else the damage formula's shard name, else its first
// shard's name in the list.
func tauntServerName(cfg *config.Config) string {
	for _, n := range []string{cfg.GM.ShardLabel, cfg.GM.ShardID, cfg.Combat.FormulaShard} {
		if n = strings.TrimSpace(n); n != "" {
			return strings.ToUpper(n[:1]) + n[1:]
		}
	}
	if len(cfg.Shards) > 0 {
		return cfg.Shards[0].Name
	}
	return ""
}
