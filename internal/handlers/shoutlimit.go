package handlers

import (
	"fmt"
	"sync"
	"time"

	"github.com/eqoa/server/internal/session"
	"github.com/eqoa/server/internal/shardchat"
)

// Slagbreath's shout limit (the owner, 2026-12-23; the refill 2027-01-01): an
// account, every character of it together, holds up to shoutLimitMost shouts
// and gets one back every shoutLimitRefill. The other servers have none, and
// neither has a GM.
const (
	shoutLimitMost   = 3
	shoutLimitRefill = 20 * time.Second
)

// shoutLimits is when each account holds all its shouts again. In memory
// alone: a restart forgets them.
type shoutLimits struct {
	mu     sync.Mutex
	byAcct map[int]time.Time
}

// take spends a shout of the account at now, or is how long until it has one
// again: a refused shout costs nothing.
func (l *shoutLimits) take(acct int, now time.Time) (wait time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	full := l.byAcct[acct]
	if full.Before(now) {
		full = now
	}
	if wait := full.Sub(now) - (shoutLimitMost-1)*shoutLimitRefill; wait > 0 {
		return wait
	}
	if l.byAcct == nil {
		l.byAcct = map[int]time.Time{}
	}
	l.byAcct[acct] = full.Add(shoutLimitRefill)
	return 0
}

// shoutAllowed counts the session's shout against Slagbreath's limit: false
// past it, the sender told how long to wait.
func (h *ChatHandler) shoutAllowed(sess *session.Session) bool {
	return h.withinLimit(sess, &h.shouts, "shout")
}

// withinLimit is shoutAllowed for the lines l counts, said as what ("shout").
func (h *ChatHandler) withinLimit(sess *session.Session, l *shoutLimits, what string) bool {
	if h.shards == nil || h.shards.Home != shardchat.Slagbreath || sess.AccountID() == 0 || h.isGM(sess) {
		return true
	}
	wait := l.take(sess.AccountID(), h.mutes.clock())
	if wait <= 0 {
		return true
	}
	unit := "seconds"
	secs := int((wait + time.Second - 1) / time.Second) // rounded up: never told too soon
	if secs == 1 {
		unit = "second"
	}
	SendErrorMessage(sess, fmt.Sprintf("You can %s again in %d %s.", what, secs, unit))
	return false
}
