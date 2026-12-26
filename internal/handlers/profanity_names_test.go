package handlers

import (
	"strings"
	"testing"
)

// Every word the High filter masks in chat, and every slur, is refused as a
// character's name: alone, capitalised as the creation sends it, and at the
// start of a longer name.
func TestHighFilterWordsAreRefusedNames(t *testing.T) {
	var words []string
	words = append(words, profaneRoots...)
	words = append(words, slurRoots...)
	for w := range profaneWords {
		words = append(words, w)
	}
	for w := range slurWords {
		words = append(words, w)
	}
	for _, w := range words {
		for _, n := range []string{w, strings.ToUpper(w[:1]) + w[1:], w + "lord"} {
			if !refusedName(n) {
				t.Errorf("%s was taken", n)
			}
		}
	}
}

// The words a name hides ("Bigcum", "Pissjug"), the plain ones the chat
// lets by ("Sex"), the letters drawn out ("Fuuuck", "Shiit") and a word's
// plural at the end ("Bigcocks") are refused.
func TestNamesWithAWordAreRefused(t *testing.T) {
	h := &CharacterHandler{}
	for _, n := range []string{
		"Sex", "Sexy", "Sexking", "Xxsexxx", "Cum", "Bigcum", "Cumlord",
		"Piss", "Pissjug", "Pissface", "Fishtits", "Crushboner", "Bigcocks",
		"Cockmaster", "Bigdick", "Asshat", "Asses", "Jackass", "Arsewipe",
		"Fuuuck", "Fuuck", "Shiit", "Seeex", "Cuuum", "Piiiss", "Twatwaffle",
		"Bootyrape", "Rapist", "Kikeslayer", "Nigman", "Wetbacks", "Spicboy",
		"Chink", "Coon", "Hitler", "Nazifan", "Porn", "Analbeads", "Milf",
		"Skank", "Pedobear", "Nagger", "Naggers", "Bignagger", "Naaagger",
		"Snagger", "Naggger", "Nagggger", "Nagerr", "Nagerrr", "Nagerrrr",
		"Deeznuts", "Deeznutz", "Deznuts", "Dezznuts", "Deeeznuts", "Jablomi",
		"Jablomy", "Jablome", "Jablowme", "Boyshole", "Boyhole", "Tiddies",
		"Tiddy", "Bigtiddies", "Bushdidit",
		"Kirk", "Kirks", "Captainkirk", "Trump", "Trumpster", "Obama", "Biden",
		"Joebiden", "Truuump", "Adolf", "Adolfs", "Xadolf",
	} {
		if h.isValidName(n) {
			t.Errorf("%s was taken", n)
		}
	}
}

// The control: fair names that hold such a word inside a fair one pass
// (each word's fair words, and the words refused only at a name's start).
func TestFairNamesPassTheNameFilter(t *testing.T) {
	h := &CharacterHandler{}
	for _, n := range []string{
		"Cassandra", "Glass", "Cutlass", "Assassin", "Passinstones",
		"Cucumber", "Cumberland", "Talcum", "Essex", "Sexton", "Hancock",
		"Peacocks", "Cockatrice", "Dickens", "Riddick", "Titania", "Petits",
		"Grapes", "Trapper", "Therapist", "Nightwatch", "Saltwater", "Nigel",
		"Knight", "Spicer", "Aspic", "Pakistan", "Dagon", "Santiago",
		"Swanky", "Prickly", "Bamboo", "Raccoon", "Tycoon", "Montenegro",
		"Stonegrove", "Nazira", "Thorny", "Torpedo", "Japan", "Japheth",
		"Fagin", "Bonereaver", "Hatebone", "Analyst", "Canal", "Alanus",
		"Uranus", "Semenov", "Horsemen", "Milford", "Arsenal", "Farseer",
		"Moonseeker", "Leeroy", "Funyun", "Jibrish", "Manager", "Swagger",
		"Dagger", "Dezra", "Desmond", "Walnut", "Chestnut", "Jabari", "Boyd",
		"Boysenberry", "Tidebreaker", "Tiddly", "Tidus", "Bushido", "Ambusher",
		"Kirkland", "Kirkwood", "Kirkpatrick", "Dunkirk", "Selkirk", "Trumpet",
		"Trumpeter", "Triumph", "Kira", "Bidder", "Obadiah", "Adolfo", "Adol",
	} {
		if !h.isValidName(n) {
			t.Errorf("%s was refused", n)
		}
	}
}

// Every name the creation's random button can give passes the filter
// (a suffix is "anus": Alanus, Valanus).
func TestRandomNamesPassTheNameFilter(t *testing.T) {
	h := &CharacterHandler{}
	for _, p := range namePrefixes {
		for _, s := range nameSuffixes {
			if n := p + s; !h.isValidName(n) {
				t.Errorf("%s was refused", n)
			}
		}
	}
}

// The name filter is the strictest: it refuses every word the High chat filter
// masks and every label a map mark may not have, alone, at a name's start, at
// its end and inside it.
func TestTheNameFilterIsTheStrictest(t *testing.T) {
	var words []string
	for w := range profaneWords {
		words = append(words, w)
	}
	for w := range slurWords {
		words = append(words, w)
	}
	words = append(append(append(words, profaneRoots...), slurRoots...), nameRoots...)
	for _, w := range words {
		for _, n := range []string{w, w + "lor", "lor" + w, "lor" + w + "lor"} {
			if ProfaneLabel(n) && !refusedName(n) {
				t.Errorf("%q is refused as a label and not as a name", n)
			}
		}
	}
}

// Every name a merc is given passes, its third part too (mercName).
func TestGivenMercNamesPassTheNameFilter(t *testing.T) {
	for _, p := range namePrefixes {
		for _, s := range nameSuffixes {
			for _, e := range append([]string{""}, mercNameEndings...) {
				if refusedName(p + s + e) {
					t.Errorf("%s was refused", p+s+e)
				}
			}
		}
	}
}

// A refused word split between a name and the surname after it is refused,
// however it is split, drawn out or cased, though each alone passes. Two fair
// names pass, also where the end of one and the start of the other make a word
// (the control).
func TestRefusedFullName(t *testing.T) {
	ways := 0
	for _, b := range nameBans {
		for i := 3; i+3 <= len(b.word); i++ {
			first, last := b.word[:i], b.word[i:]
			if refusedName(first) || refusedName(last) || !refusedName(first+last) {
				continue
			}
			ways++
			for _, n := range [][2]string{{first, last}, {petNameCase(first), petNameCase(last)}, {strings.ToUpper(first), last}} {
				if !refusedFullName(n[0], n[1]) {
					t.Errorf("%q with %q passed", n[0], n[1])
				}
			}
		}
	}
	if ways < 20 {
		t.Errorf("only %d words could be split: the test tries nothing", ways)
	}
	for _, n := range [][2]string{{"Dic", "Kley"}, {"Dic", "Ks"}, {"Diiic", "Kley"}, {"Dickhead", ""}, {"Rennis", "Dickhead"}, {"Dickhead", "Vale"},
		{"Bit", "C'hley"}, {"Rennis", "Di'ckhead"},
		{"Dezz", "Nuts"}, {"Deez", "Nuts"}, {"Deez", "Nutz"}, {"Rennis", "Deeznuts"}, {"Rennis", "Jablomi"}, {"Rennis", "Boyshole"},
		{"Rennis", "N'Tiddies"}, {"Bushdid", "Vale"}, {"Bush", "Didnine"},
		{"Charlie", "Kirk"}, {"Donald", "Trump"}, {"Barack", "Obama"}, {"Joe", "Biden"}, {"Joe", "Bi'den"},
		{"Rennis", "Adolf"}, {"Adolf", "Vale"}, {"Ado", "Lf"}} { // an apostrophe within the word hides nothing
		if !refusedFullName(n[0], n[1]) {
			t.Errorf("%q with %q passed", n[0], n[1])
		}
	}
	for _, n := range [][2]string{{"Rennis", ""}, {"Rennis", "Stoneheart"}, {"Boris", "Exley"}, {"Boris", "Hitower"}, {"Thalas", "Hitman"},
		{"Rick", "Kane"}, {"Alanus", "Lorador"}, {"Grimjaw", "Vale"},
		{"Rennis", "Do'Urden"}, {"Rennis", "O'Brien"}, {"Boris", "Ex'ley"},
		{"Dezra", "Nutley"}, {"Rennis", "Tidebreaker"}} {
		if refusedFullName(n[0], n[1]) {
			t.Errorf("the control: %q with %q was refused", n[0], n[1])
		}
	}
}

// A team's name: a refused word is refused after another word, with spaces or
// a digit put in it, and with digits for its letters. Names players give teams
// pass (the control).
func TestRefusedTeamName(t *testing.T) {
	digits := strings.NewReplacer("i", "1", "o", "0", "a", "4", "s", "5", "e", "3", "t", "7")
	els := strings.NewReplacer("l", "1")
	for _, b := range nameBans {
		if len(b.word) > 6 || !refusedName(b.word) {
			continue
		}
		for _, n := range []string{b.word, "x " + b.word, strings.Join(strings.Split(b.word, ""), " "), b.word[:2] + "1" + b.word[2:],
			digits.Replace(b.word), els.Replace(b.word), strings.ToUpper(b.word)} {
			if !refusedTeamName(n) {
				t.Errorf("%q passed", n)
			}
		}
	}
	for _, n := range []string{"Raid", "Raid 1", "Raid60", "XP", "XP 60", "Team 1", "Team 2", "Tank 1", "Tanks", "Heals", "DPS", "DPS 4", "DPS 5", "Solo 1",
		"Duo", "Trio", "Group1", "Guk 1", "Boss", "Pets", "Nukes", "AoE", "Mages", "Monks", "SKs", "Assist", "Class1", "Mass", "Glass", "Titans", "Hell 1",
		"PoS", "Sky 1", "Epic 1", "Camp 5", "A", "1", "60", "A1", "A 1", "Cocoa", "Canal", "Scrap", "My 1"} {
		if refusedTeamName(n) {
			t.Errorf("the control: %q was refused", n)
		}
	}
}
