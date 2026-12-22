package handlers

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"

	"github.com/eqoa/server/internal/auth"
	"github.com/eqoa/server/internal/config"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// gmOnlyRig is an AuthHandler whose accounts are erin (9, no GM) and gina (10,
// a GM), each signing in by its token's password.
func gmOnlyRig(t *testing.T) (*AuthHandler, *fakePasswords, *database.SQLiteDB) {
	t.Helper()
	db, _ := newSafeDB(t)
	if _, err := db.Exec(`INSERT INTO accountinfo(accountid,username,pwhash,acctstatus,acctlevel)
		VALUES (9,'erin','testhash',1,0), (10,'gina','testhash',1,1)`); err != nil {
		t.Fatal(err)
	}
	h := &AuthHandler{accountStore: database.NewSQLiteAccountStore(db), loginTickets: auth.NewTicketStore(0)}
	chk := &fakePasswords{}
	h.SetPasswordChecker(chk)
	return h, chk, db
}

func TestGMOnlyRefusesEveryoneElseAtBothSignIns(t *testing.T) {
	h, chk, db := gmOnlyRig(t)
	h.gmOnly = GMAccounts(h.accountStore.AccessLevel)
	h.serverListSent, h.charListSent = nil, nil
	for stage, handle := range map[string]func(*session.Session, *protocol.Message) error{
		"0x0904": h.HandleAuthenticate, "0x0001": h.HandleAuthenticate2,
	} {
		chk.id = 9
		s := testSession()
		m := &protocol.Message{}
		m.SetData(loginTailOf("erin", madeUpToken))
		if err := handle(s, m); err != nil {
			t.Fatal(err)
		}
		if s.AccountID() != 0 || !slices.Equal(queuedOps(s), []protocol.GameOpcode{GMOnlyRefusal}) {
			t.Errorf("%s: a player signed in as %d, told %v", stage, s.AccountID(), queuedOps(s))
		}
	}
	// the gate is the account's level now: taken away, refused; an unreadable one too
	if s := testSession(); gmOnlyRefused(h.gmOnly, s, "t", 10) {
		t.Error("a GM refused")
	}
	if _, err := db.Exec(`UPDATE accountinfo SET acctlevel = 0 WHERE accountid = 10`); err != nil {
		t.Fatal(err)
	}
	if s := testSession(); !gmOnlyRefused(h.gmOnly, s, "t", 10) || !gmOnlyRefused(h.gmOnly, s, "t", 0) || !gmOnlyRefused(h.gmOnly, s, "t", 404) {
		t.Error("a GM no longer one, no account and an unknown one are refused")
	}
	if s := testSession(); gmOnlyRefused(nil, s, "t", 9) || len(queuedOps(s)) != 0 {
		t.Error("unset, anyone may play")
	}
}

// Entering the world and making a character ask again, whatever let the
// session have its account.
func TestGMOnlyAtCharacterSelect(t *testing.T) {
	a, _, _ := gmOnlyRig(t)
	h := &CharacterHandler{gmOnly: GMAccounts(a.accountStore.AccessLevel)}
	for _, handle := range []func(*session.Session, *protocol.Message) error{h.HandleSelectedChar, h.HandleCreateCharacter} {
		s := testSession()
		s.SetAccountID(9)
		if err := handle(s, &protocol.Message{}); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(queuedOps(s), []protocol.GameOpcode{GMOnlyRefusal}) {
			t.Errorf("a player told %v", queuedOps(s))
		}
		s = testSession()
		s.SetAccountID(10)
		if err := handle(s, &protocol.Message{}); err != nil {
			t.Fatal(err)
		}
		if slices.Contains(queuedOps(s), GMOnlyRefusal) {
			t.Error("a GM refused")
		}
	}
}

// The list: a GM-only entry goes to a GM's session alone; without one the list
// is the bytes it always was.
func TestServerListHidesAGMsShard(t *testing.T) {
	a, _, _ := gmOnlyRig(t)
	two := []config.ShardConfig{{Name: "One", Port: 10070}, {Name: "Two", Port: 10071, Recommended: true}}
	list := func(cfg []config.ShardConfig, account int, isGM func(int) bool) []byte {
		shards, bad := ShardList(cfg, "192.0.2.7", 10070)
		if len(bad) > 0 {
			t.Fatal(bad)
		}
		h := NewServerHandler("192.0.2.7")
		h.SetServers(shards)
		h.isGM = isGM
		s := testSession()
		s.SetAccountID(account)
		h.SendServerList(s)
		return s.Queue().PeekPending()[0].Data()
	}
	isGM := GMAccounts(a.accountStore.AccessLevel)
	plain := list(two, 9, nil)
	three := []config.ShardConfig{two[0], {Name: "Mine", Port: 10072, GMOnly: true}, two[1]}
	for name, d := range map[string][]byte{
		"a player": list(three, 9, isGM), "no account": list(three, 0, isGM), "no one to ask": list(three, 10, nil),
	} {
		if !bytes.Equal(d, plain) {
			t.Errorf("%s is sent % x, want the two shards' % x", name, d, plain)
		}
	}
	gm := list(three, 10, isGM)
	if gm[2] != 6 || !bytes.Contains(gm, []byte("M\x00i\x00n\x00e\x00")) || !bytes.Contains(gm, binary.LittleEndian.AppendUint16(nil, 10072)) {
		t.Errorf("a GM is sent % x", gm)
	}
}

// An account of gm_only_allow is let in and sent the GM-only entries as a
// player: the gate and the sweep leave it; another account's id lets no one.
func TestGMOnlyLetsAllowedAccountsIn(t *testing.T) {
	a, _, _ := gmOnlyRig(t)
	isGM := GMAccounts(a.accountStore.AccessLevel)
	listed := AllowToo(isGM, []int{9})
	if !listed(9) || !listed(10) || listed(404) || listed(0) {
		t.Fatal("want the allowed account and the GM alone")
	}
	if s := testSession(); gmOnlyRefused(listed, s, "t", 9) {
		t.Error("an allowed account refused")
	}
	if AllowToo(isGM, nil)(9) {
		t.Error("no allow list lets a player in")
	}
	sm := session.NewManager()
	erin := sm.CreateSession(testSession().RemoteAddr(), 1, 0, 1, GameServerEndpoint, false)
	erin.SetAccountID(9)
	if n := GMOnlySweep(sm, a.accountStore.AccessLevel, 9); n != 0 || erin.PendingTermination() {
		t.Fatalf("an allowed account sent out (%d)", n)
	}
	if n := GMOnlySweep(sm, a.accountStore.AccessLevel, 8); n != 1 {
		t.Fatalf("another account's allowance kept it in (%d sent out)", n)
	}
}

func TestGMOnlySweepSendsOutWhoIsNoGMNow(t *testing.T) {
	a, _, _ := gmOnlyRig(t)
	sm := session.NewManager()
	erin := sm.CreateSession(testSession().RemoteAddr(), 1, 0, 1, GameServerEndpoint, false)
	erin.SetAccountID(9)
	if n := GMOnlySweep(sm, a.accountStore.AccessLevel); n != 1 || !erin.PendingTermination() {
		t.Fatalf("%d sent out", n)
	}
	gina := sm.CreateSession(testSession().RemoteAddr(), 2, 0, 2, GameServerEndpoint, false)
	gina.SetAccountID(10)
	if n := GMOnlySweep(sm, a.accountStore.AccessLevel); n != 0 || gina.PendingTermination() {
		t.Fatalf("a GM sent out (%d)", n)
	}
}
