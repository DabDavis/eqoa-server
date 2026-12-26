package handlers

import (
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
)

// finderFixture is a group fixture whose players are characters of a real
// database, with a guild handler and chat that keep the guild list.
type finderFixture struct {
	*groupFixture
	db   *database.SQLiteDB
	gh   *GuildHandler
	chat *ChatHandler
	id   map[string]uint32
}

func newFinderFixture(t *testing.T, names ...string) *finderFixture {
	t.Helper()
	db, err := database.NewSQLite(t.TempDir() + "/finder.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	f := &finderFixture{groupFixture: newGroupFixture(t, names...), db: db, id: map[string]uint32{}}
	store := database.NewSQLiteCharacterStore(db)
	for i, name := range names {
		rec := &database.CharacterRecord{CharName: name, AccountID: i + 1, Level: 10 + i, TClass: 7, Race: 1}
		if err := store.Create(rec); err != nil {
			t.Fatal(err)
		}
		f.id[name] = rec.ServerID
		p := f.p[name]
		p.CharServerID, p.Level, p.Class, p.Race = rec.ServerID, rec.Level, rec.TClass, rec.Race
	}
	f.world.SetGuildStore(db)
	f.gh = NewGuildHandler(f.sm)
	f.gh.SetGameWorld(f.world)
	f.gh.SetFinder(db)
	f.chat = NewChatHandler(f.sm)
	f.chat.SetGameWorld(f.world)
	f.chat.SetGuildGM(f.gh, nil)
	return f
}

// say types a line as name, and returns what each player was told in chat.
func (f *finderFixture) say(name, line string) {
	f.t.Helper()
	if err := f.chat.HandleSayChat(f.sess[name], incoming(protocol.OpcodeClientSayChat, wide(line, 0xFFFFFFFF))); err != nil {
		f.t.Fatal(err)
	}
}

// told is the chat and error lines name was sent since the last look.
func (f *finderFixture) told(name string) string {
	var out []string
	for _, m := range f.take(name) {
		op := protocol.GameOpcode(uint16(m[0]) | uint16(m[1])<<8)
		if op == protocol.OpcodeClientMessage || op == protocol.OpcodeErrorMessage {
			text, _ := readWideLine(m[2:])
			out = append(out, text)
		}
	}
	return strings.Join(out, "\n")
}

func (f *finderFixture) want(name string, parts ...string) {
	f.t.Helper()
	got := f.told(name)
	for _, p := range parts {
		if !strings.Contains(got, p) {
			f.t.Errorf("%s was told %q, want %q in it", name, got, p)
		}
	}
}

func TestGuildListAndApplications(t *testing.T) {
	f := newFinderFixture(t, "Ann", "Bob", "Cat", "Dee", "Eve")
	g, err := f.world.CreateGuild("Silver Dawn", f.p["Ann"])
	if err != nil {
		t.Fatal(err)
	}
	if err := f.world.JoinGuild(g, f.p["Bob"]); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"Ann", "Bob", "Cat", "Dee", "Eve"} {
		f.take(n)
	}

	f.say("Cat", "/guilds")
	f.want("Cat", "Silver Dawn: 2 members, 2 on, led by Ann")

	f.say("Cat", "/apply silver")
	f.want("Cat", "Your application to Silver Dawn is waiting for its officers.")
	f.want("Ann", "Cat (level 12", "asks to join Silver Dawn: /gaccept Cat or /gdecline Cat")
	if got := f.told("Bob"); got != "" {
		t.Errorf("a member below officer was told %q", got)
	}
	f.say("Cat", "/apply Silver Dawn")
	f.want("Cat", "You have applied to Silver Dawn already.")
	f.say("Cat", "/applications")
	f.want("Cat", "Silver Dawn, just now")

	f.say("Bob", "/applications")
	f.want("Bob", "Only officers and higher can do that.")
	f.say("Bob", "/gaccept Cat")
	f.want("Bob", "Only officers and higher can do that.")
	if f.world.GuildOf(f.p["Cat"]) != nil {
		t.Fatal("a member below officer accepted")
	}

	f.say("Ann", "/applications")
	f.want("Ann", "Cat, level 12")
	f.say("Ann", "/gaccept cat")
	msgs := f.take("Cat")
	if !hasSub(msgs, entity.GuildWordJoined) {
		t.Errorf("the accepted player got %v, want the guild and its joined word", subsOf(msgs))
	}
	if gg := f.world.GuildOf(f.p["Cat"]); gg == nil || gg.Name != "Silver Dawn" {
		t.Fatal("Cat did not join")
	}
	if apps, err := f.db.GuildApplications(g.ID); err != nil || len(apps) != 0 {
		t.Errorf("applications left: %v %v", apps, err)
	}
	f.take("Ann")
	f.take("Bob")

	// Dee applied and logged off: an officer accepts all the same.
	if _, err := f.db.AddGuildApplication(g.ID, f.id["Dee"]); err != nil {
		t.Fatal(err)
	}
	delete(f.world.Players, f.p["Dee"].ServerID)
	f.say("Ann", "/gaccept Dee")
	f.want("Ann", "Dee is now a member of Silver Dawn.")
	if rec, ok := f.world.GuildMemberRecord(g, f.id["Dee"]); !ok || rec.Name != "Dee" || rec.Level != 13 || rec.Rank != entity.GuildRankMember {
		t.Errorf("Dee's record %+v %v", rec, ok)
	}
	var n int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM guild_members WHERE player_id = ?`, f.id["Dee"]).Scan(&n); err != nil || n != 1 {
		t.Errorf("Dee kept %d times (%v)", n, err)
	}

	// Officers may take the guild off the list, and give it a message.
	f.say("Ann", "/guildad off")
	f.want("Ann", "Silver Dawn is off the guild list")
	f.say("Eve", "/guilds")
	f.want("Eve", "No guild is taking applications.")
	f.say("Eve", "/apply silver")
	f.want("Eve", "Silver Dawn is not taking applications.")
	f.say("Ann", "/t guildad Friendly, all levels")
	f.want("Ann", "Silver Dawn is on the guild list: Friendly, all levels")
	f.say("Eve", "/t guilds")
	f.want("Eve", "Silver Dawn: 4 members, 3 on, led by Ann - Friendly, all levels")
	f.say("Eve", "/t apply Silver Dawn")
	f.want("Eve", "waiting for its officers")
	f.take("Ann")
	f.say("Ann", "/gdecline Eve")
	f.want("Ann", "Eve's application is declined.")
	f.want("Eve", "Your application to Silver Dawn was declined.")
	if f.world.GuildOf(f.p["Eve"]) != nil {
		t.Error("a declined player joined")
	}
}

func TestGuildApplicationsAreFew(t *testing.T) {
	f := newFinderFixture(t, "Ann", "Bob", "Cat", "Dee", "Eve")
	for _, n := range []string{"Ann", "Bob", "Cat", "Dee"} {
		if _, err := f.world.CreateGuild(n+"s Guild", f.p[n]); err != nil {
			t.Fatal(err)
		}
	}
	f.take("Eve")
	for _, n := range []string{"Anns", "Bobs", "Cats"} {
		f.say("Eve", "/apply "+n)
	}
	f.take("Eve")
	f.say("Eve", "/apply Dees Guild")
	f.want("Eve", "You have 3 applications waiting")
	f.say("Eve", "/unapply Anns")
	f.want("Eve", "Your application to Anns Guild is taken back.")
	f.say("Eve", "/apply Dees Guild")
	f.want("Eve", "waiting")
	f.say("Eve", "/apply no such guild")
	f.want("Eve", "No guild is called no such guild.")
}

// An officer coming into the world while applications wait is told.
func TestAnOfficerIsToldOfApplicationsAtLogin(t *testing.T) {
	f := newFinderFixture(t, "Ann", "Bob")
	g, err := f.world.CreateGuild("Zion", f.p["Ann"])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.AddGuildApplication(g.ID, f.id["Bob"]); err != nil {
		t.Fatal(err)
	}
	f.gh.applicantsChanged()
	f.take("Ann")
	f.world.TickCount = 4 // the announce runs on the tick that makes it 5
	f.world.Tick(time.Now())
	f.want("Ann", "1 player has applied to join Zion.")
}
