package handlers

import (
	"encoding/binary"
	"fmt"
	"log"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// librarian.go — the librarians and their lore books (Heirloom petition 3831: in-game books "to get the lore out to
// people who want to read more of Norrath's history"; the GM Jibrish, 2026-12-02: "a librarian npc that has a
// lorebook feature, but not to be added to game yet"). The books are rows (database/lorebooks.go); players write none.
//
// Who lends: an NPC named database.LibrarianName lends the books shelved under "" and its own name's; any other NPC
// lends the books shelved under its name, and is a librarian only while one is (so a GM makes a historian a librarian
// by shelving a book with it, and an NPC that only has "Librarian" in its name, a creature's, is left alone). A talk
// reaches it after the quests (a librarian's quest step or offer comes first) and before a talk tree or a town line.
//
// What a player sees:
//
//   - A PS2, and any client that did not answer OpcodeLoreBooks, reads in the game's own boxes: the shelf is a
//     question (0x0034) of the titles and "Nothing, thank you" ("More books" pages through a long shelf: a box holds
//     the session's dialogRoom answers); a book's page is its text in dialogue boxes (0x0046, at most questBoxChars
//     each), then a question of where it is ("<title>, page n of N") with Next page, Previous page, Back to the
//     shelf and Close the book. Only retail messages, as a talk tree's.
//   - A client that answered OpcodeLoreBooks with 1 is sent the shelf (OpcodeLoreBookData kind 1) in place of the
//     question and asks for each page itself (kind 2), so it can show the book in a window of its own.
//
// Every answer and every page asked is taken only while the librarian is alive and within libraryReach. Nothing is
// kept: a restart drops an open book (its box's answer then does nothing, as an old box's). The words are ours.

// libraryBoxMark marks a librarian's questions' ids (beside the talk trees' 0x69).
const libraryBoxMark = 0x6A000000

// libraryReach is how far from the librarian a player may stand and still turn a page.
const libraryReach = entity.InteractRange * 3

// The librarian's words (ours). A question shows questAskChars, an answer questAnswerChars.
const (
	libraryAsk      = "'Which book would you read?'"
	libraryBare     = "My shelves are bare just now. Come back another day."
	libraryGone     = "That book is no longer on my shelves."
	libraryAway     = "You are too far from the librarian."
	libraryMore     = "More books"
	libraryNothing  = "Nothing, thank you"
	libraryNext     = "Next page"
	libraryPrev     = "Previous page"
	libraryShelf    = "Back to the shelf"
	libraryClose    = "Close the book"
	libraryPageOf   = "%s, page %d of %d."
	libraryPageByOf = "%s, by %s, page %d of %d."
)

// What an answer does.
const (
	libActClose = iota
	libActShelf // shelf page n
	libActRead  // book, page n (0-based)
)

type libAct struct {
	kind, book, page int
}

// libAsk is a box a librarian asked, by the character's serverid.
type libAsk struct {
	box     uint32
	npc     entity.EntityID
	speaker string
	acts    []libAct
}

// libShelf is the shelf last sent to a window client: which librarian, and the books on it.
type libShelf struct {
	npc   entity.EntityID
	name  string
	books map[int]bool
}

// Librarian lends the lore books.
type Librarian struct {
	gw    *entity.World
	books func() ([]database.LoreBook, error)

	mu     sync.Mutex
	seq    uint32
	asked  map[uint32]libAsk
	shelfs map[uint32]libShelf
}

// NewLibrarian makes the librarians over the books' reader (database.LoreBooks).
func NewLibrarian(gw *entity.World, books func() ([]database.LoreBook, error)) *Librarian {
	return &Librarian{gw: gw, books: books, asked: map[uint32]libAsk{}, shelfs: map[uint32]libShelf{}}
}

// librarians is the server's (nil without a database): the world entry's offer goes out only with one.
var librarians struct {
	sync.RWMutex
	l *Librarian
}

// RegisterHandlers registers the window's opcodes.
func (l *Librarian) RegisterHandlers(r *Registry) {
	r.Register(protocol.OpcodeLoreBooks, l.HandleAnswer)
	r.Register(protocol.OpcodeLoreBookData, l.HandleAsk)
	librarians.Lock()
	librarians.l = l
	librarians.Unlock()
}

// SendLoreBooksOffer offers the session's client the books' window, on a server with books, where the
// quality-of-life additions are on for it. A PS2 ignores it.
func SendLoreBooksOffer(sess *session.Session) {
	librarians.RLock()
	l := librarians.l
	librarians.RUnlock()
	if l == nil || !QoLOnFor(sess) {
		return
	}
	queueReliable(sess, protocol.OpcodeLoreBooks, binary.LittleEndian.AppendUint32(
		binary.LittleEndian.AppendUint16(nil, uint16(protocol.OpcodeLoreBooks)), 1))
}

// HandleAnswer keeps the client's answer to the offer: a u32, 1 for the window.
func (l *Librarian) HandleAnswer(sess *session.Session, msg *protocol.Message) error {
	if d := msg.Data(); len(d) >= 4 {
		on := binary.LittleEndian.Uint32(d[:4]) == 1
		sess.SetLoreBooks(on)
		log.Printf("LoreBooks: %s shows the window: %v", sess.RemoteAddr(), on)
	}
	return nil
}

// shelfOf is the books npc lends, and whether it is a librarian at all.
func (l *Librarian) shelfOf(name string) ([]database.LoreBook, bool) {
	isDefault := strings.EqualFold(strings.TrimSpace(name), database.LibrarianName)
	if l == nil || l.books == nil {
		return nil, isDefault
	}
	all, err := l.books()
	if err != nil {
		log.Printf("Librarian: lore books: %v", err)
		return nil, isDefault
	}
	key := database.NPCClassKey(name)
	var out []database.LoreBook
	for _, b := range all {
		if (b.Shelf == "" && isDefault) || (b.Shelf != "" && b.Shelf == key) {
			out = append(out, b)
		}
	}
	return out, isDefault || len(out) > 0
}

// book is a book of npc's shelf by id.
func (l *Librarian) book(name string, id int) (database.LoreBook, bool) {
	shelf, _ := l.shelfOf(name)
	for _, b := range shelf {
		if b.ID == id {
			return b, true
		}
	}
	return database.LoreBook{}, false
}

// near reports p alive and within libraryReach of the librarian npc, in its world.
func (l *Librarian) near(p *entity.Player, npc entity.EntityID) bool {
	if l.gw == nil {
		return false
	}
	w, x, _, z, here := l.gw.NPCSpot(npc)
	pw, px, _, pz, dead, ok := l.gw.PlayerSpot(p)
	return here && ok && !dead && w == pw && (x-px)*(x-px)+(z-pz)*(z-pz) <= libraryReach*libraryReach
}

// librarySay is the librarian's line in a dialogue box, its name before it.
func librarySay(sess *session.Session, speaker, line string) {
	for _, part := range splitSay(speaker+": "+line, questBoxChars) {
		SendDialogueBox(sess, 0, part)
	}
}

// Talk is a talk to npc (objectID as the client knows it): its shelf when it is a librarian, else false.
func (l *Librarian) Talk(sess *session.Session, p *entity.Player, npc *entity.NPC, objectID uint32) bool {
	if l == nil || npc == nil || npc.Dead || p == nil {
		return false
	}
	shelf, ok := l.shelfOf(npc.Name)
	if !ok {
		return false
	}
	forgetDialogs(p)
	if len(shelf) == 0 {
		librarySay(sess, npc.Name, libraryBare)
		return true
	}
	if sess.LoreBooks() {
		l.sendShelf(sess, p, npc, objectID, shelf)
		return true
	}
	l.askShelf(sess, p, npc.ServerID, npc.Name, shelf, 0)
	return true
}

// shelfPerPage is how many titles a shelf's box holds: all but "Nothing" when they fit, else room for "More" too.
func shelfPerPage(room, books int) int {
	if books <= room-1 {
		return room - 1
	}
	return max(1, room-2)
}

// ask records a box of p's under the librarian's mark and returns its id.
func (l *Librarian) ask(p *entity.Player, npc entity.EntityID, speaker string, acts []libAct) uint32 {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seq++
	id := libraryBoxMark | (l.seq & 0xFFFFFF)
	l.asked[p.CharServerID] = libAsk{box: id, npc: npc, speaker: speaker, acts: acts}
	return id
}

// askShelf asks which book, page n of the shelf (wrapping).
func (l *Librarian) askShelf(sess *session.Session, p *entity.Player, npc entity.EntityID, speaker string, shelf []database.LoreBook, n int) {
	per := shelfPerPage(dialogRoom(sess), len(shelf))
	pages := (len(shelf) + per - 1) / per
	if n < 0 || n >= pages {
		n = 0
	}
	var labels []string
	var acts []libAct
	for _, b := range shelf[n*per : min(len(shelf), (n+1)*per)] {
		labels = append(labels, clipRunes(b.Title, questAnswerChars))
		acts = append(acts, libAct{kind: libActRead, book: b.ID})
	}
	if pages > 1 {
		labels = append(labels, libraryMore)
		acts = append(acts, libAct{kind: libActShelf, page: (n + 1) % pages})
	}
	labels = append(labels, libraryNothing)
	acts = append(acts, libAct{kind: libActClose})
	id := l.ask(p, npc, speaker, acts)
	SendQuestPopupMulti(sess, id, clipRunes(speaker+": "+libraryAsk, questAskChars), labels)
}

// readPage says page n of b in boxes and asks where to go next.
func (l *Librarian) readPage(sess *session.Session, p *entity.Player, npc entity.EntityID, speaker string, b database.LoreBook, n int) {
	if n < 0 || n >= len(b.Pages) {
		n = 0
	}
	for _, part := range splitSay(b.Pages[n], questBoxChars) {
		SendDialogueBox(sess, 0, part)
	}
	var labels []string
	var acts []libAct
	if n+1 < len(b.Pages) {
		labels, acts = append(labels, libraryNext), append(acts, libAct{kind: libActRead, book: b.ID, page: n + 1})
	}
	if n > 0 {
		labels, acts = append(labels, libraryPrev), append(acts, libAct{kind: libActRead, book: b.ID, page: n - 1})
	}
	labels, acts = append(labels, libraryShelf), append(acts, libAct{kind: libActShelf})
	labels, acts = append(labels, libraryClose), append(acts, libAct{kind: libActClose})
	where := fmt.Sprintf(libraryPageOf, b.Title, n+1, len(b.Pages))
	if b.Author != "" {
		where = fmt.Sprintf(libraryPageByOf, b.Title, b.Author, n+1, len(b.Pages))
	}
	id := l.ask(p, npc, speaker, acts)
	SendQuestPopupMulti(sess, id, clipRunes(where, questAskChars), labels)
}

// Answer is HandleDialogueOption's question for a librarian's box. It reports whether the box was one (an old one,
// or a close, does nothing).
func (l *Librarian) Answer(sess *session.Session, p *entity.Player, box uint32, option byte) bool {
	if box&0xFF000000 != libraryBoxMark {
		return false
	}
	if l == nil || p == nil {
		return true
	}
	l.mu.Lock()
	asked, ok := l.asked[p.CharServerID]
	if ok && asked.box == box {
		delete(l.asked, p.CharServerID)
	}
	l.mu.Unlock()
	if !ok || asked.box != box || int(option) >= len(asked.acts) {
		return true
	}
	act := asked.acts[option]
	if act.kind == libActClose {
		return true
	}
	if !l.near(p, asked.npc) {
		SendErrorMessage(sess, libraryAway)
		return true
	}
	switch act.kind {
	case libActShelf:
		shelf, _ := l.shelfOf(asked.speaker)
		if len(shelf) == 0 {
			librarySay(sess, asked.speaker, libraryBare)
			return true
		}
		l.askShelf(sess, p, asked.npc, asked.speaker, shelf, act.page)
	case libActRead:
		b, ok := l.book(asked.speaker, act.book)
		if !ok {
			librarySay(sess, asked.speaker, libraryGone)
			return true
		}
		l.readPage(sess, p, asked.npc, asked.speaker, b, act.page)
	}
	return true
}

// --- the window ---

// loreText appends s as a u16 byte count and UTF-8, at most n bytes, cut on a rune.
func loreText(b []byte, s string, n int) []byte {
	if len(s) > n {
		cut := n
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut]
	}
	b = binary.LittleEndian.AppendUint16(b, uint16(len(s)))
	return append(b, s...)
}

// loreBookPageBytes bounds a page's text in kind 2, so the message is one fragment (session.MaxFragmentSize).
const loreBookPageBytes = 1100

// buildLoreShelf is OpcodeLoreBookData kind 1.
func buildLoreShelf(objectID uint32, speaker string, shelf []database.LoreBook) []byte {
	b := binary.LittleEndian.AppendUint16(nil, uint16(protocol.OpcodeLoreBookData))
	b = append(b, 1, 1)
	b = binary.LittleEndian.AppendUint32(b, objectID)
	b = loreText(b, speaker, 64)
	b = binary.LittleEndian.AppendUint16(b, uint16(len(shelf)))
	for _, bk := range shelf {
		b = binary.LittleEndian.AppendUint32(b, uint32(bk.ID))
		b = loreText(b, bk.Title, 4*database.LoreTitleChars)
		b = loreText(b, bk.Author, 4*database.LoreAuthorChars)
		b = binary.LittleEndian.AppendUint16(b, uint16(len(bk.Pages)))
	}
	return b
}

// buildLorePage is OpcodeLoreBookData kind 2: page n (0-based) of bk.
func buildLorePage(bk database.LoreBook, n int) []byte {
	b := binary.LittleEndian.AppendUint16(nil, uint16(protocol.OpcodeLoreBookData))
	b = append(b, 1, 2)
	b = binary.LittleEndian.AppendUint32(b, uint32(bk.ID))
	b = binary.LittleEndian.AppendUint16(b, uint16(n))
	b = binary.LittleEndian.AppendUint16(b, uint16(len(bk.Pages)))
	return loreText(b, bk.Pages[n], loreBookPageBytes)
}

// sendShelf sends a window client the shelf, and remembers it for its asks.
func (l *Librarian) sendShelf(sess *session.Session, p *entity.Player, npc *entity.NPC, objectID uint32, shelf []database.LoreBook) {
	ids := map[int]bool{}
	for _, b := range shelf {
		ids[b.ID] = true
	}
	l.mu.Lock()
	l.shelfs[p.CharServerID] = libShelf{npc: npc.ServerID, name: npc.Name, books: ids}
	l.mu.Unlock()
	queueReliable(sess, protocol.OpcodeLoreBookData, buildLoreShelf(objectID, npc.Name, shelf))
}

// HandleAsk is a window client's OpcodeLoreBookData: a u8 1, a u32 book and a u16 page (0-based), off the shelf
// last sent it, answered while its librarian is in reach.
func (l *Librarian) HandleAsk(sess *session.Session, msg *protocol.Message) error {
	d := msg.Data()
	if len(d) < 7 || d[0] != 1 || l.gw == nil {
		return nil
	}
	p := l.gw.SessionPlayer(sess)
	if p == nil {
		return nil
	}
	id, page := int(binary.LittleEndian.Uint32(d[1:5])), int(binary.LittleEndian.Uint16(d[5:7]))
	l.mu.Lock()
	shelf, ok := l.shelfs[p.CharServerID]
	l.mu.Unlock()
	if !ok || !shelf.books[id] {
		return nil
	}
	if !l.near(p, shelf.npc) {
		SendErrorMessage(sess, libraryAway)
		return nil
	}
	bk, ok := l.book(shelf.name, id)
	if !ok || page >= len(bk.Pages) {
		SendErrorMessage(sess, libraryGone)
		return nil
	}
	queueReliable(sess, protocol.OpcodeLoreBookData, buildLorePage(bk, page))
	return nil
}
