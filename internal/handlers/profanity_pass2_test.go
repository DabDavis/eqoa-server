package handlers

import (
	"strings"
	"testing"

	"github.com/eqoa/server/internal/protocol"
)

// The filter's second pass (the GM Jibrish, 2026-12-09): the sexual and fetish
// words he chose are starred by the High filter, a word beginning with "cum" too
// unless it begins a clean one; the clean words he named (peg, scatter, spunky,
// trimming, condominium) and the like stay.
func TestSecondPassMasksTheChosenWords(t *testing.T) {
	for _, w := range []string{
		"vulva", "labia", "scrotum", "testicles", "ballsack", "nutsack", "schlong",
		"areola", "coochie", "cooch", "poontang", "punani", "cameltoe", "erection",
		"fellatio", "cunnilingus", "rimjob", "footjob", "titjob", "deepthroat",
		"bukkake", "creampie", "cumming", "cumshot", "cumslut", "cumdump", "cums",
		"sodomy", "sodomize", "semen", "sperm", "orgasm", "clit", "clitoris", "anal",
		"anus", "blowjob", "handjob", "splooge", "futanari", "lolicon", "shotacon",
		"spunk", "hardon", "bdsm", "bondage", "dominatrix", "femdom", "strapon",
		"buttplug", "vibrator", "fleshlight", "condom", "condoms", "rimming",
		"pegging", "scat", "loli", "futa", "CUMMING", "Bondage",
	} {
		if got, want := maskProfanity("oh "+w+"!"), "oh "+strings.Repeat("*", len(w))+"!"; got != want {
			t.Errorf("maskProfanity(%q) = %q", w, got)
		}
	}
	for _, clean := range []string{
		"cumulative", "cumbersome", "cumbrous", "cumin", "cucumber", "document",
		"peg", "pegs", "scatter", "scattered", "spunky", "trimming", "brimming",
		"condominium", "lollipop", "Futaba", "labial", "analysis", "Janus",
		"canal", "seminar", "sodium", "erect", "vibrant", "hardy",
	} {
		if got := maskProfanity(clean); got != clean {
			t.Errorf("maskProfanity(%q) = %q, a clean word", clean, got)
		}
	}
}

// The same words are refused as a character's name (and so as every name the
// strict filter checks: surnames, pets, mercs, merc teams, the memory board),
// hidden in longer names too; the fair names holding them pass.
func TestSecondPassRefusesTheChosenNames(t *testing.T) {
	h := &CharacterHandler{}
	for _, n := range []string{
		"Vulva", "Biglabia", "Scrotum", "Testicles", "Ballsack", "Nutsackz",
		"Schlong", "Areola", "Coochie", "Poontang", "Punani", "Cameltoe",
		"Erection", "Fellatio", "Cunnilingus", "Rimjob", "Footjob", "Titjob",
		"Deepthroat", "Bukkake", "Creampie", "Cumshot", "Sodomy", "Splooge",
		"Futanari", "Lolicon", "Shotacon", "Spunk", "Hardon", "Bdsm", "Bondage",
		"Dominatrix", "Femdom", "Strapon", "Buttplug", "Vibrator", "Fleshlight",
		"Condom", "Rimming", "Pegging", "Scat", "Scatlord", "Bigscat", "Loli",
		"Lolibear", "Iloveloli", "Futa", "Futagirl", "Sexyfuta", "Bondaaage",
	} {
		if h.isValidName(n) {
			t.Errorf("%s was taken", n)
		}
	}
	for _, n := range []string{
		"Spunky", "Chardonnay", "Condominium", "Trimming", "Brimming", "Scatter",
		"Scathach", "Muscat", "Futaba", "Peg", "Peggy", "Lollipop", "Carolina",
		"Erect", "Sodium", "Scotty", "Vibrant", "Ithardon", "Shardon", "Richardon",
	} {
		if !h.isValidName(n) {
			t.Errorf("%s was refused", n)
		}
	}
}

// A guild's or a map mark's name of several words is held to the strict filter:
// a word alone, one split between words, short words run together, digits read
// as letters; fair names pass.
func TestRefusedLabel(t *testing.T) {
	for _, n := range []string{
		"Sex Kings", "The Cum Guild", "Pussy Patrol", "Bdsm Club", "Loli Lovers",
		"Futa Squad", "Knights of Bondage", "B0ndage", "f u c k", "Fuc King Crew",
		"Scat Pack", "Iron Condom", "Shit-Kickers", "Trump Nation", "Obama",
		"Team Biden", "Adolf", "Adolfs Army", "Kirk", "Deez Nuts", "Tr ump",
	} {
		if !RefusedLabel(n) {
			t.Errorf("%q was let by", n)
		}
	}
	for _, n := range []string{
		"Knights of Truth", "Highpass Hold", "Scattered Bones", "Peg Leg Pirates",
		"Spunky Halflings", "Essex Rangers", "The Sexton", "Bass Rock", "Zion",
		"Brimming Cup", "Glass Cannons", "Assassins Guild", "Analysts",
		"Kirkwall Guard", "Trumpets of War",
	} {
		if RefusedLabel(n) {
			t.Errorf("%q was refused", n)
		}
	}
}

// A player's guild named with a refused word is not made (566, as a taken name);
// a fair one is.
func TestGuildNameFilter(t *testing.T) {
	f := newGroupFixture(t, "Ann", "Bob")
	gh := NewGuildHandler(f.sm)
	gh.SetGameWorld(f.world)
	run := func(who string, m *protocol.Message) { gh.HandleGuildCommand(f.sess[who], m) }

	run("Ann", guildCmd(guildCmdCreate, wideb("Cum Dumpsters")))
	r := open(t, lastOf(f.take("Ann"), protocol.OpcodeGuildCommandFailed), protocol.OpcodeGuildCommandFailed)
	if cmd, why := r.u8(), r.u8(); cmd != 1 || why != guildFailName {
		t.Errorf("refused name: %d %d", cmd, why)
	}
	if f.world.GuildOf(f.p["Ann"]) != nil {
		t.Fatal("the refused guild was made")
	}
	run("Bob", guildCmd(guildCmdCreate, wideb("Knights of Truth")))
	if g := f.world.GuildOf(f.p["Bob"]); g == nil || g.Name != "Knights of Truth" {
		t.Fatal("the fair guild was not made")
	}
}
