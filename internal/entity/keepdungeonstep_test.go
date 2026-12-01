package entity

import (
	"encoding/json"
	"testing"
)

// A heroic raid's boss is a trigger's spawn in the party's instance, on the step's place, not its row's spawn, and
// hostile by the step. Through a restart that keeps the sessions mid-fight (Heirloom petition 3774) it comes back
// under its id in its instance, on its own spawn, at its hit points, hostile as the step made it, running back to
// where the fight began from where it stood: not on its row's spawn far off in the dungeon with its row's flags, its
// clients made to let go of it.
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
	boss.chase = chaseState{on: true, fromX: sx, fromY: sy, fromZ: sz}
	maxHP := boss.MaxHP
	r.w.mu.Unlock()

	// the restart's file, written and read back
	b, err := json.Marshal(r.w.KeepDungeons(r.now))
	if err != nil {
		t.Fatal(err)
	}
	var k KeptDungeons
	if err := json.Unmarshal(b, &k); err != nil {
		t.Fatal(err)
	}
	if len(k.Insts) != 1 {
		t.Fatalf("written: %s", b)
	}
	found := false
	for _, n := range k.Insts[0].NPCs {
		if n.ID == uint32(id) {
			found = n.Own != nil && n.Own.Event && n.HP == 12345
		}
	}
	if !found {
		t.Fatalf("the boss not written as the step made it: %s", b)
	}

	// the new process: the rows, the dungeons, then the instances
	r2 := newDungeons(t, 1)
	r2.w.mu.Lock()
	r2.w.NPCs[920003].NPCType = 0x80
	r2.w.mu.Unlock()
	ids, res := r2.w.RestoreDungeons(&k)
	if res.Insts != 1 || res.NPCsLost != 0 || res.Alive != 4 {
		t.Fatalf("restored %+v", res)
	}
	if ids[id] != id {
		t.Fatalf("the boss made again as %d, not under its id %d", ids[id], id)
	}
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
	case !c.chase.returning:
		t.Fatal("not running back to where its fight began")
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
