package database

import (
	"path/filepath"
	"testing"
)

func TestPlayerTermsAuthorityVersionsAndAtomicSignup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "authority.db")
	db, err := NewSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := NewSQLiteAccountStore(db)
	const previousVersion, nextVersion = "1.3", "1.4"
	account, err := s.CreateWithPlayerTerms("player", "test hash", previousVersion)
	if err != nil {
		t.Fatal(err)
	}
	account.PasswordHash = "test hash"
	mirror := NewAccountMirror(db, path)
	if ok, err := mirror.HasPlayerTerms(account.ID, nextVersion); ok || err != nil {
		t.Fatalf("stale version accepted: %v", err)
	}
	if err := db.AcceptPlayerTerms(account, nextVersion); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE account_terms_acceptances SET accepted_at = '2000-01-01 00:00:00' WHERE version = ?", nextVersion); err != nil {
		t.Fatal(err)
	}
	if err := db.AcceptPlayerTerms(account, nextVersion); err != nil {
		t.Fatal(err)
	}
	var stamp string
	if err := db.QueryRow("SELECT accepted_at FROM account_terms_acceptances WHERE version = ?", nextVersion).Scan(&stamp); err != nil || stamp != "2000-01-01 00:00:00" {
		t.Fatal("replay changed the first receipt")
	}
	if ok, err := mirror.HasPlayerTerms(account.ID, nextVersion); !ok || err != nil {
		t.Fatalf("mirror missed canonical receipt: %v", err)
	}
	if ok, err := NewAccountMirror(db, filepath.Join(t.TempDir(), "absent.db")).HasPlayerTerms(account.ID, nextVersion); ok || err == nil {
		t.Fatal("missing authority admitted a player")
	}
	if !snapshotRules["account_terms_acceptances"].clear {
		t.Fatal("public snapshots contain consent history")
	}
	if _, err := db.Exec("DELETE FROM accountinfo WHERE accountid = ?", account.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM account_terms_acceptances").Scan(&n); err != nil || n != 0 {
		t.Fatal("removed account retained receipts")
	}
	if _, err := db.Exec("DROP TABLE account_terms_acceptances"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateWithPlayerTerms("another", "hash", nextVersion); err == nil {
		t.Fatal("signup succeeded without its receipt")
	}
	if _, err := s.GetByUsername("another"); err == nil {
		t.Fatal("partial signup")
	}
}

// A temporary password asks an account that had accepted to accept once more,
// after its owner has set a password of their own; then nothing more is asked.
// The first receipt is never changed.
func TestPlayerTermsAcceptedOnceMoreAfterATemporaryPassword(t *testing.T) {
	path := filepath.Join(t.TempDir(), "authority.db")
	db, err := NewSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := NewSQLiteAccountStore(db)
	const version = "1.5"
	account, err := s.CreateWithPlayerTerms("player", "first hash", version)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE account_terms_acceptances SET accepted_at = '2000-01-01 00:00:00'"); err != nil {
		t.Fatal(err)
	}
	mirror := NewAccountMirror(db, path)
	allowed := func(want bool, when string) {
		t.Helper()
		for name, read := range map[string]func(int, string) (bool, error){"primary": db.HasPlayerTerms, "secondary": mirror.HasPlayerTerms} {
			if ok, err := read(account.ID, version); err != nil || ok != want {
				t.Fatalf("%s, %s: allowed %v, %v; want %v", when, name, ok, err, want)
			}
		}
	}
	renewals := func(waiting, answered int) {
		t.Helper()
		var w, a int
		if err := db.QueryRow(`SELECT COALESCE(SUM(accepted_at = ''), 0), COALESCE(SUM(accepted_at <> '' AND version = ?), 0)
			FROM account_terms_renewals WHERE accountid = ?`, version, account.ID).Scan(&w, &a); err != nil || w != waiting || a != answered {
			t.Fatalf("renewals: %d waiting, %d answered, %v; want %d and %d", w, a, err, waiting, answered)
		}
	}
	own := func(hash string) {
		t.Helper()
		if err := db.SetOwnPassword(account.ID, hash); err != nil {
			t.Fatal(err)
		}
		account.PasswordHash = hash
	}
	accept := func() {
		t.Helper()
		if err := db.AcceptPlayerTerms(account, version); err != nil {
			t.Fatal(err)
		}
	}
	allowed(true, "after signing up")
	own("a normal change")
	allowed(true, "after a normal password change")
	renewals(0, 0)

	for i := 1; i <= 2; i++ { // each temporary password asks once
		for range 2 { // set again before the owner gets to it: still one
			if err := db.SetPasswordTemporary(account.ID, true); err != nil {
				t.Fatal(err)
			}
		}
		allowed(false, "with a temporary password")
		renewals(1, i-1)
		if err := db.AcceptPlayerTerms(account, version); err == nil {
			t.Fatal("a temporary password accepted")
		}
		renewals(1, i-1)
		own("the owner's own password")
		allowed(false, "after the owner's password, before accepting")
		accept()
		allowed(true, "after accepting once more")
		renewals(0, i)
		accept()
		own("a later normal change")
		allowed(true, "after a later normal change")
		renewals(0, i)
	}
	var stamp string
	if err := db.QueryRow("SELECT accepted_at FROM account_terms_acceptances WHERE version = ?", version).Scan(&stamp); err != nil || stamp != "2000-01-01 00:00:00" {
		t.Fatalf("the first receipt is now %q, %v", stamp, err)
	}

	// an account that never accepted is asked as any other, with no renewal
	never, err := s.Create("never", "hash")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetPasswordTemporary(never.ID, true); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM account_terms_renewals WHERE accountid = ?", never.ID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("an account with no receipt: %d renewals, %v", n, err)
	}

	if !snapshotRules["account_terms_renewals"].clear {
		t.Fatal("public snapshots contain renewals")
	}
	if err := db.ensurePlayerTermsRenewals(); err != nil {
		t.Fatalf("a second start: %v", err)
	}
	if _, err := db.Exec("DELETE FROM accountinfo WHERE accountid = ?", account.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT COUNT(*) FROM account_terms_renewals").Scan(&n); err != nil || n != 0 {
		t.Fatalf("a removed account kept %d renewals, %v", n, err)
	}
}
