package handlers

import (
	"strings"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// makeGuildWorld is gmWorld (the GM "Gm", 1, and "Player", 2, in the world) with the rows of an offline
// "Away" (3) and an online "Lead" (4), the guilds kept in the database, and #makeguild's guild handler and
// audit log.
type makeGuildWorld struct {
	*chatWorld
	gs, ps, ls *session.Session
	gp, pp, lp *entity.Player
	db         *database.SQLiteDB
	gh         *GuildHandler
}

func newMakeGuildWorld(t *testing.T) *makeGuildWorld {
	c, gs, gp, ps, pp := gmWorld(t)
	store, _ := gmRows(t, c)
	for _, r := range []*database.CharacterRecord{
		{CharName: "Away", AccountID: 3, Level: 40, TClass: 13, Race: 3},
		{CharName: "Lead", AccountID: 4, Level: 50},
	} {
		if err := store.Create(r); err != nil {
			t.Fatal(err)
		}
	}
	db := store.DB()
	if _, err := db.Exec(`INSERT INTO accountinfo (accountid, username) VALUES (1, 'gmacct')`); err != nil {
		t.Fatal(err)
	}
	c.h.SetResetStore(store)
	c.gw.SetGuildStore(db)
	ls, lp := c.join(4, "Lead", 25020, 15020, 0)
	ls.SetAccountID(4)
	gh := NewGuildHandler(c.sm)
	gh.SetGameWorld(c.gw)
	c.h.SetGuildGM(gh, db)
	for _, s := range []*session.Session{gs, ps, ls} {
		s.Queue().GetPending()
	}
	return &makeGuildWorld{chatWorld: c, gs: gs, ps: ps, ls: ls, gp: gp, pp: pp, lp: lp, db: db, gh: gh}
}

// kept is the guild named name as the database has it, or nil.
func (w *makeGuildWorld) kept(name string) *database.GuildRow {
	w.t.Helper()
	rows, err := w.db.LoadGuilds()
	if err != nil {
		w.t.Fatal(err)
	}
	for i := range rows {
		if rows[i].Name == name {
			return &rows[i]
		}
	}
	return nil
}

func keptRank(g *database.GuildRow, id uint32) int {
	for _, m := range g.Members {
		if m.ID == id {
			return m.Rank
		}
	}
	return -1
}

// guildByName is the world's guild of that name, or nil.
func (w *makeGuildWorld) guildByName(name string) *entity.Guild {
	for id := uint32(1); id < 20; id++ {
		if g := w.gw.GuildByID(id); g != nil && g.Name == name {
			return g
		}
	}
	return nil
}

// memberRecords is the 0x0468/3 records s was sent: id → rank, the last of each.
func memberRecords(t *testing.T, s *session.Session) map[int32]int32 {
	t.Helper()
	out := map[int32]int32{}
	for _, d := range sentAll(s, protocol.OpcodeGuildInfo) {
		if len(d) == 0 || d[0] != 3 {
			continue
		}
		r := open(t, append([]byte{0x68, 0x04}, d...), protocol.OpcodeGuildInfo)
		r.u8()
		id := r.signed()
		r.str8(24)
		r.signed()
		r.signed()
		r.signed()
		out[id] = r.signed()
	}
	return out
}

// toldText reports whether s was sent a coloured line holding text (heard reads only 0x0468's chat).
func toldText(s *session.Session, text string) bool {
	for _, d := range sentAll(s, protocol.OpcodeColoredChat) {
		if l, _ := readWideLine(d); strings.Contains(l, text) {
			return true
		}
	}
	return false
}

func guildSubs(s *session.Session) []byte {
	var subs []byte
	for _, d := range sentAll(s, protocol.OpcodeGuildInfo) {
		if len(d) > 0 {
			subs = append(subs, d[0])
		}
	}
	return subs
}

func TestMakeGuildArgs(t *testing.T) {
	for _, c := range []struct{ in, guild, who string }{
		{"Night Watch Away", "Night Watch", "Away"},
		{`"Bad Boys" Bob`, "Bad Boys", "Bob"},
		{`  "Bad  Boys"   Bob `, "Bad  Boys", "Bob"},
		{"Zion Bob", "Zion", "Bob"},
	} {
		if g, w, ok := makeGuildArgs(c.in); !ok || g != c.guild || w != c.who {
			t.Errorf("%q: %q %q %v", c.in, g, w, ok)
		}
	}
	for _, in := range []string{"", "Bob", `"Bad Boys"`, `"Bad Boys Bob`, `"" Bob`, `"Bad Boys" Bob Ann`} {
		if g, w, ok := makeGuildArgs(in); ok {
			t.Errorf("%q taken: %q %q", in, g, w)
		}
	}
}

// No guild of the name: it is made with the character, offline, its master, kept in the database, audited,
// and the GM told. The / spelling works as the # one.
func TestMakeGuildNewGuildOfflineCharacter(t *testing.T) {
	w := newMakeGuildWorld(t)
	w.say(w.gs, "/makeguild Night Watch Away")
	if got := gmReplies(t, w.gs); !hasLine(got, `guild "Night Watch" made`) || !hasLine(got, "Away its master") {
		t.Fatalf("the GM was told %q", got)
	}
	g := w.guildByName("Night Watch")
	if g == nil {
		t.Fatal("no guild")
	}
	rec, ok := w.gw.GuildMemberRecord(g, 3)
	if !ok || rec.Rank != entity.GuildRankLeader || rec.Name != "Away" || rec.Level != 40 || rec.Class != 13 || rec.Race != 3 {
		t.Fatalf("Away's record %+v %v", rec, ok)
	}
	k := w.kept("Night Watch")
	if k == nil || k.Leader != 3 || keptRank(k, 3) != entity.GuildRankLeader || len(k.Members) != 1 {
		t.Fatalf("kept %+v", k)
	}
	var n int
	var detail string
	if err := w.db.QueryRow(`SELECT COUNT(*), MAX(detail) FROM gm_audit WHERE action = 'live' AND detail LIKE '#makeguild%'`).Scan(&n, &detail); err != nil || n != 1 {
		t.Fatalf("audit: %d %v", n, err)
	}
	if !strings.Contains(detail, "Night Watch") || !strings.Contains(detail, "character 3:") {
		t.Errorf("audit detail %q", detail)
	}
	// a second use: the same guild, nothing new, said so
	w.say(w.gs, `#makeguild "night watch" Away`)
	if got := gmReplies(t, w.gs); !hasLine(got, "already the master") {
		t.Fatalf("again: %q", got)
	}
	if w.guildByName("night watch") != nil {
		t.Error("a second guild made for another case")
	}
}

// An existing guild: the character (online, a member) becomes its master, the master before it an Elder
// who stays; both clients and the kept rows say so.
func TestMakeGuildExistingGuildLeaderChange(t *testing.T) {
	w := newMakeGuildWorld(t)
	g, err := w.gw.CreateGuild("Bad Boys", w.lp)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.gw.JoinGuild(g, w.pp); err != nil {
		t.Fatal(err)
	}
	w.say(w.gs, `#makeguild "Bad Boys" Player`)
	if got := gmReplies(t, w.gs); !hasLine(got, `Player is now the master of "Bad Boys"`) || !hasLine(got, "Lead set down to Elder") {
		t.Fatalf("the GM was told %q", got)
	}
	if w.pp.GuildRank != entity.GuildRankLeader || w.lp.GuildRank != entity.GuildRankElder || w.lp.GuildID != g.ID {
		t.Fatalf("ranks: Player %d, Lead %d in %d", w.pp.GuildRank, w.lp.GuildRank, w.lp.GuildID)
	}
	if k := w.kept("Bad Boys"); k == nil || k.Leader != 2 || keptRank(k, 4) != entity.GuildRankElder || len(k.Members) != 2 {
		t.Fatalf("kept %+v", k)
	}
	// the old master's client: both records, its rank word and a line
	if got := memberRecords(t, w.ls); got[2] != 3 || got[4] != 2 {
		t.Errorf("Lead's client: %v", got)
	}
	if subs := guildSubs(w.ls); !strings.ContainsRune(string(subs), rune(entity.GuildWordRank)) {
		t.Errorf("Lead's subs %v", subs)
	}
	if !toldText(w.ls, "you are now an Elder") {
		t.Error("Lead was not told")
	}
	// the new master's
	if got := memberRecords(t, w.ps); got[2] != 3 || got[4] != 2 {
		t.Errorf("Player's client: %v", got)
	}
	if !toldText(w.ps, "has made you the master of the guild Bad Boys") {
		t.Error("Player was not told")
	}
}

// The character in another guild, its master: it leaves that one, whose lead passes to its member left,
// and leads the new one; the old guild's client sees it removed and the new lead, the character's gets a
// reset and its new guild whole.
func TestMakeGuildMovesFromAnotherGuild(t *testing.T) {
	w := newMakeGuildWorld(t)
	old, err := w.gw.CreateGuild("Old Guard", w.lp)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.gw.JoinGuild(old, w.pp); err != nil {
		t.Fatal(err)
	}
	w.say(w.gs, "#makeguild Fresh Lead")
	if got := gmReplies(t, w.gs); !hasLine(got, `Lead left "Old Guard", now led by Player`) {
		t.Fatalf("the GM was told %q", got)
	}
	fresh := w.guildByName("Fresh")
	if fresh == nil || w.lp.GuildID != fresh.ID || w.lp.GuildRank != entity.GuildRankLeader {
		t.Fatalf("Lead: %d %d", w.lp.GuildID, w.lp.GuildRank)
	}
	if _, in := w.gw.GuildMemberRecord(old, 4); in {
		t.Error("Lead still in Old Guard")
	}
	if w.pp.GuildID != old.ID || w.pp.GuildRank != entity.GuildRankLeader {
		t.Errorf("Player: %d %d", w.pp.GuildID, w.pp.GuildRank)
	}
	if k := w.kept("Old Guard"); k == nil || k.Leader != 2 || len(k.Members) != 1 {
		t.Errorf("Old Guard kept %+v", k)
	}
	if k := w.kept("Fresh"); k == nil || k.Leader != 4 {
		t.Errorf("Fresh kept %+v", k)
	}
	// Player's client: Lead removed (0x0468/4), Player's own record at master
	var removed bool
	for _, d := range sentAll(w.ps, protocol.OpcodeGuildInfo) {
		if len(d) > 1 && d[0] == 4 {
			removed = true
		}
	}
	if !removed || memberRecords(t, w.ps)[2] != 3 {
		t.Errorf("Player's client: removed %v, records %v", removed, memberRecords(t, w.ps))
	}
	// Lead's client: a reset, then Fresh whole, then the joined word
	subs := guildSubs(w.ls)
	if len(subs) < 4 || subs[0] != 2 || subs[1] != 1 || subs[2] != 3 || subs[len(subs)-1] != entity.GuildWordJoined {
		t.Errorf("Lead's subs %v", subs)
	}

	// the last member out ends the old guild: Player moved too
	w.say(w.gs, "#makeguild Fresh Player")
	if got := gmReplies(t, w.gs); !hasLine(got, `Player left "Old Guard", which ended`) || !hasLine(got, "Lead set down to Elder") {
		t.Fatalf("the GM was told %q", got)
	}
	if w.gw.GuildByID(old.ID) != nil || w.kept("Old Guard") != nil {
		t.Error("Old Guard not ended")
	}
}

// An unknown character: said, nothing made. A bad name: said, nothing made.
func TestMakeGuildUnknownCharacter(t *testing.T) {
	w := newMakeGuildWorld(t)
	w.say(w.gs, "#makeguild Night Watch Nobody")
	if got := gmReplies(t, w.gs); !hasLine(got, `no character named "Nobody"`) {
		t.Fatalf("the GM was told %q", got)
	}
	w.say(w.gs, "#makeguild Away")
	if got := gmReplies(t, w.gs); !hasLine(got, "Usage: #makeguild") {
		t.Fatalf("no name: %q", got)
	}
	w.say(w.gs, "#makeguild "+strings.Repeat("x", 64)+" Away")
	if got := gmReplies(t, w.gs); !hasLine(got, "not a guild name") {
		t.Fatalf("a long name: %q", got)
	}
	if w.guildByName("Night Watch") != nil || w.kept("Night Watch") != nil {
		t.Error("a guild was made")
	}
}

// A player's #makeguild and /makeguild are an unknown command, and nothing is made.
func TestMakeGuildIsAGMs(t *testing.T) {
	w := newMakeGuildWorld(t)
	w.say(w.ps, "#makeguild Night Watch Player")
	if got := heard(t, w.ps); len(got) != 1 || got[0].text != `Unrecognized command "#makeguild".` {
		t.Fatalf("a player's #makeguild: %+v", got)
	}
	w.ps.Queue().GetPending()
	w.say(w.ps, "/makeguild Night Watch Player")
	if w.guildByName("Night Watch") != nil || w.pp.GuildID != 0 {
		t.Fatal("a player made a guild")
	}
}
