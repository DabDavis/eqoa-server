package database

import (
	"testing"
	"time"
)

// Ring of Guises unlocks are the account's (Heirloom petition 3640, jibrish's yes, #539): a
// character reads the highest ring_rank any character of its account bought; a character of another
// account does not; each picks its own guise (ring_guise); the next rank bought on the second
// character starts from the account's (no rank paid for twice), and nothing is refunded.
func TestRingOfGuisesRankIsTheAccounts(t *testing.T) {
	db := marksDB(t)
	a, b, other := twoOfOneAccount(t, db)
	now := time.Unix(1_800_000_000, 0)
	for _, id := range []uint32{a, b} {
		if _, _, _, err := db.AwardMarks(id, MarksAward{Source: "gm", Base: 1000, Bonus: 1}, now); err != nil {
			t.Fatal(err)
		}
	}
	buy := func(id uint32, guise int) CharMarks {
		t.Helper()
		m, err := db.SpendMarks(id, 100, "ring", func(c *CharMarks) error { c.RingRank++; c.RingGuise = guise; return nil }, now)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	for i := 1; i <= 3; i++ {
		buy(a, 1000+i)
	}
	mb, _ := db.CharMarksOf(b)
	if mb.RingRank != 3 {
		t.Errorf("B reads ring rank %d after A bought 3, want 3 (the account's)", mb.RingRank)
	}
	if mb.RingGuise != 0 {
		t.Errorf("B reads guise %d, want its own (none): the guise is not shared", mb.RingGuise)
	}
	if mo, _ := db.CharMarksOf(other); mo.RingRank != 0 {
		t.Errorf("another account's character has ring rank %d, want 0", mo.RingRank)
	}
	if got := buy(b, 2000).RingRank; got != 4 {
		t.Errorf("B's purchase made ring rank %d, want 4 (from the account's 3)", got)
	}
	ma, _ := db.CharMarksOf(a)
	if ma.RingRank != 4 || ma.RingGuise != 1003 {
		t.Errorf("A reads rank %d guise %d, want 4 and its own 1003", ma.RingRank, ma.RingGuise)
	}
	if mb, _ := db.CharMarksOf(b); mb.Marks != 900 || ma.Marks != 700 {
		t.Errorf("marks A %d B %d, want 700 and 900: none refunded", ma.Marks, mb.Marks)
	}
}
