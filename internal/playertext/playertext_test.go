package playertext

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf16"
)

// typed is a line in each language the client's interface and its keyboards have.
var typed = []string{
	"¡Hola! ¿Qué tal, señor? Ñandú", "Olá, não há ração à mão", "Où est l’épée ? Cœur « brisé »",
	"Grüße, schöner Zwölf-Ritter: ß „ja“", "Привет, ёжик! Щит за 25 ₽", "こんにちは、ドラゴン。", "안녕하세요 여러분",
	"你好，谁要组队？", "Zażółć gęślą jaźń ŁÓDŹ", "Işık çığ öğüş İyi",
}

func TestEveryLanguagesLettersAreLet(t *testing.T) {
	for _, l := range typed {
		for _, c := range l {
			if c >= 0x80 && !Letter(c) {
				t.Errorf("%q in %q is refused", c, l)
			}
		}
	}
}

func TestWhatDrawsBadlyIsRefused(t *testing.T) {
	for what, s := range map[string]string{
		"a formatting bar": "|", "ASCII, which is not its to say": "a ~", "controls": "\x00\x07\n\x7f\u0085\u009f",
		"no-break and wide spaces": "\u00a0\u3000", "a soft hyphen": "\u00ad", "accents alone": "\u0300\u0301\u036f\u0483\u0489\u3099\u309a\u20dd",
		"Hangul's parts": "\u1100\u1161\u115f\u1160", "Hangul's filler": "\u3164\uffa0", "no width": "\u200b\u200c\u200d\u2060\ufeff",
		"marks of direction": "\u200e\u200f\u202a\u202b\u202d\u202e\u2066\u2067\u2069", "line ends": "\u2028\u2029",
		"right to left": "\u05d0\u0627", "in need of shaping": "\u0e01\u0915", "private": "\ue000\ue001\uf8ff",
		"past the first plane": "\U0001f600\U00020000\U000e0041", "halves and the broken": "\ufffd\ufffe\uffff", "variation": "\ufe0f",
	} {
		for _, c := range s {
			if Letter(c) {
				t.Errorf("%s: %U is let", what, c)
			}
		}
	}
	// over every code: no letter is a control, a space or a mark on another, and each is one unit
	for c := rune(0); c <= unicode.MaxRune; c++ {
		if !Letter(c) {
			continue
		}
		if unicode.In(c, unicode.Cc, unicode.Cf, unicode.Co, unicode.Cs, unicode.Z, unicode.M) || utf16.RuneLen(c) != 1 {
			t.Errorf("%U is let", c)
		}
	}
}

// A PS2 is sent one character its keyboard types for each, whatever it was.
func TestAPS2IsSentOnlyWhatItTypes(t *testing.T) {
	for c := rune(0x80); c < 0x10000; c++ {
		if p := PS2(c); !Console(p) || p == '|' {
			t.Fatalf("%U is %q to a PS2", c, p)
		}
	}
	for in, want := range map[string]string{
		"¡Hola! ¿Qué tal, señor?": "!Hola! ?Que tal, senor?",
		"Grüße „ja“ … łódź":       `Gruse "ja" . lodz`,
		"Привет":                  "??????",
		"你好，Ann":                  "??,Ann",
		"ａ｜＄":                     "a??", // full width: '$' is no console's
		"plain [x] $5\n<b>":       "plain [x] $5\n<b>",
	} {
		if got := PS2Text(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestALetterIsReadAsItLooks(t *testing.T) {
	for in, want := range map[string]string{
		"АВСЕНКМОРТХ": "abcehkmoptx", "аеорсухіѕј": "aeopcyxisj", "ΑΒΕΗΙΚΜΝΟΡΤΥΧ": "abehikmnoptyx",
		"àéîõüçñşğıİłøß": "aeioucnsgiilos", "ＡＢｃ": "abc", "ⓐⒷ": "ab", "ABCxyz": "abcxyz",
		"жы你한": "жы你한", "Ж": "ж",
	} {
		if got := strings.Map(Read, in); got != want {
			t.Errorf("%q reads %q, want %q", in, got, want)
		}
	}
	if Read('И') != 'и' || ReadLoose('И') != 'n' || ReadLoose('Я') != 'r' || ReadLoose('é') != 'e' {
		t.Error("the letters that pass for a Latin one only among them")
	}
	if !Latin('é') || !Latin('Ａ') || Latin('а') || Latin('你') || Latin('1') {
		t.Error("Latin")
	}
}
