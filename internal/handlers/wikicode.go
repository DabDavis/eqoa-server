package handlers

// /wiki (world.wiki_codes): a sign-in code for the player wiki. The wiki never
// asks for a game password; a player signs in there with a code from here
// instead: 16 characters, good for wikiCodeLife, once. The code is told in a
// line of chat to the player alone and kept only as its SHA-256, with the
// account and when it stops working (database/wikicodes.go), where the wiki's
// own program reads it. A new code takes the account's earlier ones away. A
// PS2 keeps an unknown /command to itself, so its player types "/t wiki";
// vanilla forwards the slash. Off unless world.wiki_codes is set.

import (
	"crypto/rand"
	"crypto/sha256"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// wikiWord is /wiki's word: "/wiki", "#wiki" and a PS2's "/t wiki".
const wikiWord = "wiki"

// wikiHelpLine is /help's line for /wiki, with world.wiki_codes.
const wikiHelpLine = "  /wiki - a one-time code to sign in to the player wiki (10 minutes)"

// wikiCodeLife is how long a code works.
const wikiCodeLife = 10 * time.Minute

// wikiCodeEvery is the least time between one account's codes: a held key or a
// pasted line does not write a row a keypress.
const wikiCodeEvery = 5 * time.Second

// wikiCodeLen is a code's length; wikiCodeAlphabet its letters (Crockford's
// base 32: no I, L, O or U, so nothing reads as another), 5 bits each, 80 in all.
const (
	wikiCodeLen      = 16
	wikiCodeAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
)

// wikiCodeStore is where codes are kept (database.SQLiteDB).
type wikiCodeStore interface {
	PutWikiCode(accountID int, hash []byte, made, expires time.Time) error
}

// wikiCodes is the server's code maker; nil without a database.
type wikiCodes struct {
	store wikiCodeStore
	now   func() time.Time

	mu   sync.Mutex
	last map[int]time.Time // each account's last code
}

var (
	wikiCodesOn atomic.Bool
	wikiIssuer  atomic.Pointer[wikiCodes]
)

// SetWikiCodes turns /wiki on or off (world.wiki_codes).
func SetWikiCodes(on bool) { wikiCodesOn.Store(on) }

// WikiCodesOn is whether /wiki makes codes.
func WikiCodesOn() bool { return wikiCodesOn.Load() }

func newWikiCodes(store wikiCodeStore) *wikiCodes {
	return &wikiCodes{store: store, now: time.Now, last: map[int]time.Time{}}
}

// wikiLine is whether a typed line is /wiki: "/wiki" or "#wiki" with anything
// after it, or "/t wiki" (or "/tell") with nothing after it (with text it is a
// tell), in any case.
func wikiLine(line string) bool {
	line = strings.TrimSpace(line)
	if word, _, _ := strings.Cut(line, " "); strings.EqualFold(word, "/"+wikiWord) || strings.EqualFold(word, "#"+wikiWord) {
		return true
	}
	name, body, ok := parseTell(line)
	return ok && strings.EqualFold(name, wikiWord) && strings.TrimSpace(body) == ""
}

// newWikiCode is a fresh code, from crypto/rand.
func newWikiCode() (string, error) {
	var b [wikiCodeLen]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	for i := range b {
		b[i] = wikiCodeAlphabet[b[i]&31]
	}
	return string(b[:]), nil
}

// WikiCodeHash is what is kept of a code: the SHA-256 of its 16 characters,
// upper case, nothing between them.
func WikiCodeHash(code string) []byte {
	h := sha256.Sum256([]byte(code))
	return h[:]
}

// wikiCodeLines is what the player is told: the code in four groups (the wiki
// takes it with or without the spaces).
func wikiCodeLines(code string) []string {
	return []string{
		"Wiki sign-in code: " + code[0:4] + " " + code[4:8] + " " + code[8:12] + " " + code[12:16],
		"Type it on the wiki's Sign in page within 10 minutes. It works once. Never give it to anyone.",
	}
}

// command answers /wiki: a new code for the session's account.
func (c *wikiCodes) command(sess *session.Session, me *entity.Player) {
	acct := sess.AccountID()
	if acct <= 0 {
		SendClientMessage(sess, "No wiki code can be made for this session.")
		return
	}
	now := c.now()
	c.mu.Lock()
	if last, ok := c.last[acct]; ok && now.Sub(last) < wikiCodeEvery {
		c.mu.Unlock()
		SendClientMessage(sess, "Wait a few seconds before asking for another wiki code.")
		return
	}
	for a, t := range c.last {
		if now.Sub(t) >= wikiCodeEvery {
			delete(c.last, a)
		}
	}
	c.last[acct] = now
	c.mu.Unlock()

	code, err := newWikiCode()
	if err == nil {
		err = c.store.PutWikiCode(acct, WikiCodeHash(code), now, now.Add(wikiCodeLife))
	}
	if err != nil {
		log.Printf("Wiki: account %d's code could not be made: %v", acct, err)
		SendClientMessage(sess, "A wiki code could not be made. Try again in a minute.")
		return
	}
	for _, l := range wikiCodeLines(code) {
		SendClientMessage(sess, l)
	}
	log.Printf("Wiki: account %d was given a sign-in code", acct)
}
