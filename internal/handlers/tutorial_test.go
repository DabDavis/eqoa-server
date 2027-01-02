package handlers

import (
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

func sayTutorial(t *testing.T, s *session.Session, data ...byte) {
	t.Helper()
	if err := HandleTutorial(s, groupMsg(protocol.OpcodeTutorial, data)); err != nil {
		t.Fatal(err)
	}
}

// With the client's tutorial on, a new character gets no city box and no
// question, only whom to see, in chat; once, and not when the tutorial is over.
// The controls: one whose tutorial is off, and one that never answered, as a PS2.
func TestTutorialKeepsTheCityBoxesOff(t *testing.T) {
	r := newIntroRig(t)
	sayTutorial(t, r.anna, 1, 0, 0, 0)
	r.gw.PlayerEntered(r.anna)
	r.run(introAfter)
	got := r.msgs(r.anna)
	if len(got) != 1 || strings.HasPrefix(got[0], "box:") || strings.HasPrefix(got[0], "ask#") || !strings.HasSuffix(got[0], "Speak to Captain Test.") || strings.Contains(got[0], "Then you are ready") {
		t.Fatalf("with the tutorial on: %q", got)
	}
	sayTutorial(t, r.anna, 0, 0, 0, 0)
	r.gw.PlayerEntered(r.anna)
	r.run(introAfter)
	r.none("Anna, the tutorial over", r.anna)

	for name, answer := range map[string][]byte{"off": {0, 0, 0, 0}, "never said": nil, "cut short": {1}} {
		r := newIntroRig(t)
		if answer != nil {
			sayTutorial(t, r.anna, answer...)
		}
		r.gw.PlayerEntered(r.anna)
		r.run(introAfter)
		if got := r.msgs(r.anna); len(got) != 3 || !IsIntroBox(boxID(got)) {
			t.Fatalf("%s: %q", name, got)
		}
	}
}

// The day's guide box stays away while the tutorial is on and the day is not
// taken: once it is over the next entry asks. /tutorial shows it all the same.
func TestTutorialKeepsTheDaysGuideOff(t *testing.T) {
	r := newWelcomeRig(t)
	sayTutorial(t, r.anna, 1, 0, 0, 0)
	r.gw.PlayerEntered(r.anna)
	r.run(welcomeAfter)
	r.none("the tutorial on", r.anna)

	var anna *entity.Player = r.gw.SessionPlayer(r.anna)
	r.g.Show(r.anna, anna)
	if got := r.msgs(r.anna); len(got) != 1 || !IsWelcomeBox(boxID(got)) {
		t.Fatalf("/tutorial: %q", got)
	}

	sayTutorial(t, r.anna, 0, 0, 0, 0)
	r.gw.PlayerEntered(r.anna)
	r.run(welcomeAfter)
	if got := r.msgs(r.anna); len(got) != 1 || !IsWelcomeBox(boxID(got)) {
		t.Fatalf("the tutorial over, the same day: %q", got)
	}
}

func TestIntroFirstStep(t *testing.T) {
	for in, want := range map[string]string{
		"Then you are ready to move on to your first quest. Speak to Ann, she is the guildmaster.": "Speak to Ann, she is the guildmaster.",
		"Go and see Ann.": "Go and see Ann.",
		"":                "",
	} {
		if got := introFirstStep(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// ackAll is s's client taking all it was sent: what it was, as msgs, and acknowledged.
func (r *welcomeRig) ackAll(s *session.Session) []string {
	for _, m := range s.Queue().GetUnacknowledged() {
		m.Acked = true
	}
	return r.msgs(s)
}

// A client still loading its first world has not read the question, however long
// it takes: no box goes out meanwhile. Read, it has a second to answer. On: no
// box. The controls: off, the boxes; no answer, as a PS2, the boxes too.
func TestTutorialIsWaitedForThroughASlowLoad(t *testing.T) {
	for name, c := range map[string]struct {
		answer []byte
		boxes  bool
	}{"on": {[]byte{1, 0, 0, 0}, false}, "off": {[]byte{0, 0, 0, 0}, true}, "a PS2": {nil, true}} {
		r := newIntroRig(t)
		SetWelcomeGuide(true)
		SendTutorialOffer(r.anna)
		r.msgs(r.anna) // the offer on its way
		r.gw.PlayerEntered(r.anna)
		for i := 0; i < 40; i++ {
			r.run(tutorialSettle)
		}
		r.none(name+": still loading", r.anna)
		r.ackAll(r.anna)
		r.run(tutorialSettle) // seen to read
		r.none(name+": read just now", r.anna)
		if c.answer != nil {
			sayTutorial(t, r.anna, c.answer...)
		}
		r.run(tutorialSettle)
		r.run(tutorialSettle)
		got := strings.Join(r.msgs(r.anna), "\n")
		if strings.Contains(got, "ask#") != c.boxes || strings.Contains(got, "box:") != c.boxes || got == "" {
			t.Errorf("%s: %q", name, got)
		}
		if guide := strings.Contains(got, welcomeGuideAnswer); guide != c.boxes {
			t.Errorf("%s: the day's guide %v: %q", name, guide, got)
		}
	}
}

// One never seen to read is waited for no longer than introGiveUp: the boxes go out then,
// as they did before there was anything to wait for.
func TestTutorialWaitEnds(t *testing.T) {
	r := newIntroRig(t)
	SendTutorialOffer(r.anna)
	r.msgs(r.anna)
	r.gw.PlayerEntered(r.anna)
	for i := time.Duration(0); i <= introGiveUp; i += tutorialSettle {
		r.run(tutorialSettle)
	}
	got := r.msgs(r.anna)
	if len(got) != 3 || len(r.due) != 0 {
		t.Fatalf("at the end of the wait: %q, %d timers", got, len(r.due))
	}
}
