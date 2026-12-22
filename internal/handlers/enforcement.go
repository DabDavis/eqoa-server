package handlers

import (
	"fmt"
	"log"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// enforcement.go: who may mute and suspend, and for how long (chatmute.go,
// suspend.go). The GM Jibrish, 2026-12-21: the top rank GMs alone; "cap both
// mutes and suspensions at 7 days, higher requiring" an owner.
//
//   - An owner is an account of gm.admin_level (2) or more. A top rank GM is an
//     owner, or a GM (acctlevel 1 or more) of world.enforcement_accounts: the
//     level alone does not tell one, the test accounts have it too.
//   - Past enforceCap only an owner may go, and only an owner may change or
//     lift what an owner gave past it.
//   - Never an account at or above the GM's own level.
//   - Every use is a "live" line in gm_audit (database.AuditGMLive).

// enforceCap is the longest mute or suspension of a top rank GM who is no
// owner; enforceMost an owner's: a year.
const (
	enforceCap  = 7 * 24 * time.Hour
	enforceMost = 365 * 24 * time.Hour
)

// enforceSpans is how a span is typed, for the usage lines.
const enforceSpans = "10m, 5h, 2d or 1d12h (a bare number is hours); 0 lifts; no time: what holds"

var enforcers = struct {
	mu    sync.RWMutex
	names map[string]bool
	owner int
}{owner: 2}

// SetEnforcementAccounts sets world.enforcement_accounts (usernames, any case)
// and the owners' level (gm.admin_level, never below 2: a server that runs its
// panel at level 1 does not make every level 1 GM an owner).
func SetEnforcementAccounts(names []string, ownerLevel int) {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		if n = strings.ToLower(strings.TrimSpace(n)); n != "" {
			m[n] = true
		}
	}
	enforcers.mu.Lock()
	enforcers.names, enforcers.owner = m, max(ownerLevel, 2)
	enforcers.mu.Unlock()
	log.Printf("Enforcement: accounts of level %d, and %d GM account(s) of world.enforcement_accounts, may mute and suspend",
		max(ownerLevel, 2), len(m))
}

// enforcer is what sess's account may do: its level, whether it is a top rank
// GM's, and whether an owner's.
func (h *ChatHandler) enforcer(sess *session.Session) (level int, top, owner bool, err error) {
	if h.access == nil || sess.AccountID() == 0 {
		return 0, false, false, fmt.Errorf("no account levels")
	}
	if level, err = h.access.AccessLevel(sess.AccountID()); err != nil {
		return 0, false, false, err
	}
	enforcers.mu.RLock()
	defer enforcers.mu.RUnlock()
	if level >= enforcers.owner {
		return level, true, true, nil
	}
	if level < 1 || len(enforcers.names) == 0 {
		return level, false, false, nil
	}
	u, ok := h.access.(usernames)
	if !ok {
		return level, false, false, nil
	}
	name, err := u.Username(sess.AccountID())
	return level, err == nil && enforcers.names[strings.ToLower(strings.TrimSpace(name))], false, err
}

// enforceTarget is the account a GM's mute or suspension of a character names.
type enforceTarget struct {
	acct  int
	name  string
	owner bool // the GM is an owner
}

// enforceOn checks the GM and finds the account of the character named; what
// ("Mute", "Suspend") begins its lines. ok false: the GM has been told why.
func (h *ChatHandler) enforceOn(sess *session.Session, what, name string) (enforceTarget, bool) {
	refuse := func(why string) (enforceTarget, bool) {
		h.gmReply(sess, what+": "+why)
		return enforceTarget{}, false
	}
	mine, top, owner, err := h.enforcer(sess)
	if err != nil {
		return refuse("your account's level could not be read just now: try again.")
	}
	if !top {
		return refuse("only a top rank GM may do this.")
	}
	acct, shown, ok := h.muteSubject(name)
	if !ok {
		return refuse(fmt.Sprintf("no character named %q", name))
	}
	theirs, err := h.access.AccessLevel(acct)
	if err != nil {
		return refuse(fmt.Sprintf("%s's account's level could not be read just now: try again.", shown))
	}
	if theirs >= mine {
		return refuse(fmt.Sprintf("%s's account is at or above your level: you cannot %s it.", shown, strings.ToLower(what)))
	}
	return enforceTarget{acct: acct, name: shown, owner: owner}, true
}

// overCap is why a span is refused to who asks for it, or "".
func (t enforceTarget) overCap(span time.Duration) string {
	if span > enforceCap && !t.owner {
		return "7 days is the most you may give: longer is an owner's."
	}
	return ""
}

// ownersOwn reports a mute or suspension in force that an owner gave past the
// cap, which t's GM, no owner, may not change.
func (t enforceTarget) ownersOwn(now, since, until time.Time) bool {
	return !t.owner && now.Before(until) && until.Sub(since) > enforceCap
}

const enforceOwners = "%s's was given by an owner for longer than 7 days: only an owner may change it."

// enforceUnits are a span's units.
var enforceUnits = map[string]time.Duration{
	"m": time.Minute, "min": time.Minute, "mins": time.Minute, "minute": time.Minute, "minutes": time.Minute,
	"h": time.Hour, "hr": time.Hour, "hrs": time.Hour, "hour": time.Hour, "hours": time.Hour,
	"d": 24 * time.Hour, "day": 24 * time.Hour, "days": 24 * time.Hour,
}

// parseEnforceSpan is a GM's span, "10m", "5h", "2d", "1d12h", "10 minutes" or a
// bare number of hours: the span (0 lifts), or why it is refused.
func parseEnforceSpan(raw string) (time.Duration, string) {
	s := strings.ToLower(strings.Join(strings.Fields(raw), ""))
	bad := func(why string) (time.Duration, string) { return 0, fmt.Sprintf("%q %s", raw, why) }
	number := func(r rune) bool { return (r >= '0' && r <= '9') || r == '.' }
	if s == "" {
		return bad("is no time")
	}
	total, rest := 0.0, s
	for rest != "" {
		n := strings.IndexFunc(rest, func(r rune) bool { return !number(r) })
		if n < 0 {
			n = len(rest)
		}
		v, err := strconv.ParseFloat(rest[:n], 64)
		if err != nil {
			return bad("is not a time such as 10m, 5h or 2d")
		}
		whole := rest == s
		rest = rest[n:]
		u := strings.IndexFunc(rest, number)
		if u < 0 {
			u = len(rest)
		}
		unit, ok := enforceUnits[rest[:u]]
		if rest[:u] == "" && whole { // a bare number: hours
			unit, ok = time.Hour, true
		}
		if !ok {
			return bad("is not a time such as 10m, 5h or 2d")
		}
		total += v * unit.Seconds()
		rest = rest[u:]
	}
	secs := math.Round(total)
	switch {
	case secs > enforceMost.Seconds():
		return bad("is past 365 days")
	case total > 0 && secs == 0:
		return bad("is under a second")
	}
	return time.Duration(secs) * time.Second, ""
}

// enforceAudit logs what the GM did and writes its line in gm_audit.
func (h *ChatHandler) enforceAudit(sess *session.Session, gm *entity.Player, did string) {
	log.Printf("GM: account %d (%s) %s", sess.AccountID(), gm.Name, did)
	if h.guildAudit == nil {
		return
	}
	who := database.GMEdit{AccountID: sess.AccountID(), Via: "game"}
	if a := sess.RemoteAddr(); a != nil {
		who.IP = a.IP.String()
	}
	if _, err := h.guildAudit.AuditGMLive(who, gm.Name+" "+did); err != nil {
		log.Printf("GM: the audit line of that was not written: %v", err)
	}
}
