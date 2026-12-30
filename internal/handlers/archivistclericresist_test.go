package handlers

import (
	"fmt"
	"slices"
	"testing"
)

// Slagbreath's cleric resist path (work #3669, #3816): its records at 20, 30
// and 40 are Elemental Ward, Guard and Barrier, under the ids the Wards had,
// while the quests' options keep the path's name "Poison Ward" (and with it
// every pick already made). The Archivist, the scribe and the quests must read
// them as that one path; a server whose quests still give the Wards reads them
// as before.

const (
	spWard20, spWard30, spWard40 = 700184, 700339, 700454
	spBulwark, spBlessings       = 900299, 701255
	spDress, spBind, spStitch    = 700187, 700322, 700470
	spFirstAid, spRemedy         = 700601, 700637
)

func clericRig(t *testing.T, level int, n20, n30, n40 string) *pathRig {
	t.Helper()
	f := newPathRig(t, level)
	f.p.Class = clericClass
	for _, s := range []struct {
		id    int
		name  string
		level int
	}{{spWard20, n20, 20}, {spWard30, n30, 30}, {spWard40, n40, 40}, {spBulwark, "Elemental Bulwark", 49},
		{spBlessings, "Ward of Blessings", 49}, {spDress, "Field Dress", 20}, {spBind, "Bind Wounds", 30},
		{spStitch, "Quick Stitching", 40}, {spFirstAid, "First Aid", 49}, {spRemedy, "Remedy", 49}} {
		f.spell(s.id, s.name, s.level, "")
	}
	ward, dress := f.scroll(n20, 1<<clericClass, 20), f.scroll("Field Dress", 1<<clericClass, 20)
	pair := func(a, ga, b, gb string) string {
		return fmt.Sprintf(`{"ask":"Which?","options":[{"answer":%q,%s,"path":"Poison Ward"},{"answer":%q,%s,"path":"Bind Wounds"}]}`, a, ga, b, gb)
	}
	sp := func(id int) string { return fmt.Sprintf(`"spells":"%d"`, id) }
	it := func(id int) string { return fmt.Sprintf(`"items":"%d"`, id) }
	f.quest(100566, "1-20/qeynos/cleric/L20", pair(n20, it(ward), "Field Dress", it(dress)))
	f.quest(100953, "30,40,49/group-1-good/L30-cleric", pair(n30, sp(spWard30), "Bind Wounds", sp(spBind)))
	f.quest(100958, "30,40,49/group-1-good/L40-cleric", pair(n40, sp(spWard40), "Quick Stitching", sp(spStitch)))
	f.quest(100963, "30,40,49/group-1-good/L49-cleric", fmt.Sprintf(`{"ask":"Which?","options":[`+
		`{"answer":"Remedy",%s,"for":"Bind Wounds"},{"answer":"Ward of Blessings",%s,"for":"Poison Ward"},`+
		`{"answer":"Elemental Bulwark",%s,"for":"Bind Wounds, Elemental Guard, mixed"},`+
		`{"answer":"First Aid",%s,"for":"Poison Ward, Elemental Guard, mixed"}]}`,
		sp(spRemedy), sp(spBlessings), sp(spBulwark), sp(spFirstAid)))
	if _, err := f.db.Exec(`UPDATE quests SET classes='9' WHERE questid IN (100566,100953,100958,100963)`); err != nil {
		t.Fatal(err)
	}
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestTheClericsElementalWardsAreTheResistPath(t *testing.T) {
	for _, c := range []struct{ label, n20, n30, n40, path string }{
		{"Slagbreath", "Elemental Ward", "Elemental Guard", "Elemental Barrier", "Elemental Ward"},
		{"the Wards", "Disease Ward", "Poison Ward", "Flame Ward", "Poison Ward"},
	} {
		t.Run(c.label, func(t *testing.T) {
			f := clericRig(t, 49, c.n20, c.n30, c.n40)
			answers := []string{"The path of " + c.path, "The path of Bind Wounds", archivistPathNeither}

			// the whole path, its 49 the specialized one
			_, box := f.paths(answers...)
			f.pick(box, 0)
			resist := []string{"1623@0/0", "6101@1/1", bookRow(spWard20, 2), bookRow(spWard30, 3), bookRow(spWard40, 4), bookRow(spBlessings, 5)}
			f.wantBook("the resist path", resist...)
			if pol := f.qe.pathBookChoices(f.p, 49); !pol.eligible["ward of blessings"] || pol.eligible["elemental bulwark"] {
				t.Errorf("the 49 read off the resist book: %v", pol.eligible)
			}

			// there and back: every ward out, none left behind
			_, box = f.paths(answers...)
			f.pick(box, 1)
			f.pick(boxID(f.lastAsk()), 0)
			f.wantBook("the heal path", "1623@0/0", "6101@1/1", bookRow(spDress, 2), bookRow(spBind, 3), bookRow(spStitch, 4), bookRow(spRemedy, 5))
			_, box = f.paths(answers...)
			f.pick(box, 0)
			f.pick(boxID(f.lastAsk()), 0)
			f.wantBook("the resist path again", resist...)
		})
	}
}

// Picks made while the records were the Wards still prove the path, and a book
// of them is the path's already.
func TestAClericsOldWardPicksStillProveThePath(t *testing.T) {
	f := clericRig(t, 49, "Elemental Ward", "Elemental Guard", "Elemental Barrier")
	for _, q := range []int{100566, 100953, 100958} {
		f.done(q, "1:0")
	}
	f.know(spWard20, 2, 3)
	f.know(spWard30, 3, -1)
	f.know(spWard40, 4, -1)
	if pol := f.qe.pathBookChoices(f.p, 49); !pol.eligible["ward of blessings"] || pol.eligible["elemental bulwark"] {
		t.Errorf("the 49 of three resist picks: %v", pol.eligible)
	}
	_, box := f.paths("The path of Elemental Ward", "The path of Bind Wounds", archivistPathNeither)
	f.pick(box, 0)
	f.wantBook("the 49 added, the bar kept", "1623@0/0", "6101@1/1", "700184@2/3", bookRow(spWard30, 3), bookRow(spWard40, 4), bookRow(spBlessings, 5))

	// mixed picks: Bulwark, not Blessings
	g := clericRig(t, 49, "Elemental Ward", "Elemental Guard", "Elemental Barrier")
	g.done(100566, "1:0")
	g.done(100953, "1:1")
	g.done(100958, "1:0")
	if pol := g.qe.pathBookChoices(g.p, 49); pol.eligible["ward of blessings"] || !pol.eligible["elemental bulwark"] {
		t.Errorf("the 49 of mixed picks: %v", pol.eligible)
	}
}

// A player's lines fold the cleric's Elemental into the resist path at the
// same index; every other class's, and a merc's, are the table's.
func TestPlayerPathLines(t *testing.T) {
	for class, lines := range archivistPathLines {
		got := playerPathLines(class)
		if class != clericClass {
			if len(got) != len(lines) {
				t.Errorf("class %d: %d lines, want %d", class, len(got), len(lines))
			}
			continue
		}
		if len(got) != 2 || got[0][0] != lines[0][0] || got[1][0] != lines[1][0] || !slices.Contains(got[0], "Elemental Barrier") {
			t.Errorf("the cleric's lines: %v", got)
		}
	}
	if len(archivistPathLines[clericClass][0]) != 3 {
		t.Errorf("the merc's Ward line grew: %v", archivistPathLines[clericClass][0])
	}
}
