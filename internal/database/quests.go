package database

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Quests: what a GM writes (quests, queststeps: the GM panel's Quests page)
// and how far each character has come in them (charquests). handlers/quests.go
// runs them: a quest's giver offers it when talked to, each step is done by
// talking to an NPC, handing an NPC items or tunar, killing creatures or
// reaching a place, and the journal (CLIENT's eight quest lines, 0x007C /
// 0x007D and the MemoryDump's list) shows the step to do.
//
// The two tables Return Home's schema brought (quests: questID, questNPC,
// questLog, questStep; playerquest) were never filled or read here. Empty,
// they are dropped for these; holding rows (another server's), they are kept
// as quests_returnhome and playerquest_returnhome.
//
// questunlocks is the trips quests open (QuestUnlock): a travel NPC's route
// (handlers/waysender.go) offered only to a player who has finished one of the
// quests that unlock it.
//
// queststeptargets is the other creatures a kill or loot step counts besides
// its own target (QuestStep.Also): a journal's "from the ravens and magpies"
// as two names, the step's target "raven" and a row "magpie" (the user,
// 2026-10-30: the beak a step dropped only off ravens never dropped off the
// magpies its journal names; tools/fix_quest_targets.py).
const questSchema = `
CREATE TABLE IF NOT EXISTS quests (
	questid    INTEGER PRIMARY KEY,
	name       TEXT NOT NULL DEFAULT '',
	enabled    INTEGER NOT NULL DEFAULT 0,
	giver      TEXT NOT NULL DEFAULT '',
	minlevel   INTEGER NOT NULL DEFAULT 1,
	maxlevel   INTEGER NOT NULL DEFAULT 60,
	classes    TEXT NOT NULL DEFAULT '',
	races      TEXT NOT NULL DEFAULT '',
	requires   TEXT NOT NULL DEFAULT '',
	repeatable INTEGER NOT NULL DEFAULT 0,
	offer      TEXT NOT NULL DEFAULT '',
	accept     TEXT NOT NULL DEFAULT '',
	decline    TEXT NOT NULL DEFAULT '',
	declined   TEXT NOT NULL DEFAULT '',
	started    TEXT NOT NULL DEFAULT '',
	source     TEXT NOT NULL DEFAULT '',
	notes      TEXT NOT NULL DEFAULT '',
	events     TEXT NOT NULL DEFAULT '',
	factionreq TEXT NOT NULL DEFAULT '',
	excludes   TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS queststeps (
	questid     INTEGER NOT NULL,
	step        INTEGER NOT NULL,
	kind        TEXT NOT NULL DEFAULT 'talk',
	target      TEXT NOT NULL DEFAULT '',
	npcid       INTEGER NOT NULL DEFAULT 0,
	items       TEXT NOT NULL DEFAULT '',
	tunar       INTEGER NOT NULL DEFAULT 0,
	count       INTEGER NOT NULL DEFAULT 1,
	world       INTEGER NOT NULL DEFAULT 0,
	x           REAL NOT NULL DEFAULT 0,
	y           REAL NOT NULL DEFAULT 0,
	z           REAL NOT NULL DEFAULT 0,
	radius      REAL NOT NULL DEFAULT 15,
	journal     TEXT NOT NULL DEFAULT '',
	answer      TEXT NOT NULL DEFAULT '',
	says        TEXT NOT NULL DEFAULT '',
	waiting     TEXT NOT NULL DEFAULT '',
	notyet      TEXT NOT NULL DEFAULT '',
	reminder    TEXT NOT NULL DEFAULT '',
	xp          INTEGER NOT NULL DEFAULT 0,
	rewardtunar INTEGER NOT NULL DEFAULT 0,
	rewarditems TEXT NOT NULL DEFAULT '',
	factions    TEXT NOT NULL DEFAULT '',
	spells      TEXT NOT NULL DEFAULT '',
	chance      REAL NOT NULL DEFAULT 0,
	events      TEXT NOT NULL DEFAULT '',
	byclass     TEXT NOT NULL DEFAULT '',
	choices     TEXT NOT NULL DEFAULT '',
	height      REAL NOT NULL DEFAULT 0,
	PRIMARY KEY (questid, step)
);
CREATE TABLE IF NOT EXISTS questunlocks (
	questid INTEGER NOT NULL,
	npc     TEXT NOT NULL,
	dest    TEXT NOT NULL,
	PRIMARY KEY (questid, npc, dest)
);
CREATE TABLE IF NOT EXISTS queststeptargets (
	questid INTEGER NOT NULL,
	step    INTEGER NOT NULL,
	target  TEXT NOT NULL,
	PRIMARY KEY (questid, step, target)
);
CREATE TABLE IF NOT EXISTS charquests (
	serverid INTEGER NOT NULL,
	questid  INTEGER NOT NULL,
	step     INTEGER NOT NULL DEFAULT 1,
	count    INTEGER NOT NULL DEFAULT 0,
	done     INTEGER NOT NULL DEFAULT 0,
	slot     INTEGER NOT NULL DEFAULT 0,
	updated  TEXT NOT NULL DEFAULT '',
	picks    TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (serverid, questid)
);
CREATE INDEX IF NOT EXISTS idx_queststeps_target ON queststeps(target);
CREATE INDEX IF NOT EXISTS idx_charquests_quest ON charquests(questid);
CREATE TABLE IF NOT EXISTS charquesttrials (
	serverid INTEGER NOT NULL,
	questid  INTEGER NOT NULL,
	deadline INTEGER NOT NULL DEFAULT 0,
	until    INTEGER NOT NULL DEFAULT 0,
	back     INTEGER NOT NULL DEFAULT 0,
	factions TEXT NOT NULL DEFAULT '',
	regain   INTEGER NOT NULL DEFAULT 0,
	says     TEXT NOT NULL DEFAULT '',
	owes     TEXT NOT NULL DEFAULT '',
	owestep  INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (serverid, questid)
);
CREATE TABLE IF NOT EXISTS charquestpointers (
	serverid INTEGER NOT NULL,
	questid  INTEGER NOT NULL,
	at       TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (serverid, questid)
);
CREATE TABLE IF NOT EXISTS charquestresume (
	serverid INTEGER NOT NULL,
	questid  INTEGER NOT NULL,
	step     INTEGER NOT NULL DEFAULT 0,
	picks    TEXT NOT NULL DEFAULT '',
	at       TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (serverid, questid)
);
`

// initQuests moves Return Home's quest tables aside and makes the quest
// tables, adding to an older one the columns it lacks.
func (db *SQLiteDB) initQuests() error {
	if err := retireReturnHomeQuests(db.DB); err != nil {
		return err
	}
	if _, err := db.Exec(questSchema); err != nil {
		return err
	}
	for _, c := range []struct{ table, col, decl string }{
		{"quests", "declined", `TEXT NOT NULL DEFAULT ''`}, {"queststeps", "notyet", `TEXT NOT NULL DEFAULT ''`},
		{"queststeps", "reminder", `TEXT NOT NULL DEFAULT ''`},
		{"quests", "events", `TEXT NOT NULL DEFAULT ''`}, {"queststeps", "events", `TEXT NOT NULL DEFAULT ''`},
		{"queststeps", "chance", `REAL NOT NULL DEFAULT 0`},
		{"quests", "factionreq", `TEXT NOT NULL DEFAULT ''`}, {"queststeps", "byclass", `TEXT NOT NULL DEFAULT ''`},
		{"queststeps", "choices", `TEXT NOT NULL DEFAULT ''`},
		{"queststeps", "height", `REAL NOT NULL DEFAULT 0`},
		{"charquests", "picks", `TEXT NOT NULL DEFAULT ''`},
		{"quests", "excludes", `TEXT NOT NULL DEFAULT ''`},
		{"quests", "asks", `TEXT NOT NULL DEFAULT ''`}, {"quests", "daygroup", `TEXT NOT NULL DEFAULT ''`},
		{"quests", "untrusted", `TEXT NOT NULL DEFAULT ''`},
		// a quest offered at a place (Quest.OfferAt; handlers/questplaceoffer.go)
		{"quests", "offerworld", `INTEGER NOT NULL DEFAULT 0`}, {"quests", "offerx", `REAL NOT NULL DEFAULT 0`},
		{"quests", "offery", `REAL NOT NULL DEFAULT 0`}, {"quests", "offerz", `REAL NOT NULL DEFAULT 0`},
		{"quests", "offerradius", `REAL NOT NULL DEFAULT 0`}, {"quests", "offerheight", `REAL NOT NULL DEFAULT 0`},
		{"queststeps", "anyorder", `INTEGER NOT NULL DEFAULT 0`},
		{"queststeps", "exactbase", `INTEGER NOT NULL DEFAULT 0`},
		// the least level a creature must be for a kill or loot step to take it (QuestStep.KillLevel)
		{"queststeps", "killlevel", `INTEGER NOT NULL DEFAULT 0`},
		// a reach step's other places (QuestStep.Places)
		{"queststeps", "places", `TEXT NOT NULL DEFAULT ''`},
		// a held reward swapped even when not Lore (Quest.SwapHeld; handlers/lorereward.go)
		{"quests", "swapheld", `INTEGER NOT NULL DEFAULT 0`},
	} {
		has, err := hasColumn(db.DB, c.table, c.col)
		if err != nil {
			return err
		}
		if !has {
			if _, err := db.Exec(`ALTER TABLE ` + c.table + ` ADD COLUMN ` + c.col + ` ` + c.decl); err != nil {
				return err
			}
		}
	}
	return nil
}

// retireReturnHomeQuests drops Return Home's quests and playerquest when they
// are its shape and empty, or renames them when they hold rows.
func retireReturnHomeQuests(db *sql.DB) error {
	old, err := hasColumn(db, "quests", "questLog")
	if err != nil || !old {
		return err
	}
	rows := func(t string) int {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM ` + t).Scan(&n); err != nil {
			return 0
		}
		return n
	}
	pq, _ := hasColumn(db, "playerquest", "questIndex")
	if rows("quests") == 0 && (!pq || rows("playerquest") == 0) {
		if pq {
			if _, err := db.Exec(`DROP TABLE playerquest`); err != nil {
				return err
			}
		}
		_, err := db.Exec(`DROP TABLE quests`)
		log.Printf("Quests: Return Home's empty quest tables replaced")
		return err
	}
	if pq {
		if _, err := db.Exec(`ALTER TABLE playerquest RENAME TO playerquest_returnhome`); err != nil {
			return err
		}
	}
	_, err = db.Exec(`ALTER TABLE quests RENAME TO quests_returnhome`)
	log.Printf("Quests: Return Home's quest tables kept as quests_returnhome and playerquest_returnhome")
	return err
}

// hasColumn is whether table t exists with column c.
func hasColumn(db *sql.DB, t, c string) (bool, error) {
	rs, err := db.Query(`SELECT name FROM pragma_table_info(?)`, t)
	if err != nil {
		return false, err
	}
	defer rs.Close()
	for rs.Next() {
		var name string
		if err := rs.Scan(&name); err != nil {
			return false, err
		}
		if strings.EqualFold(name, c) {
			return true, nil
		}
	}
	return false, rs.Err()
}

// The step kinds.
const (
	StepTalk  = "talk"  // talk to an NPC (target), answering it when the step has an answer
	StepShow  = "show"  // talk to an NPC (target) holding items, which are kept (the reference server's first warrior quest: the bracer)
	StepGive  = "give"  // hand an NPC (target) items and tunar
	StepKill  = "kill"  // kill count creatures named target (or one of its others, Also)
	StepLoot  = "loot"  // kill creatures named target (or Also) until count of the item (items) are taken off their corpses during the step
	StepReach = "reach" // come within radius of a place
	// StepSurvive: count seconds pass while the player is in the world (alive
	// or dead: the t196 walkthrough's questor died at 29 minutes, was rezzed and
	// had the popup), its kept spawns made again as each one's corpse goes; done
	// once they have, the player alive (within radius of x, z when they are
	// set) and none of its kept spawns alive: the Trial of Endurance's 30
	// minutes of thoughtbleeders, "you must kill them all" (handlers/questsurvive.go)
	StepSurvive = "survive"
	// StepCheer: count different people shared a Party Popper with, whoever
	// popped whom; StepWish: count New Year's Wishes held (handlers/partypopper.go)
	StepCheer = "cheer"
	StepWish  = "wish"
)

// StepKinds is every step kind, in the order the panel offers them.
var StepKinds = []string{StepTalk, StepShow, StepGive, StepKill, StepLoot, StepReach, StepSurvive, StepCheer, StepWish}

// When a quest's events happen: a quest's when it is taken and when it is
// finished, a step's when it becomes the step to do and when it is done.
const (
	EventAccept = "accept"
	EventFinish = "finish"
	EventStart  = "start"
	EventDone   = "done"
)

// What an event does.
const (
	EventPopup    = "popup"    // a window the player closes: text, its one answer
	EventSay      = "say"      // an NPC's words to the player, a box a line
	EventGive     = "give"     // items into the player's inventory
	EventSpawn    = "spawn"    // a copy of an NPC beside the player, for the step
	EventWeaken   = "weaken"   // a quest item weakens its party's spawn before the pull
	EventAttack   = "attack"   // an NPC near the player turns on it (the step's target unless named): a step's
	EventVisual   = "visual"   // a spell visual played on the player
	EventTeleport = "teleport" // the player moved to a place
	EventVampire  = "vampire"  // the player made a vampire (charvampire, entity/vampire.go): the bats' infection
	EventTrigger  = "trigger"  // a GM trigger (table gmtriggers) fired by its name, the player its firer
	EventDoStep   = "dostep"   // the step to do now tried at once, its NPC being the one just talked to
	// EventCast: a spell (Spell, by id) landed on the player as a gift, as a board's or Bruce Buffer's is
	// (entity.World.LandOnSelf): its effects as any landing's, an illusion's body and its faction change among
	// them (petition 2411, the owner 2026-11-19: "Build the cast event": Tilmiraen's port to the fairy village
	// makes the player a brownie, Illusion: Brownie 700789)
	EventCast = "cast"
	// EventTake: items taken back where the player carries or wears them (a quest's
	// tool or token once its part is done: Washburn's pickaxe, Dixxon's writ,
	// petitions 6984 and 6986): up to each count held, and nothing when none is, so
	// one thrown away earlier holds nothing up. The bank is left alone.
	EventTake = "take"
	// EventClassQuest: the player's own city class quests of a level (Level) finished too, silently: a
	// homeland's starter quest stands for its city's (handlers/questevents.go). A quest's, on its finish.
	EventClassQuest = "classquest"
	// EventHide: the NPCs named NPC within HideReach of the player out of every view for Minutes (0: the
	// engine's ten), as a GM trigger's hide (entity.World.HideNPCs): one that "twists and swells into a
	// lycanthrope" (a spawn of its beast beside it) is not left standing too (Heirloom petition 2516,
	// 2026-11-20: "spawning as Level 63 separate mobs and the original NPC is still standing there in human
	// form"). A step's.
	EventHide = "hide"
	// EventDie: the NPC named NPC (none: the step's target) nearest the player within HideReach laid down
	// dead (entity.World.DieNear): its death played, a corpse of nothing, no experience, faction or kill
	// credit to anyone, back on its own respawn (Live petition 5638, the owner 2026-11-26: Delwin
	// Stitchfinger eats Ilenar's poisoned chocolates in the Assassination quests). A step's.
	EventDie = "die"
	// EventPlayerDeath: the player laid down dead as the quest's price (entity.World.QuestDeath): a death as
	// any other on its client, the respawn at its bind point, but no experience debt, no tunar lost, and never
	// a Hardcore character's fall. The events written after it in the same list wait for that respawn and run
	// a few seconds after it (handlers/questdeath.go). A step's on its done, or a quest's on its finish.
	// Heirloom petition 3488 (Nathan, 2026-11-28, the owner approved as asked): Envaric Ascension's turn-in
	// kills the player, who then has the port told at the spirit master.
	EventPlayerDeath = "playerdeath"
	// A trial's three setbacks (handlers/questtrials.go; Live petition 5663, the owner 2026-11-26: "fix these",
	// the Were-Hunter Trials as eqoa.forumotion.com t235 has them). Each puts the quest back to an earlier step
	// (Back), its Factions changed and, with Regain, that step not done again until the standing lost is
	// earned back; Text is said.
	//
	// EventClock (a step's, on its start or done): the time the player has from then (Minutes) to reach step
	// Until; still short of it when the time is up, the setback. Trainer Iruko's ten minutes, Master Landaar's
	// fifteen. A clock runs whether the player is in the world or not, and over a restart (charquesttrials).
	EventClock = "clock"
	// EventWard (a step's, on its start): a place (World, X, Z, Radius) the player must not come into while
	// on the step; coming in is the setback. The captured were-beast scared off by a hunter who goes
	// straight at it.
	EventWard = "ward"
	// EventBack (a give or show step's, on lacking): the setback, when the step's NPC is talked to without
	// what the step needs. Nivaan D'Tarin met without the Delegate's sealed letter.
	EventBack = "back"
	// EventBind (a step's, on its start: held while the step is the one to do): a rune that binds the step's own
	// spawn of NPC where it stands (entity/port.go; Graal the Leviathan's Rune of Earth and Rune of Tide, as the
	// live game's players used them: walked up to him "just out of aggro range" before anyone pulled him, by the
	// one who raised him; handlers/questrune.go). A player on the step who holds one of Items (pattern ids, comma
	// separated; one is used) and comes within Radius (0: BindReach) of its group's spawn of NPC alive and not
	// yet bound uses one: the spawn's raiser, nobody fighting it, binds it (rooted, no port for the rest of its
	// life) on To's side ("spawn", or "" its spawn; "port" its port's place: AbilityPort's To), and Text is said
	// (none: BindDoneLine); anyone else, or with its fight begun, loses the item for nothing, and Says is said
	// (none: BindFailLine). %p the player's name, %n the NPC's, %i the item's. Once each coming within; the
	// first of a step's bind events whose item is held is the one used.
	EventBind = "bind"
	// EventFall (a kill step's, on its start: held while the step is the one to do): the player's own fall does
	// the step too: lying dead by a living spawn of the step, its own or its group's (Text said, none: the step's
	// lines alone; handlers/questfall.go). The guide's Tarlin's Guards: "Three lvl 40 thugs spawn. Kill or die;
	// return to Daresh." (Slagbreath petition 7456)
	EventFall = "fall"
)

// BindReach is a bind event's radius when it names none (ours: past a creature's sight, 18, as "just out of
// aggro range").
const BindReach = 25

// MostBindReach is the widest a bind event's radius may be.
const MostBindReach = 200

// The bind event's lines with none of its own (ours), and the sides its To names.
const (
	BindDoneLine = "%n is held fast. Your %i crumbles."
	BindFailLine = "%n swallows your %i. Nothing happens."
	BindToSpawn  = "spawn"
	BindToPort   = "port"
)

// EventLacking is a give or show step's time when its NPC is talked to while the player lacks what the step
// needs (its notyet or reminder said first; questtrials.go).
const EventLacking = "lacking"

// EventNear is a step's time while the player on it stands within a place: the event's own (World, X, Z, Radius),
// or the step's (World, X, Z, Radius, Height) when its X and Z are 0. The events of one place run together, once
// each time the player comes in (it steps out and in again for another), and not while a trigger among them is
// kept from firing by its lock (its Text said, once that coming in; they run the second the lock is free while it
// stays). Heirloom petition 3332 (Lonewulf, 2026-11-27): "Tallon Zek" (101327) wakes its fortress at step 4's
// reach, so a player already past step 4 when a run ended could never wake it again; the owner, 2026-11-27: "yes
// build the fortress restart fix" (handlers/questnear.go).
const EventNear = "near"

// NearReach is a near event's radius when neither it nor its step names one: a reach step's own.
const NearReach = 15

// HideReach is how far from the player a hide event finds its NPCs.
const HideReach = 40

// TeleportMainland is a teleport's to that sends the player to its race's spot
// on the disc's worlds (QuestEvent.To).
const TeleportMainland = "mainland"

// QuestEventWhens are the times a quest's own events may name, StepEventWhens
// a step's; QuestEventActions every action, in the order the panel offers them.
var (
	QuestEventWhens   = []string{EventAccept, EventFinish}
	StepEventWhens    = []string{EventStart, EventDone, EventLacking, EventNear}
	QuestEventActions = []string{EventPopup, EventSay, EventGive, EventTake, EventSpawn, EventWeaken, EventAttack, EventVisual, EventTeleport, EventVampire, EventTrigger, EventDoStep, EventClassQuest, EventCast, EventHide, EventDie, EventPlayerDeath, EventClock, EventWard, EventBack, EventBind, EventFall}
)

// DoesStep reports a step tried at once when it starts (EventDoStep).
func DoesStep(st *QuestStep) bool {
	for _, e := range EventsOn(st.Events, EventStart) {
		if e.Do == EventDoStep {
			return true
		}
	}
	return false
}

// QuestEvent is one thing a quest or a step does at one of its times, kept as
// a JSON array in the events column.
type QuestEvent struct {
	On     string `json:"on"`               // when: accept or finish (a quest's), start, done, lacking or near (a step's)
	Do     string `json:"do"`               // what: popup, say, give, spawn, attack, visual, teleport, vampire
	Text   string `json:"text,omitempty"`   // popup, say: the words (%p the player's name); trigger: said when its lock is held; bind: said as it binds
	Answer string `json:"answer,omitempty"` // popup: its one answer ("OK" when none)
	// RowName is the name of the npcs row a spawn's NPC picks ("#n"), read with
	// the quest (LoadQuests), never kept: who the creature is (Creature)
	RowName string `json:"-"`
	NPC     string `json:"npc,omitempty"` // say: who says it (nobody: no name before it); spawn: whom; attack: who (none: the step's target)
	// Trigger (trigger): the name of the row of gmtriggers it fires
	Trigger string `json:"trigger,omitempty"`
	// Spell (cast): the spell's id (spellpattern; its effects its spelleffect row's)
	Spell int    `json:"spell,omitempty"`
	Items string `json:"items,omitempty"` // give: patternid*count, comma separated; bind: the pattern ids of the items that bind
	// UnlessHeld (give): only what the player's inventory lacks of them, so a quest's
	// kit handed out again when the quest is taken again tops up what was used
	UnlessHeld bool `json:"unless_held,omitempty"`
	Hostile    bool `json:"hostile,omitempty"` // spawn: it may be attacked, and attacks the player
	// Untouchable (spawn): its copies carry the NPC bit, attack no one and no
	// player hurts them: a sight (the Siliskor quest's dragon watching from
	// afar), as a trigger's untouchable spawn. Not with hostile.
	Untouchable bool `json:"untouchable,omitempty"`
	// Group (teleport): the player's group mates standing with it go too (Tarlin's Floating Tower: the gem
	// "will transport you and your group"). Group (spawn): one set for a group (a raid too). The spawn is not made for
	// a player one of whose group mates on the same quest and step has that
	// step's spawns standing (alive, or a corpse lying), and is not made again
	// for it while any does (respawnLost): the group fights the one the first of
	// it to come brought, the kill and a loot step's drop shared as any group
	// kill's. Another group brings its own: two groups never wait on each other
	// (the forum's Siliskor quest had a second group unable to raise him).
	Group   bool    `json:"group,omitempty"`
	FX      string  `json:"fx,omitempty"`      // visual: its DictID (0x1DAEB5B6)
	Seconds float64 `json:"seconds,omitempty"` // visual: its casting part (0 to 30)
	World   int     `json:"world,omitempty"`   // teleport: the world; spawn: the place's world
	// X, Y, Z (teleport): the place. A spawn with a place (X or Z not 0) puts
	// its copies there, on the ground's floor, when the player is in its world
	// (else before the player as ever), copying the original of the name that
	// stands nearest it (entity.World.SpawnForQuestAt).
	X float32 `json:"x,omitempty"`
	Y float32 `json:"y,omitempty"`
	Z float32 `json:"z,omitempty"`
	// Facing (teleport): the heading it lands with (radians, 0 facing +z, as a
	// waysender's trip); none (0) keeps the player's own
	Facing float32 `json:"facing,omitempty"`
	// To (teleport): "mainland" sends the player to its race's spot on the disc's
	// worlds instead of World/X/Y/Z: its wire race's start row for its class
	// (SQLiteCharacterStore.MainlandPlace), where it would have started before
	// its race had a homeland, by its class's guild; a homeland's gatekeeper.
	// (bind) the side it binds its NPC on: "spawn" (or none) its spawn, "port"
	// its port's place (EventBind)
	To string `json:"to,omitempty"`
	// Bind (teleport): the player bound where it lands, as a spiritmaster binds
	// (NPC: who bound it, for the log; none: the quest's giver), so Return Home
	// and a death take it there: a homeland's gatekeeper sends a new player
	// to its city for good
	Bind bool `json:"bind,omitempty"`
	// Level (classquest): the level of the city class quests finished too (the
	// import key 1-20/<city>/<class>/L<level>: ClassQuestLevel)
	Level int `json:"level,omitempty"`
	// Count (spawn): how many copies, round the player (0: one)
	Count int `json:"count,omitempty"`
	// Con (spawn): the copies' level by the player's, so it cons the same to
	// every player who raises it: "player" (white), "player+3" (red),
	// "player-2" (dark blue): SpawnLevel. "": the NPC's own. Heirloom petition
	// 2517 (2026-11-20, the rat were line's Trissen): "he was a low level
	// green when he should have spawned red to the character that talked to
	// him" (board 901: "The mob will con red to the person who triggers him").
	Con string `json:"con,omitempty"`
	// Minutes (spawn): how long they stay at most (0: the engine's ten)
	Minutes float64 `json:"minutes,omitempty"`
	// UnweakenedHPPercent (a placed spawn) scales its hit points until an
	// eligible player's weaken event restores the ordinary template maximum.
	UnweakenedHPPercent int `json:"unweakened_hp_pct,omitempty"`
	// RetryNPC (spawn): after an unused encounter expires, report back to
	// this NPC before the spawn can be raised again. RetryMinutes is the
	// delay from that conversation.
	RetryNPC     string  `json:"retry_npc,omitempty"`
	RetryMinutes float64 `json:"retry_minutes,omitempty"`
	// RequiredItem (weaken) is the pattern of the potion the player must carry.
	RequiredItem int `json:"required_item,omitempty"`
	// LegacyHandInStep (weaken) credits players who passed that step when
	// it was a mandatory hand-in. New players have an option recorded there.
	LegacyHandInStep int `json:"legacy_hand_in_step,omitempty"`
	// Keep (spawn, a survive step's start): each one made again as its corpse
	// goes, while the step's time runs (handlers/questsurvive.go)
	Keep bool `json:"keep,omitempty"`
	// Hold (trigger, a give or show step's, on its done): the step's NPC talked to
	// with what the step needs fires the trigger and does NOT do the step: nothing
	// is handed in, and the trigger's queststep step does it later for every player
	// its scope takes who is on the step and holds what it needs (petition 1617, the
	// Froglok Herbalist's brew, "Since the popups have an Area of Effect, your quest
	// will still be advanced if you have the necessary items"); the step done so
	// does not fire it again. Says: what the step's NPC says as it fires; (bind)
	// what is said when its item is used for nothing (EventBind).
	Hold bool   `json:"hold,omitempty"`
	Says string `json:"says,omitempty"`
	// PutBack (trigger): when the encounter the trigger raises ends without its
	// kill (handlers/questencounter.go), the quest goes back to this earlier step
	// in place of the firing one, nothing handed back: the steps from there give
	// it all again (the owner, 2026-11-21, Mistmoore as the GameFAQs walkthrough
	// has it: "you'll have to farm another Writ of the Wild"). 0 or a step not
	// before the firing one: the firing step, what was taken handed back.
	PutBack int `json:"putback,omitempty"`
	// Until (clock): the step the player must reach before the time is up
	Until int `json:"until,omitempty"`
	// Back (clock, ward, back): the earlier step the quest is put back to by the setback
	Back int `json:"back,omitempty"`
	// Factions (clock, ward, back): the standings the setback changes ("Werehunters of Tunaria:-75")
	Factions string `json:"factions,omitempty"`
	// Regain (clock, ward, back): the step put back to is not done again until the standing the setback
	// took is earned back
	Regain bool `json:"regain,omitempty"`
	// Radius (ward): how near its place the player may not come; (near) how near its place (World, X, Z; or the
	// step's when X and Z are 0) the player stands for its events to run (EventNear); (bind) how near its NPC
	// the player comes to use its item (EventBind; 0: BindReach)
	Radius float32 `json:"radius,omitempty"`
}

// HoldTrigger is a step's held trigger event (Hold), nil for none.
func HoldTrigger(st *QuestStep) *QuestEvent {
	if st == nil {
		return nil
	}
	for _, e := range EventsOn(st.Events, EventDone) {
		if e.Do == EventTrigger && e.Hold {
			e := e
			return &e
		}
	}
	return nil
}

// reClassQuestKey is a starting city's class quest's import key
// ("1-20/freeport/warrior/L3"; a second quest of a level, "L20b", is not one).
var reClassQuestKey = regexp.MustCompile(`^1-20/[^/]+/[^/]+/L(\d+)$`)

// ClassQuestLevel is the level of a starting city's class quest, read off its
// source's import key (QuestImportKey: "EQOA-Data 1-20/halas/warrior/L3
// (tools/import_quests.py)" is 3), or 0 for any other quest: what a
// classquest event finishes (a homeland's starter quest of that level stands
// for it).
func ClassQuestLevel(source string) int {
	m := reClassQuestKey.FindStringSubmatch(QuestImportKey(source))
	if m == nil {
		return 0
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return 0
	}
	return n
}

// Creature is the name of the creature a spawn brings: its NPC, or the name of
// the npcs row that names ("#168608" is Bloodletter).
func (e QuestEvent) Creature() string {
	if e.RowName != "" {
		return strings.TrimSpace(e.RowName)
	}
	return strings.TrimSpace(e.NPC)
}

// nameRowSpawns gives each step's spawn of an npcs row ("#n") that row's name
// (QuestEvent.RowName). A row that is gone leaves it as it is.
func (s *QuestStore) nameRowSpawns(quests []Quest) {
	for i := range quests {
		for j := range quests[i].Steps {
			evs := quests[i].Steps[j].Events
			for k := range evs {
				id, ok := strings.CutPrefix(strings.TrimSpace(evs[k].NPC), "#")
				if !ok || evs[k].Do != EventSpawn {
					continue
				}
				var name string
				if err := s.db.QueryRow(`SELECT npc_name FROM npcs WHERE id = ?`, id).Scan(&name); err == nil {
					evs[k].RowName = name
				}
			}
		}
	}
}

// ParseQuestEvents reads an events column: a JSON array of QuestEvent, ""
// none. When and what are lowered and trimmed.
func ParseQuestEvents(s string) ([]QuestEvent, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	var out []QuestEvent
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].On = strings.ToLower(strings.TrimSpace(out[i].On))
		out[i].Do = strings.ToLower(strings.TrimSpace(out[i].Do))
	}
	return out, nil
}

// FormatQuestEvents writes events as ParseQuestEvents reads them ("" none).
func FormatQuestEvents(v []QuestEvent) string {
	if len(v) == 0 {
		return ""
	}
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

// EventProblems is what is wrong with an events column for a quest (step
// false) or a step: unreadable JSON, a time or an action there is not, an
// event missing what it needs. It checks nothing in the database.
func EventProblems(s string, step bool) []string {
	evs, err := ParseQuestEvents(s)
	if err != nil {
		return []string{"its events are not a JSON list of events: " + err.Error()}
	}
	whens := QuestEventWhens
	if step {
		whens = StepEventWhens
	}
	var out []string
	add := func(i int, format string, a ...any) {
		out = append(out, fmt.Sprintf("event %d: ", i+1)+fmt.Sprintf(format, a...))
	}
	for i, e := range evs {
		if !containsString(whens, e.On) {
			add(i, "on %q is not one of %s", e.On, strings.Join(whens, ", "))
		}
		if e.On == EventNear {
			nearProblems(e, func(format string, a ...any) { add(i, format, a...) })
		}
		switch e.Do {
		case EventPopup, EventSay:
			if strings.TrimSpace(e.Text) == "" {
				add(i, "%s says nothing (text)", e.Do)
			}
		case EventGive:
			if len(ParseItemCounts(e.Items)) == 0 {
				add(i, "give names no items (patternid*count)")
			}
		case EventTake:
			if len(ParseItemCounts(e.Items)) == 0 {
				add(i, "take names no items (patternid*count)")
			}
		case EventSpawn:
			if strings.TrimSpace(e.NPC) == "" {
				add(i, "spawn names no NPC")
			}
			if !step {
				add(i, "a spawn is a step's: it goes when the step is done")
			}
			if e.Count < 0 || e.Count > 12 {
				add(i, "spawn's count %d is not 0 to 12", e.Count)
			}
			if e.Minutes < 0 || e.Minutes > 120 {
				add(i, "spawn's minutes %g is not 0 to 120", e.Minutes)
			}
			if e.Untouchable && e.Hostile {
				add(i, "spawn untouchable is not hostile")
			}
			if e.World < 0 || e.World > 255 {
				add(i, "spawn's world %d is not 0 to 255", e.World)
			}
			if _, ok := SpawnLevel(e.Con, 30); !ok {
				add(i, "spawn's con %q is not player, player+N or player-N", e.Con)
			}
			if e.UnweakenedHPPercent != 0 && (e.UnweakenedHPPercent < 101 || e.UnweakenedHPPercent > 1000 ||
				(e.X == 0 && e.Z == 0) || e.Hostile || e.Untouchable || e.Con != "") {
				add(i, "unweakened_hp_pct must be 101 to 1000 on a placed spawn with its own level that waits to be attacked")
			}
			if e.RetryNPC != "" && (e.On != EventStart || e.RetryMinutes <= 0 || e.RetryMinutes > 120 ||
				(e.X == 0 && e.Z == 0) || e.Count > 1 || e.Untouchable) {
				add(i, "retry_npc requires a single placed start spawn and retry_minutes greater than 0 and at most 120")
			}
		case EventWeaken:
			if !step || e.On != EventNear || e.RequiredItem <= 0 || strings.TrimSpace(e.NPC) == "" || strings.TrimSpace(e.Text) == "" {
				add(i, "a weaken must be a step's near event with a named spawn and required_item")
			}
			if e.LegacyHandInStep < 0 {
				add(i, "legacy_hand_in_step cannot be negative")
			}
		case EventHide:
			if strings.TrimSpace(e.NPC) == "" {
				add(i, "hide names no NPC")
			}
			if !step {
				add(i, "a hide is a step's: the NPC near the player then")
			}
			if e.Minutes < 0 || e.Minutes > 120 {
				add(i, "hide's minutes %g is not 0 to 120", e.Minutes)
			}
		case EventDie:
			if !step {
				add(i, "a die is a step's: the NPC near the player then, its target unless named")
			}
		case EventPlayerDeath:
			if e.On != EventDone && e.On != EventFinish {
				add(i, "a playerdeath is a step's on its done or a quest's on its finish: the price paid as it is done")
			}
		case EventAttack:
			if !step {
				add(i, "an attack is a step's: the NPC near the player then, its target unless named")
			}
		case EventVisual:
			if _, ok := ParseVisualID(e.FX); !ok {
				add(i, "visual's fx %q is not a DictID (0x1DAEB5B6)", e.FX)
			}
		case EventTeleport:
			switch strings.ToLower(strings.TrimSpace(e.To)) {
			case "":
				if e.X == 0 && e.Z == 0 {
					add(i, "teleport's place is 0, 0")
				}
			case TeleportMainland:
			default:
				add(i, "teleport's to %q is not %q", e.To, TeleportMainland)
			}
		case EventVampire:
		case EventCast:
			if e.Spell <= 0 {
				add(i, "cast names no spell (spell: its id)")
			}
		case EventTrigger:
			if strings.TrimSpace(e.Trigger) == "" {
				add(i, "trigger names no trigger")
			}
			if e.Hold && (!step || e.On != EventDone) {
				add(i, "a held trigger is a step's, on its done: the trigger's queststep does the step")
			}
		case EventDoStep:
			if !step || e.On != EventStart {
				add(i, "a dostep is a step's, on its start: the step tried at once")
			}
		case EventClock, EventWard, EventBack:
			if !step {
				add(i, "a %s is a step's: it puts the quest back to an earlier step", e.Do)
			}
			switch {
			case e.Do == EventClock && e.On != EventStart && e.On != EventDone:
				add(i, "a clock is a step's, on its start or done")
			case e.Do == EventWard && e.On != EventStart:
				add(i, "a ward is a step's, on its start: the place held while the step is the one to do")
			case e.Do == EventBack && e.On != EventLacking:
				add(i, "a back is a give or show step's, on lacking: its NPC met without what the step needs")
			}
			if e.Back < 1 {
				add(i, "%s's back names no step to put the quest back to", e.Do)
			}
			if e.Do == EventClock && (e.Minutes <= 0 || e.Minutes > 240 || e.Until <= e.Back) {
				add(i, "clock's minutes %g is not above 0 and up to 240, or its until %d is not after its back %d", e.Minutes, e.Until, e.Back)
			}
			if e.Do == EventWard && (e.Radius <= 0 || e.X == 0 && e.Z == 0) {
				add(i, "ward's place is 0, 0 or its radius is not above 0")
			}
			if len(nonEmptyParts(e.Factions)) != len(ParseFactionDeltas(e.Factions)) {
				add(i, "%s's factions %q are not \"Faction Name:-75\", comma separated", e.Do, e.Factions)
			}
		case EventBind:
			if !step || e.On != EventStart {
				add(i, "a bind is a step's, on its start: held while the step is the one to do")
			}
			if strings.TrimSpace(e.NPC) == "" {
				add(i, "bind names no NPC (the step's spawn it binds)")
			}
			if len(ParseItemCounts(e.Items)) == 0 {
				add(i, "bind names no items (pattern ids, comma separated: one held is used)")
			}
			if e.Radius < 0 || e.Radius > MostBindReach {
				add(i, "bind's radius %g is not 0 (%d) to %d", e.Radius, BindReach, MostBindReach)
			}
			if to := strings.ToLower(strings.TrimSpace(e.To)); to != "" && to != BindToSpawn && to != BindToPort {
				add(i, "bind's to %q is not %q (its spawn, the default) or %q (its port's place)", e.To, BindToSpawn, BindToPort)
			}
		case EventFall:
			if !step || e.On != EventStart {
				add(i, "a fall is a kill step's, on its start: held while the step is the one to do")
			}
		case EventClassQuest:
			if step || e.On != EventFinish {
				add(i, "a classquest is a quest's, on its finish: the player's city class quests of its level finished too")
			}
			if e.Level < 1 || e.Level > 60 {
				add(i, "classquest's level %d is not 1 to 60", e.Level)
			}
		default:
			add(i, "do %q is not one of %s", e.Do, strings.Join(QuestEventActions, ", "))
		}
	}
	return out
}

// nearProblems is what is wrong with a near event (EventNear) as such: an action that is not done there, or a
// place that is no place. Whether a near event with no place of its own has its step's is the step's to say
// (NearPlace).
func nearProblems(e QuestEvent, add func(string, ...any)) {
	// a teleport is done there (a way back up, Tarlin's Floating Tower): its x, z are where it takes the
	// player, so its near place is its step's (NearPlace)
	switch e.Do {
	case EventSpawn:
		add("a near %s is not done: its place is the near's, so it has none of its own (a start or done event's)", e.Do)
	case EventGive:
		if !e.UnlessHeld {
			add("a near give is unless_held: else stepping out and in again gives it again")
		}
	}
	if e.Radius < 0 || e.World < 0 || e.World > 255 {
		add("near's world %d is not 0 to 255, or its radius %g is below 0", e.World, e.Radius)
	}
}

// NearPlace is where a near event (EventNear) of step st holds: its own place when its X or Z is not 0 (its
// Radius, NearReach when 0; no height), else the step's (its Radius, NearReach when 0, and its Height). ok is
// false when neither has one. A teleport's x, z are where it goes, not where it holds: its place is its
// step's.
func NearPlace(st *QuestStep, e QuestEvent) (pl QuestPlace, ok bool) {
	if (e.X != 0 || e.Z != 0) && e.Do != EventTeleport {
		pl = QuestPlace{World: e.World, X: e.X, Y: e.Y, Z: e.Z, Radius: e.Radius}
	} else if st != nil && (st.X != 0 || st.Z != 0) {
		pl = QuestPlace{World: st.World, X: st.X, Y: st.Y, Z: st.Z, Radius: st.Radius, Height: st.Height}
		if e.Radius > 0 {
			pl.Radius = e.Radius
		}
	} else {
		return QuestPlace{}, false
	}
	if pl.Radius <= 0 {
		pl.Radius = NearReach
	}
	return pl, true
}

// ParseVisualID reads a visual's DictID as handlers.ParseVisual does (0x and
// 1 to 8 hex digits, or exactly eight hex digits); 0 is no visual.
func ParseVisualID(s string) (uint32, bool) {
	t := strings.TrimSpace(s)
	switch {
	case len(t) > 2 && (t[:2] == "0x" || t[:2] == "0X"):
		t = t[2:]
		if len(t) > 8 {
			return 0, false
		}
	case len(t) != 8:
		return 0, false
	}
	v, err := strconv.ParseUint(t, 16, 32)
	if err != nil || v == 0 {
		return 0, false
	}
	return uint32(v), true
}

func containsString(v []string, s string) bool {
	for _, x := range v {
		if x == s {
			return true
		}
	}
	return false
}

// LootChance is a loot step's chance that a kill drops its item: the step's,
// every kill when it gives none (0) or more than 1.
func LootChance(c float64) float64 {
	if c <= 0 || c > 1 {
		return 1
	}
	return c
}

// AtNPC is whether a step kind is done by talking to its NPC.
func AtNPC(kind string) bool { return kind == StepTalk || kind == StepShow || kind == StepGive }

// Hunts is whether a step kind is done by killing creatures (kill, loot):
// the kinds that count several (QuestStep.Also).
func Hunts(kind string) bool { return kind == StepKill || kind == StepLoot }

// AnyCreature is a kill or loot step's target that takes any creature killed
// within the step's area (World, X and Z, Radius) in place of creatures of a
// name (the owner, 2026-11-17, Lord Valkanith's emerald: "10% chance to drop in
// this city only"): a creature of any name counts there, none counts outside it.
// A step with it and no Radius takes nothing.
const AnyCreature = "*"

// AnyInArea reports a kill or loot step that takes any creature killed within
// its area (AnyCreature).
func (s *QuestStep) AnyInArea() bool {
	return Hunts(s.Kind) && strings.TrimSpace(s.Target) == AnyCreature && s.Radius > 0
}

// TakesKillAt reports an AnyInArea step taking a creature that died at (x, z)
// in world: within its Radius of its X and Z, in its World.
func (s *QuestStep) TakesKillAt(world int, x, z float32) bool {
	if !s.AnyInArea() || world != s.World {
		return false
	}
	dx, dz := x-s.X, z-s.Z
	return dx*dx+dz*dz <= s.Radius*s.Radius
}

// Quest is one quest and its steps, in order.
type Quest struct {
	ID         int
	Name       string
	Enabled    bool
	Giver      string // the NPC (by name) who offers it
	MinLevel   int
	MaxLevel   int
	Classes    []int // class ids that may take it; none: any
	Races      []int // race ids; none: any
	Requires   []int // every quest it names to be finished first (each alternative too)
	Repeatable bool
	// Daily (repeatable 2): repeatable once each day (UTC), its last finish's day
	// not today (a season's holiday quests)
	Daily bool
	// Cooldown (repeatable 3 or more: that many minutes): repeatable once that
	// long has passed since its last finish (the lotus talisman's quest at
	// Dalius Toziuf, a new talisman every 30 minutes: jibrish, board jib #1232)
	Cooldown time.Duration
	// RequireGroups is what it asks finished first (the requires column,
	// ParseRequires): every group met, a group by any one of its quests,
	// so "a, b|c" is a, and b or c. A quest several classes take whose
	// hand-in each class gets from a quest of its own (a recruiter's token)
	// asks for those as one group.
	RequireGroups [][]int
	// Excludes is the quests whose doing keeps it from a character (the
	// excludes column, ids as ParseIntList reads them): it is not offered nor
	// taken by one who has finished any of them or has one under way. Two
	// guides' tellings of one errand exclude each other (petition 2199,
	// a player: "argot bittersteel is asking for the runed tablet. i already
	// retrieved it but hes sending me back to get it again": Crikston's The
	// Runed Clay Tablet, 100868, and Argot's own The Al'Karad Tablet, 100770,
	// the same story and the same reward; tools/quest_twins_20261115.py).
	Excludes []int
	// Asks are the questions the player may ask at its offer, besides taking
	// or refusing it (the asks column, JSON: QuestAsk; work entry 1597): each
	// answered by the giver, the offer's question asked again after.
	Asks []QuestAsk
	// DayGroup (the daygroup column) makes the quests of one name one a day: a
	// quest of the group is not offered or taken while another is under way or
	// was finished today (work entry 1597's Christmas gift runs).
	DayGroup string
	// Untrusted (the untrusted column) is what the giver says, after its line
	// naming the faction, to a player its faction requirements alone keep from
	// the quest: how to earn the standing (Heirloom petition 2742: "Kill the
	// gnolls and bandits that trouble the Black Swan Inn."); "" none
	Untrusted string
	// SwapHeld (the swapheld column): a reward the player holds already is
	// swapped for an unheld piece of its set even when it is not Lore
	// (handlers/lorereward.go)
	SwapHeld bool
	// Offer is the giver's words offering it, a paragraph (lines between
	// blank lines) a question: its lines a box each, its last line the
	// question the paragraph's answer (Accept's line of that number) answers.
	Offer string
	// Accept is the player's answers taking it, a line a question (the reference server's
	// first warrior quest asks two); "" takes it when the giver is talked to.
	Accept  string
	Decline string // the player's answer refusing it: one line, offered with each question; several, a line a question (handlers declineAt); "" none
	// Declined is the giver's reply to a refusal, said as written (the reference server's
	// Captain Norgam's carries no name before it).
	Declined string
	Started  string // the giver's words once it is taken
	Source   string
	Notes    string
	// Events are what happens when it is taken (accept) and finished (finish).
	Events []QuestEvent
	// FactionReqs are the standings it asks for (the factionreq column): it
	// is offered, and its steps at its giver are done, only while the player
	// meets every one.
	FactionReqs []FactionReq
	// Unlocks are the trips it opens (the questunlocks table).
	Unlocks []QuestUnlock
	Steps   []QuestStep
	// Marks is the Heirloom Marks its first finish pays (the marks column, work 1927;
	// marks.go): nil computes them from its steps and kind (QuestMarksFor)
	Marks *int
	// OfferAt is the place it is offered at besides its giver (the offerworld,
	// offerx, offery, offerz, offerradius and offerheight columns; nil: its
	// giver alone offers it): a player who may take it is offered it on
	// stepping within the radius, once each time it comes in
	// (handlers/questplaceoffer.go). Heirloom petitions 3322/3325
	// (Underwater, 2026-11-27): the altars of Envaric Ascension are no
	// creatures in the original game; standing on the altar gives the
	// pop-up. The owner, 2026-11-27: "yes build the place-based quest offer".
	OfferAt *QuestPlace
}

// QuestPlace is a spot a quest is offered at: within Radius of X, Z in World,
// and within Height of Y when Height is above 0 (a reach step's floor).
type QuestPlace struct {
	World          int
	X, Y, Z        float32
	Radius, Height float32
}

// Within is whether a player at x, y, z in world stands at the place.
func (pl *QuestPlace) Within(world int, x, y, z float32) bool {
	if pl == nil || world != pl.World {
		return false
	}
	if dx, dz := x-pl.X, z-pl.Z; dx*dx+dz*dz > pl.Radius*pl.Radius {
		return false
	}
	if pl.Height > 0 {
		if d := y - pl.Y; d > pl.Height || -d > pl.Height {
			return false
		}
	}
	return true
}

// EventsOn is the events of one time, in order.
func EventsOn(evs []QuestEvent, on string) []QuestEvent {
	var out []QuestEvent
	for _, e := range evs {
		if e.On == on {
			out = append(out, e)
		}
	}
	return out
}

// Step is the quest's step n (from 1), or nil.
func (q *Quest) Step(n int) *QuestStep {
	for i := range q.Steps {
		if q.Steps[i].Step == n {
			return &q.Steps[i]
		}
	}
	return nil
}

// Next is the step after n, or nil when n is the last.
func (q *Quest) Next(n int) *QuestStep {
	var best *QuestStep
	for i := range q.Steps {
		s := &q.Steps[i]
		if s.Step > n && (best == nil || s.Step < best.Step) {
			best = s
		}
	}
	return best
}

// First is the quest's first step, or nil.
func (q *Quest) First() *QuestStep { return q.Next(0) }

// Required is what the quest asks finished first, by group (RequireGroups;
// a quest made without them, each of its Requires a group of its own).
func (q *Quest) Required() [][]int {
	if q.RequireGroups != nil || len(q.Requires) == 0 {
		return q.RequireGroups
	}
	out := make([][]int, len(q.Requires))
	for i, id := range q.Requires {
		out[i] = []int{id}
	}
	return out
}

// QuestStep is one step of a quest.
type QuestStep struct {
	Quest  int
	Step   int
	Kind   string
	Target string // talk/give: the NPC's name; kill, loot: the creature's
	NPCID  int    // talk/give/kill/loot: only that spawn (npcs.id) of Target, 0 any of the name
	// Also is the other names a step takes, at any of their spawns (the
	// queststeptargets table): the other creatures a kill or loot step counts,
	// and the other NPCs a talk, show or give step is done at (the guide's "buy a
	// red diamond from either Grithmil Darkstone in Moradhim or Tsekar in the
	// Green Rift"); a reach step's are kept and counted for nothing
	Also []string
	// Items are what a show or give step wants held, and a loot step's item
	// (its first; Count of it, else the item's own count, is to be taken off
	// corpses during the step).
	Items []ItemCount
	Tunar int
	Count int
	// KillLevel is the least level a creature must be for a kill or loot step to
	// take it (the killlevel column): 0 any level. Quest 101216's Silver Medal
	// comes off the Al'Farak Nasehirs alone, not the young rogues of the same
	// name by Freeport (petition 8908, approved 2027-01-01).
	KillLevel int
	// Chance is a loot step's chance (0-1) that a kill drops its item for a
	// player on the step (LootChance: 0 is every kill).
	Chance float64
	// Events are what happens when it becomes the step to do (start) and when
	// it is done (done).
	Events []QuestEvent
	World  int
	X, Y   float32
	Z      float32
	Radius float32
	// Height is a reach step's reach up and down: the player within it of Y
	// as well (a floor of a building whose floors stand over one another, the
	// kappa fortress's top rooms: the FAQ's popup "as you approach the room
	// with the wooden spiral ramp"); 0 any height, as before the column
	Height float32
	// Places is the other places a reach step is done at (the places column):
	// any of them as well as its own X, Z. Each of Magus Niska's four books lay
	// in the bookcases of several towns (Live petition 7983).
	Places []QuestPlace
	// Journal is the journal's line while this is the step to do.
	Journal string
	// Answer is the player's answer that does a talk or give step; "" does
	// it on talking.
	Answer string
	// Says is the NPC's words when the step is done (a line a box).
	Says string
	// Waiting is the NPC's words when talked to on this step: its lines a box
	// each, its last line the question its Answer (the items held) or NotYet
	// (not yet) answers.
	Waiting string
	// NotYet is the player's answer when a show or give step's items are not
	// held (the reference server's "No, I am lost."); "" asks nothing then. With
	// neither Waiting nor Answer it is the NPC's own words.
	NotYet string
	// Reminder is the NPC's words when the step's items are not held (after
	// NotYet when there is one).
	Reminder string
	// The rewards when the step is done.
	XP          int
	RewardTunar int
	RewardItems []ItemCount
	Factions    []FactionDelta
	Spells      []int
	// ByClass is what a player of a class (its id) is given besides those
	// (the byclass column; the guides' "Rewards by Class").
	ByClass map[int]ClassReward
	// Choices is the pick a talk, show or give step asks for when it is done
	// (the choices column; a guide's "choose your epic weapon").
	Choices StepChoices
	// AnyOrder (the anyorder column) puts a step at an NPC or a reach step in a
	// group with the steps next to it that have it too: the group's steps are done in any
	// order, the quest going on past the group once all are (the owner,
	// 2026-11-17: "players can speak with bowyer koll or tailor bariston in
	// any order"; AnyOrderGroup)
	AnyOrder bool
	// ExactBase (the exactbase column, default off) makes a show, give or loot step take its items' own records
	// alone: no Ascended record stands in for one, in the hand-in, the loot credit or the tracker, and a hand-in
	// never comes Ascended (handlers/questascended.go; board entry 1292). Off, every step accepts either.
	ExactBase bool
}

// AnyOrderGroup is the steps done in any order that step n is one of, in
// step order: the run of steps at an NPC or a place, each AnyOrder, next to one
// another (by Next) that holds n; nil when n is not such a step or stands alone.
func (q *Quest) AnyOrderGroup(n int) []*QuestStep {
	in := func(s *QuestStep) bool { return s != nil && s.AnyOrder && (AtNPC(s.Kind) || s.Kind == StepReach) }
	st := q.Step(n)
	if !in(st) {
		return nil
	}
	// back to the run's first step, then forward to its last
	first := st
	for {
		var prev *QuestStep
		for i := range q.Steps {
			s := &q.Steps[i]
			if s.Step < first.Step && (prev == nil || s.Step > prev.Step) {
				prev = s
			}
		}
		if !in(prev) {
			break
		}
		first = prev
	}
	var out []*QuestStep
	for s := first; in(s); s = q.Next(s.Step) {
		out = append(out, s)
	}
	if len(out) < 2 || len(out) > 30 {
		return nil
	}
	return out
}

// StepChoices is a step's question and the options the player picks among
// when the step is done at its NPC: an option's rewards are given besides
// the step's own, and an option that stays does not do the step.
type StepChoices struct {
	Ask     string
	Options []StepOption
}

// StepOption is one answer of a step's choice.
type StepOption struct {
	Answer string // the player's answer (63 characters show)
	Says   string // the NPC's words when it is picked, a line a box
	Stay   bool   // picked, the step is not done (a wrong answer: talk again)
	Reward ClassReward
	// Cost is the tunar the option takes (a bribe: the rat were quest's
	// Cogwhisker paid off, Heirloom petition 2487); a player without it is
	// told so and the step stays.
	Cost int
	// Skip is how many of the steps after this one the option passes over (the
	// bribe passes over the fight that is the other answer's way).
	Skip int
	// Back, Factions, Regain: picked, the option is a trial's setback (handlers/questtrials.go) and not the
	// step: the quest put back to step Back, the standings Factions changed, and with Regain step Back not
	// done again until the standing lost is earned back. Trainer Iruko's wrong answer (Live petition 5663,
	// the owner 2026-11-26: "fix these"; the guide: "If you HAPPEN to answer incorrectly ... you will LOSE 75
	// faction with the WereHunters of Tunaria and will have to re-farm those 75 faction points back in order
	// to take the test over"). Factions alone change the standings and the option goes on as written.
	Back     int
	Factions []FactionDelta
	Regain   bool
	// Path is the class path the option is of (the column's "path", a name:
	// the level 20, 30 and 40 path quests' picks): a pick of it is a pick of
	// that path. It asks no one less (jibrish, 2026-12-07: "picks at 20, 30
	// and 40 stay free").
	Path string
	// For is who is asked the option (the column's "for", names comma
	// separated): a character every one of whose path picks was of a path it
	// names, and with MixedPaths one whose picks were of more than one; an
	// option naming none is asked of every character (handlers/
	// questpathoptions.go: the level 49 and 60 rewards, jibrish 2026-12-07).
	For []string
}

// MixedPaths is the name in an option's "for" of a character whose path picks
// were of more than one path (the live game's non-specialists: the level 49
// non-specialized abilities of both paths, Prima 2003).
const MixedPaths = "mixed"

// PathStanding is a character's path picks as a choice's "for" reads them:
// Mixed when they were of more than one path, else Path, the path of every one.
type PathStanding struct {
	Path  string
	Mixed bool
}

// OfferedTo is whether the option is asked of a character of the standing: one
// naming no one in "for" is asked of every character.
func (o *StepOption) OfferedTo(s PathStanding) bool {
	if len(o.For) == 0 {
		return true
	}
	for _, n := range o.For {
		if k := PathKey(n); k == MixedPaths && s.Mixed || k != MixedPaths && !s.Mixed && k == PathKey(s.Path) {
			return true
		}
	}
	return false
}

// PathKey is a path's name as names are matched: trimmed, any case.
func PathKey(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

// ParsePathNames reads an option's "for": names, comma separated, each
// trimmed; an empty one is left out.
func ParsePathNames(s string) []string {
	var out []string
	for _, f := range nonEmptyParts(s) {
		out = append(out, strings.TrimSpace(f))
	}
	return out
}

// MaxStepOptions is how many answers a choice has room for (CLIENT's
// Msg0034 shows six).
const MaxStepOptions = 6

// MaxForStepOptions is how many a choice whose options say "for" may keep: a
// character is asked those for it, at most MaxStepOptions on the class path
// rewards (tools/path_reward_tags_20261207.py), and one whose path picks are
// not known the first its box shows, the options written before (jibrish,
// 2026-12-07: the era's level 49 and 60 abilities of every path added).
const MaxForStepOptions = 12

// keptOptions is how many options of a choice are kept: MaxForStepOptions
// when one says "for", else MaxStepOptions.
func keptOptions(raw stepChoicesJSON) int {
	for _, o := range raw.Options {
		if strings.TrimSpace(o.For) != "" {
			return MaxForStepOptions
		}
	}
	return MaxStepOptions
}

// stepChoicesJSON is StepChoices as the choices column keeps it, an
// option's items and spells written as the step's own columns have them.
type stepChoicesJSON struct {
	Ask     string `json:"ask,omitempty"`
	Options []struct {
		Answer   string `json:"answer"`
		Says     string `json:"says,omitempty"`
		Stay     bool   `json:"stay,omitempty"`
		Cost     int    `json:"cost,omitempty"`
		Skip     int    `json:"skip,omitempty"`
		XP       int    `json:"xp,omitempty"`
		Tunar    int    `json:"tunar,omitempty"`
		Items    string `json:"items,omitempty"`
		Spells   string `json:"spells,omitempty"`
		Back     int    `json:"back,omitempty"`
		Factions string `json:"factions,omitempty"`
		Regain   bool   `json:"regain,omitempty"`
		Path     string `json:"path,omitempty"`
		For      string `json:"for,omitempty"`
	} `json:"options"`
}

// ParseStepChoices reads a choices column: {"ask": "<the question>",
// "options": [{"answer", "says", "stay", "xp", "tunar", "items":
// "patternid*count, ...", "spells": "id, ...", "cost": tunar taken, "skip":
// steps passed over, "path": the class path it is of, "for": "who is asked it, comma separated"}]}
// ("" none). Options past
// MaxStepOptions (MaxForStepOptions where one says "for") and without an answer are left out (ChoiceProblems names
// them).
func ParseStepChoices(s string) (StepChoices, error) {
	if strings.TrimSpace(s) == "" {
		return StepChoices{}, nil
	}
	var raw stepChoicesJSON
	if err := json.Unmarshal([]byte(s), &raw); err != nil {
		return StepChoices{}, err
	}
	out := StepChoices{Ask: strings.TrimSpace(raw.Ask)}
	keep := keptOptions(raw)
	for _, o := range raw.Options {
		if strings.TrimSpace(o.Answer) == "" || len(out.Options) == keep {
			continue
		}
		out.Options = append(out.Options, StepOption{Answer: strings.TrimSpace(o.Answer), Says: o.Says, Stay: o.Stay,
			Cost: o.Cost, Skip: o.Skip, Reward: ClassReward{XP: o.XP, Tunar: o.Tunar, Items: ParseItemCounts(o.Items), Spells: ParseIntList(o.Spells)},
			Back: o.Back, Factions: ParseFactionDeltas(o.Factions), Regain: o.Regain,
			Path: strings.TrimSpace(o.Path), For: ParsePathNames(o.For)})
	}
	return out, nil
}

// ChoiceProblems is what is wrong with a choices column on a step of a kind:
// unreadable JSON, a choice on a step not done at an NPC, no options or more
// than CLIENT shows, an answer missing or longer than 63 characters, items
// or spells not written as the step's own are, negative experience or tunar.
// It checks nothing in the database.
func ChoiceProblems(s, kind string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var raw stepChoicesJSON
	if err := json.Unmarshal([]byte(s), &raw); err != nil {
		return []string{`its choice is not {"ask", "options": [{"answer", "says", "stay", "cost", "skip", "xp", "tunar", "items", "spells", "back", "factions", "regain", "path", "for"}]}: ` + err.Error()}
	}
	var out []string
	if !AtNPC(kind) {
		out = append(out, fmt.Sprintf("a %s step asks no choice (talk, show and give steps do, at their NPC)", kind))
	}
	switch {
	case len(raw.Options) == 0:
		out = append(out, "its choice has no options")
	case len(raw.Options) > keptOptions(raw) && keptOptions(raw) == MaxForStepOptions:
		out = append(out, fmt.Sprintf("its choice has %d options: one whose options say \"for\" keeps %d", len(raw.Options), MaxForStepOptions))
	case len(raw.Options) > keptOptions(raw):
		out = append(out, fmt.Sprintf("its choice has %d options: the client shows %d", len(raw.Options), MaxStepOptions))
	}
	for i, o := range raw.Options {
		where := fmt.Sprintf("option %d", i+1)
		switch n := len([]rune(strings.TrimSpace(o.Answer))); {
		case n == 0:
			out = append(out, where+" has no answer")
		case n > 63:
			out = append(out, where+"'s answer is longer than 63 characters: the client cuts it")
		}
		if o.XP < 0 || o.Tunar < 0 || o.Cost < 0 || o.Skip < 0 {
			out = append(out, where+": experience, tunar, cost and skip are not below 0")
		}
		if o.Stay && (o.Cost > 0 || o.Skip > 0) {
			out = append(out, where+": an option that stays neither costs nor skips")
		}
		if o.Back < 0 || o.Back > 0 && (o.Stay || o.Cost > 0 || o.Skip > 0) {
			out = append(out, where+": an option that puts the quest back neither stays, costs nor skips")
		}
		if len(nonEmptyParts(o.Factions)) != len(ParseFactionDeltas(o.Factions)) {
			out = append(out, fmt.Sprintf("%s: factions %q are not \"Faction Name:-75\", comma separated", where, o.Factions))
		}
		if len(nonEmptyParts(o.Items)) != len(ParseItemCounts(o.Items)) {
			out = append(out, fmt.Sprintf("%s: items %q are not patternid*count, comma separated", where, o.Items))
		}
		if len(nonEmptyParts(o.Spells)) != len(ParseIntList(o.Spells)) {
			out = append(out, fmt.Sprintf("%s: spells %q are not spell ids, comma separated", where, o.Spells))
		}
	}
	return out
}

// RewardFor is the step's rewards for a player of a class: its own and then
// its class's (ByClass), each spell once.
func (s *QuestStep) RewardFor(class int) ClassReward {
	out := ClassReward{XP: s.XP, Tunar: s.RewardTunar,
		Items: append([]ItemCount(nil), s.RewardItems...), Spells: append([]int(nil), s.Spells...)}
	if cr, ok := s.ByClass[class]; ok {
		out = out.Plus(cr)
	}
	return out
}

// Plus is r and o together: experience and tunar added, o's items after r's,
// each spell once.
func (r ClassReward) Plus(o ClassReward) ClassReward {
	out := ClassReward{XP: r.XP + o.XP, Tunar: r.Tunar + o.Tunar,
		Items: append(append([]ItemCount(nil), r.Items...), o.Items...), Spells: append([]int(nil), r.Spells...)}
	for _, sp := range o.Spells {
		seen := false
		for _, have := range out.Spells {
			seen = seen || have == sp
		}
		if !seen {
			out.Spells = append(out.Spells, sp)
		}
	}
	return out
}

// ClassReward is a step's rewards for one class: experience, tunar, items
// and spells. RewardFor makes one of a step's own rewards too.
type ClassReward struct {
	XP     int
	Tunar  int
	Items  []ItemCount
	Spells []int
}

// classRewardJSON is a ClassReward as the byclass column keeps it: the items
// and spells in the forms the step's own columns have them (rewarditems,
// spells), so a GM reads one way of writing them.
type classRewardJSON struct {
	XP     int    `json:"xp,omitempty"`
	Tunar  int    `json:"tunar,omitempty"`
	Items  string `json:"items,omitempty"`
	Spells string `json:"spells,omitempty"`
}

// MaxClassID is the last class id (14, the alchemist: root CLAUDE.md's
// verified ids).
const MaxClassID = 14

// ClassKnown reports a class id a row may name: the game's fifteen, and (set by
// package entity, entity/class.go) a class of classdefs. A server with no
// classdefs row is the game's alone, as before.
var ClassKnown = func(class int) bool { return class >= 0 && class <= MaxClassID }

// WireClassOf is the game's class a class passes as (entity.WireClass, set by
// package entity): what an item's class mask and a heroic role are asked about.
var WireClassOf = func(class int) int { return class }

// LikeClassOf is the game's class whose rows a class of classdefs takes where
// it has none of its own (entity.LikeClass, set by package entity): its start
// spot and items.
var LikeClassOf = func(class int) int { return class }

// ParseClassRewards reads a byclass column: a JSON object by class id, each
// {"xp", "tunar", "items": "patternid*count, ...", "spells": "id, ..."}
// ("" none). A key that is not a class id is left out (ClassRewardProblems
// names it).
func ParseClassRewards(s string) (map[int]ClassReward, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	var raw map[string]classRewardJSON
	if err := json.Unmarshal([]byte(s), &raw); err != nil {
		return nil, err
	}
	out := map[int]ClassReward{}
	for k, v := range raw {
		id, err := strconv.Atoi(strings.TrimSpace(k))
		if err != nil || !ClassKnown(id) {
			continue
		}
		out[id] = ClassReward{XP: v.XP, Tunar: v.Tunar, Items: ParseItemCounts(v.Items), Spells: ParseIntList(v.Spells)}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// FormatClassRewards writes rewards by class as ParseClassRewards reads them
// ("" none), class ids in order.
func FormatClassRewards(m map[int]ClassReward) string {
	if len(m) == 0 {
		return ""
	}
	raw := map[string]classRewardJSON{}
	for id, cr := range m {
		raw[strconv.Itoa(id)] = classRewardJSON{XP: cr.XP, Tunar: cr.Tunar, Items: FormatItemCounts(cr.Items), Spells: FormatIntList(cr.Spells)}
	}
	b, err := json.Marshal(raw) // encoding/json sorts a map's keys
	if err != nil {
		return ""
	}
	return string(b)
}

// ClassRewardProblems is what is wrong with a byclass column: unreadable
// JSON, a key that is no class id (0 Warrior ... 14 Alchemist), negative
// experience or tunar, items or spells not written as the step's own are.
// It checks nothing in the database.
func ClassRewardProblems(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var raw map[string]classRewardJSON
	if err := json.Unmarshal([]byte(s), &raw); err != nil {
		return []string{`its rewards by class are not a JSON object of class ids ({"10": {"xp": 100, "items": "4866*2", "spells": "12"}}): ` + err.Error()}
	}
	var out []string
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := raw[k]
		id, err := strconv.Atoi(strings.TrimSpace(k))
		if err != nil || !ClassKnown(id) {
			out = append(out, fmt.Sprintf("rewards for class %q: no such class (0 Warrior ... 14 Alchemist)", k))
			continue
		}
		if v.XP < 0 || v.Tunar < 0 {
			out = append(out, fmt.Sprintf("rewards for class %d: experience and tunar are not below 0", id))
		}
		if n := len(nonEmptyParts(v.Items)); n != len(ParseItemCounts(v.Items)) {
			out = append(out, fmt.Sprintf("rewards for class %d: items %q are not patternid*count, comma separated", id, v.Items))
		}
		if n := len(nonEmptyParts(v.Spells)); n != len(ParseIntList(v.Spells)) {
			out = append(out, fmt.Sprintf("rewards for class %d: spells %q are not spell ids, comma separated", id, v.Spells))
		}
	}
	return out
}

// nonEmptyParts is a list's comma-separated entries that say something.
func nonEmptyParts(s string) []string {
	var out []string
	for _, f := range strings.Split(s, ",") {
		if strings.TrimSpace(f) != "" {
			out = append(out, f)
		}
	}
	return out
}

// FactionReq is a standing a quest asks for: at least Min with a faction,
// and at most Max when HasMax.
type FactionReq struct {
	Faction string
	Min     int
	Max     int
	HasMax  bool
}

// Met is whether a standing meets it.
func (r FactionReq) Met(standing int) bool {
	return standing >= r.Min && (!r.HasMax || standing <= r.Max)
}

// ParseFactionReqs reads a factionreq column: "Freeport Militia:100,
// Lockjaw:-500..0" (a faction's name as the factions table has it, a colon,
// the lowest standing, and after ".." the highest). An entry that cannot be
// read is left out (FactionReqProblems names it).
func ParseFactionReqs(s string) []FactionReq {
	var out []FactionReq
	for _, f := range strings.Split(s, ",") {
		if r, ok := parseFactionReq(f); ok {
			out = append(out, r)
		}
	}
	return out
}

func parseFactionReq(f string) (FactionReq, bool) {
	i := strings.LastIndex(f, ":")
	if i < 0 {
		return FactionReq{}, false
	}
	name := strings.TrimSpace(f[:i])
	lo, hi, ranged := strings.Cut(strings.TrimSpace(f[i+1:]), "..")
	lowest, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(lo), "+"))
	if name == "" || err != nil {
		return FactionReq{}, false
	}
	r := FactionReq{Faction: name, Min: lowest}
	if ranged {
		highest, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(hi), "+"))
		if err != nil || highest < lowest {
			return FactionReq{}, false
		}
		r.Max, r.HasMax = highest, true
	}
	return r, true
}

// FormatFactionReqs writes requirements as ParseFactionReqs reads them.
func FormatFactionReqs(v []FactionReq) string {
	parts := make([]string, len(v))
	for i, r := range v {
		parts[i] = fmt.Sprintf("%s:%d", r.Faction, r.Min)
		if r.HasMax {
			parts[i] += fmt.Sprintf("..%d", r.Max)
		}
	}
	return strings.Join(parts, ", ")
}

// FactionReqProblems is what is wrong with a factionreq column: an entry that
// is not "Faction Name:min" or "Faction Name:min..max", a range that runs
// backwards. It checks nothing in the database.
func FactionReqProblems(s string) []string {
	var out []string
	for _, f := range strings.Split(s, ",") {
		if strings.TrimSpace(f) == "" {
			continue
		}
		if _, ok := parseFactionReq(f); !ok {
			out = append(out, fmt.Sprintf("the faction requirement %q is not Faction Name:min or Faction Name:min..max (min not above max)", strings.TrimSpace(f)))
		}
	}
	return out
}

// QuestUnlock is a trip a quest opens: the travel NPC NPC (by name, as npcs
// spells it) offers its route to Dest (the route's label, handlers/
// waysender.go) only to a player who has finished this quest or another that
// unlocks the same trip, while one of those quests is in the game.
type QuestUnlock struct {
	Quest int
	NPC   string
	Dest  string
}

// Targets is the names a step's NPC or creatures go by: its Target, then for
// a kill, loot, talk, show or give step each of Also not already said
// (trimmed, any case: as names are matched), each trimmed.
func (s *QuestStep) Targets() []string {
	var out []string
	seen := map[string]bool{}
	add := func(n string) {
		n = strings.TrimSpace(n)
		k := strings.ToLower(n)
		if n == "" || n == AnyCreature || seen[k] { // AnyCreature names no creature
			return
		}
		seen[k] = true
		out = append(out, n)
	}
	add(s.Target)
	if Hunts(s.Kind) || AtNPC(s.Kind) {
		for _, n := range s.Also {
			add(n)
		}
	}
	return out
}

// TargetWords is a step's creatures said as one: "raven", "raven or magpie",
// "crow, raven or magpie".
func (s *QuestStep) TargetWords() string {
	t := s.Targets()
	switch len(t) {
	case 0:
		if s.AnyInArea() {
			return "creatures"
		}
		return ""
	case 1:
		return t[0]
	}
	return strings.Join(t[:len(t)-1], ", ") + " or " + t[len(t)-1]
}

// LootItem is a loot step's item and how many of it are to be taken: Count,
// else the item's own count; ok false when the step names no item.
func (s *QuestStep) LootItem() (patternID, need int, ok bool) {
	if len(s.Items) == 0 {
		return 0, 0, false
	}
	need = s.Count
	if need < 1 {
		need = max(s.Items[0].Count, 1)
	}
	return s.Items[0].PatternID, need, true
}

// ItemCount is count of an item (itempattern.patternid).
type ItemCount struct {
	PatternID int
	Count     int
}

// FactionDelta is a change to a faction standing.
type FactionDelta struct {
	Faction string
	Delta   int
}

// CharQuest is how far a character has come in a quest.
type CharQuest struct {
	ServerID uint32
	QuestID  int
	Step     int // the step to do; 0 when finished
	Count    int // creatures killed so far on a kill step
	Done     int // times finished
	Slot     int // the journal's order: its line came after every smaller one
	Updated  string
	// Picks is the options picked at the quest's choices ("2:1, 3:0": step 2
	// its second option, step 3 its first; FormatPicks), so a rehabilitator
	// undoing a path takes back what was picked (handlers/rehab.go)
	Picks string
}

// Active is whether the quest is under way (it has a journal line).
func (c *CharQuest) Active() bool { return c.Step > 0 }

// QuestStore reads and writes the quests and the characters' progress.
type QuestStore struct{ db *SQLiteDB }

// NewQuestStore is the store over db.
func NewQuestStore(db *SQLiteDB) *QuestStore { return &QuestStore{db: db} }

// MarkVampire is a quest's vampire event on the character (vampire.go).
func (s *QuestStore) MarkVampire(serverID uint32, quest string) (bool, error) {
	return s.db.MarkVampire(serverID, "quest", "infected by "+quest)
}

// LoadQuests reads every quest, drafts too, with its steps in order.
func (s *QuestStore) LoadQuests() ([]Quest, error) {
	rs, err := s.db.Query(`SELECT questid, name, enabled, giver, minlevel, maxlevel, classes, races, requires,
		repeatable, offer, accept, decline, declined, started, source, notes, events, factionreq, excludes, asks, daygroup, untrusted, swapheld FROM quests ORDER BY questid`)
	if err != nil {
		return nil, err
	}
	var out []Quest
	byID := map[int]int{}
	for rs.Next() {
		var q Quest
		var enabled, repeatable, swapHeld int
		var classes, races, requires, events, factionReq, excludes, asks string
		if err := rs.Scan(&q.ID, &q.Name, &enabled, &q.Giver, &q.MinLevel, &q.MaxLevel, &classes, &races, &requires,
			&repeatable, &q.Offer, &q.Accept, &q.Decline, &q.Declined, &q.Started, &q.Source, &q.Notes, &events, &factionReq, &excludes,
			&asks, &q.DayGroup, &q.Untrusted, &swapHeld); err != nil {
			rs.Close()
			return nil, err
		}
		q.Enabled, q.Repeatable, q.Daily = enabled != 0, repeatable != 0, repeatable == 2
		q.SwapHeld = swapHeld != 0
		if repeatable >= 3 {
			q.Cooldown = time.Duration(repeatable) * time.Minute
		}
		q.Classes, q.Races, q.Requires = ParseIntList(classes), ParseIntList(races), ParseIntList(requires)
		q.RequireGroups = ParseRequires(requires)
		q.Excludes = ParseIntList(excludes)
		q.DayGroup = strings.TrimSpace(q.DayGroup)
		q.Untrusted = strings.TrimSpace(q.Untrusted)
		if q.Asks, err = ParseQuestAsks(asks); err != nil {
			log.Printf("Quests: quest %d's asks are not read: %v", q.ID, err)
		}
		if q.Events, err = ParseQuestEvents(events); err != nil {
			log.Printf("Quests: quest %d's events are not read: %v", q.ID, err)
		}
		q.FactionReqs = ParseFactionReqs(factionReq)
		if ps := FactionReqProblems(factionReq); len(ps) > 0 {
			// left out, the quest asks less than written: said, as the panel says it
			log.Printf("Quests: quest %d: %s", q.ID, strings.Join(ps, "; "))
		}
		byID[q.ID] = len(out)
		out = append(out, q)
	}
	rs.Close()
	if err := rs.Err(); err != nil {
		return nil, err
	}
	// the Heirloom Marks a quest is set to pay (marks.go); a table without the column has none
	if mrs, err := s.db.Query(`SELECT questid, marks FROM quests WHERE marks IS NOT NULL`); err == nil {
		for mrs.Next() {
			var id, m int
			if mrs.Scan(&id, &m) == nil {
				if i, ok := byID[id]; ok {
					out[i].Marks = &m
				}
			}
		}
		mrs.Close()
	}
	// the places quests are offered at (a table without the columns has none:
	// a database initQuests has not seen)
	if prs, err := s.db.Query(`SELECT questid, offerworld, offerx, offery, offerz, offerradius, offerheight FROM quests
		WHERE offerradius > 0`); err == nil {
		for prs.Next() {
			var id int
			var pl QuestPlace
			if prs.Scan(&id, &pl.World, &pl.X, &pl.Y, &pl.Z, &pl.Radius, &pl.Height) == nil {
				if i, ok := byID[id]; ok {
					out[i].OfferAt = &pl
				}
			}
		}
		prs.Close()
	}
	srs, err := s.db.Query(`SELECT questid, step, kind, target, npcid, items, tunar, count, world, x, y, z, radius,
		journal, answer, says, waiting, notyet, reminder, xp, rewardtunar, rewarditems, factions, spells, chance, events, byclass,
		choices, height, anyorder, exactbase, places, killlevel FROM queststeps ORDER BY questid, step`)
	if err != nil {
		return nil, err
	}
	for srs.Next() {
		var st QuestStep
		var items, rewardItems, factions, spells, events, byClass, choices, places string
		if err := srs.Scan(&st.Quest, &st.Step, &st.Kind, &st.Target, &st.NPCID, &items, &st.Tunar, &st.Count, &st.World,
			&st.X, &st.Y, &st.Z, &st.Radius, &st.Journal, &st.Answer, &st.Says, &st.Waiting, &st.NotYet, &st.Reminder,
			&st.XP, &st.RewardTunar,
			&rewardItems, &factions, &spells, &st.Chance, &events, &byClass, &choices, &st.Height, &st.AnyOrder, &st.ExactBase, &places, &st.KillLevel); err != nil {
			srs.Close()
			return nil, err
		}
		st.Kind = strings.ToLower(strings.TrimSpace(st.Kind))
		st.Items, st.RewardItems = ParseItemCounts(items), ParseItemCounts(rewardItems)
		st.Factions, st.Spells = ParseFactionDeltas(factions), ParseIntList(spells)
		if st.Events, err = ParseQuestEvents(events); err != nil {
			log.Printf("Quests: quest %d step %d's events are not read: %v", st.Quest, st.Step, err)
		}
		if st.Places, err = ParseStepPlaces(places); err != nil {
			log.Printf("Quests: quest %d step %d's other places are not read: %v", st.Quest, st.Step, err)
		}
		if st.ByClass, err = ParseClassRewards(byClass); err != nil {
			log.Printf("Quests: quest %d step %d's rewards by class are not read: %v", st.Quest, st.Step, err)
		}
		if st.Choices, err = ParseStepChoices(choices); err != nil {
			log.Printf("Quests: quest %d step %d's choice is not read: %v", st.Quest, st.Step, err)
		} else if len(st.Choices.Options) > 0 && !AtNPC(st.Kind) {
			log.Printf("Quests: quest %d step %d is a %s step: its choice is never asked", st.Quest, st.Step, st.Kind)
		}
		if i, ok := byID[st.Quest]; ok {
			out[i].Steps = append(out[i].Steps, st)
		}
	}
	srs.Close()
	if err := srs.Err(); err != nil {
		return nil, err
	}
	s.nameRowSpawns(out)
	// each step's other creatures (queststeptargets), in the order written
	trs, err := s.db.Query(`SELECT questid, step, target FROM queststeptargets ORDER BY questid, step, rowid`)
	if err != nil {
		return nil, err
	}
	for trs.Next() {
		var qid, n int
		var t string
		if err := trs.Scan(&qid, &n, &t); err != nil {
			trs.Close()
			return nil, err
		}
		i, ok := byID[qid]
		if !ok || strings.TrimSpace(t) == "" {
			continue
		}
		if st := out[i].Step(n); st != nil {
			st.Also = append(st.Also, strings.TrimSpace(t))
		}
	}
	trs.Close()
	if err := trs.Err(); err != nil {
		return nil, err
	}
	urs, err := s.db.Query(`SELECT questid, npc, dest FROM questunlocks ORDER BY questid, npc, dest`)
	if err != nil {
		return nil, err
	}
	defer urs.Close()
	for urs.Next() {
		var u QuestUnlock
		if err := urs.Scan(&u.Quest, &u.NPC, &u.Dest); err != nil {
			return nil, err
		}
		u.NPC, u.Dest = strings.TrimSpace(u.NPC), strings.TrimSpace(u.Dest)
		if i, ok := byID[u.Quest]; ok && u.NPC != "" && u.Dest != "" {
			out[i].Unlocks = append(out[i].Unlocks, u)
		}
	}
	return out, urs.Err()
}

// CharQuests is a character's quests, under way and finished.
func (s *QuestStore) CharQuests(serverID uint32) ([]CharQuest, error) {
	rs, err := s.db.Query(`SELECT serverid, questid, step, count, done, slot, updated, picks FROM charquests
		WHERE serverid = ? ORDER BY slot, questid`, serverID)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	var out []CharQuest
	for rs.Next() {
		var c CharQuest
		if err := rs.Scan(&c.ServerID, &c.QuestID, &c.Step, &c.Count, &c.Done, &c.Slot, &c.Updated, &c.Picks); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rs.Err()
}

// SaveCharQuest writes a character's progress in a quest.
func (s *QuestStore) SaveCharQuest(c *CharQuest) error {
	c.Updated = time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.Exec(`INSERT INTO charquests (serverid, questid, step, count, done, slot, updated, picks)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(serverid, questid) DO UPDATE SET step = excluded.step, count = excluded.count,
			done = excluded.done, slot = excluded.slot, updated = excluded.updated, picks = excluded.picks`,
		c.ServerID, c.QuestID, c.Step, c.Count, c.Done, c.Slot, c.Updated, c.Picks)
	return err
}

// MarkQuestTaken notes when a character took a quest (charquests.taken, work 1927: the Heirloom
// Marks' real-time limit). A table without the column is left alone.
func (s *QuestStore) MarkQuestTaken(serverID uint32, questID int, at time.Time) {
	if _, err := s.db.Exec(`UPDATE charquests SET taken = ? WHERE serverid = ? AND questid = ?`, at.Unix(), serverID, questID); err != nil &&
		!strings.Contains(err.Error(), "no such column") {
		log.Printf("Quests: character %d's quest %d taken: %v", serverID, questID, err)
	}
}

// ParsePicks reads a charquests picks column: the option picked (from 0) by
// step. A part it cannot read is left out.
func ParsePicks(s string) map[int]int {
	out := map[int]int{}
	for _, f := range strings.Split(s, ",") {
		step, opt, ok := strings.Cut(strings.TrimSpace(f), ":")
		if !ok {
			continue
		}
		st, err1 := strconv.Atoi(strings.TrimSpace(step))
		o, err2 := strconv.Atoi(strings.TrimSpace(opt))
		if err1 != nil || err2 != nil || st < 1 || o < 0 {
			continue
		}
		out[st] = o
	}
	return out
}

// FormatPicks writes picks as ParsePicks reads them, by step.
func FormatPicks(picks map[int]int) string {
	steps := make([]int, 0, len(picks))
	for st := range picks {
		steps = append(steps, st)
	}
	sort.Ints(steps)
	parts := make([]string, len(steps))
	for i, st := range steps {
		parts[i] = fmt.Sprintf("%d:%d", st, picks[st])
	}
	return strings.Join(parts, ", ")
}

// WithPick is a picks column with the option picked at step set.
func WithPick(picks string, step, option int) string {
	m := ParsePicks(picks)
	m[step] = option
	return FormatPicks(m)
}

// DeleteCharQuest forgets a character's progress in a quest.
func (s *QuestStore) DeleteCharQuest(serverID uint32, questID int) error {
	_, err := s.db.Exec(`DELETE FROM charquests WHERE serverid = ? AND questid = ?`, serverID, questID)
	return err
}

// ParseIntList reads "1, 2, 3" (anything else between the numbers is a
// separator).
func ParseIntList(s string) []int {
	var out []int
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return (r < '0' || r > '9') && r != '-' }) {
		if n, err := strconv.Atoi(f); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// ParseRequires reads a requires column: "1, 2, 3" (every quest; anything
// but a | between the numbers is a separator, as ParseIntList reads it), and
// "4|5|6" one group met by any of them. Each number outside a group is a
// group of its own.
func ParseRequires(s string) [][]int {
	var out [][]int
	for _, part := range strings.Split(s, ",") {
		if !strings.Contains(part, "|") {
			for _, n := range ParseIntList(part) {
				out = append(out, []int{n})
			}
			continue
		}
		var g []int
		for _, alt := range strings.Split(part, "|") {
			g = append(g, ParseIntList(alt)...)
		}
		if len(g) > 0 {
			out = append(out, g)
		}
	}
	return out
}

// FormatRequires writes groups as ParseRequires reads them: "1, 4|5|6".
func FormatRequires(groups [][]int) string {
	parts := make([]string, 0, len(groups))
	for _, g := range groups {
		alts := make([]string, len(g))
		for i, n := range g {
			alts[i] = strconv.Itoa(n)
		}
		if len(alts) > 0 {
			parts = append(parts, strings.Join(alts, "|"))
		}
	}
	return strings.Join(parts, ", ")
}

// UnmetRequire is the first of the groups none of whose quests finished
// says is finished, and whether there is one: what keeps a quest that
// requires them from being taken.
func UnmetRequire(groups [][]int, finished func(id int) bool) ([]int, bool) {
	for _, g := range groups {
		met := false
		for _, id := range g {
			if finished(id) {
				met = true
				break
			}
		}
		if !met {
			return g, true
		}
	}
	return nil, false
}

// FormatIntList writes a list as ParseIntList reads it.
func FormatIntList(v []int) string {
	parts := make([]string, len(v))
	for i, n := range v {
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, ", ")
}

// ParseItemCounts reads "4866*2, 8373": an item's patternid, then how many
// after a * (1 without).
func ParseItemCounts(s string) []ItemCount {
	var out []ItemCount
	for _, f := range strings.Split(s, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		id, n := f, "1"
		if i := strings.IndexAny(f, "*x×"); i >= 0 {
			id, n = strings.TrimSpace(f[:i]), strings.TrimSpace(f[i+len(string([]rune(f[i:])[0])):])
		}
		pid, err1 := strconv.Atoi(id)
		cnt, err2 := strconv.Atoi(n)
		if err1 != nil || err2 != nil || cnt < 1 {
			continue
		}
		out = append(out, ItemCount{PatternID: pid, Count: cnt})
	}
	return out
}

// FormatItemCounts writes a list as ParseItemCounts reads it.
func FormatItemCounts(v []ItemCount) string {
	parts := make([]string, len(v))
	for i, c := range v {
		if c.Count == 1 {
			parts[i] = strconv.Itoa(c.PatternID)
		} else {
			parts[i] = fmt.Sprintf("%d*%d", c.PatternID, c.Count)
		}
	}
	return strings.Join(parts, ", ")
}

// ParseFactionDeltas reads "Freeport Militia:+10, Lockjaw:-5" (a faction's
// name as the factions table has it, a colon, the change).
func ParseFactionDeltas(s string) []FactionDelta {
	var out []FactionDelta
	for _, f := range strings.Split(s, ",") {
		i := strings.LastIndex(f, ":")
		if i < 0 {
			continue
		}
		name := strings.TrimSpace(f[:i])
		d, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(f[i+1:]), "+"))
		if name == "" || err != nil || d == 0 {
			continue
		}
		out = append(out, FactionDelta{Faction: name, Delta: d})
	}
	return out
}

// FormatFactionDeltas writes a list as ParseFactionDeltas reads it.
func FormatFactionDeltas(v []FactionDelta) string {
	parts := make([]string, len(v))
	for i, d := range v {
		parts[i] = fmt.Sprintf("%s:%+d", d.Faction, d.Delta)
	}
	return strings.Join(parts, ", ")
}

// QuestAsk is a question the player may ask at a quest's offer (Quest.Asks):
// the player's line (63 characters), the giver's reply (a box a line, 217
// characters a line) and the questions it opens.
type QuestAsk struct {
	Answer string     `json:"answer"`
	Says   string     `json:"says"`
	Asks   []QuestAsk `json:"asks,omitempty"`
}

// The client's limits an ask is held to.
const (
	AskAnswerChars = 63
	AskSaysChars   = 217
	AskMostAtOnce  = 6
)

// ParseQuestAsks reads a quest's asks column ("" none).
func ParseQuestAsks(s string) ([]QuestAsk, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	var out []QuestAsk
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return nil, fmt.Errorf("asks: %w", err)
	}
	return out, nil
}

// QuestAskProblems is what is wrong with an asks column: JSON that does not
// read, an answer over AskAnswerChars, a line of what is said over
// AskSaysChars (%p counted as 15), more than AskMostAtOnce answers in one box
// (the accept, the decline and the asks open at once).
func QuestAskProblems(s string, hasDecline bool) []string {
	asks, err := ParseQuestAsks(s)
	if err != nil {
		return []string{err.Error()}
	}
	var out []string
	runes := func(t string) int { return len([]rune(strings.ReplaceAll(t, "%p", strings.Repeat("x", 15)))) }
	var walk func(as []QuestAsk, path string)
	walk = func(as []QuestAsk, path string) {
		for i, a := range as {
			p := fmt.Sprintf("%s%d", path, i)
			if strings.TrimSpace(a.Answer) == "" {
				out = append(out, "ask "+p+": no answer")
			}
			if n := runes(a.Answer); n > AskAnswerChars {
				out = append(out, fmt.Sprintf("ask %s: its answer is %d characters, %d at most", p, n, AskAnswerChars))
			}
			for _, l := range strings.Split(a.Says, "\n") {
				if n := runes(l); n > AskSaysChars {
					out = append(out, fmt.Sprintf("ask %s: a line of its reply is %d characters, %d at most", p, n, AskSaysChars))
				}
			}
			walk(a.Asks, p+".")
		}
	}
	walk(asks, "")
	// the most open at once: the top level's, then each picked one's follow-ups in its place
	most := func() int {
		best := 0
		var rec func(open []QuestAsk)
		rec = func(open []QuestAsk) {
			if len(open) > best {
				best = len(open)
			}
			for i, a := range open {
				next := append(append(append([]QuestAsk{}, open[:i]...), open[i+1:]...), a.Asks...)
				if len(next) > 0 {
					rec(next)
				}
			}
		}
		rec(asks)
		return best
	}()
	fixed := 1
	if hasDecline {
		fixed = 2
	}
	if most+fixed > AskMostAtOnce {
		out = append(out, fmt.Sprintf("asks: %d answers may be open at once with the accept and decline, %d at most", most+fixed, AskMostAtOnce))
	}
	return out
}

// SpawnLevel is a spawn's level by its con (QuestEvent.Con) for a player of
// level: the player's, plus or minus N, 1 to 65; con "" is no level of its
// own (0, ok). ok false for a con it cannot read.
func SpawnLevel(con string, level int) (int, bool) {
	c := strings.ToLower(strings.ReplaceAll(con, " ", ""))
	if c == "" {
		return 0, true
	}
	rest, found := strings.CutPrefix(c, "player")
	if !found {
		return 0, false
	}
	n := 0
	if rest != "" {
		v, err := strconv.Atoi(rest)
		if err != nil || rest[0] != '+' && rest[0] != '-' || v < -10 || v > 10 {
			return 0, false
		}
		n = v
	}
	return min(max(level+n, 1), 65), true
}
