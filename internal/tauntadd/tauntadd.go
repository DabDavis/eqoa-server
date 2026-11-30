// Package tauntadd is a server's taunt rule switched by its admins (entity/tauntadd.go:
// world.player_taunt_add_pct). 0 is the taunts' raise to the top and hold; 100 to 300, a taunt
// adds that percent of its hate and nothing more.
//
// The value is the server's own: kept in its config.yaml (written in place, backed up first, as
// the GM panel's settings are), so a restart keeps it, and never in a table a shard sync copies.
// A change is an admin's, takes effect at once, is audited (gm_audit) and is told to the GMs in
// the game with the server's name. The GM panel's update_settings writes the file and audits
// itself, then hands the value here (Applied); the game's /tauntadd goes through Set.
package tauntadd

import (
	"fmt"
	"log"
	"strings"
	"sync"

	"github.com/eqoa/server/internal/config"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// ConfigKey is the setting's key in config.yaml.
const ConfigKey = "world.player_taunt_add_pct"

// Control is a server's switch.
type Control struct {
	w          *entity.World
	db         *database.SQLiteDB // the audit's; nil, none
	cfg        *config.Config     // the running config, kept in step; nil, none
	configPath string             // "" writes no file
	server     string             // this server's name in the lines ("Heirloom")

	mu   sync.Mutex
	tell func(line string) // to this server's GMs in the world
}

// New makes the switch of the server named server and applies the config's value. A value out of
// range is refused (an error) and the server keeps 0, the taunts as they were.
func New(w *entity.World, db *database.SQLiteDB, cfg *config.Config, configPath, server string) (*Control, error) {
	c := &Control{w: w, db: db, cfg: cfg, configPath: configPath, server: strings.TrimSpace(server)}
	if c.server == "" {
		c.server = "this server"
	}
	pct := 0
	if cfg != nil {
		pct = cfg.World.PlayerTauntAddPct
	}
	if err := w.SetPlayerTauntAddPct(pct); err != nil {
		w.SetPlayerTauntAddPct(0)
		return c, fmt.Errorf("%v: %d in the config; taunts as before (0)", err, pct)
	}
	log.Printf("Taunts: %s (world.player_taunt_add_pct)", Words(pct))
	return c, nil
}

// Server is the server's name in the lines.
func (c *Control) Server() string { return c.server }

// SetTell gives the switch its line to this server's GMs (handlers.TellGMs).
func (c *Control) SetTell(fn func(line string)) {
	c.mu.Lock()
	c.tell = fn
	c.mu.Unlock()
}

// Get is the value now.
func (c *Control) Get() int { return c.w.PlayerTauntAddPct() }

// Words is what a value does, for the lines.
func Words(pct int) string {
	if pct == 0 {
		return "0, taunts raise to the top of the hate and hold (as before)"
	}
	return fmt.Sprintf("%d, a taunt adds %d%% of its hate, no raise or hold; a creature fights the highest", pct, pct)
}

// Set changes the value as who (via says where: "game"), checked first: written to config.yaml,
// applied at once, audited and told to the GMs. It returns the line for the GM, or why not (and
// nothing changes).
func (c *Control) Set(pct int, who database.GMEdit) (string, error) {
	if err := entity.CheckPlayerTauntAddPct(pct); err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if who.Username == "" && c.db != nil {
		var u string
		if err := c.db.QueryRow(`SELECT username FROM accountinfo WHERE accountid = ?`, who.AccountID).Scan(&u); err == nil {
			who.Username = u
		}
	}
	was := c.w.PlayerTauntAddPct()
	if c.configPath != "" {
		if _, err := config.SetInFile(c.configPath, map[string]any{ConfigKey: pct}); err != nil {
			return "", fmt.Errorf("config.yaml was not changed, and neither was anything else: %w", err)
		}
	}
	if err := c.w.SetPlayerTauntAddPct(pct); err != nil {
		return "", err
	}
	if c.cfg != nil {
		c.cfg.World.PlayerTauntAddPct = pct
	}
	detail := fmt.Sprintf("player_taunt_add_pct on %s set from %d to %d (via %s)", c.server, was, pct, who.Via)
	if c.db != nil {
		if _, err := c.db.AuditGMLive(who, detail); err != nil {
			log.Printf("Taunts: the audit of %s: %v", detail, err)
		}
	}
	log.Printf("Taunts: %s by %s", detail, who.Username)
	return c.sayLocked(pct, who.Username, who.Via), nil
}

// Applied is a value the GM panel's update_settings has written to config.yaml and audited: applied
// at once and told to the GMs. It returns the line.
func (c *Control) Applied(pct int, by, via string) (string, error) {
	if err := entity.CheckPlayerTauntAddPct(pct); err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.w.SetPlayerTauntAddPct(pct); err != nil {
		return "", err
	}
	if c.cfg != nil {
		c.cfg.World.PlayerTauntAddPct = pct
	}
	log.Printf("Taunts: player_taunt_add_pct on %s set to %d by %s (via %s)", c.server, pct, by, via)
	return c.sayLocked(pct, by, via), nil
}

func (c *Control) sayLocked(pct int, by, via string) string {
	line := fmt.Sprintf("Taunts on %s are now %s (by %s, via %s).", c.server, Words(pct), by, via)
	if c.tell != nil {
		c.tell("[Taunt] " + line)
	}
	return line
}
