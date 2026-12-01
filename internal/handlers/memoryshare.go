package handlers

import (
	"errors"
	"log"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/shardchat"
	"github.com/eqoa/server/internal/shardpost"
)

// memoryshare.go — one Board of Memories on both servers (the GM Jibrish, 2026-12-01: "make sure board of memories
// works cross server between vanilla / sandbox").
//
//   - Sandbox keeps the rows: its database owns the accounts (Vanilla's are a copy, under the same ids), and Vanilla's
//     may be wiped. Vanilla reads and changes them over the servers' link (shardpost), so on either a player has the
//     same list of its own, one 20 rows, and no row twice. While Sandbox does not answer, Vanilla's board is closed.
//   - A character shown is of one of the servers, and only that one can say its account still has it by that name. It
//     is asked each time the list is read; with no answer the character is hidden. On the other server it is named
//     as a tell there names it ("v.Bob").
//   - A letter goes to every character of the row's account on both servers (MemoryBoard.deliver).
//   - Rows Vanilla's own table was given before this are moved to Sandbox's (adopt).
//
// The accounts go between the two servers, never to a client.

const (
	memoryOpRows   = "memory.rows"
	memoryOpChange = "memory.change"
	memoryOpShown  = "memory.shown"
	memoryOpLetter = "memory.letter"

	memoryAdoptEvery = 30 * time.Second
)

// memoryTable is this server's own table (database/memoryboard.go).
type memoryTable interface {
	memoryStore
	ShowMemoryOn(account int, id int64, on string, serverID uint32, name string) error
	AccountCharacterName(account int, serverID uint32) (string, error)
}

// memoryChange is a change Vanilla asks of Sandbox's rows: what Do says, of account's row ID.
type memoryChange struct {
	Do      string // "add" (Row), "guild" (Row's), "show" (Row's ShownID and ShownName; 0 hides) or "remove"
	Account int
	ID      int64
	Row     database.Memory
	At      time.Time
}

// memoryAnswer answers it, or the ask for the rows. Why is one of memoryWhys, "" it was done.
type memoryAnswer struct {
	ID   int64             `json:",omitempty"`
	Rows []database.Memory `json:",omitempty"`
	Why  string            `json:",omitempty"`
}

// memoryWhys are the refusals the board tells apart; any other is "failed".
var memoryWhys = map[string]error{
	"twice": database.ErrMemoryTwice, "full": database.ErrMemoryFull, "gone": database.ErrMemoryGone,
}

func memoryWhy(err error) string {
	if err == nil {
		return ""
	}
	for why, e := range memoryWhys {
		if errors.Is(err, e) {
			return why
		}
	}
	log.Printf("MemoryBoard: for the other server: %v", err)
	return "failed"
}

func (a memoryAnswer) err() error {
	if a.Why == "" {
		return nil
	}
	if err := memoryWhys[a.Why]; err != nil {
		return err
	}
	return errors.New("the other server's board: " + a.Why)
}

// memoryShown is a character shown, asked of the server it is of.
type memoryShown struct {
	Account int
	ID      uint32
	Name    string
}

// memoryLetterAsk is a letter for To, row Row's account, at its characters on the other server. Sender is the account
// that wrote it: what it may send is counted there too, so writing from both servers is no way past it.
type memoryLetterAsk struct {
	Sender, To          int
	Row                 int64
	From, Subject, Text string
}

type memoryLetterAnswer struct {
	Copies int
	Many   bool // Sender has written enough
}

// memoryShare is the board's rows, wherever they are kept.
type memoryShare struct {
	memoryTable // this server's own
	post        *shardpost.Link
}

// away is whether the rows are the other server's.
func (s *memoryShare) away() bool { return s.post.Paired() && s.post.Home == shardchat.Vanilla }

// Share makes the board, and its letters, both servers'. table is this server's own.
func (m *MemoryBoard) Share(table memoryTable, post *shardpost.Link) {
	s := &memoryShare{memoryTable: table, post: post}
	m.db, m.post = s, post
	shardpost.On(post, memoryOpRows, func(struct{}) memoryAnswer {
		rows, err := table.Memories() // not s's: an answer asks nothing
		return memoryAnswer{Rows: rows, Why: memoryWhy(err)}
	})
	shardpost.On(post, memoryOpChange, func(c memoryChange) memoryAnswer {
		a := s.change(c)
		m.changed()
		return a
	})
	shardpost.On(post, memoryOpShown, func(shown []memoryShown) []bool {
		out := make([]bool, len(shown))
		for i, c := range shown {
			out[i] = s.holds(c)
		}
		return out
	})
	shardpost.On(post, memoryOpLetter, m.takeLetter)
}

// AdoptRows moves this server's rows to the other's until none are left (adopt), on Vanilla.
func (m *MemoryBoard) AdoptRows() {
	s, ok := m.db.(*memoryShare)
	if !ok || s.post.Home != shardchat.Vanilla {
		return
	}
	for !s.adopt() {
		time.Sleep(memoryAdoptEvery)
	}
}

// change makes a change of the rows the other server asked for.
func (s *memoryShare) change(c memoryChange) (a memoryAnswer) {
	var err error
	switch c.Do {
	case "add":
		c.Row.AccountID = c.Account
		a.ID, err = s.memoryTable.AddMemory(c.Row, c.At)
	case "guild":
		err = s.memoryTable.SetMemoryGuild(c.Account, c.ID, c.Row.Guild)
	case "show":
		if c.Row.ShownID == 0 {
			err = s.memoryTable.ShowMemory(c.Account, c.ID, 0)
		} else {
			err = s.memoryTable.ShowMemoryOn(c.Account, c.ID, string(s.post.Home.Other()), c.Row.ShownID, c.Row.ShownName)
		}
	case "remove":
		err = s.memoryTable.RemoveMemory(c.Account, c.ID)
	default:
		err = errors.New("no such change: " + c.Do)
	}
	a.Why = memoryWhy(err)
	return a
}

// ask has the other server make a change of its rows.
func (s *memoryShare) ask(c memoryChange) (int64, error) {
	a, err := shardpost.Ask[memoryChange, memoryAnswer](s.post, memoryOpChange, c)
	if err != nil {
		return 0, err
	}
	return a.ID, a.err()
}

// holds is whether c is a character of this server, its account's by that name.
func (s *memoryShare) holds(c memoryShown) bool {
	name, err := s.memoryTable.AccountCharacterName(c.Account, c.ID)
	if err != nil {
		log.Printf("MemoryBoard: character %d: %v", c.ID, err)
	}
	return err == nil && name != "" && name == c.Name
}

// Memories is the board's rows, the characters shown named as this server's players name them.
func (s *memoryShare) Memories() ([]database.Memory, error) {
	if !s.away() {
		rows, err := s.memoryTable.Memories()
		if err == nil {
			s.showTheirs(rows)
		}
		return rows, err
	}
	a, err := shardpost.Ask[struct{}, memoryAnswer](s.post, memoryOpRows, struct{}{})
	if err == nil {
		err = a.err()
	}
	if err != nil {
		return nil, err
	}
	for i := range a.Rows {
		switch r := &a.Rows[i]; {
		case r.ShownOn == string(s.post.Home):
			r.Shown = ""
			if s.holds(memoryShown{r.AccountID, r.ShownID, r.ShownName}) {
				r.Shown = r.ShownName
			}
		case r.Shown != "":
			r.Shown = s.post.Home.Other().Name(r.Shown)
		}
	}
	return a.Rows, nil
}

// showTheirs shows the other server's characters in rows: those it says their accounts have.
func (s *memoryShare) showTheirs(rows []database.Memory) {
	if !s.post.Paired() {
		return
	}
	other := s.post.Home.Other()
	var at []int
	var shown []memoryShown
	for i, r := range rows {
		if r.ShownOn == string(other) {
			at, shown = append(at, i), append(shown, memoryShown{r.AccountID, r.ShownID, r.ShownName})
		}
	}
	if len(shown) == 0 {
		return
	}
	holds, err := shardpost.Ask[[]memoryShown, []bool](s.post, memoryOpShown, shown)
	if err != nil || len(holds) != len(shown) {
		return // hidden
	}
	for k, i := range at {
		if holds[k] {
			rows[i].Shown = other.Name(rows[i].ShownName)
		}
	}
}

func (s *memoryShare) AddMemory(r database.Memory, at time.Time) (int64, error) {
	if !s.away() {
		return s.memoryTable.AddMemory(r, at)
	}
	return s.ask(memoryChange{Do: "add", Account: r.AccountID, Row: r, At: at})
}

func (s *memoryShare) SetMemoryGuild(account int, id int64, guild string) error {
	if !s.away() {
		return s.memoryTable.SetMemoryGuild(account, id, guild)
	}
	_, err := s.ask(memoryChange{Do: "guild", Account: account, ID: id, Row: database.Memory{Guild: guild}})
	return err
}

func (s *memoryShare) ShowMemory(account int, id int64, serverID uint32) error {
	if !s.away() {
		return s.memoryTable.ShowMemory(account, id, serverID)
	}
	c := memoryChange{Do: "show", Account: account, ID: id}
	if serverID != 0 {
		name, err := s.memoryTable.AccountCharacterName(account, serverID)
		if err != nil {
			return err
		}
		if name == "" {
			return database.ErrMemoryGone
		}
		c.Row = database.Memory{ShownID: serverID, ShownName: name}
	}
	_, err := s.ask(c)
	return err
}

func (s *memoryShare) RemoveMemory(account int, id int64) error {
	if !s.away() {
		return s.memoryTable.RemoveMemory(account, id)
	}
	_, err := s.ask(memoryChange{Do: "remove", Account: account, ID: id})
	return err
}

// adopt moves the rows of this server's own table to the other's, each main with its alts and the character it shows,
// and reports whether none are left. A main goes from here only once all of it is there. What is there already (the
// answer was lost, or the player registered it there itself) is left as it is. A row past what its account may have
// stays here, as the log says.
func (s *memoryShare) adopt() bool {
	own, err := s.memoryTable.Memories()
	if err != nil || len(own) == 0 {
		return err == nil
	}
	if !s.away() {
		return false
	}
	theirs, err := s.Memories()
	if err != nil {
		return false
	}
	move := func(r database.Memory) (there database.Memory, err error) {
		for _, t := range theirs {
			if t.AccountID == r.AccountID && memoryWho(t) == memoryWho(r) {
				return t, nil
			}
		}
		there = r
		there.ID, err = s.AddMemory(database.Memory{AccountID: r.AccountID, Main: r.Main, Name: r.Name, Server: r.Server, Guild: r.Guild}, time.Now())
		there.ShownOn, there.ShownID = "", 0
		return there, err
	}
	none := true
	for _, r := range own {
		if r.Main != 0 {
			continue
		}
		there, err := move(r)
		for _, a := range own {
			if err == nil && a.Main == r.ID {
				if a.Main = there.ID; there.Main != 0 {
					a.Main = there.Main // the main is an alt there
				}
				_, err = move(a)
			}
		}
		if err == nil && r.Shown != "" && there.Main == 0 && there.ShownID == 0 {
			err = s.ShowMemory(r.AccountID, there.ID, r.ShownID)
		}
		if err == nil {
			err = s.memoryTable.RemoveMemory(r.AccountID, r.ID)
		}
		if err != nil {
			none = none && errors.Is(err, database.ErrMemoryFull) // there will be no more room for it
			log.Printf("MemoryBoard: row %d was not moved to the other server: %v", r.ID, err)
			continue
		}
		log.Printf("MemoryBoard: row %d moved to the other server, where it is row %d", r.ID, there.ID)
	}
	return none
}

// deliver writes a letter to r's account, at every character it has on both servers, and says how many had it, or why
// it was not sent. The other server goes first: when it does not answer no one here has the letter either, and the
// sender is told the same whoever it is for.
func (m *MemoryBoard) deliver(p *entity.Player, sender int, r database.Memory, subject, text string) (copies int, why string) {
	if m.post.Paired() {
		a, err := shardpost.Ask[memoryLetterAsk, memoryLetterAnswer](m.post, memoryOpLetter,
			memoryLetterAsk{Sender: sender, To: r.AccountID, Row: r.ID, From: p.Name, Subject: subject, Text: text})
		switch {
		case err != nil:
			log.Printf("MemoryBoard: %s's letter to row %d: %v", p.Name, r.ID, err)
			m.notWritten(sender, r.ID)
			return 0, memoryMailAway
		case a.Many:
			return 0, memoryMailMany
		}
		copies = a.Copies
	}
	return copies + m.mail(p.Name, p.CharServerID, r.AccountID, subject, text), ""
}

// takeLetter delivers a letter from the other server to its account's characters here.
func (m *MemoryBoard) takeLetter(l memoryLetterAsk) memoryLetterAnswer {
	subject, text := consoleLine(l.Subject, gramSubjectMost), consoleBlock(l.Text, gramTextMost)
	if l.Sender <= 0 || l.To <= 0 || l.Sender == l.To || !shardPeerName(l.From) || subject == "" || text == "" {
		return memoryLetterAnswer{}
	}
	if !m.mayWrite(l.Sender, l.Row) {
		return memoryLetterAnswer{Many: true}
	}
	from := m.post.Home.Other().Name(l.From)
	n := m.mail(from, 0, l.To, subject, text)
	log.Printf("MemoryBoard: %s wrote to row %d: %d copies here", from, l.Row, n)
	return memoryLetterAnswer{Copies: n}
}
