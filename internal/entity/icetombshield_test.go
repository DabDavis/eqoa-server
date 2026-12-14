package entity

import (
	"testing"
	"time"
)

func TestIcetombFirstShieldRunsHomeAndThaws(t *testing.T) {
	r := newDungeons(t, 2)
	w := r.w
	d := namedKingShieldRecipe(t)
	if d.Icetomb.FirstShieldSeconds != 10 || d.Icetomb.IceBlockModel != 0x4F53E720 || d.Icetomb.IceBlockScale != 2 ||
		d.Icetomb.Kit.Brand || d.Icetomb.Kit.Heat {
		t.Fatal("the preview should have Frost Breath and one timed shield with the Icetomb ice model")
	}
	w.SetDungeons(true, 20, []DungeonDef{d}, DungeonSettings{})
	t.Cleanup(func() { SetInstancedWorld(20, false); dungeonWorlds[20].Store(false) })
	for _, sess := range r.ss {
		sess.SetServerWorlds([]uint8{20})
		if why, ok := w.DungeonEnterVia(sess, d.Key, d.Via, r.now); !ok {
			t.Fatal(why)
		}
	}
	r.land()
	p, pOther := r.ps[0], r.ps[1]
	in, other := w.dungeons.insts[p.Instance], w.dungeons.insts[pOther.Instance]
	f := in.icetomb
	king, otherKing := w.NPCs[f.boss], w.NPCs[other.icetomb.boss]
	king.Z += 18
	w.SpatialIndex.Update(king.ServerID, king.X, king.SpawnZ, king.X, king.Z)
	w.addThreatLocked(king, p.ServerID, 15)
	w.stepIcetombLocked(in, r.now)
	if !f.kit.active || w.templateProcVisualLocked(king) != d.Icetomb.Kit.MeleeProcFX || w.templateProcVisualLocked(&NPC{}) != templateSpecialFX {
		t.Fatal("engagement should start the breath clock and use the King's scoped cold proc visual")
	}
	r.kitStep(in, mythicBreathFirst+time.Second)
	if f.kit.breathImpact.IsZero() {
		t.Fatal("expected a breath warning to be in progress before the threshold hit")
	}
	king.HP -= w.npcTakesLocked(king, king.MaxHP, r.now)
	if king.HP != king.MaxHP*70/100 || king.Z == king.SpawnZ || f.iceBlock != 0 || !f.walled ||
		w.npcTakesLocked(king, 1, r.now) != 0 || !w.icetombRelicHitLocked(p, king) {
		t.Fatal("a lethal hit should stop at 70%, with immunity during the run and the ice block still absent")
	}
	startZ := king.Z
	r.kitStep(in, 250*time.Millisecond)
	if absf(startZ-king.Z-RunSpeed*speedBuff*.25) > .001 || king.Z <= king.SpawnZ || king.Loco != LocoRun || !f.kit.breathImpact.IsZero() {
		t.Fatal("the King should run toward the throne while cancelling his breath")
	}
	r.kitStep(in, 4*time.Second)
	block := w.NPCs[f.iceBlock]
	if block == nil || block.X != king.SpawnX || block.Y != king.SpawnY || block.Z != king.SpawnZ ||
		uint32(block.ModelID) != d.Icetomb.IceBlockModel || block.Size != d.Icetomb.IceBlockScale || block.Instance != in.id ||
		!block.NoSelect || dungeonKillable(block) ||
		king.Z != king.SpawnZ || king.CurrentEnemy != p.ServerID || king.Threats[p.ServerID] != 15 ||
		w.npcTakesLocked(king, 1, r.now) != 0 || other.icetomb.iceBlock != 0 || w.npcTakesLocked(otherKing, 1, r.now) != 1 {
		t.Fatal("only the returning King should be encased at spawn, keeping immunity and the same threat")
	}

	kept := w.KeepDungeons(r.now)
	resumed := newDungeons(t, 0).w
	resumed.SetDungeons(true, 20, []DungeonDef{d}, DungeonSettings{})
	resumed.RestoreDungeons(kept)
	resumed.DungeonsResumed(r.now.Add(time.Second))
	resumedShield := resumed.dungeons.insts[in.id].icetomb
	if !resumedShield.walled || !resumedShield.thawAt.Equal(f.thawAt.Add(time.Second)) || resumed.NPCs[resumedShield.iceBlock] == nil {
		t.Fatal("a keep restart should reinstate the ice graphic and preserve the remaining immune time")
	}

	r.kitStep(in, f.thawAt.Sub(r.now))
	if f.walled || w.NPCs[block.ServerID] != nil || w.npcTakesLocked(king, king.HP, r.now) != king.HP {
		t.Fatal("thaw should remove the graphic and expose the King without rearming at 35%")
	}
	p.HP = 0
	w.stepIcetombLocked(in, r.now)
	if king.HP != king.MaxHP || f.started || f.iceBlock != 0 || f.homeBy != (time.Time{}) || f.thawAt != (time.Time{}) ||
		w.npcTakesLocked(king, king.MaxHP, r.now) != king.MaxHP-king.MaxHP*70/100 {
		t.Fatal("a wipe should restore health and rearm the 70% threshold")
	}
	// A closing instance must remove its temporary graphic even before thaw.
	w.stepIcetombFirstShieldLocked(in, king, r.now)
	closeBlock := f.iceBlock
	if closeBlock == 0 {
		t.Fatal("the King was already home and should be encased immediately")
	}
	w.dungeonCloseLocked(in, "test", r.now)
	if w.NPCs[closeBlock] != nil || w.NPCs[otherKing.ServerID] == nil {
		t.Fatal("closing one copy should remove only its own shield and actors")
	}
}
