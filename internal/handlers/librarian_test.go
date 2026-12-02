package handlers

import (
	"encoding/binary"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
)

// libPopup is a 0x0034 read back: its id, question and answers.
type libPopup struct {
	id       uint32
	question string
	answers  []string
}

// readWideAt reads a u32 count and that many UTF-16 units at b[i:], and where it ends.
func readWideAt(b []byte, i int) (string, int) {
	n := int(binary.LittleEndian.Uint32(b[i:]))
	return wideText(b[i:]), i + 4 + 2*n
}

// libraryTook is what was queued for the talker, taken: its dialogue boxes' texts, its question boxes, its window
// messages (0x7EA9) and its red lines, in order of kind.
func libraryTook(tw *talkWorld) (boxes []string, pops []libPopup, window [][]byte, errs int, ops []protocol.GameOpcode) {
	for _, m := range tw.s.Queue().GetPending() {
		d := m.Data()
		if len(d) < 2 {
			continue
		}
		op := protocol.GameOpcode(binary.LittleEndian.Uint16(d))
		ops = append(ops, op)
		switch op {
		case protocol.OpcodeDialogueBox:
			boxes = append(boxes, wideText(d[6:]))
		case protocol.OpcodeQuestPopupMulti:
			p := libPopup{id: binary.LittleEndian.Uint32(d[2:])}
			i := 6
			p.question, i = readWideAt(d, i)
			n := int(d[i])
			i++
			for range n {
				var a string
				a, i = readWideAt(d, i)
				p.answers = append(p.answers, a)
			}
			pops = append(pops, p)
		case protocol.OpcodeLoreBookData:
			window = append(window, d[2:])
		case protocol.OpcodeErrorMessage:
			errs++
		}
	}
	return
}

var sampleShelf = []database.LoreBook{
	{ID: 1, Title: "Kings' Rest", Author: "the scribes", Pages: []string{"Page one of the kings.", "Page two of the kings."}},
	{ID: 2, Title: "Blood of the Bear", Pages: []string{"Bear one.", "Bear two.", "Bear three."}},
	{ID: 3, Title: "The Three Tiers", Shelf: "grand historian kortha", Pages: []string{"Tiers."}},
}

func newLibraryWorld(t *testing.T, books []database.LoreBook) *talkWorld {
	tw := newTalkWorld(t, 25403, 15725)
	tw.p.HP, tw.p.MaxHP = 100, 100 // alive: a dead player turns no page
	tw.h.library = NewLibrarian(tw.w, func() ([]database.LoreBook, error) { return books, nil })
	return tw
}

// A PS2 talks to the Librarian and reads a book through, in the game's own boxes only: the shelf is a question of
// the common shelf's titles and Nothing; a book's page is its text in a dialogue box, then where it is with Next,
// Previous, Back to the shelf and Close; the last page has no Next. Back to the shelf asks again; Close ends it, and
// its box answered again does nothing.
func TestAPS2ReadsABookInBoxes(t *testing.T) {
	tw := newLibraryWorld(t, sampleShelf)
	lib := tw.add(1, &entity.NPC{ServerID: 801, Name: "Librarian", SpawnX: 25404, SpawnY: 54, SpawnZ: 15726})
	tw.talk(lib)
	boxes, pops, window, _, ops := libraryTook(tw)
	for _, op := range ops {
		if op != protocol.OpcodeQuestPopupMulti {
			t.Errorf("the talk sent %v: a PS2 gets only the question", op)
		}
	}
	if len(boxes) != 0 || len(window) != 0 || len(pops) != 1 {
		t.Fatalf("the talk: boxes %q, popups %v, window %d", boxes, pops, len(window))
	}
	if want := []string{"Kings' Rest", "Blood of the Bear", "Nothing, thank you"}; !reflect.DeepEqual(pops[0].answers, want) ||
		pops[0].question != "Librarian: 'Which book would you read?'" {
		t.Fatalf("the shelf: %q %q", pops[0].question, pops[0].answers)
	}
	shelf := pops[0].id
	if shelf&0xFF000000 != libraryBoxMark {
		t.Errorf("the shelf's id %#x is not under the librarian's mark", shelf)
	}

	tw.pick(shelf, 1) // Blood of the Bear
	boxes, pops, _, _, _ = libraryTook(tw)
	if len(boxes) != 1 || boxes[0] != "Bear one." || len(pops) != 1 || pops[0].question != "Blood of the Bear, page 1 of 3." ||
		!reflect.DeepEqual(pops[0].answers, []string{"Next page", "Back to the shelf", "Close the book"}) {
		t.Fatalf("page 1: %q %+v", boxes, pops)
	}
	tw.pick(pops[0].id, 0) // Next
	boxes, pops, _, _, _ = libraryTook(tw)
	if len(boxes) != 1 || boxes[0] != "Bear two." ||
		!reflect.DeepEqual(pops[0].answers, []string{"Next page", "Previous page", "Back to the shelf", "Close the book"}) {
		t.Fatalf("page 2: %q %+v", boxes, pops)
	}
	tw.pick(pops[0].id, 0) // Next
	boxes, pops, _, _, _ = libraryTook(tw)
	if len(boxes) != 1 || boxes[0] != "Bear three." || pops[0].question != "Blood of the Bear, page 3 of 3." ||
		!reflect.DeepEqual(pops[0].answers, []string{"Previous page", "Back to the shelf", "Close the book"}) {
		t.Fatalf("page 3: %q %+v", boxes, pops)
	}
	tw.pick(pops[0].id, 1) // Back to the shelf
	_, pops, _, _, _ = libraryTook(tw)
	if len(pops) != 1 || len(pops[0].answers) != 3 {
		t.Fatalf("back to the shelf: %+v", pops)
	}
	tw.pick(pops[0].id, 0) // Kings' Rest: its author on the question
	_, pops, _, _, _ = libraryTook(tw)
	if len(pops) != 1 || pops[0].question != "Kings' Rest, by the scribes, page 1 of 2." {
		t.Fatalf("Kings' Rest: %+v", pops)
	}
	closeBox := pops[0].id
	tw.pick(closeBox, 2) // Close
	if _, _, _, _, ops := libraryTook(tw); len(ops) != 0 {
		t.Errorf("Close sent %v", ops)
	}
	tw.pick(closeBox, 0)
	if _, _, _, _, ops := libraryTook(tw); len(ops) != 0 {
		t.Errorf("an old box's answer sent %v", ops)
	}
}

// Who lends what: an NPC with a book shelved under its name lends those alone; one with "Librarian" in its name and
// no book of its own is no librarian (the Rathe's Jal Raeth Librarian, a creature, stays as it was); the Librarian
// with an empty shelf says so.
func TestWhoLendsWhichBooks(t *testing.T) {
	tw := newLibraryWorld(t, sampleShelf)
	kortha := tw.add(1, &entity.NPC{ServerID: 802, Name: "Grand Historian Kortha", SpawnX: 25404, SpawnY: 54, SpawnZ: 15726})
	tw.talk(kortha)
	if _, pops, _, _, _ := libraryTook(tw); len(pops) != 1 ||
		!reflect.DeepEqual(pops[0].answers, []string{"The Three Tiers", "Nothing, thank you"}) {
		t.Errorf("Kortha's shelf: %+v", pops)
	}
	jal := tw.add(2, &entity.NPC{ServerID: 803, Name: "Jal Raeth Librarian", SpawnX: 25404, SpawnY: 54, SpawnZ: 15726})
	tw.talk(jal)
	if _, _, _, _, ops := libraryTook(tw); len(ops) != 0 {
		t.Errorf("Jal Raeth Librarian answered %v", ops)
	}
	bare := newLibraryWorld(t, nil)
	lib := bare.add(1, &entity.NPC{ServerID: 801, Name: "Librarian", SpawnX: 25404, SpawnY: 54, SpawnZ: 15726})
	bare.talk(lib)
	if boxes, pops, _, _, _ := libraryTook(bare); len(pops) != 0 || len(boxes) != 1 || !strings.Contains(boxes[0], "bare") {
		t.Errorf("an empty shelf: %q %+v", boxes, pops)
	}
	// no librarian at all (no database): the Librarian is any other NPC
	none := newTalkWorld(t, 25403, 15725)
	lib = none.add(1, &entity.NPC{ServerID: 801, Name: "Librarian", SpawnX: 25404, SpawnY: 54, SpawnZ: 15726})
	none.talk(lib)
	if _, pops, _, _, _ := libraryTook(none); len(pops) != 0 {
		t.Errorf("with no books' reader the Librarian asked %+v", pops)
	}
}

// A shelf longer than a box: each box holds four titles, More books and Nothing (six in all, a PS2's), More books
// goes on and comes round to the first again; every book is offered once.
func TestALongShelfPages(t *testing.T) {
	var books []database.LoreBook
	for i := 1; i <= 9; i++ {
		books = append(books, database.LoreBook{ID: i, Title: fmt.Sprintf("Book %d", i), Pages: []string{"x"}})
	}
	tw := newLibraryWorld(t, books)
	lib := tw.add(1, &entity.NPC{ServerID: 801, Name: "Librarian", SpawnX: 25404, SpawnY: 54, SpawnZ: 15726})
	tw.talk(lib)
	seen := map[string]bool{}
	for page := range 4 {
		_, pops, _, _, _ := libraryTook(tw)
		if len(pops) != 1 {
			t.Fatalf("shelf page %d: %+v", page, pops)
		}
		a := pops[0].answers
		if len(a) > maxDialogOptions || a[len(a)-1] != "Nothing, thank you" || a[len(a)-2] != "More books" {
			t.Fatalf("shelf page %d: %q", page, a)
		}
		if page == 3 {
			if a[0] != "Book 1" {
				t.Errorf("More books after the last page: %q, want the first again", a)
			}
			break
		}
		for _, t := range a[:len(a)-2] {
			seen[t] = true
		}
		tw.pick(pops[0].id, byte(len(a)-2))
	}
	if len(seen) != 9 {
		t.Errorf("titles offered: %d, want 9", len(seen))
	}
}

// A page is turned only near the librarian: walked off, the answer is a red line and nothing else.
func TestAPageNeedsTheLibrarianNear(t *testing.T) {
	tw := newLibraryWorld(t, sampleShelf)
	lib := tw.add(1, &entity.NPC{ServerID: 801, Name: "Librarian", SpawnX: 25404, SpawnY: 54, SpawnZ: 15726})
	tw.talk(lib)
	_, pops, _, _, _ := libraryTook(tw)
	tw.p.X += 10 * entity.InteractRange
	tw.pick(pops[0].id, 0)
	boxes, pops, _, errs, _ := libraryTook(tw)
	if errs != 1 || len(boxes) != 0 || len(pops) != 0 {
		t.Errorf("walked off: %d red lines, boxes %q, popups %+v", errs, boxes, pops)
	}
}

// A client that answered the offer with 1 gets the shelf as 0x7EA9 kind 1 and no box, and each page it asks for as
// kind 2; a book off its shelf, a page past the last or a walk off answers no page.
func TestAWindowClientGetsTheShelfAndPages(t *testing.T) {
	tw := newLibraryWorld(t, sampleShelf)
	ans := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeLoreBooks)
	ans.SetData([]byte{1, 0, 0, 0})
	if err := tw.h.library.HandleAnswer(tw.s, ans); err != nil || !tw.s.LoreBooks() {
		t.Fatalf("the answer was not kept: %v", err)
	}
	lib := tw.add(1, &entity.NPC{ServerID: 801, Name: "Librarian", SpawnX: 25404, SpawnY: 54, SpawnZ: 15726})
	tw.talk(lib)
	_, pops, window, _, _ := libraryTook(tw)
	if len(pops) != 0 || len(window) != 1 {
		t.Fatalf("the talk: popups %+v, window %d", pops, len(window))
	}
	want := []byte{1, 1}
	want = binary.LittleEndian.AppendUint32(want, lib)
	want = loreText(want, "Librarian", 64)
	want = binary.LittleEndian.AppendUint16(want, 2)
	for _, b := range sampleShelf[:2] {
		want = binary.LittleEndian.AppendUint32(want, uint32(b.ID))
		want = loreText(want, b.Title, 999)
		want = loreText(want, b.Author, 999)
		want = binary.LittleEndian.AppendUint16(want, uint16(len(b.Pages)))
	}
	if !reflect.DeepEqual(window[0], want) {
		t.Errorf("the shelf:\n got %v\nwant %v", window[0], want)
	}
	ask := func(book uint32, page uint16) ([][]byte, int) {
		b := binary.LittleEndian.AppendUint32([]byte{1}, book)
		m := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeLoreBookData)
		m.SetData(binary.LittleEndian.AppendUint16(b, page))
		if err := tw.h.library.HandleAsk(tw.s, m); err != nil {
			t.Fatal(err)
		}
		_, _, w, errs, _ := libraryTook(tw)
		return w, errs
	}
	w, _ := ask(2, 1)
	page := binary.LittleEndian.AppendUint32([]byte{1, 2}, 2)
	page = binary.LittleEndian.AppendUint16(page, 1)
	page = binary.LittleEndian.AppendUint16(page, 3)
	page = loreText(page, "Bear two.", 9999)
	if len(w) != 1 || !reflect.DeepEqual(w[0], page) {
		t.Errorf("page 2 of the bear: %v, want %v", w, page)
	}
	if w, _ := ask(3, 0); len(w) != 0 {
		t.Errorf("Kortha's book off the Librarian's shelf: %v", w)
	}
	if w, errs := ask(2, 3); len(w) != 0 || errs != 1 {
		t.Errorf("a page past the last: %v, %d red lines", w, errs)
	}
	tw.p.X += 10 * entity.InteractRange
	if w, errs := ask(2, 0); len(w) != 0 || errs != 1 {
		t.Errorf("walked off: %v, %d red lines", w, errs)
	}
}

// A page's text is cut to whole runes within its bound.
func TestLoreTextCutsOnARune(t *testing.T) {
	b := loreText(nil, "aé", 2) // é is two bytes: only "a" fits
	if n := binary.LittleEndian.Uint16(b); n != 1 || string(b[2:]) != "a" {
		t.Errorf("cut: %v", b)
	}
}
