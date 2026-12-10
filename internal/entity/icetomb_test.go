package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/session"
)

func TestIcetombInstanceOpensOnlyItsActiveDoorAndCountsOnlyRelic(t *testing.T) {
	r := newDungeons(t, 2)
	w := r.w
	w.SetDungeons(true, 20, []DungeonDef{{Key: "icetomb", Name: "Icetomb", World: 20,
		Boxes: []DungeonBox{{8790, 4000, 9040, 4187}}, Entrance: HomeSpot{X: 8916, Y: 52.9, Z: 4124},
		Via: HeroicRaidTestBoardName, Icetomb: &IcetombEncounter{Boss: "Test Ice Boss", Chests: [2]string{"West Chest", "East Chest"},
			Relic: 999, PulsePercent: 20, PulseSeconds: 6}}}, DungeonSettings{})
	t.Cleanup(func() { SetInstancedWorld(20, false); dungeonWorlds[20].Store(false) })
	returned := make(chan int, 1)
	w.OnIcetombRelicReturn(func(_ *session.Session, _ uint32, item int) bool { returned <- item; return true })
	for _, n := range []*NPC{
		{ServerID: 810001, Name: "Test Ice Boss", World: 20, HP: 1000, MaxHP: 1000, Level: 60, SpawnX: 8916, SpawnY: 33.28, SpawnZ: 4115},
		{ServerID: 810002, Name: "West Chest", World: 20, HP: 1, MaxHP: 1, Level: 1, NPCType: 0x80, SpawnX: 8818.5, SpawnY: 62.9, SpawnZ: 4030.5},
		{ServerID: 810003, Name: "East Chest", World: 20, HP: 1, MaxHP: 1, Level: 1, NPCType: 0x80, SpawnX: 9014.5, SpawnY: 62.9, SpawnZ: 4030.5},
	} {
		n.X, n.Y, n.Z = n.SpawnX, n.SpawnY, n.SpawnZ
		w.putNPCLocked(n)
		w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
	}
	p := r.ps[0]
	in := w.dungeonOpenLocked(0, p, r.now)
	other := w.dungeonOpenLocked(0, r.ps[1], r.now)
	f := in.icetomb
	if f == nil || other.icetomb == nil || f.blockers[0] == 0 || f.blockers[1] == 0 {
		t.Fatal("an instance failed to open its encounter with both ice seals")
	}
	boss := w.NPCs[f.boss]
	boss.X -= 8
	p.World, p.Instance, p.X, p.Y, p.Z = 20, in.id, 8818.5, 62.9, 4030.5
	boss.HP -= w.npcTakesLocked(boss, 800, r.now)
	if boss.HP != 700 || boss.X != boss.SpawnX || f.blockers[0] != 0 || f.blockers[1] == 0 || other.icetomb.blockers[0] == 0 || !w.icetombHoldsLocked(boss, time.Now()) {
		t.Fatal("70 percent should cap HP and shatter the west seal in this instance alone")
	}
	otherPlayer := r.ps[1]
	otherPlayer.World, otherPlayer.Instance = 20, other.id
	before, otherBefore := p.HP, otherPlayer.HP
	w.stepIcetombLocked(in, f.pulseAt)
	if p.HP >= before || otherPlayer.HP != otherBefore {
		t.Fatal("the frost pulse should damage only players in the shielded boss's instance")
	}
	claim, _, handled := w.ClaimIcetombChest(r.ss[0], f.chests[0])
	if !handled || claim.Pattern != 999 || !w.FinishIcetombClaim(claim, 501) {
		t.Fatalf("the west chest did not give the configured relic: %+v", claim)
	}
	p.Class = classEnchanter
	p.Swing.Kind = GetSwing(p.Class, 60, [21]bool{14: true})
	if len(swingHits(p.Swing.Kind)) != 1 {
		t.Fatal("test player must have single-swing rounds")
	}
	p.Gear.WeaponItem, p.RoundHits = 502, 1
	if !w.icetombRelicHitLocked(p, boss) || f.cracks != 0 {
		t.Fatal("an ordinary weapon must do no shield damage")
	}
	p.Gear.WeaponItem = 501
	for i := 0; i < 4; i++ {
		if !w.icetombRelicHitLocked(p, boss) {
			t.Fatalf("relic swing %d was not handled as a shield hit", i+1)
		}
	}
	if f.walled || boss.HP != 700 || f.blockers[1] == 0 {
		t.Fatal("the first relic should release the 70 percent shield alone")
	}
	select {
	case id := <-returned:
		if id != 501 {
			t.Fatalf("returned item %d, want relic row 501", id)
		}
	case <-time.After(time.Second):
		t.Fatal("the sword was not returned after the shield broke")
	}
	boss.HP -= w.npcTakesLocked(boss, 800, r.now.Add(time.Second))
	if boss.HP != 350 || f.blockers[1] != 0 || !f.walled {
		t.Fatal("35 percent should raise a fresh shield and shatter the east seal")
	}
}
