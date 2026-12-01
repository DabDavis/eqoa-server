package handlers

import (
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
	"github.com/eqoa/server/internal/shardpost"
)

// memoryboard.go — the Board of Memories, "Find old friends" (the GM Jibrish, 2026-11-29): a board by Freeport's
// well where a player registers who it was on a server before this one, and finds and writes to the others, "without
// knowing who they are on live/sandbox, unless they respond to the mail or choose to display it".
//
// Any NPC named MemoryBoardName is the board (tools/memoryboard_20261129.py stands one on each shard, under the title
// "Find old friends"). A talk to it asks, in a box every client shows:
//
//   - Find old friends: everyone registered. A client with the window (OpcodeMemoryBoard) is sent the list whole and
//     filters and sorts it itself, by name, guild, server or any of them together; every other client has the same
//     in boxes. A row's name opens its details and "Mail them".
//   - Register a character: its server (the game's own, or another's name), its name and, if it had one, its guild;
//     then whether to show the character here. A client with the form fills in all three at once, an alt's too (the
//     GM Jibrish, 2026-11-30: "It should ask me to fill out a server, character name, optional guild name"); every
//     other client is asked for them in turn. My characters: an alt added to one, the guild changed, the character
//     here shown or hidden, the row taken off.
//
// What is typed outside the form (a name, another server's, a guild, a box client's letter) is the player's next chat
// line in any mode, say, group, shout or guild, which no one else hears or is logged, as a Summoning Portal's name
// (summonportal.go). It is asked for in a box as well as in the chat, where a line alone goes unseen: choosing to
// register seemed to do nothing.
//
// Live's builds leave the mercenaries' code out: nothing here may use it.
//
// Who a player is here:
//
//   - Nothing sent to a client ties a row to its account but the rows' own main and alts, and the character the
//     player chose to show ("" until it does, and again when the account no longer has it).
//   - A letter names the row by its id alone, never a character: the mail's To keeps letters only, so an address
//     there would be read as the character here that has the old name. The server writes it to every character of
//     the row's account, once each (MailHandler.deliverToAccount), and each copy is for its own character alone.
//   - The sender is told it went or it did not, the same words whatever the reason, never how many had it. What it
//     may send (memoryLettersRow, memoryLettersDay) is counted by the sender and the row, never by whom the row
//     belongs to: two rows of one account must not be told apart from two players'.
//
// Two or more accounts may claim one character (the GM Jibrish, 2026-11-29: "if multiple players claim to be a
// character on a server, let them, and distinguish that 2 or more accounts have so be wary"): each keeps its row,
// and every one of them says how many accounts claim it. A name and a server are one another's in any case, spacing
// and punctuation.
//
// Names, servers' and guilds' too, are held to the strictest name filter, a new character's (profanity_names.go), in the
// form and typed alike (the GM Jibrish, 2026-11-30: "make sure the strict word filter is on for the registrations on
// the board"). One spelled over several words is refused too (memoryRefusedWords).
//
// Both servers show one board, and a letter goes to the account's characters on both (memoryshare.go). A Hardcore
// character registers and reads; it has no mail (mail.go).

// The board's name, and the line over it (npctitle's, and the window's title).
const (
	MemoryBoardName  = "Board of Memories"
	MemoryBoardTitle = "Find old friends"
)

// MemoryServers are the game's own servers as it spelled them, in the order the board lists them.
var MemoryServers = []string{
	"Castle Lightwolf", "Marr's Fist", "Proudpine Outpost", "Diren Hold", "Ferran's Hope", "Hodstock", "Hagley (Test)",
}

// memoryServerAs are other spellings of them, by memoryKey.
var memoryServerAs = map[string]string{
	"direnshold": "Diren Hold", "farenshope": "Ferran's Hope", "farrenshope": "Ferran's Hope",
	"ferranhope": "Ferran's Hope", "marrfist": "Marr's Fist", "proudpine": "Proudpine Outpost",
	"hagley": "Hagley (Test)", "test": "Hagley (Test)",
}

const (
	memoryNameLeast  = 2
	memoryNameMost   = 20
	memoryPlaceMost  = 40 // a guild's name, another server's
	memoryLineWait   = 2 * time.Minute
	memoryReach      = entity.InteractRange * 3
	memoryFresh      = time.Second
	memoryPartBytes  = 1100 // of the list's rows in a part: one message, never cut in pieces (session.MaxFragmentSize)
	memoryLettersRow = 3    // letters an account may write to one row in memoryLettersIn
	memoryLettersDay = 20   // and to all of them together
	memoryLettersIn  = 24 * time.Hour
	memoryLetterSubj = "Old friends"

	memoryBoxMark = 0x78000000

	memoryShowsForm = 2 // the form's bit of a client's answer to OpcodeMemoryBoard

	memorySendList, memorySendForm, memorySendAdded = 1, 2, 3 // what OpcodeMemoryBoardData is from the server,
	memoryFirst, memoryLast, memoryOpen             = 1, 2, 4 // the list's flags
	memoryAskList, memoryAskLetter, memoryAskAdd    = 1, 2, 3 // and a client's asks
)

// The board's words.
const (
	memoryClosed = "The board cannot be read just now. Try again in a while."
	memoryAway   = "You are too far from the Board of Memories."
	memoryGone   = "That is no longer on the board."

	memoryTypeName   = "Type your old character's name in chat, then press Enter. Only the board will see it. Type cancel to stop."
	memoryTypeAlt    = "Type your alt's name in chat, then press Enter. Only the board will see it. Type cancel to stop."
	memoryTypeServer = "Type the server's name in chat, then press Enter. Only the board will see it. Type cancel to stop."
	memoryTypeGuild  = "Type the guild's name in chat, then press Enter. Only the board will see it. Type cancel to stop."
	memoryTypeFind   = "Type all or part of the %s to look for in chat, then press Enter. Only the board will see it. Type cancel to stop."
	memoryTypeLetter = "Type your letter to %s in chat, as one line, then press Enter. Only they will see it. Type cancel to stop."
	memoryStopped    = "The board stops listening."

	memoryBadName  = "That is not a character's name: 2 to 20 letters, nothing else."
	memoryBadPlace = "Use letters, numbers, spaces, apostrophes, dots and hyphens, at most 40 in all."
	memoryRefused  = "The board will not take that name."
	memoryTwice    = "You already have %s of %s on the board."
	memoryFullUp   = "You already have 20 characters on the board. Take one off first."

	memoryMailOwn   = "That is your own character."
	memoryMailEmpty = "Your letter is empty."
	memoryMailMany  = "You have written enough letters for today. Try again tomorrow."
	memoryMailAway  = "Letters cannot be sent just now. Try again in a while."
	memoryMailNot   = "Your letter could not be delivered."
	memoryMailSent  = "Your letter is on its way to %s."
)

// IsMemoryBoard is whether an NPC of the name is the board.
func IsMemoryBoard(name string) bool {
	return strings.EqualFold(strings.TrimSpace(name), MemoryBoardName)
}

// memoryStore is what the board keeps its rows in (database/memoryboard.go).
type memoryStore interface {
	Memories() ([]database.Memory, error)
	AddMemory(m database.Memory, at time.Time) (int64, error)
	SetMemoryGuild(account int, id int64, guild string) error
	ShowMemory(account int, id int64, serverID uint32) error
	RemoveMemory(account int, id int64) error
}

// memoryPick is an answer of a box and what it does.
type memoryPick struct {
	words string
	do    func(sess *session.Session, p *entity.Player)
}

// memoryAsk is the box a player was last asked.
type memoryAsk struct {
	box   uint32
	npc   entity.EntityID
	text  string
	picks []memoryPick
	page  int
}

// memoryWait is a player whose next line the board takes: take says why it will not ("" it did).
type memoryWait struct {
	npc    entity.EntityID
	until  time.Time
	modeAt time.Time // the last 0x000E during the wait (summonportal.go)
	take   func(sess *session.Session, p *entity.Player, line string) string
}

// memoryView is what a player reading the board in boxes looks at.
type memoryView struct {
	name, guild, server string // held anywhere in it, in any case; "" any
	sort                string
}

// memoryLetter is a letter an account sent to a row.
type memoryLetter struct {
	row int64
	at  time.Time
}

// MemoryBoard is the board: its talk, its window and its letters.
type MemoryBoard struct {
	gw *entity.World
	db memoryStore
	// mail writes a letter to every character of an account and says how many had it (MailHandler.deliverToAccount)
	mail func(from string, fromID uint32, account int, subject, text string) int
	now  func() time.Time
	// post is the link to the other server (memoryshare.go); nil: none
	post *shardpost.Link

	mu      sync.Mutex
	seq     uint32
	asks    map[uint32]*memoryAsk  // by the character
	waits   map[uint32]*memoryWait // by the character
	views   map[uint32]memoryView  // by the character
	letters map[int][]memoryLetter // by the sender's account
	rows    []database.Memory
	at      time.Time
}

// memoryBoards is the board a server runs (nil without a database: no window is offered).
var memoryBoards atomic.Pointer[MemoryBoard]

// NewMemoryBoard is the board on db, its letters sent by mail.
func NewMemoryBoard(gw *entity.World, db memoryStore, mail func(from string, fromID uint32, account int, subject, text string) int) *MemoryBoard {
	return &MemoryBoard{gw: gw, db: db, mail: mail, now: time.Now, asks: map[uint32]*memoryAsk{}, waits: map[uint32]*memoryWait{},
		views: map[uint32]memoryView{}, letters: map[int][]memoryLetter{}}
}

// RegisterHandlers registers the window's opcodes and has it offered.
func (m *MemoryBoard) RegisterHandlers(r *Registry) {
	r.Register(protocol.OpcodeMemoryBoard, m.HandleAnswer)
	r.Register(protocol.OpcodeMemoryBoardData, m.HandleAsk)
	memoryBoards.Store(m)
}

// --- the rows ---

// list is the board's rows, read again at most once a memoryFresh, and at once after a change here.
func (m *MemoryBoard) list() ([]database.Memory, error) {
	now := m.now()
	m.mu.Lock()
	rows, fresh := m.rows, !m.at.IsZero() && now.Sub(m.at) < memoryFresh
	m.mu.Unlock()
	if fresh {
		return rows, nil
	}
	rows, err := m.db.Memories()
	if err != nil {
		log.Printf("MemoryBoard: the rows: %v", err)
		return nil, err
	}
	m.mu.Lock()
	m.rows, m.at = rows, now
	m.mu.Unlock()
	return rows, nil
}

// changed has the rows read again.
func (m *MemoryBoard) changed() {
	m.mu.Lock()
	m.at = time.Time{}
	m.mu.Unlock()
}

// memoryRow is the row of an id.
func memoryRow(rows []database.Memory, id int64) (database.Memory, bool) {
	for _, r := range rows {
		if r.ID == id {
			return r, true
		}
	}
	return database.Memory{}, false
}

// memoryKey is s as two spellings of one name are the same: its letters and digits alone, lower case.
func memoryKey(s string) string {
	return strings.Map(func(c rune) rune {
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
			return c
		case c >= 'A' && c <= 'Z':
			return c + 'a' - 'A'
		}
		return -1
	}, s)
}

// memoryWho is the character a row claims: its name on its server.
func memoryWho(r database.Memory) string { return memoryKey(r.Name) + "|" + memoryKey(r.Server) }

// memoryClaims is how many accounts claim each character.
func memoryClaims(rows []database.Memory) map[string]int {
	type claim struct {
		who     string
		account int
	}
	seen, n := map[claim]bool{}, map[string]int{}
	for _, r := range rows {
		if c := (claim{memoryWho(r), r.AccountID}); !seen[c] {
			seen[c] = true
			n[c.who]++
		}
	}
	return n
}

// memoryWary warns of a character several accounts claim, "" of one's own.
func memoryWary(claims int) string {
	if claims < 2 {
		return ""
	}
	return fmt.Sprintf("%d accounts claim this character, so be wary.", claims)
}

// memoryFind is rows as v looks at them: each filter held in any case, sorted by one column and then the others.
func memoryFind(rows []database.Memory, v memoryView) []database.Memory {
	has := func(s, part string) bool { return strings.Contains(strings.ToLower(s), strings.ToLower(part)) }
	var out []database.Memory
	for _, r := range rows {
		if has(r.Name, v.name) && has(r.Guild, v.guild) && has(r.Server, v.server) {
			out = append(out, r)
		}
	}
	by := func(r database.Memory) []string {
		n, g, s := strings.ToLower(r.Name), strings.ToLower(r.Guild), strings.ToLower(r.Server)
		if g == "" {
			g = "￿" // those with no guild last
		}
		switch v.sort {
		case "guild":
			return []string{g, n, s}
		case "server":
			return []string{s, n, g}
		}
		return []string{n, s, g}
	}
	sort.SliceStable(out, func(i, j int) bool { return slices.Compare(by(out[i]), by(out[j])) < 0 })
	return out
}

// --- what is typed ---

// memoryNameOf is line as a character's name, or why it is none.
func memoryNameOf(line string) (name, why string) {
	name = strings.TrimSpace(line)
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return "", memoryBadName
		}
	}
	if len(name) < memoryNameLeast || len(name) > memoryNameMost {
		return "", memoryBadName
	}
	if refusedName(name) {
		return "", memoryRefused
	}
	return strings.ToUpper(name[:1]) + strings.ToLower(name[1:]), ""
}

// memoryPlaceOf is line as a guild's or a server's name, or why it is none.
func memoryPlaceOf(line string) (name, why string) {
	name = strings.Join(strings.Fields(line), " ")
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune(" '.-()", c)) {
			return "", memoryBadPlace
		}
	}
	if memoryKey(name) == "" || len(name) > memoryPlaceMost {
		return "", memoryBadPlace
	}
	words := strings.FieldsFunc(name, func(c rune) bool { return c == ' ' || c == '.' || c == '-' })
	for i, w := range words {
		words[i] = memoryKey(w)
	}
	if memoryRefusedWords(words) || ProfaneLabel(name) {
		return "", memoryRefused
	}
	return name, ""
}

// memoryDigits are the ways a word's digits are read as letters.
var memoryDigits = []*strings.Replacer{
	strings.NewReplacer(),
	strings.NewReplacer("0", "", "1", "", "2", "", "3", "", "4", "", "5", "", "6", "", "7", "", "8", "", "9", ""),
	strings.NewReplacer("0", "o", "1", "i", "2", "z", "3", "e", "4", "a", "5", "s", "6", "g", "7", "t", "8", "b", "9", "g"),
	strings.NewReplacer("0", "o", "1", "l", "2", "z", "3", "e", "4", "a", "5", "s", "6", "g", "7", "t", "8", "b", "9", "g"),
}

// memoryRefusedWords is whether the name filter refuses words (lower case letters and digits), their digits read as
// letters too: one of them, those of one or two letters in a row run together ("f u c k you"), or a refused word
// split between them (memorySplit).
func memoryRefusedWords(words []string) bool {
	for _, d := range memoryDigits {
		var as, thrice, vowels []string // as read, and drawn in as refusedName draws a name in
		short := ""
		for _, w := range words {
			w = d.Replace(w)
			if w == "" {
				continue
			}
			as, thrice, vowels = append(as, w), append(thrice, squeezeRuns(w, 3, false)), append(vowels, squeezeRuns(w, 2, true))
			if len(w) <= 2 {
				short += w
			} else {
				if refusedName(short) {
					return true
				}
				short = ""
			}
			if refusedName(w) {
				return true
			}
		}
		if refusedName(short) || memorySplit(as, false) || memorySplit(thrice, false) || memorySplit(vowels, true) {
			return true
		}
	}
	return false
}

// memorySplit is whether a word of nameBans is split between words and takes in all of one of them, or all of the
// last but a plural's s ("Cu nts", "Fuc king"), where it counts in those it touches run together (bannedIn's rules;
// squeezed as its). One made only of the end of a word and the start of the next ("Knights Hitting") is two fair words.
func memorySplit(words []string, squeezed bool) bool {
	n := strings.Join(words, "")
	begin, in := []int{0}, make([]int, 0, len(n)) // where each word begins, then n's end; and the word each letter is in
	for i, w := range words {
		begin = append(begin, begin[i]+len(w))
		for range len(w) {
			in = append(in, i)
		}
	}
	for _, b := range nameBans {
		if squeezed && squeezeRuns(b.word, 2, true) != b.word {
			continue
		}
		for next := 0; ; {
			at := strings.Index(n[next:], b.word)
			if at < 0 {
				break
			}
			at += next
			next = at + 1
			end := at + len(b.word)
			first, last := in[at], in[end-1]
			from, to := begin[first], begin[last+1]
			whole := at == from || end == to || last > first+1 || end == to-1 && n[end] == 's'
			if first != last && whole && b.at&placeOf(n[from:to], at-from, len(b.word)) != 0 &&
				!fairAt(n[from:to], at-from, len(b.word), b.fair, squeezed) {
				return true
			}
		}
	}
	return false
}

// memoryServerOf is a server's name as the board spells it: the game's own, else as it was first written here.
func memoryServerOf(name string, rows []database.Memory) string {
	key := memoryKey(name)
	for _, s := range MemoryServers {
		if memoryKey(s) == key {
			return s
		}
	}
	if s, ok := memoryServerAs[key]; ok {
		return s
	}
	for _, r := range rows {
		if memoryKey(r.Server) == key {
			return r.Server
		}
	}
	return name
}

// memoryGuildOf is a guild's name as it was first written here.
func memoryGuildOf(name string, rows []database.Memory) string {
	for _, r := range rows {
		if r.Guild != "" && memoryKey(r.Guild) == memoryKey(name) {
			return r.Guild
		}
	}
	return name
}

// near reports p alive and within reach of the board npc, in its world.
func (m *MemoryBoard) near(p *entity.Player, npc entity.EntityID) bool {
	w, x, _, z, here := m.gw.NPCSpot(npc)
	pw, px, _, pz, dead, ok := m.gw.PlayerSpot(p)
	return here && ok && !dead && w == pw && (x-px)*(x-px)+(z-pz)*(z-pz) <= memoryReach*memoryReach
}

// listen has the board take the player's next line, saying what for in a box, and in the chat for once it is closed.
func (m *MemoryBoard) listen(sess *session.Session, p *entity.Player, npc entity.EntityID, ask string,
	take func(sess *session.Session, p *entity.Player, line string) string) {
	m.mu.Lock()
	m.waits[p.CharServerID] = &memoryWait{npc: npc, until: m.now().Add(memoryLineWait), take: take}
	m.mu.Unlock()
	sayPacked(sess, "", []string{ask})
	SendClientMessage(sess, ask)
}

// ModeChanged is a 0x000E: within portalOneLine the next line is a /command's, none of the board's (summonportal.go).
func (m *MemoryBoard) ModeChanged(p *entity.Player) {
	if m == nil || p == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if w := m.waits[p.CharServerID]; w != nil {
		w.modeAt = m.now()
	}
}

// TakeLine is asked of every typed line, after the portal's: one the board waits for is taken,
// and it reports true: the caller shows it to no one. One refused leaves the board listening; "cancel" stops it. Any
// other line, a command's among them, is the chat's.
func (m *MemoryBoard) TakeLine(sess *session.Session, p *entity.Player, line string) bool {
	if m == nil || p == nil {
		return false
	}
	line = strings.TrimSpace(line)
	if line == "" || line[0] == '/' || line[0] == '#' {
		return false
	}
	id, now := p.CharServerID, m.now()
	m.mu.Lock()
	w := m.waits[id]
	if w == nil || !w.modeAt.IsZero() && now.Sub(w.modeAt) < portalOneLine {
		m.mu.Unlock()
		return false
	}
	delete(m.waits, id)
	m.mu.Unlock()
	if now.After(w.until) || !m.near(p, w.npc) {
		return false // too late, or walked away: it talks to the room
	}
	if strings.EqualFold(line, "cancel") {
		SendClientMessage(sess, memoryStopped)
		return true
	}
	if why := w.take(sess, p, line); why != "" {
		SendErrorMessage(sess, why)
		w.until = now.Add(memoryLineWait)
		m.mu.Lock()
		if m.waits[id] == nil {
			m.waits[id] = w
		}
		m.mu.Unlock()
	}
	return true
}

// --- the boxes ---

// ask asks a box of any number of answers, a page at a time as the client has room.
func (m *MemoryBoard) ask(sess *session.Session, p *entity.Player, npc entity.EntityID, text string, picks ...memoryPick) {
	m.show(sess, p, &memoryAsk{npc: npc, text: text, picks: picks})
}

// memoryPages is how many answers a box of n shows at once, and whether the rest need a "More..." after them.
func memoryPages(sess *session.Session, n int) (per int, more bool) {
	room := dialogRoom(sess)
	if n <= room {
		return n, false
	}
	return room - 1, true
}

// show sends a's page.
func (m *MemoryBoard) show(sess *session.Session, p *entity.Player, a *memoryAsk) {
	per, more := memoryPages(sess, len(a.picks))
	from := a.page * per
	if from >= len(a.picks) {
		a.page, from = 0, 0
	}
	var words []string
	for _, k := range a.picks[from:min(from+per, len(a.picks))] {
		words = append(words, k.words)
	}
	if more {
		words = append(words, "More...")
	}
	m.mu.Lock()
	m.seq++
	a.box = memoryBoxMark | m.seq&0xFFFFFF
	m.asks[p.CharServerID] = a
	delete(m.waits, p.CharServerID) // a new box, and no line is waited for
	m.mu.Unlock()
	SendQuestPopupMulti(sess, a.box, a.text, words)
}

// Answer is HandleDialogueOption's question for the board's box: it does what the answer is for, once, in reach of
// the board. It reports whether the box was the board's (an old one, or one closed, does nothing).
func (m *MemoryBoard) Answer(sess *session.Session, p *entity.Player, box uint32, option byte) bool {
	if box&0xFF000000 != memoryBoxMark {
		return false
	}
	if m == nil || p == nil {
		return true
	}
	m.mu.Lock()
	a := m.asks[p.CharServerID]
	if a == nil || a.box != box {
		m.mu.Unlock()
		return true
	}
	delete(m.asks, p.CharServerID)
	m.mu.Unlock()
	per, more := memoryPages(sess, len(a.picks))
	at, n := a.page*per, int(option)
	shown := min(per, len(a.picks)-at)
	switch {
	case n > shown || n == shown && !more:
		return true // closed
	case !m.near(p, a.npc):
		SendErrorMessage(sess, memoryAway)
	case n == shown:
		a.page++
		m.show(sess, p, a)
	default:
		a.picks[at+n].do(sess, p)
	}
	return true
}

// Talk is a talk to npc: the board's question when npc is the board, else false.
func (m *MemoryBoard) Talk(sess *session.Session, p *entity.Player, npc *entity.NPC) bool {
	if npc == nil || npc.Dead || !IsMemoryBoard(npc.Name) || p == nil {
		return false
	}
	forgetDialogs(p)
	if m == nil {
		sayPacked(sess, "", []string{memoryClosed})
		return true
	}
	m.mu.Lock()
	delete(m.views, p.CharServerID)
	m.mu.Unlock()
	m.menu(sess, p, npc.ServerID)
	return true
}

// menu is the board's first box.
func (m *MemoryBoard) menu(sess *session.Session, p *entity.Player, npc entity.EntityID) {
	rows, err := m.list()
	if err != nil {
		sayPacked(sess, "", []string{memoryClosed})
		return
	}
	mine := memoryOf(rows, sess.AccountID())
	picks := []memoryPick{
		{MemoryBoardTitle, func(sess *session.Session, p *entity.Player) { m.find(sess, p, npc) }},
		{"Register a character", func(sess *session.Session, p *entity.Player) { m.register(sess, p, npc, database.Memory{}) }},
	}
	if len(mine) > 0 {
		picks = append(picks, memoryPick{"My characters", func(sess *session.Session, p *entity.Player) { m.mine(sess, p, npc) }})
	}
	m.ask(sess, p, npc, fmt.Sprintf("%s: %s. Who were you on another server? %s here, %d of them yours.", MemoryBoardName,
		MemoryBoardTitle, countOfThing(len(rows), "character is remembered", "characters are remembered"), len(mine)), picks...)
}

// memoryOf is account's rows, each main followed by its alts.
func memoryOf(rows []database.Memory, account int) []database.Memory {
	var out []database.Memory
	for _, r := range rows {
		if r.AccountID == account && account != 0 && r.Main == 0 {
			out = append(out, r)
			for _, a := range rows {
				if a.Main == r.ID && a.AccountID == account {
					out = append(out, a)
				}
			}
		}
	}
	return out
}

// memoryLabel is a row as an answer: "Xanadu, Castle Lightwolf", with how many claim it when several do.
func memoryLabel(r database.Memory, claims int) string {
	s := r.Name + ", " + r.Server
	if claims > 1 {
		s += fmt.Sprintf(" (%d claim it)", claims)
	}
	return s
}

// memoryLines is a row's details: who it was, its main or its alts, who it is here (whose: "Your", "Their"), and
// how many claim it.
func memoryLines(r database.Memory, rows []database.Memory, claims int, whose string) string {
	s := r.Name + " of " + r.Server
	if r.Guild != "" {
		s += ", guild " + r.Guild
	}
	s += "."
	if main, ok := memoryRow(rows, r.Main); ok && r.Main != 0 {
		s += " An alt of " + main.Name + "."
	}
	var alts []string
	for _, a := range rows {
		if a.Main == r.ID {
			alts = append(alts, a.Name)
		}
	}
	if len(alts) > 0 {
		s += " Alts: " + strings.Join(alts, ", ") + "."
	}
	end := " " + whose + " character here is hidden."
	if r.Shown != "" {
		end = " Here: " + r.Shown + "."
	}
	if w := memoryWary(claims); w != "" {
		end += " " + w
	}
	// the warning always shows: a long list of alts gives way
	if room := questBoxChars - len(end); len(s) > room {
		s = s[:room-3] + "..."
	}
	return s + end
}

// find shows the list: in the client's window, else in boxes.
func (m *MemoryBoard) find(sess *session.Session, p *entity.Player, npc entity.EntityID) {
	if sess.MemoryBoard() {
		m.sendList(sess, p, memoryOpen)
		return
	}
	rows, err := m.list()
	if err != nil {
		SendErrorMessage(sess, memoryClosed)
		return
	}
	m.mu.Lock()
	v := m.views[p.CharServerID]
	m.mu.Unlock()
	set := func(sess *session.Session, p *entity.Player, change func(v *memoryView)) {
		m.mu.Lock()
		w := m.views[p.CharServerID]
		change(&w)
		m.views[p.CharServerID] = w
		m.mu.Unlock()
		m.find(sess, p, npc)
	}
	typed := func(what string, change func(v *memoryView, s string)) func(*session.Session, *entity.Player) {
		return func(sess *session.Session, p *entity.Player) {
			m.listen(sess, p, npc, fmt.Sprintf(memoryTypeFind, what), func(sess *session.Session, p *entity.Player, line string) string {
				set(sess, p, func(v *memoryView) { change(v, line) })
				return ""
			})
		}
	}
	found := memoryFind(rows, v)
	said := func(what, s string) string {
		if s == "" {
			return what + ": any"
		}
		return what + ": " + s
	}
	by := v.sort
	if by == "" {
		by = "name"
	}
	picks := []memoryPick{
		{"Show them", func(sess *session.Session, p *entity.Player) { m.results(sess, p, npc, v) }},
		{said("Name", v.name), typed("name", func(v *memoryView, s string) { v.name = s })},
		{said("Guild", v.guild), typed("guild", func(v *memoryView, s string) { v.guild = s })},
		{said("Server", v.server), func(sess *session.Session, p *entity.Player) {
			picks := []memoryPick{{"Any server", func(sess *session.Session, p *entity.Player) { set(sess, p, func(v *memoryView) { v.server = "" }) }}}
			for _, s := range memoryServersOf(rows) {
				picks = append(picks, memoryPick{s, func(sess *session.Session, p *entity.Player) { set(sess, p, func(v *memoryView) { v.server = s }) }})
			}
			m.ask(sess, p, npc, "Which server?", picks...)
		}},
		{"Sorted by: " + by, func(sess *session.Session, p *entity.Player) {
			var picks []memoryPick
			for _, s := range []string{"name", "guild", "server"} {
				picks = append(picks, memoryPick{"By " + s, func(sess *session.Session, p *entity.Player) { set(sess, p, func(v *memoryView) { v.sort = s }) }})
			}
			m.ask(sess, p, npc, "Sort them how?", picks...)
		}},
		{"Start over", func(sess *session.Session, p *entity.Player) { set(sess, p, func(v *memoryView) { *v = memoryView{} }) }},
	}
	if len(found) == 0 {
		picks[0].do = func(sess *session.Session, p *entity.Player) { m.find(sess, p, npc) }
	}
	m.ask(sess, p, npc, fmt.Sprintf("%s: %s. Choose what to look for, or show them.", MemoryBoardTitle,
		countOfThing(len(found), "character", "characters")), picks...)
}

// memoryServersOf is every server of the rows, each once, the game's own first in their order.
func memoryServersOf(rows []database.Memory) []string {
	var own, others []string
	for _, s := range MemoryServers {
		if slices.ContainsFunc(rows, func(r database.Memory) bool { return r.Server == s }) {
			own = append(own, s)
		}
	}
	for _, r := range rows {
		if !slices.Contains(own, r.Server) && !slices.Contains(others, r.Server) {
			others = append(others, r.Server)
		}
	}
	sort.Strings(others)
	return append(own, others...)
}

// results lists what v finds, each a way to its details.
func (m *MemoryBoard) results(sess *session.Session, p *entity.Player, npc entity.EntityID, v memoryView) {
	rows, err := m.list()
	if err != nil {
		SendErrorMessage(sess, memoryClosed)
		return
	}
	claims := memoryClaims(rows)
	var picks []memoryPick
	for _, r := range memoryFind(rows, v) {
		id := r.ID
		picks = append(picks, memoryPick{memoryLabel(r, claims[memoryWho(r)]), func(sess *session.Session, p *entity.Player) { m.details(sess, p, npc, v, id) }})
	}
	if len(picks) == 0 {
		m.find(sess, p, npc)
		return
	}
	m.ask(sess, p, npc, MemoryBoardTitle+": choose one to read more or to write to them.", picks...)
}

// details is one row, with a way to write to its player.
func (m *MemoryBoard) details(sess *session.Session, p *entity.Player, npc entity.EntityID, v memoryView, id int64) {
	rows, err := m.list()
	if err != nil {
		SendErrorMessage(sess, memoryClosed)
		return
	}
	r, ok := memoryRow(rows, id)
	if !ok {
		SendErrorMessage(sess, memoryGone)
		return
	}
	back := memoryPick{"Back to the list", func(sess *session.Session, p *entity.Player) { m.results(sess, p, npc, v) }}
	picks := []memoryPick{{"Mail them", func(sess *session.Session, p *entity.Player) {
		m.listen(sess, p, npc, fmt.Sprintf(memoryTypeLetter, r.Name), func(sess *session.Session, p *entity.Player, line string) string {
			if why := m.letter(sess, p, id, memoryLetterSubj, line); why != "" {
				SendErrorMessage(sess, why)
			}
			return ""
		})
	}}, back}
	whose := "Their"
	if r.AccountID == sess.AccountID() {
		picks, whose = picks[1:], "Your"
	}
	m.ask(sess, p, npc, memoryLines(r, rows, memoryClaims(rows)[memoryWho(r)], whose), picks...)
}

// --- registering ---

// register asks for a character, an alt of main when main is a row: in the client's form, else its name, then its
// server and guild.
func (m *MemoryBoard) register(sess *session.Session, p *entity.Player, npc entity.EntityID, main database.Memory) {
	if sess.MemoryForm() {
		sendMemoryForm(sess, main)
		return
	}
	ask := memoryTypeName
	if main.ID != 0 {
		ask = memoryTypeAlt
	}
	m.listen(sess, p, npc, ask, func(sess *session.Session, p *entity.Player, line string) string {
		name, why := memoryNameOf(line)
		if why != "" {
			return why
		}
		m.askServer(sess, p, npc, main, database.Memory{AccountID: sess.AccountID(), Main: main.ID, Name: name})
		return ""
	})
}

// memoryServersFor is the servers to choose from: an alt's main's first, then the game's own.
func memoryServersFor(main database.Memory) []string {
	var out []string
	if main.ID != 0 {
		out = append(out, main.Server)
	}
	for _, s := range MemoryServers {
		if s != main.Server {
			out = append(out, s)
		}
	}
	return out
}

// askServer asks draft's server: one to choose from, or another's name typed.
func (m *MemoryBoard) askServer(sess *session.Session, p *entity.Player, npc entity.EntityID, main, draft database.Memory) {
	var picks []memoryPick
	for _, server := range memoryServersFor(main) {
		picks = append(picks, memoryPick{server, func(sess *session.Session, p *entity.Player) {
			draft.Server = server
			m.askGuild(sess, p, npc, main, draft)
		}})
	}
	picks = append(picks, memoryPick{"Another server", func(sess *session.Session, p *entity.Player) {
		m.listen(sess, p, npc, memoryTypeServer, func(sess *session.Session, p *entity.Player, line string) string {
			name, why := memoryPlaceOf(line)
			if why != "" {
				return why
			}
			rows, err := m.list()
			if err != nil {
				return memoryClosed
			}
			draft.Server = memoryServerOf(name, rows)
			m.askGuild(sess, p, npc, main, draft)
			return ""
		})
	}})
	m.ask(sess, p, npc, fmt.Sprintf("Which server was %s on?", draft.Name), picks...)
}

// askGuild asks draft's guild, if it had one, and adds it.
func (m *MemoryBoard) askGuild(sess *session.Session, p *entity.Player, npc entity.EntityID, main, draft database.Memory) {
	with := func(words, guild string) memoryPick {
		return memoryPick{words, func(sess *session.Session, p *entity.Player) {
			draft.Guild = guild
			m.add(sess, p, npc, draft)
		}}
	}
	var picks []memoryPick
	if main.Guild != "" {
		picks = append(picks, with(main.Guild, main.Guild))
	}
	picks = append(picks, memoryPick{"Type the guild's name", func(sess *session.Session, p *entity.Player) {
		m.typeGuild(sess, p, npc, func(sess *session.Session, p *entity.Player, guild string) {
			draft.Guild = guild
			m.add(sess, p, npc, draft)
		})
	}}, with("No guild", ""))
	m.ask(sess, p, npc, fmt.Sprintf("Was %s of %s in a guild?", draft.Name, draft.Server), picks...)
}

// typeGuild takes a guild's name typed, as the board spells it.
func (m *MemoryBoard) typeGuild(sess *session.Session, p *entity.Player, npc entity.EntityID,
	then func(sess *session.Session, p *entity.Player, guild string)) {
	m.listen(sess, p, npc, memoryTypeGuild, func(sess *session.Session, p *entity.Player, line string) string {
		name, why := memoryPlaceOf(line)
		if why != "" {
			return why
		}
		rows, err := m.list()
		if err != nil {
			return memoryClosed
		}
		then(sess, p, memoryGuildOf(name, rows))
		return ""
	})
}

// add writes draft and opens its box, or says why not.
func (m *MemoryBoard) add(sess *session.Session, p *entity.Player, npc entity.EntityID, draft database.Memory) {
	id, why := m.write(sess, p, draft)
	if why != "" {
		SendErrorMessage(sess, why)
		return
	}
	m.added(sess, p, npc, id, draft)
}

// filled takes the form as a client sent it, main the row an alt is for: it says why it was not taken, or that it was
// and then opens its box.
func (m *MemoryBoard) filled(sess *session.Session, p *entity.Player, main int64, name, server, guild string) {
	npc, draft, why := m.draft(sess, p, main, name, server, guild)
	var id int64
	if why == "" {
		id, why = m.write(sess, p, draft)
	}
	sendMemoryAdded(sess, why)
	if why == "" {
		m.added(sess, p, npc, id, draft)
	}
}

// draft is the form as a row, each part held to what a typed line is, and the board in reach; or why it is none.
func (m *MemoryBoard) draft(sess *session.Session, p *entity.Player, main int64, name, server, guild string) (npc entity.EntityID, d database.Memory, why string) {
	npc, ok := m.gw.NearestNPC(MemoryBoardName, p.World, p.X, p.Z, memoryReach)
	if !ok || !m.near(p, npc) {
		return 0, d, memoryAway
	}
	rows, err := m.list()
	if err != nil {
		return 0, d, memoryClosed
	}
	d = database.Memory{AccountID: sess.AccountID(), Main: main}
	if server, why = memoryPlaceOf(server); why != "" {
		return 0, d, "Server: " + why
	}
	d.Server = memoryServerOf(server, rows)
	if d.Name, why = memoryNameOf(name); why != "" {
		return 0, d, why
	}
	if strings.TrimSpace(guild) != "" {
		if guild, why = memoryPlaceOf(guild); why != "" {
			return 0, d, "Guild: " + why
		}
		d.Guild = memoryGuildOf(guild, rows)
	}
	return npc, d, ""
}

// write writes draft, and gives its row's id or why there is none.
func (m *MemoryBoard) write(sess *session.Session, p *entity.Player, draft database.Memory) (id int64, why string) {
	if draft.AccountID == 0 || draft.AccountID != sess.AccountID() {
		return 0, memoryClosed
	}
	id, err := m.db.AddMemory(draft, m.now())
	switch {
	case errors.Is(err, database.ErrMemoryTwice):
		return 0, fmt.Sprintf(memoryTwice, draft.Name, draft.Server)
	case errors.Is(err, database.ErrMemoryFull):
		return 0, memoryFullUp
	case err != nil:
		return 0, memoryFailed(p, "adding a row", err)
	}
	m.changed()
	log.Printf("MemoryBoard: %s added row %d", p.Name, id)
	return id, ""
}

// added opens the box of draft, written as row id: a main's with whether to show the character here.
func (m *MemoryBoard) added(sess *session.Session, p *entity.Player, npc entity.EntityID, id int64, draft database.Memory) {
	if draft.Main != 0 {
		m.own(sess, p, npc, id)
		return
	}
	m.ask(sess, p, npc, fmt.Sprintf("%s of %s is on the board. Show who you are now, %s, beside it? Friends can write to you either way.",
		draft.Name, draft.Server, p.Name),
		memoryPick{"Keep my character hidden", func(sess *session.Session, p *entity.Player) { m.own(sess, p, npc, id) }},
		memoryPick{"Show " + p.Name, func(sess *session.Session, p *entity.Player) {
			m.keep(sess, p, npc, id, "showing a character", m.db.ShowMemory(sess.AccountID(), id, p.CharServerID))
		}})
}

// memoryFailed is why a change could not be made, as its player is told it: anything but a row gone is logged.
func memoryFailed(p *entity.Player, what string, err error) string {
	if errors.Is(err, database.ErrMemoryGone) {
		return memoryGone
	}
	log.Printf("MemoryBoard: %s: %s: %v", p.Name, what, err)
	return memoryClosed
}

// keep is a change of the player's own row made (err nil): its box again, as it is now.
func (m *MemoryBoard) keep(sess *session.Session, p *entity.Player, npc entity.EntityID, id int64, what string, err error) {
	m.changed()
	if err != nil {
		SendErrorMessage(sess, memoryFailed(p, what, err))
		return
	}
	m.own(sess, p, npc, id)
}

// mine lists the player's own rows.
func (m *MemoryBoard) mine(sess *session.Session, p *entity.Player, npc entity.EntityID) {
	rows, err := m.list()
	if err != nil {
		SendErrorMessage(sess, memoryClosed)
		return
	}
	claims := memoryClaims(rows)
	var picks []memoryPick
	for _, r := range memoryOf(rows, sess.AccountID()) {
		id, words := r.ID, memoryLabel(r, claims[memoryWho(r)])
		if r.Main != 0 {
			words = "Alt: " + words
		}
		picks = append(picks, memoryPick{words, func(sess *session.Session, p *entity.Player) { m.own(sess, p, npc, id) }})
	}
	if len(picks) == 0 {
		m.menu(sess, p, npc)
		return
	}
	m.ask(sess, p, npc, "Your characters on the board. Choose one to change it.", picks...)
}

// own is one of the player's own rows, with what may be changed.
func (m *MemoryBoard) own(sess *session.Session, p *entity.Player, npc entity.EntityID, id int64) {
	rows, err := m.list()
	if err != nil {
		SendErrorMessage(sess, memoryClosed)
		return
	}
	account := sess.AccountID()
	r, ok := memoryRow(rows, id)
	if !ok || r.AccountID != account {
		SendErrorMessage(sess, memoryGone)
		return
	}
	var picks []memoryPick
	if r.Main == 0 {
		picks = append(picks, memoryPick{"Add an alt", func(sess *session.Session, p *entity.Player) { m.register(sess, p, npc, r) }})
		if r.Shown != p.Name {
			picks = append(picks, memoryPick{"Show " + p.Name + " beside it", func(sess *session.Session, p *entity.Player) {
				m.keep(sess, p, npc, id, "showing a character", m.db.ShowMemory(account, id, p.CharServerID))
			}})
		}
		if r.Shown != "" {
			picks = append(picks, memoryPick{"Hide " + r.Shown, func(sess *session.Session, p *entity.Player) {
				m.keep(sess, p, npc, id, "hiding a character", m.db.ShowMemory(account, id, 0))
			}})
		}
	}
	picks = append(picks, memoryPick{"Change its guild", func(sess *session.Session, p *entity.Player) {
		set := func(sess *session.Session, p *entity.Player, guild string) {
			m.keep(sess, p, npc, id, "a guild", m.db.SetMemoryGuild(account, id, guild))
		}
		m.ask(sess, p, npc, "What guild was "+r.Name+" in?",
			memoryPick{"Type the guild's name", func(sess *session.Session, p *entity.Player) { m.typeGuild(sess, p, npc, set) }},
			memoryPick{"No guild", func(sess *session.Session, p *entity.Player) { set(sess, p, "") }})
	}}, memoryPick{"Take it off the board", func(sess *session.Session, p *entity.Player) {
		text := "Take " + r.Name + " off the board?"
		if r.Main == 0 && slices.ContainsFunc(rows, func(a database.Memory) bool { return a.Main == id }) {
			text = "Take " + r.Name + " and its alts off the board?"
		}
		m.ask(sess, p, npc, text,
			memoryPick{"Keep it", func(sess *session.Session, p *entity.Player) { m.own(sess, p, npc, id) }},
			memoryPick{"Take it off", func(sess *session.Session, p *entity.Player) {
				err := m.db.RemoveMemory(account, id)
				m.changed()
				if err != nil {
					SendErrorMessage(sess, memoryFailed(p, "taking a row off", err))
					return
				}
				log.Printf("MemoryBoard: %s took row %d off", p.Name, id)
				SendClientMessage(sess, r.Name+" is off the board.")
				m.menu(sess, p, npc)
			}})
	}}, memoryPick{"My characters", func(sess *session.Session, p *entity.Player) { m.mine(sess, p, npc) }})
	m.ask(sess, p, npc, memoryLines(r, rows, memoryClaims(rows)[memoryWho(r)], "Your"), picks...)
}

// --- the letters ---

// memoryNote ends a letter: who it was for, or only where it came from, as the text leaves room ("" neither).
func memoryNote(text string, r database.Memory) string {
	for _, note := range []string{
		fmt.Sprintf("\n\n(To %s of %s, from the %s.)", r.Name, r.Server, MemoryBoardName),
		"\n(" + MemoryBoardName + ")",
	} {
		if len(text)+len(note) <= gramTextMost {
			return text + note
		}
	}
	return text
}

// letter writes to the player of row id, at every character of its account (the file's doc). It says why not, "" it
// went, the sender told so.
func (m *MemoryBoard) letter(sess *session.Session, p *entity.Player, id int64, subject, text string) string {
	if p.HardcoreBound() {
		return hcNoMailWords
	}
	account := sess.AccountID()
	subject, text = strings.TrimSpace(consoleLine(subject, gramSubjectMost)), strings.TrimSpace(consoleBlock(text, gramTextMost))
	if subject == "" {
		subject = memoryLetterSubj
	}
	if text == "" {
		return memoryMailEmpty
	}
	rows, err := m.list()
	if err != nil || account == 0 || m.mail == nil {
		return memoryClosed
	}
	r, ok := memoryRow(rows, id)
	switch {
	case !ok:
		return memoryGone
	case r.AccountID == account:
		return memoryMailOwn
	}
	if !m.mayWrite(account, id) {
		return memoryMailMany
	}
	n, why := m.deliver(p, account, r, subject, memoryNote(text, r))
	if why != "" {
		return why
	}
	log.Printf("MemoryBoard: %s wrote to row %d: %d copies", p.Name, id, n)
	if n == 0 {
		return memoryMailNot
	}
	SendClientMessage(sess, fmt.Sprintf(memoryMailSent, r.Name))
	return ""
}

// mayWrite counts a letter from account to row id, and reports whether it may be sent. One that then goes to no one
// is counted too: what may be sent says nothing of the player it is for.
func (m *MemoryBoard) mayWrite(account int, id int64) bool {
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	sent := slices.DeleteFunc(m.letters[account], func(l memoryLetter) bool { return now.Sub(l.at) >= memoryLettersIn })
	to := 0
	for _, l := range sent {
		if l.row == id {
			to++
		}
	}
	ok := len(sent) < memoryLettersDay && to < memoryLettersRow
	if ok {
		sent = append(sent, memoryLetter{id, now})
	}
	m.letters[account] = sent
	return ok
}

// notWritten takes back the last letter mayWrite counted from account to row id: it was not sent.
func (m *MemoryBoard) notWritten(account int, id int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sent := m.letters[account]
	for i := len(sent) - 1; i >= 0; i-- {
		if sent[i].row == id {
			m.letters[account] = slices.Delete(sent, i, i+1)
			return
		}
	}
}

// --- the window ---

// SendMemoryBoardOffer offers the session's client the board's window, on a server with a board's database.
func SendMemoryBoardOffer(sess *session.Session) {
	if memoryBoards.Load() != nil {
		queueReliable(sess, protocol.OpcodeMemoryBoard, build(protocol.OpcodeMemoryBoard, 6, func(w *buffer.Writer) { w.WriteUint32(1) }))
	}
}

// HandleAnswer keeps the client's answer to the offer on its session: a u32, nonzero for the window, memoryShowsForm
// in it for the form too.
func (m *MemoryBoard) HandleAnswer(sess *session.Session, msg *protocol.Message) error {
	data := msg.Data()
	if len(data) < 4 {
		return nil
	}
	shows := binary.LittleEndian.Uint32(data[:4])
	window, form := shows != 0, shows&memoryShowsForm != 0
	sess.SetMemoryBoard(window, form)
	log.Printf("MemoryBoard: %s shows the window: %v, the form: %v", sess.RemoteAddr(), window, form)
	return nil
}

// HandleAsk is a client's OpcodeMemoryBoardData: the list again, a letter, or the form filled in.
func (m *MemoryBoard) HandleAsk(sess *session.Session, msg *protocol.Message) error {
	data := msg.Data()
	if len(data) < 1 || m.gw == nil {
		return nil
	}
	p := m.gw.SessionPlayer(sess)
	if p == nil {
		return nil
	}
	r := buffer.NewReader(data[1:])
	switch data[0] {
	case memoryAskList:
		if _, ok := m.gw.NearestNPC(MemoryBoardName, p.World, p.X, p.Z, memoryReach); !ok {
			SendErrorMessage(sess, memoryAway)
			sendMemoryPart(sess, memoryFirst|memoryLast, nil, nil, 0)
			return nil
		}
		m.sendList(sess, p, 0)
	case memoryAskLetter:
		id, err := r.Read7BitEncodedInt64()
		subject, ok1 := readWide(r)
		text, ok2 := readWide(r)
		why := memoryMailNot
		if err == nil && ok1 && ok2 {
			why = m.letter(sess, p, id, subject, text)
		}
		status := byte(gramSent)
		if why != "" {
			SendErrorMessage(sess, why)
			status = 12 // the compose stays, to try again
		}
		gramReply(sess, 1, func(w *buffer.Writer) { w.WriteByte(status) })
	case memoryAskAdd:
		main, err := r.Read7BitEncodedInt64()
		name, ok1 := readString8(r)
		server, ok2 := readString8(r)
		guild, ok3 := readString8(r)
		if err != nil || !ok1 || !ok2 || !ok3 {
			sendMemoryAdded(sess, memoryClosed)
			return nil
		}
		m.filled(sess, p, main, name, server, guild)
	}
	return nil
}

// sendMemoryForm opens the client's form: an alt's when main is a row, its main's server and guild filled in.
func sendMemoryForm(sess *session.Session, main database.Memory) {
	words, servers := []string{main.Name, main.Server, main.Guild}, memoryServersFor(main)
	size := 2 + 1 + 2*10
	for _, s := range slices.Concat(words, servers) {
		size += 4 + len(s)
	}
	queueReliable(sess, protocol.OpcodeMemoryBoardData, build(protocol.OpcodeMemoryBoardData, size, func(w *buffer.Writer) {
		w.WriteByte(memorySendForm)
		w.Write7BitEncodedInt64(main.ID)
		for _, s := range words {
			w.WriteStringUTF8(s)
		}
		w.Write7BitEncodedInt64(int64(len(servers)))
		for _, s := range servers {
			w.WriteStringUTF8(s)
		}
	}))
}

// sendMemoryAdded answers the form: why it was not taken, "" it was.
func sendMemoryAdded(sess *session.Session, why string) {
	queueReliable(sess, protocol.OpcodeMemoryBoardData, build(protocol.OpcodeMemoryBoardData, 2+1+4+len(why), func(w *buffer.Writer) {
		w.WriteByte(memorySendAdded)
		w.WriteStringUTF8(why)
	}))
}

// sendList sends the whole list in its parts, the first with flags.
func (m *MemoryBoard) sendList(sess *session.Session, p *entity.Player, flags byte) {
	rows, err := m.list()
	if err != nil {
		SendErrorMessage(sess, memoryClosed)
		sendMemoryPart(sess, memoryFirst|memoryLast, nil, nil, 0)
		return
	}
	claims, account := memoryClaims(rows), sess.AccountID()
	flags |= memoryFirst
	for at := 0; ; {
		end, size := at, 0
		for end < len(rows) && (end == at || size+memoryRowBytes(rows[end]) <= memoryPartBytes) {
			size += memoryRowBytes(rows[end])
			end++
		}
		if end == len(rows) {
			flags |= memoryLast
		}
		sendMemoryPart(sess, flags, rows[at:end], claims, account)
		if end == len(rows) {
			break
		}
		at, flags = end, 0
	}
	log.Printf("MemoryBoard: %s read the board: %d rows", p.Name, len(rows))
}

// memoryRowBytes is the most r takes in a part. One longer than a part (a GM's edit) is a part of its own.
func memoryRowBytes(r database.Memory) int {
	return 2*10 + 2 + 4*4 + len(r.Name) + len(r.Guild) + len(r.Server) + len(r.Shown)
}

// sendMemoryPart is OpcodeMemoryBoardData from the server: a part of the list, as account is shown it. The rows'
// accounts are never in it.
func sendMemoryPart(sess *session.Session, flags byte, rows []database.Memory, claims map[string]int, account int) {
	size := 32
	for _, r := range rows {
		size += memoryRowBytes(r)
	}
	queueReliable(sess, protocol.OpcodeMemoryBoardData, build(protocol.OpcodeMemoryBoardData, size, func(w *buffer.Writer) {
		w.WriteByte(memorySendList)
		w.WriteByte(flags)
		w.Write7BitEncodedInt64(int64(len(rows)))
		for _, r := range rows {
			w.Write7BitEncodedInt64(r.ID)
			w.Write7BitEncodedInt64(r.Main)
			w.WriteByte(b2u8(account != 0 && r.AccountID == account))
			w.WriteByte(byte(min(claims[memoryWho(r)], 255)))
			for _, s := range []string{r.Name, r.Guild, r.Server, r.Shown} {
				w.WriteStringUTF8(s)
			}
		}
	}))
}
