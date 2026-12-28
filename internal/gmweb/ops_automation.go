package gmweb

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/eqoa/server/internal/handlers"
)

// registerAutomationOps are the exemptions from world.automation_limits
// (handlers/automation.go).
func (s *Server) registerAutomationOps() {
	features := strings.Join(handlers.AutomationFeatures(), ", ")
	s.addOp(&Op{
		Name: "automation_exemptions", Title: "Automation exemptions", Scope: scopeRead,
		Description: "Whether this server limits what a client does by itself (world.automation_limits), and the accounts a GM lets keep some of it: the feature, who allowed it and when.",
		Input:       obj(map[string]any{}),
		Handler: func(c *opCtx) (any, error) {
			rows, err := c.s.d.DB.AutomationExempt()
			if err != nil {
				return nil, err
			}
			out := make([]map[string]any, 0, len(rows))
			for _, r := range rows {
				name := ""
				if acc, err := c.s.accountByID(r.AccountID); err == nil {
					name = acc.Username
				}
				out = append(out, map[string]any{"accountid": r.AccountID, "account": name, "feature": r.Feature, "note": r.Note, "by": r.By, "at": r.At})
			}
			return map[string]any{"limits_on": handlers.AutomationLimits(), "features": handlers.AutomationFeatures(), "exemptions": out}, nil
		},
	})
	s.addOp(&Op{
		Name: "set_automation_exempt", Title: "Exempt a player from the automation limits", Scope: scopeAdmin,
		Description: "Let an account keep features the server's automation limits turn off (a player with a disability), or take them back. " +
			"Features: " + features + ". A group heal is in group_spells. smart_button lets the Smart Button of the client's One-Handed Mode cast, one press one cast (attacks lets it too); without it the button only shows the next ability. afk_loot is the server's own rule, there without the limits: the account is never counted as away (afk_xp) nor refused a corpse for it (afk_loot_block). It holds for every character of the account, several online together too, " +
			"reaches a player already in within a few seconds, and outlives a wipe. Give only what the player needs, and put no medical details in the note.",
		Input: obj(map[string]any{
			"accountid": integer("the account"),
			"features":  map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": handlers.AutomationFeatures()}, "description": "the features"},
			"exempt":    boolean("true allows them, false takes them back"),
			"note":      str("a short reference, such as the petition's number; no medical details"),
		}, "accountid", "features", "exempt"),
		Handler: func(c *opCtx) (any, error) {
			var req struct {
				AccountID int      `json:"accountid"`
				Features  []string `json:"features"`
				Exempt    bool     `json:"exempt"`
				Note      string   `json:"note"`
			}
			if err := c.decode(&req); err != nil {
				return nil, err
			}
			if len(req.Features) == 0 {
				return nil, badRequest("name at least one feature: %s", features)
			}
			for _, f := range req.Features {
				if !slices.Contains(handlers.AutomationFeatures(), f) {
					return nil, badRequest("no feature %q: %s", f, features)
				}
			}
			acc, err := c.s.accountByID(req.AccountID)
			if err != nil {
				return nil, notFound("no account %d", req.AccountID)
			}
			if err := c.s.d.DB.SetAutomationExempt(acc.ID, req.Features, req.Exempt, req.Note, c.a.Username, time.Now()); err != nil {
				return nil, err
			}
			c.s.audit(c.a, "live", "autoexempt", nil, nil, nil, fmt.Sprintf("account %d automation exempt %v: %v (%s)", acc.ID, req.Features, req.Exempt, req.Note))
			return map[string]any{"accountid": acc.ID, "features": req.Features, "exempt": req.Exempt, "limits_on": handlers.AutomationLimits()}, nil
		},
	})
}
