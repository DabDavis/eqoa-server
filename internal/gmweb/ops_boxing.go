package gmweb

import (
	"fmt"
	"strings"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/handlers"
)

// registerBoxingOps are the boxing tools (handlers/boxing.go): who plays
// several characters now, the rules, the exemptions and the log. A player's
// address is never shown, only that accounts share one.
func (s *Server) registerBoxingOps() {
	s.addOp(&Op{
		Name: "boxing_now", Title: "Who is boxing", Scope: scopeRead,
		Description: "Every player with several characters in the world now, the most first: the characters, where each stands, and what joins them. " +
			"joined_by account is certain; joined_by connection means different accounts on one connection, which may be a household " +
			"(set_boxing_exempt). Native and browser windows count together; staff do not count. unknown_connection is how many characters' " +
			"connection could not be told.",
		Input: obj(map[string]any{"least": integer("only players with this many characters or more (2)")}),
		Handler: func(c *opCtx) (any, error) {
			var req struct {
				Least int `json:"least"`
			}
			if err := c.decode(&req); err != nil {
				return nil, err
			}
			if c.s.d.Boxing == nil {
				return nil, badRequest("no world is running")
			}
			if req.Least <= 0 {
				req.Least = 2
			}
			ps, unknown, err := c.s.d.Boxing.Now(req.Least)
			if err != nil {
				return nil, err
			}
			out := make([]map[string]any, 0, len(ps))
			for _, p := range ps {
				chars := make([]map[string]any, 0, len(p.Characters))
				for _, ch := range p.Characters {
					acct := ""
					if acc, err := c.s.accountByID(ch.Account); err == nil {
						acct = acc.Username
					}
					chars = append(chars, map[string]any{"name": ch.Name, "serverid": ch.Character, "account": acct,
						"accountid": ch.Account, "level": ch.Level, "world": ch.World, "x": round1(float32(ch.X)),
						"z": round1(float32(ch.Z)), "browser": ch.Browser})
				}
				joined := "account"
				if p.Accounts > 1 {
					joined = "connection"
				}
				out = append(out, map[string]any{"count": len(chars), "accounts": p.Accounts, "joined_by": joined, "characters": chars})
			}
			return map[string]any{"players": out, "unknown_connection": unknown}, nil
		},
	})
	s.addOp(&Op{
		Name: "boxing_devices", Title: "Boxing by device", Scope: scopeRead,
		Description: "Who plays several characters now, told by the device and not by the connection, so a household's players are apart. " +
			"players are one player's for sure: one account's or one device's characters. parties are several players on one connection " +
			"who stand together and fight or log in together: a family playing together, or one person on several devices, for a GM to " +
			"look at, never proof. no_device is how many characters' client sent no device (a PS2, an emulator, an older client): those " +
			"are told by their account alone. device is a hash of a random id, good for comparing only. The boxing rules do not use this " +
			"yet; staff do not count.",
		Input: obj(map[string]any{"least": integer("only players with this many characters or more (2)")}),
		Handler: func(c *opCtx) (any, error) {
			var req struct {
				Least int `json:"least"`
			}
			if err := c.decode(&req); err != nil {
				return nil, err
			}
			if c.s.d.Boxing == nil {
				return nil, badRequest("no world is running")
			}
			if req.Least <= 0 {
				req.Least = 2
			}
			d, err := c.s.d.Boxing.Devices(false)
			if err != nil {
				return nil, err
			}
			player := func(g []handlers.BoxedCharacter) map[string]any {
				chars := make([]map[string]any, 0, len(g))
				for _, ch := range g {
					chars = append(chars, map[string]any{"name": ch.Name, "serverid": ch.Character, "accountid": ch.Account,
						"level": ch.Level, "world": ch.World, "browser": ch.Browser, "device": ch.Device})
				}
				return map[string]any{"count": len(g), "characters": chars}
			}
			players := []map[string]any{}
			for _, g := range d.Players {
				if len(g) >= req.Least {
					players = append(players, player(g))
				}
			}
			parties := [][]map[string]any{}
			for _, p := range d.Parties {
				var one []map[string]any
				for _, g := range p.Players {
					one = append(one, player(g))
				}
				parties = append(parties, one)
			}
			n := d.Sizes()
			return map[string]any{"players": players, "parties": parties, "no_device": d.NoDevice, "characters": d.All,
				"sizes": map[string]int{"single": n[0], "dual": n[1], "tri": n[2], "quad": n[3], "five_or_more": n[4]}}, nil
		},
	})
	s.addOp(&Op{
		Name: "boxing_rules", Title: "Boxing rules", Scope: scopeRead,
		Description: "The boxing rules, the exempt accounts, and what the rules last saw and did, newest first.",
		Input:       obj(map[string]any{"log": integer("how many log lines (50, at most 500)")}),
		Handler: func(c *opCtx) (any, error) {
			var req struct {
				Log int `json:"log"`
			}
			if err := c.decode(&req); err != nil {
				return nil, err
			}
			if req.Log <= 0 {
				req.Log = 50
			}
			rules, err := c.s.d.DB.BoxRules()
			if err != nil {
				return nil, err
			}
			free, err := c.s.d.DB.BoxExempt()
			if err != nil {
				return nil, err
			}
			seen, err := c.s.d.DB.BoxLog(min(req.Log, 500))
			return map[string]any{"rules": rules, "exempt_accounts": free, "log": seen}, err
		},
	})
	s.addOp(&Op{
		Name: "set_boxing_rule", Title: "Set a boxing rule", Scope: scopeAdmin,
		Description: "Add a boxing rule, or change the one with id (what is left out stays). It says how many characters one player may have " +
			"in a place, and counts within seconds. Past the limit the last to arrive are over. watch only logs it; warn tells the player; " +
			"home tells them, then sends the extra characters to their bind points after grace_seconds; remove tells them, then logs the " +
			"extra ones out. Start with watch.",
		Input: obj(map[string]any{
			"id":            integer("the rule to change; leave out to add one"),
			"name":          str("the place, as players are told it"),
			"world":         integer("the world index, or -1 for everywhere"),
			"x":             number("the middle"),
			"z":             number("the middle"),
			"beside":        str("instead of world, x and z: an online character standing in the middle"),
			"radius":        number("how far from the middle"),
			"most":          integer("one player's characters there at once"),
			"crowd":         integer("only while at least this many of other players' characters are there; 0 always"),
			"grace_seconds": integer("how long they are given (120)"),
			"action":        strEnum("what is done", database.BoxWatch, database.BoxWarn, database.BoxHome, database.BoxRemove),
			"enabled":       boolean("false keeps the rule but turns it off"),
			"note":          str("for the GMs"),
		}),
		Handler: func(c *opCtx) (any, error) {
			var req struct {
				ID      int      `json:"id"`
				Name    *string  `json:"name"`
				World   *int     `json:"world"`
				X       *float64 `json:"x"`
				Z       *float64 `json:"z"`
				Beside  string   `json:"beside"`
				Radius  *float64 `json:"radius"`
				Most    *int     `json:"most"`
				Crowd   *int     `json:"crowd"`
				Grace   *int     `json:"grace_seconds"`
				Action  *string  `json:"action"`
				Enabled *bool    `json:"enabled"`
				Note    *string  `json:"note"`
			}
			if err := c.decode(&req); err != nil {
				return nil, err
			}
			r := database.BoxRule{World: -1, Grace: 120, Action: database.BoxWatch, Enabled: true}
			if req.ID != 0 {
				rules, err := c.s.d.DB.BoxRules()
				if err != nil {
					return nil, err
				}
				for _, old := range rules {
					if old.ID == req.ID {
						r = old
					}
				}
				if r.ID == 0 {
					return nil, notFound("no boxing rule %d", req.ID)
				}
			}
			if req.Beside != "" {
				if c.s.d.World == nil {
					return nil, badRequest("no world is running")
				}
				found := false
				for _, p := range c.s.d.World.PlayerStates() {
					if strings.EqualFold(p.Name, req.Beside) {
						r.World, r.X, r.Z, found = int(p.World), float64(p.X), float64(p.Z), true
					}
				}
				if !found {
					return nil, badRequest("%s is not online", req.Beside)
				}
			}
			given(&r.Name, req.Name)
			given(&r.World, req.World)
			given(&r.X, req.X)
			given(&r.Z, req.Z)
			given(&r.Radius, req.Radius)
			given(&r.Most, req.Most)
			given(&r.Crowd, req.Crowd)
			given(&r.Grace, req.Grace)
			given(&r.Action, req.Action)
			given(&r.Enabled, req.Enabled)
			given(&r.Note, req.Note)
			if err := database.CheckGMText(r.Name); err != nil { // players are told it
				return nil, badRequest("%v", err)
			}
			id, err := c.s.d.DB.SaveBoxRule(r)
			if err != nil {
				return nil, badRequest("%v", err)
			}
			r.ID = id
			c.s.audit(c.a, "live", "boxrules", nil, nil, nil, fmt.Sprintf("boxing rule %d: %+v", id, r))
			return map[string]any{"rule": r}, nil
		},
	})
	s.addOp(&Op{
		Name: "delete_boxing_rule", Title: "Delete a boxing rule", Scope: scopeAdmin, Destructive: true,
		Description: "Take a boxing rule away. To stop it for a while, set_boxing_rule with enabled false instead.",
		Input:       obj(map[string]any{"id": integer("the rule")}, "id"),
		Handler: func(c *opCtx) (any, error) {
			var req struct {
				ID int `json:"id"`
			}
			if err := c.decode(&req); err != nil {
				return nil, err
			}
			if err := c.s.d.DB.DeleteBoxRule(req.ID); err != nil {
				return nil, badRequest("%v", err)
			}
			c.s.audit(c.a, "live", "boxrules", nil, nil, nil, fmt.Sprintf("boxing rule %d deleted", req.ID))
			return map[string]any{"deleted": req.ID}, nil
		},
	})
	s.addOp(&Op{
		Name: "set_boxing_exempt", Title: "Exempt a household", Scope: scopeAdmin,
		Description: "Stop counting an account with the others on its connection (family or housemates), or count it again. " +
			"Its own characters are still one player's.",
		Input: obj(map[string]any{
			"accountid": integer("the account"),
			"exempt":    boolean("true exempts it, false takes that back"),
			"note":      str("why"),
		}, "accountid", "exempt"),
		Handler: func(c *opCtx) (any, error) {
			var req struct {
				AccountID int    `json:"accountid"`
				Exempt    bool   `json:"exempt"`
				Note      string `json:"note"`
			}
			if err := c.decode(&req); err != nil {
				return nil, err
			}
			acc, err := c.s.accountByID(req.AccountID)
			if err != nil {
				return nil, notFound("no account %d", req.AccountID)
			}
			if err := c.s.d.DB.SetBoxExempt(acc.ID, req.Exempt, req.Note, c.a.Username, time.Now()); err != nil {
				return nil, err
			}
			c.s.audit(c.a, "live", "boxexempt", nil, nil, nil, fmt.Sprintf("account %d boxing exempt: %v (%s)", acc.ID, req.Exempt, req.Note))
			return map[string]any{"accountid": acc.ID, "exempt": req.Exempt}, nil
		},
	})
}

// given takes a value that was given.
func given[T any](to, from *T) {
	if from != nil {
		*to = *from
	}
}
