package handlers

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/playertext"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
	"github.com/eqoa/server/internal/shardchat"
)

// The languages the client has: what is typed in each is what another client is
// shown, and what a PS2 is shown for it, which only its own characters can be.
var languages = []struct{ typed, ps2 string }{
	{"¿Dónde está el dragón, señor?", "?Donde esta el dragon, senor?"},
	{"Não há poção à mão", "Nao ha pocao a mao"},
	{"Où êtes-vous, cœur brisé ?", "Ou etes-vous, cour brise ?"},
	{"Grüße, schöne Königin", "Gruse, schone Konigin"},
	{"Привет, ищу группу 60", "??????, ??? ?????? 60"},
	{"こんにちは、みなさん", "?????,????"},
	{"안녕하세요 여러분", "????? ???"},
	{"你好，谁要组队？", "??,?????"},
	{"Zażółć gęślą jaźń", "Zazolc gesla jazn"},
	{"Işık çığ öğüş İyi", "Isik cig ogus Iyi"},
}

func TestTheLineFiltersTakeTheLanguages(t *testing.T) {
	for _, l := range languages {
		if got := ps2Chat(l.typed); got != l.ps2 {
			t.Errorf("a PS2's %q: %q, want %q", l.typed, got, l.ps2)
		}
		for what, got := range map[string]string{
			"chat": chatLine(l.typed, chatLineMost), "a line": writtenLine(l.typed, chatLineMost), "a block": writtenBlock(l.typed, chatLineMost),
		} {
			if got != l.typed {
				t.Errorf("%s: %q came as %q", what, l.typed, got)
			}
		}
		// the control: a name's and a prompt's filter lets by what it did
		for _, c := range consoleLine(l.typed, chatLineMost) + consoleBlock(l.typed, chatLineMost) {
			if !consoleTypable(c) {
				t.Errorf("a console's line of %q has %q", l.typed, c)
			}
		}
	}
	const bad = "a|\x00\u0301\u200b\u202e\u200f\ue001\ufeff\u3164\U0001f600\u05d0\u0e01b"
	for what, got := range map[string]string{"chat": chatLine(bad, 99), "a line": writtenLine(bad, 99), "a block": writtenBlock(bad, 99)} {
		if got != "ab" {
			t.Errorf("%s: %q", what, got)
		}
	}
	if got := chatLine("你\u3000好\u00a0!", 99); got != "你 好 !" {
		t.Errorf("wide spaces: %q", got)
	}
	if got := writtenBlock("一\r\n二\t<三>", 99); got != "一\n二 三" {
		t.Errorf("a block: %q", got)
	}
	// a length is in letters, and no letter is cut
	for _, l := range []string{"é", "Я", "你", "한"} {
		for _, f := range []func(string, int) string{chatLine, writtenLine, writtenBlock} {
			if got := f(strings.Repeat(l, 200), chatLineMost); got != strings.Repeat(l, chatLineMost) {
				t.Errorf("200 of %s: %d letters, valid %v", l, utf8.RuneCountInString(got), utf8.ValidString(got))
			}
		}
	}
}

// Every channel carries every language, whole to a client that has it and as a
// PS2 can draw it to one, and a tell is not refused.
func TestEveryChannelCarriesTheLanguages(t *testing.T) {
	c := newChatWorld(t)
	as, pa := c.join(1, "Ann", 25000, 16000, 0)
	bs, pb := c.join(2, "Bob", 25010, 16000, 0)
	c.group(t, as, pa, bs, pb)
	pa.GuildID, pb.GuildID = 7, 7
	target := c.gw.IDSeenBy(as, pb)
	last := func() string {
		got := ""
		for _, l := range heard(t, bs) {
			if strings.Contains(l.text, "Ann") {
				got = l.text
			}
		}
		drain(as)
		drain(bs)
		return got
	}
	channels := map[string]struct {
		prefix, suffix string
		send           func(string)
	}{
		"say":   {"Ann: ", "", func(s string) { c.mode(as, ChatModeSay); c.say(as, s) }},
		"shout": {"Ann shouts: ", "", func(s string) { c.mode(as, ChatModeShout); c.say(as, s) }},
		"group": {"Ann tells the group: ", "", func(s string) { c.mode(as, ChatModeGroup); c.say(as, s) }},
		"guild": {"Ann tells the guild: ", "", func(s string) { c.mode(as, ChatModeGuild); c.say(as, s) }},
		"lfg":   {"Ann" + lfgSays, "", func(s string) { c.mode(as, ChatModeSay); c.say(as, "/l "+s) }},
		"tell":  {"Ann tells you: ", "", func(s string) { c.mode(as, ChatModeSay); c.say(as, "/t Bob "+s) }},
		"whisper": {"Ann whispers, '", "'", func(s string) {
			c.mode(as, ChatModeWhisper)
			c.send(as, protocol.OpcodeClientSayChat, wide(s, target))
		}},
	}
	last()
	for _, modern := range []bool{false, true} {
		if modern {
			bs.SetAckMasks()
		}
		for name, ch := range channels {
			for _, l := range languages {
				ch.send(l.typed)
				want := ch.prefix + l.ps2 + ch.suffix
				if modern {
					want = ch.prefix + l.typed + ch.suffix
				}
				if got := last(); got != want {
					t.Errorf("%s, a PS2 %v: %q, want %q", name, !modern, got, want)
				}
			}
			ch.send("\u202e\u200b|\U0001f600")
			if got := last(); got != "" {
				t.Errorf("%s: a line of nothing to draw came as %q", name, got)
			}
		}
	}
}

// A line and an away message cross to the other server and back whole, and each
// PS2 there gets its own form.
func TestTheLanguagesCrossTheServers(t *testing.T) {
	sandbox, vanilla := newChatWorld(t), newChatWorld(t)
	linkChatWorlds(t, sandbox, vanilla)
	ann, _ := sandbox.join(1, "Ann", 0, 0, 0)
	bob, _ := vanilla.join(1, "Bob", 0, 0, 0)
	ann.SetAckMasks()
	vanilla.say(bob, "/afk скоро é")
	drain(bob)
	sandbox.say(ann, "/tell v.Bob привет é")
	wantShardLines(t, bob, line{op: protocol.OpcodeReplyName, text: "s.Ann"}, tellPacket("s.Ann tells you: ?????? e"))
	wantShardLines(t, ann, tellPacket("You tell v.Bob: привет é"), tellPacket("v.Bob is away: скоро é"))
	bob.SetAckMasks()
	sandbox.say(ann, "/tell v.Bob 你好")
	wantShardLines(t, bob, line{op: protocol.OpcodeReplyName, text: "s.Ann"}, tellPacket("s.Ann tells you: 你好"))
	drain(ann)
	// what another server sends is cleaned here again
	vanilla.h.receiveShardChat("s", shardchat.Message{Channel: "tell", From: "Ann", To: "Bob", Text: "при|\u202eвет\U0001f600"})
	wantShardLines(t, bob, line{op: protocol.OpcodeReplyName, text: "s.Ann"}, tellPacket("s.Ann tells you: привет"))
}

func TestAnAwayMessageInTheLanguages(t *testing.T) {
	c := newChatWorld(t)
	as, _ := c.join(1, "Ann", 0, 0, 0)
	bs, _ := c.join(2, "Bob", 0, 0, 0)
	cs, _ := c.join(3, "Cid", 0, 0, 0)
	bs.SetAckMasks()
	c.say(as, "/afk "+strings.Repeat("你", entity.AFKMessageMost+20))
	drain(bs)
	drain(cs)
	c.say(bs, "/t Ann hi")
	c.say(cs, "/t Ann hi")
	for s, want := range map[*session.Session]string{bs: "你", cs: "?"} {
		got := texts(heard(t, s))
		if w := "Ann is away: " + strings.Repeat(want, entity.AFKMessageMost); len(got) != 2 || got[1] != w {
			t.Errorf("%q, want %q", got, w)
		}
	}
}

// mailShown is what a reader's inbox and open window show of its newest gram.
func mailShown(t *testing.T, m *MailHandler, s *session.Session, owner string) (subject, text string) {
	t.Helper()
	box := m.boxes[owner]
	g := box[len(box)-1]
	drain(s)
	ask := func(sub byte, fill func(w *buffer.Writer)) []byte {
		if err := m.handleRequest(s, incoming(opcodeGramRequest, gramRequestBytes(sub, true, fill))); err != nil {
			t.Fatal(err)
		}
		r := gramReplies(s)
		if len(r) == 0 {
			t.Fatal("no answer")
		}
		return r[0]
	}
	in := ask(2, nil)
	i := strings.LastIndex(string(in), g.from) // the last header's sender, then its subject
	subject, _ = readWideLine(in[i+len(g.from):])
	open := ask(3, func(w *buffer.Writer) { w.Write7BitEncodedInt64(int64(g.id)) })
	text, _ = readWideLine(open[len(open)-4-2*utf8.RuneCountInString(g.text):])
	return subject, text
}

func TestMailInTheLanguages(t *testing.T) {
	m, as, bs, _ := mailWorld(t)
	for _, l := range languages {
		text := l.typed + "\n" + l.typed + "|\u202e"
		if err := m.handleRequest(as, incoming(opcodeGramRequest, liveSend([]string{"Bob"}, l.typed, text))); err != nil {
			t.Fatal(err)
		}
		if g := m.boxes["bob"][len(m.boxes["bob"])-1]; g.subject != l.typed || g.text != l.typed+"\n"+l.typed {
			t.Fatalf("kept as %q, %q", g.subject, g.text)
		}
		if s, x := mailShown(t, m, bs, "bob"); s != l.ps2 || x != l.ps2+"\n"+l.ps2 {
			t.Errorf("a PS2 is shown %q, %q", s, x)
		}
		m.boxes["bob"] = nil
	}
	bs.SetAckMasks()
	long := strings.Repeat("дом ", 200)
	m.handleRequest(as, incoming(opcodeGramRequest, liveSend([]string{"Bob"}, long, long)))
	s, x := mailShown(t, m, bs, "bob")
	if s != string([]rune(long)[:gramSubjectMost]) || x != string([]rune(long)[:gramTextMost]) {
		t.Errorf("a long one: %d and %d letters", utf8.RuneCountInString(s), utf8.RuneCountInString(x))
	}
}

func TestMailBetweenTheServersInTheLanguages(t *testing.T) {
	sandbox, vanilla, ann, _, _, _ := twoMails(t)
	sandbox.handleRequest(ann, incoming(opcodeGramRequest, liveSend([]string{"v.Bob"}, "привет", "你好")))
	if got := mailBox(vanilla, "Bob"); got != "s.Ann>Bob|你好" || vanilla.boxes["bob"][0].subject != "привет" {
		t.Errorf("v.Bob: %q", got)
	}
	// and what comes is cleaned here too
	vanilla.takeGram(shardGram{From: "Ann", To: []string{"Eve"}, All: []string{"Eve"}, Subject: "п|\u202e", Text: "é|\U0001f600\n你"})
	if g := vanilla.boxes["eve"]; len(g) != 1 || g[0].subject != "п" || g[0].text != "é\n你" {
		t.Errorf("Eve: %+v", g)
	}
}

func TestMemoryBoardLettersInTheLanguages(t *testing.T) {
	sandbox, vanilla, _, _ := twoMemories(t)
	id := sandbox.row(1, 0, "Xanadu", "Hodstock", "")
	sandbox.m.changed()
	sandbox.memorySend(id, "привет", strings.Repeat("你", 400))
	want := "|привет|" + strings.Repeat("你", 400) + "\n\n(To Xanadu of Hodstock, from the Board of Memories.)"
	if got := sandbox.grams("Ann"); len(got) != 1 || !strings.HasSuffix(got[0], want) {
		t.Errorf("here: %q", got)
	}
	if got := vanilla.grams("Annvan"); len(got) != 1 || !strings.HasSuffix(got[0], want) {
		t.Errorf("there: %q", got)
	}
	// the note is left out by what the letter's characters leave, not its bytes
	if got := memoryNote(strings.Repeat("你", gramTextMost), database.Memory{Name: "X", Server: "Y"}); got != strings.Repeat("你", gramTextMost) {
		t.Errorf("a full letter: %q", got[len(got)-60:])
	}
}

func TestAGuildsCharterInTheLanguages(t *testing.T) {
	f := newGroupFixture(t, "Ann", "Bob", "Cid")
	gh := NewGuildHandler(f.sm)
	gh.SetGameWorld(f.world)
	run := func(who string, m *protocol.Message) { gh.HandleGuildCommand(f.sess[who], m) }
	run("Ann", guildCmd(guildCmdCreate, wideb("Zion é")))
	g := f.world.GuildOf(f.p["Ann"])
	if g == nil || g.Name != "Zion " && g.Name != "Zion" {
		t.Fatalf("a guild's name takes a console's letters alone: %+v", g)
	}
	for _, who := range []string{"Bob", "Cid"} {
		id := f.seen(who, "Ann")
		run("Ann", guildCmd(guildCmdInvite, str8b(who), wideb("Zion")))
		run(who, guildCmd(guildCmdJoin, u32b(id)))
	}
	f.sess["Bob"].SetAckMasks()
	f.take("Bob")
	f.take("Cid")
	charter := "Будьте добры é\n" + strings.Repeat("你", 300)
	run("Ann", guildCmd(guildCmdCharter, wideb(string([]rune(charter)[:guildCharterMaxUnits]))))
	want := string([]rune(charter)[:guildCharterMaxUnits])
	if g.Charter != want {
		t.Fatalf("the charter: %q", g.Charter)
	}
	charterOf := func(who string) string {
		for _, m := range f.take(who) {
			if d := m; len(d) > 3 && protocol.GameOpcode(uint16(d[0])|uint16(d[1])<<8) == protocol.OpcodeGuildInfo && d[2] == 1 {
				_, rest := readWideLine(d[3:])
				s, _ := readWideLine(rest)
				return s
			}
		}
		return "(none)"
	}
	if got := charterOf("Bob"); got != want {
		t.Errorf("a client with the letters: %q", got)
	}
	ps2 := "?????? ????? e\n" + strings.Repeat("?", 240)
	if got := charterOf("Cid"); got != ps2 {
		t.Errorf("a PS2: %q, want %q", got, ps2)
	}
	// at a login the charter may go before the client has said it is no PS2: its answer has it sent again, once
	support := &SupportHandler{gameWorld: f.world}
	gh.sendFullGuild(f.sess["Cid"], g)
	if got := charterOf("Cid"); got != ps2 {
		t.Errorf("before the answer: %q", got)
	}
	answer := incoming(protocol.OpcodeBugReportOffer, []byte{0, 0, 0, 0})
	support.handleBugReportOffer(f.sess["Cid"], answer)
	if got := charterOf("Cid"); got != want {
		t.Errorf("after it: %q", got)
	}
	support.handleBugReportOffer(f.sess["Cid"], answer)
	if got := charterOf("Cid"); got != "(none)" {
		t.Errorf("a second answer: %q", got)
	}
}

// A petition in another language is told to the GMs in the world in its own
// letters, and to one on a PS2 in what it can draw.
func TestAPetitionInTheLanguagesIsTold(t *testing.T) {
	c, _, db, as, bs := bugWorld(t)
	drain(bs)
	chat(t, c, as, "/bug мост é сломан")
	if got := sentText(t, bs); !strings.Contains(got, ": ???? e ??????") {
		t.Errorf("a GM on a PS2 was told %q", got)
	}
	if p, ok, err := db.PetitionByID(1001); err != nil || !ok || !strings.Contains(p.Text, "мост é сломан") {
		t.Errorf("the petition: %+v %v %v", p, ok, err)
	}
}

// An item's link keeps its place among letters of more than one byte.
func TestLinksKeepTheirPlaceAmongLetters(t *testing.T) {
	l := chatText{text: "买\u202e|卖 Sword é", links: []textLink{{at: 5, n: 5, id: 9}}}
	got := l.clean(chatLineMost).wrap("Ann: ", "")
	if got.text != "Ann: 买卖 Sword é" || got.ps2 != "Ann: ?? Sword e" {
		t.Fatalf("%q, %q", got.text, got.ps2)
	}
	for _, shown := range []string{got.text, got.ps2} {
		if s := got.wireSpans(shown, wideLineMost); len(s) != 1 || s[0].at != 8 || string([]rune(shown)[8:13]) != "Sword" {
			t.Errorf("%q: %+v", shown, s)
		}
	}
}

// swap writes the letters of s that from has as to has them.
func swap(s, from, to string) string {
	f, r := []rune(from), []rune(to)
	return strings.Map(func(c rune) rune {
		for i := range f {
			if f[i] == c {
				return r[i]
			}
		}
		return c
	}, s)
}

// A word of the lists written with letters that look like its own is starred,
// with the letters round it that are no part of it left.
func TestLookAlikesDoNotPassTheFilters(t *testing.T) {
	withSeedFilter(t)
	n, k := unrot("avttre"), unrot("xvxr") // the lists' words, as chatfilter_test.go has them
	stars := func(s string) string { return strings.Repeat("*", utf8.RuneCountInString(s)) }
	for what, w := range map[string]string{
		"Cyrillic i and e": swap(n, "ie", "іе"), "one accent": swap(n, "i", "ï"), "capitals": swap(strings.ToUpper(n), "NIER", "ΝІЕЯ"),
		"faux Cyrillic": swap(strings.ToUpper(n), "NR", "ИЯ"), "full width": swap(n, "niger", "ｎｉｇｅｒ"), "circled": swap(n, "g", "ⓖ"),
		"a breve": swap(n, "g", "ğ"), "a dotless i": swap(n, "i", "ı"), "all Cyrillic": swap(k, "ike", "іке"),
	} {
		for _, f := range []struct {
			name string
			of   func(string) string
		}{
			{"the chat filter", func(s string) string { s, _ = filterHate(s); return s }},
			{"Medium", func(s string) string { return maskWords(s, slur) }},
			{"High", maskProfanity},
		} {
			if got := f.of("ты " + w + ", é"); got != "ты "+stars(w)+", é" {
				t.Errorf("%s, %s: %q", f.name, what, got)
			}
			if what == "all Cyrillic" {
				continue
			}
			if got := f.of("你是" + w + "吗。好"); got != "你是"+stars(w)+"吗。好" {
				t.Errorf("%s, %s, in a sentence without spaces: %q", f.name, what, got)
			}
		}
	}
	for in, want := range map[string]string{
		"ＦＵＣＫ": "****", "fück": "****", "ﾊfuckハ": "ﾊ****ハ", "Ѕhіt!": "****!", "ты fuck": "ты ****", "c\u0443nt": "c\u0443nt",
	} {
		if got := maskProfanity(in); got != want {
			t.Errorf("High: %q is %q, want %q", in, got, want)
		}
	}
	// signs past ASCII between its letters are left out, as ASCII's are
	for _, sep := range []string{"·", "…", "、", "—"} {
		in := strings.Join(strings.Split(n, ""), sep)
		if got, _ := filterHate("a " + in); got != "a "+stars(in) {
			t.Errorf("%q: %q", in, got)
		}
	}
	// and the word is starred on its way to someone, on a PS2 and not
	c := newChatWorld(t)
	as, _ := c.join(1, "Ann", 0, 0, 0)
	bs, pb := c.join(2, "Bob", 0, 0, 0)
	pb.ProfanityFilterOff = true
	for range 2 {
		c.say(as, "ты "+swap(n, "ie", "іе"))
		got := texts(heard(t, bs))
		if len(got) == 0 || !strings.HasSuffix(got[len(got)-1], " ******") {
			t.Errorf("heard %q", got)
		}
		drain(bs)
		bs.SetAckMasks()
	}
}

// Fair lines of each language, and words that hold a listed one's letters, pass
// (the control: the look-alikes above).
func TestFairLinesOfTheLanguagesPassTheFilters(t *testing.T) {
	withSeedFilter(t)
	fair := []string{
		"раки и рак в реке", "сосок соска сок", "сумка Сумы сумма", "кооператив кооп", "шор шорцы", "Семен и Семён", "как тик так", "в о т о н",
		"cümle cümbüş dağ şık açık", "ração nação cânion", "paść świt źdźbło", "canal cónico", "Straße größer Spiegel", "les épices piquées",
		"ニガウリ 苦瓜", "니가 가라", "那个 那個 nage", "일곱 개", "Ann吗 LFG组队 60级",
	}
	for _, l := range languages {
		fair = append(fair, l.typed)
	}
	for _, s := range fair {
		if got, changed := filterHate(s); changed {
			t.Errorf("the chat filter: %q is %q", s, got)
		}
		if got := maskProfanity(s); got != s {
			t.Errorf("High: %q is %q", s, got)
		}
	}
}

// The clean words of the languages that begin as a masked one does are said as
// they are; the English ones beside them, and the marked ones without their
// marks, are masked still, and no slur is let by with them.
func TestTheLanguagesFairWordsAreNotMasked(t *testing.T) {
	withSeedFilter(t)
	for _, s := range []string{
		"¡Feliz cumpleaños, cumpleañero!", "cumplir cumple cumples cumplen cumplo cumplí cumplió cumplido cumplidas cumpliendo cumplirse",
		"cumpla cumplan cumplamos cúmplelo cumplimiento", "la cumbre, las cumbres y un cúmulo de cúmulos", "cumbia",
		"cumprir cumpre cumprem cumpriu cumprida cumpra cumpram cumprimento cumprimentar cúmplice cumplicidade", "o cume, a cumeada e a cumeeira", "CUMPLIDO",
		"Cumhuriyet cumhuriyetçi cumhurbaşkanı Cumartesi cumartesiye", "Cuma cumaya cumayı cumadan cumaları Cuma'ya", "cümle cümlesi cümbüş cümbür cumbalı",
		"wanken wanke wankt wankte wankten wankend wankende Wankelmut wankelmütig", "la râpe, râper, râpé, râpée, RÂPE", "o rapé e a lábia",
	} {
		if got := maskProfanity(s); got != s {
			t.Errorf("%q is %q", s, got)
		}
		if got, changed := filterHate(s); changed {
			t.Errorf("the chat filter: %q is %q", s, got)
		}
	}
	for _, w := range strings.Fields("cum cums cumming cumshot cumload cumbucket cumbag cumplay cumplease cumass cumeater cumed cumburger " +
		"cúm cümshot cumshоt wank wanks wanker wankers wanked wanking wankstain wanktard wänker wanкer rape RAPE räpe rаpe labia ｒａｐｅ") {
		if got := maskProfanity("x " + w + " y"); got != "x "+strings.Repeat("*", utf8.RuneCountInString(w))+" y" {
			t.Errorf("%q is %q", w, got)
		}
	}
	for _, fair := range []map[string]bool{fairWords, markedFair} {
		for w := range fair {
			if slur(strings.Map(playertext.Read, w)) {
				t.Errorf("%q reads as a slur", w)
			}
		}
	}
	// a name is held to its own stricter list, as it was
	for _, n := range []string{"Cumple", "Wanken", "Cuma"} {
		if !RefusedLabel(n) {
			t.Errorf("the name %s was taken", n)
		}
	}
}

// The list takes a word of any alphabet a GM adds, in any case.
func TestTheChatFilterListTakesAnyAlphabet(t *testing.T) {
	withSeedFilter(t)
	setChatFilterEntries([]database.ChatFilterEntry{{Pattern: "Жаба"}, {Pattern: "kröte", Prefix: true}})
	for in, want := range map[string]string{"ты ЖАБА!": "ты ****!", "du Krötensohn": "du **********", "жабам": "жабам"} {
		if got, _ := filterHate(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// A guild's message on the guild list is cleaned as chat is, and shown a PS2 as chat is.
func TestTheGuildListsMessageInTheLanguages(t *testing.T) {
	f := newFinderFixture(t, "Ann", "Bob")
	if _, err := f.world.CreateGuild("Zion", f.p["Ann"]); err != nil {
		t.Fatal(err)
	}
	f.say("Ann", "/guildad Ищем |+|+ é")
	f.say("Bob", "/guilds")
	if got := f.told("Bob"); !strings.Contains(got, " - ???? ++ e") || strings.Contains(got, "|") {
		t.Errorf("a PS2: %q", got)
	}
	f.sess["Bob"].SetAckMasks()
	f.say("Bob", "/guilds")
	if got := f.told("Bob"); !strings.Contains(got, " - Ищем ++ é") {
		t.Errorf("a client with the letters: %q", got)
	}
}
