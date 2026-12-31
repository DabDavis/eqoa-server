package handlers

import (
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/playertext"
	"github.com/eqoa/server/internal/session"
)

// The chat filter (the owner, 2026-12-19): hate-speech slurs are starred out
// of every line a player sends other players (say, shout, tells and
// whispers, group, raid and guild chat, the Hardcore channel, mail), for
// every hearer and whatever their own profanity setting, before anyone is
// shown it; and a name with one is refused (refusedName). The sender is
// told, at most once a minute, and each line it changed is kept for the
// GMs (chatfilterhits, and a "ChatFilter:" log line). It mutes no one.
//
// The words are the chatfilter table's (database/chatfilter.go), read at
// start and after each edit on the GM panel, each a whole word or a prefix.
// A line is read for them the way people spell round a filter: letters in
// any case, digits and signs typed for letters (0 o, 1 and ! i, 3 e, 4 and
// @ a, 5 and $ s, 7 t), signs between a word's letters left out ("n.i.g"),
// a letter typed more times than the word has it ("niiiiig"), and three or
// more single letters with spaces between ("f a g") read as one word. A
// letter typed fewer times than the word has it is another word ("con" is
// not "coon"), and a word is matched whole or from its start, never inside
// another ("raccoon", "snigger" pass). A letter past ASCII is read as the one it
// looks like (playertext.Read), in the list as in the line; one like none is
// itself, so the list may hold a word of any alphabet.

// chatFilterWarn is what the sender is told (in red, at most once a minute).
const chatFilterWarn = "Hate-speech slurs aren't allowed here; your message was sent with them starred out. See the Code of Conduct."

// chatFilterWarnEvery is the least time between one character's warnings.
const chatFilterWarnEvery = time.Minute

// letterRun is a letter and how many times it is typed in a row.
type letterRun struct {
	c rune
	n int
}

// filterWord is a word of the list, read as runs of letters.
type filterWord struct {
	word   string
	runs   []letterRun
	prefix bool
}

// chatFilter is the list, compiled.
type chatFilter struct {
	byFirst map[rune][]filterWord
	inName  []string // matched anywhere in a name (refusedName): the prefixes and the long words
}

var (
	chatFilterNow   atomic.Pointer[chatFilter]
	chatFilterStore atomic.Pointer[chatFilterRecorder]
	chatFilterShard atomic.Value // string

	chatFilterWarnMu   sync.Mutex
	chatFilterWarnLast = map[uint32]time.Time{}
)

// chatFilterRecorder keeps the hits (database.SQLiteDB).
type chatFilterRecorder struct {
	add func(database.ChatFilterHit) error
}

// chatFilterSource is where the list is read from (database.SQLiteDB).
type chatFilterSource interface {
	ChatFilterEntries() ([]database.ChatFilterEntry, error)
	AddChatFilterHit(database.ChatFilterHit) error
}

// SetChatFilter reads the list from db and keeps its hits there, the shard's
// name with each (cfg.GM.ShardID).
func SetChatFilter(db chatFilterSource, shard string) error {
	if shard == "" {
		shard = "heirloom"
	}
	chatFilterShard.Store(shard)
	if db == nil {
		return nil
	}
	chatFilterStore.Store(&chatFilterRecorder{add: db.AddChatFilterHit})
	return ReloadChatFilter(db)
}

// ReloadChatFilter reads the list again (after a GM panel edit).
func ReloadChatFilter(db chatFilterSource) error {
	if db == nil {
		return nil
	}
	entries, err := db.ChatFilterEntries()
	if err != nil {
		return err
	}
	setChatFilterEntries(entries)
	log.Printf("ChatFilter: %d words", len(entries))
	return nil
}

// setChatFilterEntries compiles the list.
func setChatFilterEntries(entries []database.ChatFilterEntry) {
	f := &chatFilter{byFirst: map[rune][]filterWord{}}
	for _, e := range entries {
		w := strings.ToLower(strings.TrimSpace(e.Pattern))
		runs := letterRunsOf([]rune(normalizeWord(w)))
		if len(runs) == 0 {
			continue
		}
		f.byFirst[runs[0].c] = append(f.byFirst[runs[0].c], filterWord{word: w, runs: runs, prefix: e.Prefix})
		if e.Prefix || len([]rune(w)) >= 6 {
			f.inName = append(f.inName, normalizeWord(w))
		}
	}
	chatFilterNow.Store(f)
}

// leet is a sign or digit typed for a letter.
var leet = map[rune]rune{'0': 'o', '1': 'i', '!': 'i', '3': 'e', '4': 'a', '@': 'a', '5': 's', '$': 's', '7': 't'}

// normalizeWord is a word as matched: lower case, signs typed for letters
// read as those letters, any other sign or digit left out.
func normalizeWord(w string) string {
	var b strings.Builder
	for _, r := range w {
		if l := filterLetter(r, playertext.Read); l != 0 {
			b.WriteRune(l)
		}
	}
	return b.String()
}

// filterLetter is the letter r is matched as, a letter past ASCII read by as; 0
// for a sign or digit that is none.
func filterLetter(r rune, as func(rune) rune) rune {
	if l, ok := leet[playertext.Plain(r)]; ok {
		return l
	}
	if wordLetter(r) {
		return as(r)
	}
	return 0
}

// badPieces are the parts of runes[from:to+1], a word of a line that is not on
// the list whole, that are: the pieces between its letters like no Latin one,
// and between its signs past ASCII, as a language written without spaces has
// them round a word. Only a word with Latin letters and others has any.
func (f *chatFilter) badPieces(runes []rune, from, to int) [][2]int {
	ascii, latin := true, false
	for _, c := range runes[from : to+1] {
		ascii = ascii && c < 0x80
		latin = latin || playertext.Latin(c)
	}
	if ascii || !latin {
		return nil
	}
	var out [][2]int
	for _, as := range []func(rune) rune{playertext.Read, playertext.ReadLoose} {
		for _, signs := range []bool{false, true} { // signs past ASCII left out of a word, or its end
			var letters []rune
			first, last := 0, 0
			end := func() {
				if f.bad(letterRunsOf(letters)) {
					out = append(out, [2]int{first, last})
				}
				letters = letters[:0]
			}
			for k := from; k <= to; k++ {
				l := filterLetter(runes[k], as)
				switch {
				case l >= 0x80, l == 0 && signs && runes[k] >= 0x80:
					end()
				case l != 0:
					if len(letters) == 0 {
						first = k
					}
					letters, last = append(letters, l), k
				}
			}
			end()
		}
	}
	return out
}

// letterRunsOf is letters as runs.
func letterRunsOf(letters []rune) []letterRun {
	var out []letterRun
	for _, c := range letters {
		if n := len(out); n > 0 && out[n-1].c == c {
			out[n-1].n++
			continue
		}
		out = append(out, letterRun{c, 1})
	}
	return out
}

// matches is whether letters (as runs) are the word: the same letters in the
// same order, each typed at least as many times as the word has it; all of
// them for a whole word, its start for a prefix.
func (w filterWord) matches(runs []letterRun) bool {
	if len(runs) < len(w.runs) || (!w.prefix && len(runs) != len(w.runs)) {
		return false
	}
	for i, r := range w.runs {
		if runs[i].c != r.c || runs[i].n < r.n {
			return false
		}
	}
	return true
}

// woop is "woop" and "woops", however drawn out ("wooops"): the cheer and the
// oops, which read as a listed word with its "o" doubled (petition 8585).
func woop(runs []letterRun) bool {
	return (len(runs) == 3 || len(runs) == 4 && runs[3].c == 's') &&
		runs[0] == letterRun{'w', 1} && runs[1].c == 'o' && runs[1].n > 1 && runs[2].c == 'p'
}

// bad is whether a word (as runs) is on the list.
func (f *chatFilter) bad(runs []letterRun) bool {
	if f == nil || len(runs) == 0 || woop(runs) {
		return false
	}
	for _, w := range f.byFirst[runs[0].c] {
		if w.matches(runs) {
			return true
		}
	}
	return false
}

// filterToken is a word of a line: where it is (runes, its first and its last)
// and its letters.
type filterToken struct {
	from, to int
	letters  []rune
}

// tokens are the line's words: each run of characters between spaces, its
// signs at either end dropped and those inside read as letters or left out
// (normalizeWord).
func filterTokens(runes []rune) []filterToken {
	var out []filterToken
	for i := 0; i < len(runes); {
		if unicode.IsSpace(runes[i]) {
			i++
			continue
		}
		j := i
		for j < len(runes) && !unicode.IsSpace(runes[j]) {
			j++
		}
		// the signs at either end are no part of the word ("word." "(word)"
		// "word!"): only a digit typed for a letter is ("n1gg4")
		a, b := i, j-1
		for a <= b && !wordEdge(runes, a, i, j) {
			a++
		}
		for b >= a && !wordEdge(runes, b, i, j) {
			b--
		}
		if a <= b {
			letters := []rune(normalizeWord(string(runes[a : b+1])))
			if len(letters) > 0 {
				out = append(out, filterToken{from: a, to: b, letters: letters})
			}
		}
		i = j
	}
	return out
}

// wordEdge is whether runes[k], at an end of the word runes[i:j], is part of
// it: a letter, or a digit typed for one in a word with letters.
func wordEdge(runes []rune, k, i, j int) bool {
	if wordLetter(runes[k]) {
		return true
	}
	if c := playertext.Plain(runes[k]); leet[c] == 0 || !unicode.IsDigit(c) {
		return false
	}
	for m := i; m < j; m++ {
		if m != k && wordLetter(runes[m]) {
			return true
		}
	}
	return false
}

// filterHate is text with every word on the list starred, letter for letter
// (the spaces kept, so the line is as long as it was), and whether it changed.
func filterHate(text string) (string, bool) {
	f := chatFilterNow.Load()
	if f == nil || text == "" {
		return text, false
	}
	runes := []rune(text)
	toks := filterTokens(runes)
	changed := false
	star := func(from, to int) {
		for k := from; k <= to; k++ {
			if !unicode.IsSpace(runes[k]) {
				runes[k] = '*'
			}
		}
		changed = true
	}
	for i := 0; i < len(toks); i++ {
		if f.bad(letterRunsOf(toks[i].letters)) {
			star(toks[i].from, toks[i].to)
			continue
		}
		for _, p := range f.badPieces(runes, toks[i].from, toks[i].to) {
			star(p[0], p[1])
		}
		// three or more single letters in a row, spaced: one word ("f a g")
		if len(toks[i].letters) != 1 {
			continue
		}
		j := i
		for j+1 < len(toks) && len(toks[j+1].letters) == 1 {
			j++
		}
		if j-i+1 >= 3 {
			var letters []rune
			for k := i; k <= j; k++ {
				letters = append(letters, toks[k].letters...)
			}
			// the whole run, or a word at its start ("n i g g a s")
			if f.bad(letterRunsOf(letters)) {
				star(toks[i].from, toks[j].to)
			}
			i = j
		}
	}
	if !changed {
		return text, false
	}
	return string(runes), true
}

// hateInName is whether a name (one word, or a label) carries a word of the
// list: a word of it on the list, or a prefix or long word anywhere in it
// (its letters drawn out or not).
func hateInName(name string) bool {
	f := chatFilterNow.Load()
	if f == nil {
		return false
	}
	if _, changed := filterHate(name); changed {
		return true
	}
	runs := letterRunsOf([]rune(normalizeWord(name)))
	for _, w := range f.inName {
		if runsContain(runs, letterRunsOf([]rune(w))) {
			return true
		}
	}
	return false
}

// runsContain is whether the letters of w (as runs) are in runs, one after
// another, each typed at least as many times.
func runsContain(runs, w []letterRun) bool {
	for i := 0; i+len(w) <= len(runs); i++ {
		ok := true
		for k, r := range w {
			if runs[i+k].c != r.c || runs[i+k].n < r.n {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// hateFiltered is a line a player sends on channel with the list's words
// starred: the sender told (at most once a minute) and the line kept for the
// GMs when it changed. Its links stay where they were: a starred word keeps
// its length.
func hateFiltered(sess *session.Session, p *entity.Player, channel string, line chatText) chatText {
	original := line.text
	if line = hateStarred(line); line.text != original {
		recordHate(sess, p, channel, original, line.text)
	}
	return line
}

// hateStarred is a line with the list's words starred, no one told and
// nothing kept: a line from the other shard, which kept it when it was said
// there (and starred it, so this is a second look, for a server behind).
func hateStarred(line chatText) chatText {
	out, changed := filterHate(line.text)
	if !changed {
		return line
	}
	line.text = out
	if line.ps2 != "" {
		line.ps2, _ = filterHate(line.ps2)
	}
	return line
}

// hateFilteredText is hateFiltered of plain text (mail).
func hateFilteredText(sess *session.Session, p *entity.Player, channel, text string) string {
	out, changed := filterHate(text)
	if !changed {
		return text
	}
	recordHate(sess, p, channel, text, out)
	return out
}

// recordHate tells the sender and keeps the hit.
func recordHate(sess *session.Session, p *entity.Player, channel, original, filtered string) {
	var id uint32
	name := ""
	if p != nil {
		id, name = uint32(p.ServerID), p.Name
	}
	log.Printf("ChatFilter: %s (%d) on %s: %q -> %q", name, id, channel, original, filtered)
	now := time.Now()
	if sess != nil {
		chatFilterWarnMu.Lock()
		last, seen := chatFilterWarnLast[id]
		warn := !seen || now.Sub(last) >= chatFilterWarnEvery
		if warn {
			chatFilterWarnLast[id] = now
		}
		chatFilterWarnMu.Unlock()
		if warn {
			SendColoredChat(sess, chatFilterWarn, 255, 64, 64)
		}
	}
	if r := chatFilterStore.Load(); r != nil && r.add != nil {
		shard, _ := chatFilterShard.Load().(string)
		hit := database.ChatFilterHit{At: now, Shard: shard, ServerID: id, CharName: name, Channel: channel,
			Original: original, Filtered: filtered}
		go func() {
			if err := r.add(hit); err != nil {
				log.Printf("ChatFilter: keeping a hit: %v", err)
			}
		}()
	}
}
