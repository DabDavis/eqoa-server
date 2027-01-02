package database

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
)

// SQLiteDB wraps a SQLite database connection.
type SQLiteDB struct {
	*sql.DB
	path string
	// memorialMin is the memorial's least level (hcmemorial.go)
	memorialMin atomic.Int32
	// view is the characters' view of item records (heirlooms.go)
	view atomic.Pointer[PatternView]
	// Character-bound spell scrolls, replaced on quest publication.
	personalSpells atomic.Pointer[personalSpellSet]
	// writers is its PRAGMA data_version as last asked (invversion.go)
	writers otherWriters
	// loot is the loot tables as deaths and spawns read them (lootkept.go)
	loot lootReads
	// hands is what each character's swing reads of its pack (HandRows)
	hands charKept[[]CharInventoryEntry]
	// books is the spellbooks as casts read them, spells their spells' own rows
	// (spellkept.go)
	books  charKept[[]CharSpellEntry]
	spells spellReads
	// reader is the long reads' own read-only pool (reader.go)
	reader readerPool
	// ckpt checkpoints the write-ahead log beside the game (checkpoint.go); nil
	// where no second connection can open the database.
	ckpt *checkpointer
	// Set after Heirloom has installed its Ascended recipes for this process.
	ascendedCrafting atomic.Bool
}

// BusyTimeoutDSN is the query a database is opened with: how long a
// statement waits for a lock another connection holds, in milliseconds.
const BusyTimeoutDSN = "_pragma=busy_timeout(5000)"

// SynchronousDSN is the server's database's fsync setting, run on every
// connection NewSQLite opens (synchronous is per connection, not kept in the
// file). NORMAL, the owner 2026-11-25: in WAL a commit no longer waits for an
// fsync, only a checkpoint does. The trade is durability, never integrity: a
// power loss or OS crash may lose the last transactions, but cannot corrupt
// the database; a crash of the process alone loses nothing.
const SynchronousDSN = "_pragma=synchronous(NORMAL)"

// NewSQLite creates or opens a SQLite database.
func NewSQLite(dbPath string) (*SQLiteDB, error) {
	dsn := dbPath + "?" + BusyTimeoutDSN + "&" + SynchronousDSN
	if dbPath != "" && dbPath != ":memory:" && !strings.HasPrefix(dbPath, "file:") {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, err
		}
		// SQLite would create account data with 0666 or 0644 subject to the
		// process umask. Keep a new database and its WAL private by default.
		if err := createEmpty(dbPath); err != nil && !os.IsExist(err) {
			return nil, err
		}
		u := url.URL{Scheme: "file", Opaque: (&url.URL{Path: filepath.ToSlash(dbPath)}).EscapedPath()}
		dsn = u.String() + "?" + BusyTimeoutDSN + "&" + SynchronousDSN
	}

	// Open the database with a busy timeout: a statement that finds the
	// database locked (a tool writing it beside the server, a backup) waits
	// up to 5 s for the lock, where it failed at once with SQLITE_BUSY. The
	// driver (modernc.org/sqlite) runs only `_pragma` parameters, on every
	// connection it opens; until 2026-10-29 this asked for
	// `_journal_mode=WAL&_busy_timeout=5000`, mattn's spelling, which it
	// ignores, so there was no timeout. The database kept its rollback
	// journal until 2026-11-13, when a tool's long read (.dump) held writers
	// off it and froze the game 6.3 s mid-duel: it is WAL since (the owner:
	// "yes move the database to WAL"; walMode below), where a reader never
	// blocks a writer. A copy of the file must be made with .backup (the swap
	// scripts' way), never cp, which would miss what is in its -wal.
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}

	// Configure connection pool
	db.SetMaxOpenConns(1) // SQLite handles concurrency differently
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0) // Connections don't expire

	// Verify connection
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}

	sqlite := &SQLiteDB{DB: db, path: dbPath}
	if err := sqlite.walMode(); err != nil {
		db.Close()
		return nil, err
	}

	// Initialize schema
	if err := sqlite.initSchema(); err != nil {
		db.Close()
		return nil, err
	}
	sqlite.checkInventoryColumns() // the pack versions' hooks read serverid there (invversion.go)

	sqlite.startCheckpointer() // checkpoint.go

	log.Printf("SQLite database opened: %s", dbPath)
	return sqlite, nil
}

// initSchema creates the required tables if they don't exist.
// Schema matches C# EQOA_Master.sql exactly (column names, types, constraints).
func (db *SQLiteDB) initSchema() error {
	schema := `
	-- accountinfo (matches C# EQOA_Master.sql)
	CREATE TABLE IF NOT EXISTS accountinfo (
		accountid INTEGER PRIMARY KEY AUTOINCREMENT,
		username TEXT UNIQUE NOT NULL,
		pwhash BLOB,
		acctstatus INTEGER,
		acctlevel INTEGER,
		acctcreation DATETIME,
		lastlogin DATETIME,
		ipaddress TEXT,
		firstname TEXT,
		unknown1 TEXT,
		midinitial TEXT,
		lastname TEXT,
		unknown2 TEXT,
		countryAB TEXT,
		zip TEXT,
		birthday TEXT,
		birthyear TEXT,
		birthmon TEXT,
		sex TEXT,
		email TEXT,
		result INTEGER,
		subtime INTEGER,
		partime INTEGER,
		subfeatures INTEGER,
		gamefeatures INTEGER
	);

	-- charactermodel (matches C# exactly)
	CREATE TABLE IF NOT EXISTS charactermodel (
		sex INTEGER NOT NULL,
		modelid INTEGER NOT NULL PRIMARY KEY,
		race INTEGER NOT NULL
	);

	CREATE TABLE IF NOT EXISTS account_terms_acceptances (
		accountid INTEGER NOT NULL REFERENCES accountinfo(accountid) ON DELETE CASCADE,
		version TEXT NOT NULL,
		accepted_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
		PRIMARY KEY (accountid, version)
	);
	CREATE TRIGGER IF NOT EXISTS remove_account_terms AFTER DELETE ON accountinfo
	BEGIN
		DELETE FROM account_terms_acceptances WHERE accountid = OLD.accountid;
	END;

	-- characters (matches C# exactly: serverid is PK, charName is UNIQUE)
	CREATE TABLE IF NOT EXISTS characters (
		charName TEXT UNIQUE NOT NULL,
		accountid INTEGER NOT NULL,
		serverid INTEGER PRIMARY KEY AUTOINCREMENT,
		modelid INTEGER NOT NULL,
		tclass INTEGER NOT NULL,
		race INTEGER NOT NULL,
		humType INTEGER NOT NULL,
		level INTEGER NOT NULL,
		haircolor INTEGER NOT NULL,
		hairlength INTEGER NOT NULL,
		hairstyle INTEGER NOT NULL,
		faceoption INTEGER NOT NULL,
		sex INTEGER NOT NULL,
		totalXP INTEGER NOT NULL DEFAULT 0,
		debt INTEGER NOT NULL DEFAULT 0,
		breath INTEGER NOT NULL DEFAULT 255,
		tunar INTEGER NOT NULL DEFAULT 0,
		bankTunar INTEGER NOT NULL DEFAULT 0,
		unusedTP INTEGER NOT NULL DEFAULT 0,
		totalTP INTEGER NOT NULL DEFAULT 0,
		Speed REAL NOT NULL DEFAULT 8.0,
		world INTEGER NOT NULL DEFAULT 0,
		x REAL NOT NULL DEFAULT 0,
		y REAL NOT NULL DEFAULT 0,
		z REAL NOT NULL DEFAULT 0,
		facing REAL NOT NULL DEFAULT 0,
		unknown REAL NOT NULL DEFAULT 0,
		tpstrength INTEGER NOT NULL DEFAULT 0,
		tpstamina INTEGER NOT NULL DEFAULT 0,
		tpagility INTEGER NOT NULL DEFAULT 0,
		tpdexterity INTEGER NOT NULL DEFAULT 0,
		tpwisdom INTEGER NOT NULL DEFAULT 0,
		tpintel INTEGER NOT NULL DEFAULT 0,
		tpcharisma INTEGER NOT NULL DEFAULT 0,
		currentHP INTEGER NOT NULL DEFAULT 100,
		currentPower INTEGER NOT NULL DEFAULT 100,
		unk42_1 INTEGER NOT NULL DEFAULT 0,
		ac INTEGER NOT NULL DEFAULT 0,
		unk42_2 INTEGER NOT NULL DEFAULT 0,
		unk42_3 INTEGER NOT NULL DEFAULT 0,
		unk42_4 INTEGER NOT NULL DEFAULT 0,
		unk42_5 INTEGER NOT NULL DEFAULT 0,
		unk42_6 INTEGER NOT NULL DEFAULT 0,
		unk42_7 INTEGER NOT NULL DEFAULT 0,
		unk42_8 INTEGER NOT NULL DEFAULT 0,
		poisonr INTEGER NOT NULL DEFAULT 0,
		diseaser INTEGER NOT NULL DEFAULT 0,
		firer INTEGER NOT NULL DEFAULT 0,
		coldr INTEGER NOT NULL DEFAULT 0,
		lightningr INTEGER NOT NULL DEFAULT 0,
		arcaner INTEGER NOT NULL DEFAULT 0,
		fishing INTEGER NOT NULL DEFAULT 0,
		unk42_9 INTEGER NOT NULL DEFAULT 0,
		unk42_10 INTEGER NOT NULL DEFAULT 0,
		unk42_11 INTEGER NOT NULL DEFAULT 0,
		player_flags TEXT NOT NULL DEFAULT '',
		completed_quests TEXT NOT NULL DEFAULT '',
		active_quests TEXT NOT NULL DEFAULT '',
		FOREIGN KEY (accountid) REFERENCES accountinfo(accountid)
	);

	-- charinventory
	CREATE TABLE IF NOT EXISTS charinventory (
		itemid INTEGER PRIMARY KEY AUTOINCREMENT,
		serverid INTEGER NOT NULL,
		stackleft INTEGER NOT NULL,
		remainHP INTEGER NOT NULL,
		remaincharge INTEGER NOT NULL,
		patternid INTEGER NOT NULL,
		equiploc INTEGER NOT NULL,
		location INTEGER NOT NULL,
		listnumber INTEGER NOT NULL,
		FOREIGN KEY (serverid) REFERENCES characters(serverid) ON DELETE CASCADE,
		FOREIGN KEY (patternid) REFERENCES itempattern(patternid)
	);

	CREATE TABLE IF NOT EXISTS charlootlockout (
		serverid INTEGER NOT NULL REFERENCES characters(serverid) ON DELETE CASCADE,
		scope TEXT NOT NULL,
		expires_ms INTEGER NOT NULL,
		PRIMARY KEY (serverid, scope)
	);

	-- defaultcharacter
	CREATE TABLE IF NOT EXISTS defaultcharacter (
		defaultCharacterID INTEGER PRIMARY KEY AUTOINCREMENT,
		tclass INTEGER NOT NULL,
		race INTEGER NOT NULL,
		humType INTEGER NOT NULL,
		level INTEGER NOT NULL,
		tunar INTEGER NOT NULL,
		bankTunar INTEGER NOT NULL,
		unusedTP INTEGER NOT NULL,
		totalTP INTEGER NOT NULL,
		x REAL NOT NULL,
		y REAL NOT NULL,
		z REAL,
		facing REAL NOT NULL,
		defaultSpeed REAL,
		world INTEGER,
		defaultStrength INTEGER,
		defaultStamina INTEGER,
		defaultAgility INTEGER,
		defaultDexterity INTEGER,
		defaultWisdom INTEGER,
		defaultIntelligence INTEGER,
		defaultCharisma INTEGER
	);

	-- defaultcharinventory
	CREATE TABLE IF NOT EXISTS defaultcharinventory (
		itemid INTEGER PRIMARY KEY AUTOINCREMENT,
		tclass TEXT NOT NULL,
		stackleft INTEGER NOT NULL,
		remainHP INTEGER NOT NULL,
		remaincharge INTEGER NOT NULL,
		patternid INTEGER NOT NULL,
		equiploc INTEGER NOT NULL,
		location INTEGER NOT NULL,
		listnumber INTEGER NOT NULL
	);

	-- defaultspells
	CREATE TABLE IF NOT EXISTS defaultspells (
		def_spell_id INTEGER PRIMARY KEY AUTOINCREMENT,
		tclass TEXT NOT NULL,
		spellid INTEGER NOT NULL,
		addedorder INTEGER NOT NULL,
		onHotBar INTEGER NOT NULL,
		whereonBar INTEGER NOT NULL,
		unk1 INTEGER NOT NULL,
		showhide INTEGER NOT NULL
	);

	-- hotkeys
	CREATE TABLE IF NOT EXISTS hotkeys (
		hotkeyid INTEGER PRIMARY KEY AUTOINCREMENT,
		serverid INTEGER NOT NULL,
		direction TEXT NOT NULL,
		Nlabel TEXT,
		Nmessage TEXT,
		Wlabel TEXT,
		Wmessage TEXT,
		Elabel TEXT,
		Emessage TEXT,
		Slabel TEXT,
		Smessage TEXT,
		FOREIGN KEY (serverid) REFERENCES characters(serverid) ON DELETE CASCADE
	);
	-- read for every login, teleport, respawn and a restart's return: without it each looked through every
	-- character's rows (28,000 on 2026-12-29: almost half of what a player's return cost)
	CREATE INDEX IF NOT EXISTS idx_hotkeys_character ON hotkeys(serverid);

	-- itempattern
	CREATE TABLE IF NOT EXISTS itempattern (
		patternid INTEGER PRIMARY KEY AUTOINCREMENT,
		itemcost INTEGER NOT NULL,
		unk1 INTEGER NOT NULL,
		itemicon INTEGER NOT NULL,
		unk2 INTEGER NOT NULL,
		equipslot INTEGER NOT NULL,
		unk3 INTEGER NOT NULL,
		trade INTEGER NOT NULL,
		rent INTEGER NOT NULL,
		unk4 INTEGER NOT NULL,
		attacktype INTEGER NOT NULL,
		weapondamage INTEGER NOT NULL,
		unk5 INTEGER NOT NULL,
		levelreq INTEGER NOT NULL,
		maxstack INTEGER NOT NULL,
		maxhp INTEGER NOT NULL,
		duration INTEGER NOT NULL,
		classuse INTEGER NOT NULL,
		raceuse INTEGER NOT NULL,
		procanim INTEGER NOT NULL,
		lore INTEGER NOT NULL,
		unk6 INTEGER NOT NULL,
		craft INTEGER NOT NULL,
		itemname TEXT NOT NULL,
		itemdesc TEXT NOT NULL,
		model INTEGER NOT NULL,
		color INTEGER NOT NULL,
		str INTEGER,
		sta INTEGER,
		agi INTEGER,
		wis INTEGER,
		dex INTEGER,
		cha INTEGER,
		intelligence INTEGER,
		HPMAX INTEGER,
		POWMAX INTEGER,
		PoT INTEGER,
		HoT INTEGER,
		AC INTEGER,
		PR INTEGER,
		DR INTEGER,
		FR INTEGER,
		CR INTEGER,
		LR INTEGER,
		AR INTEGER,
		weaponproc INTEGER,
		fish INTEGER
	);

	-- npcitem
	CREATE TABLE IF NOT EXISTS npcitem (
		itemid INTEGER PRIMARY KEY AUTOINCREMENT,
		npcid INTEGER NOT NULL,
		stackleft INTEGER NOT NULL DEFAULT 0,
		remainHP INTEGER NOT NULL DEFAULT 0,
		remaincharge INTEGER NOT NULL DEFAULT 0,
		patternid INTEGER NOT NULL,
		equiploc INTEGER NOT NULL DEFAULT 0,
		location INTEGER NOT NULL DEFAULT 1,
		listnumber INTEGER NOT NULL DEFAULT 0,
		FOREIGN KEY (npcid) REFERENCES npcs(id),
		FOREIGN KEY (patternid) REFERENCES itempattern(patternid) ON DELETE CASCADE
	);
	CREATE INDEX IF NOT EXISTS idx_npcitem_pattern_npc ON npcitem(patternid, npcid);
	CREATE INDEX IF NOT EXISTS idx_npcitem_npc ON npcitem(npcid);

	-- npcs
	CREATE TABLE IF NOT EXISTS npcs (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		npc_name TEXT,
		zone INTEGER,
		unk_a INTEGER,
		unk_b INTEGER,
		x_coord REAL,
		y_coord REAL,
		z_coord REAL,
		facing INTEGER,
		world INTEGER,
		dt_kill DATE,
		hp INTEGER,
		hp_percent INTEGER,
		modelid INTEGER,
		size REAL,
		unk_d INTEGER,
		unk_f INTEGER,
		unk_g INTEGER,
		primary_weapon INTEGER,
		secondary_weapon INTEGER,
		shield INTEGER,
		unk_h INTEGER,
		torso INTEGER,
		forearm INTEGER,
		gloves INTEGER,
		legs INTEGER,
		feet INTEGER,
		head INTEGER,
		hair_color INTEGER,
		hair_length INTEGER,
		hair_style INTEGER,
		face INTEGER,
		robe_style TEXT,
		race TEXT,
		unk_j INTEGER,
		npc_level INTEGER,
		npc_type INTEGER,
		npc_id INTEGER,
		unk_k INTEGER,
		unk_i TEXT,
		pd_icon INTEGER,
		unk_m INTEGER,
		unk_n INTEGER,
		unk_o INTEGER
	);
	CREATE INDEX IF NOT EXISTS idx_npcs_name_npc_id ON npcs(npc_name, npc_id);

	-- quests, queststeps, charquests: initQuests (quests.go), which first
	-- moves Return Home's quests and playerquest aside

	-- spellpattern
	CREATE TABLE IF NOT EXISTS spellpattern (
		spellid INTEGER PRIMARY KEY AUTOINCREMENT,
		abilitylvl INTEGER NOT NULL,
		unk2 INTEGER NOT NULL,
		unk3 INTEGER NOT NULL,
		range INTEGER NOT NULL,
		casttime INTEGER NOT NULL,
		power INTEGER NOT NULL,
		iconColor INTEGER NOT NULL,
		icon INTEGER NOT NULL,
		scope INTEGER NOT NULL,
		recast INTEGER NOT NULL,
		eqprequire INTEGER NOT NULL,
		spellname TEXT NOT NULL,
		spelldesc TEXT NOT NULL
	);

	-- spelleffect: what each spell does, as EQOA-Data's spell lists word
	-- it, and the visual CastingCombat names for it (0: the server's
	-- stand-in); tools/import_spell_effects.py fills it. effects is the
	-- same as structured JSON (entity/spelljson.go, from EQOAEmu's spell
	-- workbook): when it is not empty it is what the spell does, the line
	-- kept to read (ensureSpellEffects adds it to an older table)
	CREATE TABLE IF NOT EXISTS spelleffect (
		spellid INTEGER PRIMARY KEY,
		line    TEXT NOT NULL,
		fxdict  INTEGER NOT NULL,
		source  TEXT NOT NULL,
		effects TEXT NOT NULL DEFAULT ''
	);

	-- charbuffs: a character's spell effects kept over a logout, what is
	-- left of each counted while it is in the world (entity/buffsave.go)
	CREATE TABLE IF NOT EXISTS charbuffs (
		serverid   INTEGER NOT NULL,
		seq        INTEGER NOT NULL,
		spellid    INTEGER NOT NULL,
		name       TEXT NOT NULL,
		icon       INTEGER NOT NULL,
		caster     INTEGER NOT NULL,
		left_ms    INTEGER NOT NULL,
		tick_ms    INTEGER NOT NULL,
		hp_tick    INTEGER NOT NULL,
		power_tick INTEGER NOT NULL,
		mods       TEXT NOT NULL,
		flags      INTEGER NOT NULL,
		PRIMARY KEY (serverid, seq)
	);

	-- classspells: which spells a class has, for a new character given
	-- them all (world.start_all_spells); tools/import_class_spells.py fills it;
	-- a source "eqoa-data cm|epic|mca|master <name>" is a spell no level gives,
	-- never handed out (grantsource.go)
	CREATE TABLE IF NOT EXISTS classspells (
		class   INTEGER NOT NULL,
		spellid INTEGER NOT NULL,
		source  TEXT NOT NULL,
		PRIMARY KEY (class, spellid)
	);

	-- npcclass: each NPC name's class (WAR=0 ... ALC=14), which picks its
	-- melee swing (entity/rounds.go); tools/import_npc_classes.py fills it,
	-- by NPCClassKey
	CREATE TABLE IF NOT EXISTS npcclass (
		name   TEXT PRIMARY KEY,
		class  INTEGER NOT NULL,
		source TEXT NOT NULL
	);

	-- spells (player spellbook)
	CREATE TABLE IF NOT EXISTS spells (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		serverid INTEGER NOT NULL,
		spellid INTEGER NOT NULL,
		addedorder INTEGER NOT NULL,
		onHotBar INTEGER NOT NULL,
		whereonBar INTEGER NOT NULL,
		unk1 INTEGER NOT NULL,
		showhide INTEGER NOT NULL,
		FOREIGN KEY (serverid) REFERENCES characters(serverid) ON DELETE CASCADE,
		FOREIGN KEY (spellid) REFERENCES spellpattern(spellid)
	);
	CREATE INDEX IF NOT EXISTS idx_spells_serverid ON spells(serverid);

	-- weaponhotbar: Return Home's schema, never used (it has no set number);
	-- the weapon sets are gearsets
	CREATE TABLE IF NOT EXISTS weaponhotbar (
		weaponsetID INTEGER PRIMARY KEY AUTOINCREMENT,
		serverid INTEGER NOT NULL,
		hotbarname TEXT NOT NULL,
		weaponID INTEGER NOT NULL,
		secondaryID INTEGER NOT NULL,
		FOREIGN KEY (serverid) REFERENCES characters(serverid) ON DELETE CASCADE
	);

	-- quickslots: the inventory item prepared on each of the HUD's four item
	-- quick slots (0x000A)
	CREATE TABLE IF NOT EXISTS quickslots (
		serverid INTEGER NOT NULL,
		pos INTEGER NOT NULL,
		itemid INTEGER NOT NULL,
		PRIMARY KEY (serverid, pos),
		FOREIGN KEY (serverid) REFERENCES characters(serverid) ON DELETE CASCADE
	);

	-- gearsets: the HUD's four weapon sets (0x0021, 0x0022), each the main
	-- hand's and the off hand's charinventory.itemid and patternid (-1 none)
	CREATE TABLE IF NOT EXISTS gearsets (
		serverid INTEGER NOT NULL,
		slot INTEGER NOT NULL,
		name TEXT NOT NULL,
		mainitem INTEGER NOT NULL,
		mainpattern INTEGER NOT NULL,
		offitem INTEGER NOT NULL,
		offpattern INTEGER NOT NULL,
		PRIMARY KEY (serverid, slot),
		FOREIGN KEY (serverid) REFERENCES characters(serverid) ON DELETE CASCADE
	);

	CREATE TABLE IF NOT EXISTS guilds (
		guild_id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL UNIQUE,
		leader_id INTEGER NOT NULL,
		motd TEXT DEFAULT '',
		crest_id INTEGER DEFAULT 0,
		tax_rate INTEGER DEFAULT 0,
		level INTEGER DEFAULT 1,
		bank_gold INTEGER DEFAULT 0,
		xp INTEGER DEFAULT 0,
		hall_zone INTEGER DEFAULT -1,
		hall_instance INTEGER DEFAULT -1,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		FOREIGN KEY (leader_id) REFERENCES characters(serverid)
	);

	CREATE TABLE IF NOT EXISTS guild_members (
		guild_id INTEGER NOT NULL,
		player_id INTEGER NOT NULL,
		rank INTEGER DEFAULT 7,
		joined_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		PRIMARY KEY (guild_id, player_id),
		FOREIGN KEY (guild_id) REFERENCES guilds(guild_id) ON DELETE CASCADE,
		FOREIGN KEY (player_id) REFERENCES characters(serverid) ON DELETE CASCADE
	);

	-- guild_recruit and guild_applications: the guild list players apply
	-- from (guildfinder.go)
	CREATE TABLE IF NOT EXISTS guild_recruit (
		guild_id INTEGER PRIMARY KEY,
		message  TEXT NOT NULL DEFAULT '',
		closed   INTEGER NOT NULL DEFAULT 0
	);
	CREATE TABLE IF NOT EXISTS guild_applications (
		guild_id   INTEGER NOT NULL,
		player_id  INTEGER NOT NULL,
		applied_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		PRIMARY KEY (guild_id, player_id)
	);

	-- factions: every faction and the standing a character starts with;
	-- charfactions: a character's own standings; factionhits: what killing an
	-- NPC of a name does to the killer's (factions.go, entity/faction.go)
	CREATE TABLE IF NOT EXISTS factions (
		name     TEXT PRIMARY KEY,
		standing INTEGER NOT NULL
	);
	CREATE TABLE IF NOT EXISTS charfactions (
		serverid INTEGER NOT NULL,
		faction  TEXT NOT NULL,
		standing INTEGER NOT NULL,
		PRIMARY KEY (serverid, faction)
	);
	CREATE TABLE IF NOT EXISTS factionhits (
		id       INTEGER PRIMARY KEY AUTOINCREMENT,
		npc_name TEXT NOT NULL,
		faction  TEXT NOT NULL,
		delta    INTEGER NOT NULL,
		source   TEXT NOT NULL DEFAULT 'gm',
		UNIQUE (npc_name, faction)
	);
	CREATE INDEX IF NOT EXISTS idx_factionhits_npc ON factionhits(npc_name);

	-- a kill's faction change in one place: an NPC of npc_name spawned in
	-- world within radius of (x, z) changes faction by delta in place of its
	-- factionhits row (petition 2105: the Nasehirs by Muniel's Tea Garden
	-- give +2 Smugglers of Temby, those outside Freeport +1)
	CREATE TABLE IF NOT EXISTS factionhitareas (
		id       INTEGER PRIMARY KEY AUTOINCREMENT,
		npc_name TEXT NOT NULL,
		faction  TEXT NOT NULL,
		delta    INTEGER NOT NULL,
		world    INTEGER NOT NULL DEFAULT 0,
		x        REAL NOT NULL,
		z        REAL NOT NULL,
		radius   REAL NOT NULL,
		note     TEXT NOT NULL DEFAULT '',
		source   TEXT NOT NULL DEFAULT 'gm'
	);

	-- factionrefusetalk: the factions whose people will not speak to a player
	-- at or below -350 with them (no talk, no quest, no bank or blacksmith
	-- window; line their refusal, '' the default: entity/talkrefusal.go;
	-- petition 3111, Graumord's citizens)
	CREATE TABLE IF NOT EXISTS factionrefusetalk (
		faction TEXT PRIMARY KEY,
		line    TEXT NOT NULL DEFAULT '',
		note    TEXT NOT NULL DEFAULT '',
		source  TEXT NOT NULL DEFAULT 'gm'
	);

	-- charmastery: a character's class mastery points, unspent and spent, the
	-- share of its experience going to them and the experience gathered
	-- toward the next (mastery.go, entity/mastery.go)
	CREATE TABLE IF NOT EXISTS charmastery (
		serverid INTEGER PRIMARY KEY,
		points   INTEGER NOT NULL DEFAULT 0,
		spent    INTEGER NOT NULL DEFAULT 0,
		percent  INTEGER NOT NULL DEFAULT 0,
		xp       INTEGER NOT NULL DEFAULT 0
	);
	-- charvitals: a character's hit points and power as it left the world
	-- (vitals.go), taken at its next login; no row, whole
	CREATE TABLE IF NOT EXISTS charvitals (
		serverid INTEGER PRIMARY KEY,
		hp       INTEGER NOT NULL,
		power    INTEGER NOT NULL,
		saved    TEXT NOT NULL DEFAULT ''
	);
	-- charbind: where a spiritmaster bound a character (Return Home and a
	-- death take it there); no row, the login spawn
	CREATE TABLE IF NOT EXISTS charbind (
		serverid     INTEGER PRIMARY KEY,
		world        INTEGER NOT NULL,
		x            REAL NOT NULL,
		y            REAL NOT NULL,
		z            REAL NOT NULL,
		facing       REAL NOT NULL DEFAULT 0,
		spiritmaster TEXT NOT NULL DEFAULT ''
	);

	-- npcpaths: a path a GM gave an NPC (npcpath.go, entity/path.go, the GM
	-- panel's map): npcid is its npcs row (so the path outlives its deaths and
	-- a restart), points a JSON list of {x, y, z[, pause]} in its world, mode
	-- loop | pingpong | once, pause the seconds it stands at each point (a
	-- point's own pause first), speed walk | run
	CREATE TABLE IF NOT EXISTS npcpaths (
		npcid  INTEGER PRIMARY KEY,
		world  INTEGER NOT NULL DEFAULT 0,
		mode   TEXT NOT NULL DEFAULT 'loop',
		pause  REAL NOT NULL DEFAULT 0,
		speed  TEXT NOT NULL DEFAULT 'walk',
		points TEXT NOT NULL DEFAULT '[]'
	);

	-- Create indexes
	CREATE INDEX IF NOT EXISTS idx_characters_account ON characters(accountid);
	CREATE INDEX IF NOT EXISTS idx_characters_name ON characters(charName);
	CREATE INDEX IF NOT EXISTS idx_charinventory_serverid ON charinventory(serverid);
	CREATE INDEX IF NOT EXISTS idx_npcs_zone ON npcs(zone);
	CREATE INDEX IF NOT EXISTS idx_npcs_world ON npcs(world);
	`

	_, err := db.Exec(schema)
	if err != nil {
		return err
	}
	// the account bank's tables (accountbank.go), read only with world.account_bank
	if _, err := db.Exec(accountBankSchema); err != nil {
		return err
	}
	// the sub GMs' in-game moves (subgm.go), apart from the GM panel's tables
	if _, err := db.Exec(SubGMMovesSchema); err != nil {
		return err
	}
	if err := db.seedFactions(); err != nil {
		return fmt.Errorf("factions: %w", err)
	}
	if err := db.initQuests(); err != nil {
		return fmt.Errorf("quests: %w", err)
	}
	if err := db.ensureSpellEffects(); err != nil { // spellbook.go: spelleffect.effects
		return err
	}
	if err := db.ensureNPCAggro(); err != nil {
		return err
	}
	if err := db.ensureNPCAggroPlace(); err != nil { // npcaggroplace.go
		return err
	}
	if err := db.ensureNPCRespawn(); err != nil { // npcrespawn.go
		return err
	}
	if err := db.ensureNPCPets(); err != nil { // npcpets.go: the pets creatures summon
		return err
	}
	if err := db.ensureRaidBossList(); err != nil { // raidbosslist.go: #raidboss's bosses
		return err
	}
	if err := db.ensureWeather(); err != nil { // weather.go: the regional weather's three tables
		return err
	}
	if err := db.ensureNPCRare(); err != nil { // npcrare.go
		return err
	}
	if err := db.ensureNPCRareCycle(); err != nil { // npcrarecycle.go
		return err
	}
	if err := db.ensureBatCamps(); err != nil { // batcamps.go
		return err
	}
	if err := db.ensureNPCTime(); err != nil { // npctime.go
		return err
	}
	if err := db.ensureCharRez(); err != nil { // resurrect.go
		return err
	}
	if err := db.ensureRaceArmorBody(); err != nil { // racearmorbody.go
		return err
	}
	if err := db.ensureNPCUndead(); err != nil {
		return err
	}
	if err := db.ensureNPCNoArea(); err != nil { // npcnoarea.go
		return err
	}
	if err := db.ensureNPCSwing(); err != nil { // npcswing.go
		return err
	}
	if err := db.ensureNPCCharm(); err != nil { // npccharm.go
		return err
	}
	if err := db.ensureNPCSocial(); err != nil {
		return err
	}
	if err := db.ensureContent(); err != nil { // content.go
		return err
	}
	if err := db.ensureNPCSpawnOnly(); err != nil { // npcspawnonly.go
		return err
	}
	if err := db.ensureNPCStands(); err != nil { // npcstands.go
		return err
	}
	if err := db.ensureNPCTalkReach(); err != nil { // npctalkreach.go
		return err
	}
	if err := db.ensureNPCLevelRange(); err != nil { // npclevelrange.go
		return err
	}
	if err := db.ensureSeasons(); err != nil { // seasons.go
		return err
	}
	if err := db.ensureSnowBoss(); err != nil { // snowboss.go
		return err
	}
	if err := db.ensureDecorLights(); err != nil { // decorlights.go
		return err
	}
	if err := db.ensureNewYear(); err != nil { // newyear.go
		return err
	}
	if err := db.ensureNPCTours(); err != nil { // npctours.go
		return err
	}
	if err := db.ensureSeasonRewards(); err != nil { // seasonrewards.go
		return err
	}
	if err := db.ensureNPCDyes(); err != nil { // npcdyes.go
		return err
	}
	if err := db.ensureNPCOverseer(); err != nil { // npcoverseer.go
		return err
	}
	if err := db.ensureQuestWalls(); err != nil { // questwalls.go (after npcaggro)
		return err
	}
	if err := db.ensureItemFactions(); err != nil { // itemfactions.go
		return err
	}
	if err := db.ensureNPCTint(); err != nil { // npctint.go
		return err
	}
	if err := db.ensureItemAura(); err != nil { // itemaura.go
		return err
	}
	if err := db.ensureItemOwner(); err != nil { // itemowner.go
		return err
	}
	if err := db.ensureCharAura(); err != nil { // charaura.go
		return err
	}
	if err := db.ensureInstanceAura(); err != nil { // instanceaura.go
		return err
	}
	if err := db.ensureEconomy(); err != nil { // economy.go
		return err
	}
	if err := db.ensurePotionCooldowns(); err != nil { // potioncooldown.go
		return err
	}
	if err := db.ensureCharLockouts(); err != nil { // lockouts.go
		return err
	}
	if err := db.ensureSpellRecastGroup(); err != nil { // recastgroup.go
		return err
	}
	if err := db.ensureItemEffects(); err != nil {
		return err
	}
	if err := db.ensureSpellFXSuggestions(); err != nil {
		return err
	}
	if err := db.ensureMapMarks(); err != nil {
		return err
	}
	if err := db.ensureNPCMove(); err != nil {
		return err
	}
	if err := db.ensureNPCWander(); err != nil { // npcwander.go
		return err
	}
	if err := db.ensureNPCTitle(); err != nil { // npctitle.go
		return err
	}
	if err := db.ensureBalance(); err != nil {
		return err
	}
	if err := db.ensureLootTables(); err != nil {
		return err
	}
	if err := db.ensureCMCatalog(); err != nil {
		return err
	}
	if _, err := db.Exec(LegacyFormsSchema); err != nil { // a mastery's older form of an ability (legacyforms.go)
		return fmt.Errorf("legacyforms: %w", err)
	}
	if _, err := db.Exec(ImportedSchema); err != nil { // imported gear's copies (imported.go)
		return fmt.Errorf("itemimported: %w", err)
	}
	if _, err := db.Exec(AscendedSchema); err != nil { // the tuned bosses' Ascended gear (ascended.go)
		return fmt.Errorf("itemascended: %w", err)
	}
	if err := db.ensureSpellArea(); err != nil {
		return err
	}
	if err := db.ensureFoodEffect(); err != nil {
		return err
	}
	if err := db.ensureSpellGates(); err != nil { // spellgates.go
		return err
	}
	if err := db.ensureOrbs(); err != nil { // orbs.go
		return err
	}
	if err := db.ensureHazards(); err != nil { // hazards.go
		return err
	}
	if err := db.ensureNoRoam(); err != nil { // noroam.go
		return err
	}
	if err := db.ensureRoads(); err != nil { // roads.go
		return err
	}
	if err := db.ensureFishCatch(); err != nil { // fishing.go
		return err
	}
	if err := db.ensureDuelStakes(); err != nil { // duel.go: a duel's wager held
		return err
	}
	if err := db.ensureGMTriggers(); err != nil { // gmtriggers.go
		return err
	}
	if err := db.ensureTriggerCooldowns(); err != nil { // triggercooldowns.go
		return err
	}
	if err := db.ensureWorkBoard(); err != nil { // workboard.go
		return err
	}
	if err := db.ensurePetitions(); err != nil { // petitions.go
		return err
	}
	if err := db.ensurePetitionAdopted(); err != nil { // ideaboard.go: the features petitions asked for that were adopted
		return err
	}
	if err := db.ensureMemoryBoard(); err != nil { // memoryboard.go: who the players were on other servers
		return err
	}
	if err := db.ensureTransfers(); err != nil { // transfers.go
		return err
	}
	if err := db.ensureStartItems(); err != nil { // startitems.go
		return err
	}
	if err := db.ensureNPCDialog(); err != nil { // npcdialog.go
		return err
	}
	if err := db.ensureNPCTalk(); err != nil { // npctalk.go: NPC talk trees (work board 883)
		return err
	}
	if err := db.ensureCrapsTables(); err != nil { // crapstables.go: the craps tables NPCs run
		return err
	}
	if err := db.ensurePokerTables(); err != nil { // pokertables.go: the poker tables NPCs run
		return err
	}
	if err := db.ensureDiceTables(); err != nil { // dicetables.go: the games of dice NPCs run
		return err
	}
	if err := db.ensureChess(); err != nil { // chess.go: the chess tables, their games and ratings
		return err
	}
	if err := db.ensureSignText(); err != nil { // signtext.go
		return err
	}
	if err := db.ensureLoreBooks(); err != nil { // lorebooks.go: the librarians' lore books (petition 3831)
		return err
	}
	if err := db.ensureQuestNotYet(); err != nil { // questnotyet.go
		return err
	}
	if err := db.ensureQuestMarks(); err != nil { // questmarks.go
		return err
	}
	if err := db.ensureCraft(); err != nil { // craft.go
		return err
	}
	if err := db.ensureNoRentVanish(); err != nil { // norent.go
		return err
	}
	if err := db.ensureIcetombRelics(); err != nil {
		return err
	}
	if err := db.ensureCharPlayed(); err != nil { // charplayed.go
		return err
	}
	if err := db.ensureWikiCodes(); err != nil { // wikicodes.go
		return err
	}
	if err := db.ensureChatFilter(); err != nil { // chatfilter.go
		return err
	}
	if err := db.ensureClassTemplates(); err != nil { // classtemplates.go
		return err
	}
	if err := db.ensurePetTemplates(); err != nil { // pettemplates.go
		return err
	}
	if err := db.ensurePetStats(); err != nil { // petstats.go: the workbook's pets
		return err
	}
	if err := db.ensureAuction(); err != nil { // auction.go
		return err
	}
	if err := db.ensureRaceSize(); err != nil { // racesize.go
		return err
	}
	if err := db.ensureFXLand(); err != nil { // fxland.go: when an animated art's hit lands
		return err
	}
	if err := db.ensureRaceDefs(); err != nil { // racedefs.go: the races the game does not have
		return err
	}
	if err := db.ensureClassDefs(); err != nil { // classdefs.go: the classes the game does not have
		return err
	}
	if err := db.ensureTotems(); err != nil { // totems.go: the Totemcaller's totems
		return err
	}
	if err := db.ensureCharDyes(); err != nil { // chardyes.go
		return err
	}
	if err := db.ensurePetDyes(); err != nil { // petdyes.go: the Pet Groomer's dyes
		return err
	}
	if err := db.ensurePetNames(); err != nil { // petnames.go: names players give their pets, renames asked
		return err
	}
	if err := db.ensureCharHiddenLooks(); err != nil { // charhiddenlooks.go: worn looks a character hides
		return err
	}
	if err := db.ensureCharLook(); err != nil { // charlook.go: a custom race's look as chosen
		return err
	}
	if err := db.ensureCharWelcome(); err != nil { // welcome.go: the welcome guide's box, a character's day and never
		return err
	}
	if err := db.ensurePlaces(); err != nil { // places.go: spheres known by their place, place texts
		return err
	}
	if err := db.ensureCityIntro(); err != nil { // cityintro.go: a new character's first-login welcome, its merchant question
		return err
	}
	if err := db.ensureHeirlooms(); err != nil { // heirlooms.go: test gear that follows its wearer
		return err
	}
	if err := db.ensureCharCoaches(); err != nil { // charcoaches.go: the stables' ledgers
		return err
	}
	if err := db.ensureRehab(); err != nil { // rehab.go: the rehabilitators' settings and resets
		return err
	}
	if err := db.ensureCharVampire(); err != nil { // vampire.go: who the sun burns
		return err
	}
	if err := db.ensureCharSafeMode(); err != nil { // safemode.go: who /testinvis keeps out of the creatures' sight
		return err
	}
	if err := db.ensureCharHideGMTag(); err != nil { // charhidegmtag.go: GMs who hid their [GM] tag, /hide gmtag
		return err
	}
	if err := db.ensureChatMutes(); err != nil { // chatmutes.go: a GM's chat mutes by the hour, per account
		return err
	}
	if err := db.ensureSuspensions(); err != nil { // suspensions.go: a GM's timed suspensions, per account
		return err
	}
	if err := db.ensureCharGMNoAggro(); err != nil { // chargmnoaggro.go: GMs no creature attacks on sight, Safe Mode / #aggro off
		return err
	}
	if err := db.ensureCharHideMercs(); err != nil { // charhidemercs.go: who hid other players' mercenaries, /hide mercs
		return err
	}
	if err := db.ensureCharMercLoot(); err != nil { // charmercloot.go: who has their mercs loot for them, /merc loot
		return err
	}
	if err := db.ensureSpellOwners(); err != nil { // spellowners.go: a GM-only spell's owner accounts
		return err
	}
	if err := db.ensureCharPrefarm(); err != nil { // charprefarm.go: who has /prefarm off (no quest items dropped ahead)
		return err
	}
	if err := db.ensureNewYearPops(); err != nil { // newyearpops.go: the New Year's poppers
		return err
	}
	if err := db.ensureCharChannelsClosed(); err != nil { // charlfgclosed.go: who closed LFG or Zone, /l off and /zone off
		return err
	}
	if err := db.ensureMercs(); err != nil { // mercs.go: the mercenaries hired and the familiars
		return err
	}
	if err := db.ensureItemSpells(); err != nil { // itemspell.go: items whose Use casts a spell (the Valkanith runes)
		return err
	}
	if err := db.ensureNPCHeld(); err != nil { // helddrops.go: the record a creature of a name drops of what it holds
		return err
	}
	if err := db.ensureItemSpeed(); err != nil { // itemspeed.go: a worn item's own run speed
		return err
	}
	if err := db.ensureLootDropTriggers(); err != nil { // lootdroptrigger.go: an item a corpse rolls fires a trigger (Vallon Zek's rune)
		return err
	}
	if err := db.ensureNPCCoins(); err != nil { // npccoins.go: a named creature's corpse tunar (work board 658)
		return err
	}
	if err := db.ensureMerchantPrices(); err != nil { // merchantprice.go: a merchant's own price for an item (work board 880)
		return err
	}
	if err := db.ensureGemSetting(); err != nil { // gemsetting.go: Hogarth's Gems of Khalimet in the Khal weapons
		return err
	}
	if err := db.ensureGroupInvites(); err != nil { // groupinvites.go: "Allow anyone in my group to invite"
		return err
	}
	if err := db.ensureSocial(); err != nil { // social.go: the buddy and ignore lists
		return err
	}
	if err := db.ensureHomes(); err != nil { // homes.go: the players' homes
		return err
	}
	if err := db.ensureCharBuyBack(); err != nil { // buyback.go: what merchants sell back
		return err
	}
	if err := db.ensureCharRecord(); err != nil { // combatrecord.go: each character's PvP and duels
		return err
	}
	if err := db.ensureCharBestiary(); err != nil { // bestiary.go: the creatures each character has met
		return err
	}
	if err := db.ensureCharInfection(); err != nil { // wereinfection.go: a character's were infection (work 1463)
		return err
	}
	if err := db.ensureCamps(); err != nil { // gmcamps.go: a GM's marks and camps from the game
		return err
	}
	if err := db.ensureCampfix(); err != nil { // campfix.go: the players' camp reports
		return err
	}
	if err := db.ensureTesterSuggestions(); err != nil { // testersuggest.go: the testers' suggestions, for the GMs' review
		return err
	}
	if err := db.ensureAccountOG(); err != nil { // ogaccount.go: [OG] accounts, chosen at creation
		return err
	}
	if err := db.ensurePwResets(); err != nil { // pwresets.go: forgotten passwords, a GM's to reset
		return err
	}
	if err := db.ensurePlayerTermsRenewals(); err != nil { // playerterms.go: accepted once more after a temporary password
		return err
	}
	if err := db.ensureEmailVerify(); err != nil { // emailverify.go: the accounts' e-mail, verified and reset links
		return err
	}
	if err := ensureLoginTokens(db.DB); err != nil { // logintokens.go: what signs a client in after an HTTPS login
		return err
	}
	if err := db.ensureLoginLimits(); err != nil { // loginlimits.go: failed logins and GMs' unlocks, between the services
		return err
	}
	if err := db.ensureHeroes(); err != nil { // heroes.go: the Testing Heroes' stock, purchases and bonus training points
		return err
	}
	if err := db.ensureGMPortals(); err != nil { // gmportals.go: a GM's portals, /markportal
		return err
	}
	if err := db.ensureTokenShop(); err != nil { // tokenshop.go: shops paid in an item (the Toy Shoppe), item outfits
		return err
	}
	if err := db.ensureLoginAnnounce(); err != nil { // loginannounce.go: the GMs' announcement at login
		return err
	}
	if err := db.ensureHardcore(); err != nil { // hardcore.go: [HC] Hardcore characters and their falls
		return err
	}
	if err := db.ensureCharPlayTime(time.Now()); err != nil { // charplaytime.go: after hc_played, which it starts from
		return err
	}
	if err := db.ensureCharSlots(); err != nil { // charslots.go
		return err
	}
	if err := db.ensureBoxing(); err != nil { // boxing.go
		return err
	}
	if err := db.ensureDropRules(); err != nil { // droprules.go
		return err
	}
	if err := db.ensureAutomationExempt(); err != nil { // automationexempt.go
		return err
	}
	if err := db.ensureAFKXP(); err != nil { // afkxp.go
		return err
	}
	if err := db.ensureRaidStages(); err != nil { // raidstages.go
		return err
	}
	if err := db.ensureNPCHidden(); err != nil { // npchidden.go: the rows a GM's /delete hid (the owner, 2026-11-28)
		return err
	}
	if err := db.ensureSurname(); err != nil { // surname.go: a character's surname (Live petition 5648)
		return err
	}
	if err := db.ensureCharOG(); err != nil { // ogchar.go: [OG] characters, chosen when new
		return err
	}
	if err := db.ensureMail(); err != nil { // mail.go: the tell-grams and what they carry
		return err
	}
	if err := db.ensureMarks(); err != nil { // marks.go: Heirloom Marks, Hot zones, Heirloom Rank, Relive (work 1927)
		return err
	}
	if err := db.ensureAccountSettings(); err != nil { // accountsettings.go: the sets of a client's options an account keeps
		return err
	}

	log.Printf("SQLite schema initialized")
	return nil
}

// Close closes the database connection.
func (db *SQLiteDB) Close() error {
	db.closeReader()
	db.ckpt.close()
	if db.DB != nil {
		return db.DB.Close()
	}
	return nil
}

// SQLiteCharacterStore handles character persistence with SQLite.
type SQLiteCharacterStore struct {
	db *SQLiteDB

	// newRules is what CreateNew gives a new character (newchar.go)
	rulesMu  sync.RWMutex
	newRules NewCharacterRules
}

// NewSQLiteCharacterStore creates a new character store.
func NewSQLiteCharacterStore(db *SQLiteDB) *SQLiteCharacterStore {
	return &SQLiteCharacterStore{db: db}
}

// DB exposes the underlying handle so callers can build sibling stores off the
// same connection without threading another argument through their constructors.
func (s *SQLiteCharacterStore) DB() *SQLiteDB { return s.db }

// CharacterRecord represents a character in the database.
// Fields match C# characters table exactly.
type CharacterRecord struct {
	CharName        string
	AccountID       int
	ServerID        uint32 // PRIMARY KEY AUTOINCREMENT
	ModelID         int64  // bigint in C#
	TClass          int
	Race            int
	HumType         int
	Level           int
	HairColor       int
	HairLength      int
	HairStyle       int
	FaceOption      int
	Sex             int
	TotalXP         int
	Debt            int
	Breath          int
	Tunar           int
	BankTunar       int
	UnusedTP        int
	TotalTP         int
	Speed           float32
	World           int
	X, Y, Z         float32
	Facing          float32
	Unknown         float32
	TPStrength      int
	TPStamina       int
	TPAgility       int
	TPDexterity     int
	TPWisdom        int
	TPIntel         int
	TPCharisma      int
	CurrentHP       int
	CurrentPower    int
	Unk42_1         int
	AC              int
	Unk42_2         int
	Unk42_3         int
	Unk42_4         int
	Unk42_5         int
	Unk42_6         int
	Unk42_7         int
	Unk42_8         int
	PoisonR         int
	DiseaseR        int
	FireR           int
	ColdR           int
	LightningR      int
	ArcaneR         int
	Fishing         int
	Unk42_9         int
	Unk42_10        int
	Unk42_11        int
	PlayerFlags     string
	CompletedQuests string
	ActiveQuests    string

	// OwnBankTunar is the row's own bankTunar column: with the account bank
	// BankTunar is the account's (database/accountbank.go) and this is read
	// by nothing now (entity.StartingTunar's never-held test, removed 2026-11-18)
	OwnBankTunar int
}

// charColumns is the list of character columns for SELECT queries.
const charColumns = `charName, accountid, serverid, modelid, tclass, race, humType, level,
	haircolor, hairlength, hairstyle, faceoption, sex,
	totalXP, debt, breath, tunar, bankTunar, unusedTP, totalTP,
	Speed, world, x, y, z, facing, unknown,
	tpstrength, tpstamina, tpagility, tpdexterity, tpwisdom, tpintel, tpcharisma,
	currentHP, currentPower,
	unk42_1, ac, unk42_2, unk42_3, unk42_4, unk42_5, unk42_6, unk42_7, unk42_8,
	poisonr, diseaser, firer, coldr, lightningr, arcaner,
	fishing, unk42_9, unk42_10, unk42_11,
	player_flags, completed_quests, active_quests`

// Create creates a new character. ServerID is auto-assigned by the database.
func (s *SQLiteCharacterStore) Create(c *CharacterRecord) error {
	result, err := s.db.Exec(`
		INSERT INTO characters (
			charName, accountid, modelid, tclass, race, humType, level,
			haircolor, hairlength, hairstyle, faceoption, sex,
			totalXP, debt, breath, tunar, bankTunar, unusedTP, totalTP,
			Speed, world, x, y, z, facing, unknown,
			tpstrength, tpstamina, tpagility, tpdexterity, tpwisdom, tpintel, tpcharisma,
			currentHP, currentPower,
			unk42_1, ac, unk42_2, unk42_3, unk42_4, unk42_5, unk42_6, unk42_7, unk42_8,
			poisonr, diseaser, firer, coldr, lightningr, arcaner,
			fishing, unk42_9, unk42_10, unk42_11,
			player_flags, completed_quests, active_quests
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		c.CharName, c.AccountID, c.ModelID, c.TClass, c.Race, c.HumType, c.Level,
		c.HairColor, c.HairLength, c.HairStyle, c.FaceOption, c.Sex,
		c.TotalXP, c.Debt, c.Breath, c.Tunar, c.BankTunar, c.UnusedTP, c.TotalTP,
		c.Speed, c.World, c.X, c.Y, c.Z, c.Facing, c.Unknown,
		c.TPStrength, c.TPStamina, c.TPAgility, c.TPDexterity, c.TPWisdom, c.TPIntel, c.TPCharisma,
		c.CurrentHP, c.CurrentPower,
		c.Unk42_1, c.AC, c.Unk42_2, c.Unk42_3, c.Unk42_4, c.Unk42_5, c.Unk42_6, c.Unk42_7, c.Unk42_8,
		c.PoisonR, c.DiseaseR, c.FireR, c.ColdR, c.LightningR, c.ArcaneR,
		c.Fishing, c.Unk42_9, c.Unk42_10, c.Unk42_11,
		c.PlayerFlags, c.CompletedQuests, c.ActiveQuests,
	)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return ErrCharacterExists
		}
		return err
	}

	// ServerID is auto-assigned by AUTOINCREMENT
	id, err := result.LastInsertId()
	if err != nil {
		return err
	}
	c.ServerID = uint32(id)

	return nil
}

// GetByServerID retrieves a character by serverid (the PRIMARY KEY, sent by the client).
func (s *SQLiteCharacterStore) GetByServerID(serverID uint32) (*CharacterRecord, error) {
	row := s.db.QueryRow(`SELECT `+charColumns+` FROM characters WHERE serverid = ?`, serverID)
	c, err := s.scanCharacter(row)
	s.fixBankTunar(c) // the account's, with the account bank (accountbank.go)
	return c, err
}

// GetByName retrieves a character by name (case-insensitive).
func (s *SQLiteCharacterStore) GetByName(name string) (*CharacterRecord, error) {
	row := s.db.QueryRow(`SELECT `+charColumns+` FROM characters WHERE LOWER(charName) = LOWER(?)`, name)
	c, err := s.scanCharacter(row)
	s.fixBankTunar(c) // the account's, with the account bank (accountbank.go)
	return c, err
}

// GetByAccountID retrieves all characters for an account.
func (s *SQLiteCharacterStore) GetByAccountID(accountID int) ([]*CharacterRecord, error) {
	rows, err := s.db.Query(`SELECT `+charColumns+` FROM characters WHERE accountid = ? ORDER BY serverid`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var chars []*CharacterRecord
	for rows.Next() {
		c, err := s.scanCharacterRows(rows)
		if err != nil {
			return nil, err
		}
		chars = append(chars, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	s.fixBankTunar(chars...) // the account's, with the account bank (accountbank.go)
	return chars, nil
}

// GetAll retrieves all characters.
func (s *SQLiteCharacterStore) GetAll() ([]*CharacterRecord, error) {
	rows, err := s.db.Query(`SELECT ` + charColumns + ` FROM characters ORDER BY serverid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var chars []*CharacterRecord
	for rows.Next() {
		c, err := s.scanCharacterRows(rows)
		if err != nil {
			return nil, err
		}
		chars = append(chars, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	s.fixBankTunar(chars...) // the account's, with the account bank (accountbank.go)
	return chars, nil
}

// NameExists checks if a character name exists (case-insensitive).
func (s *SQLiteCharacterStore) NameExists(name string) (bool, error) {
	var count int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM characters WHERE LOWER(charName) = LOWER(?)`, name).Scan(&count)
	return count > 0, err
}

// Update updates a character: everything of the row but its tunar. Every
// caller reads the row, changes its place, level or training and writes it
// back; the purse and the bank are kept as they move (InventoryStore.SetPurse
// and SetTunar, the auction house's transactions), and writing them back from
// a row read before an auction paid into the bank lost the payment (a
// settlement between a logout's read and its write).
func (s *SQLiteCharacterStore) Update(c *CharacterRecord) error {
	_, err := s.db.Exec(`
		UPDATE characters SET
			level = ?, x = ?, y = ?, z = ?, facing = ?, world = ?, Speed = ?,
			currentHP = ?, currentPower = ?,
			tpstrength = ?, tpstamina = ?, tpagility = ?, tpdexterity = ?,
			tpwisdom = ?, tpintel = ?, tpcharisma = ?,
			totalXP = ?, debt = ?, unusedTP = ?, totalTP = ?,
			ac = ?, poisonr = ?, diseaser = ?, firer = ?, coldr = ?, lightningr = ?, arcaner = ?,
			fishing = ?, player_flags = ?, completed_quests = ?, active_quests = ?
		WHERE serverid = ?
	`,
		c.Level, c.X, c.Y, c.Z, c.Facing, c.World, c.Speed,
		c.CurrentHP, c.CurrentPower,
		c.TPStrength, c.TPStamina, c.TPAgility, c.TPDexterity,
		c.TPWisdom, c.TPIntel, c.TPCharisma,
		c.TotalXP, c.Debt, c.UnusedTP, c.TotalTP,
		c.AC, c.PoisonR, c.DiseaseR, c.FireR, c.ColdR, c.LightningR, c.ArcaneR,
		c.Fishing, c.PlayerFlags, c.CompletedQuests, c.ActiveQuests,
		c.ServerID,
	)
	return err
}

// SetLook stores a character's face and hair, and nothing else of the row:
// what character select's Customize Character hands the server with the
// character it plays (0x002A, handlers/character.go keepSelectedLook).
func (s *SQLiteCharacterStore) SetLook(serverID uint32, face, hairStyle, hairLength, hairColor int) error {
	res, err := s.db.Exec(`UPDATE characters SET faceoption = ?, hairstyle = ?, hairlength = ?, haircolor = ? WHERE serverid = ?`,
		face, hairStyle, hairLength, hairColor, serverID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n != 1 {
		return ErrCharacterNotFound
	}
	return nil
}

// SetProgress stores a character's level and its kept total experience
// (totalXP: entity.TotalXP), and nothing else of the row: what a GM's level
// change writes at once, without the place the logout save keeps.
func (s *SQLiteCharacterStore) SetProgress(serverID uint32, level, totalXP int) error {
	res, err := s.db.Exec(`UPDATE characters SET level = ?, totalXP = ? WHERE serverid = ?`, level, totalXP, serverID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n != 1 {
		return ErrCharacterNotFound
	}
	return nil
}

// SaveProgress stores a character's level, total experience and experience
// debt while it plays (entity/progresssave.go), and nothing else of the row
// (the place stays the logout's).
func (s *SQLiteCharacterStore) SaveProgress(serverID uint32, level, totalXP, debt int) error {
	res, err := s.db.Exec(`UPDATE characters SET level = ?, totalXP = ?, debt = ? WHERE serverid = ?`,
		level, totalXP, debt, serverID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n != 1 {
		return ErrCharacterNotFound
	}
	return nil
}

// SetTrainingPoints stores a character's unspent training points and every
// one it has been given (entity/training.go), and nothing else of the row.
func (s *SQLiteCharacterStore) SetTrainingPoints(serverID uint32, unused, total int) error {
	res, err := s.db.Exec(`UPDATE characters SET unusedTP = ?, totalTP = ? WHERE serverid = ?`, unused, total, serverID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n != 1 {
		return ErrCharacterNotFound
	}
	return nil
}

// Delete deletes a character by serverid.
func (s *SQLiteCharacterStore) Delete(serverID uint32) error {
	// with the account bank its bank rows stay the account's (accountbank.go)
	if err := keepBankRowsTx(s.db, serverID, time.Now().Unix()); err != nil {
		return err
	}
	// a fallen Hardcore character the memorial lists stays on it (hcmemorial.go)
	if err := s.db.keepFallen(serverID); err != nil {
		return err
	}
	result, err := s.db.Exec(`DELETE FROM characters WHERE serverid = ?`, serverID)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return ErrCharacterNotFound
	}
	// its bind point and the ledgers it signed with it: a server id made
	// again must not inherit them
	if _, err := s.db.Exec(`DELETE FROM charbind WHERE serverid = ?`, serverID); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM charcoaches WHERE serverid = ?`, serverID); err != nil {
		return err
	}
	// and its chess rating (chess.go)
	if _, err := s.db.Exec(`DELETE FROM chessratings WHERE serverid = ?`, serverID); err != nil {
		return err
	}
	// and the hit points it left with (vitals.go)
	if _, err := s.db.Exec(`DELETE FROM charvitals WHERE serverid = ?`, serverID); err != nil {
		return err
	}
	// and when it last left the world (norent.go)
	if _, err := s.db.Exec(`DELETE FROM charlogout WHERE serverid = ?`, serverID); err != nil {
		return err
	}
	// and when it last entered it (charplayed.go)
	if _, err := s.db.Exec(`DELETE FROM charplayed WHERE serverid = ?`, serverID); err != nil {
		return err
	}
	// and its time played (charplaytime.go)
	if _, err := s.db.Exec(`DELETE FROM charplaytime WHERE serverid = ?`, serverID); err != nil {
		return err
	}
	// and its welcome guide's day and never (welcome.go)
	if _, err := s.db.Exec(`DELETE FROM charwelcome WHERE serverid = ?`, serverID); err != nil {
		return err
	}
	// and its resets counted and its templates (rehab.go, rehabtemplates.go)
	if err := s.db.deleteCharResets(serverID); err != nil {
		return err
	}
	if err := s.db.deleteRehabTemplates(serverID); err != nil {
		return err
	}
	// nor be a vampire (vampire.go)
	if _, err := s.db.Exec(`DELETE FROM charvampire WHERE serverid = ?`, serverID); err != nil {
		return err
	}
	// nor the slots it bought (charslots.go)
	if _, err := s.db.Exec(`DELETE FROM charslots WHERE serverid = ?`, serverID); err != nil {
		return err
	}
	// nor have a mercenary hired (mercs.go)
	if err := s.db.DeleteMercs(serverID); err != nil {
		return err
	}
	// nor its "Allow anyone in my group to invite" (groupinvites.go)
	if _, err := s.db.Exec(`DELETE FROM chargroupinvites WHERE serverid = ?`, serverID); err != nil {
		return err
	}
	// nor its buddy and ignore lists, nor a place on others' (social.go)
	if err := s.db.deleteSocial(serverID); err != nil {
		return err
	}
	// and have nothing to buy back (buyback.go)
	if _, err := s.db.Exec(`DELETE FROM charbuyback WHERE serverid = ?`, serverID); err != nil {
		return err
	}
	// and its combat record (combatrecord.go)
	if err := s.db.deleteCharRecord(serverID); err != nil {
		return err
	}
	// and its Heirloom Marks and Relive (marks.go)
	if err := s.db.deleteCharMarks(serverID); err != nil {
		return err
	}
	// and the look it chose (charlook.go)
	if _, err := s.db.Exec(`DELETE FROM charlook WHERE serverid = ?`, serverID); err != nil {
		return err
	}
	// and the training points an item gave it (heroes.go)
	if _, err := s.db.Exec(`DELETE FROM charbonustp WHERE serverid = ?`, serverID); err != nil {
		return err
	}
	// and its place in a guild (guilds.go)
	if _, err := s.db.Exec(`DELETE FROM guild_members WHERE player_id = ?`, serverID); err != nil {
		return err
	}
	// and the bet it left on a craps table (crapstables.go)
	if _, err := s.db.Exec(`DELETE FROM crapsrounds WHERE serverid = ?`, serverID); err != nil {
		return err
	}
	// and its abilities' lockouts (lockouts.go)
	if _, err := s.db.Exec(`DELETE FROM charlockouts WHERE serverid = ?`, serverID); err != nil {
		return err
	}
	// and its tradeskills and recipe book (craft.go), for the same reason
	return s.db.deleteCharCraft(serverID)
}

// Count returns the total number of characters.
func (s *SQLiteCharacterStore) Count() (int, error) {
	var count int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM characters`).Scan(&count)
	return count, err
}

func (s *SQLiteCharacterStore) CountByAccount(accountID uint32) (int, error) {
	var count int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM characters WHERE accountid = ?`, accountID).Scan(&count)
	return count, err
}

// scanCharacter scans a single row into a CharacterRecord.
func (s *SQLiteCharacterStore) scanCharacter(row *sql.Row) (*CharacterRecord, error) {
	var c CharacterRecord
	err := row.Scan(
		&c.CharName, &c.AccountID, &c.ServerID, &c.ModelID, &c.TClass, &c.Race, &c.HumType, &c.Level,
		&c.HairColor, &c.HairLength, &c.HairStyle, &c.FaceOption, &c.Sex,
		&c.TotalXP, &c.Debt, &c.Breath, &c.Tunar, &c.BankTunar, &c.UnusedTP, &c.TotalTP,
		&c.Speed, &c.World, &c.X, &c.Y, &c.Z, &c.Facing, &c.Unknown,
		&c.TPStrength, &c.TPStamina, &c.TPAgility, &c.TPDexterity, &c.TPWisdom, &c.TPIntel, &c.TPCharisma,
		&c.CurrentHP, &c.CurrentPower,
		&c.Unk42_1, &c.AC, &c.Unk42_2, &c.Unk42_3, &c.Unk42_4, &c.Unk42_5, &c.Unk42_6, &c.Unk42_7, &c.Unk42_8,
		&c.PoisonR, &c.DiseaseR, &c.FireR, &c.ColdR, &c.LightningR, &c.ArcaneR,
		&c.Fishing, &c.Unk42_9, &c.Unk42_10, &c.Unk42_11,
		&c.PlayerFlags, &c.CompletedQuests, &c.ActiveQuests,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrCharacterNotFound
		}
		return nil, err
	}
	return &c, nil
}

// scanCharacterRows scans a rows result into a CharacterRecord.
func (s *SQLiteCharacterStore) scanCharacterRows(rows *sql.Rows) (*CharacterRecord, error) {
	var c CharacterRecord
	err := rows.Scan(
		&c.CharName, &c.AccountID, &c.ServerID, &c.ModelID, &c.TClass, &c.Race, &c.HumType, &c.Level,
		&c.HairColor, &c.HairLength, &c.HairStyle, &c.FaceOption, &c.Sex,
		&c.TotalXP, &c.Debt, &c.Breath, &c.Tunar, &c.BankTunar, &c.UnusedTP, &c.TotalTP,
		&c.Speed, &c.World, &c.X, &c.Y, &c.Z, &c.Facing, &c.Unknown,
		&c.TPStrength, &c.TPStamina, &c.TPAgility, &c.TPDexterity, &c.TPWisdom, &c.TPIntel, &c.TPCharisma,
		&c.CurrentHP, &c.CurrentPower,
		&c.Unk42_1, &c.AC, &c.Unk42_2, &c.Unk42_3, &c.Unk42_4, &c.Unk42_5, &c.Unk42_6, &c.Unk42_7, &c.Unk42_8,
		&c.PoisonR, &c.DiseaseR, &c.FireR, &c.ColdR, &c.LightningR, &c.ArcaneR,
		&c.Fishing, &c.Unk42_9, &c.Unk42_10, &c.Unk42_11,
		&c.PlayerFlags, &c.CompletedQuests, &c.ActiveQuests,
	)
	return &c, err
}

// AccountRecord represents an account in the database.
// Matches C# accountinfo table.
type AccountRecord struct {
	ID           int
	Username     string
	PasswordHash string
	Email        string
	CreatedAt    time.Time
	LastLogin    time.Time
	Banned       bool
	BanReason    string
	Activated    bool
	AccessLevel  int
}

// SQLiteAccountStore handles account persistence with SQLite.
type SQLiteAccountStore struct {
	db *SQLiteDB
	// staff, when set (SetStaffAccounts), are the accounts whose GM level
	// counts here; every other reads as a player's
	staff map[int]bool
}

// SetStaffAccounts limits GM levels on this server to ids (auth.staff_accounts),
// for a server whose accounts and their levels are another's: every other
// account reads as a player. None: every account keeps its level. Set before
// serving.
func (s *SQLiteAccountStore) SetStaffAccounts(ids []int) {
	s.staff = nil
	if len(ids) == 0 {
		return
	}
	s.staff = make(map[int]bool, len(ids))
	for _, id := range ids {
		s.staff[id] = true
	}
}

// level is an account's GM level as this server counts it.
func (s *SQLiteAccountStore) level(accountID, stored int) int {
	if s.staff != nil && !s.staff[accountID] {
		return 0
	}
	return stored
}

// NewSQLiteAccountStore creates a new account store.
func NewSQLiteAccountStore(db *SQLiteDB) *SQLiteAccountStore {
	return &SQLiteAccountStore{db: db}
}

// GetByUsername retrieves an account by username (case-insensitive), the
// whitespace around it forgiven (Heirloom petition 2830, 2026-11-24: a phone
// keyboard's trailing space made a second account at the login's
// auto-register). Account names never carry surrounding whitespace now
// (Create trims), but six made before do, so:
//   - a name typed with whitespace around it is the trimmed name's account
//     when there is one (the name the player meant; after a merge the spaced
//     twin is left empty), else the exact name's (an old spaced account);
//   - a name typed without is its own account, else the one older account
//     whose name is it with whitespace around (the oldest if several).
//
// Every login (Station's, the UDP handshake's re-check, the website's) and
// every "is it taken" check of account creation reads through here, so a
// name and its spaced twin are one name everywhere.
func (s *SQLiteAccountStore) GetByUsername(username string) (*AccountRecord, error) {
	trimmed := strings.TrimSpace(username)
	if trimmed == "" {
		return nil, ErrAccountNotFound
	}
	if trimmed != username {
		a, err := s.getByExactUsername(trimmed)
		if !errors.Is(err, ErrAccountNotFound) {
			return a, err
		}
		return s.getByExactUsername(username)
	}
	a, err := s.getByExactUsername(username)
	if !errors.Is(err, ErrAccountNotFound) {
		return a, err
	}
	var spaced string
	err = s.db.QueryRow(`SELECT username FROM accountinfo
		WHERE LOWER(TRIM(username, ' '||char(9)||char(10)||char(13))) = LOWER(?) AND username <> TRIM(username, ' '||char(9)||char(10)||char(13))
		ORDER BY accountid LIMIT 1`, trimmed).Scan(&spaced)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAccountNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.getByExactUsername(spaced)
}

// getByExactUsername is the account whose name is username, case aside.
func (s *SQLiteAccountStore) getByExactUsername(username string) (*AccountRecord, error) {
	// acctstatus carries account state in one column: > 0 active, 0 inactive,
	// < 0 banned. There is no separate ban column.
	//
	// This previously selected acctstatus straight into Banned while ALSO
	// deriving Activated from it, so every account Create makes -- which inserts
	// acctstatus = 1 -- read back as both activated and banned. Nothing checked
	// Banned at the time, so it stayed hidden until the login path started
	// honouring it and refused every account.
	row := s.db.QueryRow(`
		SELECT accountid, username, COALESCE(CAST(pwhash AS TEXT), ''), email, acctcreation, lastlogin,
		       CASE WHEN acctstatus < 0 THEN 1 ELSE 0 END,
		       '',
		       CASE WHEN acctstatus > 0 THEN 1 ELSE 0 END,
		       COALESCE(acctlevel, 0)
		FROM accountinfo WHERE LOWER(username) = LOWER(?)
	`, username)

	var a AccountRecord
	var lastLogin sql.NullTime
	var createdAt sql.NullTime
	var email, banReason sql.NullString
	err := row.Scan(&a.ID, &a.Username, &a.PasswordHash, &email, &createdAt, &lastLogin, &a.Banned, &banReason, &a.Activated, &a.AccessLevel)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrAccountNotFound
		}
		return nil, err
	}
	if lastLogin.Valid {
		a.LastLogin = lastLogin.Time
	}
	if createdAt.Valid {
		a.CreatedAt = createdAt.Time
	}
	if email.Valid {
		a.Email = email.String
	}
	if banReason.Valid {
		a.BanReason = banReason.String
	}
	a.AccessLevel = s.level(a.ID, a.AccessLevel)
	return &a, nil
}

// AccessLevel is the account's acctlevel: 0 a player, 1 or more a GM (the
// GM commands, handlers/devcmds.go). Read on each use, so a change in the
// database counts at once, without a new login.
func (s *SQLiteAccountStore) AccessLevel(accountID int) (int, error) {
	var level int
	err := s.db.QueryRow(`SELECT COALESCE(acctlevel, 0) FROM accountinfo WHERE accountid = ?`, accountID).Scan(&level)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrAccountNotFound
		}
		return 0, err
	}
	return s.level(accountID, level), nil
}

// Username is the account's accountinfo.username (handlers/noclip.go: who may
// /noclip). ErrAccountNotFound for none.
func (s *SQLiteAccountStore) Username(accountID int) (string, error) {
	var name string
	err := s.db.QueryRow(`SELECT username FROM accountinfo WHERE accountid = ?`, accountID).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrAccountNotFound
	}
	return name, err
}

// Create creates a new account. Password should already be hashed if needed.
// The name is kept trimmed of the whitespace around it (GetByUsername).
func (s *SQLiteAccountStore) Create(username, passwordHash string) (*AccountRecord, error) {
	return insertAccount(s.db, username, passwordHash)
}

func insertAccount(db interface {
	Exec(string, ...any) (sql.Result, error)
}, username, passwordHash string) (*AccountRecord, error) {
	username = strings.TrimSpace(username)
	if username == "" {
		return nil, errors.New("empty username")
	}
	result, err := db.Exec(`
		INSERT INTO accountinfo (username, pwhash, acctstatus, acctlevel, acctcreation)
		SELECT ?, ?, 1, 0, CURRENT_TIMESTAMP
		WHERE NOT EXISTS (SELECT 1 FROM accountinfo WHERE LOWER(username) = LOWER(?))
	`, username, passwordHash, username)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return nil, errors.New("username already exists")
		}
		return nil, err
	}

	n, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, errors.New("username already exists")
	}
	id, err := result.LastInsertId()
	if err != nil {
		return nil, err
	}

	return &AccountRecord{
		ID:        int(id),
		Username:  username,
		Activated: true,
	}, nil
}

// GetOrCreate gets an existing account or creates a new one.
func (s *SQLiteAccountStore) GetOrCreate(username, password string) (*AccountRecord, error) {
	// Try to get existing account
	account, err := s.GetByUsername(username)
	if err == nil {
		// Account exists - update last login
		s.db.Exec(`UPDATE accountinfo SET lastlogin = CURRENT_TIMESTAMP WHERE accountid = ?`, account.ID)
		return account, nil
	}
	if !errors.Is(err, ErrAccountNotFound) {
		return nil, err
	}

	// Create new account
	log.Printf("Creating new account: %s", username)
	return s.Create(username, password)
}

// UpdateLastLogin updates the last login time for an account.
func (s *SQLiteAccountStore) UpdateLastLogin(accountID int) error {
	_, err := s.db.Exec(`UPDATE accountinfo SET lastlogin = CURRENT_TIMESTAMP WHERE accountid = ?`, accountID)
	return err
}

// SetBanned bans or unbans an account. acctstatus is the single account-state
// column: negative is banned, positive is active.
func (s *SQLiteAccountStore) SetBanned(accountID int, banned bool) error {
	status := 1
	if banned {
		status = -1
	}
	_, err := s.db.Exec(`UPDATE accountinfo SET acctstatus = ? WHERE accountid = ?`, status, accountID)
	return err
}

// UpdatePasswordHash replaces the stored credential for an account. Used both
// for password changes and to upgrade a legacy plaintext password to bcrypt the
// first time its owner logs in.
func (s *SQLiteAccountStore) UpdatePasswordHash(accountID int, passwordHash string) error {
	_, err := s.db.Exec(`UPDATE accountinfo SET pwhash = ? WHERE accountid = ?`, passwordHash, accountID)
	return err
}

// CompareAndSwapPasswordHash upgrades the credential observed during sign-in.
// The comparison uses the same representation as GetByUsername for legacy
// BLOB and NULL values. A reset or another login that already updated the row wins.
func (s *SQLiteAccountStore) CompareAndSwapPasswordHash(accountID int, previousHash, newHash string) (bool, error) {
	result, err := s.db.Exec(`UPDATE accountinfo SET pwhash = ?
		WHERE accountid = ? AND COALESCE(CAST(pwhash AS TEXT), '') = ?`, newHash, accountID, previousHash)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

// CharacterModelStore provides lookups for the charactermodel table.
type CharacterModelStore struct {
	db *SQLiteDB
}

// NewCharacterModelStore creates a new character model store.
func NewCharacterModelStore(db *SQLiteDB) *CharacterModelStore {
	return &CharacterModelStore{db: db}
}

// GetModelID looks up the model ID for a given race and sex.
func (s *CharacterModelStore) GetModelID(race, sex int) (int64, error) {
	var modelID int64
	err := s.db.QueryRow(`SELECT modelid FROM charactermodel WHERE race = ? AND sex = ?`, race, sex).Scan(&modelID)
	if err != nil {
		return 0, err
	}
	return modelID, nil
}

// walMode puts the database in WAL (write-ahead log) mode, kept in the file
// itself (NewSQLite's doc): readers and the writer no longer block each other.
// An in-memory database stays as it is (it has no WAL).
func (db *SQLiteDB) walMode() error {
	var mode string
	if err := db.QueryRow(`PRAGMA journal_mode = WAL`).Scan(&mode); err != nil {
		return fmt.Errorf("journal mode: %w", err)
	}
	if mode != "wal" && mode != "memory" {
		return fmt.Errorf("journal mode: the database stays %q, not wal", mode)
	}
	return nil
}
