package handlers

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// enforceWorld is muteWorld with Gm (account 1) a GM named "top", listed in
// world.enforcement_accounts, an owner (4), and a database for the suspensions.
func enforceWorld(t *testing.T) (*chatWorld, *muteClock, *database.SQLiteDB, map[string]*session.Session) {
	t.Helper()
	c, clk, gs, ps, by := muteWorld(t)
	os, _ := c.join(4, "Owner", 25030, 15030, 0)
	os.SetAccountID(4)
	c.h.SetAccessLevels(namedLevels{levels{1: 1, 2: 0, 3: 0, 4: 2}, map[int]string{1: "Top", 2: "p", 3: "b", 4: "o"}})
	SetEnforcementAccounts([]string{" tOP "}, 2)
	t.Cleanup(func() { SetEnforcementAccounts(nil, 2) })
	db, err := database.NewSQLite(filepath.Join(t.TempDir(), "e.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	c.h.SetChatMuteStore(db)
	c.h.SetSuspendStore(db)
	return c, clk, db, map[string]*session.Session{"gm": gs, "player": ps, "by": by, "owner": os}
}

// typed is what s was sent for a line it typed.
func typed(t *testing.T, c *chatWorld, s *session.Session, line string) string {
	t.Helper()
	drainAll(s)
	c.say(s, line)
	return strings.Join(texts(heard(t, s)), "\n")
}

// A GM off the list may do none of it (the control: on it, it may).
func TestEnforcementIsTheTopRanksAlone(t *testing.T) {
	c, _, db, s := enforceWorld(t)
	SetEnforcementAccounts([]string{"other", "p"}, 2)
	for _, l := range []string{"/mute Player 1m", "/hardmute Player 1m", "/muteall Player 1m", "/unmute Player", "/suspend Player 1m", "/unsuspend Player", "/mute Player"} {
		if got := typed(t, c, s["gm"], l); !strings.Contains(got, "only a top rank GM may do this") {
			t.Errorf("%s: %q", l, got)
		}
	}
	// a listed account that is no GM's has no GM command
	if got := typed(t, c, s["player"], "/mute Bystander 1m"); !strings.Contains(got, "Unrecognized command") {
		t.Errorf("a listed player: %q", got)
	}
	if _, ok, _ := db.Suspension(2); ok || len(c.h.muteHolds(2, "")) != 0 {
		t.Fatal("something was given")
	}
	SetEnforcementAccounts([]string{"top"}, 2)
	if got := typed(t, c, s["gm"], "/mute Player 1m"); !strings.Contains(got, "for 1 minute,") {
		t.Fatalf("on the list: %q", got)
	}
}

// 7 days is a top rank GM's most, an owner's a year; what an owner gave past it
// is an owner's to change, also once under 7 days of it are left.
func TestEnforcementCap(t *testing.T) {
	c, clk, _, s := enforceWorld(t)
	for _, cmd := range []string{"mute", "hardmute", "muteall", "suspend"} {
		if got := typed(t, c, s["gm"], "/"+cmd+" Player 7d1m"); !strings.Contains(got, "7 days is the most") {
			t.Errorf("%s past the cap: %q", cmd, got)
		}
		if got := typed(t, c, s["gm"], "/"+cmd+" Player 7d"); !strings.Contains(got, "for 7 days, until 2026-11-25 12:00 UTC") {
			t.Errorf("%s at the cap: %q", cmd, got)
		}
		if got := typed(t, c, s["owner"], "/"+cmd+" Player 30d"); !strings.Contains(got, "for 30 days,") {
			t.Errorf("%s, an owner's: %q", cmd, got)
		}
	}
	clk.at = clk.at.Add(25 * 24 * time.Hour)
	c.h.SetChatMuteStore(c.h.mutes.store) // read again: the start is kept in the table
	for _, l := range []string{"/mute Player 0", "/hardmute Player 1m", "/unmute Player", "/suspend Player 1m", "/suspend Player 0", "/unsuspend Player"} {
		if got := typed(t, c, s["gm"], l); !strings.Contains(got, "only an owner may change it") {
			t.Errorf("%s over an owner's: %q", l, got)
		}
	}
	typed(t, c, s["owner"], "/unmute Player")
	typed(t, c, s["owner"], "/unsuspend Player")
	if len(c.h.muteHolds(2, "")) != 0 || c.h.Suspended(2) {
		t.Fatal("an owner did not lift them")
	}
}

// A hard mute leaves guild and group alone; every other line and mail is
// stopped. The control: a shout mute stops no mail.
func TestHardMute(t *testing.T) {
	c, _, _, s := enforceWorld(t)
	ps, by := s["player"], s["by"]
	c.group(t, ps, c.gw.PlayerByName("Player"), by, c.gw.PlayerByName("Bystander"))
	typed(t, c, s["gm"], "/mute Player 5m")
	if _, muted := c.h.mailMuted(ps); muted {
		t.Fatal("a shout mute stops mail")
	}
	typed(t, c, s["gm"], "/hardmute Player 10m")
	drainAll(ps, by)
	c.say(ps, "sayline")
	shout0C01(c, ps, "shoutline")
	c.say(ps, "/t Bystander tellline")
	for _, w := range []string{"sayline", "shoutline", "tellline"} {
		if heardText(t, by, w) {
			t.Errorf("%q heard", w)
		}
	}
	n := 0
	for _, l := range heard(t, ps) {
		if l.text == "You are muted from all chat but guild and group for another 10 minutes." {
			n++
		}
	}
	if n != 3 {
		t.Errorf("answered %d times: %q", n, texts(heard(t, ps)))
	}
	drainAll(ps, by)
	c.mode(ps, ChatModeGroup)
	c.say(ps, "groupline")
	if !heardText(t, by, "groupline") {
		t.Error("group chat stopped")
	}
	p := c.gw.PlayerByName("Player")
	for kind, want := range map[string]bool{"guild": true, "group": true, "say": false, "shout": false, "whisper": false, "tell x": false, "hc": false} {
		if got := c.h.gmChatGate(ps, p, kind, "x"); got != want {
			t.Errorf("%s passes: %v", kind, got)
		}
	}
	if _, muted := c.h.mailMuted(ps); !muted {
		t.Error("mail not stopped")
	}
}

// A muted account's gram is refused, told why, and files nothing.
func TestMutedMail(t *testing.T) {
	c, _, _, s := enforceWorld(t)
	m := NewMailHandler(c.gw, nil)
	m.muted = c.h.mailMuted
	send := func() {
		drainAll(s["player"])
		if err := m.handleRequest(s["player"], incoming(0x0D01, []byte{1})); err != nil {
			t.Fatal(err)
		}
	}
	send()
	if heardText(t, s["player"], "You are muted") {
		t.Fatal("the control: refused with no mute")
	}
	typed(t, c, s["gm"], "/hardmute Player 10m")
	send()
	if !heardText(t, s["player"], "You are muted from all chat but guild and group") {
		t.Fatal("a muted account's mail went on")
	}
}

// A suspension: told, ejected, refused at the handshake and at character
// selection until its end; every account but its own let in.
func TestSuspend(t *testing.T) {
	c, clk, db, s := enforceWorld(t)
	drainAll(s["player"])
	if got := typed(t, c, s["gm"], "/suspend Player 1d12h"); !strings.Contains(got, "suspended from this server for 1 day 12 hours, until 2026-11-20 00:00 UTC") {
		t.Fatalf("the GM's line: %q", got)
	}
	if !heardText(t, s["player"], "A GM has suspended your account for 1 day 12 hours.") {
		t.Error("the player was not told")
	}
	if _, gone := s["player"].ReplacedFor(); !gone && !s["player"].PendingTermination() {
		t.Error("the player was not ejected")
	}
	if _, gone := s["by"].ReplacedFor(); gone {
		t.Error("a bystander was ejected")
	}
	if got := typed(t, c, s["gm"], "/suspend Player"); !strings.Contains(got, "suspended for another 1 day 12 hours (by Gm)") {
		t.Errorf("what holds: %q", got)
	}
	if !c.h.Suspended(2) || c.h.Suspended(3) || c.h.Suspended(0) {
		t.Fatal("who is suspended")
	}
	// the two places a client comes in by
	back, _ := c.join(9, "Alt", 0, 0, 0)
	back.SetAccountID(2)
	drainAll(back)
	ch := &CharacterHandler{suspended: c.h.Suspended}
	if err := ch.HandleSelectedChar(back, incoming(protocol.OpcodeSelectedChar, nil)); err != nil {
		t.Fatal(err)
	}
	refused := false
	for _, l := range back.Queue().PeekPending() {
		d := l.Data()
		refused = refused || (len(d) >= 2 && protocol.GameOpcode(uint16(d[0])|uint16(d[1])<<8) == protocol.OpcodeAdminEjectDC)
	}
	if !refused {
		t.Error("character selection let it in")
	}
	if refuseSuspended(s["by"], c.h.Suspended, 3) || !refuseSuspended(back, c.h.Suspended, 2) {
		t.Error("refuseSuspended")
	}
	clk.at = clk.at.Add(36 * time.Hour)
	if c.h.Suspended(2) {
		t.Error("still suspended at its end")
	}
	typed(t, c, s["gm"], "/suspend Player 1h")
	if got := typed(t, c, s["gm"], "/unsuspend Player"); !strings.Contains(got, "it may sign in") || c.h.Suspended(2) {
		t.Errorf("lifted: %q", got)
	}
	if got := typed(t, c, s["gm"], "/suspend Owner 1h"); !strings.Contains(got, "at or above your level") {
		t.Errorf("an owner suspended: %q", got)
	}
	for _, bad := range []string{"/suspend", "/suspend Player soon", "/suspend Player -1h", "/suspend Nobody 1h", "/unsuspend Player 1h"} {
		typed(t, c, s["gm"], bad)
	}
	if _, ok, err := db.Suspension(2); ok || err != nil {
		t.Errorf("a bad line suspended (%v)", err)
	}
}

type failingSuspends struct{ suspendStore }

func (failingSuspends) Suspension(int) (database.Suspension, bool, error) {
	return database.Suspension{}, false, errors.New("locked")
}

// An unreadable table keeps nobody out.
func TestSuspendTableUnread(t *testing.T) {
	c, _, _, _ := enforceWorld(t)
	c.h.SetSuspendStore(failingSuspends{})
	if c.h.Suspended(2) {
		t.Fatal("refused on an error")
	}
}

type enforceAudits struct{ got []string }

func (a *enforceAudits) AuditGMLive(_ database.GMEdit, detail string) (int64, error) {
	a.got = append(a.got, detail)
	return 1, nil
}

// Each mute, suspension and lift is one line of the audit log; a refusal none.
func TestEnforcementAudited(t *testing.T) {
	c, _, _, s := enforceWorld(t)
	a := &enforceAudits{}
	c.h.SetGuildGM(nil, a)
	for _, l := range []string{"/mute Player 1m", "/hardmute Player 1h", "/mute Player 0", "/unmute Player", "/suspend Player 1h", "/unsuspend Player", "/mute Player 8d", "/mute Player"} {
		typed(t, c, s["gm"], l)
	}
	if len(a.got) != 6 || !strings.HasPrefix(a.got[4], "Gm suspended Player's account 2 for 1 hour") {
		t.Fatalf("%d lines: %q", len(a.got), a.got)
	}
}

// /petition player files under Player Issue with who the name is; /petition
// help and bare words under Help Request; a muted player's goes through.
func TestPetitionCommand(t *testing.T) {
	c, h, db, as, bs := bugWorld(t)
	h.limit.off = true
	c.h.SetSuspendStore(db)
	c.h.mutes.set(2, database.ChatMuteAll, time.Now().Add(time.Hour), "Gm")
	c.h.mutes.set(1, database.ChatMuteShout, time.Now().Add(time.Hour), "Gm")
	SendClientMessage(as, "Bob says something rude")
	bs.Queue().GetPending()
	chat(t, c, as, "/petition player bob he keeps insulting me")
	if got := sentText(t, as); !strings.Contains(got, "your petition is Ticket #1001") {
		t.Fatalf("the filer was told %q", got)
	}
	if got := sentText(t, bs); !strings.Contains(got, "Ticket #1001 from Ann (Player Issue / Sent from chat)") {
		t.Fatalf("the GMs were told %q", got)
	}
	chat(t, c, as, "#petition help my corpse is under the floor")
	chat(t, c, as, "/petition where is my boat")
	chat(t, c, as, "/petition player Nobodyhere stole from me")
	if got := sentText(t, as); !strings.Contains(got, `No character here is named "Nobodyhere"`) {
		t.Errorf("an unknown name: %q", got)
	}
	for _, l := range []string{"/petition", "/petition help", "/petition player Bob"} { // these say how, and file nothing
		chat(t, c, as, l)
		if got := sentText(t, as); !strings.Contains(got, petitionUsage) {
			t.Errorf("%s: %q", l, got)
		}
	}
	v := views(t, db)
	if len(v) != 4 {
		t.Fatalf("%d petitions", len(v))
	}
	r := v[1001].Reported
	if r == nil || !r.Found || r.Name != "Bob" || r.AccountID != 1 || !r.Online || len(r.Holds) != 1 {
		t.Fatalf("the reported: %+v", r)
	}
	shown := false
	for _, l := range v[1001].Lines {
		shown = shown || strings.Contains(l.Text, "something rude")
	}
	if !shown || v[1001].Character.Name != "Ann" {
		t.Error("the chat before the report is not in the view")
	}
	if v[1002].Reported != nil || v[1004].Reported == nil || v[1004].Reported.Found {
		t.Errorf("reported: %+v %+v", v[1002].Reported, v[1004].Reported)
	}
	for kind, want := range map[string]int{"player": 2, "help": 2, "feature": 0, "other": 4} {
		if l, err := db.Petitions(database.PetitionQuery{Kind: kind}); err != nil || l.Matching != want {
			t.Errorf("kind %s: %d %v", kind, l.Matching, err)
		}
	}
	if a, b := CSNames(helpCategory, 40); a != "Help Request" || b == "" {
		t.Errorf("the form's: %q %q", a, b)
	}
}

// A mute account (world.mute_accounts) has the four chat mutes, 7 days at most,
// on players' accounts alone, and no other GM command.
func TestAMuteAccountMutesAndNothingElse(t *testing.T) {
	c, _, db, s := enforceWorld(t)
	SetMuteAccounts([]string{" P "})
	t.Cleanup(func() { SetMuteAccounts(nil) })
	p := s["player"] // account 2, "p", no GM's level
	for _, l := range []string{"/mute Bystander 1m", "#hardmute Bystander 1m", "/muteall Bystander 7d", "/mute Bystander"} {
		if got := typed(t, c, p, l); strings.Contains(got, "Unrecognized") || strings.Contains(got, "only a top rank") {
			t.Errorf("%s: %q", l, got)
		}
	}
	if len(c.h.muteHolds(3, "")) == 0 {
		t.Fatal("the bystander is not muted")
	}
	if got := typed(t, c, p, "/mute Bystander 7d1m"); !strings.Contains(got, "7 days is the most") {
		t.Errorf("past the cap: %q", got)
	}
	if got := typed(t, c, p, "/unmute Bystander"); !strings.Contains(got, "may chat again") || len(c.h.muteHolds(3, "")) != 0 {
		t.Errorf("unmute: %q", got)
	}
	for _, l := range []string{"/suspend Bystander 1m", "#suspend Bystander 1m", "/unsuspend Bystander", "#goto 1 2 3", "#setlevel 60", "#kill"} {
		if got := typed(t, c, p, l); !strings.Contains(got, "Unrecognized command") {
			t.Errorf("%s: %q", l, got)
		}
	}
	if _, ok, _ := db.Suspension(3); ok {
		t.Fatal("suspended")
	}
	// never a GM's or an owner's account
	for _, l := range []string{"/mute Gm 1m", "/muteall Owner 1m", "/unmute Gm"} {
		if got := typed(t, c, p, l); !strings.Contains(got, "at or above your level") {
			t.Errorf("%s: %q", l, got)
		}
	}
	// what an owner gave past the cap stays an owner's
	typed(t, c, s["owner"], "/mute Bystander 30d")
	if got := typed(t, c, p, "/unmute Bystander"); !strings.Contains(got, "only an owner may change it") {
		t.Errorf("over an owner's: %q", got)
	}
	// off the list it is a player again
	SetMuteAccounts(nil)
	if got := typed(t, c, p, "/mute Bystander 1m"); !strings.Contains(got, "Unrecognized command") {
		t.Errorf("off the list: %q", got)
	}
}

// A suspend account (world.suspend_accounts) suspends players' accounts for 4
// hours at most, the reason required, and changes or lifts its own alone.
func TestASuspendAccount(t *testing.T) {
	c, clk, db, s := enforceWorld(t)
	SetSuspendAccounts([]string{" P "})
	t.Cleanup(func() { SetSuspendAccounts(nil) })
	p := s["player"] // account 2, "p", no GM's level
	held := func() database.Suspension {
		row, ok, err := db.Suspension(3)
		if err != nil || !ok {
			return database.Suspension{}
		}
		return row
	}
	// no reason, past 4 hours, no time: refused, nothing kept
	for l, want := range map[string]string{
		"/suspend Bystander 1h":          "give the reason",
		"#suspend Bystander 4 hours":     "give the reason",
		"/suspend Bystander 4h1m spam":   "4 hours is the most",
		"/suspend Bystander 5 hours x":   "4 hours is the most",
		"/suspend Bystander 1h 30m":      "give the reason",
		"/suspend Bystander spamming":    "is not a time",
		"/suspend Bystander":             "is not suspended",
		"/suspend":                       "<time> <reason>",
		"/unsuspend Bystander and more":  "<time> <reason>",
		"/suspend Gm 1h spam":            "at or above your level",
		"/suspend Owner 1h spam":         "at or above your level",
		"/mute Bystander 1m":             "Unrecognized command",
		"#goto 1 2 3":                    "Unrecognized command",
		"/suspend Nobody 1h spam":        "no character named",
		"/unsuspend Bystander":           "it may sign in",
		"/suspend Bystander 0":           "it may sign in",
		"/suspend Bystander 4 minutes x": "for 4 minutes",
	} {
		if got := typed(t, c, p, l); !strings.Contains(got, want) {
			t.Errorf("%s: %q, want %q", l, got, want)
		}
		if l != "/suspend Bystander 4 minutes x" && held().ByAccount != 0 {
			t.Fatalf("%s: suspended", l)
		}
		if l == "/suspend Bystander 4 minutes x" {
			typed(t, c, p, "/unsuspend Bystander")
		}
	}
	if got := typed(t, c, p, "/suspend Bystander 4 hours spamming the shouts"); !strings.Contains(got, "for 4 hours,") {
		t.Fatalf("at the cap: %q", got)
	}
	if row := held(); row.Reason != "spamming the shouts" || row.ByAccount != 2 || row.GM != "Player" ||
		!row.Until.Equal(clk.now().Add(4*time.Hour)) {
		t.Fatalf("the row: %+v", row)
	}
	if got := typed(t, c, p, "/suspend Bystander"); !strings.Contains(got, "another 4 hours (by Player)") ||
		!strings.Contains(got, "Reason: spamming the shouts") {
		t.Errorf("what holds: %q", got)
	}
	// its own it may shorten and lift
	if got := typed(t, c, p, "/suspend Bystander 30m less"); !strings.Contains(got, "for 30 minutes,") || held().Reason != "less" {
		t.Errorf("shorter: %q %+v", got, held())
	}
	if got := typed(t, c, p, "/unsuspend Bystander"); !strings.Contains(got, "it may sign in") || c.h.Suspended(3) {
		t.Errorf("lifted: %q", got)
	}
	// another GM's it may neither change nor lift, until it has ended
	typed(t, c, s["gm"], "/suspend Bystander 1h")
	for _, l := range []string{"/suspend Bystander 2h longer", "/suspend Bystander 1m shorter", "/unsuspend Bystander", "/suspend Bystander 0"} {
		if got := typed(t, c, p, l); !strings.Contains(got, "another GM") {
			t.Errorf("%s over a GM's: %q", l, got)
		}
	}
	if row := held(); row.GM != "Gm" || row.ByAccount != 1 || !c.h.Suspended(3) {
		t.Fatalf("a GM's was changed: %+v", row)
	}
	if got := typed(t, c, p, "/suspend Bystander"); !strings.Contains(got, "(by Gm)") || strings.Contains(got, "Reason:") {
		t.Errorf("a GM's holds: %q", got)
	}
	clk.at = clk.at.Add(time.Hour + time.Second)
	if got := typed(t, c, p, "/suspend Bystander 10m after it"); !strings.Contains(got, "for 10 minutes,") {
		t.Errorf("after it ended: %q", got)
	}
	// a GM may change a suspend account's
	if got := typed(t, c, s["gm"], "/unsuspend Bystander"); !strings.Contains(got, "it may sign in") {
		t.Errorf("a GM's lift: %q", got)
	}
	// a top rank GM's time is still the whole line, with no reason
	if got := typed(t, c, s["gm"], "/suspend Bystander 1 day 12 hours"); !strings.Contains(got, "for 1 day 12 hours,") || held().Reason != "" {
		t.Errorf("a GM's words: %q", got)
	}
	// off the list it is a player again
	SetSuspendAccounts(nil)
	if got := typed(t, c, p, "/suspend Bystander 1m x"); !strings.Contains(got, "Unrecognized command") {
		t.Errorf("off the list: %q", got)
	}
}

func TestSplitSpanReason(t *testing.T) {
	for line, want := range map[string][2]string{
		"1h spam":                 {"1h", "spam"},
		"4 hours spam in shout":   {"4 hours", "spam in shout"},
		"1h 30m being rude":       {"1h 30m", "being rude"},
		"1 hour 30 minutes x":     {"1 hour 30 minutes", "x"},
		"2 2nd warning":           {"2", "2nd warning"},
		"30m 2 accounts spamming": {"30m", "2 accounts spamming"},
		"1d12h":                   {"1d12h", ""},
		"soon because":            {"soon", "because"},
	} {
		span, reason := splitSpanReason(strings.Fields(line))
		if span != want[0] || reason != want[1] {
			t.Errorf("%q: %q %q", line, span, reason)
		}
	}
}
