package entity

import (
	"fmt"
	"testing"

	"github.com/eqoa/server/internal/database"
)

// A froglok reads its starting standings off its own race's factionstart rows
// (race 10) and rows for any race, never a human's. Before, it read a human of
// the east's: the move copies what those gave it into race-10 rows first
// (froglokCopyRows, as the data step does), so no froglok's start moves.
// Synthetic factions and numbers throughout.

const nClasses = 15

// oldFroglokCombo is the combo a froglok was read as before: a human of the east.
func oldFroglokCombo(class int) factionCombo { return factionCombo{0, class, 1} }

// oldComboOf is comboOf as it was before frogloks had their own rows.
func oldComboOf(race, class, hum int) factionCombo {
	switch {
	case race == raceFroglok:
		return oldFroglokCombo(class)
	case race == 0 && hum != 2:
		return factionCombo{0, class, 1}
	case race != 0:
		hum = 0
	}
	return factionCombo{race, class, hum}
}

// froglokStartRows is a mixed set of start rows of every shape a froglok's old
// lookup could meet: an eastern human's by race, class and city; any race's by
// class and city (the most specific a race-10 row could compete with); rows
// that never held a froglok (the west's, an elf's, a custom race's).
func froglokStartRows() []database.FactionStartRow {
	return []database.FactionStartRow{
		{Race: 0, Class: -1, HumType: 1, Faction: "Test City A", Standing: -500},
		{Race: 0, Class: 3, HumType: 1, Faction: "Test City A", Standing: -2000},
		{Race: 0, Class: 11, HumType: -1, Faction: "Test City A", Standing: -1500},
		{Race: -1, Class: 3, HumType: 1, Faction: "Test City B", Standing: 250},
		{Race: -1, Class: -1, HumType: -1, Faction: "Test City B", Standing: 40},
		{Race: 0, Class: -1, HumType: -1, Faction: "Test City B", Standing: 60},
		{Race: -1, Class: 9, HumType: -1, Faction: "Test Guard C", Standing: -99},
		{Race: 0, Class: -1, HumType: 2, Faction: "Test Guard C", Standing: 700},
		{Race: 1, Class: -1, HumType: -1, Faction: "Test Guard C", Standing: 900},
		{Race: 12, Class: -1, HumType: -1, Faction: "Test City A", Standing: 333},
		{Race: -1, Class: -1, HumType: 0, Faction: "Test Guard D", Standing: -700},
	}
}

var froglokTestFactions = []database.FactionDefault{
	{Name: "Test City A", Standing: 100}, {Name: "Test City B", Standing: 0},
	{Name: "Test Guard C", Standing: -10}, {Name: "Test Guard D", Standing: 5},
}

// froglokCopyRows is the data step's rule: for every class and every faction a
// froglok had a start row for, a race-10 row of that class (any city) at what
// the old lookup gave.
func froglokCopyRows(w *World, rows []database.FactionStartRow) []database.FactionStartRow {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []database.FactionStartRow
	for c := 0; c < nClasses; c++ {
		for f, v := range w.factions.startsFor(oldFroglokCombo(c)) {
			out = append(out, database.FactionStartRow{Race: raceFroglok, Class: c, HumType: -1, Faction: f, Standing: v})
		}
	}
	return out
}

func froglokWorld(t *testing.T) *aggroFix {
	t.Helper()
	f := newAggroFix(t, 10)
	f.w.SetFactionDefaults(froglokTestFactions)
	f.w.SetFactionStarts(froglokStartRows())
	return f
}

// standingsOf is a character's standing in every test faction, as the world
// reads it (no own standings).
func standingsOf(f *aggroFix, race, class, hum int) map[string]int {
	f.p.Race, f.p.Class, f.p.HumType = race, class, hum
	out := map[string]int{}
	for _, d := range froglokTestFactions {
		v, _ := f.w.Standing(f.sess, d.Name)
		out[d.Name] = v
	}
	return out
}

// oldStart is what the old lookup gave a race, class and city in a faction.
func oldStart(w *World, race, class, hum int, faction string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if v, ok := w.factions.startsFor(oldComboOf(race, class, hum))[faction]; ok {
		return v
	}
	return w.factions.byName[faction]
}

// Test 1: every class and faction, a froglok starts the same before and after,
// once the race-10 rows are copied.
func TestFroglokStartsTheSameAfterTheCopy(t *testing.T) {
	f := froglokWorld(t)
	rows := froglokStartRows()
	before := map[string]int{}
	for c := 0; c < nClasses; c++ {
		for _, d := range froglokTestFactions {
			before[fmt.Sprint(c, d.Name)] = oldStart(f.w, raceFroglok, c, 0, d.Name)
		}
	}
	all := append(rows, froglokCopyRows(f.w, rows)...)
	f.w.SetFactionStarts(all)
	for c := 0; c < nClasses; c++ {
		for hum := 0; hum <= 2; hum++ {
			got := standingsOf(f, raceFroglok, c, hum)
			for _, d := range froglokTestFactions {
				if want := before[fmt.Sprint(c, d.Name)]; got[d.Name] != want {
					t.Errorf("froglok class %d city %d, %s: %d, want %d", c, hum, d.Name, got[d.Name], want)
				}
			}
		}
	}
}

// Without its copied rows a froglok no longer reads a human's: a human-only row
// is not its start (the faction's own or an any-race row is).
func TestFroglokNoLongerReadsAHumansRows(t *testing.T) {
	f := froglokWorld(t)
	got := standingsOf(f, raceFroglok, 3, 0)
	if got["Test City A"] != 100 {
		t.Errorf("Test City A: %d, want the faction's own 100 (the human rows no longer hold)", got["Test City A"])
	}
	if got["Test City B"] != 250 {
		t.Errorf("Test City B: %d, want the any-race row's 250", got["Test City B"])
	}
}

// Test 2: once copied, a human-of-the-east row's change leaves frogloks alone,
// and a race-10 row's change moves frogloks alone.
func TestFroglokRowsAreTheirOwn(t *testing.T) {
	f := froglokWorld(t)
	base := froglokStartRows()
	copied := froglokCopyRows(f.w, base)
	f.w.SetFactionStarts(append(append([]database.FactionStartRow(nil), base...), copied...))
	frogBefore := standingsOf(f, raceFroglok, 3, 0)
	humanBefore := standingsOf(f, 0, 3, 1)
	elfBefore := standingsOf(f, 1, 3, 0)

	// a human of the east's row changes (a new one, and an old one's value)
	changed := append([]database.FactionStartRow(nil), base...)
	changed[0].Standing = 1999
	changed = append(changed, database.FactionStartRow{Race: 0, Class: 3, HumType: 1, Faction: "Test Guard D", Standing: -2000})
	f.w.SetFactionStarts(append(changed, copied...))
	if got := standingsOf(f, raceFroglok, 3, 0); fmt.Sprint(got) != fmt.Sprint(frogBefore) {
		t.Errorf("a human row's change moved a froglok: %v, was %v", got, frogBefore)
	}
	if got := standingsOf(f, 0, 3, 1); got["Test Guard D"] != -2000 {
		t.Errorf("the human row's change did not reach the human: %v", got)
	}

	// a race-10 row changes: frogloks alone
	frog := append([]database.FactionStartRow(nil), copied...)
	for i := range frog {
		if frog[i].Class == 3 && frog[i].Faction == "Test City A" {
			frog[i].Standing = -1234
		}
	}
	f.w.SetFactionStarts(append(append([]database.FactionStartRow(nil), base...), frog...))
	if got := standingsOf(f, raceFroglok, 3, 0); got["Test City A"] != -1234 {
		t.Errorf("a race-10 row's change: froglok %d, want -1234", got["Test City A"])
	}
	if got := standingsOf(f, 0, 3, 1); fmt.Sprint(got) != fmt.Sprint(humanBefore) {
		t.Errorf("a race-10 row's change moved a human: %v, was %v", got, humanBefore)
	}
	if got := standingsOf(f, 1, 3, 0); fmt.Sprint(got) != fmt.Sprint(elfBefore) {
		t.Errorf("a race-10 row's change moved an elf: %v, was %v", got, elfBefore)
	}
}

// Test 3: humans, the game's other races and the custom races start as before.
func TestOtherRacesStartAsBefore(t *testing.T) {
	f := froglokWorld(t)
	f.w.SetFactionStarts(append(froglokStartRows(), froglokCopyRows(f.w, froglokStartRows())...))
	for race := 0; race <= 32; race++ {
		if race == raceFroglok {
			continue
		}
		if comboOf(race, 3, 1) != oldComboOf(race, 3, 1) {
			t.Fatalf("race %d's combo changed", race)
		}
		for c := 0; c < nClasses; c++ {
			for hum := 0; hum <= 2; hum++ {
				got := standingsOf(f, race, c, hum)
				for _, d := range froglokTestFactions {
					if want := oldStart(f.w, race, c, hum, d.Name); got[d.Name] != want {
						t.Errorf("race %d class %d city %d, %s: %d, want %d", race, c, hum, d.Name, got[d.Name], want)
					}
				}
			}
		}
	}
}

// Test 4: a froglok's own standing stays its own; one it has not moved reads
// the copied start, the same as before.
func TestFroglokOwnStandingKept(t *testing.T) {
	f := froglokWorld(t)
	before := oldStart(f.w, raceFroglok, 3, 0, "Test City A")
	f.w.SetFactionStarts(append(froglokStartRows(), froglokCopyRows(f.w, froglokStartRows())...))
	f.p.Factions = map[string]int{"Test City B": -321}
	got := standingsOf(f, raceFroglok, 3, 0)
	if got["Test City B"] != -321 {
		t.Errorf("its own standing: %d, want -321", got["Test City B"])
	}
	if got["Test City A"] != before {
		t.Errorf("a faction it has not moved: %d, want %d", got["Test City A"], before)
	}
}

// Test 5: target faces, on-sight aggro and race illusions read as before, for a
// froglok and for a human of the east, including either one in the other's guise.
func TestFroglokFacesAggroAndIllusionsAsBefore(t *testing.T) {
	type look struct {
		face   byte
		threat bool
		stand  int
	}
	read := func(f *aggroFix, npc *NPC, race, illusion int) look {
		f.p.Race, f.p.Class, f.p.HumType = race, 3, 1
		f.p.Effects = nil
		if illusion >= 0 {
			f.p.Effects = []*ActiveEffect{{Form: 1, Rules: EffectRules{FactionRace: illusion + 1}}}
		}
		v, _ := f.w.Standing(f.sess, "Test City A")
		f.w.mu.Lock()
		th := f.w.threatensLocked(npc, f.p)
		f.w.mu.Unlock()
		return look{f.w.TargetFace(f.p, npc), th, v}
	}
	setup := func(rows []database.FactionStartRow) (*aggroFix, *NPC) {
		f := newAggroFix(t, 10)
		f.w.SetFactionDefaults(froglokTestFactions)
		f.w.SetFactionStarts(rows)
		f.w.SetNPCFactions([]database.NPCFactionRow{{Name: "test sentry", World: -1, Faction: "Test City A"}})
		npc := f.npc(9001, "test sentry", 10, ghoulBody, 1005, 1005)
		return f, npc
	}
	// before: the old rows read the old way (a froglok's copied rows equal an
	// eastern human's), against after: the new code with the copied rows
	oldF, oldNPC := setup(froglokStartRows())
	copied := froglokCopyRows(oldF.w, froglokStartRows())
	newF, newNPC := setup(append(froglokStartRows(), copied...))
	for _, c := range []struct{ race, illusion int }{
		{raceFroglok, -1}, {0, -1}, {raceFroglok, 0}, {0, raceFroglok}, {raceFroglok, 1}, {1, raceFroglok},
	} {
		// the old world's froglok is read as the human of the east it was
		oldRace, oldIll := c.race, c.illusion
		if oldRace == raceFroglok {
			oldRace = 0
		}
		if oldIll == raceFroglok {
			oldIll = 0
		}
		want := read(oldF, oldNPC, oldRace, oldIll)
		if got := read(newF, newNPC, c.race, c.illusion); got != want {
			t.Errorf("race %d in race %d's guise: %+v, want %+v", c.race, c.illusion, got, want)
		}
	}
}

// Test 6: the undo (the code back, the copied rows out) gives every froglok the
// same starts again.
func TestFroglokUndoKeepsTheStarts(t *testing.T) {
	f := froglokWorld(t)
	rows := froglokStartRows()
	copied := froglokCopyRows(f.w, rows)
	f.w.SetFactionStarts(append(rows, copied...))
	after := map[string]int{}
	for c := 0; c < nClasses; c++ {
		for k, v := range standingsOf(f, raceFroglok, c, 0) {
			after[fmt.Sprint(c, k)] = v
		}
	}
	f.w.SetFactionStarts(rows) // the rows out; the old code is the old combo
	for c := 0; c < nClasses; c++ {
		for _, d := range froglokTestFactions {
			if got, want := oldStart(f.w, raceFroglok, c, 0, d.Name), after[fmt.Sprint(c, d.Name)]; got != want {
				t.Errorf("undone, class %d %s: %d, want %d", c, d.Name, got, want)
			}
		}
	}
}
