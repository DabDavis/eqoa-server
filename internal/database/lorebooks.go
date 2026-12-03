package database

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// lorebooks.go — the librarians' lore books (Heirloom petition 3831: in-game books "to get the lore out to people
// who want to read more of Norrath's history"; the GM Jibrish, 2026-12-02: "a librarian npc that has a lorebook
// feature, but not to be added to game yet"). A book is a row of lorebooks and its pages rows of lorebookpages, so
// a GM edits them as any other table; handlers/librarian.go lends them:
//   - lorebooks: id, title (an answer of a question box: LoreTitleChars), author ("" none), shelf (the NPC whose
//     shelf it is, by its name as npcclass keys it; "" every librarian's: an NPC named LibrarianName), sort (the
//     shelf's order, then the title), enabled (0 hides it), source and note (where its words are from).
//   - lorebookpages: book, page (1, 2, ...: the order; gaps are fine), text (at most LorePageChars).
//
// Players write no books. Read at most loreBooksFor old, as npctalk is; a GM's edit at once (InvalidateLoreBooks).
const loreBooksSchema = `
CREATE TABLE IF NOT EXISTS lorebooks (
	id      INTEGER PRIMARY KEY,
	title   TEXT NOT NULL,
	author  TEXT NOT NULL DEFAULT '',
	shelf   TEXT NOT NULL DEFAULT '',
	sort    INTEGER NOT NULL DEFAULT 0,
	enabled INTEGER NOT NULL DEFAULT 1,
	source  TEXT NOT NULL DEFAULT 'gm',
	note    TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS lorebookpages (
	book INTEGER NOT NULL,
	page INTEGER NOT NULL,
	text TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (book, page)
);`

func (db *SQLiteDB) ensureLoreBooks() error {
	if _, err := db.Exec(loreBooksSchema); err != nil {
		return fmt.Errorf("lorebooks: %w", err)
	}
	return nil
}

// LibrarianName is the name of the NPC who lends every book shelved under "" (handlers/librarian.go). Any other NPC
// lends the books shelved under its own name, and is a librarian only while it has one.
const LibrarianName = "Librarian"

// The bounds of a book's words: a title is an answer of CLIENT's question box (63 characters), an author goes after
// "by " on the page's question (127 in all), and a page is a few dialogue boxes, as a sign's (SignTextMax).
const (
	LoreTitleChars  = 63
	LoreAuthorChars = 40
	LorePageChars   = SignTextMax
)

// LoreBook is an enabled book with at least one page.
type LoreBook struct {
	ID     int
	Title  string
	Author string
	Shelf  string // the NPC name's key (NPCClassKey); "" every librarian's
	Sort   int
	Pages  []string // in the page column's order, empty pages left out
}

// LoreBookProblems is what is wrong with a book's row: no title, a title or author too long, a | anywhere (a run of
// them kills a PS2's TextBox) or a % (CLIENT's text expander).
func LoreBookProblems(title, author string) []string {
	var out []string
	switch n := utf8.RuneCountInString(strings.TrimSpace(title)); {
	case n == 0:
		out = append(out, "the book has no title")
	case n > LoreTitleChars:
		out = append(out, fmt.Sprintf("the title is %d characters, %d at most", n, LoreTitleChars))
	}
	if n := utf8.RuneCountInString(strings.TrimSpace(author)); n > LoreAuthorChars {
		out = append(out, fmt.Sprintf("the author is %d characters, %d at most", n, LoreAuthorChars))
	}
	out = append(out, loreCharProblems("the title", title)...)
	return append(out, loreCharProblems("the author", author)...)
}

// LorePageProblems is what is wrong with a page: too long, or a | or a %.
func LorePageProblems(text string) []string {
	var out []string
	if n := utf8.RuneCountInString(strings.TrimSpace(text)); n > LorePageChars {
		out = append(out, fmt.Sprintf("the page is %d characters, %d at most", n, LorePageChars))
	}
	return append(out, loreCharProblems("the page", text)...)
}

func loreCharProblems(what, s string) []string {
	var out []string
	if strings.Contains(s, "|") {
		out = append(out, what+" holds a | (a run of them kills a PS2)")
	}
	if strings.Contains(s, "%") {
		out = append(out, what+" holds a % (the game reads it as a code)")
	}
	return out
}

// loreBooksFor is how long a read of the books is kept.
const loreBooksFor = 30 * time.Second

var loreBooksCache struct {
	sync.Mutex
	books []LoreBook
	at    time.Time
	db    *SQLiteDB
}

// InvalidateLoreBooks makes the next LoreBooks read the tables again.
func InvalidateLoreBooks() {
	loreBooksCache.Lock()
	loreBooksCache.at = time.Time{}
	loreBooksCache.Unlock()
}

// LoreBooks is every enabled book with a page, in the shelves' order (sort, then title, then id), read at most every
// loreBooksFor. A book or page with a problem (LoreBookProblems, LorePageProblems) is left out, so a bad edit hides
// itself instead of reaching a PS2. Never call it holding the World's lock or another query's rows: it may query
// (the database has one connection).
func (db *SQLiteDB) LoreBooks() ([]LoreBook, error) {
	loreBooksCache.Lock()
	defer loreBooksCache.Unlock()
	if loreBooksCache.db == db && time.Since(loreBooksCache.at) < loreBooksFor {
		return loreBooksCache.books, nil
	}
	books, err := db.readLoreBooks()
	if err != nil {
		return nil, err
	}
	loreBooksCache.books, loreBooksCache.at, loreBooksCache.db = books, time.Now(), db
	return books, nil
}

func (db *SQLiteDB) readLoreBooks() ([]LoreBook, error) {
	// the books first, their rows closed, then the pages: one connection
	byID := map[int]*LoreBook{}
	var order []int
	rows, err := db.Query(`SELECT id, title, author, shelf, sort FROM lorebooks WHERE enabled != 0`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var b LoreBook
		if err := rows.Scan(&b.ID, &b.Title, &b.Author, &b.Shelf, &b.Sort); err != nil {
			rows.Close()
			return nil, err
		}
		b.Title, b.Author = strings.TrimSpace(b.Title), strings.TrimSpace(b.Author)
		if len(LoreBookProblems(b.Title, b.Author)) > 0 {
			continue
		}
		if b.Shelf = strings.TrimSpace(b.Shelf); b.Shelf != "" {
			b.Shelf = NPCClassKey(b.Shelf)
		}
		byID[b.ID] = &b
		order = append(order, b.ID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	pages, err := db.Query(`SELECT book, text FROM lorebookpages ORDER BY book, page`)
	if err != nil {
		return nil, err
	}
	for pages.Next() {
		var id int
		var text string
		if err := pages.Scan(&id, &text); err != nil {
			pages.Close()
			return nil, err
		}
		b := byID[id]
		if text = strings.TrimSpace(text); b == nil || text == "" || len(LorePageProblems(text)) > 0 {
			continue
		}
		b.Pages = append(b.Pages, text)
	}
	if err := pages.Err(); err != nil {
		pages.Close()
		return nil, err
	}
	pages.Close()
	var out []LoreBook
	for _, id := range order {
		if b := byID[id]; len(b.Pages) > 0 {
			out = append(out, *b)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Sort != b.Sort {
			return a.Sort < b.Sort
		}
		if a.Title != b.Title {
			return a.Title < b.Title
		}
		return a.ID < b.ID
	})
	return out, nil
}
