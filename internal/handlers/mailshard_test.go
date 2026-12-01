package handlers

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
	"github.com/eqoa/server/internal/shardchat"
	"github.com/eqoa/server/internal/shardpost"
)

// newPosts are the two servers' ends of a link, not joined, as their panels pair them at the start.
func newPosts(t *testing.T) (sandbox, vanilla *shardpost.Link) {
	t.Helper()
	was := mailPost.Load()
	t.Cleanup(func() { mailPost.Store(was) })
	sandbox, vanilla = shardpost.New(shardchat.Sandbox), shardpost.New(shardchat.Vanilla)
	for _, l := range []*shardpost.Link{sandbox, vanilla} {
		l.SetPaired(true)
		shardpost.On(l, "test.ready", func(struct{}) bool { return true })
	}
	return sandbox, vanilla
}

// joinPosts joins them, and gives what cuts them apart. Every op is set by now.
func joinPosts(t *testing.T, sandbox, vanilla *shardpost.Link) (cut func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := websocket.Accept(w, r, nil); err == nil {
			_ = vanilla.Serve(ctx, c)
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(cancel)
	c, _, err := websocket.Dial(ctx, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	go sandbox.Serve(ctx, c)
	ready := func(want bool) {
		t.Helper()
		for _, l := range []*shardpost.Link{sandbox, vanilla} {
			for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
				if _, err := shardpost.Ask[struct{}, bool](l, "test.ready", struct{}{}); (err == nil) == want {
					break
				} else if time.Now().After(deadline) {
					t.Fatalf("%s joined: want %v, %v", l.Home, want, err)
				}
			}
		}
	}
	ready(true)
	return func() {
		cancel()
		ready(false)
	}
}

// mailAnswer is the answer to a send, and what its sender was told beside it.
func mailAnswer(s *session.Session) (reply []byte, said string) {
	for _, m := range s.Queue().GetPending() {
		d := m.Data()
		switch protocol.GameOpcode(binary.LittleEndian.Uint16(d)) {
		case opcodeGramReply:
			if d[2] == 1 {
				reply = d[3:]
			}
		case protocol.OpcodeClientMessage, protocol.OpcodeErrorMessage:
			text, _ := readWideLine(d[2:])
			said += text
		}
	}
	return reply, said
}

// takeQueued takes what s has queued, and gives the op's of it.
func takeQueued(s *session.Session, op protocol.GameOpcode) [][]byte {
	got := queued(s, op)
	s.Queue().GetPending()
	return got
}

// liveNames is a live answer's status and its names, then what follows them.
func liveNames(status byte, after []byte, names ...string) []byte {
	b := append([]byte{status}, mailZZ(int64(len(names)))...)
	for _, n := range names {
		b = append(b, byte(len(n)), 0, 0, 0)
		b = append(b, n...)
	}
	return append(b, after...)
}

// mailBox is name's box: each gram's sender, names and text.
func mailBox(h *MailHandler, name string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for _, g := range h.boxes[strings.ToLower(name)] {
		out = append(out, g.from+">"+strings.Join(g.to, ";")+"|"+g.text)
	}
	return strings.Join(out, "\n")
}

// twoMails are mailWorld on each server, joined: Ann, Bob, Cid and Dee on both, Eve on Vanilla alone.
func twoMails(t *testing.T) (sandbox, vanilla *MailHandler, ann, annThere, bobThere *session.Session, cut func()) {
	t.Helper()
	here, there := newPosts(t)
	var bob *session.Session
	sandbox, ann, bob, _ = mailWorld(t)
	vanilla, annThere, bobThere, _ = mailWorld(t)
	vanilla.names.(fakeNames)["eve"] = true
	sandbox.Share(here)
	vanilla.Share(there)
	for _, s := range []*session.Session{ann, bob, annThere, bobThere} {
		s.SetMailLiveForms(true)
		s.SetMailRealms(true)
	}
	return sandbox, vanilla, ann, annThere, bobThere, joinPosts(t, here, there)
}

// A gram to names on both servers goes to each, from either: its sender and names are written as each server's players
// write them, so that a Reply All goes to the same characters, and who is on line is told. A name alone is this
// server's, as is one with its own mark; each is written to once. The disc's form goes there too.
func TestMailBetweenTheServers(t *testing.T) {
	sandbox, vanilla, ann, _, bobThere, _ := twoMails(t)
	send := func(h *MailHandler, s *session.Session, names []string, text string) {
		t.Helper()
		s.Queue().GetPending() // what it was told of mail that came
		h.handleRequest(s, incoming(opcodeGramRequest, liveSend(names, "Hi", text)))
		if got, said := mailAnswer(s); !bytes.Equal(got, []byte{gramSent}) || said != "" {
			t.Fatalf("%v: % X, %q", names, got, said)
		}
	}
	bobThere.Queue().GetPending()
	send(sandbox, ann, []string{"Bob", "v.Bob", "VANILLA.Eve", "s.bob", "V.bob"}, "one")
	for what, c := range map[string]struct{ got, want string }{
		"Bob":    {mailBox(sandbox, "Bob"), "Ann>Bob;v.Bob;v.Eve|one"},
		"v.Bob":  {mailBox(vanilla, "Bob"), "s.Ann>s.Bob;Bob;Eve|one"},
		"v.Eve":  {mailBox(vanilla, "Eve"), "s.Ann>s.Bob;Bob;Eve|one"},
		"no Ann": {mailBox(vanilla, "Ann") + mailBox(sandbox, "Ann"), ""},
	} {
		if c.got != c.want {
			t.Errorf("%s: %q, want %q", what, c.got, c.want)
		}
	}
	if r := gramReplies(bobThere); len(r) != 1 || r[0][0] != 5 {
		t.Errorf("v.Bob was not told: % X", r)
	}

	// Bob's Reply All there, his own name made the sender's (gram.rs)
	send(vanilla, bobThere, []string{"s.Bob", "s.Ann", "Eve"}, "two")
	if got := mailBox(sandbox, "Ann"); got != "v.Bob>Bob;Ann;v.Eve|two" {
		t.Errorf("the reply: %q", got)
	}
	if got := mailBox(vanilla, "Eve"); got != "s.Ann>s.Bob;Bob;Eve|one\nBob>s.Bob;s.Ann;Eve|two" {
		t.Errorf("Eve: %q", got)
	}

	// names alone, and with this server's own mark, never leave it
	there := mailBox(vanilla, "Cid")
	send(sandbox, ann, []string{"Cid", "sandbox.Dee"}, "here")
	if got := mailBox(sandbox, "Dee"); got != "Ann>Cid;Dee|here" || mailBox(vanilla, "Cid") != there {
		t.Errorf("a name alone: %q, %q", got, mailBox(vanilla, "Cid"))
	}

	disc := gramRequestBytes(1, true, func(w *buffer.Writer) {
		writeString8(w, "V.cid", 24)
		writeWideString(w, "Disc", 1024)
		writeWideString(w, "three", 1024)
	})
	ann.SetMailLiveForms(false)
	sandbox.handleRequest(ann, incoming(opcodeGramRequest, disc))
	if got, _ := mailAnswer(ann); !bytes.Equal(got, []byte{gramSent}) || mailBox(vanilla, "Cid") != "s.Ann>cid|three" {
		t.Errorf("the disc's: % X, %q", got, mailBox(vanilla, "Cid"))
	}
}

// A name no one has, on either server, stops the whole gram, and is answered as it was written. One of the other
// server's without its mark is this server's, and unknown, its sender told how to write it. A full box there, too many
// unread there, a Hardcore character there and a name past the most are answered as here; the others have it.
func TestMailBetweenTheServersRefused(t *testing.T) {
	sandbox, vanilla, ann, _, _, _ := twoMails(t)
	send := func(names ...string) ([]byte, string) {
		sandbox.handleRequest(ann, incoming(opcodeGramRequest, liveSend(names, "Hi", "x")))
		return mailAnswer(ann)
	}
	for _, c := range []struct {
		names []string
		want  []byte
		said  string
	}{
		{[]string{"Bob", "v.Zed", "v.Bob"}, liveNames(gramUnknown, nil, "v.Zed"), ""},
		{[]string{"v.Bob", "Zed", "Quux"}, liveNames(gramUnknown, nil, "Zed", "Quux"), ""},
		{[]string{"Bob", "v."}, liveNames(gramUnknown, nil, "v."), ""},
		{[]string{"Eve"}, liveNames(gramUnknown, nil, "Eve"), "To write to Eve on Vanilla, use the name v.Eve."},
	} {
		got, said := send(c.names...)
		if !bytes.Equal(got, c.want) || said != c.said {
			t.Errorf("%v: % X, %q; want % X, %q", c.names, got, said, c.want, c.said)
		}
	}
	if got := mailBox(sandbox, "Bob") + mailBox(vanilla, "Bob") + mailBox(vanilla, "Eve"); got != "" {
		t.Fatalf("it went: %q", got)
	}

	for len(vanilla.boxes["cid"]) < mailboxMax {
		vanilla.boxes["cid"] = append(vanilla.boxes["cid"], &gram{read: true})
	}
	for range unreadPerSender {
		send("v.Dee")
	}
	vanilla.hardcore = func(name string) bool { return strings.EqualFold(name, "Ann") }
	got, said := send("v.Cid", "Bob", "v.Dee", "v.Bob", "v.Ann")
	want := liveNames(gramPartly, append(mailZZ(3), gramBoxFull, gramTooMany, gramFailOther, 1), "v.Cid", "v.Dee", "v.Ann")
	slices.Sort(got)
	slices.Sort(want)
	if !bytes.Equal(got, want) || said != fmt.Sprintf(hcNoMailThemWords, "v.Ann") {
		t.Errorf("some not: % X, %q; want % X", got, said, want)
	}
	if mailBox(sandbox, "Bob") == "" || mailBox(vanilla, "Bob") == "" || len(vanilla.boxes["dee"]) != unreadPerSender || len(vanilla.boxes["ann"]) != 0 {
		t.Errorf("the others: %q, %q, %d, %d", mailBox(sandbox, "Bob"), mailBox(vanilla, "Bob"), len(vanilla.boxes["dee"]), len(vanilla.boxes["ann"]))
	}

	var many []string
	for i := range gramRecipientsMax {
		n := "p" + strings.Repeat("a", i+1)
		vanilla.names.(fakeNames)[n] = true
		many = append(many, "v."+n)
	}
	if got, _ := send(append(many, "v.Nobody", "Bob")...); !bytes.Equal(got,
		liveNames(gramPartly, append(mailZZ(2), gramFailOther, gramFailOther, 1), "v.Nobody", "Bob")) {
		t.Errorf("past the most: % X", got)
	}
}

// While the other server does not answer nothing goes, to anyone of either, the sender is told and its window stays;
// a gram for this server alone still goes. With no other server its names are no one's, as they ever were.
func TestMailWithTheOtherServerAway(t *testing.T) {
	sandbox, vanilla, ann, _, _, cut := twoMails(t)
	cut()
	send := func(names ...string) ([]byte, string) {
		sandbox.handleRequest(ann, incoming(opcodeGramRequest, liveSend(names, "Hi", "x")))
		return mailAnswer(ann)
	}
	if got, said := send("Bob", "v.Bob"); !bytes.Equal(got, []byte{gramBusy}) || said != "Vanilla did not answer. Try again in a while." {
		t.Errorf("away: % X, %q", got, said)
	}
	if got := mailBox(sandbox, "Bob") + mailBox(vanilla, "Bob"); got != "" {
		t.Errorf("it went: %q", got)
	}
	if got, said := send("Bob"); !bytes.Equal(got, []byte{gramSent}) || said != "" || mailBox(sandbox, "Bob") != "Ann>Bob|x" {
		t.Errorf("here alone: % X, %q", got, said)
	}
	if got := (gramOutcome{busy: true}).discStatus(); got != gramBusy {
		t.Errorf("the disc's: %d", got)
	}
	sandbox.post.SetPaired(false)
	if got, said := send("v.Bob"); !bytes.Equal(got, liveNames(gramUnknown, nil, "v.Bob")) || said != "" {
		t.Errorf("no other server: % X, %q", got, said)
	}
}

// A client that drops a name's dot, as SOE's live one does, still answers a gram from the other server: "Vbob", with
// v.Bob's in its box, is v.Bob. With a Vbob here too nothing is sent, to either: the reply to a friend must not go to
// a stranger. A client that keeps the dot, and the disc's, mean the character here; and with no such gram it is
// just a name (the controls).
func TestMailFromAClientThatDropsTheDot(t *testing.T) {
	sandbox, vanilla, ann, _, bobThere, _ := twoMails(t)
	send := func(name string) ([]byte, string) {
		ann.Queue().GetPending() // what she was told of mail that came
		sandbox.handleRequest(ann, incoming(opcodeGramRequest, liveSend([]string{name}, "Re: Hi", "answer")))
		return mailAnswer(ann)
	}
	ann.SetMailRealms(false)
	if got, said := send("Vbob"); !bytes.Equal(got, liveNames(gramUnknown, nil, "Vbob")) || said != "" {
		t.Fatalf("no gram from v.Bob: % X, %q", got, said)
	}
	vanilla.handleRequest(bobThere, incoming(opcodeGramRequest, liveSend([]string{"s.Ann", "Eve"}, "Hi", "hello")))
	if got := mailBox(sandbox, "Ann"); got != "v.Bob>Ann;v.Eve|hello" {
		t.Fatalf("Ann: %q", got)
	}
	for _, n := range []string{"Vbob", "veve"} {
		if got, said := send(n); !bytes.Equal(got, []byte{gramSent}) || said != "" {
			t.Errorf("%s: % X, %q", n, got, said)
		}
	}
	if got := mailBox(vanilla, "Bob"); got != "s.Ann>Bob|answer" {
		t.Errorf("v.Bob: %q", got)
	}
	if got := mailBox(vanilla, "Eve"); !strings.HasSuffix(got, "\ns.Ann>Eve|answer") {
		t.Errorf("v.Eve: %q", got)
	}

	sandbox.names.(fakeNames)["vbob"] = true
	there := mailBox(vanilla, "Bob")
	if got, said := send("Vbob"); !bytes.Equal(got, []byte{gramBusy}) || !strings.HasPrefix(said, "Your client can't tell Vbob from v.Bob") {
		t.Errorf("a Vbob here too: % X, %q", got, said)
	}
	if mailBox(sandbox, "Vbob") != "" || mailBox(vanilla, "Bob") != there {
		t.Error("it went to one of them")
	}
	for i, c := range []struct{ live, marks bool }{{true, true}, {false, false}} {
		ann.SetMailLiveForms(c.live)
		ann.SetMailRealms(c.marks)
		send("Vbob")
		if n := len(sandbox.boxes["vbob"]); n != i+1 || mailBox(vanilla, "Bob") != there {
			t.Errorf("%+v: Vbob has %d", c, n)
		}
	}
}

// What the other server says is held to what its players could send: a name that is none, no one to write to, or more
// than a gram goes to, files nothing.
func TestMailTakesOnlyAPlayersGram(t *testing.T) {
	_, vanilla, _, _, _, _ := twoMails(t)
	many := make([]string, gramRecipientsMax+1)
	for i := range many {
		many[i] = "p" + strings.Repeat("a", i+1)
		vanilla.names.(fakeNames)[many[i]] = true
	}
	for what, g := range map[string]shardGram{
		"no sender":     {To: []string{"Bob"}},
		"a marked one":  {From: "s.Ann", To: []string{"Bob"}},
		"a long one":    {From: strings.Repeat("a", 30), To: []string{"Bob"}},
		"no one":        {From: "Ann"},
		"past the most": {From: "Ann", To: many},
	} {
		if a := vanilla.takeGram(g); a.Delivered != 0 || len(a.Failed) != len(g.To) || len(a.Reasons) != len(g.To) {
			t.Errorf("%s: %+v", what, a)
		}
	}
	if len(vanilla.boxes) != 0 {
		t.Errorf("filed: %d boxes", len(vanilla.boxes))
	}
}

// Nothing but text goes to the other server: a send with an item or tunar for it is refused, and takes nothing. The
// control: the same send to this server's own mark goes.
func TestMailCarriesNothingToTheOtherServer(t *testing.T) {
	r := newMailRig(t)
	here, there := newPosts(t)
	r.m.Share(here)
	_, vanilla, _, _, _, _ := twoMails(t)
	vanilla.Share(there)
	joinPosts(t, here, there)
	ann, me := r.sess["Ann"], r.player["Ann"]
	ann.SetMailRealms(true)
	rec, _ := sessionInvList(ann).at(0)
	pack := func() int {
		rows, err := r.inv.GetCharacterItems(21)
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}
	had, tunar := pack(), me.Tunar
	for _, c := range []struct {
		tunar int
		items []mailItemReq
	}{{50, nil}, {0, []mailItemReq{{rec.key, 1}}}, {50, []mailItemReq{{rec.key, 1}}}} {
		ann.Queue().GetPending()
		r.m.sendAttached(ann, me, gramSend{to: []string{"v.Bob"}, subject: "s", text: "t"}, c.tunar, c.items)
		refused := false
		for _, m := range ann.Queue().GetPending() {
			d := m.Data()
			if protocol.GameOpcode(binary.LittleEndian.Uint16(d)) == protocol.OpcodeMailAttach && d[2] == mailAttachRefused {
				text, _ := readWideLine(d[3:])
				refused = strings.Contains(text, "cannot be mailed to the other server")
			}
		}
		if !refused || pack() != had || me.Tunar != tunar || len(vanilla.boxes["bob"]) != 0 {
			t.Errorf("%+v: refused %v, %d items, %d tunar, %d there", c, refused, pack(), me.Tunar, len(vanilla.boxes["bob"]))
		}
	}
	var held int
	if err := r.db.QueryRow(`SELECT COUNT(*) FROM mail_attachments`).Scan(&held); err != nil || held != 0 {
		t.Errorf("held: %d, %v", held, err)
	}
	r.m.sendAttached(ann, me, gramSend{to: []string{"s.Bob"}, subject: "s", text: "t"}, 50, nil)
	if me.Tunar != tunar-50 {
		t.Errorf("to s.Bob: %d tunar", me.Tunar)
	}
	// and text alone goes there by the same window
	r.m.sendAttached(ann, me, gramSend{to: []string{"v.Bob"}, subject: "s", text: "text"}, 0, nil)
	if got := mailBox(vanilla, "Bob"); got != "s.Ann>Bob|text" {
		t.Errorf("text alone: %q", got)
	}
}

// The offer of the forms says whether marks are read, and the answer is kept. A session carried through a restart
// from before marks is offered again; not one that keeps them, a PS2's, or one of a server alone (the controls).
func TestMailFormOffersMarks(t *testing.T) {
	here, _ := newPosts(t)
	offer := func(v byte) []byte { return []byte{0x0A, 0x7E, v, 0, 0, 0} }
	s := entitySlotsSession()
	mailPost.Store(nil)
	SendMailOffer(s)
	if got := takeQueued(s, protocol.OpcodeMailForm); len(got) != 1 || !bytes.Equal(got[0], offer(1)) {
		t.Errorf("a server alone: % X", got)
	}
	s.SetMailLiveForms(true)
	resumeMailOffer(s)
	if got := takeQueued(s, protocol.OpcodeMailForm); len(got) != 0 {
		t.Errorf("a server alone, resumed: % X", got)
	}
	h, _, _, _ := mailWorld(t)
	h.Share(here)
	SendMailOffer(s)
	if got := takeQueued(s, protocol.OpcodeMailForm); len(got) != 1 || !bytes.Equal(got[0], offer(3)) {
		t.Errorf("two servers: % X", got)
	}
	for _, c := range []struct {
		answer             byte
		live, marks, again bool
	}{{0, false, false, false}, {1, true, false, true}, {3, true, true, false}} {
		if err := h.HandleMailForm(s, incoming(protocol.OpcodeMailForm, []byte{c.answer, 0, 0, 0})); err != nil {
			t.Fatal(err)
		}
		if s.MailLiveForms() != c.live || s.MailRealms() != c.marks {
			t.Errorf("%d: live %v, marks %v", c.answer, s.MailLiveForms(), s.MailRealms())
		}
		resumeMailOffer(s)
		if got := takeQueued(s, protocol.OpcodeMailForm); (len(got) == 1) != c.again {
			t.Errorf("%d: offered again % X", c.answer, got)
		}
	}
}
