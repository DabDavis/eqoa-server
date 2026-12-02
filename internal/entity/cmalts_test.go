package entity

import (
	"fmt"
	"reflect"
	"sort"
	"testing"

	"github.com/eqoa/server/internal/database"
)

// The spells of the Sorcerer's Fingers rows (jib's board #874): each line's plain Fingers, its
// Ascended form (one server's), the Sorcerer's upgrade, then Warlock's Wiggling Fingers and
// Sorcerer's Sizzling Fingers.
const (
	fFlame, fFrost, fThunder    = 900776, 900777, 900778
	aFlame, aFrost, aThunder    = 907245, 907246, 907247
	sFlame, sFrost, sThunder    = 900789, 900790, 900791
	wiggling, sizzling          = 900784, 900785
	cmSorcerer, cmSizzling      = 7111, 7115
	cmFlame, cmFrost, cmThunder = 7116, 7117, 7118
	cmWiggling                  = 2661
)

// sorcererFingersRows are cmcatalog's rows for the Sorcerer's Fingers as #874 writes them: the
// Sorcerer, an upgrade of each Fingers (it takes the plain Fingers, or with ascended the
// Ascended one standing in, and gives the Sorcerer's), Warlock's Wiggling Fingers taking each
// line in any of its forms, and Sorcerer's Sizzling Fingers after all four. ascended is the
// server whose Ascended Fingers stand in (one writes "base|Ascended", the other the base alone).
func sorcererFingersRows(ascended bool) []database.CMRankRow {
	const wizard, races = 1 << 13, 2047
	rows := []database.CMRankRow{
		{ID: cmSorcerer, Category: 4, Classes: wizard, Races: races, Mastery: "Sorcerer", Rank: 1, Name: "Sorcerer", Cost: 200,
			Level: 55, Enabled: true},
		{ID: cmSizzling, Category: 4, Classes: wizard, Races: races, Mastery: "Sorcerer", Rank: 5, Name: "Sorcerer's Sizzling Fingers",
			Parent: cmSorcerer, Level: 60, RequireRanks: "2661,7116,7117,7118",
			Requires: "Warlock's Wiggling Fingers@60", RequireSpells: fmt.Sprint(wiggling),
			Adds: "Sorcerer's Sizzling Fingers@60", AddSpells: fmt.Sprint(sizzling),
			Removes: "Warlock's Wiggling Fingers@60", RemoveSpells: fmt.Sprint(wiggling), Enabled: true},
	}
	var wig []string
	for i, l := range []struct {
		name                 string
		id, plain, asc, sorc int
	}{{"Flame", cmFlame, fFlame, aFlame, sFlame}, {"Frost", cmFrost, fFrost, aFrost, sFrost}, {"Thunder", cmThunder, fThunder, aThunder, sThunder}} {
		ids := fmt.Sprint(l.plain)
		if ascended {
			ids += fmt.Sprintf("|%d", l.asc)
		}
		rows = append(rows, database.CMRankRow{ID: l.id, Category: 4, Classes: wizard, Races: races, Mastery: "Sorcerer", Rank: 6 + i,
			Name: "Sorcerer's Fingers of " + l.name, Parent: cmSorcerer, Cost: 5, Level: 60,
			Requires: "Fingers of " + l.name + "@60", RequireSpells: ids, Adds: "Sorcerer's Fingers of " + l.name + "@60",
			AddSpells: fmt.Sprint(l.sorc), Removes: "Fingers of " + l.name + "@60", RemoveSpells: ids, Enabled: true})
		wig = append([]string{fmt.Sprintf("%s|%d", ids, l.sorc)}, wig...) // Thunder, Frost, Flame
	}
	const three = "Fingers of Thunder@60; Fingers of Frost@60; Fingers of Flame@60"
	ids := wig[0] + "," + wig[1] + "," + wig[2]
	return append(rows, database.CMRankRow{ID: cmWiggling, Category: 2, Classes: 31744, Races: races,
		Mastery: "Warlocks Wiggling Fingers", Rank: 1, Name: "Warlock's Wiggling Fingers", Cost: 5, Level: 60,
		Requires: three, RequireSpells: ids, Adds: "Warlock's Wiggling Fingers@60", AddSpells: fmt.Sprint(wiggling),
		Removes: three, RemoveSpells: ids, Enabled: true})
}

// spellsOf is every spell of the abilities, each form of an entry with stand-ins, sorted.
func spellsOf(as []CMAbility) []int {
	out := []int{}
	for _, a := range as {
		out = append(out, a.ids()...)
	}
	sort.Ints(out)
	return out
}

// jib's board #875: the mastery books judged an "a|b|c" entry by its first spell alone. Now each
// form of it counts, on both servers' rows:
//   - Warlock's Wiggling Fingers removed, the three Sorcerer's upgrades kept: back in, the
//     Sorcerer's Fingers it took (until now nothing: each entry's plain Fingers was the upgrade's);
//   - a reset of the upgrades, Wiggling and Sizzling: back in, the plain Fingers alone (and the
//     Ascended ones where they stand in), never the Sorcerer's ones, which go out with their
//     upgrades (until now both, side by side);
//   - a template buying an upgrade and Wiggling at once: the Sorcerer's Fingers never given (Wiggling
//     takes it), and what each took kept as if bought one after the other (CMAddTaken).
//
// The control: an entry with no stand-ins is judged as before.
func TestCMBooksJudgeEveryFormOfAnEntry(t *testing.T) {
	for _, ascended := range []bool{true, false} {
		w := NewWorld()
		w.SetCMCatalog(sorcererFingersRows(ascended))
		ranks := func(ids ...int) []*CMRank {
			var out []*CMRank
			for _, id := range ids {
				out = append(out, w.cms.byID[id])
			}
			return out
		}
		plain := []int{fFlame, fFrost, fThunder}
		if ascended {
			plain = []int{fFlame, fFrost, fThunder, aFlame, aFrost, aThunder}
		}
		sort.Ints(plain)

		out, back := CMRemovalBook(ranks(cmWiggling), ranks(cmSorcerer, cmFlame, cmFrost, cmThunder))
		if got := spellsOf(back); !reflect.DeepEqual(got, []int{sFlame, sFrost, sThunder}) {
			t.Errorf("ascended %v: Wiggling removed, the upgrades kept: back %v, want the Sorcerer's Fingers", ascended, got)
		}
		if got := spellsOf(out); !reflect.DeepEqual(got, []int{wiggling}) {
			t.Errorf("ascended %v: Wiggling removed: out %v", ascended, got)
		}
		// one upgrade kept: the other two lines come back in any form, Flame in the Sorcerer's alone
		_, back = CMRemovalBook(ranks(cmWiggling), ranks(cmSorcerer, cmFlame))
		want := []int{fFrost, fThunder, sFlame, sFrost, sThunder}
		if ascended {
			want = append(want, aFrost, aThunder)
		}
		sort.Ints(want)
		if got := spellsOf(back); !reflect.DeepEqual(got, want) {
			t.Errorf("ascended %v: Wiggling removed, Flame's upgrade kept: back %v, want %v", ascended, got, want)
		}

		out, back = CMRemovalBook(ranks(cmWiggling, cmSorcerer, cmSizzling, cmFlame, cmFrost, cmThunder), nil)
		if got := spellsOf(back); !reflect.DeepEqual(got, plain) {
			t.Errorf("ascended %v: a reset: back %v, want the plain Fingers %v", ascended, got, plain)
		}
		if got := spellsOf(out); !reflect.DeepEqual(got, []int{wiggling, sizzling, sFlame, sFrost, sThunder}) {
			t.Errorf("ascended %v: a reset: out %v", ascended, got)
		}

		give, take := CMAddBook(ranks(cmFlame, cmWiggling))
		if got := spellsOf(give); !reflect.DeepEqual(got, []int{wiggling}) {
			t.Errorf("ascended %v: Flame's upgrade and Wiggling bought at once: give %v, want Wiggling alone", ascended, got)
		}
		wantTake := append([]int{sFlame, sFrost, sThunder}, plain...) // every form of each line
		sort.Ints(wantTake)
		if got := spellsOf(take); !reflect.DeepEqual(got, wantTake) {
			t.Errorf("ascended %v: bought at once: take %v, want %v", ascended, got, wantTake)
		}
		took := CMAddTaken(ranks(cmFlame, cmWiggling), []int{fFlame, fFrost, fThunder})
		sort.Ints(took[cmWiggling])
		if !reflect.DeepEqual(took[cmFlame], []int{fFlame}) || !reflect.DeepEqual(took[cmWiggling], []int{fFrost, fThunder, sFlame}) {
			t.Errorf("ascended %v: what each took: %v, want Flame's upgrade the Fingers of Flame, Wiggling its Sorcerer's one", ascended, took)
		}
	}

	// the control: no stand-ins, judged as before (a kept rank's replaced spell stays out, a removed
	// one's give is not given back)
	w := NewWorld()
	w.SetCMCatalog([]database.CMRankRow{
		{ID: 1, Classes: 32767, Races: 2047, Name: "A", Level: 1, Adds: "B@1", AddSpells: "2", Removes: "A@1", RemoveSpells: "1", Enabled: true},
		{ID: 2, Classes: 32767, Races: 2047, Name: "C", Level: 1, Adds: "C@1", AddSpells: "3", Removes: "A@1", RemoveSpells: "1", Enabled: true},
	})
	_, back := CMRemovalBook([]*CMRank{w.cms.byID[2]}, []*CMRank{w.cms.byID[1]})
	if len(back) != 0 {
		t.Errorf("the control: C removed, A kept: back %v, want nothing", spellsOf(back))
	}
	_, back = CMRemovalBook([]*CMRank{w.cms.byID[1], w.cms.byID[2]}, nil)
	if got := spellsOf(back); !reflect.DeepEqual(got, []int{1}) {
		t.Errorf("the control: both removed: back %v, want [1] once", got)
	}
	if got := CMAddTaken([]*CMRank{w.cms.byID[1]}, []int{1, 9}); !reflect.DeepEqual(got, map[int][]int{1: {1}}) {
		t.Errorf("the control: one rank bought: took %v", got)
	}
}

// A template that keeps Warlock's Wiggling Fingers and leaves out the Sorcerer's upgrades it was
// bought on: Wiggling is taken away and bought again (Removed and Added), so the book goes back
// through the plain Fingers and Wiggling takes those; kept as it was, it held the Sorcerer's
// Fingers to hand back at its removal (jib's board #875). The controls: a template of what the
// character holds changes nothing; one leaving out Wiggling keeps the upgrades as they are.
func TestPlanRespecBuysAgainARankBoughtOnOneItTakesAway(t *testing.T) {
	w := NewWorld()
	w.SetCMCatalog(sorcererFingersRows(true))
	held := map[int]int{cmSorcerer: 200, cmFlame: 5, cmFrost: 5, cmThunder: 5, cmWiggling: 5}
	newP := func() *Player {
		cms := map[int]int{}
		for id, c := range held {
			cms[id] = c
		}
		return &Player{Class: 13, Level: 60, CMs: cms, Mastery: Mastery{Points: 100, Spent: 220}}
	}
	k := CMKnows{Book: map[int]bool{wiggling: true}} // Wiggling took the three Sorcerer's Fingers
	tpl := func(ids ...int) []CMTemplateRank {
		var out []CMTemplateRank
		for _, id := range ids {
			out = append(out, CMTemplateRank{ID: id, Cost: held[id]})
		}
		return out
	}
	pl, _ := w.planRespecLocked(newP(), [7]int{}, [7]int{}, tpl(cmSorcerer, cmWiggling), k)
	if len(pl.Skipped) != 0 || !reflect.DeepEqual(pl.Kept, []int{cmSorcerer}) ||
		!reflect.DeepEqual(pl.Removed, []int{cmWiggling, cmFlame, cmFrost, cmThunder}) || !reflect.DeepEqual(pl.Added, []int{cmWiggling}) {
		t.Errorf("Wiggling kept, the upgrades left out: kept %v removed %v added %v (skipped %v)", pl.Kept, pl.Removed, pl.Added, pl.Skipped)
	}
	pl, _ = w.planRespecLocked(newP(), [7]int{}, [7]int{}, tpl(cmSorcerer, cmFlame, cmFrost, cmThunder, cmWiggling), k)
	if pl.Changes() || len(pl.Removed) != 0 || len(pl.Added) != 0 {
		t.Errorf("the control, all of it kept: removed %v added %v", pl.Removed, pl.Added)
	}
	pl, _ = w.planRespecLocked(newP(), [7]int{}, [7]int{}, tpl(cmSorcerer, cmFlame, cmFrost, cmThunder), k)
	if !reflect.DeepEqual(pl.Removed, []int{cmWiggling}) || len(pl.Added) != 0 ||
		!reflect.DeepEqual(pl.Kept, []int{cmSorcerer, cmFlame, cmFrost, cmThunder}) {
		t.Errorf("the control, Wiggling left out: kept %v removed %v added %v", pl.Kept, pl.Removed, pl.Added)
	}
}
