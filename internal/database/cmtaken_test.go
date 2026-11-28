package database

import "testing"

// What a purchase took is kept by rank, its purchase marked tracked (spell 0), read back for
// the ranks asked, and forgotten at the removal. The controls: a rank never noted is not in
// the read (untracked), and another character's stay.
func TestCMTakenIsKept(t *testing.T) {
	db, err := NewSQLite(t.TempDir() + "/cmtaken.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := NewSQLiteCharacterStore(db)
	if err := s.NoteCMTaken(7, 5913, []int{700430}); err != nil {
		t.Fatal(err)
	}
	if err := s.NoteCMTaken(7, 5914, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.NoteCMTaken(8, 5913, []int{700640}); err != nil {
		t.Fatal(err)
	}
	got, err := s.CMTaken(7, []int{5913, 5914, 5915})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !got[5913][0] || !got[5913][700430] || got[5913][700640] || !got[5914][0] || len(got[5914]) != 1 {
		t.Fatalf("read back: %v", got)
	}
	if err := s.ClearCMTaken(7, []int{5913}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.CMTaken(7, []int{5913}); len(got) != 0 {
		t.Errorf("forgotten: %v", got)
	}
	if got, _ := s.CMTaken(8, []int{5913}); !got[5913][700640] {
		t.Errorf("the control: another character's: %v", got)
	}
}
