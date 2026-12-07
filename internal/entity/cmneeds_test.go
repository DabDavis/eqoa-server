package entity

import (
	"net"
	"slices"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
)

// jibrish 2026-12-07, board jib #1251 item 35 (Live petition 5812, Beaker): Glimmering Reality 1 needs the six
// Illusions and its window listed them as abilities it takes out. A spell a rank needs is said "Needs: <spell>" on the
// Required Masteries page, never an ability line; one it also takes out is said once, as taken out.
func TestCMRequiredSpellIsANeedsLine(t *testing.T) {
	w := NewWorld()
	mgr := session.NewManager()
	w.SessionManager = mgr
	w.SetCMCatalog([]database.CMRankRow{{ID: 6651, Category: 1, Classes: 1 << 12, Races: 2047, Mastery: "Glimmering Reality",
		Rank: 1, Name: "Glimmering Reality 1", Cost: 10, Level: 1, Enabled: true,
		Adds: "Glamour: Human@1; Glamour: Elf@4", AddSpells: "496,503",
		Removes: "Illusion: Human@1", RemoveSpells: "700005",
		Requires: "Illusion: Human@1; Illusion: Elf@4", RequireSpells: "700005,700035"}})
	p := &Player{ServerID: 1, CharServerID: 1, Name: "P", Class: 12, Level: 60, Mastery: Mastery{Points: 100}, CMs: map[int]int{}}
	s := mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 9), Port: 7401}, 1, 1, 1, 2, true)
	w.Players[p.ServerID] = p
	s.SetECSEntity(p)
	s.SetCharacterInWorld(true)
	n, ok := w.CMNodeOf(s, 6651, CMKnows{})
	if !ok {
		t.Fatal("not offered")
	}
	var adds, takes []string
	for _, a := range n.Abilities {
		if a.Add {
			adds = append(adds, a.Text)
		} else {
			takes = append(takes, a.Text)
		}
	}
	if !slices.Equal(takes, []string{"Illusion: Human"}) || len(adds) != 2 {
		t.Errorf("ability lines: adds %v, takes %v: want two Glamours added, Illusion: Human alone taken", adds, takes)
	}
	if !slices.Contains(n.Masteries, "Needs: Illusion: Elf") || slices.Contains(n.Masteries, "Needs: Illusion: Human") {
		t.Errorf("Required Masteries %q: want Needs: Illusion: Elf alone", n.Masteries)
	}
}
