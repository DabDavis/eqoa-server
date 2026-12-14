package entity

import (
	"encoding/json"
	"testing"
	"time"
)

func TestIcetombOpeningKeepRestoresPointedBreath(t *testing.T) {
	r, in, b := icetombRaidRig(t, 2)
	w, f := r.w, in.icetomb
	w.addThreatLocked(b, r.ps[0].ServerID, 50)
	b.HP = icetombHP(b, 95)
	w.stepIcetombRaidKitLocked(in, b, r.now)
	at := r.now.Add(mythicBreathFirst)
	w.stepIcetombRaidKitLocked(in, b, at)
	hazards := w.keepIcetombRaidLocked(f, at).Hazards
	pause := 5 * time.Second

	w.icetombClearBreathLocked(in)
	w.resumeIcetombHazardsLocked(in, b, hazards, nil, pause)
	if !f.kit.beamSet || f.raid.breathTarget == 0 ||
		!f.kit.breathImpact.Equal(at.Add(pause+icetombFinalBreathWarn)) {
		t.Fatal("keep lost the opening breath's anchor or warning time")
	}

	w.icetombClearBreathLocked(in)
	hazards.PointedBreath = false
	w.resumeIcetombHazardsLocked(in, b, hazards, nil, pause)
	if f.kit.beamSet || f.raid.breathTarget != 0 || !f.kit.breathImpact.IsZero() ||
		!f.kit.nextBreath.Equal(at.Add(pause+icetombFinalBreathEvery)) {
		t.Fatal("an older opening checkpoint should resume on the next breath")
	}
}

func TestIcetombCompletionKeepPreservesActiveThreats(t *testing.T) {
	r, in, b := icetombRaidRig(t, 2)
	w, f := r.w, in.icetomb
	tank, target := r.ps[0], r.ps[1]
	tank.X, tank.Y, tank.Z = b.X, b.Y, b.Z+10
	target.X, target.Y, target.Z = b.X, b.Y, b.Z+18
	target.HP, target.MaxHP = 100000, 100000
	w.addThreatLocked(b, tank.ServerID, 50)
	f.started, f.raid.stage, f.kit.active = true, icetombFinal, true
	f.kit.nextBreath, f.kit.pulled = r.now, r.now.Add(-time.Minute)
	w.icetombFinalBreathLocked(in, b, r.now)
	w.icetombFinalBreathLocked(in, b, r.now.Add(2*time.Second))
	oldBeam := f.kit.beam
	if f.kit.beamHits != 1 {
		t.Fatal("fixture did not capture an in-progress breath after one hit")
	}
	f.raid.marks = []icetombMark{{tank.ServerID, tank.X, tank.Y, tank.Z}}
	f.kit.brandArmed, f.kit.brandImpact = true, r.now.Add(5*time.Second)
	pool := w.icetombRaidSpawnLocked(in, "Rime Pool", [3]float32{8990, 54, 4060}, 0, 1, 1, true)
	f.kit.pools = []mythicPool{{cold: true, npc: pool.ServerID, x: pool.X, y: pool.Y, z: pool.Z,
		until: r.now.Add(9 * time.Second), nextBurn: r.now.Add(3 * time.Second)}}
	captured := r.now.Add(2200 * time.Millisecond)
	encoded, err := json.Marshal(w.KeepDungeons(captured))
	if err != nil {
		t.Fatal(err)
	}
	var checkpoint KeptDungeons
	if err := json.Unmarshal(encoded, &checkpoint); err != nil {
		t.Fatal(err)
	}
	newRig := newDungeons(t, 2)
	newWorld := newRig.w
	newWorld.SetDungeons(true, 20, []DungeonDef{fullNamedKingRecipe(t)}, DungeonSettings{})
	newWorld.RestoreDungeons(&checkpoint)
	for _, p := range newRig.ps {
		delete(newWorld.Players, p.ServerID)
		p.ServerID += 1000
		p.World, p.Instance = 20, in.id
		newWorld.Players[p.ServerID] = p
	}
	pause := 7 * time.Second
	newWorld.DungeonsResumed(captured.Add(pause))
	resumed := newWorld.dungeons.insts[in.id].icetomb
	if king := newWorld.NPCs[resumed.boss]; king == nil || !king.icetombKing || king.chaseSpeed() != RunSpeed*speedBuff || king.runSpeed() != RunSpeed*speedBuff {
		t.Fatal("keep lost the King's movement traits")
	}
	if resumed.raid.stage != icetombFinal || !resumed.kit.beamSet || resumed.kit.beam != oldBeam ||
		resumed.kit.beamHits != 1 || resumed.raid.breathTarget == 0 ||
		!resumed.kit.pauseUntil.Equal(r.now.Add(pause+4*time.Second)) ||
		!resumed.kit.nextBreath.Equal(r.now.Add(pause+20*time.Second)) {
		t.Error("keep lost the breath's locked aim, hit count, outline anchor, or schedule")
	}
	if len(resumed.raid.marks) != 1 || resumed.raid.marks[0].id != newRig.ps[0].ServerID ||
		!resumed.kit.brandImpact.Equal(r.now.Add(pause+5*time.Second)) {
		t.Error("keep lost the rime mark, its rebound target, or the time to impact")
	}
	if len(resumed.kit.pools) != 1 || !resumed.kit.pools[0].cold || newWorld.NPCs[resumed.kit.pools[0].npc] == nil ||
		!resumed.kit.pools[0].nextBurn.Equal(r.now.Add(pause+3*time.Second)) {
		t.Error("keep lost the existing pool or its next damage time")
	}
}
