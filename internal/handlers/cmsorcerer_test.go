package handlers

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// The spells and ranks of the Sorcerer's Fingers rows (jib's board #874): each line's plain Fingers, its
// Ascended form (one server's), the Sorcerer's upgrade, then Warlock's Wiggling Fingers and Sorcerer's Sizzling
// Fingers.
const (
	sfFlame, sfFrost, sfThunder    = 900776, 900777, 900778
	saFlame, saFrost, saThunder    = 907245, 907246, 907247
	ssFlame, ssFrost, ssThunder    = 900789, 900790, 900791
	sWiggling, sSizzling           = 900784, 900785
	cmSorc, cmSizz                 = 7111, 7115
	cmSFlame, cmSFrost, cmSThunder = 7116, 7117, 7118
	cmWig                          = 2661
)

// sorcererRows are #874's rows: the Sorcerer, an upgrade of each Fingers (it takes the plain Fingers, or with
// ascended the Ascended one standing in, and gives the Sorcerer's), Warlock's Wiggling Fingers taking each line in
// any of its forms, and Sorcerer's Sizzling Fingers after all four. ascended is the server whose Ascended Fingers
// stand in ("base|Ascended"; the other writes the base alone).
func sorcererRows(ascended bool) []database.CMRankRow {
	const wizard, races = 1 << 13, 2047
	rows := []database.CMRankRow{
		{ID: cmSorc, Category: 4, Classes: wizard, Races: races, Mastery: "Sorcerer", Rank: 1, Name: "Sorcerer", Cost: 200,
			Level: 55, Enabled: true},
		{ID: cmSizz, Category: 4, Classes: wizard, Races: races, Mastery: "Sorcerer", Rank: 5, Name: "Sorcerer's Sizzling Fingers",
			Parent: cmSorc, Level: 60, RequireRanks: "2661,7116,7117,7118",
			Requires: "Warlock's Wiggling Fingers@60", RequireSpells: fmt.Sprint(sWiggling),
			Adds: "Sorcerer's Sizzling Fingers@60", AddSpells: fmt.Sprint(sSizzling),
			Removes: "Warlock's Wiggling Fingers@60", RemoveSpells: fmt.Sprint(sWiggling), Enabled: true},
	}
	var wig []string
	for i, l := range []struct {
		name                 string
		id, plain, asc, sorc int
	}{{"Flame", cmSFlame, sfFlame, saFlame, ssFlame}, {"Frost", cmSFrost, sfFrost, saFrost, ssFrost},
		{"Thunder", cmSThunder, sfThunder, saThunder, ssThunder}} {
		ids := fmt.Sprint(l.plain)
		if ascended {
			ids += fmt.Sprintf("|%d", l.asc)
		}
		rows = append(rows, database.CMRankRow{ID: l.id, Category: 4, Classes: wizard, Races: races, Mastery: "Sorcerer",
			Rank: 6 + i, Name: "Sorcerer's Fingers of " + l.name, Parent: cmSorc, Cost: 5, Level: 60,
			Requires: "Fingers of " + l.name + "@60", RequireSpells: ids, Adds: "Sorcerer's Fingers of " + l.name + "@60",
			AddSpells: fmt.Sprint(l.sorc), Removes: "Fingers of " + l.name + "@60", RemoveSpells: ids, Enabled: true})
		wig = append([]string{fmt.Sprintf("%s|%d", ids, l.sorc)}, wig...) // Thunder, Frost, Flame
	}
	const three = "Fingers of Thunder@60; Fingers of Frost@60; Fingers of Flame@60"
	ids := strings.Join(wig, ",")
	return append(rows, database.CMRankRow{ID: cmWig, Category: 2, Classes: 31744, Races: races,
		Mastery: "Warlocks Wiggling Fingers", Rank: 1, Name: "Warlock's Wiggling Fingers", Cost: 5, Level: 60,
		Requires: three, RequireSpells: ids, Adds: "Warlock's Wiggling Fingers@60", AddSpells: fmt.Sprint(sWiggling),
		Removes: three, RemoveSpells: ids, Enabled: true})
}

// sorcTest is a level 60 wizard with the points it needs, #874's rows, a store keeping what purchases took and a
// book of the spells given (Taunt besides, which nothing here touches).
type sorcTest struct {
	*cmTest
	store *takenMastery
}

func newSorcTest(t *testing.T, ascended bool, book ...int) *sorcTest {
	c := newCMTest(t, 13, 0, 60)
	c.w.gw.SetCMCatalog(append(testCatalog(), sorcererRows(ascended)...))
	store := &takenMastery{}
	store.book = c.book
	c.h.SetStore(store)
	c.kept = &store.keptMastery
	for _, id := range book {
		c.book.spells[id] = fmt.Sprintf("spell %d", id)
	}
	c.p.Mastery.Points = 1000
	return &sorcTest{cmTest: c, store: store}
}

// has is the book's spells, Taunt left out, sorted.
func (c *sorcTest) has() []int {
	out := []int{}
	for id := range c.book.spells {
		if id != 500 {
			out = append(out, id)
		}
	}
	sort.Ints(out)
	return out
}

// replied is whether a reply of the kind came back.
func replied(rs [][]byte, kind byte) bool {
	for _, r := range rs {
		if len(r) > 0 && r[0] == kind {
			return true
		}
	}
	return false
}

func (c *sorcTest) buy(ids ...int) {
	c.t.Helper()
	for _, id := range ids {
		if rs, red := c.send(cmBuy, id); len(red) != 0 || !replied(rs, cmRespBought) {
			c.t.Fatalf("buying %d: %v", id, red)
		}
	}
}

func (c *sorcTest) remove(ids ...int) {
	c.t.Helper()
	for _, id := range ids {
		if rs, red := c.send(cmRemove, id); len(red) != 0 || !replied(rs, cmRespRemoved) {
			c.t.Fatalf("removing %d: %v", id, red)
		}
	}
}

// refused is the red line refusing a purchase or a removal, "" when it went through.
func (c *sorcTest) refused(sub byte, id int) string {
	c.t.Helper()
	rs, red := c.send(sub, id)
	if len(red) == 0 {
		return ""
	}
	if replied(rs, cmRespBought) || replied(rs, cmRespRemoved) {
		c.t.Fatalf("%d: refused (%v) and done", id, red)
	}
	return red[0]
}

// noFreeSorcerersFingers fails when the book holds a Sorcerer's Fingers whose upgrade the character does not.
func (c *sorcTest) noFreeSorcerersFingers(when string) {
	c.t.Helper()
	for spell, cm := range map[int]int{ssFlame: cmSFlame, ssFrost: cmSFrost, ssThunder: cmSThunder} {
		if _, held := c.book.spells[spell]; held {
			if _, owned := c.p.CMs[cm]; !owned {
				c.t.Errorf("%s: the book holds %d without its upgrade %d", when, spell, cm)
			}
		}
	}
}

func sorted(ids ...int) []int {
	out := append([]int{}, ids...)
	sort.Ints(out)
	return out
}

// jib's board #875, failure 1: Warlock's Wiggling Fingers bought on Sorcerer's Fingers and removed gave back
// nothing (each line's entry judged by its plain Fingers, which the upgrade kept had replaced); with a mix, only the
// plain line. Now it gives back exactly what it took, on both servers' rows: the three Sorcerer's Fingers; a mix of
// Sorcerer's and plain; and where the Ascended Fingers stand in, an Ascended one among them.
func TestWigglingRemovedGivesBackTheSorcerersFingersItTook(t *testing.T) {
	for _, ascended := range []bool{true, false} {
		c := newSorcTest(t, ascended, sfFlame, sfFrost, sfThunder)
		c.buy(cmSorc, cmSFlame, cmSFrost, cmSThunder, cmWig)
		if got := c.has(); !reflect.DeepEqual(got, []int{sWiggling}) {
			t.Fatalf("ascended %v: Wiggling bought on the three upgrades: book %v", ascended, got)
		}
		c.remove(cmWig)
		if got := c.has(); !reflect.DeepEqual(got, []int{ssFlame, ssFrost, ssThunder}) {
			t.Errorf("ascended %v: Wiggling removed: book %v, want the three Sorcerer's Fingers", ascended, got)
		}
		c.noFreeSorcerersFingers("Wiggling removed")

		c = newSorcTest(t, ascended, sfFlame, sfFrost, sfThunder)
		c.buy(cmSorc, cmSFlame, cmSThunder, cmWig)
		c.remove(cmWig)
		if got := c.has(); !reflect.DeepEqual(got, sorted(ssFlame, sfFrost, ssThunder)) {
			t.Errorf("ascended %v: a mix: book %v, want Sorcerer's Flame and Thunder, plain Frost", ascended, got)
		}
		if !ascended {
			continue
		}
		c = newSorcTest(t, ascended, sfFlame, saFrost, sfThunder)
		c.buy(cmSorc, cmSFlame, cmSThunder, cmWig)
		c.remove(cmWig)
		if got := c.has(); !reflect.DeepEqual(got, sorted(ssFlame, saFrost, ssThunder)) {
			t.Errorf("an Ascended Frost in the mix: book %v, want Sorcerer's Flame and Thunder, Ascended Frost", got)
		}
	}
}

// jib's board #875, failure 2: a reset of the upgrades, Wiggling and Sizzling left the plain and the Sorcerer's
// Fingers side by side. Now the book is the one before the first purchase: the plain Fingers, or the Ascended one
// where it stood in; the same without Sizzling.
func TestAResetOfTheSorcerersFingersIsTheBookBefore(t *testing.T) {
	for _, ascended := range []bool{true, false} {
		before := []int{sfFlame, sfFrost, sfThunder}
		if ascended {
			before = []int{saFlame, sfFrost, sfThunder}
		}
		for _, sizz := range []bool{true, false} {
			c := newSorcTest(t, ascended, before...)
			c.buy(cmSorc, cmSFlame, cmSFrost, cmSThunder, cmWig)
			if sizz {
				c.buy(cmSizz)
				if got := c.has(); !reflect.DeepEqual(got, []int{sSizzling}) {
					t.Fatalf("ascended %v: Sizzling bought: book %v", ascended, got)
				}
			}
			c.h.GMReset(c.sess, 0)
			if got := c.has(); !reflect.DeepEqual(got, sorted(before...)) {
				t.Errorf("ascended %v, Sizzling %v: a reset: book %v, want %v", ascended, sizz, got, sorted(before...))
			}
			if len(c.p.CMs) != 0 {
				t.Errorf("a reset: ranks left %v", c.p.CMs)
			}
		}
	}
}

// jib's board #875, failure 3: an upgrade removed while Wiggling held its Sorcerer's Fingers was allowed, and
// Wiggling's removal then handed back that Sorcerer's Fingers with no upgrade. Now it is refused, as Sizzling's
// own is: Wiggling first. Then each removal gives back what it took, and at no step does the book hold a Sorcerer's
// Fingers without its upgrade. The control: with no Wiggling the upgrade is removed as before.
func TestAnUpgradeUnderWigglingIsRemovedAfterIt(t *testing.T) {
	for _, ascended := range []bool{true, false} {
		c := newSorcTest(t, ascended, sfFlame, sfFrost, sfThunder)
		c.buy(cmSorc, cmSFlame, cmSFrost, cmSThunder, cmWig)
		points, spent := c.p.Mastery.Points, c.p.Mastery.Spent
		if why := c.refused(cmRemove, cmSFlame); why != "Remove Warlock's Wiggling Fingers before Sorcerer's Fingers of Flame." {
			t.Fatalf("ascended %v: Flame's upgrade removed under Wiggling: %q", ascended, why)
		}
		if _, owned := c.p.CMs[cmSFlame]; !owned || c.p.Mastery.Points != points || c.p.Mastery.Spent != spent ||
			!reflect.DeepEqual(c.has(), []int{sWiggling}) {
			t.Fatalf("ascended %v: refused, yet changed: ranks %v, points %d/%d, book %v", ascended, c.p.CMs,
				c.p.Mastery.Points, c.p.Mastery.Spent, c.has())
		}
		c.remove(cmWig)
		c.noFreeSorcerersFingers("Wiggling removed")
		c.remove(cmSFlame)
		if got := c.has(); !reflect.DeepEqual(got, sorted(sfFlame, ssFrost, ssThunder)) {
			t.Errorf("ascended %v: then Flame's upgrade: book %v", ascended, got)
		}
		c.noFreeSorcerersFingers("Flame's upgrade removed")
		c.remove(cmSFrost, cmSThunder)
		if got := c.has(); !reflect.DeepEqual(got, []int{sfFlame, sfFrost, sfThunder}) {
			t.Errorf("ascended %v: every upgrade removed: book %v", ascended, got)
		}

		// the control
		c = newSorcTest(t, ascended, sfFlame, sfFrost, sfThunder)
		c.buy(cmSorc, cmSFlame)
		c.remove(cmSFlame)
		if got := c.has(); !reflect.DeepEqual(got, []int{sfFlame, sfFrost, sfThunder}) {
			t.Errorf("ascended %v: the control: book %v", ascended, got)
		}
	}
}

// What dab's sessions saw pass on #874's rows still does (jib's board #875): an upgrade bought on a plain or an
// Ascended Fingers and removed gives back that one, and is refused with neither; Wiggling bought on the plain or a
// mix of Ascended Fingers and removed gives them back; Sizzling is refused without Wiggling and with two upgrades,
// bought it takes Wiggling, removed it gives it back, and while it is held an upgrade or Wiggling is not removed.
func TestTheSorcerersFingersAsTheyPassed(t *testing.T) {
	for _, ascended := range []bool{true, false} {
		c := newSorcTest(t, ascended, sfFlame, sfFrost, sfThunder)
		c.buy(cmSorc, cmSFlame)
		if got := c.has(); !reflect.DeepEqual(got, sorted(ssFlame, sfFrost, sfThunder)) || !c.store.taken[cmSFlame][sfFlame] {
			t.Errorf("ascended %v: Flame's upgrade: book %v, took %v", ascended, got, c.store.taken[cmSFlame])
		}
		c.remove(cmSFlame)
		if got := c.has(); !reflect.DeepEqual(got, []int{sfFlame, sfFrost, sfThunder}) {
			t.Errorf("ascended %v: Flame's upgrade removed: book %v", ascended, got)
		}
		delete(c.book.spells, sfFlame)
		if why := c.refused(cmBuy, cmSFlame); !strings.Contains(why, "You must know Fingers of Flame") {
			t.Errorf("ascended %v: Flame's upgrade with no Fingers of Flame: %q", ascended, why)
		}

		c = newSorcTest(t, ascended, sfFlame, sfFrost, sfThunder)
		c.buy(cmWig)
		c.remove(cmWig)
		if got := c.has(); !reflect.DeepEqual(got, []int{sfFlame, sfFrost, sfThunder}) {
			t.Errorf("ascended %v: Wiggling on the plain Fingers, removed: book %v", ascended, got)
		}

		c = newSorcTest(t, ascended, sfFlame, sfFrost, sfThunder)
		c.buy(cmSorc, cmSFlame, cmSFrost, cmSThunder)
		if why := c.refused(cmBuy, cmSizz); why == "" {
			t.Errorf("ascended %v: Sizzling bought with no Wiggling", ascended)
		}
		c = newSorcTest(t, ascended, sfFlame, sfFrost, sfThunder)
		c.buy(cmSorc, cmSFlame, cmSFrost, cmWig)
		if why := c.refused(cmBuy, cmSizz); why == "" {
			t.Errorf("ascended %v: Sizzling bought with two upgrades", ascended)
		}
		c = newSorcTest(t, ascended, sfFlame, sfFrost, sfThunder)
		c.buy(cmSorc, cmSFlame, cmSFrost, cmSThunder, cmWig, cmSizz)
		if why := c.refused(cmRemove, cmSFrost); why != "Remove Sorcerer's Sizzling Fingers before Sorcerer's Fingers of Frost." {
			t.Errorf("ascended %v: Frost's upgrade under Sizzling: %q", ascended, why)
		}
		if why := c.refused(cmRemove, cmWig); why != "Remove Sorcerer's Sizzling Fingers before Warlock's Wiggling Fingers." {
			t.Errorf("ascended %v: Wiggling under Sizzling: %q", ascended, why)
		}
		c.remove(cmSizz)
		if got := c.has(); !reflect.DeepEqual(got, []int{sWiggling}) {
			t.Errorf("ascended %v: Sizzling removed: book %v", ascended, got)
		}
		if !ascended {
			continue
		}
		c = newSorcTest(t, ascended, saFlame, sfFrost, sfThunder)
		c.buy(cmSorc, cmSFlame)
		c.remove(cmSFlame)
		if got := c.has(); !reflect.DeepEqual(got, []int{sfFrost, sfThunder, saFlame}) {
			t.Errorf("Flame's upgrade on an Ascended Flame, removed: book %v", got)
		}
		c = newSorcTest(t, ascended, sfFlame, saFrost, sfThunder)
		c.buy(cmWig)
		c.remove(cmWig)
		if got := c.has(); !reflect.DeepEqual(got, sorted(sfFlame, saFrost, sfThunder)) {
			t.Errorf("Wiggling on an Ascended Frost, removed: book %v", got)
		}
	}
}

// A rehabilitator's template (rehabtemplates.go templateUsed) on #874's rows. One that keeps Warlock's Wiggling
// Fingers and leaves out the upgrades it was bought on buys Wiggling again on the plain Fingers, so its removal later
// gives back no Sorcerer's Fingers; one that buys an upgrade and Wiggling at once never gives the Sorcerer's Fingers
// (Wiggling takes it) and keeps it as Wiggling's, so Wiggling's removal later gives it back. Until jib's board #875
// the first left Wiggling holding the Sorcerer's Fingers and the second gave Wiggling and a Sorcerer's Fingers side by
// side.
func TestATemplateLeavesNoSorcerersFingersBehind(t *testing.T) {
	use := func(c *sorcTest, ids ...int) {
		c.t.Helper()
		var ranks []entity.CMTemplateRank
		for _, id := range ids {
			ranks = append(ranks, entity.CMTemplateRank{ID: id, Cost: c.w.gw.CMRankByID(id).Cost})
		}
		pl, st, ok := c.w.gw.ApplyRespec(c.sess, [7]int{}, [7]int{}, ranks, c.h.cmKnowsOf(c.p))
		if !ok || len(pl.Skipped) != 0 {
			c.t.Fatalf("template %v: ok %v, skipped %v", ids, ok, pl.Skipped)
		}
		c.h.templateUsed(c.sess, c.p, pl, st)
	}
	for _, ascended := range []bool{true, false} {
		c := newSorcTest(t, ascended, sfFlame, sfFrost, sfThunder)
		c.buy(cmSorc, cmSFlame, cmSFrost, cmSThunder, cmWig)
		use(c, cmSorc, cmWig)
		if got := c.has(); !reflect.DeepEqual(got, []int{sWiggling}) {
			t.Errorf("ascended %v: Wiggling kept, the upgrades left out: book %v", ascended, got)
		}
		c.remove(cmWig)
		if got := c.has(); !reflect.DeepEqual(got, []int{sfFlame, sfFrost, sfThunder}) {
			t.Errorf("ascended %v: then Wiggling removed: book %v, want the plain Fingers", ascended, got)
		}

		c = newSorcTest(t, ascended, sfFlame, sfFrost, sfThunder)
		c.buy(cmSorc)
		use(c, cmSorc, cmSFlame, cmWig)
		if got := c.has(); !reflect.DeepEqual(got, []int{sWiggling}) {
			t.Errorf("ascended %v: Flame's upgrade and Wiggling at once: book %v, want Wiggling alone", ascended, got)
		}
		c.remove(cmWig)
		if got := c.has(); !reflect.DeepEqual(got, sorted(ssFlame, sfFrost, sfThunder)) {
			t.Errorf("ascended %v: then Wiggling removed: book %v, want Sorcerer's Flame, plain Frost and Thunder", ascended, got)
		}
		c.noFreeSorcerersFingers("Wiggling removed after a template")
		c.remove(cmSFlame)
		if got := c.has(); !reflect.DeepEqual(got, []int{sfFlame, sfFrost, sfThunder}) {
			t.Errorf("ascended %v: then Flame's upgrade removed: book %v", ascended, got)
		}
	}
}
