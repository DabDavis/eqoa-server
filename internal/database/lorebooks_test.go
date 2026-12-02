package database

import (
	"os"
	"strings"
	"testing"
)

func newLoreDB(t *testing.T) *SQLiteDB {
	t.Helper()
	db, err := NewSQLite(t.TempDir() + "/lore.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(); InvalidateLoreBooks() })
	InvalidateLoreBooks()
	return db
}

// The sample books (sql/lorebooks_sample.sql) load on a new database and read whole: Kings' Rest of two pages and
// Blood of the Bear of three, on the common shelf, every page within what a PS2 shows. Run twice, they are the same.
func TestSampleLoreBooksRead(t *testing.T) {
	db := newLoreDB(t)
	src, err := os.ReadFile("../../sql/lorebooks_sample.sql")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := db.Exec(string(src)); err != nil {
			t.Fatal(err)
		}
	}
	InvalidateLoreBooks()
	books, err := db.LoreBooks()
	if err != nil {
		t.Fatal(err)
	}
	if len(books) != 2 || books[0].Title != "Kings' Rest" || len(books[0].Pages) != 2 ||
		books[1].Title != "Blood of the Bear" || len(books[1].Pages) != 3 {
		t.Fatalf("the sample shelf: %+v", books)
	}
	for _, b := range books {
		if b.Shelf != "" || len(LoreBookProblems(b.Title, b.Author)) > 0 {
			t.Errorf("%q: shelf %q, problems %v", b.Title, b.Shelf, LoreBookProblems(b.Title, b.Author))
		}
		for i, p := range b.Pages {
			if pr := LorePageProblems(p); len(pr) > 0 {
				t.Errorf("%q page %d: %v", b.Title, i+1, pr)
			}
		}
	}
	if !strings.HasPrefix(books[0].Pages[0], "Kings' Rest, from the old dragons' tales") {
		t.Errorf("Kings' Rest's first page: %.60q", books[0].Pages[0])
	}
}

// What a PS2 cannot show never reaches it: a hidden book, a book with a | in its title, a page too long or with a %,
// a book of no page are left out; the rest keep their order (sort, then title); a shelf is read as its NPC's key. A
// row written after a read waits for InvalidateLoreBooks (the control), then is seen.
func TestLoreBooksLeaveOutWhatAPS2CannotShow(t *testing.T) {
	db := newLoreDB(t)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO lorebooks (id, title, author, shelf, sort, enabled) VALUES
		(1, 'Zeta', '', '', 0, 1), (2, 'Alpha', 'a scribe', 'Grand Historian Kortha', 0, 1), (3, 'Hidden', '', '', 0, 0),
		(4, 'Bad | title', '', '', 0, 1), (5, 'No pages', '', '', 0, 1), (6, 'First', '', '', -1, 1)`)
	exec(`INSERT INTO lorebookpages (book, page, text) VALUES
		(1, 2, 'Zeta two.'), (1, 1, 'Zeta one.'), (1, 3, ?), (1, 4, 'Ten % off'),
		(2, 1, 'Alpha.'), (3, 1, 'Hidden.'), (4, 1, 'Bad.'), (5, 1, '   '), (6, 1, 'First.')`,
		strings.Repeat("x", LorePageChars+1))
	books, err := db.LoreBooks()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, b := range books {
		got = append(got, b.Title+":"+strings.Join(b.Pages, "/")+":"+b.Shelf)
	}
	want := "First:First.: Alpha:Alpha.:grand historian kortha Zeta:Zeta one./Zeta two.:"
	if strings.Join(got, " ") != want {
		t.Errorf("books %q, want %q", strings.Join(got, " "), want)
	}
	exec(`UPDATE lorebooks SET enabled = 1 WHERE id = 3`)
	if books, _ := db.LoreBooks(); len(books) != 3 {
		t.Errorf("the control: an edit is seen before the cache runs out: %d books", len(books))
	}
	InvalidateLoreBooks()
	if books, _ := db.LoreBooks(); len(books) != 4 {
		t.Errorf("after InvalidateLoreBooks: %d books, want 4", len(books))
	}
}

func TestLoreBookProblems(t *testing.T) {
	for _, c := range []struct {
		title, author string
		ok            bool
	}{
		{"Kings' Rest", "", true},
		{strings.Repeat("t", LoreTitleChars), strings.Repeat("a", LoreAuthorChars), true},
		{"", "", false},
		{strings.Repeat("t", LoreTitleChars+1), "", false},
		{"Fine", strings.Repeat("a", LoreAuthorChars+1), false},
		{"50% off", "", false},
		{"Fine", "a|b", false},
	} {
		if p := LoreBookProblems(c.title, c.author); (len(p) == 0) != c.ok {
			t.Errorf("%q by %q: %v, want ok %v", c.title, c.author, p, c.ok)
		}
	}
}
