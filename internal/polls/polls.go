// Package polls holds account ballots in a dedicated file shared by shards
// of the same login service. The game never needs access to a report.
package polls

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"

	_ "modernc.org/sqlite"
)

type Definition struct {
	ID        string     `json:"id"`
	Title     string     `json:"title"`
	Questions []Question `json:"questions"`
}

type Question struct {
	Text    string   `json:"text"`
	Choices []string `json:"choices"`
}

const Pause = "Finish later"

// A full six-choice box uses the client's own Close to pause. It can
// never carry a seventh answer, even when newer clients have extra room.
const (
	maxChoices = 6
	closeHint  = " Close to pause."
)

func (q Question) Menu() (string, []string) {
	if len(q.Choices) == maxChoices {
		return q.Text + closeHint, q.Choices
	}
	return q.Text, slices.Concat(q.Choices, []string{Pause})
}

var validID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

// The old client limits a 0x0034 to a 127-unit prompt and six
// 63-unit answers. Reserve room for progress and a pause hint if needed.
func validText(s string, limit int) bool {
	return s != "" && s == strings.TrimSpace(s) &&
		len(utf16.Encode([]rune(s))) <= limit &&
		!strings.ContainsAny(s, "|%") && strings.IndexFunc(s, unicode.IsControl) < 0
}

func (d Definition) Validate() error {
	if !validID.MatchString(d.ID) || !validText(d.Title, 45) || len(d.Questions) < 1 || len(d.Questions) > 99 {
		return errors.New("need a unique short id, title (1-45 characters) and 1-99 questions")
	}
	for i, q := range d.Questions {
		if len(q.Choices) < 2 || len(q.Choices) > maxChoices {
			return fmt.Errorf("question %d needs 2-6 choices", i+1)
		}
		limit := 118
		if len(q.Choices) == maxChoices {
			limit -= len(closeHint)
		}
		if !validText(q.Text, limit) {
			return fmt.Errorf("question %d needs valid text of 1-%d UTF-16 units", i+1, limit)
		}
		seen := map[string]bool{strings.ToLower(Pause): true}
		for j, c := range q.Choices {
			key := strings.ToLower(c)
			if !validText(c, 63) || seen[key] {
				return fmt.Errorf("question %d choice %d invalid, reserved or repeated", i+1, j+1)
			}
			seen[key] = true
		}
	}
	return nil
}

type Store struct{ db *sql.DB }

func (s *Store) Close() error { return s.db.Close() }

// Open only existing, initialized files. A misspelled path should never
// accidentally start a second, independent set of ballots.
func Open(path string, readOnly bool) (*Store, error) {
	db, err := connect(path, readOnly)
	if err != nil {
		return nil, err
	}
	var version int
	if err := db.QueryRow("SELECT version FROM poll_schema").Scan(&version); err != nil || (version != 1 && version != 2) {
		db.Close()
		return nil, fmt.Errorf("%s is not an initialized poll database (schema 1 or 2)", path)
	}
	return &Store{db}, nil
}

func connect(path string, readOnly bool) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	mode := "rw"
	if readOnly {
		mode = "ro"
	}
	u := url.URL{Scheme: "file", Path: "/" + strings.TrimLeft(filepath.ToSlash(abs), "/")}
	db, err := sql.Open("sqlite", u.String()+"?mode="+mode+"&_pragma=busy_timeout(1500)&_pragma=foreign_keys(1)")
	if err == nil {
		db.SetMaxOpenConns(1)
	}
	return db, err
}

// Init creates a private file, never adding poll tables to a world database.
func Init(path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	db, err := connect(path, false)
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.Exec(`
        PRAGMA journal_mode=WAL;
        BEGIN;
        CREATE TABLE poll_schema(version INTEGER NOT NULL);
        INSERT INTO poll_schema VALUES (1);
        CREATE TABLE polls (
            id TEXT PRIMARY KEY, definition TEXT NOT NULL,
            opened TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP, closed TEXT
        );
        CREATE UNIQUE INDEX one_active ON polls((1)) WHERE closed IS NULL;
        CREATE TABLE tickets (
            poll TEXT NOT NULL REFERENCES polls(id), account INTEGER NOT NULL CHECK(account>0),
            submitted INTEGER NOT NULL CHECK(submitted>0), PRIMARY KEY(poll,account)
        );
        CREATE TABLE ballots (
            poll TEXT NOT NULL REFERENCES polls(id), account INTEGER NOT NULL CHECK(account>0),
            state TEXT NOT NULL DEFAULT 'offered' CHECK(state IN ('offered','later','partial','skipped','complete')),
            answers TEXT NOT NULL DEFAULT '[]', revision INTEGER NOT NULL DEFAULT 0,
            updated TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP, PRIMARY KEY(poll,account)
        );
        COMMIT;`)
	return err
}

var ErrStale = errors.New("poll closed or ballot changed")

type Ballot struct {
	Definition
	account  int
	revision int
	answers  []int
}

func (b *Ballot) Next() int      { return len(b.answers) }
func (b *Ballot) Complete() bool { return b.Next() == len(b.Questions) }

// Offer returns nil if there is nothing to ask. Count accounts offered
// the poll once, even when two characters enter together on different shards.
func (s *Store) Offer(account int) (*Ballot, error) {
	if account <= 0 {
		return nil, errors.New("missing account")
	}
	var def, answers string
	b := &Ballot{account: account}
	// A follow-up is eligible only after this account has submitted its
	// original ballot. Read both states in one snapshot across the shards.
	err := s.db.QueryRow(`SELECT p.definition,coalesce(b.answers,'[]'),coalesce(b.revision,-1)
        FROM polls p LEFT JOIN ballots b ON b.poll=p.id AND b.account=?1
        WHERE p.closed IS NULL AND coalesce(b.state,'') NOT IN ('complete','skipped')
          AND (json_extract(p.definition,'$.follows') IS NULL OR EXISTS (
            SELECT 1 FROM ballots prior WHERE prior.poll=json_extract(p.definition,'$.follows')
              AND prior.account=?1 AND prior.state='complete'
          ))`, account).Scan(&def, &answers, &b.revision)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(def), &b.Definition); err != nil {
		return nil, err
	}
	if err := b.Validate(); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(answers), &b.answers); err != nil || b.Next() >= len(b.Questions) {
		return nil, errors.New("invalid poll progress")
	}
	if b.revision < 0 {
		res, err := s.db.Exec(`INSERT INTO ballots(poll,account)
            SELECT id,? FROM polls WHERE id=? AND closed IS NULL
            ON CONFLICT(poll,account) DO NOTHING`, account, b.ID)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return nil, nil
		}
		b.revision = 0
	}
	return b, nil
}

const (
	Later = -1
	Never = -2
	Start = -3
)

// Save records a menu action or advances one question. A second session with an older
// revision cannot overwrite an answer, the opt-out, or a finished ballot.
func (s *Store) Save(b *Ballot, choice int) error {
	if b.Complete() {
		return ErrStale
	}
	state, answers := "partial", b.answers
	switch choice {
	case Start:
		// Check the revision and open poll before showing any questions.
	case Later:
		state = "later"
	case Never:
		state, answers = "skipped", []int{}
	default:
		if choice < 0 || choice >= len(b.Questions[b.Next()].Choices) {
			return errors.New("invalid choice")
		}
		answers = append(answers, choice)
		if len(answers) == len(b.Questions) {
			state = "complete"
		}
	}
	data, err := json.Marshal(answers)
	if err != nil {
		return err
	}
	res, err := s.db.Exec(`UPDATE ballots SET state=?, answers=?,revision=revision+1,updated=CURRENT_TIMESTAMP
        WHERE poll=? AND account=? AND revision=? AND state NOT IN ('skipped','complete')
        AND EXISTS (SELECT 1 FROM polls WHERE id=? AND closed IS NULL)`, state, string(data), b.ID, b.account, b.revision, b.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrStale
	}
	b.answers = answers
	b.revision++
	return nil
}
