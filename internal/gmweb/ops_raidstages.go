package gmweb

import (
	"fmt"
	"time"

	"github.com/eqoa/server/internal/database"
)

// raidStageOps are the raid stages' (database/raidstages.go): what is open,
// and opening or closing one while the server runs.
func (s *Server) raidStageOps() {
	names := []string{"all"}
	for _, r := range database.RaidStages {
		names = append(names, r.Name)
	}
	s.addOp(&Op{
		Name: "raid_stages", Title: "Raid stages", Scope: scopeRead,
		Description: "Which raids are open on this server, in their order, and how many creatures, quests and triggers each closed one holds back.",
		Handler: func(c *opCtx) (any, error) {
			st, err := c.s.d.DB.RaidStageStates()
			return map[string]any{"stages": st}, err
		},
	})
	s.addOp(&Op{
		Name: "set_raid_stage", Title: "Open or close a raid", Scope: scopeAdmin,
		Description: "Open or close one raid stage, or all of them, at once, on the running server. A closed one's creatures leave the world, " +
			"and its quests and triggers are off; opening it puts back exactly what closing it took, and is refused while a raid its way in needs is closed. Characters keep what they have. " +
			"Close one again to take in creatures added to it since.",
		Input: obj(map[string]any{"stage": strEnum("the stage, or all", names...), "open": boolean("true opens it, false closes it")}, "stage", "open"),
		Handler: func(c *opCtx) (any, error) {
			var req struct {
				Stage string `json:"stage"`
				Open  bool   `json:"open"`
			}
			if err := c.decode(&req); err != nil {
				return nil, err
			}
			if err := c.s.d.DB.SetRaidStage(req.Stage, req.Open, c.a.Username, time.Now()); err != nil {
				return nil, badRequest("%v", err)
			}
			what := "closed"
			if req.Open {
				what = "opened"
			}
			msg := fmt.Sprintf("raid stage %s %s", req.Stage, what)
			if c.s.d.World != nil && c.s.d.NPCs != nil {
				made, gone, err := c.s.d.World.ReloadNPCs(c.s.d.NPCs)
				if err != nil {
					return nil, fmt.Errorf("%s in the database, the world not read again: %w", msg, err)
				}
				msg += fmt.Sprintf("; %d creatures came, %d left", made, gone)
			}
			msg += "; triggers " + c.s.liveTriggers() + "; quests " + c.s.liveQuests()
			c.s.audit(c.a, "live", "raidstages", nil, nil, nil, msg)
			st, err := c.s.d.DB.RaidStageStates()
			return map[string]any{"message": msg, "stages": st}, err
		},
	})
}
