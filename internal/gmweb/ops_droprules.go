package gmweb

import (
	"fmt"
	"math"

	"github.com/eqoa/server/internal/database"
)

// registerDropRuleOps are the drop rules (handlers/droprules.go): a drop's chance by how many characters
// took part in the fight.
func (s *Server) registerDropRuleOps() {
	// shown is a rule with what it makes of some regular chances, for fights of 1 to 5
	shown := func(r database.DropRule) map[string]any {
		pct := func(v float64) float64 { return math.Round(v*1000) / 10 }
		ex := []map[string]any{}
		for _, base := range []float64{0.33, 0.125, 0.02} {
			ex = append(ex, map[string]any{"regular": pct(base), "solo": pct(r.Chance(base, 1)), "duo": pct(r.Chance(base, 2)),
				"trio": pct(r.Chance(base, 3)), "quad": pct(r.Chance(base, 4)), "five_or_more": pct(r.Chance(base, 5))})
		}
		return map[string]any{"rule": r, "examples_percent": ex}
	}
	s.addOp(&Op{
		Name: "drop_rules", Title: "Drop rules", Scope: scopeRead,
		Description: "The rules that raise a drop's chance when few characters took part in the fight, on or off, each with examples of what " +
			"it makes of a 33%, a 12.5% and a 2% drop. A character took part when it, its pet or its mercenary attacked, or when it healed or " +
			"buffed someone who did during the fight; standing near, being chased or being in the group does not count.",
		Input: obj(nil),
		Handler: func(c *opCtx) (any, error) {
			rules, err := c.s.d.DB.DropRules()
			if err != nil {
				return nil, err
			}
			out := make([]map[string]any, 0, len(rules))
			for _, r := range rules {
				out = append(out, shown(r))
			}
			return map[string]any{"rules": out}, nil
		},
	})
	s.addOp(&Op{
		Name: "set_drop_rule", Title: "Set a drop rule", Scope: scopeAdmin,
		Description: "Add a drop rule, or change the one with id (what is left out stays); enabled turns it on or off. It holds within five " +
			"seconds, with no restart. solo, duo, trio and quad are for fights of one to four characters: with unit times the regular chance " +
			"times that, with percent that chance itself; 0 is the regular chance, as is any larger fight. No rule lowers a chance. The " +
			"narrowest rule that is on holds alone (item, then quest, then hunt_gather; naming a creature is narrower), so an item rule of " +
			"zeros keeps one item out of a wider rule. Read the examples in the answer before telling anyone it is set.",
		Input: obj(map[string]any{
			"id":   integer("the rule to change; leave out to add one"),
			"name": str("for the GMs and the log"),
			"kind": strEnum("hunt_gather: every hunt and gather quest's drops; quest: the quests in refs; item: the items in refs, from quests and "+
				"from creatures' loot tables", database.DropHuntGather, database.DropQuest, database.DropItem),
			"refs":     str("quest or item ids, comma separated; empty for hunt_gather"),
			"creature": str("only off this creature, by name; empty for any"),
			"unit":     strEnum("how the figures are read", database.DropTimes, database.DropPercent),
			"solo":     number("one character took part"),
			"duo":      number("two did"),
			"trio":     number("three did"),
			"quad":     number("four did"),
			"most":     number("the highest chance it raises a drop to, in percent (100)"),
			"buffers":  boolean("count as well anyone near whose buff from before the fight is still on someone in it"),
			"enabled":  boolean("true turns it on; a new rule is off unless this is given"),
			"note":     str("for the GMs"),
		}),
		Handler: func(c *opCtx) (any, error) {
			var req struct {
				ID       int      `json:"id"`
				Name     *string  `json:"name"`
				Kind     *string  `json:"kind"`
				Refs     *string  `json:"refs"`
				Creature *string  `json:"creature"`
				Unit     *string  `json:"unit"`
				Solo     *float64 `json:"solo"`
				Duo      *float64 `json:"duo"`
				Trio     *float64 `json:"trio"`
				Quad     *float64 `json:"quad"`
				Most     *float64 `json:"most"`
				Buffers  *bool    `json:"buffers"`
				Enabled  *bool    `json:"enabled"`
				Note     *string  `json:"note"`
			}
			if err := c.decode(&req); err != nil {
				return nil, err
			}
			r, was := database.DropRule{Unit: database.DropTimes, Most: 100}, "new"
			if req.ID != 0 {
				rules, err := c.s.d.DB.DropRules()
				if err != nil {
					return nil, err
				}
				for _, old := range rules {
					if old.ID == req.ID {
						r, was = old, fmt.Sprintf("was %+v", old)
					}
				}
				if r.ID == 0 {
					return nil, notFound("no drop rule %d", req.ID)
				}
			}
			given(&r.Name, req.Name)
			given(&r.Kind, req.Kind)
			given(&r.Refs, req.Refs)
			given(&r.Creature, req.Creature)
			given(&r.Unit, req.Unit)
			given(&r.Solo, req.Solo)
			given(&r.Duo, req.Duo)
			given(&r.Trio, req.Trio)
			given(&r.Quad, req.Quad)
			given(&r.Most, req.Most)
			given(&r.Buffers, req.Buffers)
			given(&r.Enabled, req.Enabled)
			given(&r.Note, req.Note)
			id, err := c.s.d.DB.SaveDropRule(r)
			if err != nil {
				return nil, badRequest("%v", err)
			}
			r.ID = id
			c.s.audit(c.a, "live", "droprules", nil, nil, nil, fmt.Sprintf("drop rule %d: %+v (%s)", id, r, was))
			return shown(r), nil
		},
	})
	s.addOp(&Op{
		Name: "delete_drop_rule", Title: "Delete a drop rule", Scope: scopeAdmin, Destructive: true,
		Description: "Take a drop rule away. To stop it for a while, set_drop_rule with enabled false instead.",
		Input:       obj(map[string]any{"id": integer("the rule")}, "id"),
		Handler: func(c *opCtx) (any, error) {
			var req struct {
				ID int `json:"id"`
			}
			if err := c.decode(&req); err != nil {
				return nil, err
			}
			if err := c.s.d.DB.DeleteDropRule(req.ID); err != nil {
				return nil, badRequest("%v", err)
			}
			c.s.audit(c.a, "live", "droprules", nil, nil, nil, fmt.Sprintf("drop rule %d deleted", req.ID))
			return map[string]any{"deleted": req.ID}, nil
		},
	})
}
