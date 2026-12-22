package database

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/eqoa/server/internal/weather"
)

// gmtriggers: a GM's scripted events (handlers/gmtriggers.go), a row a
// trigger. The GM's TEST menu has eight lines under Programming > TRIGGER,
// each sending 0x0702 {100, its index}, and nothing records what SOE's
// server did with one (claude-notes/gm-trigger-0702-20261028.md): here slot
// 1 to 8 is the line, top to bottom (the index plus one), and a slot past 8
// is fired by #trigger or the GM panel alone.
//
// A firing is a run: its steps in order, a wait putting the rest off, at a
// place (world -1: where the firing GM stands; else world, x, y, z) for the
// players its scope takes there (gm the firing GM alone, near those within
// radius of the place (0: TriggerNearRadius), world everyone in its world,
// all everyone in the game), looked at again at each step. steps is a JSON
// array of TriggerStep. enabled 0 keeps a trigger from firing.
const gmTriggersSchema = `
	CREATE TABLE IF NOT EXISTS gmtriggers (
		slot    INTEGER PRIMARY KEY,
		name    TEXT NOT NULL DEFAULT '',
		enabled INTEGER NOT NULL DEFAULT 1,
		scope   TEXT NOT NULL DEFAULT 'near',
		radius  REAL NOT NULL DEFAULT 0,
		world   INTEGER NOT NULL DEFAULT -1,
		x       REAL NOT NULL DEFAULT 0,
		y       REAL NOT NULL DEFAULT 0,
		z       REAL NOT NULL DEFAULT 0,
		steps   TEXT NOT NULL DEFAULT '',
		notes   TEXT NOT NULL DEFAULT ''
	);`

// The scopes of gmtriggers.scope: whom a step that reaches players reaches.
const (
	TriggerScopeGM    = "gm"
	TriggerScopeNear  = "near"
	TriggerScopeWorld = "world"
	TriggerScopeAll   = "all"
)

// TriggerScopes is every scope, in the order the panel offers them.
var TriggerScopes = []string{TriggerScopeNear, TriggerScopeGM, TriggerScopeWorld, TriggerScopeAll}

// TriggerNearRadius is a near trigger's reach when its row says 0: a camp's
// size, past a town square's.
const TriggerNearRadius float32 = 100

// TriggerMenuSlots is how many slots the TEST menu's TRIGGER lines reach.
const TriggerMenuSlots = 8

// The bounds of a trigger: steps, a spawn's count, spread and stay, a wait,
// a name for the TEST menu (vanilla's 0x7E08 sends at most this many bytes).
const (
	TriggerMaxSteps      = 100
	TriggerMaxSpawn      = 50
	TriggerMaxSpread     = 200
	TriggerMaxMinutes    = 240
	TriggerDefaultSpread = 5
	TriggerDefaultStay   = 30    // minutes
	TriggerMaxWait       = 14400 // 4 h: a portal shut 45 minutes to 3 hours (the Plane of Disease's Bloody Portal)
	TriggerMaxName       = 32
)

// What a trigger's step does.
const (
	TriggerBroadcast = "broadcast" // a line in each player's chat, in the GMs' yellow
	TriggerPopup     = "popup"     // a window each player closes
	TriggerSay       = "say"       // an NPC's words to each player, a box a line
	TriggerGive      = "give"      // items into each player's inventory
	TriggerVisual    = "visual"    // a spell visual played on each player
	TriggerTeleport  = "teleport"  // each player moved to a place
	TriggerSpawn     = "spawn"     // copies of an NPC round the place, for a while
	TriggerDespawn   = "despawn"   // this run's spawns taken away (of one NPC's name)
	TriggerStop      = "stop"      // another trigger's runs ended (slot 0: every other)
	TriggerRestart   = "restart"   // replace another trigger's run here, starting on the next tick
	TriggerWait      = "wait"      // the rest put off
	TriggerRepeat    = "repeat"    // repeat the preceding count of spawn/wait steps until the clock ends
	// A run that is a place's whole event (the guides' raid encounters, fired by a
	// quest's event or a creature's death: npcdeath): what its players and creatures
	// must do before it goes on, and how long they have.
	TriggerLock      = "lock"      // while this run lives no trigger of the same lock fires
	TriggerPlace     = "place"     // the run's place moved: world/x/y/z, or dead: where its last spawn died; radius its reach
	TriggerClock     = "clock"     // the time the run has (seconds): at its end it goes on from its end step
	TriggerEnd       = "end"       // where a clock's end goes on from
	TriggerAwaitTalk = "awaittalk" // the rest waits for a player to talk to npc
	TriggerAwaitDead = "awaitdead" // the rest waits for the run's spawns (of npc; none: all) to be dead, or any: for one to die
	TriggerWalk      = "walk"      // the NPCs named npc near the place walk (run) to x/y/z
	TriggerHome      = "home"      // and walk back to their spawns
	TriggerHide      = "hide"      // the NPCs named npc near the place out of every view for minutes (0: back)
	TriggerRouse     = "rouse"     // the run's spawns named npc attack on sight from now on
	TriggerSic       = "sic"       // the run's spawns named npc (none: all) attack the NPC named target nearest each
	// The run's spawn named npc called back while its spawn named by lives: seconds after the
	// last one fell, one more beside it, set on target (the user, 2026-11-09: "cause tunare to
	// resummon her pets"), from this step to the run's end
	TriggerResummon    = "resummon"
	TriggerSceneStrike = "scenestrike"
	TriggerShout       = "shout"
	// The NPC named npc nearest the run's place guarded from this step to the run's end:
	// its death (or its going) fails the run, text said to its players, its spawns taken
	// away and the rest left undone (petition 1617: "If the herbman dies while you are
	// making potions, you will have to wait until someone else triggers the event")
	TriggerProtect = "protect"
	// A quest's step (quest, step) done for each player the scope takes who is on it and
	// holds what it needs, as at its NPC: what a held trigger event (database.QuestEvent's
	// Hold) left undone ("Since the popups have an Area of Effect, your quest will still be
	// advanced if you have the necessary items")
	TriggerQuestStep = "queststep"
	// A quest's step set (quest, step) for each player the scope takes who is on that quest
	// at a step from `from` up to before it, as a GM's set-step: nothing handed in, no
	// reward. The kill group's flag of the Plane of Sky's chains (t212, Enraged Aeyinar:
	// "Questor should be in the kill group in order to finish quest ... If you are in the
	// kill group, you will be flagged for Desolation Chain"): the questor alone brought the
	// stew; the raid with it is set on past the kill
	TriggerQuestSet = "questset"
	// The rest waits for credited kills of the creatures named npc (a comma list) within
	// the run's reach, its spawns or any other of the name (the Plane of Sky's bishops
	// standing in their towers): count of each name (0: one), or with any count of them
	// all together
	TriggerAwaitKill = "awaitkill"
	// The rest waits for a living player within radius (0: the run's reach) of the run's
	// place, at about its height (TriggerNearHeight)
	TriggerAwaitNear = "awaitnear"
	// A GM's weather (#1549, internal/weather) on the zones round the step's place (its
	// world/x/z, else the run's): weather the kind (rain, snow, sand, whiteout, clear),
	// strength light/moderate/heavy (heavy), minutes 2-120 (0: 10), where here/near/world
	// (here) and near 1-5 for near; text said to the players in those zones (%p the
	// player's name). Stopping the run ends it.
	TriggerWeather = "weather"
	// A season turned on, off or over (the owner, 2026-11-16: "lets make a christmas season
	// trigger"): its NPCs (npcseason) into the world or out of it, its decoration lights
	// (lightstrings) lit or put out, kept over restarts (gmseasons)
	TriggerSeason = "season"
	// The run's lock kept shut for seconds from this step, in the database
	// (triggercooldowns.go), so a restart does not open it: a raid boss's wait
	// between wakings (the owner, 2026-12-12: Cazic Thule "couldn't be chain popped")
	TriggerCooldown = "cooldown"
)

// The turns of a season step: on, off, or toggle (the default).
const (
	SeasonOn     = "on"
	SeasonOff    = "off"
	SeasonToggle = "toggle"
)

// TriggerReserveWaker is a spawn step's reserve that keeps its copies for the party
// whose kill fired the run (TriggerStep.Reserve).
const TriggerReserveWaker = "waker"

// TriggerNearHeight is how far above or below a run's place an awaitnear's player
// may stand: the Plane of Sky's isles lie over one another.
const TriggerNearHeight float32 = 40

// TriggerActions is every action, in the order the panel offers them.
var TriggerActions = []string{TriggerBroadcast, TriggerPopup, TriggerSay, TriggerGive, TriggerVisual,
	TriggerTeleport, TriggerSpawn, TriggerDespawn, TriggerStop, TriggerRestart, TriggerWait, TriggerRepeat,
	TriggerLock, TriggerPlace, TriggerClock, TriggerEnd, TriggerAwaitTalk, TriggerAwaitDead, TriggerWalk, TriggerHome, TriggerHide, TriggerRouse, TriggerSic,
	TriggerResummon, TriggerProtect, TriggerQuestStep, TriggerQuestSet, TriggerAwaitKill, TriggerAwaitNear, TriggerWeather, TriggerSeason, TriggerSceneStrike, TriggerShout, TriggerCooldown}

// TriggerStep is one step of a trigger, kept in the steps column's array.
type TriggerStep struct {
	Do      string  `json:"do"`
	Text    string  `json:"text,omitempty"`    // broadcast, popup, say: the words (%p the player's name)
	Answer  string  `json:"answer,omitempty"`  // popup: its one answer ("OK" when none)
	NPC     string  `json:"npc,omitempty"`     // say: who says it; spawn: whom; despawn: whom (none: all)
	Items   string  `json:"items,omitempty"`   // give: patternid*count, comma separated
	FX      string  `json:"fx,omitempty"`      // visual: its DictID (0x1DAEB5B6)
	PCOnly  bool    `json:"pc_only,omitempty"` // visual: an extra one, only to clients playing more than 24 at once (entity/extrafx.go), never a PS2
	Seconds float64 `json:"seconds,omitempty"` // visual: its casting part (0 to 30); wait: how long; cooldown: how long its lock stays shut
	Upto    float64 `json:"upto,omitempty"`    // wait: the longest it may be, a random time from seconds to upto (0: seconds)
	Count   int     `json:"count,omitempty"`   // spawn: how many (0: one); repeat: how many preceding steps
	Spread  float32 `json:"spread,omitempty"`  // spawn: how far round its place (0: TriggerDefaultSpread)
	Minutes float64 `json:"minutes,omitempty"` // spawn: how long they stay alive (0: TriggerDefaultStay); protect: how long its NPC stays out of view after its death (0: none)
	// Engage (spawn): minutes a copy waits to be fought; fought, it is never taken away while
	// it fights (its stay's end waits for the fight's), and a fight's end alive starts the
	// wait again (0: none, the stay alone). Tallon Zek's window (eqoa.forumotion.com t218:
	// "unattackable if not engaged in 5 minutes ... 5 minutes on him is not realistic")
	Engage  float64 `json:"engage,omitempty"`
	Hostile bool    `json:"hostile,omitempty"` // spawn: they may be attacked, and attack players on sight
	World   *int    `json:"world,omitempty"`   // teleport: the world; spawn: a place of its own (none: the run's)
	X       float32 `json:"x,omitempty"`
	Y       float32 `json:"y,omitempty"`
	Z       float32 `json:"z,omitempty"`
	Slot    int     `json:"slot,omitempty"`    // stop or restart: the other trigger's slot (stop 0: every other)
	Lock    string  `json:"lock,omitempty"`    // lock: its name
	Radius  float32 `json:"radius,omitempty"`  // place: the run's reach from now on; walk, home, hide: how far from the place (0: its reach)
	Dead    bool    `json:"dead,omitempty"`    // place: where the run's last spawn died (where it fell back on world/x/y/z)
	Max     int     `json:"max,omitempty"`     // teleport: how many it takes at most, the nearest first, a pet counting as one (0: all)
	Any     bool    `json:"any,omitempty"`     // awaitdead: the first death, not the last
	Classes []int   `json:"classes,omitempty"` // awaittalk: the classes (WAR=0..ALC=14) it answers (none: any)
	Refuse  string  `json:"refuse,omitempty"`  // awaittalk: said to another class; teleport: said to those it cannot take
	// A teleport can take only the characters credited with the kill that
	// fired its trigger, and leave a character who has reached the matching
	// step of an active quest.
	WakersOnly  bool `json:"wakers_only,omitempty"`
	UnlessQuest int  `json:"unless_quest,omitempty"`
	UnlessStep  int  `json:"unless_step,omitempty"`
	// Attackable (spawn): it may be attacked, and does not attack on sight (until a rouse)
	Attackable bool `json:"attackable,omitempty"`
	// Target (sic): the NPC they attack, by its name in the game: of that name the one nearest
	// each spawn within the step's radius (0: the run's reach), in its world (the user,
	// 2026-11-08: "spawn nagafen attacking mr moogie")
	Target string `json:"target,omitempty"`
	// Casts (sic): they fight the target by their whole class template, its casts and
	// specials too (entity.SetNPCOn; the user, 2026-11-09: Tunare, "a strong druid god",
	// fights Mr. Moogie with a druid's spells); without it a fight between two NPCs is their
	// melee alone
	Casts bool `json:"casts,omitempty"`
	// Empty (clock): its seconds with no player within the run's reach end the clock at once
	Empty float64 `json:"empty,omitempty"`
	// By (resummon): the run's spawn, by name, that calls npc back while it lives; seconds the
	// time after npc's last one fell, target, radius and casts the sic it is given, attackable,
	// hostile and minutes its spawn's, text a line in its players' chat as it comes
	By string `json:"by,omitempty"`
	// Quest and QuestStep (queststep): the quest's id and the step done; (questset) the
	// step set, From the first step it is set from (before step: those on from..step-1 go
	// on to it, the kill group's flag), or the last it puts back from (past step: those on
	// step+1..from go back to it, its kills to count again: Night 3's bishops after a
	// failed run, Heirloom petition 3144)
	Quest     int `json:"quest,omitempty"`
	QuestStep int `json:"step,omitempty"`
	From      int `json:"from,omitempty"`
	// Start (awaittalk, awaitnear: the trigger's first step but its locks): the trigger
	// fires itself when it happens, a talk to npc or a player come near its own place,
	// whenever no run of it lives and its lock is free; a run fired otherwise (a GM, a
	// quest, a death) passes it by. A talk start with no text lets the NPC answer as
	// ever (its quests, its lines) after the firing; with text that is its answer
	Start bool `json:"start,omitempty"`
	// Keep (awaitkill): the kills the run heard while waiting on the steps before it count
	// too (any other await starts its count afresh): a race in stages, Night 3's dukes
	// walking a stage on every five minutes while the bishops' two deaths are waited for
	// over all of them (Heirloom petition 3201)
	Keep bool `json:"keep,omitempty"`
	// Gone (awaitkill): met at once, too, while no living NPC of its names stands within the
	// run's reach (a standing guardian already dead when the run came: Tallon's Zek sentry)
	Gone bool `json:"gone,omitempty"`
	// Fail (awaitdead, awaitkill, awaitnear with seconds): its seconds run out with what
	// it waits on not done, the run fails: this text in a window to its players, its
	// spawns taken away, the rest left undone (Night 3's bishops, dead before the dukes
	// reach the maiden). On a protect: said instead of its text when the run's
	// clock runs out with its NPC alive (Live 6273, 2026-12-20: Ryini's walk timed
	// out and told the group "Ryini has fallen to the gargoyles"; the owner: what
	// I think good), its onfail done the same; none: its text
	Fail string `json:"fail,omitempty"`
	// OnFail (with fail, or on a protect: its NPC's death fails the run, Heirloom
	// petition 3588's Sterie Glitterlight): steps done as the run fails, for its players as they stand
	// then, before its spawns go: questsets alone (Heirloom petition 3144: Night 3's
	// race lost, a bishop killed in it no longer counts, those on the chain put back
	// to the first bishop)
	OnFail []TriggerStep `json:"onfail,omitempty"`
	// Points (walk): a route walked in order before x/y/z (none: straight there), and
	// Pace its speed (0: the run's; under 7 walked, not run)
	Points [][3]float32 `json:"points,omitempty"`
	Pace   float32      `json:"pace,omitempty"`
	// Spots (spawn): places [x, y, z] of its world, the one nearest the run's place taken
	// (a death's: the Erych patroller of the quarter where its placeholder fell)
	Spots [][3]float32 `json:"spots,omitempty"`
	// Patrol (spawn): a route [x, y, z] its copies walk while they live, from the
	// first point on, in a loop (the last back to the first) or, PingPong, back
	// and forth; Pause seconds at each point, Pace its speed (0: walking). A
	// fight takes a copy off it and it takes it up again after (entity/path.go).
	// The owner, 2026-11-21: the Trial of Celerity's named "roaming outside that
	// room, enough distance apart that you body pull 1 at a time".
	Patrol   [][3]float32 `json:"patrol,omitempty"`
	PingPong bool         `json:"pingpong,omitempty"`
	Pause    float64      `json:"pause,omitempty"`
	// Untouchable (spawn): its copies carry the NPC bit, no player hurts them and they
	// attack no one (the Erych Arbiter asleep in her ring); NoLoot: their corpses are
	// of nothing (the Arbiter's first two lives)
	Untouchable bool `json:"untouchable,omitempty"`
	NoLoot      bool `json:"noloot,omitempty"`
	// Reserve (spawn): "waker" keeps its copies for the party whose kill fired the run
	// (a death row's: the killer, its group or raid), no one else able to hurt them or
	// noticed by them, for ReserveMinutes (0: the copies' whole stay), lifting sooner
	// when that party is all gone from the world or dead (entity/reserve.go). A run
	// no kill fired (a GM's, a quest's, a start) spawns them free. The owner,
	// 2026-11-26: Chimareon, woken by the Necrologist's death, killed by a bystander
	// before the group that woke him got there
	Reserve        string  `json:"reserve,omitempty"`
	ReserveMinutes float64 `json:"reserveminutes,omitempty"`
	// Face (spawn): the way its copies face, a compass word (north, northeast, east, ...,
	// northwest; +z is south); none: each faces the middle of its ring (Heirloom petition
	// 2253: Bertoxxulous "facing south")
	Face string `json:"face,omitempty"`
	// Exact (spawn): its copies stand at the place's own height, never put down on the
	// ground's floor under it (a floor the ground files lack: Heirloom petition 3517, the
	// Thulite Golem woken on its anvil in the hut, put down 15.7 under it in the tree)
	Exact bool `json:"exact,omitempty"`
	// Season (season): the season it turns (gmseasons, database/seasons.go), Turn on, off
	// or toggle ("" toggle: the trigger fired again turns it back), Text said to its
	// players (a broadcast) as it turns on, OffText as it turns off (none: nothing said)
	Season  string `json:"season,omitempty"`
	Turn    string `json:"turn,omitempty"`
	OffText string `json:"offtext,omitempty"`
	// Weather (weather): the kind; Strength light/moderate/heavy (none: heavy); Where
	// here/near/world (none: here) and Near the zones round for near (1-5); minutes,
	// text, world/x/z as the step says
	Weather  string `json:"weather,omitempty"`
	Strength string `json:"strength,omitempty"`
	Where    string `json:"where,omitempty"`
	Near     int    `json:"near,omitempty"`
}

// GMTrigger is one row of gmtriggers.
type GMTrigger struct {
	Slot    int
	Name    string
	Enabled bool
	Scope   string
	Radius  float32
	World   int // -1: where the firing GM stands
	X, Y, Z float32
	Steps   string
	Notes   string
}

// Fixed reports whether the trigger has a place of its own.
func (t GMTrigger) Fixed() bool { return t.World >= 0 }

// Reach is a near trigger's radius: its own, or TriggerNearRadius.
func (t GMTrigger) Reach() float32 {
	if t.Radius > 0 {
		return t.Radius
	}
	return TriggerNearRadius
}

// Title is the trigger as a GM reads it: "Trigger 3 (Elemental Invasion)".
func (t GMTrigger) Title() string {
	if n := strings.TrimSpace(t.Name); n != "" {
		return fmt.Sprintf("Trigger %d (%s)", t.Slot, n)
	}
	return fmt.Sprintf("Trigger %d", t.Slot)
}

// MenuName is the name the TEST menu shows (vanilla, 0x7E08): the trigger's
// name cut to TriggerMaxName bytes on a character's edge, else "Trigger n".
func (t GMTrigger) MenuName() string {
	if n := t.ListName(); n != "" {
		return n
	}
	return fmt.Sprintf("Trigger %d", t.Slot)
}

// ListName is the name vanilla's whole list carries (0x7E36, which carries the
// slot beside it): the trigger's name cut to TriggerMaxName bytes on a
// character's edge, "" when it has none.
func (t GMTrigger) ListName() string {
	n := strings.TrimSpace(t.Name)
	for len(n) > TriggerMaxName {
		r := []rune(n)
		n = string(r[:len(r)-1])
	}
	return n
}

// ensureGMTriggers makes table gmtriggers (initSchema).
func (db *SQLiteDB) ensureGMTriggers() error {
	if _, err := db.Exec(gmTriggersSchema); err != nil {
		return fmt.Errorf("gmtriggers: %w", err)
	}
	if _, err := db.Exec(npcDeathSchema); err != nil {
		return fmt.Errorf("npcdeath: %w", err)
	}
	return nil
}

const gmTriggerCols = `slot, name, enabled, scope, radius, world, x, y, z, steps, notes`

func scanGMTrigger(sc interface{ Scan(...any) error }) (GMTrigger, error) {
	var t GMTrigger
	var enabled int
	err := sc.Scan(&t.Slot, &t.Name, &enabled, &t.Scope, &t.Radius, &t.World, &t.X, &t.Y, &t.Z, &t.Steps, &t.Notes)
	t.Enabled = enabled != 0
	t.Scope = strings.ToLower(strings.TrimSpace(t.Scope))
	return t, err
}

// GMTriggers is every row of gmtriggers, by slot.
func (db *SQLiteDB) GMTriggers() ([]GMTrigger, error) {
	rows, err := db.Query(`SELECT ` + gmTriggerCols + ` FROM gmtriggers ORDER BY slot`)
	if err != nil {
		return nil, fmt.Errorf("gmtriggers: %w", err)
	}
	defer rows.Close()
	var out []GMTrigger
	for rows.Next() {
		t, err := scanGMTrigger(rows)
		if err != nil {
			return nil, fmt.Errorf("gmtriggers: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// GMTriggerBySlot is the trigger in a slot, false when there is none.
func (db *SQLiteDB) GMTriggerBySlot(slot int) (GMTrigger, bool, error) {
	t, err := scanGMTrigger(db.QueryRow(`SELECT `+gmTriggerCols+` FROM gmtriggers WHERE slot = ?`, slot))
	if errors.Is(err, sql.ErrNoRows) {
		return GMTrigger{}, false, nil
	}
	if err != nil {
		return GMTrigger{}, false, fmt.Errorf("gmtriggers: %w", err)
	}
	return t, true, nil
}

// ParseTriggerSteps reads a steps column: a JSON array of TriggerStep, ""
// none. What a step does is lowered and trimmed.
func ParseTriggerSteps(s string) ([]TriggerStep, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	var out []TriggerStep
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Do = strings.ToLower(strings.TrimSpace(out[i].Do))
	}
	return out, nil
}

// FormatTriggerSteps writes steps as ParseTriggerSteps reads them ("" none).
func FormatTriggerSteps(v []TriggerStep) string {
	if len(v) == 0 {
		return ""
	}
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

// TriggerProblems is what keeps a trigger from running as written: a slot
// below 1, a scope or a place there is not, steps that are not a list, a step
// missing what it needs or past its bounds. It checks nothing in the database
// or the world (the GM panel's trigger_get adds that).
func TriggerProblems(t GMTrigger) []string {
	var out []string
	switch {
	case t.Slot < 1:
		out = append(out, fmt.Sprintf("slot %d: 1 or more (1 to 8 are the TEST menu's TRIGGER lines)", t.Slot))
	}
	if !containsString(TriggerScopes, t.Scope) {
		out = append(out, fmt.Sprintf("scope %q is not one of %s", t.Scope, strings.Join(TriggerScopes, ", ")))
	}
	if t.Radius < 0 {
		out = append(out, fmt.Sprintf("radius %.1f: 0 (%.0f) or more", t.Radius, TriggerNearRadius))
	}
	if t.World < -1 || t.World > 29 {
		out = append(out, fmt.Sprintf("world %d: -1 (where the GM stands) or 0 to 29", t.World))
	}
	steps, err := ParseTriggerSteps(t.Steps)
	if err != nil {
		return append(out, "its steps are not a JSON list of steps: "+err.Error())
	}
	if StartStep(steps) != nil && !t.Fixed() {
		out = append(out, "a trigger that fires itself (start) needs a place of its own (world 0 to 29)")
	}
	for i, step := range steps {
		if step.Do == TriggerRestart && step.Slot == t.Slot {
			out = append(out, fmt.Sprintf("step %d cannot restart its own trigger", i+1))
		}
		for _, failure := range step.OnFail {
			if failure.Do == TriggerRestart && failure.Slot == t.Slot {
				out = append(out, fmt.Sprintf("step %d cannot restart its own trigger on failure", i+1))
			}
		}
	}
	return append(out, StepProblems(steps)...)
}

// StartStep is the step a trigger fires itself on (Start on an awaittalk or an
// awaitnear, its first step but its locks), nil for none.
func StartStep(steps []TriggerStep) *TriggerStep {
	for i := range steps {
		if steps[i].Do == TriggerLock {
			continue
		}
		if steps[i].Start && (steps[i].Do == TriggerAwaitTalk || steps[i].Do == TriggerAwaitNear) {
			return &steps[i]
		}
		return nil
	}
	return nil
}

// StepProblems is what is wrong with a trigger's steps, each by its number.
func StepProblems(steps []TriggerStep) []string {
	var out []string
	add := func(i int, format string, a ...any) {
		out = append(out, fmt.Sprintf("step %d: ", i+1)+fmt.Sprintf(format, a...))
	}
	if len(steps) == 0 {
		out = append(out, "it has no steps: it would do nothing")
	}
	if len(steps) > TriggerMaxSteps {
		out = append(out, fmt.Sprintf("%d steps: %d at most", len(steps), TriggerMaxSteps))
	}
	for i, s := range steps {
		switch s.Do {
		case TriggerBroadcast, TriggerPopup, TriggerSay, TriggerShout:
			if strings.TrimSpace(s.Text) == "" {
				add(i, "%s says nothing (text)", s.Do)
			}
		case TriggerGive:
			if len(ParseItemCounts(s.Items)) == 0 {
				add(i, "give names no items (patternid*count)")
			}
		case TriggerVisual:
			if _, ok := ParseVisualID(s.FX); !ok {
				add(i, "visual's fx %q is not a DictID (0x1DAEB5B6)", s.FX)
			}
			if s.Seconds < 0 || s.Seconds > 30 {
				add(i, "visual's casting part %.1f s: 0 to 30", s.Seconds)
			}
		case TriggerWeather:
			if _, ok := weather.ParseKind(s.Weather); !ok || strings.EqualFold(strings.TrimSpace(s.Weather), "sandstorm") {
				add(i, "weather %q: rain, snow, sand, whiteout or clear", s.Weather)
			}
			if st := strings.TrimSpace(s.Strength); st != "" {
				if _, ok := weather.ParseStrength(st); !ok || strings.EqualFold(st, "medium") {
					add(i, "weather's strength %q: light, moderate or heavy (none: heavy)", s.Strength)
				}
			}
			if s.Minutes != 0 && (s.Minutes < 2 || s.Minutes > 120 || s.Minutes != float64(int(s.Minutes))) {
				add(i, "weather's %.1f minutes: 2 to 120, whole (0: 10)", s.Minutes)
			}
			switch strings.ToLower(strings.TrimSpace(s.Where)) {
			case "", "here", "world":
				if s.Near != 0 {
					add(i, "weather's near is for where: near")
				}
			case "near":
				if s.Near < 1 || s.Near > 5 {
					add(i, "weather's near %d: 1 to 5 zones", s.Near)
				}
			default:
				add(i, "weather's where %q: here, near or world", s.Where)
			}
			if len([]rune(s.Text)) > 200 {
				add(i, "weather's text: %d letters, 200 at most", len([]rune(s.Text)))
			}
			if s.World != nil && (*s.World < 0 || *s.World > 29) {
				add(i, "weather's world %d: 0 to 29", *s.World)
			}
		case TriggerTeleport:
			switch {
			case s.World == nil:
				add(i, "teleport names no world")
			case *s.World < 0 || *s.World > 29:
				add(i, "teleport's world %d: 0 to 29", *s.World)
			}
			if s.X == 0 && s.Z == 0 {
				add(i, "teleport's place is 0, 0")
			}
			if (s.UnlessQuest != 0 || s.UnlessStep != 0) && (!s.WakersOnly || s.UnlessQuest < 1 || s.UnlessStep < 1) {
				add(i, "teleport's quest exception needs wakers_only, a quest and a step")
			}
		case TriggerSpawn:
			if strings.TrimSpace(s.NPC) == "" {
				add(i, "spawn names no NPC")
			}
			if s.Count < 0 || s.Count > TriggerMaxSpawn {
				add(i, "spawn's count %d: 1 to %d (0 is one)", s.Count, TriggerMaxSpawn)
			}
			if s.Spread < 0 || s.Spread > TriggerMaxSpread {
				add(i, "spawn's spread %.1f: 0 to %d", s.Spread, TriggerMaxSpread)
			}
			if s.Minutes < 0 || s.Minutes > TriggerMaxMinutes {
				add(i, "spawn's stay %.1f minutes: 0 (%d) to %d", s.Minutes, TriggerDefaultStay, TriggerMaxMinutes)
			}
			if s.Engage < 0 || s.Engage > TriggerMaxMinutes {
				add(i, "spawn's engage %.1f minutes: 0 (none) to %d", s.Engage, TriggerMaxMinutes)
			}
			if len(s.Spots) > TriggerMaxSteps {
				add(i, "spawn's spots: %d, %d at most", len(s.Spots), TriggerMaxSteps)
			}
			if len(s.Patrol) > TriggerMaxSteps {
				add(i, "spawn's patrol: %d points, %d at most", len(s.Patrol), TriggerMaxSteps)
			}
			if s.Pause < 0 || s.Pause > 600 {
				add(i, "spawn's patrol pause %.1f seconds: 0 to 600", s.Pause)
			}
			if (s.PingPong || s.Pause > 0) && len(s.Patrol) == 0 {
				add(i, "spawn's pingpong and pause are a patrol's: it has no points")
			}
			if s.Untouchable && (s.Hostile || s.Attackable) {
				add(i, "spawn untouchable is neither hostile nor attackable")
			}
			if r := strings.TrimSpace(s.Reserve); r != "" && r != TriggerReserveWaker {
				add(i, "spawn's reserve %q: waker or none", s.Reserve)
			}
			if s.ReserveMinutes < 0 || s.ReserveMinutes > TriggerMaxMinutes {
				add(i, "spawn's reserveminutes %.1f: 0 (its whole stay) to %d", s.ReserveMinutes, TriggerMaxMinutes)
			}
			if s.ReserveMinutes > 0 && strings.TrimSpace(s.Reserve) == "" {
				add(i, "spawn's reserveminutes is a reserve's: it has none")
			}
			if _, ok := TriggerFaceHeading(s.Face); !ok {
				add(i, "spawn's face %q: north, northeast, east, southeast, south, southwest, west, northwest or none", s.Face)
			}
			if s.World != nil {
				if *s.World < 0 || *s.World > 29 {
					add(i, "spawn's world %d: 0 to 29", *s.World)
				}
				if s.X == 0 && s.Z == 0 {
					add(i, "spawn's place is 0, 0")
				}
			}
		case TriggerDespawn:
		case TriggerStop:
			if s.Slot < 0 {
				add(i, "stop's slot %d: 0 (every other trigger) or a trigger's", s.Slot)
			}
		case TriggerRestart:
			if s.Slot <= 0 {
				add(i, "restart needs another trigger's slot")
			}
		case TriggerWait:
			if s.Seconds <= 0 || s.Seconds > TriggerMaxWait {
				add(i, "wait %.1f s: more than 0, at most %d", s.Seconds, TriggerMaxWait)
			}
			if s.Upto != 0 && (s.Upto <= s.Seconds || s.Upto > TriggerMaxWait) {
				add(i, "wait's upto %.1f s: more than its %.1f, at most %d", s.Upto, s.Seconds, TriggerMaxWait)
			}
		case TriggerRepeat:
			if s.Count < 1 || s.Count > i {
				add(i, "repeat needs a count of preceding steps")
				break
			}
			hasWait := false
			for _, step := range steps[i-s.Count : i] {
				if step.Do == TriggerWait && step.Seconds >= 1 {
					hasWait = true
				}
				if step.Do != TriggerWait && step.Do != TriggerSpawn {
					add(i, "repeat only takes spawn and wait steps")
					break
				}
			}
			clock := false
			for _, step := range steps[:i-s.Count] {
				switch step.Do {
				case TriggerClock:
					clock = true
				case TriggerEnd:
					clock = false
				}
			}
			if !hasWait || !clock || i+1 >= len(steps) || steps[i+1].Do != TriggerEnd {
				add(i, "repeat needs a wait of at least one second, an active clock, and an end immediately after it")
			}
		case TriggerLock:
			if strings.TrimSpace(s.Lock) == "" {
				add(i, "lock names no lock")
			}
		case TriggerCooldown:
			if s.Seconds <= 0 || s.Seconds > TriggerMaxCooldown {
				add(i, "cooldown %.1f s: more than 0, at most %d (a week)", s.Seconds, TriggerMaxCooldown)
			}
			if TriggerLockName(steps) == "" {
				add(i, "cooldown keeps the trigger's lock shut: it has no lock step")
			}
		case TriggerPlace:
			if s.World == nil && !s.Dead && s.Radius <= 0 {
				add(i, "place names no place (world, x, y, z; dead; radius)")
			}
			if s.World != nil && (*s.World < 0 || *s.World > 29) {
				add(i, "place's world %d: 0 to 29", *s.World)
			}
		case TriggerClock:
			if s.Seconds <= 0 || s.Seconds > TriggerMaxMinutes*60 {
				add(i, "clock %.1f s: more than 0, at most %d", s.Seconds, TriggerMaxMinutes*60)
			}
		case TriggerEnd:
		case TriggerAwaitKill:
			if len(SplitNames(s.NPC)) == 0 {
				add(i, "awaitkill names no NPC")
			}
			if s.Count < 0 || s.Count > 1000 {
				add(i, "awaitkill's count %d: 0 (one) to 1000", s.Count)
			}
		case TriggerAwaitNear:
			if s.Radius < 0 || s.Radius > TriggerMaxSpread*5 {
				add(i, "awaitnear's radius %.1f: 0 (the run's reach) to %d", s.Radius, TriggerMaxSpread*5)
			}
		case TriggerAwaitTalk, TriggerWalk, TriggerHome, TriggerHide, TriggerRouse:
			if strings.TrimSpace(s.NPC) == "" {
				add(i, "%s names no NPC", s.Do)
			}
			if s.Do == TriggerWalk && s.X == 0 && s.Z == 0 {
				add(i, "walk's place is 0, 0")
			}
			if len(s.Points) > TriggerMaxSteps {
				add(i, "walk's route has %d points: %d at most", len(s.Points), TriggerMaxSteps)
			}
			if s.Pace < 0 || s.Pace > 30 {
				add(i, "walk's pace %.1f: 0 (the run's) to 30", s.Pace)
			}
		case TriggerAwaitDead:
		case TriggerProtect:
			if strings.TrimSpace(s.NPC) == "" {
				add(i, "protect names no NPC")
			}
			if s.Minutes < 0 || s.Minutes > TriggerMaxMinutes {
				add(i, "protect's %.1f minutes out of view after a death: 0 (none) to %d", s.Minutes, TriggerMaxMinutes)
			}
		case TriggerQuestSet:
			if s.Quest <= 0 || s.QuestStep <= 0 || s.From <= 0 {
				add(i, "questset names no quest, step and from (quest, step, from)")
			} else if s.From == s.QuestStep {
				add(i, "questset's from %d is its step: before it sets on, past it puts back", s.From)
			}
		case TriggerQuestStep:
			if s.Quest <= 0 || s.QuestStep <= 0 {
				add(i, "queststep names no quest and step (quest, step)")
			}
		case TriggerSeason:
			if strings.TrimSpace(s.Season) == "" {
				add(i, "season names no season")
			}
			switch strings.ToLower(strings.TrimSpace(s.Turn)) {
			case "", SeasonOn, SeasonOff, SeasonToggle:
			default:
				add(i, "season's turn %q: on, off or toggle (none: toggle)", s.Turn)
			}
		case TriggerSceneStrike:
			if strings.TrimSpace(s.NPC) == "" || strings.TrimSpace(s.Target) == "" || strings.EqualFold(s.NPC, s.Target) || s.Count < 0 {
				add(i, "scenestrike needs two different run actors and a nonnegative hit")
			}
		case TriggerSic:
			if strings.TrimSpace(s.Target) == "" {
				add(i, "sic names no target")
			}
		case TriggerResummon:
			if strings.TrimSpace(s.NPC) == "" {
				add(i, "resummon names no NPC to call back")
			}
			if strings.TrimSpace(s.By) == "" {
				add(i, "resummon names no NPC who calls it back (by)")
			}
			if s.Seconds < 0 || s.Seconds > TriggerMaxWait {
				add(i, "resummon's %.1f s after a death: 0 to %d", s.Seconds, TriggerMaxWait)
			}
			if s.Minutes < 0 || s.Minutes > TriggerMaxMinutes {
				add(i, "resummon's stay %.1f minutes: 0 (%d) to %d", s.Minutes, TriggerDefaultStay, TriggerMaxMinutes)
			}
		}
		if s.Start {
			first := true
			for _, o := range steps[:i] {
				if o.Do != TriggerLock {
					first = false
				}
			}
			switch {
			case s.Do != TriggerAwaitTalk && s.Do != TriggerAwaitNear:
				add(i, "start is an awaittalk's or an awaitnear's")
			case !first:
				add(i, "start is the trigger's first step (its locks before it)")
			}
		}
		if s.Keep && s.Do != TriggerAwaitKill {
			add(i, "keep is an awaitkill's")
		}
		if len(s.OnFail) > 0 && strings.TrimSpace(s.Fail) == "" && s.Do != TriggerProtect {
			add(i, "onfail is a fail's (or a protect's): the step has none")
		}
		for j, o := range s.OnFail {
			switch {
			case o.Do == TriggerRestart:
				if o.Slot <= 0 {
					add(i, "onfail's restart %d needs another trigger's slot", j+1)
				}
			case o.Do != TriggerQuestSet:
				add(i, "onfail's step %d is %q: questset or restart", j+1, o.Do)
			case o.Quest <= 0 || o.QuestStep <= 0 || o.From <= 0:
				add(i, "onfail's questset %d names no quest, step and from", j+1)
			case o.From == o.QuestStep:
				add(i, "onfail's questset %d: from %d is its step", j+1, o.From)
			}
		}
		if strings.TrimSpace(s.Fail) != "" {
			switch {
			case s.Do == TriggerProtect:
				// its clock's end with its NPC alive (the field's doc)
			case s.Do != TriggerAwaitDead && s.Do != TriggerAwaitKill && s.Do != TriggerAwaitNear:
				add(i, "fail is an awaitdead's, an awaitkill's, an awaitnear's or a protect's")
			case s.Seconds <= 0:
				add(i, "fail needs the seconds it waits")
			}
		}
		switch s.Do {
		case TriggerAwaitTalk, TriggerAwaitDead, TriggerAwaitKill, TriggerAwaitNear:
			if s.Seconds < 0 || s.Seconds > TriggerMaxMinutes*60 {
				add(i, "%s's %.1f s: 0 (for good, or the clock's) to %d", s.Do, s.Seconds, TriggerMaxMinutes*60)
			}
		case TriggerBroadcast, TriggerPopup, TriggerSay, TriggerGive, TriggerVisual, TriggerTeleport, TriggerSpawn,
			TriggerDespawn, TriggerStop, TriggerRestart, TriggerWait, TriggerRepeat, TriggerLock, TriggerPlace, TriggerClock, TriggerEnd,
			TriggerWalk, TriggerHome, TriggerHide, TriggerRouse, TriggerSic, TriggerResummon, TriggerProtect, TriggerQuestStep,
			TriggerQuestSet, TriggerWeather, TriggerSeason, TriggerSceneStrike, TriggerShout, TriggerCooldown:
		default:
			add(i, "do %q is not one of %s", s.Do, strings.Join(TriggerActions, ", "))
		}
	}
	return out
}

// SplitNames is a comma list of NPC names, trimmed, the empty ones dropped.
func SplitNames(s string) []string {
	var out []string
	for _, n := range strings.Split(s, ",") {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// npcdeath: a creature's death fires a trigger where it fell (handlers/gmtriggers.go),
// as the guides' spawn cycles have it ("Kill the Captain and a Commander will spawn"):
// a row a name (as npcclass keys one) and a trigger, by the trigger's name, chance a kill
// in percent. Only a kill a player is credited with counts, and a trigger of a lock
// already running does not fire again.
const npcDeathSchema = `
	CREATE TABLE IF NOT EXISTS npcdeath (
		name    TEXT NOT NULL,
		trigger TEXT NOT NULL,
		chance  REAL NOT NULL DEFAULT 100,
		note    TEXT NOT NULL DEFAULT '',
		source  TEXT NOT NULL DEFAULT 'gm',
		PRIMARY KEY (name, trigger)
	);`

// NPCDeathTrigger is one row of npcdeath.
type NPCDeathTrigger struct {
	Trigger string
	Chance  float64
}

// NPCDeathTriggers is table npcdeath by name (NPCClassKey).
func (db *SQLiteDB) NPCDeathTriggers() (map[string][]NPCDeathTrigger, error) {
	rows, err := db.Query(`SELECT name, trigger, chance FROM npcdeath ORDER BY name, trigger`)
	if err != nil {
		return nil, fmt.Errorf("npcdeath: %w", err)
	}
	defer rows.Close()
	out := map[string][]NPCDeathTrigger{}
	for rows.Next() {
		var name string
		var t NPCDeathTrigger
		if err := rows.Scan(&name, &t.Trigger, &t.Chance); err != nil {
			return nil, fmt.Errorf("npcdeath: %w", err)
		}
		k := NPCClassKey(name)
		out[k] = append(out[k], t)
	}
	return out, rows.Err()
}

// TriggerLockName is the lock of a trigger's steps, its first lock step's, or "".
func TriggerLockName(steps []TriggerStep) string {
	for _, s := range steps {
		if s.Do == TriggerLock {
			return strings.ToLower(strings.TrimSpace(s.Lock))
		}
	}
	return ""
}

// triggerFaces is each compass word's heading, as an NPC's facing is kept: radians
// from +z (south, 0) toward +x (east, pi/2), as entity's headingTo.
var triggerFaces = map[string]float64{
	"south": 0, "southeast": 1, "east": 2, "northeast": 3,
	"north": 4, "northwest": 5, "west": 6, "southwest": 7,
}

// TriggerFaceHeading is a spawn step's face as a heading (radians, 0 south, pi/2
// east); ok false for a word that is no compass point. An empty face is ok with
// a heading of -1: none given.
func TriggerFaceHeading(face string) (float32, bool) {
	face = strings.ToLower(strings.TrimSpace(face))
	if face == "" {
		return -1, true
	}
	eighth, ok := triggerFaces[face]
	if !ok {
		return -1, false
	}
	return float32(eighth * math.Pi / 4), true
}
