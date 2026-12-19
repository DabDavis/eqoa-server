package database

import (
	_ "embed"
	"fmt"
	"strings"
	"time"
)

// The chat filter's list and what it caught (the owner, 2026-12-19: hate
// speech kept out of what players see; handlers/chatfilter.go). chatfilter
// holds the words, each a whole word or a prefix (kind), editable by an
// admin on the GM panel and read once at start and after each edit;
// chatfilterhits keeps each line it changed, with who said it, where and
// what it said, for the GMs to read. A fresh table is filled from
// chatfilter_seed.txt, whose words are kept rot13'd so the file does not
// spell them out.

const chatFilterSchema = `
	CREATE TABLE IF NOT EXISTS chatfilter (
		id      INTEGER PRIMARY KEY,
		pattern TEXT NOT NULL UNIQUE,
		kind    TEXT NOT NULL DEFAULT 'word' CHECK (kind IN ('word', 'prefix')),
		enabled INTEGER NOT NULL DEFAULT 1,
		note    TEXT NOT NULL DEFAULT ''
	);
	CREATE TABLE IF NOT EXISTS chatfilterhits (
		id       INTEGER PRIMARY KEY,
		at       TEXT NOT NULL,
		shard    TEXT NOT NULL DEFAULT '',
		serverid INTEGER NOT NULL DEFAULT 0,
		charname TEXT NOT NULL DEFAULT '',
		channel  TEXT NOT NULL DEFAULT '',
		original TEXT NOT NULL DEFAULT '',
		filtered TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX IF NOT EXISTS chatfilterhits_at ON chatfilterhits (at);
	CREATE INDEX IF NOT EXISTS chatfilterhits_char ON chatfilterhits (serverid);`

//go:embed chatfilter_seed.txt
var chatFilterSeed string

// ChatFilterEntry is one word of the chat filter's list.
type ChatFilterEntry struct {
	Pattern string // lower case, as matched
	Prefix  bool   // a prefix (kind 'prefix'), else a whole word
}

// ChatFilterHit is one line the chat filter changed.
type ChatFilterHit struct {
	At                 time.Time
	Shard              string
	ServerID           uint32
	CharName, Channel  string
	Original, Filtered string
}

func (db *SQLiteDB) ensureChatFilter() error {
	if _, err := db.Exec(chatFilterSchema); err != nil {
		return fmt.Errorf("chatfilter: %w", err)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM chatfilter`).Scan(&n); err != nil {
		return fmt.Errorf("chatfilter: %w", err)
	}
	if n > 0 {
		return nil
	}
	for _, e := range chatFilterSeedRows() {
		if _, err := db.Exec(`INSERT OR IGNORE INTO chatfilter (pattern, kind, note) VALUES (?, ?, ?)`,
			e.pattern, e.kind, e.note); err != nil {
			return fmt.Errorf("chatfilter seed: %w", err)
		}
	}
	return nil
}

type chatFilterSeedRow struct{ pattern, kind, note string }

// chatFilterSeedRows are chatfilter_seed.txt's rows, their words read back
// from rot13.
func chatFilterSeedRows() []chatFilterSeedRow {
	var out []chatFilterSeedRow
	for _, line := range strings.Split(chatFilterSeed, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.SplitN(line, "|", 3)
		if len(f) < 2 {
			continue
		}
		r := chatFilterSeedRow{kind: f[0], pattern: rot13(f[1])}
		if len(f) == 3 {
			r.note = f[2]
		}
		out = append(out, r)
	}
	return out
}

func rot13(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z':
			return 'a' + (r-'a'+13)%26
		case r >= 'A' && r <= 'Z':
			return 'A' + (r-'A'+13)%26
		}
		return r
	}, s)
}

// ChatFilterEntries is the chat filter's list, its enabled words.
func (db *SQLiteDB) ChatFilterEntries() ([]ChatFilterEntry, error) {
	rows, err := db.Query(`SELECT pattern, kind FROM chatfilter WHERE enabled != 0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChatFilterEntry
	for rows.Next() {
		var p, k string
		if err := rows.Scan(&p, &k); err != nil {
			return nil, err
		}
		p = strings.ToLower(strings.TrimSpace(p))
		if p == "" {
			continue
		}
		out = append(out, ChatFilterEntry{Pattern: p, Prefix: k == "prefix"})
	}
	return out, rows.Err()
}

// AddChatFilterHit keeps a line the chat filter changed.
func (db *SQLiteDB) AddChatFilterHit(h ChatFilterHit) error {
	_, err := db.Exec(`INSERT INTO chatfilterhits (at, shard, serverid, charname, channel, original, filtered)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, h.At.UTC().Format(time.RFC3339), h.Shard, h.ServerID, h.CharName,
		h.Channel, h.Original, h.Filtered)
	return err
}
