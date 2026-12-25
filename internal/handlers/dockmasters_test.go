package handlers

import (
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"strings"
	"testing"
)

// The boats (petition 1034): every dockmaster's trip lands in front of the
// dockmaster of the harbour it names, who has trips of his own, so no boat
// strands a player; Freeport's two dockmasters offer the harbours EQOA-Data's
// map gives them (Yarnning's Arcadin for the good, his Stone of Morathals for the
// evil: work board 2434), and a boat back to Freeport lands on the one
// whose boats go that way (an Odus harbour's on Yarnning, the others' on
// Endol). The control: a dockmaster the map gives no boat stays one with
// nothing to say.
func TestTheBoatsLandOnDockmastersWithBoats(t *testing.T) {
	harbour := map[string]string{
		"Dockmaster Yarnning": "Freeport", "Dockmaster Endol": "Freeport", "Dockmaster D'Eleth": "Hazinak",
		"Dockmaster Thinda": "Highbourne", "Dockmaster Killeron": "Arcadin", "Dockmaster Bibbin": "Stone of Morathals",
		"Dockmaster Geben": "Bogman Village", "Dockmaster Resset": "Arcadin",
	}
	odus := map[string]bool{"Arcadin": true, "Stone of Morathals": true}
	for from := range harbour {
		if !IsWaysender(from) {
			t.Errorf("%s has no boats", from)
		}
		for _, r := range wayRoutes[from] {
			if harbour[r.Arrive] != r.To {
				t.Errorf("%s's boat to %s lands on %s, the dockmaster of %q", from, r.To, r.Arrive, harbour[r.Arrive])
			}
			if len(wayRoutes[r.Arrive]) == 0 {
				t.Errorf("%s's boat to %s lands on %s, who has no boats", from, r.To, r.Arrive)
			}
			if r.To == "Freeport" && (r.Arrive == "Dockmaster Yarnning") != odus[harbour[from]] {
				t.Errorf("%s's boat to Freeport lands on %s", from, r.Arrive)
			}
		}
	}
	var fp []string
	for _, d := range []string{"Dockmaster Yarnning", "Dockmaster Endol"} {
		for _, r := range wayRoutes[d] {
			fp = append(fp, r.To)
		}
	}
	if got := strings.Join(fp, ", "); got != "Arcadin, Stone of Morathals, Hazinak, Highbourne, Bogman Village" {
		t.Errorf("Freeport's boats: %s", got)
	}
	if IsWaysender("Dockmaster Twallny") || IsWaysender("dock master") {
		t.Error("the control: a dockmaster the map gives no boat has trips")
	}
}

// Yarnning's one trip goes by the player's side (work board 2434): the good to
// Arcadin, the evil to the Stone of Morathals, each offered that alone, by the
// standings it has now; where Neriak and Fayspires stand even, a shadow knight
// or a necromancer is evil.
func TestYarnningSailsByAlignment(t *testing.T) {
	tw := wayWorld(t)
	tw.w.SetFactionStarts([]database.FactionStartRow{{Race: 2, Class: -1, HumType: -1, Faction: "Citizens of Neriak", Standing: 151}})
	tw.w.NPCs[9002] = &entity.NPC{ServerID: 9002, Name: "Dockmaster Bibbin", World: 2, SpawnX: 2100, SpawnY: 30, SpawnZ: 6100}
	for _, c := range []struct {
		neriak, fayspires, class int
		want                     string
	}{
		{-2000, 1, 0, "Arcadin"}, {151, -2000, 0, "Stone of Morathals"}, {-99, 1, 9, "Arcadin"},
		{1, 1, 11, "Stone of Morathals"}, {1, 1, 3, "Stone of Morathals"}, {1, 1, 0, "Arcadin"},
	} {
		tw.p.Class = c.class
		tw.p.Factions = map[string]int{"Citizens of Neriak": c.neriak, "Citizens of Fayspires": c.fayspires}
		if d, _, _ := wayDests(tw.w, tw.s, "Dockmaster Yarnning", tw.p); len(d) != 1 || d[0].Name != c.want {
			t.Errorf("Neriak %d, Fayspires %d, class %d: offered %+v, want %s alone", c.neriak, c.fayspires, c.class, d, c.want)
		}
	}
	// the control: a trip for everyone is everyone's
	tw.w.NPCs[9003] = &entity.NPC{ServerID: 9003, Name: "Dockmaster Geben", World: 0, SpawnX: 2100, SpawnY: 30, SpawnZ: 6100}
	for _, n := range []int{-2000, 2000} {
		tw.p.Factions = map[string]int{"Citizens of Neriak": n, "Citizens of Fayspires": 0}
		if d, _, _ := wayDests(tw.w, tw.s, "Dockmaster Bibbin", tw.p); len(d) != 1 {
			t.Errorf("Bibbin at Neriak %d: %+v", n, d)
		}
	}
}
