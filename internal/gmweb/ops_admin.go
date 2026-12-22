package gmweb

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/eqoa/server/internal/config"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/handlers"
	"github.com/eqoa/server/internal/tauntadd"
)

// The audit log and its reverts; the server's own settings; raw SQL; database
// backups; the server's log; a restart.

func (s *Server) registerAdminOps() {
	s.addOp(&Op{
		Name: "audit_log", Title: "The audit log", Scope: scopeRead, Core: true,
		Description: "Every change made through the panel, by an agent, by a GM command in the game or by a data tool, newest " +
			"first: who, through what, when, why (the petition or camp report its words name), what thing (its name, table and " +
			"row id), and for a changed row only the fields that changed, before and after (changes). Every filter given must " +
			"hold. Who: username (exactly), who (any part of the name, the agent's, the tool's, or a source), source, tool. " +
			"What: table (or several by commas), group, action (added, changed, deleted, reverted: undone since, revert: undoes " +
			"another; or a raw action: insert, update, delete, live, account, settings, sql, login, token, security, backup, " +
			"snapshot, server), name (the start of a word of the thing's name: an NPC's, an item's, a spell's, a character's, its old " +
			"name too: bat finds a bat and Bat Meat, not combat), row_id (the row's id or an id it refers to: an NPC's respawn row by the NPC's id), key, world. When: since " +
			"and until (a date, 2026-11-12, or an RFC 3339 time; a date until is its whole day). Why: petition, camp_report, " +
			"board_entry (a number; -1 any). search is free text in the line's words and rows. preset is a named filter put " +
			"on top: npcs_deleted, npcs_added, npcs_changed, items_added, items_changed, items_given, spells_changed, " +
			"loot_changed, camp_reports, petitions, reverts, reverted, today (UTC). counts: also how many lines each choice " +
			"of kind, source, group, table, who and tool would give with the other filters held, and each preset's total.",
		Input: obj(map[string]any{
			"username":    str("only this account's lines (its name exactly, any case)"),
			"who":         str("any part of the GM's name, the agent's (Claude, Codex), the tool's (a script, a game command), or a source"),
			"source":      strEnum("what wrote the line: panel (a person on the page), agent (an AI agent as a GM), game (a GM command in the game), tool (a data tool, a shell)", sourcePanel, sourceAgent, sourceGame, sourceTool),
			"tool":        str("any part of the tool's name (ct_trials_20261111.py, workboard), a game command (/clone, #reward) or an agent's name"),
			"table":       str("only changes to this table (several: by commas)"),
			"group":       strEnum("only changes to this group of tables", groupNames()...),
			"action":      str("added, changed, deleted, reverted (undone since), revert (undoes another), or a raw action"),
			"name":        str("the start of a word of the thing's name (an NPC's, an item's, a spell's, a quest's, a character's): bat finds a bat, not combat"),
			"row_id":      integer("the row's id, or an id it refers to (an NPC's id finds its respawn, wander and path rows too)"),
			"key":         freeObject("only changes to this row (its whole key)"),
			"world":       integer("only rows in this world (0 Tunaria, 1 Rathe, 2 Odus, 3 Lavastorm, 4 Plane of Sky, 5 Secrets, ...): NPCs, characters, marks"),
			"since":       str("from this date (2026-11-12) or time (RFC 3339) on"),
			"until":       str("up to this date (its whole day) or time"),
			"petition":    integer("only lines whose words name this petition; -1 any petition"),
			"camp_report": integer("only lines of this camp report; -1 any"),
			"board_entry": integer("only lines naming this work board entry; -1 any"),
			"search":      str("text in the line's words or its rows"),
			"today":       str("the reader's own midnight as an RFC 3339 time, for the today preset (else midnight UTC)"),
			"preset":      strEnum("a named filter, put on top of the rest", presetNames()...),
			"counts":      boolean("also count what each filter's choices would give, and each preset"),
			"limit":       integer("default 50, at most 500"),
			"offset":      integer("entries to skip"),
		}),
		Handler: func(c *opCtx) (any, error) {
			var req struct {
				auditFilter
				Key map[string]any `json:"key"` // the row's key; shadows auditFilter's text form
			}
			if err := c.decode(&req); err != nil {
				return nil, err
			}
			f := req.auditFilter
			if req.Key != nil {
				f.Key = keyText(req.Key)
			}
			f.hideSQL = !c.a.Admin
			if c.a.limited() {
				// below a GM: its roles' tables alone, others' lines without who
				f.tables = c.a.readTables()
				f.limited = true
				if len(f.tables) == 0 {
					return nil, notOurs(nil, "the audit log")
				}
			}
			list, total, counts, busy, err := c.s.auditQueryIndexed(f)
			if err != nil {
				return nil, err
			}
			if c.a.limited() {
				for i := range list {
					limitedAuditEntry(c.a, &list[i])
				}
			}
			out := map[string]any{"entries": list, "total": total}
			if counts != nil {
				out["counts"] = counts
			}
			if busy {
				// the first read after a start on a big log: the filters see
				// the lines indexed so far
				var done, all int64
				c.s.d.DB.QueryRow(`SELECT COUNT(*) FROM gm_audit_facets`).Scan(&done)
				c.s.d.DB.QueryRow(`SELECT COUNT(*) FROM gm_audit`).Scan(&all)
				out["indexing"] = map[string]any{"indexed": done, "lines": all}
			}
			return out, nil
		},
	})
	s.addOp(&Op{
		Name: "revert_change", Title: "Revert a change", Scope: scopeWrite, Destructive: true, Core: true,
		Description: "Undo a row change from the audit log by its id: an added row is deleted, a deleted row put " +
			"back, a changed row's columns set back. Refused when the row has changed since (force overrides). The " +
			"revert is itself logged and can be reverted. dry_run shows it and changes nothing.",
		Input: obj(map[string]any{
			"id":      integer("the audit entry"),
			"force":   boolean("revert even if the row changed since"),
			"dry_run": boolean("show, change nothing"),
		}, "id"),
		Handler: func(c *opCtx) (any, error) {
			var req struct {
				ID     int64
				Force  bool
				DryRun bool `json:"dry_run"`
			}
			if err := c.decode(&req); err != nil {
				return nil, err
			}
			return c.s.revert(c.a, req.ID, req.Force, req.DryRun)
		},
	})
	s.addOp(&Op{
		Name: "get_settings", Title: "Server settings", Scope: scopeRead,
		Description: "The settings a GM panel can change while the server runs (npc_text: what NPCs say by name; " +
			"start_level and start_all_spells for new characters; allow_auto_register: whether an unknown name " +
			"registers itself at login; vampire_sun_damage, vampire_sun_interval (seconds), vampire_sun_shade and " +
			"vampire_sun_gms: what the sun does to a vampire by day; boon_xp_pct and boon_minutes: the boon a town's " +
			"announcement board gives whoever talks to it, its experience and its time of play; player_taunt_add_pct: " +
			"this server's taunt rule, 0 the taunts' raise to the top and hold, 100-300 the percent of its hate a taunt " +
			"adds, nothing more; npc_ac_shelf_pct and npc_agi_effectiveness_pct: creatures' melee on players, the " +
			"percent an ordinary creature's AC slope is divided by and the percent of its AGI slope a point of AGI " +
			"takes, 100 as before; npc_melee_variance_pct: how far each of creatures' melee hits on players goes either " +
			"way, in percent, 0 none; npc_melee_mitigation: what a player's AC and level take off creatures' melee, " +
			"builtin as before or k1000; afk_minutes and afk_loot_block: when a player counts as away (afk_xp), and whether " +
			"corpses stay closed to it), and the rest of the configuration, read-only.",
		Handler: func(c *opCtx) (any, error) { return c.s.settingsView(), nil },
	})
	s.addOp(&Op{
		Name: "update_settings", Title: "Change server settings", Scope: scopeAdmin,
		Description: "Change the live settings: they apply at once and are written to config.yaml (backed up " +
			"first), so a restart keeps them. npc_text replaces the whole map: read it with get_settings first.",
		Input: obj(map[string]any{
			"npc_text":             freeObject("NPC name -> what it says when talked to (the whole map)"),
			"start_level":          integer("a new character's level, 1-60"),
			"start_all_spells":     boolean("a new character gets every spell of its class"),
			"allow_auto_register":  boolean("an unknown name registers itself at login"),
			"vampire_sun_damage":   integer("what the sun takes off a vampire (table charvampire) each tick while its client shows the sun up (6:00-18:00), 0-100000; 0 none"),
			"vampire_sun_interval": integer("seconds between the sun's ticks on a vampire, 1-3600 (6: the regeneration's tick, Sandstorm's)"),
			"vampire_sun_shade":    boolean("anything over a vampire (a roof, a floor above, a cave's or a cavern's rock, a big tree's crown) shelters it"),
			"vampire_sun_gms":      boolean("a GM's vampire burns too (false spares it)"),
			"boon_xp_pct": integer("the percent of every experience award (kills, quests) a town's boon gives while " +
				"it lasts, 100-1000 (200: double); 100, the boards give none. Counts at once for every boon on"),
			"boon_minutes": integer("how long a board's boon lasts, in minutes of play, 1-10080 (240: four hours); " +
				"for the boons given after the change"),
			"player_taunt_add_pct": integer("this server's taunt rule (an admin's; this server alone): 0, taunts raise " +
				"their taunter to the top of the hate and hold the creature (as before); 100-300, every taunt only adds " +
				"that percent of the hate it gave, and a creature fights the highest hate. At once, for later taunts; " +
				"hate already built up stays. Told to the GMs in the game; 0 sets it back"),
			"npc_ac_shelf_pct": integer("this server's AC shelf for ordinary creatures' melee on players, 100-400: " +
				"the percent the AC slope (what a point of AC takes off a creature's hit) is divided by, so 140 asks 1.4 " +
				"times the AC for the same hit. Never a training dummy's or a boosted creature's (melee_pct above 100), " +
				"a pet's or a merc's; floors, widths, DEF/OFF mods and the balance unchanged. At once, for the next hit; " +
				"100 sets it back"),
			"npc_agi_effectiveness_pct": integer("this server's AGI effectiveness against creatures' melee on players, " +
				"10-200: the percent of its archetype's AGI slope a point of the player's AGI takes off a creature's hit " +
				"(60: a tank's 0.305 is 0.183). Ordinary and boosted creatures, never a training dummy, a pet's or a " +
				"merc's. At once, for the next hit; 100 sets it back"),
			"npc_melee_variance_pct": integer("how far each of creatures' melee hits on players goes either way on this " +
				"server, in percent, 0-25 (5: 95% to 105%), after AC and AGI and before the hit's floor: the average holds " +
				"and a floored hit is still its floor. Where the damage formula is live, after it. Never a training dummy's or a template's fixed melee, a pet's or a " +
				"merc's. At once, for the next hit; 0 sets it back"),
			"npc_melee_mitigation": str("what a player's AC and level take off creatures' melee on this server: " +
				"\"builtin\", the roll's AC slope and the con's share; \"k1000\", both replaced by the stronger of the " +
				"armour's share (1000 AC halves a hit, 90% off at most) and the level's (95% off ten levels below the " +
				"player), a curated raid boss's by armour alone. The AC shelf counts for nothing under k1000. At once, " +
				"for the next hit; builtin sets it back"),
			"afk_minutes": integer("how long a player goes with no walk and no new chat line before it counts as away, 0-240 " +
				"minutes, 0 never: what it then earns is listed by afk_xp. At once"),
			"afk_loot_block": boolean("true: a player away opens no corpse, nor does its merc, until it walks or speaks; an " +
				"unlooted corpse keeps its creature down for its whole ten minutes. false: only listed. At once"),
		}),
		Handler: func(c *opCtx) (any, error) {
			var req struct {
				NPCText           map[string]string `json:"npc_text"`
				StartLevel        *int              `json:"start_level"`
				StartAllSpells    *bool             `json:"start_all_spells"`
				AllowAutoRegister *bool             `json:"allow_auto_register"`
				vampireSunChange
				boonChange
				afkChange
				TauntAdd   *int    `json:"player_taunt_add_pct"`
				ACShelf    *int    `json:"npc_ac_shelf_pct"`
				AgiEff     *int    `json:"npc_agi_effectiveness_pct"`
				Variance   *int    `json:"npc_melee_variance_pct"`
				Mitigation *string `json:"npc_melee_mitigation"`
			}
			if err := c.decode(&req); err != nil {
				return nil, err
			}
			return c.s.updateSettings(c.a, req.NPCText, req.StartLevel, req.StartAllSpells, req.AllowAutoRegister, req.vampireSunChange,
				req.boonChange, req.afkChange, req.TauntAdd, req.ACShelf, req.AgiEff, req.Variance, req.Mitigation)
		},
	})
	s.addOp(&Op{
		Name: "sql_query", Title: "Run a read-only SQL query", Scope: scopeAdmin,
		Description: "Run one SELECT (or WITH, PRAGMA, EXPLAIN) on the database, read-only, at most 5 s and 1000 " +
			"rows: for questions the other operations do not answer. An admin only.",
		Input: obj(map[string]any{"sql": str("one read-only statement"), "limit": integer("rows, default 200, at most 1000")}, "sql"),
		Handler: func(c *opCtx) (any, error) {
			var req struct {
				SQL   string
				Limit int
			}
			if err := c.decode(&req); err != nil {
				return nil, err
			}
			return c.s.sqlQuery(c, req.SQL, req.Limit)
		},
	})
	s.addOp(&Op{
		Name: "sql_execute", Title: "Run SQL that changes things", Scope: scopeAdmin, Destructive: true,
		Description: "Run statements that change the database (UPDATE, INSERT, DELETE, ALTER...), in one transaction, " +
			"after a backup of the whole database. The audit log keeps the statements but not the rows, so revert " +
			"is by the backup. Prefer the row operations, which are revertible. NPCs changed this way reach the world " +
			"with reload_npcs. An admin only. " + whyHelp,
		Input: obj(whyProps(map[string]any{
			"sql":    str("the statements"),
			"backup": boolean("back the database up first (default true)"),
		}), "sql"),
		Handler: func(c *opCtx) (any, error) {
			var req struct {
				SQL    string
				Backup *bool
				WhyArgs
			}
			if err := c.decode(&req); err != nil {
				return nil, err
			}
			why, err := req.detail()
			if err != nil {
				return nil, err
			}
			backup := req.Backup == nil || *req.Backup
			return c.s.sqlExecute(c, req.SQL, backup, why)
		},
	})
	s.addOp(&Op{
		Name: "create_backup", Title: "Back the database up", Scope: scopeAdmin,
		Description: "Write a consistent copy of the whole database (SQLite VACUUM INTO) to the backup directory.",
		Input:       obj(map[string]any{"label": str("a word for the file name")}),
		Handler: func(c *opCtx) (any, error) {
			var req struct{ Label string }
			if err := c.decode(&req); err != nil {
				return nil, err
			}
			path, size, err := c.s.backup(req.Label)
			if err != nil {
				return nil, err
			}
			c.s.audit(c.a, "backup", "", nil, nil, nil, "backed the database up to "+path)
			return map[string]any{"path": path, "bytes": size}, nil
		},
	})
	s.addOp(&Op{
		Name: "list_backups", Title: "Database backups", Scope: scopeAdmin,
		Description: "The database backups the panel made, and the older eqoa.db.bak-* copies beside the database.",
		Handler:     func(c *opCtx) (any, error) { return c.s.listBackups() },
	})
	s.addOp(&Op{
		Name: "server_log", Title: "The server's log", Scope: scopeRead,
		Description: "The end of the game server's log: logins, chat commands, errors. filter keeps the lines " +
			"containing it (any case).",
		Input: obj(map[string]any{
			"lines":  integer("how many lines, default 200, at most 2000"),
			"filter": str("only lines containing this"),
		}),
		Handler: func(c *opCtx) (any, error) {
			var req struct {
				Lines  int
				Filter string
			}
			if err := c.decode(&req); err != nil {
				return nil, err
			}
			return c.s.tailLog(req.Lines, req.Filter)
		},
	})
	s.addOp(&Op{
		Name: "restart_server", Title: "Restart the server", Scope: scopeAdmin, Destructive: true,
		Description: "Save every player as at a logout and start the server again (about ten seconds; everyone " +
			"in the game is disconnected and logs in again). confirm must be \"restart\".",
		Input: obj(map[string]any{"confirm": str("the word restart")}, "confirm"),
		Handler: func(c *opCtx) (any, error) {
			var req struct{ Confirm string }
			if err := c.decode(&req); err != nil {
				return nil, err
			}
			if req.Confirm != "restart" {
				return nil, badRequest(`confirm must be "restart"`)
			}
			if c.s.d.Restart == nil {
				return nil, badRequest("this server cannot restart itself")
			}
			c.s.audit(c.a, "server", "", nil, nil, nil, "restarted the server")
			go func() {
				time.Sleep(500 * time.Millisecond) // the answer goes out first
				if err := c.s.d.Restart(); err != nil {
					c.s.audit(c.a, "server", "", nil, nil, nil, "the restart failed: "+err.Error())
				}
			}()
			return map[string]any{"restarting": true}, nil
		},
	})
}

// settingsNow is the live settings' values.
func (s *Server) settingsNow() map[string]any {
	rules := database.NewCharacterRules{}
	if s.d.Characters != nil {
		rules = s.d.Characters.NewCharacterRules()
	}
	var auto bool
	if s.d.AutoRegister != nil {
		auto = s.d.AutoRegister()
	} else {
		auto = s.d.Config.Auth.AllowAutoRegister
	}
	sun, boon, taunt := entity.DefaultVampireSun, entity.DefaultBoon, 0
	var afk entity.AFKRule
	if s.d.World != nil {
		afk = s.d.World.AFKRuleNow()
		sun, boon, taunt = s.d.World.VampireSun(), s.d.World.Boon(), s.d.World.PlayerTauntAddPct()
	}
	return map[string]any{
		"npc_text":             handlers.NPCText(),
		"start_level":          max(1, rules.Level),
		"start_all_spells":     rules.AllSpells,
		"allow_auto_register":  auto,
		"vampire_sun_damage":   sun.Damage,
		"vampire_sun_interval": int(sun.Interval / time.Second),
		"vampire_sun_shade":    sun.Shade,
		"vampire_sun_gms":      sun.GMs,
		"boon_xp_pct":          boon.Percent,
		"boon_minutes":         int(boon.Duration / time.Minute),
		"player_taunt_add_pct": taunt,
		// the process's (entity/acagi.go, meleevary.go): one world a server
		"npc_ac_shelf_pct":          entity.NPCACShelfPct(),
		"npc_agi_effectiveness_pct": entity.NPCAgiEffPct(),
		"npc_melee_variance_pct":    entity.NPCMeleeVariancePct(),
		"npc_melee_mitigation":      entity.NPCMeleeMitigation(),
		"afk_minutes":               afk.Minutes,
		"afk_loot_block":            afk.BlockLoot,
	}
}

// boonChange is update_settings' boon_* (entity/boon.go), each left as it is
// when not given.
type boonChange struct {
	Percent *int `json:"boon_xp_pct"`
	Minutes *int `json:"boon_minutes"`
}

// apply is the change on b, and the config.yaml keys it writes; an error
// names a number out of its range.
func (v boonChange) apply(b entity.Boon, changes map[string]any) (entity.Boon, bool, error) {
	changed := false
	if v.Percent != nil {
		if *v.Percent < 100 || *v.Percent > 1000 {
			return b, false, badRequest("boon_xp_pct is 100 to 1000")
		}
		b.Percent, changes["world.boon_xp_pct"], changed = *v.Percent, *v.Percent, true
	}
	if v.Minutes != nil {
		if *v.Minutes < 1 || *v.Minutes > 10080 {
			return b, false, badRequest("boon_minutes is 1 to 10080 (a week)")
		}
		b.Duration = time.Duration(*v.Minutes) * time.Minute
		changes["world.boon_duration"], changed = b.Duration.String(), true
	}
	return b, changed, nil
}

// vampireSunChange is update_settings' vampire_sun_* (entity/vampire.go),
// each left as it is when not given.
type vampireSunChange struct {
	Damage   *int  `json:"vampire_sun_damage"`
	Interval *int  `json:"vampire_sun_interval"` // seconds
	Shade    *bool `json:"vampire_sun_shade"`
	GMs      *bool `json:"vampire_sun_gms"`
}

// apply is the change on r, and the config.yaml keys it writes; an error
// names a number out of its range.
func (v vampireSunChange) apply(r entity.VampireSun, changes map[string]any) (entity.VampireSun, bool, error) {
	changed := false
	if v.Damage != nil {
		if *v.Damage < 0 || *v.Damage > 100000 {
			return r, false, badRequest("vampire_sun_damage is 0 to 100000")
		}
		r.Damage, changes["world.vampire_sun_damage"], changed = *v.Damage, *v.Damage, true
	}
	if v.Interval != nil {
		if *v.Interval < 1 || *v.Interval > 3600 {
			return r, false, badRequest("vampire_sun_interval is 1 to 3600 seconds")
		}
		r.Interval = time.Duration(*v.Interval) * time.Second
		changes["world.vampire_sun_interval"], changed = r.Interval.String(), true
	}
	if v.Shade != nil {
		r.Shade, changes["world.vampire_sun_shade"], changed = *v.Shade, *v.Shade, true
	}
	if v.GMs != nil {
		r.GMs, changes["world.vampire_sun_gms"], changed = *v.GMs, *v.GMs, true
	}
	return r, changed, nil
}

// settingsView is the live settings and the rest of the configuration,
// without a password.
func (s *Server) settingsView() map[string]any {
	cfg := s.d.Config
	var seeds []string
	for _, a := range s.d.Config.Auth.Accounts {
		seeds = append(seeds, a.Username)
	}
	return map[string]any{
		"live":       s.settingsNow(),
		"configFile": s.d.ConfigPath,
		"config": map[string]any{
			"server": cfg.Server, "world": map[string]any{
				"tick_rate": cfg.World.TickRate.String(), "session_timeout_pre": cfg.World.SessionTimeoutPre.String(),
				"session_timeout_game": cfg.World.SessionTimeoutGame.String(),
			},
			"patch": cfg.Patch,
			"auth": map[string]any{
				"bcrypt_cost": cfg.Auth.BCryptCost, "require_tcp_login": cfg.Auth.RequireTCPLogin,
				"ticket_ttl": cfg.Auth.TicketTTL.String(), "one_login": cfg.Auth.OneLogin,
				"one_login_exempt": cfg.Auth.OneLoginExempt, "relay_lookup": cfg.Auth.RelayLookup,
				"seeded_accounts": seeds,
			},
			"gm": map[string]any{
				"port": s.cfg.Port, "bind": s.cfg.Bind, "public_url": s.cfg.PublicURL,
				"min_level": s.cfg.MinLevel, "admin_level": s.cfg.AdminLevel, "require_totp": s.cfg.RequireTOTP,
				"session_idle": s.cfg.SessionIdle.String(), "token_rate": s.cfg.TokenRate,
			},
		},
	}
}

func (s *Server) updateSettings(a *actor, npcText map[string]string, startLevel *int, allSpells, autoReg *bool, sunChange vampireSunChange,
	boonCh boonChange, afkCh afkChange, tauntAdd, acShelf, agiEff, variance *int, mitigation *string) (any, error) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	before := s.settingsNow()
	changes := map[string]any{}
	if npcText != nil {
		clean := map[string]string{}
		for k, v := range npcText {
			k = strings.TrimSpace(k)
			if k == "" {
				continue
			}
			if len([]rune(v)) > 1000 {
				return nil, badRequest("what %q says is over 1000 characters", k)
			}
			clean[k] = v
		}
		changes["world.npc_text"] = clean
	}
	rules := s.d.Characters.NewCharacterRules()
	rulesChanged := false
	if startLevel != nil {
		if *startLevel < 1 || *startLevel > 60 {
			return nil, badRequest("start_level is 1 to 60")
		}
		changes["world.start_level"] = *startLevel
		rules.Level = *startLevel
		rulesChanged = true
	}
	if allSpells != nil {
		changes["world.start_all_spells"] = *allSpells
		rules.AllSpells = *allSpells
		rulesChanged = true
	}
	if autoReg != nil {
		changes["auth.allow_auto_register"] = *autoReg
	}
	sun := entity.DefaultVampireSun
	if s.d.World != nil {
		sun = s.d.World.VampireSun()
	}
	sun, sunChanged, err := sunChange.apply(sun, changes)
	if err != nil {
		return nil, err
	}
	boon := entity.DefaultBoon
	if s.d.World != nil {
		boon = s.d.World.Boon()
	}
	boon, boonChanged, err := boonCh.apply(boon, changes)
	if err != nil {
		return nil, err
	}
	var afk entity.AFKRule
	if s.d.World != nil {
		afk = s.d.World.AFKRuleNow()
	}
	afk, afkChanged, err := afkCh.apply(afk, changes)
	if err != nil {
		return nil, err
	}
	if tauntAdd != nil {
		if err := entity.CheckPlayerTauntAddPct(*tauntAdd); err != nil {
			return nil, badRequest("%v", err)
		}
		changes[tauntadd.ConfigKey] = *tauntAdd
	}
	if acShelf != nil {
		if err := entity.CheckNPCACShelfPct(*acShelf); err != nil {
			return nil, badRequest("%v", err)
		}
		changes["world.npc_ac_shelf_pct"] = *acShelf
	}
	if agiEff != nil {
		if err := entity.CheckNPCAgiEffPct(*agiEff); err != nil {
			return nil, badRequest("%v", err)
		}
		changes["world.npc_agi_effectiveness_pct"] = *agiEff
	}
	if variance != nil {
		if err := entity.CheckNPCMeleeVariancePct(*variance); err != nil {
			return nil, badRequest("%v", err)
		}
		changes["world.npc_melee_variance_pct"] = *variance
	}
	if mitigation != nil {
		if err := entity.CheckNPCMeleeMitigation(*mitigation); err != nil {
			return nil, badRequest("%v", err)
		}
		changes["world.npc_melee_mitigation"] = *mitigation
	}
	if len(changes) == 0 {
		return nil, badRequest("nothing to change")
	}
	backup := ""
	if s.d.ConfigPath != "" {
		b, err := config.SetInFile(s.d.ConfigPath, changes)
		if err != nil {
			return nil, fmt.Errorf("config.yaml was not changed, and neither was anything else: %w", err)
		}
		backup = b
	}
	if v, ok := changes["world.npc_text"].(map[string]string); ok {
		handlers.SetNPCText(v)
		s.d.Config.World.NPCText = v
	}
	if rulesChanged && s.d.ApplyNewCharacterRules != nil {
		s.d.ApplyNewCharacterRules(rules)
		s.d.Config.World.StartLevel, s.d.Config.World.StartAllSpells = rules.Level, rules.AllSpells
	}
	if autoReg != nil && s.d.SetAutoRegister != nil {
		s.d.SetAutoRegister(*autoReg)
		s.d.Config.Auth.AllowAutoRegister = *autoReg
	}
	if sunChanged && s.d.World != nil {
		s.d.World.SetVampireSun(sun)
		w := &s.d.Config.World
		w.VampireSunDamage, w.VampireSunInterval, w.VampireSunShade, w.VampireSunGMs = &sun.Damage, sun.Interval, &sun.Shade, &sun.GMs
	}
	if boonChanged && s.d.World != nil {
		s.d.World.SetBoon(boon)
		w := &s.d.Config.World
		w.BoonXPPct, w.BoonDuration = &boon.Percent, boon.Duration
	}
	if afkChanged && s.d.World != nil {
		if err := s.d.World.SetAFKRule(afk); err != nil {
			return nil, badRequest("%v", err)
		}
		s.d.Config.World.AFKMinutes, s.d.Config.World.AFKLootBlock = &afk.Minutes, afk.BlockLoot
	}
	// the taunt rule (internal/tauntadd): told to the GMs in the game when it changed
	tauntWas := before["player_taunt_add_pct"]
	if tauntAdd != nil {
		switch {
		case s.d.TauntAdd != nil && tauntWas != *tauntAdd:
			if _, err := s.d.TauntAdd.Applied(*tauntAdd, a.Username, "panel"); err != nil {
				return nil, err
			}
		case s.d.World != nil:
			if err := s.d.World.SetPlayerTauntAddPct(*tauntAdd); err != nil {
				return nil, badRequest("%v", err)
			}
			s.d.Config.World.PlayerTauntAddPct = *tauntAdd
		}
	}
	// creatures' melee on players (entity/acagi.go): the process's, set with no world too
	if acShelf != nil {
		if err := entity.SetNPCACShelfPct(*acShelf); err != nil {
			return nil, badRequest("%v", err)
		}
		s.d.Config.World.NPCACShelfPct = *acShelf
	}
	if agiEff != nil {
		if err := entity.SetNPCAgiEffPct(*agiEff); err != nil {
			return nil, badRequest("%v", err)
		}
		s.d.Config.World.NPCAgiEffPct = *agiEff
	}
	if variance != nil {
		if err := entity.SetNPCMeleeVariancePct(*variance); err != nil {
			return nil, badRequest("%v", err)
		}
		s.d.Config.World.NPCMeleeVariancePct = *variance
	}
	if mitigation != nil {
		set := entity.SetNPCMeleeMitigation
		if s.d.World != nil {
			set = s.d.World.SetNPCMeleeMitigation // between two hits
		}
		if err := set(*mitigation); err != nil {
			return nil, badRequest("%v", err)
		}
		s.d.Config.World.NPCMeleeMitigation = *mitigation
	}
	after := s.settingsNow()
	s.audit(a, "settings", "", nil, before, after, "changed server settings")
	return map[string]any{"settings": after, "configBackup": backup}, nil
}

// readOnlySQL is the statements sql_query runs.
var readOnlySQL = regexp.MustCompile(`(?is)^\s*(select|with|pragma|explain|values)\b`)

// readPragma is the PRAGMAs sql_query runs: the ones that only read, named
// with at most a table or index for an argument. A PRAGMA that sets
// something would set it on the game's own connection (there is one) for good.
var readPragma = regexp.MustCompile(`(?is)^\s*pragma\s+((table_info|table_xinfo|table_list|index_list|index_info|index_xinfo|` +
	`foreign_key_list|foreign_key_check|integrity_check|quick_check)(\s*\(\s*['"\w.]*\s*\))?|database_list|collation_list|compile_options|` +
	`function_list|pragma_list|page_count|page_size|freelist_count|user_version|schema_version|application_id|` +
	`journal_mode|foreign_keys|encoding)\s*$`)

func (s *Server) sqlQuery(c *opCtx, query string, limit int) (any, error) {
	q := strings.TrimSpace(query)
	q = strings.TrimSuffix(q, ";")
	if q == "" {
		return nil, badRequest("no SQL")
	}
	if strings.Contains(q, ";") {
		return nil, badRequest("one statement at a time")
	}
	if !readOnlySQL.MatchString(q) {
		return nil, badRequest("sql_query runs SELECT, WITH, PRAGMA, EXPLAIN or VALUES; changes go through sql_execute")
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(q)), "pragma") && !readPragma.MatchString(q) {
		return nil, badRequest("sql_query runs only the PRAGMAs that read (table_info(x), index_list(x), integrity_check...); " +
			"one that sets something would set it on the game's connection")
	}
	if limit <= 0 {
		limit = 200
	}
	limit = min(limit, 1000)
	start := time.Now()
	cols, out, more, err := s.readOnlyQuery(q, limit)
	if err != nil {
		return nil, err
	}
	// the audit line only once the connection is let go: an in-memory database has one
	s.audit(c.a, "sql", "", nil, nil, nil, "query: "+clip(q, 500))
	return map[string]any{"columns": cols, "rows": out, "more": more, "ms": time.Since(start).Milliseconds()}, nil
}

// readOnlyQuery runs one statement on a connection of the database's reader
// (database.SQLiteDB.Reader: a read-only pool of its own, so the game never waits
// for it; Heirloom petition 3652, the game stood still while a query held its one
// connection), held with query_only on, so nothing it does can write; at most 5 s.
func (s *Server) readOnlyQuery(q string, limit int) ([]string, [][]any, bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := s.d.DB.Reader().Conn(ctx)
	if err != nil {
		return nil, nil, false, err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `PRAGMA query_only = 1`); err != nil {
		return nil, nil, false, err
	}
	defer conn.ExecContext(context.Background(), `PRAGMA query_only = 0`)
	rs, err := conn.QueryContext(ctx, q)
	if err != nil {
		return nil, nil, false, badRequest("%v", err)
	}
	defer rs.Close()
	cols, _ := rs.Columns()
	out := [][]any{}
	more := false
	for rs.Next() {
		if len(out) == limit {
			more = true
			break
		}
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rs.Scan(ptrs...); err != nil {
			return nil, nil, false, err
		}
		for i := range vals {
			vals[i] = fromSQL(vals[i])
		}
		out = append(out, vals)
	}
	if err := rs.Err(); err != nil {
		return nil, nil, false, badRequest("%v", err)
	}
	return cols, out, more, nil
}

func (s *Server) sqlExecute(c *opCtx, stmts string, backup bool, why string) (any, error) {
	q := strings.TrimSpace(stmts)
	if q == "" {
		return nil, badRequest("no SQL")
	}
	backupPath := ""
	if backup {
		p, _, err := s.backup("before-sql")
		if err != nil {
			return nil, fmt.Errorf("the backup failed, so nothing was run: %w", err)
		}
		backupPath = p
		s.pruneBackups("before-sql", keepSQLBackups)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	tx, err := s.d.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, q)
	if err != nil {
		return nil, badRequest("%v (nothing was changed)", err)
	}
	n, _ := res.RowsAffected()
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.schema.invalidate()
	database.InvalidateDefaultCharacters()
	if why != "" {
		why += " "
	}
	s.audit(c.a, "sql", "", nil, nil, nil, fmt.Sprintf("%sexecute (%d rows; backup %s): %s", why, n, backupPath, clip(q, 2000)))
	return map[string]any{"rowsAffected": n, "backup": backupPath,
		"note": "NPCs changed this way reach the running world with reload_npcs"}, nil
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// backupDir is where backups go: gm.backup_dir, beside the database when it
// is relative.
func (s *Server) backupDir() string {
	d := s.cfg.BackupDir
	if !filepath.IsAbs(d) {
		d = filepath.Join(filepath.Dir(s.d.Config.Server.DBPath), d)
	}
	return d
}

var labelChars = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

// backup writes a consistent copy of the database and returns its path.
func (s *Server) backup(label string) (string, int64, error) {
	dir := s.backupDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", 0, err
	}
	label = strings.Trim(labelChars.ReplaceAllString(label, "-"), "-")
	if len(label) > 40 {
		label = label[:40]
	}
	name := "eqoa-" + time.Now().UTC().Format("20060102-150405")
	if label != "" {
		name += "-" + label
	}
	// VACUUM INTO accepts an empty file. Reserve it exclusively with owner-only
	// permissions before SQLite writes any account or authenticator data.
	f, err := os.CreateTemp(dir, name+"-*.db")
	if err != nil {
		return "", 0, err
	}
	path := f.Name()
	if err := f.Close(); err != nil {
		os.Remove(path)
		return "", 0, err
	}
	// on the reader: the copy reads the whole file, and on the game's one
	// connection it held the game's writes 8 to 9 s (petition 3652)
	if _, err := s.d.DB.Reader().Exec(`VACUUM INTO ?`, path); err != nil {
		os.Remove(path)
		return "", 0, err
	}
	fi, err := os.Stat(path)
	if err != nil {
		return path, 0, err
	}
	return path, fi.Size(), nil
}

// keepSQLBackups is how many of sql_execute's own backups are kept: each is
// the whole database.
const keepSQLBackups = 20

// pruneBackups deletes all but the newest keep backups with that label.
func (s *Server) pruneBackups(label string, keep int) {
	matches, _ := filepath.Glob(filepath.Join(s.backupDir(), "eqoa-*-"+label+"*.db"))
	sort.Strings(matches) // the names start with their time
	for i := 0; i < len(matches)-keep; i++ {
		os.Remove(matches[i])
	}
}

func (s *Server) listBackups() (any, error) {
	type file struct {
		Path  string `json:"path"`
		Bytes int64  `json:"bytes"`
		At    string `json:"at"`
	}
	var out []file
	add := func(pattern string) {
		matches, _ := filepath.Glob(pattern)
		for _, m := range matches {
			if fi, err := os.Stat(m); err == nil && !fi.IsDir() {
				out = append(out, file{m, fi.Size(), stamp(fi.ModTime())})
			}
		}
	}
	add(filepath.Join(s.backupDir(), "*.db"))
	add(s.d.Config.Server.DBPath + ".bak*")
	sort.Slice(out, func(i, j int) bool { return out[i].At > out[j].At })
	if out == nil {
		out = []file{}
	}
	return map[string]any{"backups": out, "dir": s.backupDir()}, nil
}

// tailLog is the end of the server's log.
func (s *Server) tailLog(lines int, filter string) (any, error) {
	if lines <= 0 {
		lines = 200
	}
	lines = min(lines, 2000)
	f, err := os.Open(s.cfg.LogPath)
	if err != nil {
		return nil, badRequest("the log %s cannot be read: %v", s.cfg.LogPath, err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	// read back from the end: 2 MB, 8 MB when filtering
	window := int64(2 << 20)
	if filter != "" {
		window = 8 << 20
	}
	start := max(0, fi.Size()-window)
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return nil, err
	}
	buf, err := io.ReadAll(io.LimitReader(f, window))
	if err != nil {
		return nil, err
	}
	if start > 0 {
		if i := bytes.IndexByte(buf, '\n'); i >= 0 {
			buf = buf[i+1:]
		}
	}
	all := strings.Split(strings.TrimRight(string(buf), "\n"), "\n")
	want := strings.ToLower(filter)
	var out []string
	for i := len(all) - 1; i >= 0 && len(out) < lines; i-- {
		if want == "" || strings.Contains(strings.ToLower(all[i]), want) {
			out = append(out, all[i])
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	if out == nil {
		out = []string{}
	}
	return map[string]any{"lines": out, "file": s.cfg.LogPath, "bytes": fi.Size()}, nil
}
