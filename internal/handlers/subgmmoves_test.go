package handlers

import (
	"slices"
	"testing"

	"github.com/eqoa/server/internal/database"
)

// The sub GMs' commands are their own suggestions (testersuggest.go: the GM's
// words name them, testerAliases, tested in testerreview_test.go), and /fly, /speed, /goto (#teleport its other name) and
// /gotoplayer alone (the owner, 2026-12-01: "take away everything but /fly
// /speed /goto /gotoplayer the click to teleport on map"; devcmds.go's
// subGMCommands): granted gives a sub GM those and refuses it every other GM
// command; a player (no subgm_moves row) is granted none.
func TestSubGMCommandsAreTheMovesAlone(t *testing.T) {
	var got []string
	for cmd := range subGMCommands {
		got = append(got, cmd)
	}
	slices.Sort(got)
	if want := []string{"#fly", "#goto", "#gotoplayer", "#review", "#speed",
		"#tclone", "#tdelete", "#teleport", "#tmove", "#tplace", "#troamer"}; !slices.Equal(got, want) {
		t.Fatalf("subGMCommands %v, want %v", got, want)
	}
	c := newChatWorld(t)
	c.h.SetAccessLevels(subs{levels{1: 0, 2: 0}, map[int]bool{1: true}})
	fs, _ := c.join(1, "Neo", 25000, 15000, 0)
	fs.SetAccountID(1)
	ps, _ := c.join(2, "Player", 25010, 15010, 0)
	ps.SetAccountID(2)
	for _, cmd := range got {
		if !c.h.granted(fs, cmd) || c.h.granted(ps, cmd) {
			t.Errorf("%s: the sub GM %v, the player %v", cmd, c.h.granted(fs, cmd), c.h.granted(ps, cmd))
		}
	}
	for cmd := range gmCommands {
		if !subGMCommands[testerAlias(cmd)] && c.h.granted(fs, cmd) {
			t.Errorf("a sub GM granted %s", cmd)
		}
	}
	for _, cmd := range []string{"#reviewport", "#placeholder", "#tele", "#grpsummon", "#summon", "#safemode", "#testmode"} {
		if c.h.granted(fs, cmd) {
			t.Errorf("a sub GM granted %s", cmd)
		}
	}
}

// subLevels is cfLevels with account 2 a sub GM (a subgm_moves row).
type subLevels struct{ cfLevels }

func (subLevels) SubGM(id int) (bool, error) { return id == 2, nil }

// /campfix is everyone's (campfix.go), a sub GM's too (the owner, 2026-12-01,
// keeping it beside the moves): a sub GM with no panel opens a report, marks,
// and sends it, filed as campfix_reports' row and a work board entry for the
// GMs' review, its marks none of gmmarks'.
func TestASubGMFilesACampReport(t *testing.T) {
	w := campfixWorld(t)
	w.h.SetAccessLevels(subLevels{cfLevels{1: 1, 2: 0}})
	if w.h.isGM(w.ps) || !w.h.isSubGM(w.ps) {
		t.Fatal("the player is no sub GM")
	}
	w.ok(w.ps, "/campfix")
	w.at(w.pp, 25010, 15000)
	w.ok(w.ps, "/mark bandit")
	got := w.ok(w.ps, "/campfix")
	r := w.sent(got)
	if r.AccountID != 2 || r.Status != database.CampfixWaiting || r.Board == 0 {
		t.Fatalf("the sub GM's report: %+v", r)
	}
	if e, ok, err := w.db.WorkEntryByID(r.Board); err != nil || !ok || e.Owner != CampfixBoardOwner {
		t.Fatalf("its board entry: %+v %v %v", e, ok, err)
	}
	if m, _ := w.db.GMMarks(2); len(m) != 0 {
		t.Fatalf("the sub GM's marks went to gmmarks: %+v", m)
	}
}
