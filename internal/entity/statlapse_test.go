package entity

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/eqoa/server/internal/database"
)

// Ranks for the stat-reset tests: Brawn's six as cmcatalog has them (STR 100 to
// 310), a stat boost with no requirement (Bulging Muscles' STR 10), Vigor 1 on
// STA 100, a rank naming Brawn 6 (RequireRanks), a rank needing 200 points
// spent, and one needing nothing.
const (
	lapseBulging = 11
	lapseVigor1  = 21
	lapseOnBrawn = 141
	lapseSpent   = 900
	lapseFree    = 901
)

func statLapseRows() []database.CMRankRow {
	const all, races = 32767, 2047
	rows := []database.CMRankRow{
		{ID: lapseBulging, Classes: all, Races: races, Mastery: "Bulging Muscles", Rank: 1, Name: "Bulging Muscles 1", Cost: 10,
			Level: 10, Effects: "STR:10", Enabled: true},
		{ID: lapseVigor1, Classes: all, Races: races, Mastery: "Vigor", Rank: 1, Name: "Vigor 1", Cost: 10, Level: 10,
			MinStats: "STA:100", Effects: "STA:1,STAMax:15", Enabled: true},
		{ID: lapseOnBrawn, Classes: all, Races: races, Mastery: "Godborn", Rank: 1, Name: "Godborn", Cost: 40, Level: 60,
			RequireRanks: "6", Effects: "STR:5,STRMax:25", Enabled: true},
		{ID: lapseSpent, Classes: all, Races: races, Mastery: "Deep", Rank: 1, Name: "Deep Study", Cost: 20, Level: 60,
			Spent: 200, Enabled: true},
		{ID: lapseFree, Classes: all, Races: races, Mastery: "Free", Rank: 1, Name: "Free Rank", Cost: 5, Level: 1, Enabled: true},
	}
	need := []int{100, 125, 160, 200, 250, 310}
	for i, n := range need {
		rows = append(rows, database.CMRankRow{ID: i + 1, Classes: all, Races: races, Mastery: "Brawn", Rank: i + 1,
			Name: fmt.Sprintf("Brawn %d", i+1), Parent: i, Cost: 10 + 5*i, Level: 10, MinStats: fmt.Sprintf("STR:%d", n),
			Effects: fmt.Sprintf("STR:%d,STRMax:%d", i+1, 15+5*i), Enabled: true})
	}
	return rows
}

// statLapsePlayer is a level 60 human warrior in w (character 9: STR 75 and
// STA 80 at birth) whose training bought every rank of statLapseRows: STR 230
// (305, Bulging's 10 and Brawn 1-5's 15 make Brawn 6's 310), STA 20 (Vigor 1's
// 100), and tpWIS of WIS.
func statLapsePlayer(t *testing.T, w *World, tpWIS int) *Player {
	t.Helper()
	p := w.CreatePlayer(nil, &database.CharacterRecord{ServerID: 9, CharName: "Brawny", Race: 0, TClass: 0, Level: 60,
		TPStrength: 230, TPStamina: 20, TPWisdom: tpWIS, UnusedTP: 0, TotalTP: 250 + tpWIS})
	p.CMs = map[int]int{1: 10, 2: 15, 3: 20, 4: 25, 5: 30, 6: 35, lapseBulging: 10, lapseVigor1: 10,
		lapseOnBrawn: 40, lapseSpent: 20, lapseFree: 5}
	paid := 0
	for _, c := range p.CMs {
		paid += c
	}
	p.Mastery = Mastery{Points: 7, Spent: paid}
	w.mu.Lock()
	w.cmChangedLocked(p)
	w.mu.Unlock()
	return p
}

// The player's report of 2026-12-02: STR trained to 310 bought Brawn 6, a reset
// of the stat points alone gave every point back and left Brawn 6, so the
// points went to WIS and INT and STR kept Brawn's raised cap on a base of 111.
// Now the reset takes with the points every rank the base it leaves no longer
// meets (Brawn 1 to 6: STR 75 and Bulging's 10 are short of 100; Vigor 1: STA
// 80, its own STA not counted), the rank naming Brawn 6 (Godborn), and the rank
// needing 200 points spent, which the refund leaves short; each one's points
// given back. Bulging Muscles and the free rank stay.
func TestTrainingResetTakesTheMasteriesItsStatsHeldUp(t *testing.T) {
	w := NewWorld()
	w.SetCMCatalog(statLapseRows())
	p := statLapsePlayer(t, w, 0)
	if p.BaseStr != 75+230 || p.BaseSta != 80+20 {
		t.Fatalf("the login's base: STR %d STA %d", p.BaseStr, p.BaseSta)
	}
	w.mu.Lock()
	if got := w.cmStatLapsesLocked(p, [7]int{p.BaseStr, p.BaseSta, p.BaseAgi, p.BaseDex, p.BaseWis, p.BaseInt, p.BaseCha}); len(got) != 0 {
		t.Fatalf("the fixture: ranks not held up before the reset: %v", got)
	}
	w.mu.Unlock()
	capBefore := p.StatCaps()[0]
	spentBefore := p.Mastery.Spent

	_, after, _, lapsed, ok := w.TakeBackTraining(9, [7]int{230, 20})
	if !ok || after != 250 {
		t.Fatalf("the reset: unspent %d, %v", after, ok)
	}
	want := []int{1, 2, 3, 4, 5, 6, lapseVigor1, lapseOnBrawn, lapseSpent}
	if !reflect.DeepEqual(lapsed.Removed, want) {
		t.Fatalf("taken: %v, want %v", lapsed.Removed, want)
	}
	back := 10 + 15 + 20 + 25 + 30 + 35 + 10 + 40 + 20
	if lapsed.Paid != back || p.Mastery.Points != 7+back || p.Mastery.Spent != spentBefore-back {
		t.Errorf("points: paid %d, now %d unspent %d spent (want %d back)", lapsed.Paid, p.Mastery.Points, p.Mastery.Spent, back)
	}
	if !reflect.DeepEqual(p.CMs, map[int]int{lapseBulging: 10, lapseFree: 5}) {
		t.Errorf("kept: %v", p.CMs)
	}
	if p.BaseStr != 75 || p.CMEffects[0] != 10 {
		t.Errorf("STR base %d, from masteries %d", p.BaseStr, p.CMEffects[0])
	}
	if c := p.StatCaps()[0]; c >= capBefore {
		t.Errorf("STR's cap %d, before %d: Brawn's raise kept", c, capBefore)
	}
}

// The controls: a reset of points that held up no rank (WIS) takes none; and a
// requirement met by another rank's stats (Bulging Muscles' 10 over a base of
// 90) keeps the rank, as its purchase counted them. A rank's own stats and
// those of the ranks that follow from it never count for it: Brawn 2 on a base
// of 113 (Brawn 1's 1 and Bulging's 10 make 124 < 125) goes, with the ranks
// after it.
func TestTrainingResetKeepsTheMasteriesStillHeldUp(t *testing.T) {
	w := NewWorld()
	w.SetCMCatalog(statLapseRows())
	p := statLapsePlayer(t, w, 40)
	_, _, _, lapsed, ok := w.TakeBackTraining(9, [7]int{0, 0, 0, 0, 40})
	if !ok || len(lapsed.Removed) != 0 || len(p.CMs) != 11 || p.BaseWis != 60 {
		t.Errorf("a WIS reset took %v (%d left, WIS %d)", lapsed.Removed, len(p.CMs), p.BaseWis)
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	base := [7]int{90, 100, 60, 60, 60, 60, 60}
	if got := w.cmStatLapsesLocked(p, base); !reflect.DeepEqual(got, []int{2, 3, 4, 5, 6, lapseOnBrawn, lapseSpent}) {
		t.Errorf("STR 90: lapses %v (Brawn 1 kept by Bulging's 10)", got)
	}
	base[0] = 113
	if got := w.cmStatLapsesLocked(p, base); !reflect.DeepEqual(got, []int{2, 3, 4, 5, 6, lapseOnBrawn, lapseSpent}) {
		t.Errorf("STR 113: lapses %v (Brawn 2 not held up by its own or later ranks' STR)", got)
	}
	base[0] = 310 - 10 - 15 // Bulging's 10 and Brawn 1-5's 15 make 310
	if got := w.cmStatLapsesLocked(p, base); len(got) != 0 {
		t.Errorf("STR 285: lapses %v", got)
	}
}

// A group of either stats (CMClassStats.Any: Focus by WIS or INT) is met by
// one of them, as its purchase is.
func TestStatsMetByEitherOfAGroup(t *testing.T) {
	r := &CMRank{}
	r.MinStats, r.ClassMinStats = parseMinStats("STR:50;WIS:100|INT:100@1")
	if !r.statsMet(0, [7]int{0, 0, 0, 0, 0, 100}) || r.statsMet(0, [7]int{0, 0, 0, 0, 99, 99}) {
		t.Error("a warrior's either group")
	}
	if !r.statsMet(1, [7]int{50}) || r.statsMet(1, [7]int{49}) {
		t.Error("the control: another class takes the plain stats")
	}
}

// Only what the reset undoes: a rank the base did not hold up before it (a
// GM's grant: Brawn 6 on STR trained to 100) stays through a reset of other
// points (WIS) and through one of STR, which takes the ranks STR did hold up
// (Brawn 1) and leaves the rest for a GM.
func TestTrainingResetLeavesWhatItDidNotUndo(t *testing.T) {
	w := NewWorld()
	w.SetCMCatalog(statLapseRows())
	p := w.CreatePlayer(nil, &database.CharacterRecord{ServerID: 9, CharName: "Granted", Race: 0, TClass: 0, Level: 60,
		TPStrength: 25, TPWisdom: 10, TotalTP: 35})
	p.CMs = map[int]int{1: 10, 6: 35}
	p.Mastery = Mastery{Spent: 45}
	w.mu.Lock()
	w.cmChangedLocked(p)
	w.mu.Unlock()
	if _, _, _, lapsed, _ := w.TakeBackTraining(9, [7]int{0, 0, 0, 0, 10}); len(lapsed.Removed) != 0 {
		t.Errorf("a WIS reset took %v", lapsed.Removed)
	}
	_, _, _, lapsed, _ := w.TakeBackTraining(9, [7]int{25})
	if !reflect.DeepEqual(lapsed.Removed, []int{1}) || !reflect.DeepEqual(p.CMs, map[int]int{6: 35}) {
		t.Errorf("a STR reset took %v, kept %v", lapsed.Removed, p.CMs)
	}
}
