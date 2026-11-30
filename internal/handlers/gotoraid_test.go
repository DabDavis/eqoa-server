package handlers

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/entity"
)

// #gotoplayer to a raider of a full Heroic Raid (entity/dungeonvisit.go): a GM goes in as a visitor and is told so; a
// sub GM, who has the command too, is told it is full and is not moved, though its Player still says GM (its account's
// level is read now); a player has no such command.
func TestGotoPlayerIntoAFullRaidIsAGMsAlone(t *testing.T) {
	c := newChatWorld(t)
	c.h.SetAccessLevels(subs{levels{1: 1, 2: 0, 3: 0, 4: 0}, map[int]bool{2: true}})
	c.gw.SetDungeons(true, 14, []entity.DungeonDef{{Key: "fullraid", Name: "Full Raid", World: 18, Via: entity.HeroicRaidBoardName,
		Boxes:    []entity.DungeonBox{{X0: 900, Z0: 900, X1: 1100, Z1: 1100}},
		Entrance: entity.HomeSpot{X: 1000, Y: 50, Z: 1000}}}, entity.DungeonSettings{})
	t.Cleanup(func() {
		c.gw.SetDungeons(false, 14, nil, entity.DungeonSettings{})
		entity.SetInstancedWorld(18, false)
	})
	gs, gp := c.join(1, "Gm", 25000, 15000, 0)
	ss, sp := c.join(2, "Sub", 25000, 15000, 0)
	ps, pp := c.join(3, "Player", 25000, 15000, 0)
	rs, rp := c.join(4, "Raider", 25000, 15000, 0)
	for i, s := range []interface {
		SetAccountID(int)
		SetServerWorlds([]uint8)
	}{gs, ss, ps, rs} {
		s.SetAccountID(i + 1)
		s.SetServerWorlds([]uint8{18})
	}
	c.gw.SetPlayerGM(gs, true)
	c.gw.SetPlayerGM(ss, true) // once a GM, now a sub GM, not logged in again since
	if why, ok := c.gw.DungeonEnterVia(rs, "fullraid", entity.HeroicRaidBoardName, time.Now()); !ok {
		t.Fatal(why)
	}
	rp.World, rp.X, rp.Y, rp.Z = 18, 1000, 50, 1000
	for i := 0; i < 9; i++ { // the other nine
		id := entity.EntityID(700000 + i)
		c.gw.Players[id] = &entity.Player{ServerID: id, CharServerID: uint32(id), Name: "Filler", World: 18,
			Instance: rp.Instance, X: 1000, Z: 1000, HP: 1, MaxHP: 1}
	}

	ss.Queue().GetPending()
	c.say(ss, "/gotoplayer Raider")
	if _, _, _, moved := teleported(ss); moved || sp.World != 0 || sp.Instance != 0 {
		t.Fatalf("the sub GM: moved %v, world %d instance %d", moved, sp.World, sp.Instance)
	}
	if got := texts(heard(t, ss)); len(got) != 1 || !strings.Contains(got[0], "Full Raid already has 10 players") {
		t.Fatalf("the sub GM heard %q", got)
	}
	ps.Queue().GetPending()
	c.say(ps, "/gotoplayer Raider")
	if _, _, _, moved := teleported(ps); moved || pp.World != 0 || pp.Instance != 0 {
		t.Fatalf("the player: moved %v, world %d instance %d", moved, pp.World, pp.Instance)
	}
	gs.Queue().GetPending()
	c.say(gs, "#gotoplayer Raider")
	if x, z, w, moved := teleported(gs); !moved || x != 1000 || z != 1000 || w != 18 || gp.Instance != rp.Instance {
		t.Fatalf("the GM: moved %v to (%v, %v) world %d instance %d, want the raider's %d", moved, x, z, w, gp.Instance, rp.Instance)
	}
	if got := texts(heard(t, gs)); !slices.ContainsFunc(got, func(l string) bool { return strings.Contains(l, "You are visiting Full Raid") }) {
		t.Fatalf("the GM heard %q", got)
	}
}
