package handlers

import (
	"fmt"
	"sync"
	"time"

	"github.com/eqoa/server/internal/session"
	"github.com/eqoa/server/internal/shardchat"
)

// Slagbreath's shout limit (the owner, 2026-12-23): an account's shouts heard
// in any shoutLimitSpan, every character of it together. The other servers
// have none, and neither has a GM.
const (
	shoutLimitMost = 3
	shoutLimitSpan = time.Minute
)

// shoutLimits is when each account's last shouts were, the oldest first, at
// most shoutLimitMost of them. In memory alone: a restart forgets them.
type shoutLimits struct {
	mu     sync.Mutex
	byAcct map[int][]time.Time
}

// take counts a shout of the account at now, or is how long until it may shout
// again: a refused shout is not counted.
func (l *shoutLimits) take(acct int, now time.Time) (wait time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	at := l.byAcct[acct]
	for len(at) > 0 && now.Sub(at[0]) >= shoutLimitSpan {
		at = at[1:]
	}
	if len(at) >= shoutLimitMost {
		return shoutLimitSpan - now.Sub(at[0])
	}
	if l.byAcct == nil {
		l.byAcct = map[int][]time.Time{}
	}
	l.byAcct[acct] = append(at, now)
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
	SendErrorMessage(sess, fmt.Sprintf("You can %s %d times a minute. Try again in %d %s.", what, shoutLimitMost, secs, unit))
	return false
}
