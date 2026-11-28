package entity

import (
	"net"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
)

// A rank's minstats may name the stats a group of classes needs in place of
// everyone's (petition 2480: the Focus line opens at 100 WIS for the tanks and
// healers, 100 INT for the melee and casters). A warrior with 200 WIS and 50
// INT may buy Focus 1 and is shown WIS 100 needed; a wizard of the same stats
// may not, and is shown INT 100; a cleric with 100 INT and 50 WIS may not.
// The controls: a row with one group reads as before; a group without a mask
// adds to everyone's.
func TestCMClassMinStats(t *testing.T) {
	w := NewWorld()
	mgr := session.NewManager()
	w.SetCMCatalog([]database.CMRankRow{
		{ID: 231, Classes: 32767, Races: 2047, Mastery: "Focus", Rank: 1, Name: "Focus 1", Cost: 5, Level: 10,
			MinStats: "INT:100;WIS:100@909", Enabled: true},
	})
	port := 7400
	in := func(class, wis, intel int) *session.Session {
		port++
		id := uint32(port)
		p := &Player{ServerID: EntityID(id), CharServerID: id, Name: "P", Class: class, Level: 60, BaseWis: wis,
			BaseInt: intel, Mastery: Mastery{Points: 100}, CMs: map[int]int{}}
		s := mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 9), Port: port}, id, id, 1, 2, true)
		w.Players[p.ServerID] = p
		s.SetECSEntity(p)
		s.SetCharacterInWorld(true)
		return s
	}
	k := CMKnows{Quests: map[int]bool{}}
	for _, c := range []struct {
		name             string
		class, wis, intl int
		known            bool
		wantWis, wantInt int
	}{
		{"warrior", 0, 200, 50, true, 100, 0},
		{"wizard", 13, 200, 50, false, 0, 100},
		{"cleric", 9, 50, 100, false, 100, 0},
		{"rogue", 6, 50, 100, true, 0, 100},
	} {
		n, ok := w.CMNodeOf(in(c.class, c.wis, c.intl), 231, k)
		if !ok {
			t.Fatalf("%s: Focus 1 not offered", c.name)
		}
		if n.Known != c.known || n.MinStats[4] != c.wantWis || n.MinStats[5] != c.wantInt {
			t.Errorf("%s: known %v, WIS %d INT %d needed; want %v, %d, %d (%s)", c.name, n.Known, n.MinStats[4],
				n.MinStats[5], c.known, c.wantWis, c.wantInt, n.Text)
		}
	}
	for _, c := range []struct {
		in   string
		all  [7]int
		nGrp int
	}{
		{"STR:100,STA:150", [7]int{100, 150}, 0},
		{"STR:100;DEX:20", [7]int{100, 0, 0, 20}, 0},
		{"INT:100;WIS:100@909", [7]int{5: 100}, 1},
		{"", [7]int{}, 0},
	} {
		all, g := parseMinStats(c.in)
		if all != c.all || len(g) != c.nGrp {
			t.Errorf("%q: %v and %d groups, want %v and %d", c.in, all, len(g), c.all, c.nGrp)
		}
	}
}

// Heirloom petition 3561, the owner 2026-11-28: the Focus line opens for the
// tanks and healers by 100 WIS or 100 INT ("INT:100;WIS:100|INT:100@909"). A
// shadow knight with 50 WIS and 240 INT may buy Focus 1 and is shown INT 100;
// one with 150 WIS and 50 INT is shown WIS 100; one with 55 of each may not,
// is told both, and is shown the first written (WIS). The controls: a wizard
// still needs INT alone (200 WIS and 50 INT may not), the masteries' WIS
// counts and gear does not, and the either group parses with its order.
func TestCMEitherStatGroup(t *testing.T) {
	w := NewWorld()
	mgr := session.NewManager()
	w.SetCMCatalog([]database.CMRankRow{
		{ID: 231, Classes: 32767, Races: 2047, Mastery: "Focus", Rank: 1, Name: "Focus 1", Cost: 5, Level: 10,
			MinStats: "INT:100;WIS:100|INT:100@909", Enabled: true},
	})
	port := 7500
	in := func(class, wis, intel int, edit func(*Player)) *session.Session {
		port++
		id := uint32(port)
		p := &Player{ServerID: EntityID(id), CharServerID: id, Name: "P", Class: class, Level: 60, BaseWis: wis,
			BaseInt: intel, Mastery: Mastery{Points: 100}, CMs: map[int]int{}}
		if edit != nil {
			edit(p)
		}
		s := mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 9), Port: port}, id, id, 1, 2, true)
		w.Players[p.ServerID] = p
		s.SetECSEntity(p)
		s.SetCharacterInWorld(true)
		return s
	}
	k := CMKnows{Quests: map[int]bool{}}
	for _, c := range []struct {
		name             string
		class, wis, intl int
		edit             func(*Player)
		known            bool
		wantWis, wantInt int
		text             string
	}{
		{"shadow knight by INT", 3, 50, 240, nil, true, 0, 100, ""},
		{"shadow knight by WIS", 3, 150, 50, nil, true, 100, 0, ""},
		{"shadow knight short of both", 3, 55, 55, nil, false, 100, 0, "You need WIS 100 or INT 100 to buy Focus 1."},
		{"cleric by INT", 9, 50, 100, nil, true, 0, 100, ""},
		{"the control: a wizard by WIS", 13, 200, 50, nil, false, 0, 100, "Your INT must be at least 100"},
		{"the control: masteries' WIS counts", 0, 95, 50, func(p *Player) { p.CMEffects[4] = 5 }, true, 100, 0, ""},
		{"the control: gear's does not", 0, 95, 50, func(p *Player) { p.Wis = 200 }, false, 100, 0, "WIS 100 or INT 100"},
	} {
		n, ok := w.CMNodeOf(in(c.class, c.wis, c.intl, c.edit), 231, k)
		if !ok {
			t.Fatalf("%s: Focus 1 not offered", c.name)
		}
		if n.Known != c.known || n.MinStats[4] != c.wantWis || n.MinStats[5] != c.wantInt || !strings.Contains(n.Text, c.text) {
			t.Errorf("%s: known %v, WIS %d INT %d shown; want %v, %d, %d (%s)", c.name, n.Known, n.MinStats[4],
				n.MinStats[5], c.known, c.wantWis, c.wantInt, n.Text)
		}
	}
	all, g := parseMinStats("INT:100;WIS:100|INT:100@909")
	if all != [7]int{5: 100} || len(g) != 1 || !g[0].Any || g[0].Classes != 909 || g[0].Stats != [7]int{4: 100, 5: 100} ||
		len(g[0].Order) != 2 || g[0].Order[0] != 4 || g[0].Order[1] != 5 {
		t.Errorf("parsed %v and %+v", all, g)
	}
	if _, g := parseMinStats("INT:100;WIS:100@909"); len(g) != 1 || g[0].Any {
		t.Errorf("the control: a group of one stat is no either group: %+v", g)
	}
}
