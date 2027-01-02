package handlers

import (
	"slices"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// A nudge names whose marks and trackers are looked at again: one character's
// its own (however often it is nudged), a GM's edit everybody's, and nothing
// is left to look at once taken.
func TestANudgeNamesWhoseItIs(t *testing.T) {
	qe, _, _, _ := newMarksBench(t, 20, 0)
	qe.takeWoken() // the catalog's own, as it was read
	if whose, woken := qe.takeWoken(); woken || len(whose) != 0 {
		t.Fatalf("nothing changed: %v, %v", whose, woken)
	}
	qe.nudgeChar(7)
	qe.nudgeChar(9)
	qe.nudgeChar(7)
	whose, woken := qe.takeWoken()
	slices.Sort(whose)
	if !woken || !slices.Equal(whose, []uint32{7, 9}) {
		t.Fatalf("two characters' changes: %v, %v", whose, woken)
	}
	if qe.movesOf(7) != 2 || qe.movesOf(9) != 1 || qe.movesOf(8) != 0 {
		t.Fatalf("their counts: %d, %d and %d", qe.movesOf(7), qe.movesOf(9), qe.movesOf(8))
	}
	if whose, woken := qe.takeWoken(); woken {
		t.Fatalf("taken twice: %v", whose)
	}
	qe.nudgeChar(7)
	qe.nudge()
	if whose, woken := qe.takeWoken(); !woken || len(whose) != 0 {
		t.Fatalf("everybody's: %v, %v, want nobody named", whose, woken)
	}
}

// A pass for one character leaves the others' alone; one that names nobody is
// everybody's. A quest's row saved wakes its own character's.
func TestAStepLooksAtItsCharacterAlone(t *testing.T) {
	qe, ps, _, cs := newMarksBench(t, 200, 3)
	sent := func() (out []bool) {
		for _, c := range cs {
			out = append(out, c.marksSent != "")
			c.marksSent = ""
		}
		return out
	}
	for _, c := range cs {
		c.marksOn = true
	}
	qe.syncMarks(time.Now(), ps[1].CharServerID)
	if got := sent(); !slices.Equal(got, []bool{false, true, false}) {
		t.Fatalf("the second's own pass: %v", got)
	}
	qe.syncMarks(time.Now())
	if got := sent(); !slices.Equal(got, []bool{true, true, true}) {
		t.Fatalf("everybody's: %v", got)
	}
	qe.syncMarks(time.Now(), 4_000_000) // gone since it was nudged
	if got := sent(); !slices.Equal(got, []bool{false, false, false}) {
		t.Fatalf("nobody the quests know: %v", got)
	}

	qe.takeWoken()
	qe.mu.Lock()
	qe.saveLocked(&database.CharQuest{ServerID: ps[2].CharServerID, QuestID: 20001, Step: 2})
	qe.mu.Unlock()
	if whose, woken := qe.takeWoken(); !woken || !slices.Equal(whose, []uint32{ps[2].CharServerID}) {
		t.Fatalf("a step saved wakes %v (%v), want its own character's", whose, woken)
	}
}

// The marks over the NPCs' heads are worked out again for the character whose
// quests moved or whose standing with a faction a quest asks for did, for
// everybody after a GM's edit, and else for nobody. The control: a standing no
// quest asks for changes nothing.
func TestHeadMarksAreWorkedOutAgainForWhoChanged(t *testing.T) {
	setHeadMode(t, "all")
	defer database.SetInventorySettle(database.SetInventorySettle(0)) // the packs were written a moment ago
	qe, ps, _, cs := newMarksBench(t, 200, 3)
	for _, p := range ps {
		qe.gw.WantQuestHeadMarks(p, true, false)
	}
	at := time.Now()
	look := func(what string, do func(), want ...bool) {
		t.Helper()
		do()
		at = at.Add(time.Second)
		qe.syncHeadMarks(at)
		for i, c := range cs {
			if again := c.headKept.at.Equal(at); again != want[i] {
				t.Errorf("%s: character %d's worked out again: %v, want %v", what, i, again, want[i])
			}
		}
	}
	look("the first look", func() {}, true, true, true)
	look("nothing", func() {}, false, false, false)
	look("the second's step", func() { qe.nudgeChar(ps[1].CharServerID) }, false, true, false)
	look("a standing a quest asks for", func() { ps[2].Factions = map[string]int{"Bench Guild": 7} }, false, false, true)
	look("the control, one none does", func() { ps[2].Factions["Somebody Else"] = 7 }, false, false, false)
	look("a GM's edit", qe.nudge, true, true, true)
	look("a level", func() { ps[0].Level++ }, true, false, false)
	at = at.Add(headEvery)
	look("long enough", func() {}, true, true, true)
}

// The factions looked up for each player are those a quest asks a standing
// with, each once.
func TestFactionsAskedAreEachOnce(t *testing.T) {
	req := func(names ...string) *database.Quest {
		qu := &database.Quest{}
		for _, n := range names {
			qu.FactionReqs = append(qu.FactionReqs, database.FactionReq{Faction: n})
		}
		return qu
	}
	got := factionsAsked([]*database.Quest{req("Lockjaw", "Freeport Militia"), req(), req("Lockjaw"), req("Citizens of Halas")})
	if want := []string{"Citizens of Halas", "Freeport Militia", "Lockjaw"}; !slices.Equal(got, want) {
		t.Fatalf("%q, want %q", got, want)
	}
	if got := factionsAsked(nil); len(got) != 0 {
		t.Fatalf("no quests ask for %q", got)
	}
}

// Whoever waits for the quests (a word to an NPC, a hand-in) has them between
// two stretches of a pass over everybody, not at its end.
func TestAPassLetsTheQuestsGoBetweenStretches(t *testing.T) {
	const everybody = 6 * syncStretch
	qe := &QuestEngine{chars: map[uint32]*questChar{}}
	for id := uint32(1); id <= everybody; id++ {
		qe.chars[id] = &questChar{serverID: id}
	}
	looked, got := 0, make(chan int, 1)
	qe.eachChar(nil, func(id uint32, c *questChar) {
		if looked++; looked == 1 {
			asks := make(chan struct{})
			go func() {
				close(asks)
				qe.mu.Lock()
				defer qe.mu.Unlock()
				got <- looked
			}()
			<-asks
		}
		time.Sleep(500 * time.Microsecond)
	})
	if n := <-got; looked != everybody || n >= everybody || n%syncStretch != 0 {
		t.Fatalf("heard after %d of the %d looked at, want between two stretches of %d", n, looked, syncStretch)
	}
}

// One read of the Ascended records serves a whole pass over everybody, and
// whoever has the quests between two of its stretches reads for itself.
func TestAPassReadsTheAscendedOnce(t *testing.T) {
	qe := &QuestEngine{chars: map[uint32]*questChar{}}
	for id := uint32(1); id <= 3*syncStretch; id++ {
		qe.chars[id] = &questChar{serverID: id}
	}
	var asc *syncAscended
	looked, got := 0, make(chan bool, 1)
	qe.eachChar(nil, func(uint32, *questChar) {
		if looked++; looked == 1 {
			asc = qe.syncAsc
			asks := make(chan struct{})
			go func() {
				close(asks)
				qe.mu.Lock()
				defer qe.mu.Unlock()
				got <- qe.syncAsc != nil
			}()
			<-asks
		}
		if qe.syncAsc != asc || asc == nil {
			t.Fatalf("the %dth's read is not the first's", looked)
		}
		time.Sleep(500 * time.Microsecond)
	})
	if <-got {
		t.Error("the pass's read is there for whoever has the quests between two stretches")
	}
	if qe.syncAsc != nil {
		t.Error("the pass's read outlives it")
	}
}

// A character's rows read again (a panel's edit) that leave it nothing to be
// marked for take its marks away: what the World holds for it is not forgotten.
func TestReloadedCharactersHeadMarksAreTakenBack(t *testing.T) {
	setHeadMode(t, "all")
	qe, ps, _, cs := newMarksBench(t, 200, 1)
	p := ps[0]
	qe.gw.WantQuestHeadMarks(p, true, false)
	now := time.Now()
	qe.syncHeadMarks(now)
	if cs[0].headSent == "" || cs[0].headSent == "none" {
		t.Fatalf("the bench marks nobody: %q", cs[0].headSent)
	}
	sent := cs[0].headSent
	qe.ReloadCharacter(p.CharServerID)
	if got := qe.chars[p.CharServerID].headSent; got != sent {
		t.Fatalf("the World marks %q for it, the quests remember %q", sent, got)
	}
}
