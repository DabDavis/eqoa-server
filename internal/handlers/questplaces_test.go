package handlers

import (
	"slices"
	"strings"
	"testing"
)

// Magus Niska's books as the level 40 ring of Madrias asks for them (Live
// petition 7983): four reach steps in any order, each book in the bookcases of
// more than one town, two of them side by side in one library; then the hand-in.
func booksFixture(t *testing.T) *questFixture {
	t.Helper()
	f := newQuestFixture(t)
	f.qe.Stop()
	f.tw.p.HP, f.tw.p.MaxHP = 100, 100 // a dead player stands nowhere
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (600, 'Magus Niska''s Books', 1, 'Madrias Tam')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, world, x, y, z, radius, height, journal, says, anyorder, places) VALUES
		(600, 1, 'talk', 'Magus Niska', 0, 0, 0, 0, 0, 0, 'Find Magus Niska.', '', 0, ''),
		(600, 2, 'reach', 'the Compendium', 0, 25400, 54, 15700, 6, 0, 'Search for the Compendium.', 'On the shelf: the Compendium.', 1,
			'[{"world":0,"x":25600,"z":15700,"radius":6}]'),
		(600, 3, 'reach', 'the Libellus', 0, 25800, 54, 15700, 6, 0, 'Search for the Libellus.', 'On the shelf: the Libellus.', 1, ''),
		(600, 4, 'reach', 'the Formulae', 0, 25900, 54, 15700, 6, 0, 'Search for the Formulae.', 'On the shelf: the Formulae.', 1,
			'[{"world":0,"x":25602,"z":15702,"radius":6}]'),
		(600, 5, 'give', 'Magus Niska', 0, 0, 0, 0, 0, 0, 'Bring the books to Magus Niska.', '', 0, '')`)
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.qe.SetCharacterQuest(f.sid, 600, QuestSetStep, 2); err != nil {
		t.Fatal(err)
	}
	f.msgs()
	return f
}

// line is the journal's one line.
func (f *questFixture) line() string {
	f.t.Helper()
	_, lines := f.journal()
	if len(lines) != 1 {
		f.t.Fatalf("the journal: %q", lines)
	}
	return lines[0]
}

// Any book first, at whichever of its bookcases; two that lie side by side are
// both found there, each with its words; the last one ends the search.
func TestBooksAreFoundInAnyOrderAtAnyOfTheirPlaces(t *testing.T) {
	f := booksFixture(t)
	if l := f.line(); l != "Magus Niska's Books: the Compendium, the Libellus, the Formulae" {
		t.Fatalf("the search begun: %q", l)
	}
	f.at(25700, 15700)
	f.qe.checkReach()
	if m := f.msgs(); len(m) != 0 {
		t.Fatalf("nothing lies here: %q", m)
	}
	// the library: the Compendium's other place and the Formulae's, 3 apart
	f.at(25601, 15701)
	f.qe.checkReach()
	m := strings.Join(f.msgs(), "\n")
	if !strings.Contains(m, "On the shelf: the Compendium.") || !strings.Contains(m, "On the shelf: the Formulae.") {
		t.Fatalf("both books of the library: %q", m)
	}
	if strings.Contains(m, "Libellus.") && strings.Contains(m, "On the shelf: the Libellus.") {
		t.Fatalf("the Libellus lies elsewhere: %q", m)
	}
	if s, _ := f.progress(600); s != 2 {
		t.Fatalf("one book left: step %d, want the group's first", s)
	}
	if l := f.line(); l != "Search for the Libellus." {
		t.Fatalf("one book left: %q", l)
	}
	// their own places hold nothing more
	f.at(25400, 15700)
	f.qe.checkReach()
	f.at(25900, 15700)
	f.qe.checkReach()
	if m := f.msgs(); len(m) != 0 {
		t.Fatalf("found again: %q", m)
	}
	f.at(25803, 15700)
	f.qe.checkReach()
	if m := strings.Join(f.msgs(), "\n"); !strings.Contains(m, "On the shelf: the Libellus.") {
		t.Fatalf("the last book: %q", m)
	}
	if s, _ := f.progress(600); s != 5 {
		t.Fatalf("all found: step %d, want 5", s)
	}
	f.qe.checkReach()
	if s, _ := f.progress(600); s != 5 {
		t.Fatalf("step %d after another look", s)
	}
}

// A step's own place does it too, and one who was on a later book before the
// steps were a group (the books before it found in order) has only the rest
// to find.
func TestBooksKeepARowFromBefore(t *testing.T) {
	f := booksFixture(t)
	if _, err := f.qe.SetCharacterQuest(f.sid, 600, QuestSetStep, 4); err != nil {
		t.Fatal(err)
	}
	f.msgs()
	if l := f.line(); l != "Search for the Formulae." {
		t.Fatalf("on the last book: %q", l)
	}
	f.at(25400, 15700)
	f.qe.checkReach()
	if m := f.msgs(); len(m) != 0 {
		t.Fatalf("a book found before: %q", m)
	}
	f.at(25900, 15700)
	f.qe.checkReach()
	if s, _ := f.progress(600); s != 5 {
		t.Fatalf("the last book: step %d, want 5", s)
	}
}

// The map marks the nearest places of each book not yet found.
func TestBooksAreMarkedAtTheirNearestPlaces(t *testing.T) {
	f := booksFixture(t)
	f.at(25650, 15700)
	at := func() (out []float32) {
		f.qe.SetMarkers(f.tw.s, f.tw.p, true)
		marks, _ := sentMarks(f.t, f.tw.s)
		f.qe.SetMarkers(f.tw.s, f.tw.p, false)
		for _, m := range marks {
			if m.kind == markStep {
				out = append(out, m.x)
			}
		}
		slices.Sort(out)
		return out
	}
	if got := at(); !slices.Equal(got, []float32{25400, 25600, 25602, 25800, 25900}) {
		t.Fatalf("the marks: %v", got)
	}
	f.at(25800, 15700)
	f.qe.checkReach()
	f.msgs()
	if got := at(); !slices.Equal(got, []float32{25400, 25600, 25602, 25900}) {
		t.Fatalf("the Libellus found: %v", got)
	}
}
