package handlers

import (
	"log"
	"strings"
	"unicode"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/playertext"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// The profanity filter (F3 20261021-011737: "need chat and name filters").
// It is the server's in the game too: CLIENT's action 0x0B052000 sends
// opcode 0x0045 with nothing in it, and the server answers 0x0045 with the
// filter's new state, a zigzag on/off, which Msg0045 shows as "Profanity
// Filter: On" or "Off" (WORDS.TXT 550-552). The server masks what a player
// with the filter on hears; it is on at every login. A shout's slurs are
// masked for everyone, whatever their setting (shoutLineFor). A character's
// name is refused at creation when it carries a word of the High filter or
// worse (profanity_names.go).

// profaneRoots mask any word they begin ("fucking", "shitty"): roots no
// clean word begins.
var profaneRoots = []string{
	"fuck", "shit", "cunt", "bitch", "nigg", "faggot", "whore", "wank",
	"dildo", "twat", "jizz", "pussy", "penis", "vagina", "motherfuck",
	// the second pass (the GM Jibrish, 2026-12-09): sexual and fetish words
	"vulva", "scrot", "testicle", "ballsack", "nutsack", "schlong", "cooch",
	"poontang", "punani", "cameltoe", "fellat", "cunniling", "rimjob",
	"footjob", "titjob", "deepthroat", "bukkake", "creampie", "sodom",
	"sperm", "orgasm", "clit", "blowjob", "handjob", "sploog", "futanari",
	"lolicon", "shotacon", "bdsm", "bondage", "dominatrix", "femdom",
	"strapon", "buttplug", "vibrator", "fleshlight",
}

// cumFair begin the clean words that begin with "cum", which every other
// word that does is masked for ("cumming", "cumshot"; the GM Jibrish,
// 2026-12-09: "anything sexual with cum in it").
//
// From "cumpl" on they are the other languages the client has, as they are read
// without their marks (wordSpans): Spanish's cumplir and cumpleaños and
// Portuguese's cumprir and cumprimento (to fulfil, birthday, greeting), cumbia,
// Portuguese's cumeeira (a ridge), and Turkish's cümle, cümbüş, cumhuriyet and
// cumartesi (sentence, revel, republic, Saturday). Each is as long as it takes
// to begin no English word; the shorter forms are fairWords'.
var cumFair = []string{"cumul", "cumber", "cumbr", "cumin", "cumquat",
	"cumpli", "cumplel", "cumplem", "cumplen", "cumplean", "cumplam", "cumpri", "cumpram", "cumbia", "cumead", "cumeei",
	"cumle", "cumbus", "cumhur", "cumartes", "cumalar"}

// fairWords are whole words of the client's languages that begin as one of
// profaneRoots or "cum" does and are clean, read without their marks. No English
// word is one: "wanker", "wanked" and "wanking" are masked beside German's.
var fairWords = map[string]bool{
	// Spanish, to fulfil; Portuguese, the same, and a summit
	"cumple": true, "cumples": true, "cumplo": true, "cumpla": true, "cumplas": true, "cumplan": true, "cumplase": true,
	"cumpre": true, "cumpres": true, "cumprem": true, "cumpro": true, "cumpra": true, "cumpras": true,
	"cume": true, "cumes": true,
	// Turkish: Friday, a bay window, a splash
	"cuma": true, "cumaya": true, "cumayi": true, "cumada": true, "cumadan": true, "cumanin": true, "cumasi": true,
	"cumalik": true, "cumayla": true, "cumaki": true, "cumali": true,
	"cumba": true, "cumbasi": true, "cumbali": true, "cumbur": true, "cumburlop": true,
	// German: to sway, and fickle
	"wanke": true, "wanken": true, "wankst": true, "wankt": true, "wankte": true, "wankten": true, "wanktest": true,
	"wankend": true, "wankende": true, "wankenden": true, "wankender": true, "wankendem": true, "wankendes": true,
	"wankel": true, "wankelmut": true, "wankelmuts": true, "wankelmutig": true, "wankelmutige": true,
	"wankelmutigen": true, "wankelmutiger": true, "wankelmutiges": true, "wankelmutigkeit": true, "wankelmotor": true,
}

// markedFair are clean words that only their marks tell from a masked one, which
// stays masked without them: French's grater and grated, Portuguese's and
// Spanish's snuff, Portuguese's smooth talk. None is a slur's reading.
var markedFair = map[string]bool{"râpe": true, "râpé": true, "rapé": true, "lábia": true}

// profaneWords are masked as whole words only: each is the start of a clean
// word too ("ass" in "assist", "cock" in "cockatrice", which Tunaria has).
var profaneWords = map[string]bool{
	"ass": true, "asses": true, "asshole": true, "assholes": true,
	"arse": true, "arsehole": true, "bastard": true, "bastards": true,
	"cock": true, "cocks": true, "cocksucker": true, "dick": true,
	"dicks": true, "dickhead": true, "fag": true, "fags": true,
	"slut": true, "sluts": true, "slutty": true, "piss": true,
	"pissed": true, "prick": true, "pricks": true, "cum": true,
	"tits": true, "titties": true, "boobs": true, "boner": true,
	"retard": true, "retarded": true, "rape": true, "douche": true,
	"douchebag": true,
	// the second pass (2026-12-09): labial, scatter, trimming, peg, spunky,
	// lollipop and Futaba are clean, so these are whole words
	"labia": true, "areola": true, "areolas": true, "areolae": true,
	"erection": true, "erections": true, "semen": true, "anal": true,
	"anally": true, "anus": true, "spunk": true, "spunks": true,
	"spunked": true, "hardon": true, "hardons": true, "condom": true,
	"condoms": true, "rimming": true, "pegging": true, "scat": true,
	"loli": true, "lolis": true, "futa": true, "futas": true,
}

// nameRoots refuse a label that has one anywhere in it (ProfaneLabel): a
// word of it may hide its root ("Shitlord"), and none of these is inside a
// fair name (Grapes, Hancock, Cassandra, Titania and Dickens pass). A
// character's name has refusedName's stricter rules.
var nameRoots = []string{
	"fuck", "shit", "cunt", "bitch", "nigg", "faggot", "whore", "wank",
	"dildo", "twat", "jizz", "pussy", "penis", "vagina", "asshole", "slut",
}

// profane is whether one word (letters, any case) is masked.
func profane(word string) bool {
	w := strings.ToLower(word)
	if fairWords[w] {
		return false
	}
	if profaneWords[w] {
		return true
	}
	for _, r := range profaneRoots {
		if strings.HasPrefix(w, r) {
			return true
		}
	}
	if strings.HasPrefix(w, "cum") {
		for _, f := range cumFair {
			if strings.HasPrefix(w, f) {
				return false
			}
		}
		return true
	}
	return false
}

// lineFor is the line p hears: as said with the filter off, only the slurs
// masked at Medium (its client's setting, petition 1625), every profane word
// and slur at High (every login's).
func lineFor(p *entity.Player, line string) string {
	if p == nil || p.ProfanityFilterOff {
		return line
	}
	if p.ProfanityFilterMedium {
		return maskWords(line, slur)
	}
	return maskProfanity(line)
}

// shoutLineFor is the shout p hears: lineFor's, but never less than Medium,
// so a player with the filter off has its slurs masked too (jibrish,
// 2026-11-29: "turn the slur word filter (the middle one) on always in /shout
// chat on both servers"). High stays High, and no one's setting changes: every
// other channel is still lineFor's.
func shoutLineFor(p *entity.Player, line string) string {
	return maskWords(lineFor(p, line), slur)
}

// maskProfanity is text with every profane word's or slur's letters starred
// (the High filter); the spaces, the punctuation and the clean words stay as
// they were.
func maskProfanity(text string) string {
	return maskWords(text, func(w string) bool { return profane(w) || slur(w) })
}

// maskWords is text with the letters of every word bad says is one starred. A
// word with letters past ASCII is read as it looks (wordSpans).
func maskWords(text string, bad func(string) bool) string {
	runes := []rune(text)
	changed := false
	for i := 0; i < len(runes); {
		if !wordLetter(runes[i]) {
			i++
			continue
		}
		j := i
		for j < len(runes) && wordLetter(runes[j]) {
			j++
		}
		for _, w := range wordSpans(runes[i:j], bad) {
			for k := i + w[0]; k < i+w[1]; k++ {
				runes[k] = '*'
			}
			changed = true
		}
		i = j
	}
	if !changed {
		return text
	}
	return string(runes)
}

// wordLetter is whether c is a letter of a word: one that is, or a sign drawn as
// one (a circled one).
func wordLetter(c rune) bool {
	return unicode.IsLetter(c) || c >= 0x80 && playertext.Latin(c)
}

// wordSpans are the parts of word, from and to, that bad says are a word of its
// list: all of it, or none, for an ASCII one. One with other letters is read as a
// reader sees it (playertext.Read: an accent off, a Cyrillic or Greek letter as
// the Latin one it is drawn as), whole; and, when it has Latin letters, in the
// pieces between the letters like none of them too, as a language written
// without spaces runs on into the next word.
func wordSpans(word []rune, bad func(string) bool) [][2]int {
	ascii, latin := true, false
	for _, c := range word {
		ascii = ascii && c < 0x80
		latin = latin || playertext.Latin(c)
	}
	if ascii {
		if bad(string(word)) {
			return [][2]int{{0, len(word)}}
		}
		return nil
	}
	if markedFair[strings.ToLower(string(word))] {
		return nil
	}
	read := func(as func(rune) rune) []rune {
		out := make([]rune, len(word))
		for i, c := range word {
			out[i] = as(c)
		}
		return out
	}
	strict := read(playertext.Read)
	if bad(string(strict)) {
		return [][2]int{{0, len(word)}}
	}
	if !latin {
		return nil
	}
	var out [][2]int
	for _, letters := range [][]rune{strict, read(playertext.ReadLoose)} {
		for i := 0; i < len(letters); i++ {
			j := i
			for j < len(letters) && letters[j] < 0x80 {
				j++
			}
			if j > i && bad(string(letters[i:j])) {
				out = append(out, [2]int{i, j})
			}
			i = j
		}
	}
	return out
}

// profaneName is whether a label holds one of nameRoots.
func profaneName(name string) bool {
	n := strings.ToLower(name)
	for _, r := range nameRoots {
		if strings.Contains(n, r) {
			return true
		}
	}
	return false
}

// ProfaneLabel is whether a name players give a thing is refused (a community
// map mark's: mapmarks.go): a word of it the chat would mask, or one of
// nameRoots anywhere in it.
func ProfaneLabel(name string) bool {
	return profaneName(name) || maskProfanity(name) != name || hateInName(name)
}

// HandleProfanityFilter is 0x0045 from the client: the filter turned over,
// and its new state told (Msg0045's zigzag). The retail client's menus never
// send it (no entry carries action 0x0B052000), so /filter in the chat line
// does the same (HandleSayChat); msg may be nil.
func (h *ChatHandler) HandleProfanityFilter(sess *session.Session, msg *protocol.Message) error {
	if h.gameWorld == nil {
		return nil
	}
	p := h.gameWorld.SessionPlayer(sess)
	if p == nil {
		return nil
	}
	// on (High or Medium) turns off; off turns on at High
	p.ProfanityFilterOff, p.ProfanityFilterMedium = !p.ProfanityFilterOff, false
	on := int64(1)
	if p.ProfanityFilterOff {
		on = 0
	}
	queueReliable(sess, protocol.OpcodeProfanityFilter, build(protocol.OpcodeProfanityFilter, 2+10, func(w *buffer.Writer) {
		w.Write7BitEncodedInt64(on)
	}))
	log.Printf("ProfanityFilter: %s turned it %v", p.Name, on == 1)
	return nil
}

// profanityChoiceLayout is the layout of OpcodeProfanityChoice the offer names.
const profanityChoiceLayout = 1

// OpcodeProfanityChoice's values from the client: 0 off, 2 Medium; any other
// (1, an older client's On) is High.
const (
	profanityChoiceOff    = 0
	profanityChoiceMedium = 2
)

// buildProfanityChoiceOffer is OpcodeProfanityChoice from the server: a u8,
// the layout.
func buildProfanityChoiceOffer() []byte {
	return build(protocol.OpcodeProfanityChoice, 3, func(w *buffer.Writer) {
		w.WriteByte(profanityChoiceLayout)
	})
}

// SendProfanityChoiceOffer offers the session's client to set the profanity
// filter from its own setting (petition 1490). A PS2 ignores it.
func SendProfanityChoiceOffer(sess *session.Session) {
	queueReliable(sess, protocol.OpcodeProfanityChoice, buildProfanityChoiceOffer())
}

// HandleProfanityChoice is OpcodeProfanityChoice from the client: its
// setting, a u8 (0 off, 2 Medium: only slurs masked, any other value High:
// every word; a wider answer read by its first byte), made the player's. An
// older client sends 1 for its On, which is High. Nothing is answered: the client's setting
// shows the state, and 0x0045 (with its chat line) is left to the game's own
// toggle.
func (h *ChatHandler) HandleProfanityChoice(sess *session.Session, msg *protocol.Message) error {
	data := msg.Data()
	if len(data) < 1 {
		log.Printf("ProfanityChoice: short answer (%d bytes) from %s", len(data), sess.RemoteAddr())
		return nil
	}
	if h.gameWorld == nil {
		return nil
	}
	p := h.gameWorld.SessionPlayer(sess)
	if p == nil {
		return nil
	}
	p.ProfanityFilterOff = data[0] == profanityChoiceOff
	p.ProfanityFilterMedium = data[0] == profanityChoiceMedium
	tier := "high"
	if p.ProfanityFilterOff {
		tier = "off"
	} else if p.ProfanityFilterMedium {
		tier = "medium"
	}
	log.Printf("ProfanityChoice: %s set it %s", p.Name, tier)
	return nil
}
