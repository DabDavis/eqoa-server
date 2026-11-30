package handlers

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// memoryWorld is a Freeport with the board, the mail on one database and players beside it.
type memoryWorld struct {
	*talkWorld
	c     *chatWorld
	db    *database.SQLiteDB
	mail  *MailHandler
	m     *MemoryBoard
	board uint32
	now   time.Time
}

// newMemoryWorld has Talker (character 1009 of account 9) at the board, and accounts 1 (Ann, Annalt, the Hardcore
// Annhc) and 2 (Bob) with characters off line.
func newMemoryWorld(t *testing.T) *memoryWorld {
	t.Helper()
	db := bugDB(t, t.TempDir()+"/eqoa.db", map[int]string{1: "secretann", 2: "secretbob", 3: "secretcy", 9: "secrettalker"}, nil)
	for _, c := range []struct {
		id, account, hc int
		name            string
	}{{101, 1, 0, "Ann"}, {102, 1, 0, "Annalt"}, {103, 1, 1, "Annhc"}, {201, 2, 0, "Bob"}, {1009, 9, 0, "Talker"}} {
		if _, err := db.Exec(`INSERT INTO characters (serverid, charName, accountid, hardcore, modelid, tclass, race, humType, level, haircolor,
			hairlength, hairstyle, faceoption, sex) VALUES (?, ?, ?, ?, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0)`, c.id, c.name, c.account, c.hc); err != nil {
			t.Fatal(err)
		}
	}
	entity.SetHardcoreOn(true)
	t.Cleanup(func() { entity.SetHardcoreOn(false) })
	w := &memoryWorld{talkWorld: newTalkWorld(t, 25311, 15707), db: db, now: time.Date(2026, 11, 29, 8, 0, 0, 0, time.UTC)}
	w.p.CharServerID, w.p.HP, w.p.MaxHP = 1009, 100, 100
	w.s.SetAccountID(9)
	w.mail = NewMailHandler(w.w, nil)
	w.mail.db = db
	w.m = NewMemoryBoard(w.w, db, w.mail.deliverToAccount)
	w.m.now = func() time.Time { return w.now }
	w.h.memories = w.m
	ch := NewChatHandler(w.mgr)
	ch.SetGameWorld(w.w)
	ch.memories = w.m
	w.c = &chatWorld{t: t, sm: w.mgr, gw: w.w, h: ch}
	w.board = w.add(1, &entity.NPC{ServerID: 900, Name: MemoryBoardName, ModelID: int64(entity.PaperedBoardBody), SpawnX: 25309.9, SpawnY: 54.13, SpawnZ: 15707.6})
	return w
}

// row adds account's row, over the board's own way.
func (w *memoryWorld) row(account int, main int64, name, server, guild string) int64 {
	w.t.Helper()
	id, err := w.db.AddMemory(database.Memory{AccountID: account, Main: main, Name: name, Server: server, Guild: guild}, w.now)
	if err != nil {
		w.t.Fatal(err)
	}
	w.m.changed()
	return id
}

// box is what the player was last asked, as "text|answer|answer".
func (w *memoryWorld) box() (id uint32, said string) {
	w.t.Helper()
	msgs := questMsgs(w.s)
	id = boxID(msgs)
	for _, m := range msgs {
		if strings.HasPrefix(m, "ask#") {
			said = m[strings.Index(m, ":")+1:]
		}
	}
	return id, said
}

// choose answers the box out with the answer that begins with words, through every "More...", and gives what came.
func (w *memoryWorld) choose(id uint32, said, words string) (uint32, string) {
	w.t.Helper()
	for range 20 {
		answers := strings.Split(said, "|")[1:]
		more := -1
		for i, a := range answers {
			if strings.HasPrefix(a, words) {
				w.pick(id, byte(i))
				return w.box()
			}
			if a == "More..." {
				more = i
			}
		}
		if more < 0 {
			break
		}
		w.pick(id, byte(more))
		id, said = w.box()
	}
	w.t.Fatalf("no answer %q in %q", words, said)
	return 0, ""
}

// grams is name's box: the to, the subject and the text of each.
func (w *memoryWorld) grams(name string) []string {
	var out []string
	for _, g := range w.mail.boxes[strings.ToLower(name)] {
		out = append(out, fmt.Sprintf("%s>%s|%s|%s", g.from, strings.Join(g.to, ";"), g.subject, g.text))
	}
	return out
}

// A player registers through the board's boxes and its own typed lines, which no one else hears: a name that is none,
// or that the filter refuses, leaves the board listening; a server another has spelled, and the game's own in any
// spelling, is one server; the row begins hidden. Then an alt on the same server with the same guild, the character
// shown, the guild changed, the character hidden, the row taken off with its alt. Every box is within a PS2's six
// answers and the box's room. The controls: a line typed away from the board, too late, as a /command's own, or with
// nothing asked is the room's.
func TestMemoryBoardRegisters(t *testing.T) {
	w := newMemoryWorld(t)
	near, _ := w.c.join(50, "Nosy", 25312, 15708, 0)
	heardHer := func() string { s := strings.Join(texts(heard(t, near)), "|"); near.Queue().GetPending(); return s }
	listed := func() string {
		t.Helper()
		rows, err := w.db.Memories()
		if err != nil {
			t.Fatal(err)
		}
		s := ""
		for _, r := range rows {
			s += fmt.Sprintf("%s/%s/%s/%v/%s ", r.Name, r.Server, r.Guild, r.Main != 0, r.Shown)
		}
		return strings.TrimSpace(s)
	}
	checked := func(said string) {
		t.Helper()
		parts := strings.Split(said, "|")
		if len(parts)-1 > maxDialogOptions {
			t.Errorf("%d answers: %q", len(parts)-1, said)
		}
		if len([]rune(parts[0])) > questBoxChars {
			t.Errorf("a box of %d: %q", len([]rune(parts[0])), parts[0])
		}
	}

	w.talk(w.board)
	id, said := w.box()
	checked(said)
	if !strings.HasPrefix(said, "Board of Memories: Find old friends.") || !strings.HasSuffix(said, "|Find old friends|Register a character") {
		t.Fatalf("the menu: %q", said)
	}
	w.s.Queue().GetPending()
	w.pick(id, 1)
	if got := strings.Join(questMsgs(w.s), "|"); got != "box:"+memoryTypeName+"|chat:"+memoryTypeName {
		t.Fatalf("what to type, in a box and the chat: %q", got)
	}
	for _, bad := range []string{"x", "Two Words", "Xan4du", "Bigcunt", strings.Repeat("a", 21)} {
		w.c.say(w.s, bad)
		if id, said := w.box(); id != 0 {
			t.Fatalf("%q taken: %q", bad, said)
		}
	}
	w.c.say(w.s, "xANADU")
	id, said = w.box()
	checked(said)
	if !strings.HasPrefix(said, "Which server was Xanadu on?|Castle Lightwolf|Marr's Fist|") {
		t.Fatalf("the server: %q", said)
	}
	id, said = w.choose(id, said, "Another server")
	if id != 0 {
		t.Fatalf("asked %q", said)
	}
	w.c.say(w.s, "direns hold")
	id, said = w.box()
	if said != "Was Xanadu of Diren Hold in a guild?|Type the guild's name|No guild" {
		t.Fatalf("the guild: %q", said)
	}
	w.choose(id, said, "Type")
	w.c.say(w.s, "Sh1t Lords")
	w.c.say(w.s, "f u c k you")
	w.c.say(w.s, "Knights  Hitting Hard")
	id, said = w.box()
	checked(said)
	if got := listed(); got != "Xanadu/Diren Hold/Knights Hitting Hard/false/" {
		t.Fatalf("listed %q", got)
	}
	if !strings.HasSuffix(said, "|Keep my character hidden|Show Talker") {
		t.Fatalf("shown? %q", said)
	}
	id, said = w.choose(id, said, "Keep")
	checked(said)
	if !strings.Contains(said, "Your character here is hidden.") || strings.Contains(said, "Hide ") {
		t.Fatalf("its box: %q", said)
	}

	w.choose(id, said, "Add an alt")
	w.c.say(w.s, "Xanalt")
	id, said = w.box()
	if !strings.HasPrefix(said, "Which server was Xanalt on?|Diren Hold|Castle Lightwolf|") || strings.Count(said, "Diren Hold") != 1 {
		t.Fatalf("the alt's server: %q", said)
	}
	id, said = w.choose(id, said, "Diren Hold")
	id, said = w.choose(id, said, "Knights Hitting Hard")
	if got := listed(); got != "Xanadu/Diren Hold/Knights Hitting Hard/false/ Xanalt/Diren Hold/Knights Hitting Hard/true/" {
		t.Fatalf("listed %q", got)
	}
	if !strings.Contains(said, "An alt of Xanadu.") || strings.Contains(said, "|Show") || strings.Contains(said, "Add an alt") {
		t.Fatalf("the alt's box: %q", said)
	}
	id, said = w.choose(id, said, "My characters")
	checked(said)
	if !strings.HasSuffix(said, "|Xanadu, Diren Hold|Alt: Xanalt, Diren Hold") {
		t.Fatalf("my characters: %q", said)
	}
	id, said = w.choose(id, said, "Xanadu")
	if !strings.Contains(said, "Alts: Xanalt.") {
		t.Fatalf("the main's box: %q", said)
	}
	id, said = w.choose(id, said, "Show Talker")
	checked(said)
	if got := listed(); !strings.Contains(said, "Here: Talker.") || got != "Xanadu/Diren Hold/Knights Hitting Hard/false/Talker Xanalt/Diren Hold/Knights Hitting Hard/true/Talker" {
		t.Fatalf("shown: %q, %q", said, got)
	}
	id, said = w.choose(id, said, "Change its guild")
	id, said = w.choose(id, said, "No guild")
	id, said = w.choose(id, said, "Hide Talker")
	if got := listed(); got != "Xanadu/Diren Hold//false/ Xanalt/Diren Hold/Knights Hitting Hard/true/" {
		t.Fatalf("hidden, no guild: %q", got)
	}
	id, said = w.choose(id, said, "Take it off")
	id, said = w.choose(id, said, "Keep it")
	id, said = w.choose(id, said, "Take it off")
	if !strings.Contains(said, "and its alts") {
		t.Fatalf("taken off? %q", said)
	}
	old := id
	id, said = w.choose(id, said, "Take it off")
	if got := listed(); got != "" || strings.Contains(said, "My characters") {
		t.Fatalf("taken off: %q, %q", got, said)
	}
	w.pick(old, 1) // an old box's answer, and one closed
	w.pick(id, 0xFF)
	if _, said := w.box(); said != "" {
		t.Fatalf("an old or closed box asked %q", said)
	}
	if s := heardHer(); s != "" {
		t.Fatalf("heard by another: %q", s)
	}

	// the controls: the room's
	listen := func() {
		t.Helper()
		w.talk(w.board)
		id, said := w.box()
		w.choose(id, said, "Register")
	}
	says := func(what, line string, hears bool) {
		t.Helper()
		w.c.say(w.s, line)
		if got := strings.Contains(heardHer(), line); got != hears {
			t.Errorf("%s: heard %v", what, got)
		}
	}
	says("nothing asked", "Alpha", true)
	listen()
	says("cancel", "Cancel", false)
	says("after it", "Bravo", true)
	listen()
	w.now = w.now.Add(memoryLineWait + time.Second)
	says("too late", "Charlie", true)
	listen()
	w.p.X += memoryReach * 2
	says("away", "Delta", true)
	w.p.X -= memoryReach * 2
	listen()
	w.m.ModeChanged(w.p)
	says("a /command's own", "Echo", true)
	w.now = w.now.Add(portalOneLine)
	says("the next line", "Foxtrot", false)
	if got := listed(); got != "" {
		t.Errorf("listed %q", got)
	}
}

// What is typed, as the board takes it.
func TestMemoryBoardNames(t *testing.T) {
	rows := []database.Memory{{Server: "Sand Dunes", Guild: "The Old Guard"}}
	for in, want := range map[string]string{
		"castle lightwolf": "Castle Lightwolf", "Marrs Fist": "Marr's Fist", "Diren's Hold": "Diren Hold",
		"Faren's Hope": "Ferran's Hope", "ferrans hope": "Ferran's Hope", "Hagley": "Hagley (Test)",
		"hagley test": "Hagley (Test)", "PROUDPINE": "Proudpine Outpost", "sand-dunes": "Sand Dunes", "Elsewhere": "Elsewhere",
	} {
		if got := memoryServerOf(in, rows); got != want {
			t.Errorf("server %q: %q, want %q", in, got, want)
		}
	}
	if g, n := memoryGuildOf("the old guard", rows), memoryGuildOf("New", rows); g != "The Old Guard" || n != "New" {
		t.Errorf("guilds %q, %q", g, n)
	}
	// two fair words that hold one where they meet, and real guilds' names
	for _, ok := range append([]string{"Knights Hitting Hard", "O'Malley's 12th Co.", "Semi-Circle", "Rites of the Four Horsemen",
		"Brotherhood of Eternal Sleep", "Defenders of Liberty and Justice", "Day N Night", "We Reject Our Earthly Fires",
		"Curb Your Enthusiasm", "Cosa Nostra", "Art of War"}, MemoryServers...) {
		if got, why := memoryPlaceOf(ok); got != ok {
			t.Errorf("%q: %q, %q", ok, got, why)
		}
	}
	for _, bad := range []string{"", "...", "<b>", "100%", strings.Repeat("a", 41)} {
		if got, why := memoryPlaceOf(bad); why != memoryBadPlace {
			t.Errorf("%q: %q, %q", bad, got, why)
		}
	}
	// the strictest name filter: a word of it, its digits as letters, drawn out, or spelled over several, beside fair
	// words or not
	for _, bad := range []string{"f u c k", "F.U.C.K", "Fu'ck Off", "The Sh1ts", "The Fuuuck", "f u c k you", "We F.u.c.k Up", "f uu uu ck you",
		"Cu nts", "Cu nts Rule", "The Cu-nts", "Fuc king Legends", "The Fu-ckers", "Sh it Lords", "sh 1t lords", "Old Sh 1 t Lords"} {
		if got, why := memoryPlaceOf(bad); why != memoryRefused {
			t.Errorf("%q: %q, %q", bad, got, why)
		}
	}
}

// Two accounts that claim one character, in any spelling of it and its server, are counted; one account's two rows,
// another server's and another name are not. The details say it whole, however many alts there are.
func TestMemoryBoardClaims(t *testing.T) {
	rows := []database.Memory{
		{ID: 1, AccountID: 1, Name: "Xanadu", Server: "Marr's Fist"}, {ID: 2, AccountID: 2, Name: "XANADU", Server: "marrs fist"},
		{ID: 3, AccountID: 1, Name: "Xanadu", Server: "Hodstock"}, {ID: 4, AccountID: 1, Name: "xanadu", Server: "marrs-fist"},
		{ID: 5, AccountID: 3, Name: "Other", Server: "Marr's Fist"},
	}
	claims := memoryClaims(rows)
	for i, want := range []int{2, 2, 1, 2, 1} {
		if got := claims[memoryWho(rows[i])]; got != want {
			t.Errorf("row %d: %d claims, want %d", i, got, want)
		}
	}
	if got := memoryLabel(rows[0], 2) + "|" + memoryLabel(rows[4], 1); got != "Xanadu, Marr's Fist (2 claim it)|Other, Marr's Fist" {
		t.Errorf("labels %q", got)
	}
	for i := int64(10); i < 29; i++ {
		rows = append(rows, database.Memory{ID: i, AccountID: 1, Main: 1, Name: "Anotherlongaltsname", Server: "Hodstock"})
	}
	got := memoryLines(rows[0], rows, 2, "Their")
	if len(got) > questBoxChars || !strings.HasPrefix(got, "Xanadu of Marr's Fist. Alts: Another") ||
		!strings.HasSuffix(got, "... Their character here is hidden. 2 accounts claim this character, so be wary.") {
		t.Errorf("%d: %q", len(got), got)
	}
	if got := memoryLines(rows[4], rows, 1, "Their"); strings.Contains(got, "wary") {
		t.Errorf("one claim: %q", got)
	}
}

// Filters together, in any case, and each order.
func TestMemoryBoardFinds(t *testing.T) {
	rows := []database.Memory{
		{Name: "Cy", Guild: "Beta", Server: "Hodstock"}, {Name: "Ann", Guild: "", Server: "Marr's Fist"},
		{Name: "bob", Guild: "alpha", Server: "Hodstock"}, {Name: "Ann", Guild: "Beta", Server: "Hodstock"},
	}
	for v, want := range map[memoryView]string{
		{}:                                       "Ann/Hodstock Ann/Marr's Fist bob/Hodstock Cy/Hodstock",
		{sort: "guild"}:                          "bob/Hodstock Ann/Hodstock Cy/Hodstock Ann/Marr's Fist",
		{sort: "server"}:                         "Ann/Hodstock bob/Hodstock Cy/Hodstock Ann/Marr's Fist",
		{guild: "BET"}:                           "Ann/Hodstock Cy/Hodstock",
		{guild: "bet", name: "c", server: "hod"}: "Cy/Hodstock",
		{name: "ann", server: "marr"}:            "Ann/Marr's Fist",
		{name: "nobody"}:                         "",
	} {
		var got []string
		for _, r := range memoryFind(rows, v) {
			got = append(got, r.Name+"/"+r.Server)
		}
		if s := strings.Join(got, " "); s != want {
			t.Errorf("%+v: %q, want %q", v, s, want)
		}
	}
}

// A client without the window finds a friend in boxes and writes to them with a line no one hears: each character of
// theirs has one copy, for itself alone, and the Hardcore one none. Two claims on the character are warned of. The
// player's own row has no "Mail them".
func TestMemoryBoardBoxesFindAndWrite(t *testing.T) {
	w := newMemoryWorld(t)
	near, _ := w.c.join(50, "Nosy", 25312, 15708, 0)
	main := w.row(1, 0, "Xanadu", "Hodstock", "Old Guard")
	w.row(1, main, "Xanalt", "Marr's Fist", "")
	w.row(2, 0, "Xanadu", "Hodstock", "")
	w.row(9, 0, "Mine", "Hodstock", "")
	for i := range 8 {
		w.row(3, 0, "Other"+string(rune('a'+i)), "Castle Lightwolf", "")
	}

	w.talk(w.board)
	id, said := w.box()
	id, said = w.choose(id, said, "Find old friends")
	if !strings.HasPrefix(said, "Find old friends: 12 characters.") || strings.Count(said, "|") != maxDialogOptions {
		t.Fatalf("find: %q", said)
	}
	w.choose(id, said, "Guild: any")
	w.c.say(w.s, "guard")
	id, said = w.box()
	if !strings.HasPrefix(said, "Find old friends: 1 character.") || !strings.Contains(said, "|Guild: guard|") {
		t.Fatalf("a guild: %q", said)
	}
	id, said = w.choose(id, said, "Start over")
	id, said = w.choose(id, said, "Server: any")
	if said != "Which server?|Any server|Castle Lightwolf|Marr's Fist|Hodstock" {
		t.Fatalf("the servers: %q", said)
	}
	id, said = w.choose(id, said, "Hodstock")
	id, said = w.choose(id, said, "Sorted by: name")
	id, said = w.choose(id, said, "By guild")
	id, said = w.choose(id, said, "Show them")
	if !strings.HasSuffix(said, "|Xanadu, Hodstock (2 claim it)|Mine, Hodstock|Xanadu, Hodstock (2 claim it)") {
		t.Fatalf("the list: %q", said)
	}
	id, said = w.choose(id, said, "Mine")
	if said != "Mine of Hodstock. Your character here is hidden.|Back to the list" {
		t.Fatalf("my own: %q", said)
	}
	id, said = w.choose(id, said, "Back")
	id, said = w.choose(id, said, "Xanadu")
	if said != "Xanadu of Hodstock, guild Old Guard. Alts: Xanalt. Their character here is hidden. "+
		"2 accounts claim this character, so be wary.|Mail them|Back to the list" {
		t.Fatalf("the details: %q", said)
	}
	w.choose(id, said, "Mail them")
	w.c.say(w.s, "Is it you?")
	if s := strings.Join(texts(heard(t, near)), "|"); s != "" {
		t.Fatalf("heard by another: %q", s)
	}
	for name, want := range map[string]string{
		"Ann":    "Talker>Ann|Old friends|Is it you?\n\n(To Xanadu of Hodstock, from the Board of Memories.)",
		"Annalt": "Talker>Annalt|Old friends|Is it you?\n\n(To Xanadu of Hodstock, from the Board of Memories.)",
		"Annhc":  "", "Bob": "", "Talker": "",
	} {
		if got := strings.Join(w.grams(name), " "); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	// kept over a restart
	again := NewMailHandler(w.w, nil)
	again.db = w.db
	again.load()
	if len(again.boxes["ann"]) != 1 || len(again.boxes["annalt"]) != 1 || len(again.boxes) != 2 {
		t.Errorf("read back: %d boxes", len(again.boxes))
	}
}

// A letter typed in any chat mode is the board's alone: said, shouted (its own message) and in the guild's chat (its
// own too, with a guildmate listening). The controls: the same line with nothing awaited is heard each way.
func TestMemoryBoardLetterInEveryChatMode(t *testing.T) {
	w := newMemoryWorld(t)
	near, _ := w.c.join(50, "Nosy", 25312, 15708, 0)
	gh := NewGuildHandler(w.mgr)
	gh.SetGameWorld(w.w)
	gh.memories = w.m
	guild := func(line string) {
		t.Helper()
		if err := gh.HandleGuildCommand(w.s, guildCmd(guildCmdChat, wideb(line))); err != nil {
			t.Fatal(err)
		}
	}
	shout := func(line string) { w.c.h.shoutLine(w.s, w.p, plainText(line)) }
	say := func(line string) { w.c.say(w.s, line) }
	// guildSent is whether a line reached the guild's chat: the sender has no guild, so it is told so
	guildSent := func() bool {
		for _, op := range opcodes(w.s) {
			if op == protocol.OpcodeGuildCommandFailed {
				return true
			}
		}
		return false
	}
	for i, mode := range []struct {
		name  string
		types func(line string)
	}{{"say", say}, {"shout", shout}, {"guild", guild}} {
		id := w.row(1, 0, "Friend"+string(rune('a'+i)), "Hodstock", "")
		w.s.Queue().GetPending()
		w.m.details(w.s, w.p, 900, memoryView{}, id)
		box, said := w.box()
		w.choose(box, said, "Mail them")
		mode.types("Secret " + mode.name)
		if guildSent() || strings.Contains(strings.Join(texts(heard(t, near)), "|"), "Secret") {
			t.Errorf("%s: the letter was not the board's alone", mode.name)
		}
		if got := w.grams("Ann"); len(got) != i+1 || !strings.Contains(got[i], "|Secret "+mode.name) {
			t.Errorf("%s: Ann's mail %q", mode.name, got)
		}
		mode.types("Aloud " + mode.name)
		if sent := guildSent(); sent != (mode.name == "guild") ||
			strings.Contains(strings.Join(texts(heard(t, near)), "|"), "Aloud "+mode.name) != (mode.name != "guild") {
			t.Errorf("%s: the control was not heard (guild %v)", mode.name, sent)
		}
	}
}

// memoryPart is a part of the list as a client reads it.
type memoryPart struct {
	flags byte
	rows  []string
}

// memoryParts are the list's parts sent to s, and the raw bytes of everything it was sent.
func memoryParts(t *testing.T, s *session.Session) (parts []memoryPart, raw []byte) {
	t.Helper()
	for _, m := range s.Queue().GetPending() {
		d := m.Data()
		raw = append(raw, d...)
		if m.Type != protocol.MessageTypeReliable {
			t.Errorf("a message cut in pieces: %d bytes", len(d))
		}
		if len(d) < 4 || protocol.GameOpcode(binary.LittleEndian.Uint16(d)) != protocol.OpcodeMemoryBoardData {
			continue
		}
		if d[2] != 1 {
			t.Fatalf("version %d", d[2])
		}
		p := memoryPart{flags: d[3]}
		r := buffer.NewReader(d[4:])
		n, _ := r.Read7BitEncodedInt64()
		for range n {
			id, _ := r.Read7BitEncodedInt64()
			main, _ := r.Read7BitEncodedInt64()
			mine, _ := r.ReadByte()
			claims, _ := r.ReadByte()
			row := fmt.Sprintf("%d:%d:%d:%d", id, main, mine, claims)
			for range 4 {
				str, ok := readString8(r)
				if !ok {
					t.Fatalf("a row cut short after %q", row)
				}
				row += ":" + str
			}
			p.rows = append(p.rows, row)
		}
		if r.Remaining() != 0 {
			t.Fatalf("%d bytes left", r.Remaining())
		}
		parts = append(parts, p)
	}
	return parts, raw
}

// The window: offered by a server with a board, and shown to a client that answered 1 alone (the boxes' test is the
// control). It is sent every row in its parts, and not one hidden character or account's name; a shown one's is
// there. Asked for again at the board it comes again without opening; away from it, an empty list and a refusal.
func TestMemoryBoardWindow(t *testing.T) {
	was := memoryBoards.Load()
	t.Cleanup(func() { memoryBoards.Store(was) })
	w := newMemoryWorld(t)
	memoryBoards.Store(nil)
	SendMemoryBoardOffer(w.s)
	if got := opcodes(w.s); len(got) != 0 {
		t.Fatalf("no board: %v", got)
	}
	w.m.RegisterHandlers(NewRegistry())
	SendMemoryBoardOffer(w.s)
	if got := opcodes(w.s); len(got) != 1 || got[0] != protocol.OpcodeMemoryBoard {
		t.Fatalf("the offer: %v", got)
	}
	for _, c := range []struct {
		data     []byte
		on, form bool
	}{{[]byte{3, 0}, false, false}, {[]byte{3, 0, 0, 0}, true, true}, {[]byte{0, 0, 0, 0}, false, false}, {[]byte{1, 0, 0, 0}, true, false}} {
		err := w.m.HandleAnswer(w.s, incoming(protocol.OpcodeMemoryBoard, c.data))
		if err != nil || w.s.MemoryBoard() != c.on || w.s.MemoryForm() != c.form {
			t.Fatalf("%v: %v, %v, %v", c.data, w.s.MemoryBoard(), w.s.MemoryForm(), err)
		}
	}

	main := w.row(1, 0, "Xanadu", "Hodstock", "Old Guard")
	alt := w.row(1, main, "Xanalt", "Hodstock", "")
	w.row(2, 0, "Xanadu", "hodstock", "")
	shown := w.row(2, 0, "Seen", "Hodstock", "")
	mine := w.row(9, 0, "Mine", "Hodstock", "")
	if err := w.db.ShowMemory(2, shown, 201); err != nil {
		t.Fatal(err)
	}
	w.m.changed()
	w.talk(w.board)
	id, said := w.box()
	if i := strings.Index(said, "|Find old friends"); i < 0 {
		t.Fatalf("the menu: %q", said)
	}
	w.pick(id, 0)
	parts, raw := memoryParts(t, w.s)
	want := []string{
		fmt.Sprintf("%d:0:0:2:Xanadu:Old Guard:Hodstock:", main),
		fmt.Sprintf("%d:%d:0:1:Xanalt::Hodstock:", alt, main),
		fmt.Sprintf("%d:0:0:2:Xanadu::hodstock:", alt+1),
		fmt.Sprintf("%d:0:0:1:Seen::Hodstock:Bob", shown),
		fmt.Sprintf("%d:0:1:1:Mine::Hodstock:", mine),
	}
	if len(parts) != 1 || parts[0].flags != memoryFirst|memoryLast|memoryOpen || strings.Join(parts[0].rows, "\n") != strings.Join(want, "\n") {
		t.Fatalf("the list: %+v", parts)
	}
	for _, secret := range []string{"Ann", "secret"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Errorf("%q was sent", secret)
		}
	}

	for i := range 100 {
		account := 20 + i/database.MemoryMost
		if i%database.MemoryMost == 0 {
			if _, err := w.db.Exec(`INSERT INTO accountinfo (accountid, username) VALUES (?, ?)`, account, fmt.Sprint("a", account)); err != nil {
				t.Fatal(err)
			}
		}
		w.row(account, 0, "Crowd"+string(rune('a'+i/26))+string(rune('a'+i%26)), "Castle Lightwolf", strings.Repeat("g", memoryPlaceMost))
	}
	ask := incoming(protocol.OpcodeMemoryBoardData, []byte{memoryAskList})
	if err := w.m.HandleAsk(w.s, ask); err != nil {
		t.Fatal(err)
	}
	parts, _ = memoryParts(t, w.s)
	n := 0
	for i, part := range parts {
		want := byte(0)
		if i == 0 {
			want = memoryFirst
		}
		if i == len(parts)-1 {
			want |= memoryLast
		}
		if part.flags != want || len(part.rows) == 0 {
			t.Errorf("part %d of %d: flags %d, %d rows", i, len(parts), part.flags, len(part.rows))
		}
		n += len(part.rows)
	}
	if len(parts) < 3 || n != 105 {
		t.Fatalf("%d parts, %d rows", len(parts), n)
	}
	w.p.X += memoryReach * 2
	if err := w.m.HandleAsk(w.s, ask); err != nil {
		t.Fatal(err)
	}
	if s := strings.Join(texts(heard(t, w.s)), "|"); !strings.Contains(s, memoryAway) {
		t.Errorf("away: %q", s)
	}
	if parts, _ := memoryParts(t, w.s); len(parts) != 1 || parts[0].flags != memoryFirst|memoryLast || len(parts[0].rows) != 0 {
		t.Errorf("away: %+v", parts)
	}
}

// memoryFormSent is what the player's client was told of the form since the last look: "form" and its parts, or
// "answer" and why it was not taken.
func (w *memoryWorld) memoryFormSent() string {
	w.t.Helper()
	var out []string
	for _, m := range w.s.Queue().PeekPending() {
		d := m.Data()
		if len(d) < 3 || protocol.GameOpcode(binary.LittleEndian.Uint16(d)) != protocol.OpcodeMemoryBoardData {
			continue
		}
		r := buffer.NewReader(d[3:])
		str := func() string {
			s, ok := readString8(r)
			if !ok {
				w.t.Fatalf("cut short: %x", d)
			}
			return s
		}
		switch d[2] {
		case memorySendForm:
			main, _ := r.Read7BitEncodedInt64()
			s := fmt.Sprintf("form %d|%s|%s|%s|", main, str(), str(), str())
			n, _ := r.Read7BitEncodedInt64()
			for range n {
				s += str() + ";"
			}
			out = append(out, s)
		case memorySendAdded:
			out = append(out, "answer "+str())
		}
		if r.Remaining() != 0 {
			w.t.Fatalf("%d bytes left: %x", r.Remaining(), d)
		}
	}
	return strings.Join(out, "\n")
}

// memoryFill is the form filled in; what the client was told of it, and the box then asked.
func (w *memoryWorld) memoryFill(main int64, name, server, guild string) (answer string, id uint32, said string) {
	w.t.Helper()
	buf := make([]byte, 8192)
	b := buffer.NewWriter(buf)
	b.WriteByte(memoryAskAdd)
	b.Write7BitEncodedInt64(main)
	for _, s := range []string{name, server, guild} {
		b.WriteStringUTF8(s)
	}
	w.s.Queue().GetPending()
	if err := w.m.HandleAsk(w.s, incoming(protocol.OpcodeMemoryBoardData, buf[:b.Position()])); err != nil {
		w.t.Fatal(err)
	}
	answer = w.memoryFormSent()
	id, said = w.box()
	return answer, id, said
}

// A client with the form is sent it, for a character and for an alt (its main's server first, with its guild), and is
// asked nothing to type: its next line is the room's. Filled in, each part is held to what a typed line is, one that is
// not taken says which, and nothing is written; taken, the row is the account's own, hidden, and its box follows the
// answer. An alt is of the account's own main alone. Away from the board, or cut short, it is answered too. The
// control: a client that shows the window and not the form is asked to type, and is sent no form.
func TestMemoryBoardForm(t *testing.T) {
	w := newMemoryWorld(t)
	near, _ := w.c.join(50, "Nosy", 25312, 15708, 0)
	listed := func() string {
		t.Helper()
		rows, err := w.db.Memories()
		if err != nil {
			t.Fatal(err)
		}
		s := ""
		for _, r := range rows {
			s += fmt.Sprintf("%d/%s/%s/%s/%v/%s ", r.AccountID, r.Name, r.Server, r.Guild, r.Main, r.Shown)
		}
		return strings.TrimSpace(s)
	}
	register := func() string {
		t.Helper()
		w.talk(w.board)
		id, _ := w.box()
		w.s.Queue().GetPending()
		w.pick(id, 1)
		return w.memoryFormSent()
	}

	w.s.SetMemoryBoard(true, false)
	if got, said := register(), strings.Join(questMsgs(w.s), "|"); got != "" || said != "box:"+memoryTypeName+"|chat:"+memoryTypeName {
		t.Fatalf("the window alone: %q, %q", got, said)
	}
	w.c.say(w.s, "cancel")
	w.s.Queue().GetPending()

	w.s.SetMemoryBoard(true, true)
	if got, want := register(), "form 0||||"+strings.Join(MemoryServers, ";")+";"; got != want {
		t.Fatalf("the form: %q, want %q", got, want)
	}
	if sent := strings.Join(questMsgs(w.s), "|"); sent != "op:7ED9" {
		t.Fatalf("more than the form: %q", sent)
	}
	w.c.say(w.s, "Xanadu")
	if s := strings.Join(texts(heard(t, near)), "|"); !strings.Contains(s, "Xanadu") {
		t.Fatalf("a line after the form is the room's: %q", s)
	}

	long := strings.Repeat("a", 41)
	for _, c := range []struct{ name, server, guild, want string }{
		{"", "Hodstock", "", memoryBadName},
		{"Two Words", "Hodstock", "", memoryBadName},
		{"Bigcunt", "Hodstock", "", memoryRefused},
		{"Xanadu", " ", "", "Server: " + memoryBadPlace},
		{"Xanadu", long, "", "Server: " + memoryBadPlace},
		{"Xanadu", "The Sh1ts", "", "Server: " + memoryRefused},
		{"Xanadu", "Hodstock", long, "Guild: " + memoryBadPlace},
		{"Xanadu", "Hodstock", "Sh1t Lords", "Guild: " + memoryRefused},
		{"Xanadu", "Hodstock", "Cu nts Rule", "Guild: " + memoryRefused},
		{"Xanadu", "Fuc king Server", "", "Server: " + memoryRefused},
	} {
		if got, id, _ := w.memoryFill(0, c.name, c.server, c.guild); got != "answer "+c.want || id != 0 {
			t.Errorf("%+v: %q, box %d", c, got, id)
		}
	}
	if err := w.m.HandleAsk(w.s, incoming(protocol.OpcodeMemoryBoardData, []byte{memoryAskAdd, 0, 2, 0, 0, 0, 'X'})); err != nil {
		t.Fatal(err)
	}
	if got := w.memoryFormSent(); got != "answer "+memoryClosed {
		t.Errorf("cut short: %q", got)
	}
	w.p.X += memoryReach * 2
	if got, _, _ := w.memoryFill(0, "Xanadu", "Hodstock", ""); got != "answer "+memoryAway {
		t.Errorf("away: %q", got)
	}
	w.p.X -= memoryReach * 2
	theirs := w.row(1, 0, "Other", "Elsewhere", "The Old Guard")
	if got, _, _ := w.memoryFill(theirs, "Xanalt", "Hodstock", ""); got != "answer "+memoryGone {
		t.Errorf("an alt of another account's: %q", got)
	}
	if got := listed(); got != "1/Other/Elsewhere/The Old Guard/0/" {
		t.Fatalf("nothing taken, but listed %q", got)
	}

	answer, id, said := w.memoryFill(0, " xANADU ", "direns hold", " the  old guard ")
	if answer != "answer " || !strings.HasPrefix(said, "Xanadu of Diren Hold is on the board. Show who you are now, Talker,") {
		t.Fatalf("taken: %q, %q", answer, said)
	}
	mine := theirs + 1
	if got, want := listed(), "1/Other/Elsewhere/The Old Guard/0/ 9/Xanadu/Diren Hold/The Old Guard/0/"; got != want {
		t.Fatalf("listed %q, want %q", got, want)
	}
	if got, _, _ := w.memoryFill(0, "Xanadu", "Diren Hold", ""); got != "answer "+fmt.Sprintf(memoryTwice, "Xanadu", "Diren Hold") {
		t.Errorf("twice: %q", got)
	}

	w.m.own(w.s, w.p, 900, mine)
	id, said = w.box()
	w.pick(id, byte(slices.Index(strings.Split(said, "|")[1:], "Add an alt")))
	want := fmt.Sprintf("form %d|Xanadu|Diren Hold|The Old Guard|Diren Hold;Castle Lightwolf;Marr's Fist;Proudpine Outpost;Ferran's Hope;Hodstock;Hagley (Test);", mine)
	if got := w.memoryFormSent(); got != want {
		t.Fatalf("an alt's form: %q, want %q", got, want)
	}
	answer, _, said = w.memoryFill(mine, "Xanalt", "Hodstock", "")
	if answer != "answer " || !strings.HasPrefix(said, "Xanalt of Hodstock. An alt of Xanadu.") {
		t.Fatalf("an alt: %q, %q", answer, said)
	}
	if got, want := listed(), fmt.Sprintf("9/Xanalt/Hodstock//%d/", mine); !strings.HasSuffix(got, want) {
		t.Fatalf("listed %q, want %q last", got, want)
	}
	if got, _, _ := w.memoryFill(mine+1, "Xanaltalt", "Hodstock", ""); got != "answer "+memoryGone {
		t.Errorf("an alt of an alt: %q", got)
	}

	for i := 2; i < database.MemoryMost; i++ {
		w.row(9, 0, "Row"+string(rune('a'+i)), "Hodstock", "")
	}
	if got, _, _ := w.memoryFill(0, "Onemore", "Hodstock", ""); got != "answer "+memoryFullUp {
		t.Errorf("full: %q", got)
	}
	w.s.SetAccountID(0)
	if got, _, _ := w.memoryFill(0, "Noone", "Hodstock", ""); got != "answer "+memoryClosed {
		t.Errorf("no account: %q", got)
	}
}

// memorySend is the window's letter to id; what the client was told, and the send's status.
func (w *memoryWorld) memorySend(id int64, subject, text string) (said string, status byte) {
	w.t.Helper()
	buf := make([]byte, 8192)
	b := buffer.NewWriter(buf)
	b.WriteByte(memoryAskLetter)
	b.Write7BitEncodedInt64(id)
	writeWideString(b, subject, 1024)
	writeWideString(b, text, 2048)
	w.s.Queue().GetPending()
	if err := w.m.HandleAsk(w.s, incoming(protocol.OpcodeMemoryBoardData, buf[:b.Position()])); err != nil {
		w.t.Fatal(err)
	}
	for _, m := range w.s.Queue().GetPending() {
		d := m.Data()
		switch protocol.GameOpcode(binary.LittleEndian.Uint16(d)) {
		case opcodeGramReply:
			status = d[3]
		case protocol.OpcodeClientMessage, protocol.OpcodeErrorMessage:
			s, _ := readWideLine(d[2:])
			said += s
		}
	}
	return said, status
}

// A letter says nothing of whom it went to. The words and the status are the same for a player with one character or
// several, and when no character could take it (all Hardcore, every box full, none at all). What may be sent is
// counted by the row, not by its player: a second row of the same account, and letters already waiting in a
// character's box, change nothing; the next day it may be sent again. A player's own row, one gone and an empty
// letter are refused and not counted; a Hardcore player has no mail.
func TestMemoryBoardLetters(t *testing.T) {
	w := newMemoryWorld(t)
	two := w.row(1, 0, "Xanadu", "Hodstock", "")
	twoAgain := w.row(1, 0, "Unrelated", "Marr's Fist", "")
	one := w.row(2, 0, "Solo", "Hodstock", "")
	none := w.row(3, 0, "Nobody", "Hodstock", "")
	mine := w.row(9, 0, "Mine", "Hodstock", "")
	expect := func(what string, id int64, subject, text, want string, status byte) {
		t.Helper()
		if said, got := w.memorySend(id, subject, text); said != want || got != status {
			t.Errorf("%s: %q, %d; want %q, %d", what, said, got, want, status)
		}
	}
	for range 5 {
		expect("my own", mine, "s", "t", memoryMailOwn, 12)
		expect("gone", 9999, "s", "t", memoryGone, 12)
		expect("empty", one, "s", " \n ", memoryMailEmpty, 12)
	}
	// ten unread from Talker in Bob's box: the mail itself takes no more, the board's letter still goes
	for range unreadPerSender {
		w.mail.send("Talker", "Bob", "s", "t")
	}
	if s := w.mail.send("Talker", "Bob", "s", "t"); s != gramTooMany {
		t.Fatalf("the mail: %d", s)
	}
	for range memoryLettersRow {
		expect("one character", one, "s", "t", "Your letter is on its way to Solo.", gramSent)
		expect("several", two, "s", "t", "Your letter is on its way to Xanadu.", gramSent)
	}
	expect("a fourth", one, "s", "t", memoryMailMany, 12)
	expect("a fourth", two, "s", "t", memoryMailMany, 12)
	expect("the same player's other row", twoAgain, "s", "t", "Your letter is on its way to Unrelated.", gramSent)
	expect("no characters", none, "s", "t", memoryMailNot, 12)
	if n := len(w.mail.boxes["ann"]); n != memoryLettersRow+1 {
		t.Errorf("Ann has %d", n)
	}

	w.now = w.now.Add(memoryLettersIn)
	for len(w.mail.boxes["bob"]) < mailboxMax {
		w.mail.boxes["bob"] = append(w.mail.boxes["bob"], &gram{read: true})
	}
	expect("the next day, the box full", one, "s", "t", memoryMailNot, 12)
	if _, err := w.db.Exec(`UPDATE characters SET hardcore = 1 WHERE accountid = 1`); err != nil {
		t.Fatal(err)
	}
	expect("all Hardcore", two, "s", "t", memoryMailNot, 12)

	// a full day's letters, to as many rows
	w.now = w.now.Add(memoryLettersIn)
	if _, err := w.db.Exec(`UPDATE characters SET hardcore = 0 WHERE accountid = 1`); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for i := range memoryLettersDay/memoryLettersRow + 1 {
		ids = append(ids, w.row(1, 0, "Row"+string(rune('a'+i)), "Hodstock", ""))
	}
	sent := 0
	for _, id := range ids {
		for range memoryLettersRow {
			if _, status := w.memorySend(id, "", "t"); status == gramSent {
				sent++
			}
		}
	}
	if sent != memoryLettersDay {
		t.Errorf("%d letters in a day", sent)
	}

	w.now = w.now.Add(memoryLettersIn)
	w.p.Hardcore = true
	expect("a Hardcore player", two, "s", "t", hcNoMailWords, 12)
	w.p.Hardcore = false

	// the text is kept whole: its end says whom it was for, or only where it is from, as there is room
	row := database.Memory{Name: "Xanadu", Server: "Hodstock"}
	for n, end := range map[int]string{10: "from the Board of Memories.)", gramTextMost - 21: "a\n(Board of Memories)", gramTextMost: "aa"} {
		text := strings.Repeat("a", n)
		if got := memoryNote(text, row); !strings.HasPrefix(got, text) || !strings.HasSuffix(got, end) || len(got) > gramTextMost {
			t.Errorf("%d: %d, %q", n, len(got), got[max(0, len(got)-60):])
		}
	}
}

// Without a database the board says it cannot be read; its boxes and lines are no one's; another board is not it.
func TestMemoryBoardNone(t *testing.T) {
	w := newMemoryWorld(t)
	w.h.memories = nil
	w.talk(w.board)
	if got := strings.Join(questMsgs(w.s), "|"); got != "box:"+memoryClosed {
		t.Errorf("no database: %q", got)
	}
	var m *MemoryBoard
	if !m.Answer(w.s, w.p, memoryBoxMark|1, 0) || m.Answer(w.s, w.p, boardBoxMark|1, 0) || m.TakeLine(w.s, w.p, "x") {
		t.Error("a nil board's boxes and lines")
	}
	if w.m.Talk(w.s, w.p, &entity.NPC{Name: IdeaBoardName}) || !w.m.Talk(w.s, w.p, &entity.NPC{ServerID: 900, Name: " board of memories "}) {
		t.Error("the board by its name")
	}
}
