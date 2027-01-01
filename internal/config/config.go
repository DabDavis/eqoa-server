package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Config holds all server configuration.
type Config struct {
	Server ServerConfig `yaml:"server"`
	World  WorldConfig  `yaml:"world"`
	Patch  PatchConfig  `yaml:"patch"`
	Auth   AuthConfig   `yaml:"auth"`
	GM     GMConfig     `yaml:"gm"`
	Quests QuestsConfig `yaml:"quests"`
	Combat CombatConfig `yaml:"combat"`
	Mail   MailConfig   `yaml:"mail"`

	// Shards is the server list every client is sent (0x07B3): each entry a
	// game server of its own, and CLIENT lets its player pick (the user,
	// 2026-11-07: "lets add another shard"). Unset: this server alone, as
	// "Marr's Fist", on server.game_port. Every process of a set of shards
	// carries the same list, so whichever a client asks shows the same.
	Shards []ShardConfig `yaml:"shards"`
}

// MailConfig is the accounts' e-mail (internal/accountmail; the owner,
// 2026-11-15: "lets add email verification to accounts, so we can make sure
// players dont lose their account. and we can setup email password reset").
// Everything is off unless set: a server with no mail block behaves as
// before it existed.
type MailConfig struct {
	// Accounts turns the e-mail features on: the account page's E-mail tab
	// (add, change, verify, resend), the Forgot password form's e-mailed link
	// for an account with a verified address, an address asked for and
	// required where an account is made (the account pages' register and
	// STATION's Create User Name, whose pages the served station.pak trims to
	// what is needed), the GM panel's E-mail page and the reminders below.
	Accounts bool `yaml:"accounts"`

	// Enabled delivers the mail through SMTP; false logs each message
	// instead (to whom, masked, and its subject; LogBodies the whole text,
	// links included: a developer's box only).
	Enabled   bool `yaml:"enabled"`
	LogBodies bool `yaml:"log_bodies"`
	// SMTP is the relay's address (unset: 127.0.0.1:25, a local send-only
	// relay), From the sender: no default, and with Enabled the server
	// refuses to turn the e-mail on without it.
	SMTP string `yaml:"smtp"`
	From string `yaml:"from"`
	// BaseURL is the site the links name ("https://example.com"): no
	// default, and with Accounts the server turns the e-mail (and the
	// requirement) off without it, with a warning at startup. PagePath is the
	// account page on it (unset: /eqoa/password, which the web server
	// passes to the account server's /password).
	BaseURL  string `yaml:"base_url"`
	PagePath string `yaml:"page_path"`

	// RequireVerified makes a verified address every account's: before
	// RequireAfter (a date, 2006-01-02, UTC midnight) an account without one
	// plays and is reminded at each world entry and every RemindEvery (unset:
	// 30 minutes); from it on, its login is refused with the page to go to.
	// RequireAfter unset: reminded only, never refused.
	RequireVerified bool          `yaml:"require_verified"`
	RequireAfter    string        `yaml:"require_after"`
	RemindEvery     time.Duration `yaml:"remind_every"`
}

// CombatConfig is combat's settings.
type CombatConfig struct {
	// FormulaFile is the operator's damage formula file, kept on the server's
	// machine and never in the repository (docs/damage-formulas.md,
	// entity/dmgformula.go): its formulas replace the built-in damage of the
	// paths they name, reloaded when it changes and by the GM panel's
	// reload_formulas. Unset or "": the built-in damage everywhere.
	FormulaFile string `yaml:"formula_file"`

	// FormulaMode is what a loaded formula does (entity/dmgshadow.go,
	// internal/formulamode): "" or "off" the built-in damage, "live" a
	// formula's result applied, "shadow" the built-in applied and the
	// formula's figure recorded beside it in FormulaShadowLog. It only seeds
	// the shard's database row (formula_setting): a GM's /formula switch
	// overwrites it there, and a restart keeps the GM's.
	FormulaMode string `yaml:"formula_mode"`

	// FormulaShadowLog is shadow mode's private file of (built-in, formula)
	// pairs, one JSON line a hit, outside the repository and the server's log
	// (created mode 600, its directory 700; rotated to <file>.1 at
	// FormulaShadowMaxMB, unset 64). FormulaShadowSample is the share of hits
	// recorded (unset or 0: every hit).
	FormulaShadowLog    string  `yaml:"formula_shadow_log"`
	FormulaShadowSample float64 `yaml:"formula_shadow_sample"`
	FormulaShadowMaxMB  int     `yaml:"formula_shadow_max_mb"`

	// FormulaShard is this shard's name in /formula ("heirloom"), and
	// FormulaPeers the other shards' databases by their names ({live:
	// /srv/eqoa-second/eqoa.db}), whose mode a GM here may switch too (the
	// other server takes it up within seconds). Unset: this shard alone.
	FormulaShard string            `yaml:"formula_shard"`
	FormulaPeers map[string]string `yaml:"formula_peers"`

	// ResistModel is what a resist takes off elemental spell and effect
	// damage (entity/elemental.go): "elemental-2026-11-14" (unset: it), a
	// player D0 x (350-R)/350 at R 0..315 and a creature D0 x (100-R)/100 at
	// R 0..100, none at 100; or "legacy", the model before it, for a
	// rollback. Logged at the start.
	ResistModel string `yaml:"resist_model"`
	// ResistMode is the elemental model's for a player's resist:
	// "magnitude_only" (unset: every hit the reduction), "fixed_full_chance"
	// (ResistFullChance of hits land whole) or "resistance_scaled" (whole at
	// (350-R)/350). A creature's never rolls.
	ResistMode       string  `yaml:"resist_mode"`
	ResistFullChance float64 `yaml:"resist_full_chance"`
	// ResistPartial is resistance_scaled's second roll (entity/elemental.go,
	// work board 2027): a resist that fails (it holds R/350 of the time) is a
	// partial at R/350, else the hit lands whole. Refused at the start with
	// any other mode. Off unless set.
	ResistPartial bool `yaml:"resist_partial"`

	// OutgoingV2 turns on the second roll of players' melee and bow hits on
	// creatures (entity/outgoing.go), each server's own. Off (unset): the roll
	// as it was, to the number. Read at the start alone: to back it out, turn
	// it off and restart; nothing is stored.
	OutgoingV2 bool `yaml:"outgoing_v2"`
}

// QuestsConfig is the quest engine's settings (internal/handlers/quests.go).
type QuestsConfig struct {
	// NextGiverPointer false turns off the journal's pointers to a finished
	// quest's next quest at another giver (handlers/questpointers.go: "The
	// Breastplate and the Leggings: find Tilvyis S`Lynx in the south of
	// Neriak"). Unset: on.
	NextGiverPointer *bool `yaml:"next_giver_pointer"`

	// Markers is which quests show a "!" and a "?" over their NPCs' heads to
	// a client that draws them (handlers/questheadmarks.go, a GM's
	// petition 1813): "flagged" (unset) the quests of table questmarks,
	// "all" every quest (a "!" only near the player's level, as the map's),
	// "off" none and no offer made.
	Markers string `yaml:"markers"`
}

// ShardConfig is a line of the server list.
type ShardConfig struct {
	// Name is what the list shows: 31 characters at most (CLIENT's m_name
	// holds 32 with its terminator). The list is shown sorted by name.
	Name string `yaml:"name"`

	// Port is the shard's game port (UDP), reached at IP.
	Port int `yaml:"port"`

	// Recommended makes it the one a client with no home shard in the list
	// starts on, marked Recommended (VIShardInfo::FirstValid).
	Recommended bool `yaml:"recommended"`

	// IP is its public address; unset: server.server_ip.
	IP string `yaml:"ip"`

	// GMOnly leaves the entry out of the list of an account that is no GM's
	// (acctlevel 1 or more). It hides the shard, no more: what keeps others
	// out is auth.gm_only in that shard's own config.
	GMOnly bool `yaml:"gm_only"`

	// Opens is when the entry opens to every account
	// (2026-12-22T23:00:00Z, unquoted). Before it, an account not of
	// OpenEarly (none set: no GM's, nor of auth.gm_only_allow) is sent the
	// entry closed: "Unavailable", not to be picked (CLIENT's
	// VIShardInfo::IsValid), and each signed in is sent the list again when it
	// opens. It shows the shard as closed, no more: the shard's own gate is its
	// auth.gm_only, ended by auth.gm_only_until. Unset: open.
	Opens     time.Time `yaml:"opens"`
	OpenEarly []int     `yaml:"open_early"`
}

// GMConfig is the GM panel (internal/gmweb): a web page, and the same work
// for an AI agent (MCP and OpenAPI), for accounts whose acctlevel is
// MinLevel or more. Off unless Port is set.
type GMConfig struct {
	// Port is its HTTP port; 0 turns it off.
	Port int `yaml:"port"`

	// Bind is the address it listens on. Loopback by default: it is meant to
	// be reached through a proxy that adds TLS (nginx), never in the clear.
	Bind string `yaml:"bind"`

	// PublicURL is where GMs and AI clients reach it, without a trailing
	// slash ("https://example.org/eqoa/gm"): the OAuth issuer, the cookie's
	// path, and whether the cookie is Secure. Empty: http on Bind:Port, as
	// for a panel used on the machine itself.
	PublicURL string `yaml:"public_url"`

	// MinLevel is the acctlevel that may sign in (the in-game GM commands'
	// 1); AdminLevel the one for the server's own settings, raw SQL,
	// backups, a restart and other accounts' levels.
	MinLevel   int `yaml:"min_level"`
	AdminLevel int `yaml:"admin_level"`

	// RequireTOTP makes every GM enrol an authenticator app before the
	// panel does anything for them.
	RequireTOTP bool `yaml:"require_totp"`

	// LogPath is the server's log the panel shows the end of; BackupDir
	// where its database backups go.
	LogPath   string `yaml:"log_path"`
	BackupDir string `yaml:"backup_dir"`

	// SessionIdle ends a signed-in browser session left alone this long.
	SessionIdle time.Duration `yaml:"session_idle"`

	// TokenRate is how many requests a minute one API token (an AI agent's)
	// may make.
	TokenRate int `yaml:"token_rate"`

	// PreviewURL is the spell-visual preview the Spell visuals page frames
	// (eqoa-rust-client-vanilla's web/fxview.html, served with its play
	// page: "https://example.org/eqoa/play/fxview.html"): a human casting a
	// visual as 0x00B1 plays it, off the GM's own disc. Empty: no preview.
	// Its host must allow the panel to frame it (frame-ancestors).
	PreviewURL string `yaml:"preview_url"`

	// EconomyOtherDB is another shard's database file, opened read-only at
	// each read of the Economy page (gmweb/ops_economy.go), so this panel shows
	// that shard's ledger beside its own (its own panel writes it); empty:
	// this shard's alone. EconomyOtherName is what the page calls it.
	EconomyOtherDB   string `yaml:"economy_other_db"`
	EconomyOtherName string `yaml:"economy_other_name"`

	// PersonalBoards are the personal boards (database/gmboard.go,
	// gmweb/ops_boards.go): a board's name to the panel accounts that may
	// read and post it ({a GM: [a GM]}), each a private thread between
	// that GM (with the GM's AI agents, signed in as the account) and the owner's
	// sessions (cmd/workboard on the box). The panel's admins (admin_level)
	// read and post every board; no other GM reads one. Unset: no boards.
	PersonalBoards map[string][]string `yaml:"personal_boards"`

	// One panel for every shard (gmweb/forward.go; the owner, 2026-11-21: "we
	// could have both servers in 1 gm panel instead of 2 different panels").
	// ShardID is the short name this panel answers to in an operation's
	// "shard" argument ("heirloom" unset) and ShardLabel what its page's switch
	// calls it ("Heirloom" unset). OtherShards are the panels of the other
	// shards on this machine this one hands a call for them to, as the GM who
	// made it; ShardKeyFile is the key such a call must carry for this panel to
	// take it (from a loopback address alone; empty: none taken).
	ShardID    string `yaml:"shard_id"`
	ShardLabel string `yaml:"shard_label"`
	// PetitionNote is said with every petition of this shard, on the panel's
	// page and in the petition operations' answers (server_note), to whoever
	// works it, an AI agent too: how a shard whose petitions are a queue of
	// their own says so. Unset: nothing is said.
	PetitionNote string `yaml:"petition_note"`
	// ShardLike is the shard whose data this one was made from ("live"): what the
	// server does for that shard alone (its worn shields) it does here too. Chat,
	// mail and the panels go by ShardID, never by this. Unset: ShardID.
	ShardLike    string         `yaml:"shard_like"`
	OtherShards  []GMShardPanel `yaml:"other_shards"`
	ShardKeyFile string         `yaml:"shard_key_file"`

	// AccountStaff are the only accounts that may change another account
	// here (make one, its password, e-mail, ban, level, reset or lockout):
	// for a server whose accounts another shard copies. Empty: any GM, as
	// its level allows.
	AccountStaff []int `yaml:"account_staff"`

	// Wiki is a private set of pages for GMs only, served on a host name of
	// its own (gmweb/wiki*.go). Off unless Wiki.Enabled.
	Wiki GMWikiConfig `yaml:"wiki"`

	// Front puts this server's panel in a process of its own (-role panel; the
	// owner, 2026-12-22: "if you can decouple the gm panel also"): it serves
	// Port (and the wiki) with no game world, so the panel stays up while a
	// game server is down, and hands this shard's calls to the game server's
	// own panel at Front.OwnURL, which -role game serves instead (Behind).
	// Unused by a server in one process.
	Front *GMFront `yaml:"front"`
}

// GMFront is the game server's panel behind the front (GMConfig.Front).
type GMFront struct {
	// OwnURL is that panel's address on this machine: http://127.0.0.1:8086.
	OwnURL string `yaml:"own_url"`
	// KeyFile holds the key the front hands it calls with.
	KeyFile string `yaml:"key_file"`
}

// Behind is the game server's panel behind the front: on Front.OwnURL alone,
// taking the front's calls, with no public name and no wiki (the front serves
// both).
func (c GMConfig) Behind() (GMConfig, error) {
	if c.Front == nil {
		return c, errors.New("gm.front is not set")
	}
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(c.Front.OwnURL), "/"))
	if err != nil || u.Scheme != "http" || u.Path != "" {
		return c, fmt.Errorf("gm.front.own_url %q is not http://host:port", c.Front.OwnURL)
	}
	host, port, err := net.SplitHostPort(u.Host)
	if ip := net.ParseIP(host); err != nil || !(host == "localhost" || ip != nil && ip.IsLoopback()) {
		return c, fmt.Errorf("gm.front.own_url %q is not a port of this machine's own (127.0.0.1:port)", c.Front.OwnURL)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 || n == c.Port {
		return c, fmt.Errorf("gm.front.own_url %q: a port other than gm.port's (the front's)", c.Front.OwnURL)
	}
	if strings.TrimSpace(c.Front.KeyFile) == "" {
		return c, errors.New("gm.front.key_file is not set")
	}
	c.Bind, c.Port, c.PublicURL = host, n, ""
	c.ShardKeyFile = c.Front.KeyFile
	c.Wiki = GMWikiConfig{}
	c.Front = nil
	return c, nil
}

// ShardKind is the shard whose own rules this one goes by: ShardLike, else ShardID.
func (c GMConfig) ShardKind() string {
	if k := strings.TrimSpace(c.ShardLike); k != "" {
		return k
	}
	return c.ShardID
}

// GMWikiConfig is the GM-only wiki (gmweb/wiki*.go): a private set of plain
// pages, kept as checked zips in Dir and served by a listener of its own
// (Bind:Port, behind a TLS proxy on PublicURL's host) that serves nothing
// else. A GM opens it from the panel; an admin, or an account given the
// wiki's upload permission, replaces it from the panel's Wiki page or with an
// upload key. Everything is off unless Enabled, Port, PublicURL and Dir are
// all set.
type GMWikiConfig struct {
	Enabled bool `yaml:"enabled"`
	// Port is the wiki host's own listener, on gm.bind.
	Port int `yaml:"port"`
	// PublicURL is the wiki host's origin, no path ("https://wiki.example.org").
	PublicURL string `yaml:"public_url"`
	// Dir is the private folder (made mode 700) holding the versions, the
	// state file, the uploads in progress and the page log. Never inside the
	// backups, a repository or a folder a web server shares.
	Dir string `yaml:"dir"`
	// PageLogDays is how long the page log is kept (unset: 90).
	PageLogDays int `yaml:"page_log_days"`
	// KeepVersions is how many versions are kept (unset or below 5: 5).
	KeepVersions int `yaml:"keep_versions"`
	// MinFreeMB is the disk space an upload leaves free besides its own size
	// (unset: 1024).
	MinFreeMB int `yaml:"min_free_mb"`
	// UploadTimeout is the time an upload's body may take (unset: 15m).
	UploadTimeout time.Duration `yaml:"upload_timeout"`
}

// GMShardPanel is another shard's GM panel (GMConfig.OtherShards).
type GMShardPanel struct {
	// Name is its short name, as an operation's "shard" argument gives it
	// ("live"); Label what the page's switch says ("Live").
	Name  string `yaml:"name"`
	Label string `yaml:"label"`
	// URL is its panel on this machine, its own listener and not the public
	// proxy ("http://127.0.0.1:8082").
	URL string `yaml:"url"`
	// KeyFile holds the key that panel's shard_key_file holds.
	KeyFile string `yaml:"key_file"`
	// Accounts, when set, are the only accounts (by id) whose calls this panel
	// hands to that one: a server with its own staff, reached from a panel
	// whose GMs are another server's.
	Accounts []int `yaml:"accounts"`
	// NoChat keeps the two servers' chat apart: no shout, LFG post or tell
	// passes between them.
	NoChat bool `yaml:"no_chat"`
}

// ServerConfig holds network server settings.
type ServerConfig struct {
	// GamePort is the game's UDP port. AuthPort (the Station login, TCP),
	// PatchPort (the patcher's HTTP) and AccountPort (the account pages):
	// 0 starts no such listener, for a shard another process logs its players
	// in for (auth.shared_db). A key left out is its default, not 0.
	GamePort    int `yaml:"game_port"`
	AuthPort    int `yaml:"auth_port"`
	PatchPort   int `yaml:"patch_port"`
	AccountPort int `yaml:"account_port"`
	// LoginPort is the UDP port of the login connection (the server list) when
	// the login service runs on its own (-role login): 0 is 10070. The game
	// server beside it (-role game) takes another game_port, which the server
	// list (shards) names.
	LoginPort int `yaml:"login_port"`

	BindAddress string `yaml:"bind_address"`

	// ServerIP is the address the CLIENT is told to connect to. It goes into
	// the server list and into the patch XML, so it must be reachable from the
	// PS2 / PCSX2 host — not "localhost", and not necessarily BindAddress.
	ServerIP string `yaml:"server_ip"`

	// DBPath is the SQLite database file.
	DBPath string `yaml:"db_path"`

	// ReadTimeout and WriteTimeout apply to the patch server's HTTP listener.
	ReadTimeout  time.Duration `yaml:"read_timeout"`
	WriteTimeout time.Duration `yaml:"write_timeout"`

	// GCPercent is the garbage collector's GOGC: how far the heap may grow past
	// what is live before a collection (unset or 0: Go's own, 100, the variable
	// GOGC saying otherwise). A server's live heap is nearly all its NPCs, there
	// from its start: at 100 it holds about as much again of nothing, at 25 a
	// quarter, for a collection every 30 s rather than 2 minutes with six players.
	GCPercent int `yaml:"gc_percent"`

	// NoHugePages keeps the kernel from backing this process with transparent
	// huge pages (prctl PR_SET_THP_DISABLE, Linux). With THP on "always", as
	// Debian ships it, khugepaged fills every 2 MB stretch the heap has touched
	// any of, undoing what the runtime gives back: 60 MB of an idle server of 150.
	NoHugePages bool `yaml:"no_huge_pages"`

	// PprofAddr serves Go's profiler (net/http/pprof) at this address when
	// set, for finding what a slow tick spends its time on (the owner,
	// 2026-11-13: "lets look if we can fix tick spikes on the server"). Bind it
	// to loopback only (127.0.0.1:6061): it is no one else's. Empty: off.
	PprofAddr string `yaml:"pprof_addr"`

	// TickWorkers is how many goroutines the tick's per-player passes (the
	// entity channels and the view's) and the creatures' wander split across
	// under the world lock (entity/tickpar.go): 0 or unset GOMAXPROCS, at
	// least 2; 1 runs them on the tick's one thread, as before 2026-11-29.
	// The bytes sent are the same either way. EQOA_TICK_WORKERS, when set,
	// wins.
	TickWorkers int `yaml:"tick_workers"`

	// PacketLog writes the packet path's debug lines: every packet received
	// and sent, its DRDP and state channel work (internal/debuglog). Off by
	// default: about 100 lines a second a player. cmd/movereplay reads the
	// "UDP raw hex" lines, so a log for it is written with this on; a GM's
	// #packetlog turns it on or off while the server runs.
	PacketLog bool `yaml:"packet_log"`
}

// WorldConfig holds world/zone settings.
type WorldConfig struct {
	TickRate           time.Duration `yaml:"tick_rate"`
	SessionTimeoutPre  time.Duration `yaml:"session_timeout_pre"`
	SessionTimeoutGame time.Duration `yaml:"session_timeout_game"`

	// NPCText is what an NPC says when talked to, by its name: a sign post or
	// a greeter, in place of the debug box every other NPC opens.
	NPCText map[string]string `yaml:"npc_text"`

	// StartLevel is the level a new character is created at (1 when unset);
	// the level a client's creation message carries is never taken.
	// StartAllSpells gives a new character every spell its class has
	// (classspells, tools/import_class_spells.py). Both are for testing.
	StartLevel     int  `yaml:"start_level"`
	StartAllSpells bool `yaml:"start_all_spells"`
	// StartTunar is the purse a new character is created with, stored in its
	// row (database/newchar.go): unset, DefaultStartTunar (5000); 0, none.
	StartTunar *int `yaml:"start_tunar"`

	// MaxEntitySlots is the most NPCs and players (the player's own among
	// them) a client that keeps more than CLIENT's 24 may have in view
	// (handlers/entityslots.go): unset or 0 for every state channel the
	// protocol has (204), 24 for none past CLIENT's. MaxViewDistance is the
	// farthest such a client may have them looked for: unset or 0 for 1000,
	// 300 (every client's) for no farther. A PS2 always has 24 within 300.
	MaxEntitySlots  int `yaml:"max_entity_slots"`
	MaxViewDistance int `yaml:"max_view_distance"`

	// CorpseDecay is how long a creature's corpse lies when nothing empties
	// it (unset or 0: 3m); RespawnAfter how long after its corpse goes, so
	// decayed or emptied and closed, the creature comes back (unset or 0:
	// 60s). RoamRadius is how far from its spawn a creature wanders (unset or
	// 0: 70, the reference server's; below 0, none wander). entity/corpse.go, entity/roam.go.
	CorpseDecay  time.Duration `yaml:"corpse_decay"`
	RespawnAfter time.Duration `yaml:"respawn_after"`
	RoamRadius   float32       `yaml:"roam_radius"`
	// LevelSpread is how many levels a camp's creature may be under or over its row's,
	// drawn afresh at each return from a death (entity/levelroll.go; the owner,
	// 2026-12-30): 0, unset, none: every creature its row's level every life.
	LevelSpread int `yaml:"level_spread"`
	// DefensivePetsWait is whether a defensive pet fights only what has hurt it, its owner or
	// one of their group (SOE's note of March 3, 2004). Unset, false: it goes in as soon as one
	// of them attacks or a creature turns on one. entity/petwait.go.
	DefensivePetsWait bool `yaml:"defensive_pets_wait"`
	// CorpseOpenAfter is how long after its death a raid's kill's corpse is
	// its kill group's alone, then anyone's (unset or 0: 6m; below 0, always its
	// group's). entity/corpseopen.go. CorpseDecayAfter is how long a raid's kill's
	// lootable corpse lies from its death (unset or 0: 20m; at or below corpse_decay,
	// none lingers): past corpse_decay it lies on as a copy and its creature comes back
	// as before (entity/corpselinger.go).
	CorpseOpenAfter  time.Duration `yaml:"corpse_open_after"`
	CorpseDecayAfter time.Duration `yaml:"corpse_decay_after"`
	// The corpse rule outside a raid (entity/corpsesolo.go, Heirloom petition 2752):
	// CorpseDecaySolo is how long a lootable corpse of a kill not a raid's lies, its
	// creature down with it until it goes (unset or 0: 10m; below 0 the rule off, every
	// corpse under the raid's rules above); CorpseOpenAfterSolo when it is anyone's
	// (unset or 0: 7m; below 0 corpse_open_after); CorpseChecksMax how many openings put
	// its decay back to the full time (unset or 0: 10; below 0 none).
	CorpseDecaySolo     time.Duration `yaml:"corpse_decay_solo"`
	CorpseOpenAfterSolo time.Duration `yaml:"corpse_open_after_solo"`
	CorpseChecksMax     int           `yaml:"corpse_checks_max"`

	// CoachSignAll turns back on a coachman's offer to sign every stable's
	// ledger at once (handlers/coachledger.go; the user, 2026-11-06). Unset or
	// false: each ledger is signed only by talking to its own coachman (the
	// owner, 2026-11-14, petition 5114: "force people to make coach runs as
	// that was always a big part of the early game"). Ledgers already signed
	// stay signed either way.
	CoachSignAll bool `yaml:"coach_sign_all"`

	// Aggro is whether creatures attack a player on sight (entity/aggro.go):
	// unset, they do; false, none attacks first.
	Aggro *bool `yaml:"aggro"`

	// HeldGear is whether a monster spawns carrying each weapon and the shield
	// its row holds only at a chance, and shows over that the weapons and
	// shield its spawn's loot holds (entity/heldgear.go, entity/spawnlook.go;
	// the owner, 2026-11-17; jibrish, 2026-12-07): unset, on; false, every NPC
	// carries its row's and none shows its loot. What a creature holds is a look
	// alone: no corpse drops it (the held drops' keys, held_rare_one_in,
	// held_level_window, held_level_above and held_look_drops, are gone).
	// HeldWeaponChance and HeldShieldChance are the chances in percent (unset:
	// 50 and 40); HeldNamedRows how many rows a capitalised name may stand on
	// and be a named creature's, which carries its whole kit (unset: 3);
	// HeldChances a name's own chances ("gnoll scout": {weapon: 80, shield: 0}),
	// the named and the loot profiles' creatures among them.
	HeldGear         *bool                       `yaml:"held_gear"`
	HeldWeaponChance *float64                    `yaml:"held_weapon_chance"`
	HeldShieldChance *float64                    `yaml:"held_shield_chance"`
	HeldNamedRows    *int                        `yaml:"held_named_rows"`
	HeldChances      map[string]HeldChanceConfig `yaml:"held_chances"`

	// FactionAggro is whether an NPC of a faction (table npcfaction) attacks
	// and shows its face by a player's standing with it (entity/aggro.go):
	// unset, it does; false, every NPC by the rules of no faction.
	FactionAggro *bool `yaml:"faction_aggro"`

	// CreatureCrits is whether a creature of a fighting class with no class
	// template of its own crits and rampages by the roamer template's
	// (entity/genericcrit.go): unset, it does; false, only a template's
	// creatures crit, as before 2026-12-02.
	CreatureCrits *bool `yaml:"creature_crits"`

	// LowHealthRun is whether a humanoid outside the raids turns and runs from
	// its enemy at 5% of its hit points (entity/lowhealthrun.go). Unset: it
	// fights to the death.
	LowHealthRun bool `yaml:"low_health_run"`

	// Weather is whether the regional weather runs (entity/weather.go,
	// internal/weather): unset, it does; false, no engine, nothing is sent
	// and #weather says it is off.
	Weather *bool `yaml:"weather"`

	// ThrowPowerPct is what a thrown potion costs its thrower, a percent of
	// its most power (entity/potion.go, petitions 1489, 1581): unset, 10; 0, none.
	ThrowPowerPct *int `yaml:"throw_power_pct"`

	// RangedPowerPct is what a ranged weapon's shot (a bow, a throwing
	// weapon; no combat art, no spell) costs its shooter, a percent of its
	// most power (entity/rangedpower.go, petition 1581): unset, 10; 0, none.
	RangedPowerPct *int `yaml:"ranged_power_pct"`

	// The sun on a vampire (table charvampire, entity/vampire.go): it takes
	// VampireSunDamage (unset 50, the reference server's; 0 none) every
	// VampireSunInterval (unset or 0: 6s, the regeneration's tick) while its
	// client shows the sun up (6:00 to 18:00). VampireSunShade false burns it
	// under a roof too (unset: shade shelters it); VampireSunGMs false spares
	// a GM's vampire (unset: it burns as anyone's). The GM panel's settings
	// change all four while the server runs.
	VampireSunDamage   *int          `yaml:"vampire_sun_damage"`
	VampireSunInterval time.Duration `yaml:"vampire_sun_interval"`
	VampireSunShade    *bool         `yaml:"vampire_sun_shade"`
	VampireSunGMs      *bool         `yaml:"vampire_sun_gms"`

	// The lava (entity/lava.go; a GM's petition 2281, owner-approved: "Enable lava
	// damage per tick"): a player with its feet in the lava (the zone leaves' lava flag) loses
	// LavaPctMaxHP percent of its most hit points plus LavaDamage, at least 1, at once and
	// every LavaInterval (unset or 0: 3s) it stays; LavaFireResist lets its fire resistance
	// take its share as a fire spell's. No figure of the live game is known: both unset or 0,
	// the lava burns no one (the default). The dead, a GM (but in #testmode)
	// and a GM flying are never burnt.
	LavaPctMaxHP   float64       `yaml:"lava_pct_max_hp"`
	LavaDamage     int           `yaml:"lava_damage"`
	LavaInterval   time.Duration `yaml:"lava_interval"`
	LavaFireResist bool          `yaml:"lava_fire_resist"`

	// Worn items' wear in combat (entity/durability.go; jibrish, 2026-12-07): ItemWear lets a
	// creature's melee hit on a player wear its worn items, and the player's hits that land
	// wear the weapon that landed them (never a GM's, nor in duels, nor by spells or a death).
	// ItemWearArmour and ItemWearWeapon are the rates, the hit points taken a root of the
	// hit's damage (unset or 0: 1.64 and 0.92). Unset: off, nothing wears. An item's
	// condition counts whatever this says (whole to 90%, 80% at the X, a tenth X'd, 0 worn out).
	ItemWear       bool    `yaml:"item_wear"`
	ItemWearArmour float64 `yaml:"item_wear_armour"`
	ItemWearWeapon float64 `yaml:"item_wear_weapon"`

	// The towns' boon (entity/boon.go): talking to a town's announcement
	// board gives the player BoonXPPct percent of every experience award
	// (unset 200: double; 100, the boards give none) for BoonDuration of
	// play (unset or 0: 4h). The GM panel's settings change both while the
	// server runs.
	BoonXPPct    *int          `yaml:"boon_xp_pct"`
	BoonDuration time.Duration `yaml:"boon_duration"`
	// BoonTradeskills is whether the boon multiplies a tradeskill's XP too
	// (unset: true). The other bonuses count for crafting either way.
	BoonTradeskills *bool `yaml:"boon_tradeskills"`
	// BoonOG is whether the boon is for [OG] characters too (unset: false).
	BoonOG bool `yaml:"boon_og"`
	// CraftFirstMakeXP is how many times a make's XP the first make of a recipe
	// pays (unset or 0: 10; 1: no bonus). Later makes of it are not changed.
	CraftFirstMakeXP int `yaml:"craft_first_make_xp"`
	// CraftRankXP slows a tradeskill: a rank of it costs this many times 100 × its level XP
	// (0 or 1: as ever). CraftLevelCaps is the character level each craft level needs, craft
	// level 1's first (empty: any); at the highest its level allows, a craft gains nothing.
	// Slagbreath (jibrish, work board 3715, after a 2010 player's tradeskill page): weapon,
	// armor and tailoring 5, jewel 17; 1, 6, 11, 16, 21, 26, 31, 38, 41, 46.
	CraftRankXP    CraftRankXPConfig `yaml:"craft_rank_xp"`
	CraftLevelCaps []int             `yaml:"craft_level_caps"`
	// CraftProgress says in chat, after a craft that gave XP, how far the next rank is
	// (unset: false).
	CraftProgress bool `yaml:"craft_progress"`
	// QuestNoTradeNeedsTaker keeps a No Trade quest item off a corpse when no player of
	// the kill is on a step of it or may ever take a quest wanting it, by class and race
	// (handlers/questpreloot.go; unset: false, it drops for anyone).
	QuestNoTradeNeedsTaker bool `yaml:"quest_no_trade_needs_taker"`

	// What else the towns' signs give (handlers/signs.go; the server owner,
	// 2026-12-22, of Vanilla: "boon signs should only give a 0% xp rez once an
	// hour, SoW should be removed, invis should only be the same as a level
	// regular low level invis"). BoardWolf is whether a board gives its Spirit
	// of the Wolf (unset: true). BoardInvisSpell is the spell a board offers
	// (unset or 0: 700685, Superior Invisibility; 509 is the level 8
	// Invisibility). BoardReturnEvery is how long after a sign's way back to
	// where a character died it may take another (unset or 0: no wait).
	BoardWolf        *bool         `yaml:"board_wolf"`
	BoardInvisSpell  int           `yaml:"board_invis_spell"`
	BoardReturnEvery time.Duration `yaml:"board_return_every"`

	// PathSwitchTunar is what a rehabilitator takes for an ordinary path
	// changed (handlers/rehab.go); unset or 0, free. A change refused or not
	// saved takes nothing.
	PathSwitchTunar int `yaml:"path_switch_tunar"`
	// PathSwitchFree is how many a character changes free before that price is
	// asked, those it made before counted; unset or 0, none.
	PathSwitchFree int `yaml:"path_switch_free"`

	// PlayerTauntAddPct is the server's taunt rule (entity/tauntadd.go): 0 or
	// unset, taunts raise their taunter to the top of the hate and hold the
	// creature; 100 to 300, a taunt only adds hate, that percent of what it
	// added before, and a creature fights the highest. Each server's own; an
	// admin changes it while the server runs (the GM panel's settings,
	// /tauntadd in the game).
	PlayerTauntAddPct int `yaml:"player_taunt_add_pct"`

	// RaidGroupSpellsOfFour has a group spell cast in a raid reach its caster's
	// own group of four (its raid group number) alone, not the whole raid
	// (entity/raidgroupspells.go). Each server's own; read at the start.
	RaidGroupSpellsOfFour bool `yaml:"raid_group_spells_of_four"`

	// NPCACShelfPct and NPCAgiEffPct are the AC shelf and the AGI
	// effectiveness of creatures' melee on players (entity/acagi.go, work
	// #3469): 0 or unset is 100, the roll as it was. At 140 an ordinary
	// creature's AC slope is divided by 1.4 (never a training dummy's or a
	// boosted creature's); at 60 a point of AGI takes 60% of what it took
	// (ordinary and boosted creatures, never a dummy). Each server's own; an
	// admin changes them while the server runs (the GM panel's
	// update_settings).
	NPCACShelfPct int `yaml:"npc_ac_shelf_pct"`
	NPCAgiEffPct  int `yaml:"npc_agi_effectiveness_pct"`

	// NPCMeleeVariancePct is how far each of creatures' melee hits on players
	// goes either way, in percent, after AC and AGI and before the hit's floor
	// (entity/meleevary.go): 0 or unset none, at most 25. Each server's own; an
	// admin changes it while the server runs (the GM panel's update_settings).
	NPCMeleeVariancePct int `yaml:"npc_melee_variance_pct"`

	// NPCMeleeMitigation is what a player's AC and level take off creatures'
	// melee (entity/k1000.go): "" or "builtin" as before, "k1000" the K1000
	// layer. Each server's own; an admin changes it while the server runs (the
	// GM panel's update_settings).
	NPCMeleeMitigation string `yaml:"npc_melee_mitigation"`

	// RestartNotice is the line every player in the world is sent when the
	// server stops (SIGINT or SIGTERM, or the GM panel's restart), in a GM
	// broadcast's colour, RestartNoticeWait (unset or 0: 5s) before the game
	// is told the server is going (0x07C0) and goes back to its login, so it
	// can be read. Unset: no line and no wait. Neither waits with nobody in
	// the world.
	RestartNotice     string        `yaml:"restart_notice"`
	RestartNoticeWait time.Duration `yaml:"restart_notice_wait"`

	// ReportNotice false leaves out the line a login is sent on how to report
	// a bug (#bug, /bug, F3 and Support: handlers/bugreport.go); unset: sent,
	// once a session, a few seconds after the player is in the world.
	ReportNotice *bool `yaml:"report_notice"`

	// WelcomeGuide false turns the welcome guide off (handlers/welcome.go):
	// the box a character's first world entry of a UTC day asks (a guide of
	// the server, or never again on this character) and /tutorial, which then
	// says there is none. Unset: on.
	WelcomeGuide *bool `yaml:"welcome_guide"`

	// PollDB is a dedicated account poll file shared by shards. Empty disables polling.
	PollDB string `yaml:"poll_db"`

	// Campfix false turns the players' camp reports off (/campfix, /mark,
	// /markadd and /markremove: handlers/campfix.go): every one of them then
	// answers that they are off, and a GM's own /mark (gmcamps.go) is as
	// ever. Unset: on.
	Campfix *bool `yaml:"campfix"`

	// MoveCheck is what the server does with a player's report of its own
	// place (its 0x40) that its moves cannot have reached: in the air with
	// nothing under it, under the ground, through a wall, faster than its
	// speed (entity/movecheck.go). "off" takes every report, as before;
	// "log" (unset) takes every report and logs the rest ("MOVECHECK"
	// lines); "enforce" leaves the player where it last was right and moves
	// the client back; "speed" holds only the speed rule as "enforce" does
	// (a speed hack such as OpenSpeedy) and logs the rest as "log" does.
	// #movecheck changes it while the server runs.
	MoveCheck string `yaml:"movecheck"`

	// GroundZones is how many zones of the ground files stay loaded at once
	// (and as many of the walls files'), the least lately used let go past
	// it: unset or 0, every zone once read (all six worlds: 652 MB at most,
	// 2.4 MB a zone on average). A small machine may cap it; players spread
	// over more zones than it holds make the server read zones over and over
	// (internal/ground's Ground.keep).
	GroundZones int `yaml:"ground_zones"`

	// PvP lets players flag themselves for PvP with /pvp (entity/pvp.go); unset
	// or false, /pvp says it is not available and nothing else changes.
	PvP bool `yaml:"pvp"`

	// VampireFemaleBody is the body (a model id, hex "0xD7540FDA" or decimal) a
	// female vampire wears in Vampire Form (entity/illusion.go). Unset or 0: the
	// human woman's, 0x0D537335, Vampire Tserrina's look. The male form is
	// always the fledgling vampire's body. Live sets the Dawn Maiden's, 0xD7540FDA.
	VampireFemaleBody uint32 `yaml:"vampire_female_body"`

	// Jump lets players jump (entity/jump.go, handlers/jump.go): a client that
	// can (vanilla) is offered it (protocol.OpcodeJump) and jumps about 0.9 up,
	// and the movement check takes a jump's arc from it. Unset or false: nothing
	// is offered, and every rise in the air is judged as before. A PS2 cannot
	// jump and is never offered it.
	Jump bool `yaml:"jump"`

	// Heirlooms false gives no character the kept items at its login: the
	// Genie's Lamp, the Heirloom Fang of the Wolf, the Summoning Portal and
	// the Heirloom Jar of Breath (handlers/genie.go, wolffang.go,
	// summonportal.go, jarofbreath.go). Unset: given, to a
	// character holding none, while their records exist. The records, the
	// Heirloom Outfitters and the start rows are data: a server without them
	// has none in its database as well.
	Heirlooms *bool `yaml:"heirlooms"`

	// GMRewardXP makes a GM's #reward (/reward) the reward of experience: 10% more experience for 30 minutes of
	// play on the GM's target, a player (petition 5033: "LIVE ONLY NOT HEIRLOOM";
	// handlers/rewardxp.go). Set on the Live shard alone. Unset: #reward is GM's Reward, the buff of petition 1501
	// (handlers/reward.go), as before.
	GMRewardXP bool `yaml:"gm_reward_xp"`

	// OpenRaces offers at character creation, beside the game's own, the
	// froglok (race 10) and every race of table racedefs (entity/creation.go):
	// a client that can show them (vanilla) is told them before the world
	// (protocol.OpcodeCreationOffer), and the server takes them. AllClasses
	// offers every class to every race. Unset, both off: the game's races and
	// classes, as before, and a racedefs race is refused at creation. A PS2
	// creates as ever: its pages are the disc's.
	OpenRaces  bool `yaml:"open_races"`
	AllClasses bool `yaml:"all_classes"`

	// CustomClasses offers at character creation the classes of table
	// classdefs (entity/class.go: the Totemcaller), each to the races of its
	// row, to a client that can show them (vanilla answering creation's offer
	// 2), and the server takes them. Unset, off: no class past the game's
	// fifteen is made (a GM's hand aside). Heirloom only (the owner,
	// 2026-11-28: "Live never gets it"): Live has no classdefs row either.
	CustomClasses bool `yaml:"custom_classes"`

	// GukFloorMarks adds exposed-ground hatching if the optional Guk floor
	// art pack is installed. The encounter always places its cap rings.
	GukFloorMarks bool `yaml:"guk_floor_marks"`

	// SkinShades offers the game's ten races more skin shades (the owner,
	// 2026-11-11: "humans, ogres, gnomes, elfs, etc. can have dark skin like
	// erudites, erudites can have light skin like humans"): a skin row in the
	// races' options (entity/raceoptions.go) to a client that shows a game
	// race's rows beside the four (vanilla since 2026-11-11), kept in charlook
	// and told to every client that asked for the looks. Unset, off: no game
	// race has a row. A PS2 draws every character in its race's own skin.
	SkinShades bool `yaml:"skin_shades"`

	// Tattoos offers the barbarians a tattoo row (the owner, 2026-11-12: "for
	// barbarians customize character lets add tattoo toggle"): the woad the
	// disc paints on the barbarian man's faces 1 and 3, off or either pattern on
	// any barbarian face, man or woman (entity/tattoos.go), to a client that
	// draws it (answered the race options' offer 3: vanilla since 2026-11-12),
	// kept in charlook (part "tattoo") and told to every client that asked for
	// the looks. Unset, off. A PS2 draws the face the character chose.
	Tattoos bool `yaml:"tattoos"`

	// PackSlots and BankSlots are how many records the pack (worn items among
	// them, as CLIENT counts its 40) and the bank hold for a client that holds
	// more than CLIENT's 40 (vanilla), which is offered them after the first
	// character list (protocol.OpcodeItemLists, handlers/itemlists.go). Unset or
	// 40 or less: 40, nothing offered; at most 255. A PS2 always holds 40, and a
	// character with more is sent its first 40, the rest kept for it
	// (charinventory locations 2 and 3) until a client that holds them logs in.
	PackSlots int `yaml:"pack_slots"`
	BankSlots int `yaml:"bank_slots"`

	// SlotUpgradePrices sells a character more pack and bank records for tunar
	// (Gardabrish, handlers/slotupgrade.go): SlotUpgradeSize records an upgrade
	// (unset: 5), the first at the first price, the next at the next, as many
	// of each list as there are prices. Unset: none sold. Not together with a
	// grandfathered list.
	SlotUpgradeSize   int   `yaml:"slot_upgrade_size"`
	SlotUpgradePrices []int `yaml:"slot_upgrade_prices"`

	// GrandfatherPackSlots and GrandfatherBankSlots keep what characters hold
	// when pack_slots or bank_slots comes down (the server owner, 2026-11-18,
	// of Vanilla Test: "limit bank and inventory slots back to 40 each", the
	// characters already past it grandfathered; entity/itemslots.go): set above
	// the limit (the old size), a character holding more than the limit keeps
	// every item and is sent them all (a client that holds them: max(limit,
	// what it holds), at most this), but no item comes to it as a new record
	// while it holds the limit or more, so a slot it frees above the limit is
	// gone for good. Nothing is stored: what it holds is its allowance. Unset or
	// not above the limit: off, the lists exactly as without it.
	GrandfatherPackSlots int `yaml:"grandfather_pack_slots"`
	GrandfatherBankSlots int `yaml:"grandfather_bank_slots"`

	// OGPackSlots and OGBankSlots are the pack and the bank of an [OG]
	// account's sessions (world.og_accounts; the server owner, 2026-11-18, of
	// Vanilla Test: "lets make 100 inventory space in bank and pack for vanilla
	// test, but [OG] gets 40/40"; entity/itemslots.go): at most these, every
	// other session pack_slots and bank_slots. Below pack_slots (bank_slots) an
	// [OG] list is grandfathered to it: an [OG] character holding more keeps
	// every item and is sent them all, but takes no new record while it holds
	// the [OG] size or more. Unset (0): an [OG] account's lists are everyone's.
	OGPackSlots int `yaml:"og_pack_slots"`
	OGBankSlots int `yaml:"og_bank_slots"`

	// AccountBank makes the bank the account's (the server owner, 2026-11-14:
	// "make the heirloom server bank for players be account wide and increase
	// capacity to 2000"; database/accountbank.go, handlers/accountbank.go):
	// every character of an account shares its items and its tunar, and it
	// holds AccountBankSlots records (unset or 0: 2000). No client shows that
	// many (a PS2 40, vanilla bank_slots, at most 255): each is shown a page of
	// its list's size, turned with /bank (a PS2's "/t bank next"). Before it
	// is turned on, tools/account_bank_20261114.py --apply merges the
	// characters' banks (--undo puts them back). Unset: each character's own.
	AccountBank      bool `yaml:"account_bank"`
	AccountBankSlots int  `yaml:"account_bank_slots"`

	// WikiCodes turns on /wiki (a PS2's "/t wiki"; handlers/wikicode.go): a
	// player is told a single-use 16-character code, good for 10 minutes, that
	// signs that account in to the player wiki, whose own program reads the
	// codes' SHA-256 from table wikicodes. Unset: no /wiki.
	WikiCodes bool `yaml:"wiki_codes"`

	// MailPostage is the tunar the post takes for a gram that carries an item
	// or tunar (handlers/mailattach.go), on top of what it carries; a gram of
	// text alone is free. Unset or 0: none.
	MailPostage int `yaml:"mail_postage"`

	// MaxCharacters is how many characters an account may hold (the server
	// owner, 2026-11-11: "lets make max 20 for now"; entity/charslots.go,
	// handlers/charslots.go). A client whose select page lists them all and
	// scrolls (vanilla) says so in its answer to the live look's offer
	// (protocol.OpcodeLiveLook, bit 1) and is listed and may make that many;
	// every other client (a PS2, whose page holds 8) is sent the 8 most
	// recently played and may make none past 8. Unset or 0: 20; at most 64.
	MaxCharacters int `yaml:"max_characters"`

	// Capes is an equip slot of this server's own, a cape's (entity/capes.go,
	// handlers/capes.go): items of wear slot 28 worn in equip slot 22, each
	// drawn in its record's style (model) by a client that draws capes
	// (vanilla), which is offered them after the first character list
	// (protocol.OpcodeCapes) and told who in its view wears which. Every other
	// client (a PS2) is sent a cape as a plain item, never worn. Unset or
	// false: no offer, and no cape can be worn.
	Capes bool `yaml:"capes"`

	// ImportedTag shows "(Imported)" after the name of gear a character
	// transfer brought in (its record a copy at world.imported_share: database/imported.go;
	// handlers/importedtag.go). Unset, off: the copies show their bases' names.
	ImportedTag bool `yaml:"imported_tag"`

	// ServerWorlds are the slots of the worlds of the disc's own zones this
	// server offers (handlers/serverworlds.go): each built by cmd/worldbuild
	// into the worlds folder (worldN.ESF and worldN.json), for clients that
	// build it off their own disc (vanilla). Empty, none: two shards sharing a
	// worlds folder offer what each lists (the Homelands, slot 10, on the
	// Heirloom server alone).
	ServerWorlds []int `yaml:"server_worlds"`

	// ImportedShare is the share of its record's stats, procs and worn hit
	// effects that gear a transfer brought in keeps (0.85 = 85%), each copy
	// made its base again at this share at the start. Unset: 0.85.
	ImportedShare float64 `yaml:"imported_share"`

	// RockOfFreeport gives every character the Rock of Freeport
	// (handlers/rockfreeport.go): the server makes its record at its start
	// when none is so named, a character holding none is given one in its pack
	// at its login (told once in the world when the pack is full), and its Use
	// is a 2 s cast in Return Home's visual that sends its user a few steps in
	// front of Dabrish. Unset or false: none of it, and a stone held does
	// nothing. The Heirloom Test Server sets it.
	RockOfFreeport bool `yaml:"rock_of_freeport"`

	// HeirloomMarks turns on Heirloom Marks (handlers/marks.go, work board 1927): marks below 60
	// (or while reliving) for quests and kills, the Hot zones and their herald, the Heirloom
	// Keeper (the Ring of Guises, Heirloom Rank to 55, Mastery Tomes) and Relive at the
	// Rehabilitators. Unset or false: none of it. The Heirloom Test Server sets it.
	HeirloomMarks bool `yaml:"heirloom_marks"`

	// AscendedCrafting installs the Ascended variants of gem recipes on Heirloom.
	AscendedCrafting bool `yaml:"ascended_crafting"`

	// EpicAbilitySwap has the rehabilitators swap a level 60 epic's ability for another of its
	// pick (handlers/rehabepic.go): free twice a character, then a rose of renewal or tunar each
	// (rehabsettings' free_epic and price_epic). Unset or false: none of it.
	EpicAbilitySwap bool `yaml:"epic_ability_swap"`

	// FroglokRefugeeDialogue adds lines for Froglok players in Heirloom's starter quests.
	FroglokRefugeeDialogue bool `yaml:"froglok_refugee_dialogue"`

	// TestInvis turns on /testinvis, every player's safe mode
	// (handlers/safemode.go, entity/safemode.go; petition 1424): typed, no
	// creature attacks the character on sight until it is typed again, and a
	// fight it starts works as any other. Unset or false: the command says it
	// is off, and a character left in safe mode leaves it at its next login.
	// The Heirloom Test Server sets it.
	TestInvis bool `yaml:"testinvis"`

	// NoclipAccounts are the accounts (accountinfo.username, any case) whose GMs
	// may use /noclip (handlers/noclip.go; a GM's petition 1904: "a
	// high level GM only command (Just for a GM and dabs account)"): flight
	// through every wall. A GM of acctlevel 1 or more alone, and one of these.
	// Unset or empty: nobody.
	NoclipAccounts []string `yaml:"noclip_accounts"`

	// EnforcementAccounts are the accounts (accountinfo.username, any case) whose
	// GMs may /mute, /hardmute, /muteall and /suspend for up to 7 days
	// (handlers/enforcement.go): a GM of acctlevel 1 or more alone, and one of
	// these. An account of gm.admin_level always may, for longer too. Unset or
	// empty: those alone.
	EnforcementAccounts []string `yaml:"enforcement_accounts"`

	// MuteAccounts are the accounts (accountinfo.username, any case) that may
	// /mute, /hardmute, /muteall and /unmute for up to 7 days and nothing else
	// (handlers/enforcement.go): no GM's level needed, none of a GM's other
	// commands, never an account of a GM's level. Unset or empty: nobody.
	MuteAccounts []string `yaml:"mute_accounts"`

	// SuspendAccounts are the accounts (accountinfo.username, any case) that
	// may /suspend a player's account for up to 4 hours, a reason required,
	// and /unsuspend their own (handlers/enforcement.go): no GM's level needed,
	// none of a GM's other commands. Unset or empty: nobody.
	SuspendAccounts []string `yaml:"suspend_accounts"`

	// GMInvisAccounts are the accounts (accountinfo.username, any case) whose GMs
	// may use /gminvis (handlers/gminvis.go): in no other client's view, so not
	// seen, targeted or bumped into. A GM of acctlevel 1 or more alone, and one of
	// these. Unset or empty: nobody.
	GMInvisAccounts []string `yaml:"gminvis_accounts"`

	// GrpSummonAccounts are the accounts (accountinfo.username, any case) that
	// may use /grpsummon though they are no GM's (handlers/grpsummon.go; the
	// owner, 2026-11-21: "/grpsummon new GM command summons whole raid or group
	// that they are in. also give [a player] the ability to his account"): every
	// other member of the caller's group or raid brought to the caller. A GM
	// (acctlevel 1 or more) and a sub GM ("sub gms can /grpsummon", the owner,
	// the same day) may always. Unset or empty: GMs and sub GMs alone.
	GrpSummonAccounts []string `yaml:"grpsummon_accounts"`

	// GrpSummonCooldown is the seconds between one /grpsummon and the next for
	// a sub GM or an account of GrpSummonAccounts that is no GM's (a GM has none). Unset:
	// 60. 0: none.
	GrpSummonCooldown *int `yaml:"grpsummon_cooldown"`

	// MirrorNPCEditsAccounts are the accounts (accountinfo.username, any case)
	// whose GM edits of NPC rows here are written to the shard database
	// MirrorNPCDB names as well (handlers/npcmirror.go; the owner, 2026-11-14:
	// "his placements and copies should show on heirloom also"): a /place,
	// /clone or /copy makes a row there too, and a later /move, /roamer, /size
	// or /delete of such a row changes its copy. Unset or empty: nobody's.
	MirrorNPCEditsAccounts []string `yaml:"mirror_npc_edits_accounts"`

	// MirrorNPCDB is the other shard's database file for MirrorNPCEditsAccounts
	// (the Live Server's: /srv/eqoa/eqoa.db, Heirloom's). The other
	// shard's server reads the change into its world within seconds (its
	// npc_mirror_inbox). Unset: nothing is mirrored.
	MirrorNPCDB string `yaml:"mirror_npc_db"`

	// Teleporter turns on the Teleporter (handlers/teleporter.go): an NPC of
	// that name (tools/place_teleporter.py stands one beside Dabrish) sends a
	// player to every raid's way in and beside every XP camp, a box at a time,
	// for nothing. Unset or false: it says its portals are closed. The
	// Heirloom Test Server sets it.
	Teleporter bool `yaml:"teleporter"`

	// EnchanterPrice is what a Weapon Enchanter (handlers/enchanter.go) takes
	// for one aura put on a held weapon: that many of EnchanterToken (an item
	// record by name; EnchanterTokenID the record when no record has the
	// name) from the pack. Unset: 1; 0: free. EnchanterToken unset: "Holly
	// Token", the Christmas event's.
	EnchanterPrice   *int   `yaml:"enchanter_price"`
	EnchanterToken   string `yaml:"enchanter_token"`
	EnchanterTokenID int    `yaml:"enchanter_token_id"`

	// Mercs turns on the mercenaries (handlers/merc.go, entity/merc.go): a
	// Mercenary Liaison (tools/place_merc_liaisons.py stands one beside each
	// city's announcements board and Dabrish) hires one for nothing, a player
	// of any class and race of its owner's level in heirlooms, a member of its
	// group, commanded by /merc; the hire is kept until dismissed. Unset or
	// false: a liaison says nothing and /merc says mercenaries are off. The
	// Heirloom Test Server sets it.
	Mercs bool `yaml:"mercs"`

	// MercDPSReductionPct reduces outgoing damage from melee and caster
	// mercenaries and their pets on this shard. Zero keeps full damage.
	MercDPSReductionPct int `yaml:"merc_dps_reduction_pct"`

	// MercBrewSeconds is how often an alchemist merc at ease (it and its owner
	// standing, out of a fight) brews a batch of potions into its owner's
	// stock (entity/mercbrew.go); unset or 0, 5. MercBrewBatch is a batch's
	// potions; unset or 0, 20. MercBrewSettleSeconds is how long it and its
	// owner stand still before it brews; unset or 0, 3. It brews to a full
	// stack (the potion's maxstack) of each potion it uses: MercBrewStack,
	// above 0, holds each stack to that at the most. MercBrewCap, above 0, is a
	// ceiling on the whole stock besides; unset, none; 0, none brewed.
	// MercDraughtHPFloorPct is the share of its most health an alchemist merc
	// keeps when it drinks a draught for power (none that would take it
	// under); unset, 50.
	MercBrewSeconds       *int `yaml:"merc_brew_seconds"`
	MercBrewCap           *int `yaml:"merc_brew_cap"`
	MercBrewBatch         *int `yaml:"merc_brew_batch"`
	MercBrewSettleSeconds *int `yaml:"merc_brew_settle_seconds"`
	MercBrewStack         *int `yaml:"merc_brew_stack"`
	MercDraughtHPFloorPct *int `yaml:"merc_draught_hp_floor_pct"`

	// QuestXPPct is the percent of its experience a quest's step gives, for
	// a quest that is neither repeatable nor a hunt and gather (EQOA-Data's
	// HuntAndGather, all repeatable): 400 four times (a GM's petition
	// 1915, for Heirloom: "increase NON hunt and gather or repeatable quest XP
	// by 4x its current amount"). Unset, 0 or 100: as the rows say
	// (handlers/questxp.go).
	QuestXPPct int `yaml:"quest_xp_pct"`

	// Familiars turns on the familiars (handlers/familiar.go,
	// entity/familiar.go): an item of table familiars calls its familiar with a
	// cast (tools/seed_familiars.py: Healbot, sold by the Genie), and
	// /familiar dismiss sends it away. Unset or false: the item is quiet. The
	// Heirloom Test Server sets it.
	Familiars bool `yaml:"familiars"`

	// TestingHeroes turns on the Testing Heroes (entity/heroes.go,
	// handlers/heroes.go; a GM's petition 1471): every kill that gives
	// a character experience gives it 1 standing with the faction Testing Heroes
	// (20 for a raid boss), which starts at the floor, -2000, and the Testing
	// Heroes Vendor (tools/seed_testing_heroes.py stands him by the well behind
	// Dabrish, and writes the faction, his stock and its items) sells for the
	// standing above the floor. Unset or false: no kill is credited, the
	// faction window leaves the faction out and the vendor says nothing. The
	// Heirloom Test Server sets it.
	TestingHeroes bool `yaml:"testing_heroes"`

	// BugBoard is the Bug Finder Leaderboard (handlers/bugboard.go; the owner,
	// 2026-11-15: "lets add a bulletin board in freeport by the well like the
	// others with Bug Finder Leaderboard"): any NPC of that name, talked to,
	// lists the players whose bug and crash reports filed in the game are the
	// most, as the website's contributors page counts them. Unset: this
	// shard's reports alone, no shard marked, the default exclusions.
	BugBoard BugBoardConfig `yaml:"bug_board"`

	// PetHealGroup lets a magician's water pet heal its owner's group and raid
	// group (entity/petmemberheal.go; the user, 2026-11-11: "lets allow mage
	// water pets to heal other group/raid members also on heirloom server"):
	// its heals on its owner or itself (targets owner and either) land on its
	// mage (its owner, a merc's pet its merc) when below the heal's threshold,
	// else on the worst off of its side in the heal's reach (target member;
	// petitions 1819/1820). Unset
	// or false: its owner or itself, as before. The Heirloom Test Server sets it.
	PetHealGroup bool `yaml:"pet_heal_group"`

	// MobInfo shows a monster's name and level, and nothing else, when a
	// player talks to it (□, Q on vanilla's keyboard) and it has nothing to
	// say, or stands out of the talk's reach (handlers/mobinfo.go; the GM
	// a GM's petition 1459): a client that can (vanilla) is offered it
	// (protocol.OpcodeMobInfoOffer) and shows them in the target's details
	// box, a PS2 in a dialogue box. A monster is an NPC without the NPC bit,
	// alive. Unset or false: such a talk answers nothing, as before. The
	// Heirloom Test Server sets it.
	MobInfo bool `yaml:"mob_info"`

	// MobDetails answers a client's ask about a creature with its details and
	// loot chart: its name, level, class, consider colour and hit points, and
	// what its corpse can hold with each item's chance a kill, read off the
	// loot model the corpses roll (handlers/mobdetails.go; Heirloom petition
	// 3163). A client that can (vanilla: a right click on a creature) is
	// offered it (protocol.OpcodeMobDetailsOffer); not on a world.vanilla_ui
	// shard nor to an [OG] character. Unset or false: nothing is offered and
	// an ask is refused.
	MobDetails bool `yaml:"mob_details"`

	// ConLevel lets every player see a target's level (handlers/conlevel.go;
	// Live petition 5130, the owner 2026-11-15: "yes lets allow"): /con (a
	// PS2's "/t con") says "<name> is level N." of the player's target, and a
	// client that can (vanilla) is offered it (protocol.OpcodeConLevelOffer)
	// and shows the level in its target box. Unset or false: /con is an
	// unknown command and the target box the game's, as before.
	ConLevel bool `yaml:"con_level"`

	// AutoGroup opens the auto-group queue (entity/autogroup.go): a character
	// registering in the group search is asked whether to join it, and the
	// server sends group invitations between the players in it, by role, level
	// and wait. Unset or false: nothing is asked and /lfg auto is unknown.
	AutoGroup bool `yaml:"auto_group"`

	// VanillaUI is the game's own UI (handlers/vanillaui.go; the owner,
	// 2026-11-18, for the Vanilla Test shard: "disable all quality of life
	// settings like map, minimap, level display, dps meter, custom colors, the
	// character stats showing 350/500", "also no quest helper"): none of the
	// server's quality-of-life offers go (others' power, the pet's effects,
	// the buff window, the number tags, the DPS meter, the monster's details,
	// the target box's level, the quest marks, tracker and head marks), and a
	// vanilla client is told to turn off its own (protocol.OpcodeVanillaUI:
	// the map and minimap, the quest helper, the stat caps, auto-cast...).
	// Unset or false: everything as before.
	VanillaUI bool `yaml:"vanilla_ui"`

	// FollowAnyPlayer false is the game's own follow (handlers/vanillaui.go,
	// QoLFollowGroupOnly; Live petition 5400, Innoruuk: "Auto follow currently
	// allowing to auto follow people not in group"; the owner 2026-11-21: group
	// only on Live): a vanilla client is told (protocol.OpcodeVanillaUI) to
	// follow group members only, as CLIENT's ToggleFollow does. Unset or true:
	// any player can follow any player (the owner, 2026-11-11), Heirloom's.
	FollowAnyPlayer *bool `yaml:"follow_any_player"`

	// AutomationLimits holds a client to what it may do for its player by
	// itself (handlers/automation.go; jibrish, 2026-12-22, for Vanilla): it
	// casts only buffs on its player alone, buffs on its pet and alchemists'
	// recipes, and neither holds nor repeats a macro (auto target and auto loot
	// stay); a GM exempts an account by hand (set_automation_exempt). Not
	// VanillaUI: every other addition stays. Unset or false: as before.
	AutomationLimits bool `yaml:"automation_limits"`

	// SmartButton lets every account's Smart Button cast (vanilla's One-Handed
	// Mode: one press, one cast; handlers/automation.go) where AutomationLimits
	// is set. Unset, only the accounts a GM lets (set_automation_exempt,
	// smart_button, or attacks); for the others it shows the next ability. Not
	// read where AutomationLimits is unset: there it casts for everyone.
	SmartButton bool `yaml:"smart_button"`

	// AFKMinutes is how long a player goes with no walk and no new chat line
	// before what it earns is counted as unattended (entity/attend.go; the GM
	// panel's afk_xp): unset 10, 0 never. AFKLootBlock keeps corpses closed to
	// it until it walks or speaks: unset or false, only counted. Each server's
	// own; an admin changes them while the server runs (update_settings).
	AFKMinutes   *int `yaml:"afk_minutes"`
	AFKLootBlock bool `yaml:"afk_loot_block"`

	// OGAccounts turns [OG] characters on (handlers/ogaccount.go; the owner,
	// 2026-11-18, for the Vanilla Test server: "[OG] tag shows players you
	// opt-out of the QoL changes to EQOA and only use the most basic upgrades
	// like FPS, widescreen, no touchscreen, no mouse"): a new character is
	// offered the choice (characters.og, database/ogchar.go; since 2026-11-19 a
	// character's, as [HC] is, no longer an account's), and an [OG]
	// character's session has the game's own UI and its name the [OG] tag. The
	// key keeps its old name. At the first start with it, every character of
	// an account with the old accountinfo.og is made an [OG] character, once
	// (database.MigrateAccountOG). Unset or false: no choice, and an [OG]
	// character is any other here.
	OGAccounts bool `yaml:"og_accounts"`

	// MasteryCap is the most Combat Mastery points a character holds, spent and
	// unspent together (entity.MasteryCap; petition 5386: the Live shard's 1500,
	// Heirloom's 2000). Unset or 0: 2000.
	MasteryCap int `yaml:"mastery_cap"`

	// MasteryXPFlatFrom is the Combat Mastery point from which every point
	// costs that point's experience (entity.MasteryXPFlatFrom): Heirloom 1350,
	// so 1350 to 2000 each cost what the 1350th does. Unset or 0: every point
	// on the table's curve to the cap (the Live shard).
	MasteryXPFlatFrom int `yaml:"mastery_xp_flat_from"`

	// MasteryPerLevel is the most Combat Mastery points a character below the
	// level cap holds for each of its levels (entity.MasteryPerLevel; work board
	// #1816: 25, the live game's). 0: no cap by level, MasteryCap at every level
	// (Heirloom; petition 2726). Unset: 25.
	MasteryPerLevel *int `yaml:"mastery_per_level"`

	// DeathTunarPct is the share of the carried tunar a PvE death takes
	// (entity/deathtunar.go; work board #1762, the owner 2026-11-21): none at
	// a PvP death or a duel's, in a CTF arena, or from the bank. Unset: 50
	// (half, as the live game took); 0 turns it off; held to 0-100.
	DeathTunarPct *int `yaml:"death_tunar_pct"`

	// PickpocketDailyMost is the most tunar an account's characters take by
	// pickpocketing in a UTC day (entity/picklimit.go). Unset: 100000; 0: no
	// limit.
	PickpocketDailyMost *int `yaml:"pickpocket_daily_most"`

	// Hardcore is [HC] Hardcore characters (handlers/hardcore.go; the owner,
	// 2026-11-18: "lets add [HC] tag for characters. Hardcore mode chars stay
	// dead and cannot respawn"). Off unless enabled.
	Hardcore HardcoreConfig `yaml:"hardcore"`

	// PerpetualAuctions shows and sells the auction house's standing lots
	// (database/auction_perpetual.go, handlers/auction_perpetual.go): lots
	// that never end and never run out, a buy at the price filing the items
	// into the buyer's bank and leaving the lot up (the owner, 2026-11-14: the
	// crafting materials from "ilovetesters", tools/ah_materials_20261114.py).
	// Unset or false: such lots are left out of every search and refused as
	// closed. Both shards set it.
	PerpetualAuctions bool `yaml:"perpetual_auctions"`

	// CTF is capture the flag in an arena world of the server's own (entity/ctf.go, handlers/ctf.go): the
	// PvP Events herald signs players up, two teams fight over each other's banners. Off unless enabled, and
	// only with its world built and listed in ServerWorlds (its places are the built recipe's "arena").
	CTF CTFConfig `yaml:"ctf"`

	// Siege is the siege of Zentar's Keep (entity/siege.go, handlers/siege.go): capture the flag's engine and
	// numbers (each unset one capture the flag's default) in a world of its own (World, unset 15: Zentar's Keep,
	// tools/worlds/siege.json), the attackers to break the castle's gates and slay its King, the defenders to hold
	// until the time runs out; the same PvP Events herald signs players up. Off unless enabled, and only with its
	// world built and listed in ServerWorlds.
	Siege SiegeConfig `yaml:"siege"`

	// Homes are the players' homes (entity/homes.go, handlers/homes.go): a world of the server's own (World,
	// unset 13: the Homesteads, tools/worlds/homesteads.json) of which every character has its own copy, its home,
	// reached from the Real Estate Listings board beside Dabrish and /home. Off unless enabled, and only with its
	// world built and listed in ServerWorlds.
	Homes HomesConfig `yaml:"homes"`

	// Dungeons are the instanced raid dungeons (entity/dungeons.go, handlers/dungeons.go): a world of the server's
	// own (World, unset 14: the Dungeons, tools/worlds/dungeons.json) whose dungeons each raid or group enters in a
	// copy of its own, from a Dungeon Warden or /dungeon. Off unless enabled, and only with its world built and
	// listed in ServerWorlds.
	Dungeons DungeonsConfig `yaml:"dungeons"`

	// QuestMarksBelow is how many levels below the player's a quest's lowest
	// level may be for its giver's "!" on a client's map
	// (handlers/questmarks.go; a quest's name is marked once, at its nearest
	// giver, whatever this is). Unset or 0: 10, so a level 60 is shown the
	// quests for 50 and up (of the 150 or so it may take, three in five are for
	// below 50); a number, that many; -1, every quest the player may take,
	// however low.
	QuestMarksBelow int `yaml:"quest_marks_below"`
}

// DungeonsConfig is world.dungeons: the switch, the world's slot, how long an instance no one stands in stays
// open (unset: 30m) and how many may be open at once (unset: 30).
// CraftRankXPConfig is world.craft_rank_xp: a rank's XP, times 100 × level, by tradeskill.
type CraftRankXPConfig struct {
	Weapon    int `yaml:"weapon"`
	Armor     int `yaml:"armor"`
	Tailoring int `yaml:"tailoring"`
	Jewel     int `yaml:"jewel"`
	Carpentry int `yaml:"carpentry"`
	Alchemy   int `yaml:"alchemy"`
}

// BySkill is the six in the crafts' order (charcraftskills.skill).
func (c CraftRankXPConfig) BySkill() [6]int {
	return [6]int{c.Weapon, c.Armor, c.Tailoring, c.Jewel, c.Carpentry, c.Alchemy}
}

type DungeonsConfig struct {
	Enabled      bool          `yaml:"enabled"`
	HeroicMarks  bool          `yaml:"heroic_marks"`
	World        int           `yaml:"world"`
	CloseAfter   time.Duration `yaml:"close_after"`
	MaxInstances int           `yaml:"max_instances"`
	// Cap is how many players a dungeon's instance holds, its party and those added
	// (/addinstance; entity/instancemembers.go), for a dungeon with no "cap" of its
	// own (unset: 4, the heroic dungeons'); RaidCap a raid's instance's (unset: 50)
	Cap     int `yaml:"cap"`
	RaidCap int `yaml:"raid_cap"`
	// Lockout is how long a character who stood in a closed instance waits before it may enter a new instance of
	// that dungeon (entity/dungeonlockout.go; unset: 10m, 0: off)
	Lockout *ZeroDuration `yaml:"lockout"`
	// Worlds are more server worlds (built, in server_worlds) whose recipes' dungeons are served beside world's,
	// each in its own world: a dungeon whose disc zone shares a cell with another's (18, Mythic Lord Nagafen's
	// island; work board 2429). Unset: none.
	Worlds []int `yaml:"worlds"`
	// Intros maps a dungeon recipe key to an operator-authored camera scene file.
	Intros map[string]string `yaml:"intros"`
	// Music maps a dungeon recipe key to the track its instances play from a player's intro start until its
	// encounter is won (entity/arenamusic.go): a name the vanilla client carries ("xmasboss"). Unset: none.
	Music map[string]string `yaml:"music"`
}

// ZeroDuration is a duration that also reads a bare 0 (yaml reads a time.Duration only from a string such as
// "10m", so "lockout: 0" was an error).
type ZeroDuration time.Duration

// UnmarshalYAML reads a duration ("10m") or a number of seconds (0).
func (d *ZeroDuration) UnmarshalYAML(n *yaml.Node) error {
	if v, err := strconv.ParseFloat(n.Value, 64); err == nil {
		*d = ZeroDuration(time.Duration(v * float64(time.Second)))
		return nil
	}
	v, err := time.ParseDuration(n.Value)
	if err != nil {
		return fmt.Errorf("line %d: %q is not a duration (10m, 0)", n.Line, n.Value)
	}
	*d = ZeroDuration(v)
	return nil
}

// HardcoreConfig is world.hardcore (handlers/hardcore.go).
type HardcoreConfig struct {
	// Enabled offers the choice at creation (vanilla's create page; a PS2's
	// first world entry asks), draws a Hardcore character "[HC] Name" and makes
	// its first real death final. Unset or false: a Hardcore character's death
	// is any other's, its tag not drawn (the rows are kept as they are).
	Enabled bool `yaml:"enabled"`
	// Shard names this shard on the fallen heroes' page and the memorial
	// ("Heirloom", "Live"); unset: none.
	Shard string `yaml:"shard"`
	// FallLogoutSeconds is how long after its fall a Hardcore character's
	// client is sent to its login (unset or 0: 15, the respawn's wait; the
	// death camera and fade take its first 8 s).
	FallLogoutSeconds int `yaml:"fall_logout_seconds"`
	// MemorialMinLevel is the least level a Hardcore character falls at to be
	// announced to the shard and listed on the memorial and the page, where it
	// then stays when its player deletes it. Unset or 0: every fall is
	// announced and listed, until its character is deleted.
	MemorialMinLevel int `yaml:"memorial_min_level"`
	// OtherDB and OtherMark are the other shard's database (opened read-only)
	// and name, whose fallen the page at /fallen lists beside this shard's;
	// unset: this shard's alone. OtherMemorialMinLevel is that shard's
	// memorial_min_level, for its falls on the page.
	OtherDB               string `yaml:"other_db"`
	OtherMark             string `yaml:"other_mark"`
	OtherMemorialMinLevel int    `yaml:"other_memorial_min_level"`
	// SiteName is the site the fallen heroes' page names in its title and
	// footer ("example.com"); unset: none, the page speaks of "this server".
	SiteName string `yaml:"site_name"`
}

// BugBoardConfig is world.bug_board (handlers/bugboard.go).
type BugBoardConfig struct {
	// Mark is what this shard's players are marked with on the board ("Live"
	// on the Live server; unset: none, as the page leaves the Heirloom
	// server's unmarked).
	Mark string `yaml:"mark"`
	// OtherDB is the other shard's database file, opened read-only at each
	// count (at most once a minute), whose reports are counted too, its players
	// marked OtherMark; unset: this shard's alone.
	OtherDB   string `yaml:"other_db"`
	OtherMark string `yaml:"other_mark"`
	// Exclude are the accounts (accountinfo.username, any case) never listed;
	// unset: none (handlers.BugBoardExcludeDefault).
	Exclude []string `yaml:"exclude"`
	// Top is how many are listed (unset or 0: 15; at most 50).
	Top int `yaml:"top"`
}

// HomesConfig is world.homes: the players' homes' switch and their world's slot.
type HomesConfig struct {
	Enabled bool `yaml:"enabled"`
	World   int  `yaml:"world"`
}

// CTFConfig is world.ctf: capture the flag's switch, its world and its numbers. A number left unset (0) is
// its default (entity.DefaultCTFSettings; claude-notes/ctf-world-20261110.md has the table).
type CTFConfig struct {
	// Enabled turns the arena on; World is its slot (unset: 12, the Spirit Ring, tools/worlds/ring.json; 11 is the
	// Canyon of Banners, tools/worlds/arena.json; 17 the Lightwolf Vale, tools/worlds/lightwolf.json), which must be in
	// world.server_worlds.
	Enabled bool `yaml:"enabled"`
	World   int  `yaml:"world"`

	// TeamSize is the most a team holds (10); MinPerTeam the fewest a team starts with (2).
	TeamSize   int `yaml:"team_size"`
	MinPerTeam int `yaml:"min_per_team"`

	// ScoreLimit is the captures that win (3); TimeLimit the match's length from the banners going live
	// (20m): then the higher score wins and a tie is a draw.
	ScoreLimit int           `yaml:"score_limit"`
	TimeLimit  time.Duration `yaml:"time_limit"`

	// WaveEvery is how often the dead rise together at their camp (30s), WaveMinDead how long one lies dead
	// at least (5s).
	WaveEvery   time.Duration `yaml:"wave_every"`
	WaveMinDead time.Duration `yaml:"wave_min_dead"`

	// Countdown runs from enough signed up to the start (30s); Prep is in the arena before the banners go
	// live (30s); EndHold from the end to everyone sent back (15s).
	Countdown time.Duration `yaml:"countdown"`
	Prep      time.Duration `yaml:"prep"`
	EndHold   time.Duration `yaml:"end_hold"`

	// FlagReturn is how long a dropped banner lies untouched before it goes back to its stand (30s).
	FlagReturn time.Duration `yaml:"flag_return"`

	// WoundAfter is how long a carrier holds a banner before it takes WoundStep percent more from every hit,
	// as much again each further minute, at most WoundMax more (4m, 25, 200); WoundAfter below 0: never.
	WoundAfter time.Duration `yaml:"wound_after"`
	WoundStep  int           `yaml:"wound_step"`
	WoundMax   int           `yaml:"wound_max"`

	// PowerUpEvery is how long a taken power-up is gone (60s); SpeedFor how long the speed one lasts (20s).
	PowerUpEvery time.Duration `yaml:"powerup_every"`
	SpeedFor     time.Duration `yaml:"speed_for"`

	// MinLevel is the lowest level that may sign up (1); TouchReach how near a banner, a stand or a
	// power-up a player must come to touch it (5).
	MinLevel   int     `yaml:"min_level"`
	TouchReach float32 `yaml:"touch_reach"`
}

// SiegeConfig is world.siege: capture the flag's numbers that the siege reads (its score limit, banners, wounds
// and power-ups aside), and the King's and each gate's hit points (100000 and 30000; unset, those).
type SiegeConfig struct {
	CTFConfig `yaml:",inline"`
	KingHP    int `yaml:"king_hp"`
	GateHP    int `yaml:"gate_hp"`
}

// PatchConfig selects which client patch payloads the patch server hands out.
//
// The corresponding EQOA_SS_FILE / EQOA_S2_FILE environment variables still
// override these, and deliberately take precedence: swapping a payload already
// requires a restart for the client's two-pass Delete dance, so a bisect should
// never also require a rebuild or a config edit.
//
// SDFile IS DEAD. SD is not served — EQOAHDD.ELF delivers it — so the field and
// EQOA_SD_FILE steer nothing. Setting either is LOGGED by payloadOverrides
// rather than ignored: a key left in a config.yaml written before the move would
// otherwise look like it was still choosing a payload. The field is kept so an
// existing config.yaml still parses.
type PatchConfig struct {
	// Dir holds the payloads. Relative paths resolve against the working
	// directory, then against the directory containing the executable.
	Dir string `yaml:"dir"`

	// Each must be a bare filename within Dir, not a path.
	//
	// EMPTY MEANS "the built-in default", which lives beside the code that
	// knows what each payload IS — defaultSSFile / defaultS2File /
	// defaultSDFile in internal/network/tcp/patchserver.go. DefaultConfig
	// deliberately leaves all three blank rather than repeating the names:
	// while it did repeat them, its copy of sd_file drifted to "SD", the
	// retired memory-card build, and any server that simply omitted the key
	// got the one payload with no hard-disk support at all — silently, since
	// a wrong-but-readable payload logs exactly like a right one.
	SSFile string `yaml:"ss_file"`
	S2File string `yaml:"s2_file"`
	SDFile string `yaml:"sd_file"`

	// WorldsDir holds world ESFs served over HTTP to the in-game HDD stager
	// (/worlds/...), NOT to the patcher. The patcher can only ever write to
	// mc0:/BASLUS-20744EQONLINE/, and it runs before pfs0: is mounted, so a
	// world can only reach the hard disk from inside the running game.
	//
	// Kept separate from Dir on purpose: everything in Dir is offered to the
	// memory card, where a 6 MB world would not fit and has no business being.
	WorldsDir string `yaml:"worlds_dir"`

	// WorldsUDPPort is where the in-game stager fetches world chunks. It is a
	// separate listener from the patch server's HTTP port because the consumer
	// is different: the HTTP route is driven by the patcher's own client, which
	// is unloaded by the time our payload exists, so the stager speaks a
	// datagram protocol of our own instead. 0 disables it.
	WorldsUDPPort int `yaml:"worlds_udp_port"`

	// News is what STATION's news box says after Play EQOA, on the way to the
	// server list, plain text ('\n' breaks a line); unset: "Welcome to Spire.".
	// Every client reads it there, so it is the place to say the list has changed.
	News string `yaml:"news"`

	// ChangesFile is the patcher's release notes (Changes.txt, what SETUP shows
	// after a patch), read at each request so the notes change without a
	// restart. Plain text. Unset or unreadable: the built-in notes.
	ChangesFile string `yaml:"changes_file"`
}

// AuthConfig holds authentication settings.
// ServePlayerTerms is whether the account pages publish the Player Terms and
// the Privacy Notice and take acceptances: when play requires them, or ahead of
// that once the operators' address is set.
func (a AuthConfig) ServePlayerTerms() bool {
	return a.RequirePlayerTerms || strings.TrimSpace(a.PlayerTermsContact) != ""
}

type AuthConfig struct {
	// Accounts are created in the database at startup if they do not already
	// exist, with their password hashed. An existing account is left alone, so
	// editing a password here does not reset one already in the database.
	Accounts []AccountSeed `yaml:"accounts"`

	// BCryptCost is the work factor for password hashing. Valid range is 4-31;
	// anything outside it falls back to bcrypt's default of 10.
	BCryptCost int `yaml:"bcrypt_cost"`

	// AllowAutoRegister makes an unknown username register itself on first
	// login, adopting the password it presented. Convenient for a private
	// server; it means anyone who can reach the auth port can claim any name
	// that is not already taken.
	//
	// It also governs accounts that exist with no password set at all — those
	// were created by the UDP path before password checking existed, and are
	// adopted the same way by the next login that supplies one.
	AllowAutoRegister bool `yaml:"allow_auto_register"`

	// OGChoice is RETIRED (2026-11-19): it offered an [OG] ACCOUNT where
	// accounts are made (the account pages' Register, STATION's Create
	// Account). [OG] is now a character's, chosen when the character is new
	// (world.og_accounts, database/ogchar.go), so no account page offers it
	// whatever this says. Still read, so a config that sets it loads; the
	// server logs that it is ignored.
	OGChoice bool `yaml:"og_choice"`

	// RequireTCPLogin makes the UDP handlers refuse a username that has not
	// completed a TCP login recently. Without it, password checking is
	// decorative: the UDP path takes the username from the packet, so a client
	// can skip the auth server entirely and name any account.
	RequireTCPLogin bool `yaml:"require_tcp_login"`
	// RequirePlayerTerms applies the EQOA Classic account agreement to every game login.
	RequirePlayerTerms bool `yaml:"require_player_terms"`
	// PlayerTermsContact is the operators' email address. The Player Terms
	// (1.6 on) and the Privacy Notice give it for rights notices, questions
	// and privacy requests. Required with RequirePlayerTerms wherever the
	// account pages run: the server will not start without it. Set alone, it
	// publishes the pages and takes acceptances while play stays open to all
	// (ServePlayerTerms).
	PlayerTermsContact string `yaml:"player_terms_contact"`

	// TicketTTL is how long a completed TCP login stays valid for the UDP
	// handshake. It needs to cover a human sitting on the server-select and
	// character-select screens.
	TicketTTL time.Duration `yaml:"ticket_ttl"`

	// OneLogin refuses a login while the same account, or (for a client that
	// is not exempt) the same address, already has a live session in the
	// game: the first window keeps playing, and multiboxing is stopped. Off,
	// an account and an address may play several windows; a character is in
	// one window at a time either way (a second window of its account
	// choosing it takes it over, entity/takeover.go; another account's is
	// refused: HandleSelectedChar).
	OneLogin bool `yaml:"one_login"`

	// OneLoginExempt lists addresses (IPs or CIDR prefixes) the address rule
	// does not apply to: the operators' own, and the web relay's, through
	// which every browser player arrives (wsrelay limits those itself, by the
	// page's address). Loopback and server.server_ip are always exempt. The
	// account rule applies to everyone.
	OneLoginExempt []string `yaml:"one_login_exempt"`

	// RelayLookup is wsrelay's -lookup listener ("http://127.0.0.1:8792"):
	// asked which page is behind a relayed login or session, so the address
	// rule sees a browser player's own address. Empty: relayed players share
	// the relay's address, and it must then be exempt (server_ip is).
	RelayLookup string `yaml:"relay_lookup"`

	// RelayAddrs are the source addresses the relay reaches this server from
	// (default: loopback and server.server_ip).
	RelayAddrs []string `yaml:"relay_addrs"`

	// BrowserCharacters is the most of an account's characters in the game
	// through the web relay at once (0: no limit). A native client is not
	// counted. It needs relay_lookup, which says relayed players are named.
	BrowserCharacters int `yaml:"browser_characters"`

	// AccountCharacters is the most of an account's characters in the game at
	// once, whatever their clients (0: no limit; handlers/browserlimit.go).
	AccountCharacters int `yaml:"account_characters"`

	// SharedDB is another shard's database, whose accountinfo is the accounts
	// of this one too (database.AccountMirror): this server's own table is a
	// copy of it, refreshed as a player signs in and every SharedRefresh
	// (unset or 0: 10 s), never written back. With it set a client signs in
	// here by what its handshake's token carries, every time (its password's
	// field, or a login token found in that database): no login ticket comes
	// from another process, and none is made here. Read
	// only; empty on the shard that owns the accounts.
	SharedDB      string        `yaml:"shared_db"`
	SharedRefresh time.Duration `yaml:"shared_refresh"`

	// GMOnly makes this server a GM's alone: every other account is refused at
	// its sign-in, at character select, at a creation and at entering the
	// world, whatever client or address it comes from, and one whose GM level
	// is taken away while it plays is sent out. The level is accountinfo's
	// (with shared_db, the shared accounts'). It needs require_game_login.
	GMOnly bool `yaml:"gm_only"`

	// GMOnlyUntil ends gm_only at this time (2026-12-22T23:00:00Z, unquoted):
	// from it on every account may sign in and play, with no restart. Unset:
	// gm_only holds.
	GMOnlyUntil time.Time `yaml:"gm_only_until"`

	// GMOnlyAllow are accounts (by id) a gm_only server lets in besides GMs',
	// as players with no GM rights, and that are sent the server list's
	// GM-only entries too. The list is sent by the server a client signed in
	// to, so each server that sends it needs the ids.
	GMOnlyAllow []int `yaml:"gm_only_allow"`

	// StaffAccounts, when set, are the only accounts (by id) whose GM level
	// counts on this server: every other reads as a player, whatever its
	// level. For a public server whose accounts, levels and all, are another's
	// (shared_db), whose testers and GMs have no powers here. Empty: every
	// account's own level.
	StaffAccounts []int `yaml:"staff_accounts"`

	// PasswordURL is the account pages' password page as players reach it
	// ("example.com/eqoa/password"), named by the line the
	// world says to an account whose password is a temporary one a GM set
	// (handlers.PasswordTempNotice); empty: "the account website's Change
	// password page".
	PasswordURL string `yaml:"password_url"`

	// BindAddress is the address the account server (server.account_port:
	// the account pages, register, password and e-mail) listens on, e.g.
	// "127.0.0.1" when only a reverse proxy on the same machine reaches it.
	// Empty: every address, as before (server.bind_address is not used here,
	// so that setting it for the game ports changes nothing for the pages).
	BindAddress string `yaml:"bind_address"`
}

// AccountSeed is a pre-registered account.
type AccountSeed struct {
	Username string `yaml:"username"`
	Password string `yaml:"password"`
}

// DefaultConfig returns a Config with sensible defaults.
func DefaultConfig() *Config {
	return &Config{
		Server: ServerConfig{
			GamePort:     10070,
			AuthPort:     9735,
			PatchPort:    7000,
			AccountPort:  8080,
			BindAddress:  "0.0.0.0",
			ServerIP:     "127.0.0.1",
			DBPath:       "eqoa.db",
			ReadTimeout:  5 * time.Second,
			WriteTimeout: 5 * time.Second,
		},
		World: WorldConfig{
			TickRate:           100 * time.Millisecond, // 10 Hz
			SessionTimeoutPre:  45 * time.Second,
			SessionTimeoutGame: 2 * time.Second,
		},
		Patch: PatchConfig{
			// The three payload names are left empty on purpose; see
			// PatchConfig. The patch server's own defaults answer for them.
			Dir:           "patches",
			WorldsDir:     "worlds",
			WorldsUDPPort: 7003,
		},
		GM: GMConfig{
			Bind:        "127.0.0.1",
			MinLevel:    1,
			AdminLevel:  2,
			LogPath:     "gameserver.log",
			BackupDir:   "backups",
			SessionIdle: 2 * time.Hour,
			TokenRate:   240,
		},
		Auth: AuthConfig{
			BCryptCost: 10,
			// Defaults suit a private server on a trusted LAN: names register
			// themselves, but a UDP client still has to have logged in.
			AllowAutoRegister: true,
			RequireTCPLogin:   true,
			TicketTTL:         15 * time.Minute,
			OneLogin:          true,
		},
	}
}

// Load reads configuration from a YAML file.
func Load(path string) (*Config, error) {
	cfg := DefaultConfig()

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("failed to parse config file: %w", err)
	}

	return cfg, nil
}

// LoadOrDefault loads config from path, or returns defaults if file doesn't exist.
func LoadOrDefault(path string) (*Config, error) {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return DefaultConfig(), nil
	}
	return Load(path)
}

// Save writes the configuration to a YAML file.
func (c *Config) Save(path string) error {
	data, err := yaml.Marshal(c)
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}

	if err := os.WriteFile(path, data, 0644); err != nil {
		return fmt.Errorf("failed to write config file: %w", err)
	}

	return nil
}

// HeldChanceConfig is a name's own held gear chances (world.held_chances), in
// percent; one left out is the world's.
type HeldChanceConfig struct {
	Weapon *float64 `yaml:"weapon"`
	Shield *float64 `yaml:"shield"`
}

// DefaultStartTunar is a new character's purse when world.start_tunar is unset.
const DefaultStartTunar = 5000

// StartingTunar is world.start_tunar, DefaultStartTunar when unset; never below 0.
func (w WorldConfig) StartingTunar() int {
	if w.StartTunar == nil {
		return DefaultStartTunar
	}
	return max(0, *w.StartTunar)
}
