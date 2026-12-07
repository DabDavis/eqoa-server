package database

import (
	"bytes"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// settingsDB is a fresh database with accounts 1 and 2.
func settingsDB(t *testing.T) *SQLiteDB {
	t.Helper()
	db, err := NewSQLite(filepath.Join(t.TempDir(), "settings.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`INSERT INTO accountinfo (accountid, username, pwhash) VALUES (1, 'one', 'x'), (2, 'two', 'x')`); err != nil {
		t.Fatal(err)
	}
	return db
}

// settingsNames is the names account keeps, as listed.
func settingsNames(t *testing.T, db *SQLiteDB, account int) []string {
	t.Helper()
	sets, err := db.AccountSettings(account)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, s := range sets {
		out = append(out, s.Name)
	}
	return out
}

// A set is kept by account and name as it came, every byte value included;
// listed newest first with its size and time; overwritten under its name;
// forgotten by a delete, which says whether one was kept. Another account's
// sets are its own.
func TestAccountSettingsSaveGetListDelete(t *testing.T) {
	db := settingsDB(t)
	if sets, err := db.AccountSettings(1); err != nil || len(sets) != 0 {
		t.Fatalf("a new account lists %v, %v", sets, err)
	}
	every := make([]byte, 256)
	for i := range every {
		every[i] = byte(i)
	}
	t0 := time.Unix(1_800_000_000, 0)
	if err := db.SaveAccountSetting(1, "pc", every, t0); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveAccountSetting(1, "pad", []byte("pad options"), t0.Add(10*time.Second)); err != nil {
		t.Fatal(err)
	}
	sets, err := db.AccountSettings(1)
	if err != nil || len(sets) != 2 ||
		sets[0] != (AccountSetting{Name: "pad", Size: 11, SavedAt: t0.Unix() + 10}) ||
		sets[1] != (AccountSetting{Name: "pc", Size: 256, SavedAt: t0.Unix()}) {
		t.Fatalf("listed %+v, %v", sets, err)
	}
	if data, ok, err := db.AccountSettingData(1, "pc"); err != nil || !ok || !bytes.Equal(data, every) {
		t.Fatalf("pc read back %v %v (% x)", ok, err, data)
	}
	if data, ok, err := db.AccountSettingData(1, "touch"); err != nil || ok || data != nil {
		t.Fatalf("a name not kept: %v %v %v", data, ok, err)
	}
	if _, ok, _ := db.AccountSettingData(2, "pc"); ok {
		t.Fatal("account 2 reads account 1's set")
	}

	// overwritten: its bytes and time, newest first again
	if err := db.SaveAccountSetting(1, "pc", []byte("new"), t0.Add(20*time.Second)); err != nil {
		t.Fatal(err)
	}
	sets, _ = db.AccountSettings(1)
	if len(sets) != 2 || sets[0] != (AccountSetting{Name: "pc", Size: 3, SavedAt: t0.Unix() + 20}) || sets[1].Name != "pad" {
		t.Fatalf("after the overwrite %+v", sets)
	}
	if data, _, _ := db.AccountSettingData(1, "pc"); string(data) != "new" {
		t.Fatalf("overwritten as %q", data)
	}

	if gone, err := db.DeleteAccountSetting(1, "pad"); err != nil || !gone {
		t.Fatalf("delete: %v %v", gone, err)
	}
	if gone, err := db.DeleteAccountSetting(1, "pad"); err != nil || gone {
		t.Fatalf("a second delete: %v %v", gone, err)
	}
	if gone, _ := db.DeleteAccountSetting(2, "pc"); gone {
		t.Fatal("account 2 deleted account 1's set")
	}
	if got := settingsNames(t, db, 1); len(got) != 1 || got[0] != "pc" {
		t.Fatalf("left %v", got)
	}
}

// An account keeps AccountSettingsSets: a new name past them is refused,
// overwriting one of them is not, and a delete makes room. Another account's
// count is its own. An empty set or one past AccountSettingsMost is refused.
func TestAccountSettingsTheMostKept(t *testing.T) {
	db := settingsDB(t)
	now := time.Unix(1_800_000_000, 0)
	for _, name := range []string{"a", "b", "c", "d"} {
		if err := db.SaveAccountSetting(1, name, []byte(name), now); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if err := db.SaveAccountSetting(1, "e", []byte("e"), now); !errors.Is(err, ErrAccountSettingsFull) {
		t.Fatalf("a fifth name: %v", err)
	}
	if err := db.SaveAccountSetting(1, "b", bytes.Repeat([]byte{7}, AccountSettingsMost), now); err != nil {
		t.Fatalf("overwriting at the most: %v", err)
	}
	if data, _, _ := db.AccountSettingData(1, "b"); len(data) != AccountSettingsMost {
		t.Fatalf("b holds %d bytes", len(data))
	}
	if err := db.SaveAccountSetting(2, "e", []byte("e"), now); err != nil {
		t.Fatalf("another account: %v", err)
	}
	if got := settingsNames(t, db, 1); len(got) != AccountSettingsSets {
		t.Fatalf("account 1 keeps %v", got)
	}
	if gone, _ := db.DeleteAccountSetting(1, "a"); !gone {
		t.Fatal("a not deleted")
	}
	if err := db.SaveAccountSetting(1, "e", []byte("e"), now); err != nil {
		t.Fatalf("e after a delete: %v", err)
	}

	for _, data := range [][]byte{nil, {}, make([]byte, AccountSettingsMost+1)} {
		if err := db.SaveAccountSetting(1, "b", data, now); !errors.Is(err, ErrAccountSettingsSize) {
			t.Errorf("%d bytes: %v", len(data), err)
		}
	}
	if data, _, _ := db.AccountSettingData(1, "b"); len(data) != AccountSettingsMost {
		t.Fatalf("a refused save changed b: %d bytes", len(data))
	}
}

// Saves under new names at once from an empty account: AccountSettingsSets
// kept, every other refused full, never more (the count and the write are one
// statement).
func TestAccountSettingsTheMostAtOnce(t *testing.T) {
	db := settingsDB(t)
	now := time.Unix(1_800_000_000, 0)
	const tries = 12
	errs := make([]error, tries)
	var wg sync.WaitGroup
	for i := range tries {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = db.SaveAccountSetting(1, string(rune('a'+i)), []byte{byte(i)}, now)
		}()
	}
	wg.Wait()
	kept, full := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			kept++
		case errors.Is(err, ErrAccountSettingsFull):
			full++
		default:
			t.Errorf("a save: %v", err)
		}
	}
	if kept != AccountSettingsSets || full != tries-AccountSettingsSets {
		t.Fatalf("%d kept, %d refused full", kept, full)
	}
	if got := settingsNames(t, db, 1); len(got) != AccountSettingsSets {
		t.Fatalf("keeps %v", got)
	}
}

// The sets go with their account: deleting its accountinfo row deletes them,
// another account's stay. A shard's mirror rewriting the row (INSERT OR
// REPLACE, accountmirror.go's writeAccount) keeps them: REPLACE fires no
// delete trigger while recursive triggers are off. A second start makes
// nothing again, and the sanitised snapshot clears the table.
func TestAccountSettingsGoWithTheAccount(t *testing.T) {
	db := settingsDB(t)
	now := time.Unix(1_800_000_000, 0)
	for _, account := range []int{1, 2} {
		if err := db.SaveAccountSetting(account, "pc", []byte("options"), now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT OR REPLACE INTO accountinfo (accountid, username, pwhash) VALUES (1, 'one', 'y')`); err != nil {
		t.Fatal(err)
	}
	if got := settingsNames(t, db, 1); len(got) != 1 {
		t.Fatalf("the row rewritten: account 1 keeps %v", got)
	}
	if err := db.ensureAccountSettings(); err != nil {
		t.Fatalf("a second start: %v", err)
	}
	if _, err := db.Exec(`DELETE FROM accountinfo WHERE accountid = 1`); err != nil {
		t.Fatal(err)
	}
	if got := settingsNames(t, db, 1); len(got) != 0 {
		t.Fatalf("a deleted account keeps %v", got)
	}
	if got := settingsNames(t, db, 2); len(got) != 1 {
		t.Fatalf("account 2 keeps %v", got)
	}
	if !snapshotRules["account_settings"].clear {
		t.Fatal("the sanitised snapshot keeps the accounts' settings")
	}
}
