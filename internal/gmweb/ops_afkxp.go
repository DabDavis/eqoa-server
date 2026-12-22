package gmweb

import (
	"time"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/handlers"
)

// afkChange is update_settings' afk_* (entity/attend.go), each left as it is
// when not given.
type afkChange struct {
	Minutes *int  `json:"afk_minutes"`
	Block   *bool `json:"afk_loot_block"`
}

// apply is the change on r, and the config.yaml keys it writes.
func (v afkChange) apply(r entity.AFKRule, changes map[string]any) (entity.AFKRule, bool, error) {
	if v.Minutes != nil {
		if err := entity.CheckAFKMinutes(*v.Minutes); err != nil {
			return r, false, badRequest("%v", err)
		}
		r.Minutes, changes["world.afk_minutes"] = *v.Minutes, *v.Minutes
	}
	if v.Block != nil {
		r.BlockLoot, changes["world.afk_loot_block"] = *v.Block, *v.Block
	}
	return r, v.Minutes != nil || v.Block != nil, nil
}

// registerAFKOps is what characters earned with nobody at the keyboard
// (entity/attend.go).
func (s *Server) registerAFKOps() {
	s.addOp(&Op{
		Name: "afk_xp", Title: "Experience earned while away", Scope: scopeRead,
		Description: "Characters that earned experience with nobody seen at the keyboard, the most from pets first: a row for each time away, and who is away now. " +
			"Away is afk_minutes with no walk of 10 units and no new chat line; casts, attacks, targets, pet commands and looting are no sign of anyone, as macros make them. " +
			"xp and kills count from afk_minutes on, before any boon; pet_xp and pet_kills are the kills pets and mercs did at least half the damage of. " +
			"group is the most characters a kill paid, group_away how many of them were away at once: all of them is a group running by itself. " +
			"corpses_refused is what afk_loot_block kept closed. " +
			"It is a sign, not proof: a player may stand and fight by hand, and a program that walks is not caught. Watch or message the player before acting. " +
			"Accounts exempted from afk_loot (set_automation_exempt) are not listed.",
		Input: obj(map[string]any{
			"hours":    integer("how far back, 24, at most 720"),
			"serverid": integer("one character"),
			"least":    integer("only times away of this many minutes or more"),
			"limit":    integer("rows, 50, at most 500"),
		}),
		Handler: func(c *opCtx) (any, error) {
			var req struct {
				Hours    int `json:"hours"`
				ServerID int `json:"serverid"`
				Least    int `json:"least"`
				Limit    int `json:"limit"`
			}
			if err := c.decode(&req); err != nil {
				return nil, err
			}
			if req.Hours <= 0 {
				req.Hours = 24
			}
			if req.Limit <= 0 {
				req.Limit = 50
			}
			now := time.Now()
			limit := min(req.Limit, 500)
			rows, err := c.s.d.DB.AFKXP(now.Add(-time.Duration(min(req.Hours, 720))*time.Hour), req.ServerID, 100000)
			if err != nil {
				return nil, err
			}
			account := func(id int) string {
				if acc, err := c.s.accountByID(id); err == nil {
					return acc.Username
				}
				return ""
			}
			exempt, err := c.s.afkExempt()
			if err != nil {
				return nil, err
			}
			times, more := []map[string]any{}, false
			for _, r := range rows {
				away := int(r.Last.Sub(r.Since) / time.Minute)
				if away < req.Least || exempt[r.Account] {
					continue
				}
				if len(times) == limit {
					more = true
					break
				}
				times = append(times, map[string]any{"name": r.Name, "serverid": r.Character, "account": account(r.Account), "accountid": r.Account,
					"class": className(r.Class), "level": r.Level, "world": r.World, "x": round1(float32(r.X)), "z": round1(float32(r.Z)),
					"since": r.Since, "last": r.Last, "minutes": away, "kills": r.Kills, "pet_kills": r.PetKills, "xp": r.XP, "pet_xp": r.PetXP,
					"group": r.Group, "group_away": r.GroupAway, "corpses_refused": r.LootHeld})
			}
			out := map[string]any{"times_away": times, "more": more}
			if c.s.d.World != nil {
				rule := c.s.d.World.AFKRuleNow()
				out["afk_minutes"], out["afk_loot_block"] = rule.Minutes, rule.BlockLoot
				here := []map[string]any{}
				for _, p := range c.s.d.World.AFKNow(now) {
					if req.ServerID != 0 && req.ServerID != int(p.Character) {
						continue
					}
					here = append(here, map[string]any{"name": p.Name, "serverid": p.Character, "account": account(p.Account), "accountid": p.Account,
						"class": className(p.Class), "level": p.Level, "world": p.World, "x": round1(p.X), "z": round1(p.Z),
						"group": p.Group, "pet": p.Pet, "minutes": int(now.Sub(p.Since) / time.Minute)})
				}
				out["away_now"] = here
			}
			return out, nil
		},
	})
}

// afkExempt is the accounts exempted since a row of theirs was written too.
func (s *Server) afkExempt() (map[int]bool, error) {
	rows, err := s.d.DB.AutomationExempt()
	if err != nil {
		return nil, err
	}
	out := map[int]bool{}
	for _, r := range rows {
		if r.Feature == handlers.AFKLootFeature {
			out[r.AccountID] = true
		}
	}
	return out, nil
}
