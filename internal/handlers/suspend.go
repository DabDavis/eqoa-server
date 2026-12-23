package handlers

import (
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// suspend.go: a top rank GM's timed suspensions, per account (the GM Jibrish,
// 2026-12-21; enforcement.go says who may and how long).
//
//   - #suspend <name> <time>: every session of the account is told and
//     ejected, and until the end its sign-in and its choice of a character are
//     refused. 0 or #unsuspend lifts it, no time says what holds. It ends by
//     itself.
//   - Table suspensions (database/suspensions.go), read at each sign-in. Each
//     shard keeps its own, as the mutes: the Station login is every shard's, so
//     it is not refused there.
//   - A refused client is sent Disconnect(14), "You have been ejected by a
//     server administrator.": a password's refusal would have it type its
//     password again.

const suspendUsage = "Usage: #suspend <name> <time> | #unsuspend <name>; time: " + enforceSpans

// suspendStore keeps the suspensions (database.SQLiteDB).
type suspendStore interface {
	Suspension(accountID int) (database.Suspension, bool, error)
	SetSuspension(s database.Suspension) error
	ClearSuspension(accountID int) error
}

// SetSuspendStore gives #suspend its table. Without it nobody is suspended.
func (h *ChatHandler) SetSuspendStore(s suspendStore) { h.suspends = s }

// suspension is the account's suspension in force.
func (h *ChatHandler) suspension(acct int) (database.Suspension, bool, error) {
	if h.suspends == nil || acct == 0 {
		return database.Suspension{}, false, nil
	}
	s, ok, err := h.suspends.Suspension(acct)
	return s, ok && err == nil && h.mutes.clock().Before(s.Until), err
}

// Suspended reports whether the account may not sign in now. An unreadable
// table suspends nobody: it would keep every player out.
func (h *ChatHandler) Suspended(acct int) bool {
	s, held, err := h.suspension(acct)
	if err != nil {
		log.Printf("Suspensions: account %d not read, let in: %v", acct, err)
	}
	if held {
		log.Printf("Suspensions: account %d refused until %s", acct, s.Until.UTC().Format(time.RFC3339))
	}
	return held
}

// refuseSuspended tells a suspended account's client so and reports it.
func refuseSuspended(sess *session.Session, suspended func(int) bool, acct int) bool {
	if suspended == nil || acct <= 0 || !suspended(acct) {
		return false
	}
	SendDisconnect(sess, protocol.OpcodeAdminEjectDC)
	return true
}

// suspendCommand is #suspend and #unsuspend (the file's doc).
func (h *ChatHandler) suspendCommand(sess *session.Session, gm *entity.Player, cmd string, args []string) {
	lift := cmd == "#unsuspend"
	if len(args) < 1 || (lift && len(args) != 1) {
		h.gmReply(sess, suspendUsage)
		return
	}
	if h.suspends == nil {
		h.gmReply(sess, "Suspend: this server keeps no suspensions.")
		return
	}
	t, ok := h.enforceOn(sess, "Suspend", args[0], false)
	if !ok {
		return
	}
	now := h.mutes.clock()
	was, held, err := h.suspension(t.acct)
	if err != nil {
		log.Printf("Suspensions: account %d not read: %v", t.acct, err)
		h.gmReply(sess, fmt.Sprintf("Suspend: %s's account could not be read just now: try again.", t.name))
		return
	}
	if !lift && len(args) == 1 { // what holds
		line := t.name + "'s account is not suspended."
		if held {
			line = fmt.Sprintf("%s's account is suspended for another %s (by %s).", t.name, muteSpan(was.Until.Sub(now)), was.GM)
		}
		h.gmReply(sess, line)
		h.gmReply(sess, suspendUsage)
		return
	}
	var span time.Duration
	if !lift {
		var why string
		if span, why = parseEnforceSpan(strings.Join(args[1:], " ")); why == "" {
			why = t.overCap(span)
		}
		if why != "" {
			h.gmReply(sess, "Suspend: "+why)
			return
		}
	}
	if t.ownersOwn(now, was.Since, was.Until) {
		h.gmReply(sess, "Suspend: "+fmt.Sprintf(enforceOwners, t.name))
		return
	}
	if span == 0 {
		if err = h.suspends.ClearSuspension(t.acct); err == nil {
			h.enforceAudit(sess, gm, fmt.Sprintf("lifted the suspension of %s's account %d", t.name, t.acct))
			h.gmReply(sess, t.name+"'s account is not suspended: it may sign in.")
		}
	} else {
		until := now.Add(span).UTC().Truncate(time.Second)
		err = h.suspends.SetSuspension(database.Suspension{AccountID: t.acct, Until: until, GM: gm.Name,
			Since: now.UTC().Truncate(time.Second)})
		if err == nil {
			h.muteTellAccount(t.acct, "A GM has suspended your account for "+muteSpan(span)+".")
			n := EjectAccount(h.sessionManager, t.acct)
			h.enforceAudit(sess, gm, fmt.Sprintf("suspended %s's account %d for %s (until %s; %d session(s) ejected)",
				t.name, t.acct, muteSpan(span), until.Format(time.RFC3339), n))
			h.gmReply(sess, fmt.Sprintf("%s's account is suspended from this server for %s, until %s UTC: every character of it.",
				t.name, muteSpan(span), until.Format("2006-01-02 15:04")))
		}
	}
	if err != nil {
		log.Printf("GM: %s's suspension of %s's account %d not kept: %v", gm.Name, t.name, t.acct, err)
		h.gmReply(sess, fmt.Sprintf("Suspend: %s's account's suspension could not be kept just now: try again.", t.name))
	}
}
