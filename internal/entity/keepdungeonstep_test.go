package entity

import (
	"encoding/json"
	"testing"
	"time"
)

func roundTripKeptDungeons(t *testing.T, w *World, now time.Time) *KeptDungeons {
	t.Helper()
	data, err := json.Marshal(w.KeepDungeons(now))
	if err != nil {
		t.Fatal(err)
	}
	var k KeptDungeons
	if err := json.Unmarshal(data, &k); err != nil {
		t.Fatal(err)
	}
	return &k
}

func rejoinKeptDungeon(t *testing.T, w *World, p, before *Player) {
	t.Helper()
	inst, ok := w.DungeonResumeIn(p.CharServerID, int(before.World))
	if !ok || inst != before.Instance {
		t.Fatalf("character %d restored to instance %d, want %d", p.CharServerID, inst, before.Instance)
	}
	delete(w.Players, p.ServerID)
	w.SpatialIndex.Remove(p.ServerID, p.X, p.Z)
	p.ServerID = w.allocFreeIDLocked()
	p.Instance, p.World, p.X, p.Y, p.Z = inst, before.World, before.X, before.Y, before.Z
	w.Players[p.ServerID] = p
	w.SpatialIndex.Insert(p.ServerID, p.X, p.Z)
}

// A heroic raid's boss is a trigger's spawn in the party's instance, on the step's place, not its row's spawn, and
// hostile by the step. Through a restart that keeps the sessions mid-fight (Heirloom petition 3774) it comes back
// under its id in its instance, on its own spawn, at its hit points, still pursuing the party with its original hate.
func TestADungeonBossAStepPlacedGoesThroughAKeepRestartMidFight(t *testing.T) {
	r := newDungeons(t, 1)
	a := r.ps[0]
	if _, ok := r.w.DungeonEnter(r.ss[0], "guk", r.now); !ok {
		t.Fatal("alone may open")
	}
	r.land()
	inst := a.InstanceKey()
	if inst == 0 {
		t.Fatal("in no instance")
	}
	r.w.mu.Lock()
	r.w.NPCs[920003].NPCType = 0x80 // its row stands friendly; the step makes it hostile
	r.w.mu.Unlock()

	// the step's spawn of the boss, 100 off its row's spawn (990, 950)
	const sx, sy, sz, sf = 1050, 50, 1050, 1.25
	id, name, ok := r.w.SpawnEventNPCFacingIn("#920003", 14, inst, 1000, sy, 1000, sx, sz, sf, true)
	if !ok || name != "Lord Hoptor" {
		t.Fatalf("no boss spawned: %v %q", ok, name)
	}
	// mid-fight: hurt, pulled a few steps off its spawn after the player
	r.w.mu.Lock()
	boss := r.w.NPCs[id]
	if boss == nil || boss.Instance != inst || boss.EventAggro != true || boss.NPCType&0x80 != 0 {
		r.w.mu.Unlock()
		t.Fatalf("the step's boss: %+v", boss)
	}
	r.w.SpatialIndex.Update(boss.ServerID, boss.X, boss.Z, 1046, 1044)
	boss.X, boss.Z, boss.Facing = 1046, 1044, 2.0
	boss.HP = 12345
	boss.CurrentEnemy = a.ServerID
	boss.Threats = map[EntityID]int64{a.ServerID: 5000}
	boss.damageBy = map[EntityID]int64{a.ServerID: 4000}
	boss.LastCombat = r.now.Add(-time.Second)
	boss.chase = chaseState{on: true, fromX: sx, fromY: sy, fromZ: sz}
	maxHP := boss.MaxHP
	r.w.mu.Unlock()

	// the restart's file, written and read back
	k := roundTripKeptDungeons(t, r.w, r.now)
	if len(k.Insts) != 1 {
		t.Fatalf("written: %+v", k)
	}
	found := false
	for _, n := range k.Insts[0].NPCs {
		if n.ID == uint32(id) {
			found = n.Own != nil && n.Own.Event && n.HP == 12345
		}
	}
	if !found {
		t.Fatalf("the boss not written as the step made it: %+v", k.Insts[0])
	}

	// the new process: the rows, the dungeons, then the instances
	r2 := newDungeons(t, 1)
	r2.w.mu.Lock()
	r2.w.NPCs[920003].NPCType = 0x80
	r2.w.mu.Unlock()
	ids, res := r2.w.RestoreDungeons(k)
	if res.Insts != 1 || res.NPCsLost != 0 || res.Alive != 4 {
		t.Fatalf("restored %+v", res)
	}
	if ids[id] != id {
		t.Fatalf("the boss made again as %d, not under its id %d", ids[id], id)
	}
	rejoinKeptDungeon(t, r2.w, r2.ps[0], a)
	resumed := r.now.Add(30 * time.Second)
	r2.w.DungeonsResumed(resumed)
	r2.w.mu.RLock()
	defer r2.w.mu.RUnlock()
	c := r2.w.NPCs[id]
	switch {
	case c == nil || c.Dead || c.Instance != inst || c.Name != "Lord Hoptor":
		t.Fatalf("the boss after: %+v", c)
	case c.SpawnX != sx || c.SpawnZ != sz || c.SpawnFacing != sf || c.World != 14:
		t.Fatalf("its spawn (%.0f, %.0f) facing %.2f world %d, want the step's (%d, %d) facing %.2f", c.SpawnX, c.SpawnZ,
			c.SpawnFacing, c.World, sx, sz, sf)
	case c.X != 1046 || c.Z != 1044:
		t.Fatalf("it stands at (%.1f, %.1f), want where it stood (1046, 1044)", c.X, c.Z)
	case c.HP != 12345 || c.MaxHP != maxHP:
		t.Fatalf("its hit points %d/%d, want 12345/%d", c.HP, c.MaxHP, maxHP)
	case !c.EventAggro || c.NPCType&0x80 != 0:
		t.Fatalf("not hostile as the step made it: EventAggro %v, type %#x", c.EventAggro, c.NPCType)
	case c.keptMoved:
		t.Fatal("its clients are made to let go of it, as of a row moved")
	case c.chase.returning || !c.chase.on || c.chase.fromX != sx || c.chase.fromZ != sz:
		t.Fatalf("chase resumed from a different origin: %+v", c.chase)
	case c.CurrentEnemy != r2.ps[0].ServerID || c.Threats[c.CurrentEnemy] != 5000 || c.damageBy[c.CurrentEnemy] != 4000:
		t.Fatalf("enemy %d, threats %v, damage %v", c.CurrentEnemy, c.Threats, c.damageBy)
	case !c.LastCombat.Equal(resumed.Add(-time.Second)):
		t.Fatalf("last combat clock ran during the hold: %v", c.LastCombat)
	case !c.stepPlaced:
		t.Fatal("not marked placed by a step, for the next restart")
	}
	var inIt bool
	for _, n := range r2.w.dungeons.insts[inst].npcs {
		inIt = inIt || n == id
	}
	if !inIt {
		t.Fatal("not among its instance's creatures")
	}
	// the opening's own copies are as their rows make them, on their rows' spawns
	for _, n := range r2.w.NPCs {
		if n.Temporary && n.Instance == inst && n.ServerID != id && (n.stepPlaced || n.SpawnX != r2.w.NPCs[n.CopyOf].SpawnX) {
			t.Fatalf("an opening's copy made again as a step's: %+v", n)
		}
	}
}
