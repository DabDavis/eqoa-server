package tcp

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/eqoa/server/internal/auth"
	"github.com/eqoa/server/internal/config"
	"github.com/eqoa/server/internal/database"
)

// The login service and the GM panel are two processes on one database: what
// one refuses the other shows, and the other's unlock lets the player in.
func TestAGMsUnlockReachesTheLoginService(t *testing.T) {
	db, err := database.NewSQLite(filepath.Join(t.TempDir(), "watch.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	cfg := config.DefaultConfig()
	cfg.Auth.BCryptCost = 4
	s, l := NewAuthServer(cfg, database.NewSQLiteAccountStore(db), auth.NewTicketStore(0)), auth.NewLimiter()
	if err := s.SetLimiter(l, nil); err != nil {
		t.Fatal(err)
	}
	if !login(t, s, "Player", "the-password") || !login(t, s, "other", "the-password") {
		t.Fatal("setup: the accounts did not register")
	}
	acc, err := s.store.GetByUsername("player")
	if err != nil {
		t.Fatal(err)
	}
	// an unlock made before this service started, and a row a dead one left
	if err := db.AddLoginUnlock(acc.ID, "gm", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := db.SetLoginFails("login", []auth.Tries{{Name: "other", Fails: 3, Last: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	w, err := newLoginWatch(db, l, "login")
	if err != nil {
		t.Fatal(err)
	}
	pass := func() []database.LoginFail {
		t.Helper()
		if err := w.pass(); err != nil {
			t.Fatal(err)
		}
		f, err := db.LoginFails(0, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	if f := pass(); len(f) != 0 {
		t.Fatalf("a service that just started shows %+v", f)
	}
	for i := 0; i < auth.FailsPerName; i++ {
		loginFrom(t, s, "player", "wrong", "203.0.113.5")
	}
	l.Begin("203.0.113.6", "no-such-account")
	f := pass()
	if len(f) != 1 || f[0].AccountID != acc.ID || f[0].Fails != auth.FailsPerName || f[0].Until.IsZero() || f[0].Service != "login" {
		t.Fatalf("the locked account shows as %+v", f)
	}
	if succeeded(t, loginFrom(t, s, "player", "the-password", "203.0.113.5")) {
		t.Fatal("the control: a locked account got in")
	}
	if err := db.AddLoginUnlock(acc.ID, "gm", time.Now()); err != nil {
		t.Fatal(err)
	}
	if f := pass(); len(f) != 0 {
		t.Fatalf("after the unlock: %+v", f)
	}
	if !succeeded(t, loginFrom(t, s, "player", "the-password", "203.0.113.5")) {
		t.Fatal("the unlocked account's right password was refused")
	}
	// an unlock is taken once
	loginFrom(t, s, "player", "wrong", "203.0.113.5")
	if f := pass(); len(f) != 1 || f[0].Fails != 1 || !f[0].Until.IsZero() {
		t.Fatalf("one failure after the unlock: %+v", f)
	}
	// and the running watch does the same, and stops
	stop := WatchLogins(db, l, "login")
	stop()
	stop()
}

// An unknown name with no password makes no account, where one with a password does.
func TestAnEmptyPasswordRegistersNothing(t *testing.T) {
	s, _ := limitedLoginServer(t, nil)
	if succeeded(t, loginFrom(t, s, "blankone", "", "203.0.113.5")) {
		t.Fatal("an empty password signed in")
	}
	if _, err := s.store.GetByUsername("blankone"); err == nil {
		t.Fatal("an empty password registered an account")
	}
	if !succeeded(t, loginFrom(t, s, "blankone", "a-password", "203.0.113.5")) {
		t.Fatal("the control: the name with a password did not register")
	}
}
