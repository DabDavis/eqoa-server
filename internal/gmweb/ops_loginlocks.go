package gmweb

import (
	"fmt"
	"log"
	"time"

	"github.com/eqoa/server/internal/auth"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/network/tcp"
)

// Failed logins on the panel (database/loginlimits.go): who has them and who is
// locked out by them (login_locks), and a GM's unlock (login_unlock), which each
// service that checks logins takes within a few seconds.

func loginLockJSON(f database.LoginFail, now time.Time) map[string]any {
	out := map[string]any{"accountid": f.AccountID, "username": f.Username, "service": f.Service, "fails": f.Fails,
		"last": stamp(f.Last), "locked": !f.Until.IsZero()}
	if !f.Until.IsZero() {
		out["until"], out["minutes"], out["byAddress"] = stamp(f.Until), auth.RetryMinutes(f.Until.Sub(now)), f.ByAddress
	}
	return out
}

func (s *Server) registerLoginLockOps() {
	s.addOp(&Op{
		Name: "login_locks", Title: "Failed logins and lockouts", Scope: scopeRead,
		Description: fmt.Sprintf("Accounts with failed logins in the last %d minutes, the locked out first: how many, the "+
			"latest, and for one locked out (\"Too many failed logins\") when it ends and whether it is for the account's own "+
			"attempts (%d) or its address's (%d, byAddress). service is what refused it: login (the login service) or game. "+
			"A name that is no account's is not listed. A few seconds behind.",
			int(auth.FailWindow.Minutes()), auth.FailsPerName, auth.FailsPerAddr),
		Input: obj(map[string]any{"account": idOrName("only this account, by name or accountid")}),
		Handler: func(c *opCtx) (any, error) {
			var req struct{ Account any }
			if err := c.decode(&req); err != nil {
				return nil, err
			}
			id := 0
			if req.Account != nil {
				acc, err := c.s.accountRef(req.Account)
				if err != nil {
					return nil, err
				}
				id = acc.ID
			}
			now := time.Now()
			l, err := c.s.d.DB.LoginFails(id, now)
			if err != nil {
				return nil, err
			}
			out := []map[string]any{}
			for _, f := range l {
				out = append(out, loginLockJSON(f, now))
			}
			return map[string]any{"accounts": out}, nil
		},
	})
	s.addOp(&Op{
		Name: "login_unlock", Title: "Unlock an account's login", Scope: scopeWrite,
		OtherAccounts: true,
		Description: "Let an account locked out by \"Too many failed logins\" try again now: its failed logins are " +
			"forgotten, and those of the address it was last tried from. Its password is not changed: a player who still " +
			"cannot get in types the whole password again, or needs a reset (pwreset_start). A lockout ends by itself " +
			"within 15 minutes. An account at or above your level is unlocked only by itself or a higher one.",
		Input: obj(map[string]any{
			"account": idOrName("the account, by name or accountid"),
			"reason":  str("why (kept in the audit log)"),
		}, "account"),
		Handler: func(c *opCtx) (any, error) {
			var req struct {
				Account any
				Reason  string
			}
			if err := c.decode(&req); err != nil {
				return nil, err
			}
			acc, err := c.s.accountRef(req.Account)
			if err != nil {
				return nil, err
			}
			if acc.ID != c.a.AccountID && acc.Level >= c.a.Level {
				return nil, forbidden("%s is at or above your level", acc.Username)
			}
			if err := c.s.d.DB.AddLoginUnlock(acc.ID, c.a.Username, time.Now()); err != nil {
				return nil, err
			}
			detail := "unlocked the login of " + acc.Username
			if req.Reason != "" {
				detail += ": " + clip(req.Reason, 200)
			}
			c.s.audit(c.a, "account", "accountinfo", map[string]any{"accountid": acc.ID}, nil, nil, detail)
			log.Printf("GM %s (%s): unlocked the login of %q", c.a.Username, c.a.Via, acc.Username)
			return map[string]any{"account": acc.Username, "accountid": acc.ID,
				"note": fmt.Sprintf("they can try again in about %d seconds", int(tcp.LoginWatchEvery.Seconds()))}, nil
		},
	})
}
