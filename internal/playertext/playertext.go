// Package playertext says which characters one player's text may bring another,
// and what a word written in other letters reads as.
//
// A client that has the game's languages types more than a PS2's keyboard does
// (its edit box's letter(), eqoa's editbox.rs): Letter is that set, kept here
// alone, and the two must stay the same. A PS2 is sent none of them: PS2 is
// what it is shown for each.
package playertext

import (
	"strings"
	"unicode"
)

// Console is whether a PS2's own line can hold c: what its keyboard types, and
// the backquote and # of a creature's name (Maeyni Do`Traelix, Zombie #22),
// which its Hail puts in a line with no key pressed. Both draw with a width.
func Console(c rune) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	}
	return c < 0x80 && strings.ContainsRune(" !\"#%'()*+,-./:;=?@_`~", c)
}

// letters are the letters and signs past ASCII a client's edit box takes, its
// letter() range for range: Latin's accented ones, Greek, Cyrillic, the marks
// they write with, kana, bopomofo, Hangul, Han, and full and half width. None
// stands on the letter before it, runs right to left, is a control or a mark of
// direction, is private, or is past the first plane (an emoji): each is one
// UTF-16 unit, so a line's letters are its units.
var letters = [...][2]rune{
	{0xa1, 0xac}, {0xae, 0x24f}, {0x1e00, 0x1eff}, // Latin
	{0x370, 0x3ff}, {0x400, 0x482}, {0x48a, 0x52f}, // Greek, Cyrillic
	{0x2010, 0x2027}, {0x2030, 0x205e}, {0x20a0, 0x20bf}, {0x2100, 0x2193}, {0x2460, 0x24ff}, {0x25a0, 0x266f}, // marks
	{0x3001, 0x3029}, {0x3030, 0x3030}, {0x3041, 0x3096}, {0x309b, 0x30ff}, {0x3105, 0x312f}, {0x3131, 0x318e}, // kana, bopomofo, jamo
	{0x31f0, 0x33ff}, {0x3400, 0x4dbf}, {0x4e00, 0x9fff}, {0xac00, 0xd7a3}, {0xf900, 0xfaff}, // Han, Hangul
	{0xff01, 0xff9f}, {0xffe0, 0xffe6}, // full and half width
}

// hangulFiller draws as nothing. It is in a client's range of jamo and is not
// let through: a line of it alone would be an empty one.
const hangulFiller = 0x3164

// Letter is whether c is a letter or sign past ASCII players may write.
func Letter(c rune) bool {
	if c < 0xa1 || c == hangulFiller {
		return false
	}
	for _, r := range letters {
		if c >= r[0] && c <= r[1] {
			return true
		}
	}
	return false
}

// Spaces is s with the wide spaces a client's keyboard types (a Japanese one's,
// a pasted no-break one) as the space each is, as the client does itself.
func Spaces(s string) string { return wideSpaces.Replace(s) }

var wideSpaces = strings.NewReplacer("\u00a0", " ", "\u3000", " ")

// Plain is the ASCII letter, digit or sign c is a form of ('é' e, 'ł' l, 'Ａ' A,
// '“' "), or c itself.
func Plain(c rune) rune {
	if c < 0x80 {
		return c
	}
	if p, ok := plain[c]; ok {
		return p
	}
	return c
}

// PS2 is what a PS2 is shown for c, a character past ASCII: what it is a form
// of, if its keyboard types that, else a question mark. Always one for one, so
// no line comes out empty or longer and an item's name keeps its place.
func PS2(c rune) rune {
	if p := Plain(c); Console(p) {
		return p
	}
	return '?'
}

// PS2Text is s for a PS2, each character past ASCII as PS2 has it. What is ASCII
// is the server's own words or was cleaned when it was written, and stays.
func PS2Text(s string) string {
	return strings.Map(func(c rune) rune {
		if c < 0x80 {
			return c
		}
		return PS2(c)
	}, s)
}

// Read is the ASCII letter, lower case, a reader takes c for: its own, the one
// it is a form of, or the one it looks like (Cyrillic's 'а' is drawn as a, 'р'
// as p). A letter like none is itself in lower case, and so is anything else.
// It is for finding a word written round a filter, never for what is shown.
func Read(c rune) rune {
	c = Plain(c)
	if l, ok := looks[c]; ok {
		return l
	}
	return unicode.ToLower(c)
}

// ReadLoose is Read, and takes too the letters that stand for a Latin one only
// among Latin letters ('И' for N, 'Я' for R): alone they are their own.
func ReadLoose(c rune) rune {
	if l, ok := loose[c]; ok {
		return l
	}
	return Read(c)
}

// Latin is whether c is one of the Latin letters, in any of their forms.
func Latin(c rune) bool {
	c = Plain(c)
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// lookForms are Greek's and Cyrillic's letters drawn as a Latin one is, or near it.
var lookForms = []struct {
	ascii rune
	forms string
}{
	{'a', "АаӐӑӒӓΑαΆά"}, {'b', "ВвЬьҌҍΒβϐ"}, {'c', "СсҪҫϹϲ"}, {'d', "Ԁԁ"}, {'e', "ЕеЁёЀѐӖӗЄєҼҽΕεΈέϵ"},
	{'f', "Ϝϝ"}, {'g', "Ԍԍ"}, {'h', "НнҢңӇӈӉӊҺһԊԋΗΉ"}, {'i', "ІіЇїӀӏΙιΊίΪϊΐͺ"}, {'j', "ЈјϳͿ"},
	{'k', "КкЌќҚқҜҝҞҟҠҡӃӄԞԟΚκϏϗ"}, {'m', "МмӍӎΜϺϻ"}, {'n', "ПпҤҥԤԥΝηήΠπͶͷ"}, {'o', "ОоӦӧΟοΌόσ"},
	{'p', "РрҎҏΡρϼ"}, {'q', "Ԛԛϙ"}, {'r', "ГгЃѓҐґ"}, {'s', "Ѕѕ"}, {'t', "ТтҬҭΤτ"}, {'u', "υύϋΰμµ"},
	{'v', "Ѵѵν"}, {'w', "ԜԝѠѡωώ"}, {'x', "ХхҲҳӼӽΧχ"}, {'y', "УуЎўӮӯӰӱӲӳҮүҰұΥΎΫγϒ"}, {'z', "Ζ"},
}

// looseForms are ReadLoose's.
var looseForms = []struct {
	ascii rune
	forms string
}{
	{'n', "ИиЙйЍѝӢӣӤӥ"}, {'r', "Яя"}, {'w', "ШшЩщ"}, {'e', "ЗзЭэΣξΞ"}, {'a', "ДдΛλΔδ"}, {'b', "Бб"}, {'o', "ФфΘθ"}, {'u', "Цц"},
}

var (
	plain = map[rune]rune{}
	looks = map[rune]rune{}
	loose = map[rune]rune{}
)

func init() {
	for _, f := range plainForms {
		for _, c := range f.forms {
			plain[c] = f.ascii
		}
	}
	for _, f := range lookForms {
		for _, c := range f.forms {
			looks[c] = f.ascii
		}
	}
	for _, f := range looseForms {
		for _, c := range f.forms {
			loose[c] = f.ascii
		}
	}
}
