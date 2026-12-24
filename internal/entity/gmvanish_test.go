package entity

import "testing"

// /gminvis takes a GM, and its pet, out of every other client's view and off
// every way to target it; its own client keeps both; creatures fighting it
// forget it. The control: Toggle Invis alone leaves it in view and targetable.
func TestAVanishedGMIsInNoOtherView(t *testing.T) {
	aw := newAssistWorld(t)
	w, gm := aw.w, aw.a
	aw.group() // a group's stand-in names a member the client does not see
	gm.HP, gm.MaxHP, aw.b.HP, aw.b.MaxHP = 100, 100, 100, 100
	pet := &NPC{ServerID: 2100, Name: "a pet", Level: 5, HP: 30, MaxHP: 30, Owner: gm.ServerID, X: 101, Z: 100}
	w.NPCs[pet.ServerID] = pet
	w.SpatialIndex.Insert(pet.ServerID, pet.X, pet.Z)
	for _, p := range []*Player{gm, aw.b} {
		w.SpatialIndex.Insert(p.ServerID, p.X, p.Z)
	}
	pass := func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.TickCount = VisibilityTickInterval
		w.visibilitySystem()
	}
	seen := func() (body, petBody uint32) {
		return w.objectIDForEntityLocked(aw.leader, gm.ServerID), w.objectIDForEntityLocked(aw.leader, pet.ServerID)
	}

	w.ToggleGMHidden(gm.ServerID)
	pass()
	id, petID := seen()
	if id == 0 || petID == 0 {
		t.Fatalf("Toggle Invis alone: body %d, pet %d, want both on a slot", id, petID)
	}
	if e, ok := w.FindEntityByObjectID(aw.leader, id); !ok || e != Entity(gm) {
		t.Fatal("Toggle Invis alone: no target")
	}
	if _, ok := w.TargetNear(aw.leader, "Asker"); !ok {
		t.Fatal("Toggle Invis alone: /target finds no one")
	}
	w.ToggleGMHidden(gm.ServerID)

	aw.orc.Threats = map[EntityID]int64{gm.ServerID: 50, aw.b.ServerID: 10}
	aw.orc.CurrentEnemy = gm.ServerID
	if on, ok := w.ToggleGMVanish(gm.ServerID); !on || !ok || !gm.Invisible() {
		t.Fatal("not vanished")
	}
	if _, hated := aw.orc.Threats[gm.ServerID]; hated || aw.orc.CurrentEnemy != aw.b.ServerID {
		t.Fatalf("the orc still fights %d, hates %v", aw.orc.CurrentEnemy, aw.orc.Threats)
	}
	// at once, before the view's next pass takes the slot back
	for _, x := range []uint32{id, petID, groupFarID(gm.ServerID)} {
		if e, ok := w.FindEntityByObjectID(aw.leader, x); ok {
			t.Fatalf("%#x still names %v", x, e.GetEntityID())
		}
	}
	pass()
	if a, b := seen(); a != 0 || b != 0 {
		t.Fatalf("vanished: body %d, pet %d still in view", a, b)
	}
	if _, ok := w.TargetNear(aw.leader, "Asker"); ok {
		t.Fatal("vanished: /target finds it")
	}
	if w.objectIDForEntityLocked(aw.asker, pet.ServerID) == 0 || w.objectIDForEntityLocked(aw.asker, aw.b.ServerID) == 0 {
		t.Fatal("the GM lost sight of its pet or the player")
	}
	if e, ok := w.FindEntityByObjectID(aw.asker, askerSelf); !ok || e != Entity(gm) {
		t.Fatal("the GM cannot target itself")
	}

	// a restart that keeps the players carries it
	k, back := w.keptGMModesLocked(gm), &Player{}
	w.restoreGMModesLocked(back, k)
	if !back.GMVanished || !back.GMHidden {
		t.Fatal("lost at a restart")
	}

	if on, _ := w.ToggleGMVanish(gm.ServerID); on || gm.Invisible() {
		t.Fatal("still invisible")
	}
	pass()
	if a, b := seen(); a == 0 || b == 0 {
		t.Fatal("not back in view")
	}

	// Toggle Invis ends it too, whole
	w.ToggleGMVanish(gm.ServerID)
	w.ToggleGMHidden(gm.ServerID)
	if gm.GMVanished || gm.GMHidden {
		t.Fatal("Toggle Invis left it half on")
	}
}
