package entity

import (
	"net"
	"slices"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
)

// cmRunWorld is a world with one warrior in it and a catalog of five Brawn
// ranks (Brawn 3 at level 30), Bravery, two masteries named Focus (an
// archetype's and a class's) and a gnome's Tinker.
func cmRunWorld(t *testing.T) (*World, *session.Session, *Player) {
	t.Helper()
	w := NewWorld()
	mgr := session.NewManager()
	w.SessionManager = mgr
	all, races := 32767, 2047
	rows := []database.CMRankRow{
		{ID: 11, Category: 0, Classes: all, Races: races, Mastery: "Bravery", Rank: 1, Name: "Bravery 1", Cost: 5, Level: 1, Enabled: true},
		{ID: 21, Category: 2, Classes: all, Races: races, Mastery: "Focus", Rank: 1, Name: "Focus 1", Cost: 5, Level: 1, Enabled: true},
		{ID: 31, Category: 3, Classes: all, Races: races, Mastery: "Focus", Rank: 1, Name: "Focus 1", Cost: 5, Level: 1, Enabled: true},
		{ID: 41, Category: 1, Classes: all, Races: 1 << 3, Mastery: "Tinker", Rank: 1, Name: "Tinker 1", Cost: 5, Level: 1, Enabled: true},
	}
	for i := 1; i <= 5; i++ {
		r := database.CMRankRow{ID: i, Classes: all, Races: races, Mastery: "Brawn", Rank: i, Name: "Brawn " + string(rune('0'+i)),
			Cost: 10 * i, Level: 1, Effects: "STR:1", Enabled: true}
		if i > 1 {
			r.Parent = i - 1
		}
		if i == 3 {
			r.Level = 30
		}
		rows = append(rows, r)
	}
	w.SetCMCatalog(rows)
	p := &Player{ServerID: 801, CharServerID: 801, Name: "Runner", Level: 60, CMs: map[int]int{}, Mastery: Mastery{Points: 1000}}
	s := mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 8), Port: 7801}, 801, 801, 1, 2, true)
	w.Players[p.ServerID] = p
	s.SetECSEntity(p)
	s.SetCharacterInWorld(true)
	return w, s, p
}

// A mastery is named by its name in any case, by the one name that begins so,
// or by the id of any of its ranks; a name several begin, two masteries of one
// name, a name no one has and a rank not offered are refused, the candidates
// named (twins by their category and id). The control: one of the twins named
// by its id is found.
func TestCMRunFindsTheMasteryNamed(t *testing.T) {
	w, s, _ := cmRunWorld(t)
	line := func(text string) (string, string) {
		run, why := w.PlanCMRun(s, text, 1, CMKnows{})
		return run.Line, why
	}
	for _, text := range []string{"brawn", "BRAWN", "  Braw ", "4"} {
		if got, why := line(text); got != "Brawn" || why != "" {
			t.Errorf("%q: %q, %q; want Brawn", text, got, why)
		}
	}
	refused := map[string]string{
		"bra":   `"bra" begins 2 masteries: Bravery, Brawn. Say more of its name.`,
		"focus": `"focus" is 2 masteries: Focus (archetype, id 21), Focus (class, id 31). Name one by its id.`,
		"raw":   `You have no mastery named "raw". Did you mean Brawn?`,
		"zzz":   `You have no mastery named "zzz".`,
		"41":    "That mastery is not offered to you.",
	}
	for text, want := range refused {
		if got, why := line(text); why != want || got != "" {
			t.Errorf("%q: %q, %q; want refused %q", text, got, why, want)
		}
	}
	run, why := w.PlanCMRun(s, "31", 0, CMKnows{})
	if why != "" || run.Line != "Focus" || !slices.Equal(run.IDs(), []int{31}) {
		t.Errorf("the control, Focus by id 31: %+v, %q", run.IDs(), why)
	}
}

// A run is the ranks the player lacks up to the one asked (else the last), in
// order, as far as its points reach; the first held to BuyCM's checks and
// refused in its words. A rank held, a rank the line lacks, too few points for
// the first rank and the first rank's level are refused.
func TestCMRunPlansTheRanksLacked(t *testing.T) {
	w, s, p := cmRunWorld(t)
	p.CMs = map[int]int{1: 10}
	p.Mastery.Points = 100
	run, why := w.PlanCMRun(s, "brawn", 0, CMKnows{})
	if why != "" || !slices.Equal(run.IDs(), []int{2, 3, 4}) || run.Cost != 90 || run.Points != 100 || run.Short == nil || run.Short.ID != 5 {
		t.Errorf("Brawn with 100 points and Brawn 1 held: %v cost %d, short %v, %q; want 2-4 for 90, short at 5", run.IDs(), run.Cost, run.Short, why)
	}
	if run, why = w.PlanCMRun(s, "brawn", 3, CMKnows{}); why != "" || !slices.Equal(run.IDs(), []int{2, 3}) || run.Short != nil {
		t.Errorf("Brawn to 3: %v, short %v, %q", run.IDs(), run.Short, why)
	}
	cases := []struct {
		target int
		points int
		level  int
		want   string
	}{
		{1, 100, 60, "You already have Brawn 1."},
		{9, 100, 60, "Brawn has no rank 9 offered to you: its ranks go to 5."},
		{0, 15, 60, "You need 20 mastery points to buy Brawn 2: you have 15."},
	}
	for _, c := range cases {
		p.Mastery.Points, p.Level = c.points, c.level
		if _, why := w.PlanCMRun(s, "brawn", c.target, CMKnows{}); why != c.want {
			t.Errorf("target %d, %d points: %q, want %q", c.target, c.points, why, c.want)
		}
	}
	p.Mastery.Points, p.Level = 1000, 20
	p.CMs = map[int]int{1: 10, 2: 20}
	if _, why := w.PlanCMRun(s, "brawn", 0, CMKnows{}); why != "You must be level 30 to buy Brawn 3." {
		t.Errorf("the first rank's level: %q", why)
	}
	p.CMs = map[int]int{1: 10, 2: 20, 3: 30, 4: 40, 5: 50}
	if _, why := w.PlanCMRun(s, "brawn", 0, CMKnows{}); why != "You already have every rank of Brawn." {
		t.Errorf("every rank held: %q", why)
	}
}
