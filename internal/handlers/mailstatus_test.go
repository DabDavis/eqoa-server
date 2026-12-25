package handlers

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// mailStatuses are the mail icon's messages queued on s, each as (unread,
// waiting), and the queue emptied.
func mailStatuses(t *testing.T, s *session.Session) [][2]int {
	t.Helper()
	var out [][2]int
	for _, m := range s.Queue().GetPending() {
		d := m.Data()
		if len(d) < 2 || protocol.GameOpcode(binary.LittleEndian.Uint16(d)) != protocol.OpcodeMailStatus {
			continue
		}
		if len(d) != 7 || d[2] != mailStatusVersion {
			t.Fatalf("a mail status of % X", d)
		}
		out = append(out, [2]int{int(binary.LittleEndian.Uint16(d[3:])), int(binary.LittleEndian.Uint16(d[5:]))})
	}
	return out
}

// wantStatuses fails unless s was told these since the last look.
func wantStatuses(t *testing.T, s *session.Session, when string, want ...[2]int) {
	t.Helper()
	if got := mailStatuses(t, s); !slices.Equal(got, want) {
		t.Fatalf("%s: told %v, want %v", when, got, want)
	}
}

// The bytes: the opcode, version 1, two u16s.
func TestMailStatusBytes(t *testing.T) {
	want := []byte{0x89, 0x7E, 1, 2, 0, 0x2C, 1}
	if got := buildMailStatus(2, 300); !bytes.Equal(got, want) {
		t.Fatalf("% X, want % X", got, want)
	}
	if got := buildMailStatus(70000, 0); !bytes.Equal(got, []byte{0x89, 0x7E, 1, 0xFF, 0xFF, 0, 0}) {
		t.Fatalf("past a u16: % X", got)
	}
}

// The icon is told the box at the world entry and after each arrival, open,
// take and delete: unread grams, and grams still carrying something, read or
// not. A gram read and kept counts for nothing, and the sender of one is told
// nothing.
func TestMailStatusFollowsTheBox(t *testing.T) {
	r := newMailRig(t)
	ann, bob := r.sess["Ann"], r.sess["Bob"]
	open := func(s *session.Session, id uint32) {
		r.m.handleRequest(s, incoming(opcodeGramRequest, gramRequestBytes(3, false, func(w *buffer.Writer) { w.Write7BitEncodedInt64(int64(id)) })))
	}
	del := func(s *session.Session, id uint32) {
		r.m.handleRequest(s, incoming(opcodeGramRequest, gramRequestBytes(4, true, func(w *buffer.Writer) { w.Write7BitEncodedInt64(int64(id)) })))
	}
	last := func(name string) uint32 {
		box := r.box(r.m, name)
		return box[len(box)-1].id
	}
	entry := func(s *session.Session) {
		s.Queue().GetPending()
		r.gw.PlayerEntered(s)
	}

	entry(bob)
	wantStatuses(t, bob, "an empty box at the world entry", [2]int{0, 0})

	ann.Queue().GetPending()
	r.m.handleRequest(ann, incoming(opcodeGramRequest, liveSend([]string{"Bob"}, "Hi", "x")))
	wantStatuses(t, bob, "a gram arrives", [2]int{1, 0})
	wantStatuses(t, ann, "its sender")
	entry(bob)
	wantStatuses(t, bob, "the entry with one unread", [2]int{1, 0})
	first := last("Bob")
	open(bob, first)
	wantStatuses(t, bob, "it is opened", [2]int{0, 0})
	entry(bob)
	wantStatuses(t, bob, "the entry with it read and kept", [2]int{0, 0})

	r.send("Ann", "Bob", 10, mailItemReq{key: r.key("Ann", mtArrows), n: 2})
	wantStatuses(t, bob, "a parcel arrives", [2]int{1, 1})
	parcel := last("Bob")
	open(bob, parcel)
	wantStatuses(t, bob, "it is read, its parcel left on it", [2]int{0, 1})
	entry(bob)
	wantStatuses(t, bob, "the entry with a parcel waiting", [2]int{0, 1})
	if !r.take("Bob", parcel) {
		t.Fatalf("the take: %q", mailLines(bob))
	}
	wantStatuses(t, bob, "the parcel is taken", [2]int{0, 0})
	del(bob, first)
	wantStatuses(t, bob, "a read gram deleted", [2]int{0, 0})

	// a parcel deleted unopened goes back: Bob's icon out, Ann's lit
	r.send("Ann", "Bob", 0, mailItemReq{key: r.key("Ann", mtSword), n: 1})
	wantStatuses(t, bob, "another parcel arrives", [2]int{1, 1})
	ann.Queue().GetPending()
	del(bob, last("Bob"))
	wantStatuses(t, bob, "Bob deletes it", [2]int{0, 0})
	wantStatuses(t, ann, "it comes back to Ann", [2]int{1, 1})
	back := last("Ann")
	del(ann, back)
	wantStatuses(t, ann, "a returned gram is not deleted while it carries", [2]int{1, 1})
	if !r.take("Ann", back) {
		t.Fatalf("Ann's take: %q", mailLines(ann))
	}
	wantStatuses(t, ann, "Ann takes it, the gram still unread", [2]int{1, 0})
	open(ann, back)
	wantStatuses(t, ann, "and opens it", [2]int{0, 0})
}

// What this character cannot take does not light the icon (a Hardcore
// character takes nothing; a parcel sent to another character of the name is
// not this one's), though the gram unread does.
func TestMailStatusWhatCannotBeTaken(t *testing.T) {
	r := newMailRig(t)
	put := func(to string, ownerID uint32) {
		r.m.mu.Lock()
		defer r.m.mu.Unlock()
		g := &gram{from: "Ann", fromID: 21, ownerID: ownerID, to: []string{to}, subject: "Old", text: "x", date: mailNow()}
		if !r.m.fileLocked(to, g) {
			t.Fatal("not filed")
		}
		g.atts = []database.GramAttachment{{ID: 1, GramID: g.id, Tunar: 5}}
	}
	entry := func(name string) [2]int {
		t.Helper()
		s := r.sess[name]
		s.Queue().GetPending()
		r.gw.PlayerEntered(s)
		got := mailStatuses(t, s)
		if len(got) != 1 {
			t.Fatalf("%s's entry: %v", name, got)
		}
		return got[0]
	}
	put("Hal", 23)
	if got := entry("Hal"); got != [2]int{1, 0} {
		t.Fatalf("a Hardcore character's: %v", got)
	}
	r.player["Hal"].Hardcore = false // the control
	if got := entry("Hal"); got != [2]int{1, 1} {
		t.Fatalf("the same, not Hardcore: %v", got)
	}
	put("Bob", 999)
	if got := entry("Bob"); got != [2]int{1, 0} {
		t.Fatalf("another character's parcel: %v", got)
	}
	put("Bob", 22) // the control: his own
	if got := entry("Bob"); got != [2]int{2, 1} {
		t.Fatalf("his own parcel: %v", got)
	}
}

// Where the quality-of-life additions are off (an [OG] character,
// world.vanilla_ui) the icon is told nothing is there; a character made [OG]
// in the world has its icon put out.
func TestMailStatusWithoutTheAdditions(t *testing.T) {
	r := newMailRig(t)
	bob := r.sess["Bob"]
	entry := func() {
		bob.Queue().GetPending()
		r.gw.PlayerEntered(bob)
	}
	bob.Queue().GetPending()
	r.m.send("Ann", "Bob", "s", "t")
	wantStatuses(t, bob, "the control", [2]int{1, 0})

	bob.SetOG(true)
	entry()
	wantStatuses(t, bob, "an [OG] character", [2]int{0, 0})
	bob.SetOG(false)
	entry()
	wantStatuses(t, bob, "not [OG]", [2]int{1, 0})

	SetVanillaUI(true)
	t.Cleanup(func() { SetVanillaUI(false) })
	entry()
	wantStatuses(t, bob, "world.vanilla_ui", [2]int{0, 0})
	SetVanillaUI(false)

	SetOGAccounts(true)
	t.Cleanup(func() { SetOGAccounts(false) })
	bob.Queue().GetPending()
	madeOG(r.gw, bob)
	wantStatuses(t, bob, "made [OG] in the world", [2]int{0, 0})
}

// A character carried through a restart is told its box again: a data step in
// the hold may have put a gram in it, and it runs no world entry.
func TestMailStatusAtAResume(t *testing.T) {
	db := keepDB(t)
	_, gw, sm := keepProcess(t, db)
	m := NewMailHandler(gw, database.NewSQLiteCharacterStore(db))
	m.RegisterHandlers(NewRegistry())
	prev := mailH.Swap(m)
	t.Cleanup(func() { mailH.Store(prev) })
	if s := m.send("Ann", "Hero", "s", "t"); s != gramSent {
		t.Fatalf("the send: %d", s)
	}
	rs, err := sm.Resume(session.Kept{Addr: "203.0.113.9:5009", InstanceID: 9, SessionID: 500000009, ClientEndpoint: 9, ServerEndpoint: 1,
		State: session.StateInGame, HasInstance: true, DidServerInitiate: true, CharacterInWorld: true, InGame: true,
		AccountID: 3, CharServerID: 7, PlayerObjectID: 500000009})
	if err != nil {
		t.Fatal(err)
	}
	rs.Queue().GetPending()
	if _, err := ResumeCharacter(rs, KeptExtras{}, entity.KeptPlayer{CharServerID: 7, Name: "Hero"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	wantStatuses(t, rs, "the resume", [2]int{1, 0})
}
