package handlers

import (
	"net"
	"slices"
	"testing"
	"time"

	"github.com/eqoa/server/internal/auth"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// The server as it starts refuses a suspended account's game sign-in and its choice
// of a character, by the row in table suspensions, and still sends it the server
// list (a suspension holds on the one server). The controls: another
// account, and the same one once its suspension has ended.
func TestTheStartedServerRefusesASuspendedAccount(t *testing.T) {
	db, err := database.NewSQLite(t.TempDir() + "/suspend.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`INSERT INTO accountinfo(accountid,username,pwhash,acctstatus,acctlevel)
		VALUES (9,'erin','testhash',1,0), (10,'dave','testhash',1,0)`); err != nil {
		t.Fatal(err)
	}
	w := entity.NewWorld()
	mgr := session.NewManager()
	w.SessionManager = mgr
	r := NewRegistry()
	RegisterDefaultHandlers(r, database.NewSQLiteCharacterStore(db), database.NewSQLiteAccountStore(db),
		mgr, "127.0.0.1", w, database.NewInventoryStore(db), database.NewSpellbookStore(db))
	t.Cleanup(func() { // the process's engines, over this closed database
		if q := Quests(); q != nil {
			q.Stop()
		}
		if e := Triggers(); e != nil {
			e.Stop()
		}
		if a := Auctions(); a != nil {
			a.Stop()
		}
	})
	r.authHandler.loginTickets = auth.NewTicketStore(0)
	refused := []protocol.GameOpcode{protocol.OpcodeAdminEjectDC}
	signsInAt := func(stage, user string, acct int) (bool, bool) {
		t.Helper()
		r.authHandler.loginTickets.Grant(user, "made-up pass", auth.LoginCredential{AccountID: acct, PasswordHash: "testhash"})
		s := testSession()
		_, ok := r.authHandler.authorizeUsername(s, stage, user, madeUpToken)
		return ok, slices.Equal(queuedOps(s), refused)
	}
	signsIn := func(user string, acct int) (bool, bool) { return signsInAt("Authenticate2", user, acct) }
	port := 7100
	choiceRefused := func(acct int) bool {
		t.Helper()
		port++
		s := mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 12), Port: port}, 1, 1, 1, uint16(port), true)
		s.SetAccountID(acct)
		_ = r.authHandler.characterHandler.HandleSelectedChar(s, incoming(protocol.OpcodeSelectedChar, nil)) // an empty body: the control stops at that
		return slices.Contains(queuedOps(s), protocol.OpcodeAdminEjectDC)
	}
	now := time.Now().UTC()
	if err := db.SetSuspension(database.Suspension{AccountID: 9, Until: now.Add(time.Hour), GM: "Top", Since: now}); err != nil {
		t.Fatal(err)
	}
	if ok, told := signsIn("erin", 9); ok || !told {
		t.Errorf("suspended: signed in %v, told %v", ok, told)
	}
	if ok, told := signsInAt("Authenticate", "erin", 9); !ok || told {
		t.Errorf("suspended: the server list refused (signed in %v, told %v)", ok, told)
	}
	if !choiceRefused(9) {
		t.Error("suspended: a character could be chosen")
	}
	if ok, _ := signsIn("dave", 10); !ok {
		t.Error("the control: another account was refused")
	}
	if choiceRefused(10) {
		t.Error("the control: another account's choice was refused")
	}
	if _, err := db.Exec(`UPDATE suspensions SET until = ? WHERE accountid = 9`, now.Add(-time.Minute).Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if ok, _ := signsIn("erin", 9); !ok {
		t.Error("an ended suspension still refused the sign-in")
	}
	if choiceRefused(9) {
		t.Error("an ended suspension still refused the choice")
	}
}
