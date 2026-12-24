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

// suspend.go: timed suspensions, per account: a top rank GM's (the GM Jibrish,
// 2026-12-21) and a suspend account's (world.suspend_accounts, jibrish,
// 2026-12-23); enforcement.go says who may and how long.
//
//   - #suspend <name> <time>: every session of the account is told and
//     ejected, and until the end its sign-in and its choice of a character are
//     refused. 0 or #unsuspend lifts it, no time says what holds. It ends by
//     itself.
//   - A suspend account's: #suspend <name> <time> <reason>, the reason kept,
//     shown with what holds and written to the audit line.
//   - Table suspensions (database/suspensions.go), read at each sign-in. Each
//     shard keeps its own, as the mutes: the Station login is every shard's, so
//     it is not refused there.
//   - A refused client is sent Disconnect(14), "You have been ejected by a
//     server administrator.": a password's refusal would have it type its
//     password again.

const suspendUsage = "Usage: #suspend <name> <time> | #unsuspend <name>; time: " + enforceSpans

// suspendReasonUsage is a suspend account's usage line.
const suspendReasonUsage = "Usage: #suspend <name> <time> <reason> | #unsuspend <name>; time: 30m or 2h, 4h at most (a bare number is hours)"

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
	usage := suspendUsage
	if _, top, _, _ := h.enforcer(sess); !top {
		usage = suspendReasonUsage
	}
	if len(args) < 1 || (lift && len(args) != 1) {
		h.gmReply(sess, usage)
		return
	}
	if h.suspends == nil {
		h.gmReply(sess, "Suspend: this server keeps no suspensions.")
		return
	}
	t, ok := h.enforceOn(sess, "Suspend", args[0], h.isSuspender(sess))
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
		if held && was.Reason != "" {
			h.gmReply(sess, "Reason: "+was.Reason)
		}
		h.gmReply(sess, usage)
		return
	}
	var span time.Duration
	var reason string // a suspend account's alone
	if !lift {
		spanText := strings.Join(args[1:], " ")
		if t.limited {
			spanText, reason = splitSpanReason(args[1:])
		}
		var why string
		if span, why = parseEnforceSpan(spanText); why == "" {
			if t.limited && span > suspendAccountCap {
				why = "4 hours is the most you may give."
			} else {
				why = t.overCap(span)
			}
		}
		if why != "" {
			h.gmReply(sess, "Suspend: "+why)
			return
		}
		if t.limited && span > 0 && reason == "" {
			h.gmReply(sess, "Suspend: give the reason after the time.")
			h.gmReply(sess, usage)
			return
		}
	}
	if t.ownersOwn(now, was.Since, was.Until) {
		h.gmReply(sess, "Suspend: "+fmt.Sprintf(enforceOwners, t.name))
		return
	}
	if t.limited && held && was.ByAccount != sess.AccountID() {
		h.gmReply(sess, fmt.Sprintf("Suspend: %s's was given by another GM: only a GM may change it.", t.name))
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
			Since: now.UTC().Truncate(time.Second), Reason: reason, ByAccount: sess.AccountID()})
		if err == nil {
			h.muteTellAccount(t.acct, "A GM has suspended your account for "+muteSpan(span)+".")
			n := EjectAccount(h.sessionManager, t.acct)
			did := fmt.Sprintf("suspended %s's account %d for %s (until %s; %d session(s) ejected)",
				t.name, t.acct, muteSpan(span), until.Format(time.RFC3339), n)
			if reason != "" {
				did += ": " + reason
			}
			h.enforceAudit(sess, gm, did)
			h.gmReply(sess, fmt.Sprintf("%s's account is suspended from this server for %s, until %s UTC: every character of it.",
				t.name, muteSpan(span), until.Format("2006-01-02 15:04")))
		}
	}
	if err != nil {
		log.Printf("GM: %s's suspension of %s's account %d not kept: %v", gm.Name, t.name, t.acct, err)
		h.gmReply(sess, fmt.Sprintf("Suspend: %s's account's suspension could not be kept just now: try again.", t.name))
	}
}

// splitSpanReason splits a suspend account's words after the name into the time
// and the reason. The time is the first word, with the unit after a bare number
// ("4 hours") and any further pieces ("1h 30m"); the reason is the rest.
func splitSpanReason(words []string) (span, reason string) {
	n := 0
	for n < len(words) {
		if n+1 < len(words) && bareNumber(words[n]) && enforceUnits[strings.ToLower(words[n+1])] != 0 {
			n += 2
			continue
		}
		if n > 0 && !spanPiece(words[n]) {
			break
		}
		n++
	}
	return strings.Join(words[:n], " "), strings.Join(words[n:], " ")
}

// bareNumber reports a word of digits and points alone.
func bareNumber(w string) bool {
	return w != "" && strings.Trim(w, "0123456789.") == ""
}

// spanPiece reports a word that is a time with its unit, as "30m" or "1d12h".
func spanPiece(w string) bool {
	if bareNumber(w) {
		return false
	}
	_, why := parseEnforceSpan(w)
	return why == ""
}
