package database

import "testing"

// auth.staff_accounts: only the listed accounts keep their GM level.
func TestStaffAccountsAloneKeepTheirLevel(t *testing.T) {
	db, err := NewSQLite(t.TempDir() + "/staff.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO accountinfo (accountid, username, pwhash, acctstatus, acctlevel)
		VALUES (1, 'boss', 'h', 1, 2), (2, 'tester', 'h', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	s := NewSQLiteAccountStore(db)
	level := func(id int, name string) (int, int) {
		t.Helper()
		l, err := s.AccessLevel(id)
		if err != nil {
			t.Fatal(err)
		}
		a, err := s.GetByUsername(name)
		if err != nil {
			t.Fatal(err)
		}
		return l, a.AccessLevel
	}
	if l, r := level(2, "tester"); l != 1 || r != 1 {
		t.Fatalf("unset: tester %d %d, want 1 1", l, r)
	}
	s.SetStaffAccounts([]int{1})
	if l, r := level(1, "boss"); l != 2 || r != 2 {
		t.Errorf("staff: %d %d, want 2 2", l, r)
	}
	if l, r := level(2, "tester"); l != 0 || r != 0 {
		t.Errorf("not staff: %d %d, want 0 0", l, r)
	}
}
