package handlers

import (
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// chatmute.go — a GM's chat mutes by the hour, per account (a GM's ask, board
// entry 1656: "/mute playername 26 should shout chat mute for 1 day [2] hours.
// /mute playername .5 should mute for 30 minutes. /muteall playername 4 should
// mute them from all chat channels, not just /shout. This should apply to all
// characters on the account").
//
//   - #mute <name> <time>: the account's shouts stop for so long, and its LFG
//     and Zone lines with them (muteStops);
//     #hardmute <name> <time>: its every line but the guild's and the group's
//     (a raid's is the group's), and its mail (the GM Jibrish, 2026-12-21: "a
//     way to completely lock out their chats to outside of guild and group");
//     #muteall <name> <time>: its every chat line (what gmChatGate passes, the
//     Hardcore channel too), and its mail. 0 lifts that one; no time says what
//     holds; #unmute <name> lifts them all.
//   - Who may, how long, and how a time is typed: enforcement.go.
//   - The name is any character's, in the world or not.
//   - Kept in table chatmutes (database/chatmutes.go), one row per account and
//     scope, each with its own end: held in memory and read again once
//     chatMuteReread old, so a panel edit counts within that and a chat line
//     never waits on the database. A keep restart or a cold start reads the
//     table again: a mute outlives both.
//   - Players are told when a mute is put on or lifted, at each world entry
//     while it holds, and what is left at each line it stops. The words are
//     ours; each shard keeps its own mutes.

// chatMuteReread is how old the mutes held in memory may be.
const chatMuteReread = 30 * time.Second

// chatMuteUsage is the commands' usage line.
const chatMuteUsage = "Usage: #mute <name> <time> (shouts, LFG and Zone) | #hardmute <name> <time> (all but guild and group) | #muteall <name> <time> (all chat) | #unmute <name>; time: " + enforceSpans

// chatMuteStore keeps the mutes (database.SQLiteDB).
type chatMuteStore interface {
	ChatMutes() ([]database.ChatMute, error)
	SetChatMute(m database.ChatMute) error
	ClearChatMutes(accountID int, scope string) error
}

// chatMuteEnd is one mute: its start, its end and its GM's character.
type chatMuteEnd struct {
	since, until time.Time
	gm           string
}

// chatMuteAcct is an account's mutes by scope, apart. Never changed once kept:
// it is read with no lock held.
type chatMuteAcct map[string]chatMuteEnd

// chatMutes is the mutes held in memory.
type chatMutes struct {
	mu     sync.Mutex
	store  chatMuteStore
	byAcct map[int]chatMuteAcct
	now    func() time.Time // nil: time.Now
	read   time.Time        // when the store was last read
	gen    int              // counts the changes made here
}

func (c *chatMutes) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

// SetChatMuteStore gives the mutes their table. Without it a mute lasts until
// the process ends.
func (h *ChatHandler) SetChatMuteStore(s chatMuteStore) {
	h.mutes.mu.Lock()
	defer h.mutes.mu.Unlock()
	h.mutes.store, h.mutes.read = s, time.Time{}
}

// of is the account's mutes, the store read again when the last read is
// chatMuteReread old (with no lock held; taken only if nothing changed here
// meanwhile, else read again next time).
func (c *chatMutes) of(acct int) chatMuteAcct {
	c.mu.Lock()
	now := c.clock()
	if c.store != nil && (c.read.IsZero() || now.Sub(c.read) >= chatMuteReread) {
		c.read = now
		gen, store := c.gen, c.store
		c.mu.Unlock()
		rows, err := store.ChatMutes()
		c.mu.Lock()
		switch {
		case err != nil:
			log.Printf("ChatMutes: not read (%v); the ones held stand", err)
		case gen != c.gen:
			c.read = time.Time{}
		default:
			m := make(map[int]chatMuteAcct, len(rows))
			for _, r := range rows {
				if m[r.AccountID] == nil {
					m[r.AccountID] = chatMuteAcct{}
				}
				m[r.AccountID][r.Scope] = chatMuteEnd{since: r.Since, until: r.Until, gm: r.GM}
			}
			c.byAcct = m
		}
	}
	a := c.byAcct[acct]
	c.mu.Unlock()
	return a
}

// set keeps the account's mute of the scope until then (zero: lifted; scope
// "": every one lifted), the store first: on its error nothing changes.
func (c *chatMutes) set(acct int, scope string, until time.Time, gm string) error {
	c.mu.Lock()
	store := c.store
	now := c.clock()
	c.mu.Unlock()
	if store != nil {
		var err error
		if until.IsZero() {
			err = store.ClearChatMutes(acct, scope)
		} else {
			err = store.SetChatMute(database.ChatMute{AccountID: acct, Scope: scope, Until: until.UTC().Truncate(time.Second),
				GM: gm, Since: now.UTC().Truncate(time.Second)})
		}
		if err != nil {
			return err
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.byAcct == nil {
		c.byAcct = map[int]chatMuteAcct{}
	}
	a := chatMuteAcct{}
	if scope != "" {
		for k, e := range c.byAcct[acct] {
			a[k] = e
		}
		a[scope] = chatMuteEnd{since: now, until: until, gm: gm}
	}
	c.byAcct[acct] = a
	c.gen++
	return nil
}

// muteSpan is d as the players read it: rounded to the minute, then days,
// hours and minutes, each only when not 0; under 30 s "less than a minute".
func muteSpan(d time.Duration) string {
	if d < 30*time.Second {
		return "less than a minute"
	}
	m := int((d + 30*time.Second) / time.Minute)
	days, hours, mins := m/(24*60), m/60%24, m%60
	var parts []string
	plural := func(n int, one string) {
		if n == 1 {
			parts = append(parts, "1 "+one)
		} else if n > 1 {
			parts = append(parts, strconv.Itoa(n)+" "+one+"s")
		}
	}
	plural(days, "day")
	plural(hours, "hour")
	plural(mins, "minute")
	return strings.Join(parts, " ")
}

// chatMuteScopes is every scope, the widest first.
var chatMuteScopes = []string{database.ChatMuteAll, database.ChatMuteHard, database.ChatMuteShout}

// muteWhat is a scope as the lines say it.
func muteWhat(scope string) string {
	switch scope {
	case database.ChatMuteShout:
		return "shouting, LFG and Zone"
	case database.ChatMuteHard:
		return "all chat but guild and group"
	}
	return "all chat"
}

// muteStops reports whether a mute of the scope stops a line of the kind
// (gmChatGate's kinds, and "mail").
func muteStops(scope, kind string) bool {
	switch scope {
	case database.ChatMuteShout:
		return kind == "shout" || kind == lfgKind || kind == zoneKind // heard past a say's range too (lfgchannel.go, zonechat.go)
	case database.ChatMuteHard:
		return kind != "guild" && kind != "group"
	}
	return true
}

// mutedLine is the line a muted account's chat line of the kind is stopped
// with, and whether it is stopped: of the mutes that stop it, the one that ends
// last (the widest of two that end together).
func (h *ChatHandler) mutedLine(sess *session.Session, kind string) (string, bool) {
	acct := sess.AccountID()
	if acct == 0 {
		return "", false
	}
	a := h.mutes.of(acct)
	now := h.mutes.clock()
	by, until := "", now
	for _, scope := range chatMuteScopes {
		if e := a[scope]; muteStops(scope, kind) && e.until.After(until) {
			by, until = scope, e.until
		}
	}
	if by == "" {
		return "", false
	}
	return "You are muted from " + muteWhat(by) + " for another " + muteSpan(until.Sub(now)) + ".", true
}

// mailMuted is the line a muted account's mail is refused with, and whether it
// is: mail reaches anyone, so what stops a tell stops it.
func (h *ChatHandler) mailMuted(sess *session.Session) (string, bool) {
	return h.mutedLine(sess, "mail")
}

// muteHolds is the lines saying each mute of the account that holds.
func (h *ChatHandler) muteHolds(acct int, prefix string) []string {
	if acct == 0 {
		return nil
	}
	a := h.mutes.of(acct)
	now := h.mutes.clock()
	var out []string
	for i := len(chatMuteScopes) - 1; i >= 0; i-- {
		if e := a[chatMuteScopes[i]]; now.Before(e.until) {
			out = append(out, prefix+"muted from "+muteWhat(chatMuteScopes[i])+" for another "+muteSpan(e.until.Sub(now))+".")
		}
	}
	return out
}

// muteEntered is the world entry's hook: a line for each mute that holds.
func (h *ChatHandler) muteEntered(sess *session.Session, _ *entity.Player) {
	for _, l := range h.muteHolds(sess.AccountID(), "You are ") {
		SendErrorMessage(sess, l)
	}
}

// muteTellAccount sends line to every session of the account in the world.
func (h *ChatHandler) muteTellAccount(acct int, line string) {
	if h.sessionManager == nil {
		return
	}
	h.sessionManager.ForEach(func(s *session.Session) bool {
		if s.AccountID() == acct && s.CharacterInWorld() {
			SendErrorMessage(s, line)
		}
		return true
	})
}

// muteSubject is the account a GM's name names: a character in the world, else
// a character's row. ok false: none.
func (h *ChatHandler) muteSubject(name string) (acct int, shown string, ok bool) {
	if h.gameWorld != nil {
		if p := h.gameWorld.PlayerByName(name); p != nil && h.gameWorld.IsLivePlayer(p) {
			if s := h.gameWorld.FindSessionByEntityID(p.ServerID); s != nil && s.AccountID() != 0 {
				return s.AccountID(), p.Name, true
			}
		}
	}
	if h.resets != nil {
		if rec, err := h.resets.GetByName(name); err == nil && rec != nil && rec.AccountID != 0 {
			return rec.AccountID, rec.CharName, true
		}
	}
	return 0, "", false
}

// muteCommand is #mute, #hardmute, #muteall and #unmute (the file's doc).
func (h *ChatHandler) muteCommand(sess *session.Session, gm *entity.Player, cmd string, args []string) {
	scope := map[string]string{"#mute": database.ChatMuteShout, "#hardmute": database.ChatMuteHard, "#muteall": database.ChatMuteAll}[cmd]
	lift := scope == "" // #unmute: every one
	if len(args) < 1 || (lift && len(args) != 1) {
		h.gmReply(sess, chatMuteUsage)
		return
	}
	t, ok := h.enforceOn(sess, "Mute", args[0], h.isMuter(sess))
	if !ok {
		return
	}
	if !lift && len(args) == 1 { // what holds
		lines := h.muteHolds(t.acct, t.name+"'s account is ")
		if len(lines) == 0 {
			lines = []string{t.name + "'s account is not muted."}
		}
		for _, l := range append(lines, chatMuteUsage) {
			h.gmReply(sess, l)
		}
		return
	}
	var span time.Duration
	if !lift {
		var why string
		if span, why = parseEnforceSpan(strings.Join(args[1:], " ")); why == "" {
			why = t.overCap(span)
		}
		if why != "" {
			h.gmReply(sess, "Mute: "+why)
			return
		}
	}
	now := h.mutes.clock()
	for held, e := range h.mutes.of(t.acct) {
		if (lift || held == scope) && t.ownersOwn(now, e.since, e.until) {
			h.gmReply(sess, "Mute: "+fmt.Sprintf(enforceOwners, t.name))
			return
		}
	}
	var until time.Time
	if span > 0 {
		until = now.Add(span)
	}
	if err := h.mutes.set(t.acct, scope, until, gm.Name); err != nil {
		log.Printf("GM: %s's mute of %s's account %d not kept: %v", gm.Name, t.name, t.acct, err)
		h.gmReply(sess, fmt.Sprintf("Mute: %s's account's mute could not be kept just now: try again.", t.name))
		return
	}
	switch {
	case lift:
		h.enforceAudit(sess, gm, fmt.Sprintf("lifted every mute of %s's account %d", t.name, t.acct))
		h.muteTellAccount(t.acct, "A GM has lifted your chat mutes: you may chat again.")
		h.gmReply(sess, t.name+"'s account may chat again: its mutes are lifted.")
	case until.IsZero():
		h.enforceAudit(sess, gm, fmt.Sprintf("lifted %s's account %d's mute from %s", t.name, t.acct, muteWhat(scope)))
		h.muteTellAccount(t.acct, "A GM has lifted your mute from "+muteWhat(scope)+".")
		h.gmReply(sess, t.name+"'s account is no longer muted from "+muteWhat(scope)+".")
	default:
		h.enforceAudit(sess, gm, fmt.Sprintf("muted %s's account %d from %s for %s (until %s)", t.name, t.acct, muteWhat(scope),
			muteSpan(span), until.UTC().Format(time.RFC3339)))
		h.muteTellAccount(t.acct, "A GM has muted you from "+muteWhat(scope)+" for "+muteSpan(span)+".")
		h.gmReply(sess, fmt.Sprintf("%s's account is muted from %s for %s, until %s UTC: every character of it.", t.name,
			muteWhat(scope), muteSpan(span), until.UTC().Format("2006-01-02 15:04")))
	}
}
