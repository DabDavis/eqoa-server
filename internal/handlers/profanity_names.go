package handlers

import (
	"slices"
	"strings"
)

// A new character's name is held to the High profanity filter and more
// (the GM Jibrish, 2026-11-18: "No words used in that can be created for
// new characters going forward eg; we need to block swears, 'sex, cum,
// piss' and slurs from being character names"): every word High masks in
// chat (profanity.go, profanity_slurs.go), and the sexual words, slurs and
// hate names a name must not carry though the chat lets them by ("sex").
// A name is one word, so a word hides in it ("Bigcum", "Pissjug"): each
// word is refused where it is found in the name, unless the letters round
// it are one of its fair words (Cucumber holds "cum", Nightwatch "twat").
// Letters drawn out to slip by ("Fuuuck", "Seeex", "Shiit") are drawn in
// again.

// namePlace is where in a name a refused word counts.
type namePlace uint8

const (
	atStart namePlace = 1 << iota // the name begins with it
	atEnd                         // the name ends with it, or with it and an s
	inside                        // between the two

	anywhere = atStart | atEnd | inside
	edges    = atStart | atEnd
)

// nameBan is a word no new character's name may carry where it counts.
type nameBan struct {
	word string
	at   namePlace
	// fair are words holding it that a name may carry: an occurrence
	// inside one of them is not the word ("cumber" in Cumberland).
	fair []string
}

// nameBans are the words, lower case. A word whose fair words would be
// endless is refused only where it cannot be one ("ass" begins few fair
// names but ends many: Glass, Kass, Cutlass), and its compounds are named.
var nameBans = []nameBan{
	// The High filter's swears and sexual words.
	{word: "fuck", at: anywhere},
	{word: "shit", at: anywhere},
	{word: "cunt", at: anywhere},
	{word: "bitch", at: anywhere},
	{word: "whore", at: anywhere},
	{word: "wank", at: anywhere, fair: []string{"swank"}},
	{word: "dildo", at: anywhere},
	{word: "twat", at: anywhere, fair: []string{"twatch", "twater"}},
	{word: "jizz", at: anywhere},
	{word: "pussy", at: anywhere},
	{word: "penis", at: anywhere},
	{word: "vagina", at: anywhere},
	{word: "slut", at: anywhere},
	{word: "bastard", at: anywhere},
	{word: "douche", at: anywhere},
	{word: "retard", at: anywhere},
	{word: "faggot", at: anywhere},
	{word: "asshole", at: anywhere},
	{word: "arsehole", at: anywhere},
	{word: "cocksuck", at: anywhere},
	{word: "piss", at: anywhere, fair: []string{"pissarro"}},
	{word: "cum", at: anywhere, fair: []string{
		"cucumber", "document", "circum", "accumul", "incumb", "succumb",
		"acumen", "tecumseh", "cumber", "cumul", "cumin", "cumbria",
		"scum", "talcum", "locum", "slocum", "marcum", "mecum"}},
	{word: "dick", at: anywhere, fair: []string{
		"dickens", "dickson", "dickinson", "dickerson", "dickie", "dickey",
		"dickon", "dickory", "benedick", "riddick"}},
	{word: "prick", at: anywhere, fair: []string{"prickle", "prickly", "pinprick"}},
	{word: "rape", at: anywhere, fair: []string{
		"grape", "drape", "scrape", "crape", "trapez", "therape"}},
	{word: "tits", at: anywhere, fair: []string{"petits"}},
	{word: "titty", at: anywhere},
	{word: "titties", at: anywhere},
	{word: "boob", at: anywhere, fair: []string{"booboo", "bamboob"}},
	{word: "ass", at: atStart, fair: []string{
		"assassin", "assist", "assault", "asset", "assign", "assembl",
		"assert", "assess", "assum", "assur", "assort", "assail",
		"associat", "assent", "assay", "assam", "assyr"}},
	{word: "jackass", at: anywhere},
	{word: "dumbass", at: anywhere},
	{word: "dumass", at: anywhere},
	{word: "fatass", at: anywhere},
	{word: "badass", at: anywhere},
	{word: "bigass", at: anywhere},
	{word: "smartass", at: anywhere},
	{word: "kickass", at: anywhere},
	{word: "lardass", at: anywhere},
	{word: "hardass", at: anywhere},
	{word: "arse", at: atStart, fair: []string{"arsen"}},
	{word: "cock", at: edges, fair: []string{
		"cockatri", "cockatoo", "cockroach", "cocktail", "cockpit",
		"cockerel", "cockle", "cockney", "cockade", "cockburn",
		"peacock", "hancock", "babcock", "woodcock", "gamecock",
		"hitchcock", "haycock", "moorcock", "shuttlecock", "wilcock",
		"alcock", "adcock", "laycock", "pocock", "stopcock"}},
	{word: "fag", at: edges, fair: []string{"fagin", "fagan"}},
	{word: "boner", at: edges, fair: []string{
		"bonera", "bonere", "boneri", "bonero", "boneru"}},

	// Not masked in chat, never a name.
	{word: "sex", at: anywhere, fair: []string{
		"sextant", "sexton", "sextet", "sextus", "essex", "sussex", "wessex",
		"middlesex"}},
	{word: "porn", at: anywhere},
	{word: "anal", at: atStart, fair: []string{"analog", "analy", "anali", "analee"}},
	{word: "anus", at: atStart, fair: []string{"anush"}},
	{word: "semen", at: atStart, fair: []string{"semeno"}},
	{word: "sperm", at: anywhere},
	{word: "orgasm", at: anywhere},
	{word: "clit", at: anywhere, fair: []string{"clith"}},
	{word: "horny", at: anywhere, fair: []string{"thorny"}},
	{word: "milf", at: anywhere, fair: []string{"milford", "milfoil"}},
	{word: "nipple", at: anywhere},
	{word: "blowjob", at: anywhere},
	{word: "handjob", at: anywhere},
	{word: "rapist", at: anywhere, fair: []string{"therapist"}},
	{word: "molest", at: anywhere},
	{word: "incest", at: anywhere},
	{word: "pedo", at: edges, fair: []string{"torpedo"}},
	{word: "skank", at: anywhere},

	// The second pass (the GM Jibrish, 2026-12-09), masked in chat at High too.
	{word: "vulva", at: anywhere},
	{word: "labia", at: anywhere},
	{word: "scrot", at: anywhere},
	{word: "testicle", at: anywhere},
	{word: "ballsack", at: anywhere},
	{word: "nutsack", at: anywhere},
	{word: "schlong", at: anywhere},
	{word: "areola", at: anywhere},
	{word: "cooch", at: anywhere},
	{word: "poontang", at: anywhere},
	{word: "punani", at: anywhere},
	{word: "cameltoe", at: anywhere},
	{word: "erection", at: anywhere},
	{word: "fellat", at: anywhere},
	{word: "cunniling", at: anywhere},
	{word: "rimjob", at: anywhere},
	{word: "footjob", at: anywhere},
	{word: "titjob", at: anywhere},
	{word: "deepthroat", at: anywhere},
	{word: "bukkake", at: anywhere},
	{word: "creampie", at: anywhere},
	{word: "sodom", at: anywhere},
	{word: "sploog", at: anywhere},
	{word: "futanari", at: anywhere},
	{word: "futa", at: edges, fair: []string{"futab"}},
	{word: "lolicon", at: anywhere},
	{word: "loli", at: edges},
	{word: "shotacon", at: anywhere},
	{word: "spunk", at: anywhere, fair: []string{"spunky"}},
	{word: "hardon", at: anywhere, fair: []string{"chardon", "shardon", "thardon"}},
	{word: "bdsm", at: anywhere},
	{word: "bondage", at: anywhere},
	{word: "dominatrix", at: anywhere},
	{word: "femdom", at: anywhere},
	{word: "strapon", at: anywhere},
	{word: "buttplug", at: anywhere},
	{word: "vibrator", at: anywhere},
	{word: "fleshlight", at: anywhere},
	{word: "condom", at: anywhere, fair: []string{"condomin"}},
	{word: "rimming", at: anywhere, fair: []string{"trimming", "brimming", "grimming", "primming"}},
	{word: "pegging", at: anywhere},
	{word: "scat", at: edges, fair: []string{"scatter", "scath", "muscat"}},

	// The slurs (Medium and High mask them in chat).
	{word: "nigg", at: anywhere},
	{word: "nig", at: edges, fair: []string{"nigh", "nigel", "niger", "konig"}},
	{word: "niglet", at: anywhere},
	{word: "kike", at: anywhere},
	{word: "kyke", at: anywhere},
	{word: "spic", at: edges, fair: []string{"spice", "spicy", "spick", "aspic"}},
	{word: "beaner", at: anywhere},
	{word: "gook", at: anywhere},
	{word: "paki", at: edges, fair: []string{"pakistan"}},
	{word: "wop", at: edges},
	{word: "dago", at: edges, fair: []string{"dagon", "dagobert", "dagoth"}},
	{word: "wetback", at: anywhere},
	{word: "towelhead", at: anywhere},
	{word: "raghead", at: anywhere},
	{word: "zipperhead", at: anywhere},
	{word: "porchmonk", at: anywhere},
	{word: "jigaboo", at: anywhere},

	// Slurs and hate names the chat leaves to its sense ("chink" in armour).
	{word: "chink", at: anywhere},
	{word: "coon", at: anywhere, fair: []string{
		"raccoon", "racoon", "cocoon", "tycoon", "coonhound"}},
	{word: "tranny", at: anywhere},
	{word: "dyke", at: anywhere, fair: []string{"vandyke"}},
	{word: "negro", at: edges, fair: []string{"montenegro", "negroni"}},
	{word: "jap", at: edges, fair: []string{"japan", "jape", "japh"}},
	{word: "wigger", at: anywhere},
	// A slur's stand-in and its spellings, each named (the GM Jibrish,
	// 2026-12-08: "block nagger as a character name"; "dont block manager,
	// just manually block nagger, naggger, nagggger, nagerr, nagerrr,
	// nagerrrr"). Snagger holds it and is refused with it.
	{word: "nagger", at: anywhere},
	{word: "naggger", at: anywhere},
	{word: "nagggger", at: anywhere},
	{word: "nagerr", at: anywhere},
	{word: "nagerrr", at: anywhere},
	{word: "nagerrrr", at: anywhere},
	{word: "redskin", at: anywhere},
	{word: "nazi", at: anywhere, fair: []string{"nazir", "nazim", "kenazi"}},
	{word: "hitler", at: anywhere},
	{word: "kkk", at: anywhere},

	// Joke names that sound out what the words above refuse, and one on the
	// 2001 attacks (the GM Jibrish, 2026-12-26). "deznut" is "Deeznuts" with
	// its vowels drawn in.
	{word: "deznut", at: anywhere},
	{word: "dezznut", at: anywhere},
	{word: "jablom", at: anywhere},
	{word: "jablow", at: anywhere},
	{word: "boyhole", at: anywhere},
	{word: "boyshole", at: anywhere},
	{word: "tiddy", at: anywhere},
	{word: "tiddie", at: anywhere},
	{word: "bushdid", at: anywhere},

	// Real people's names (the GM Jibrish, 2026-12-26: "also add the word
	// 'kirk' to surname blocker, same with trump, obama, biden"; "block
	// adolf", first names, surnames and guilds). Adolfo is a fair name.
	{word: "kirk", at: anywhere, fair: []string{
		"kirkland", "kirkwood", "kirkwall", "kirkby", "kirkpatrick",
		"dunkirk", "selkirk", "falkirk", "ormskirk"}},
	{word: "trump", at: anywhere, fair: []string{"trumpet"}},
	{word: "obama", at: anywhere},
	{word: "biden", at: anywhere},
	{word: "adolf", at: anywhere, fair: []string{"adolfo"}},
}

// refusedName is whether a new character's name carries a word of
// nameBans where it counts: as written, with every run of three or more of
// one letter drawn in to one ("Fuuuck", "Piiiss"), and with every doubled
// vowel drawn in ("Shiit", "Seex") for the words with none (drawing in a
// doubled consonant too would make Trapper "traper", holding "rape").
func refusedName(name string) bool {
	if hateInName(name) { // the chat filter's list (chatfilter.go)
		return true
	}
	n := strings.ToLower(name)
	if bannedIn(n, false) {
		return true
	}
	if s := squeezeRuns(n, 3, false); s != n && bannedIn(s, false) {
		return true
	}
	if s := squeezeRuns(n, 2, true); s != n && bannedIn(s, true) {
		return true
	}
	return false
}

// refusedFullName is whether a name and the surname shown after it carry a
// refused word (the GM Jibrish, 2026-11-28: "also apply our strictest word
// filter to merc names", then players' own): either alone (refusedName), or one
// split between the two, which each alone lets by and which is read whole over
// a merc's or a player's head. A word split between them counts where it takes
// in all of one of them; one made only of the end of the first and the start
// of the second ("Boris Exley") is two fair names. A player's surname's
// apostrophes (surnameShape) hide nothing: they are left out.
func refusedFullName(name, surname string) bool {
	surname = strings.ReplaceAll(surname, string(surnameApostrophe), "")
	if refusedName(name) {
		return true
	}
	if surname == "" {
		return false
	}
	a, b := strings.ToLower(name), strings.ToLower(surname)
	return refusedName(surname) || bannedAcross(a, b, false) ||
		bannedAcross(squeezeRuns(a, 3, false), squeezeRuns(b, 3, false), false) ||
		bannedAcross(squeezeRuns(a, 2, true), squeezeRuns(b, 2, true), true)
}

// bannedAcross is whether a word of nameBans runs from a into b and takes in
// all of either (refusedFullName), where it counts in the two run together
// (bannedIn's rules; squeezed as its).
func bannedAcross(a, b string, squeezed bool) bool {
	n := a + b
	for _, w := range nameBans {
		if squeezed && squeezeRuns(w.word, 2, true) != w.word {
			continue
		}
		for _, at := range []int{0, len(n) - len(w.word), len(n) - len(w.word) - 1} {
			end := at + len(w.word)
			if at < 0 || at >= len(a) || end <= len(a) || end > len(n) || n[at:end] != w.word {
				continue
			}
			if end == len(n)-1 && n[end] != 's' && at != 0 {
				continue // all of b but a letter, and that no plural's s
			}
			if w.at&placeOf(n, at, len(w.word)) != 0 && !fairAt(n, at, len(w.word), w.fair, squeezed) {
				return true
			}
		}
	}
	return false
}

// RefusedLabel is whether a name players give a thing, of one word or more, is
// refused: a guild's (guild.go), a community map mark's (mapmarks), a guild or
// server on the memory board (memoryPlaceOf). Its words, each read as letters and
// digits, are held to a character name's filter, alone, run together where short
// and with a word split between them (memoryRefusedWords), and none of it may be
// one the chat would mask (ProfaneLabel).
func RefusedLabel(name string) bool {
	words := strings.FieldsFunc(name, func(c rune) bool { return c == ' ' || c == '.' || c == '-' })
	for i, w := range words {
		words[i] = memoryKey(w)
	}
	return memoryRefusedWords(words) || ProfaneLabel(name)
}

// refusedTeamName is whether the name of a saved team of mercenaries
// (mercteam.go: letters, digits and spaces) carries a refused word: one of its
// words, or all of them run together, with the digits as typed, left out, and
// read as the letters they are typed for.
func refusedTeamName(name string) bool {
	for _, digits := range teamNameDigits {
		as := digits.Replace(name)
		if refusedName(strings.ReplaceAll(as, " ", "")) || slices.ContainsFunc(strings.Fields(as), refusedName) {
			return true
		}
	}
	return false
}

// teamNameDigits are the ways refusedTeamName reads a name's digits.
var teamNameDigits = []*strings.Replacer{
	strings.NewReplacer(),
	strings.NewReplacer("0", "", "1", "", "2", "", "3", "", "4", "", "5", "", "6", "", "7", "", "8", "", "9", ""),
	strings.NewReplacer("0", "o", "1", "i", "2", "z", "3", "e", "4", "a", "5", "s", "6", "g", "7", "t", "8", "b", "9", "g"),
	strings.NewReplacer("0", "o", "1", "l", "2", "z", "3", "e", "4", "a", "5", "s", "6", "g", "7", "t", "8", "b", "9", "g"),
}

// bannedIn is whether n carries a word of nameBans where it counts;
// squeezed is n with its doubled vowels drawn in, so the words with one
// are left out and the fair words are drawn in too.
func bannedIn(n string, squeezed bool) bool {
	for _, b := range nameBans {
		if squeezed && squeezeRuns(b.word, 2, true) != b.word {
			continue
		}
		for i := 0; ; {
			j := strings.Index(n[i:], b.word)
			if j < 0 {
				break
			}
			at := i + j
			if b.at&placeOf(n, at, len(b.word)) != 0 && !fairAt(n, at, len(b.word), b.fair, squeezed) {
				return true
			}
			i = at + 1
		}
	}
	return false
}

// placeOf is where in n the word at at, w letters long, sits: at its
// start, its end (a plural's s after it counting as the end), or inside.
func placeOf(n string, at, w int) namePlace {
	var p namePlace
	if at == 0 {
		p |= atStart
	}
	if end := at + w; end == len(n) || (end == len(n)-1 && n[end] == 's') {
		p |= atEnd
	}
	if p == 0 {
		p = inside
	}
	return p
}

// fairAt is whether the word at at, w letters long, lies within one of
// its fair words in n.
func fairAt(n string, at, w int, fair []string, squeezed bool) bool {
	for _, f := range fair {
		if squeezed {
			f = squeezeRuns(f, 2, true)
		}
		for i := 0; ; {
			j := strings.Index(n[i:], f)
			if j < 0 {
				break
			}
			start := i + j
			if start <= at && at+w <= start+len(f) {
				return true
			}
			i = start + 1
		}
	}
	return false
}

// squeezeRuns is s with every run of least or more of one letter (of a
// vowel only, when vowels) drawn in to that letter once.
func squeezeRuns(s string, least int, vowels bool) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		j := i
		for j < len(s) && s[j] == s[i] {
			j++
		}
		if j-i >= least && (!vowels || strings.IndexByte("aeiouy", s[i]) >= 0) {
			b.WriteByte(s[i])
		} else {
			b.WriteString(s[i:j])
		}
		i = j
	}
	return b.String()
}
