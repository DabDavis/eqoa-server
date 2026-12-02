package entity

import (
	"slices"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

func testGhost(id uint32, x float32) Ghost {
	return Ghost{ID: id, Rec: database.NPCRecord{ID: 5, NPCName: "[Ghost] wolf", XCoord: x, ZCoord: 1000, ModelID: 1234,
		Size: 1, NPCLevel: 12, PrimaryWeapon: 77, Race: "0"}, Line: "Suggested by Tess", Owner: 7}
}

// A ghost is shown to the accounts that see it alone, in its world, out of an
// instance and within the view: selectable, never a fight's, nothing of it in
// the world, and no request that names it finds anything. The controls: a
// real wolf beside it is engaged by the same press, and takes the same spell.
func TestAGhostIsSeenAndTargetedAndNothingElse(t *testing.T) {
	w, sess := slotsFixture(t, 0)
	p := w.sessionPlayerLocked(sess)
	p.AccountID, p.HP, p.MaxHP, p.Level = 2, 100, 100, 12 // alive, or no press is a fight
	p.SubGM = true                                        // a tester's
	w.SetGhostView(2, true)                               // its /review switch on: shown every ghost
	wolf := &NPC{ServerID: 163625, Name: "wolf", X: 1002, Z: 1000, ModelID: 1234, Size: 1, Level: 12, HP: 10, MaxHP: 10}
	w.NPCs[wolf.ServerID] = wolf
	w.SpatialIndex.Insert(wolf.ServerID, wolf.X, wolf.Z)
	w.SetGhosts([]Ghost{testGhost(16, 1001)})
	id := ghostIDBase + 16
	vs := GetOrCreateVisibility(sess)
	objectOf := func(id EntityID) uint32 {
		visible(w, sess)
		if i := slices.Index(vs.ChannelEntity, id); i >= 0 {
			return vs.ChannelObjectID[i]
		}
		return 0
	}
	object := objectOf(id)
	if object == 0 {
		t.Fatal("the ghost is not in view")
	}
	buf := w.serializeEntityForChannel(sess, id, object)
	if buf[26] != 1 || buf[143] != 0 || buf[145]|buf[146] == 0 || buf[154] != 0 || string(buf[116:128]) != "[Ghost] wolf" || buf[140] != 12 {
		t.Errorf("its channel: selectable %d, fight %d, type %x, hidden %d, name %q, level %d", buf[26], buf[143],
			buf[145:147], buf[154], buf[116:140], buf[140])
	}
	if gid, level, line, ok := w.GhostTarget(sess, object); !ok || gid != 16 || level != 12 || line != "Suggested by Tess" {
		t.Errorf("its target: %d %d %q %v", gid, level, line, ok)
	}

	// nothing of it is in the world, and nothing that names it finds it
	if len(w.NPCs) != 1 || slices.Contains(w.SpatialIndex.QueryRadius(1000, 1000, 50), id) {
		t.Error("the ghost is in the world")
	}
	now := time.Now()
	swing := Swing{Delay: time.Second, Reach: 10}
	if _, ok := w.FindEntityByObjectID(sess, object); ok {
		t.Error("the ghost is found by its object id")
	}
	if w.EngageAttack(sess, object, swing, now) || p.AutoAttack {
		t.Error("the ghost is engaged")
	}
	if _, ok := w.KillNPCByObjectID(sess, object); ok {
		t.Error("the ghost is killed")
	}
	spell := &CastSpell{Scope: 1, Range: 50, Def: SpellDef{Harmful: true}}
	if ids, why := w.castTargetsLocked(sess, p, spell, object); len(ids) != 0 || why != castNoTarget {
		t.Errorf("a spell on the ghost: %v %q", ids, why)
	}
	if ids, why := w.castTargetsLocked(sess, p, spell, objectOf(wolf.ServerID)); len(ids) != 1 || ids[0] != wolf.ServerID {
		t.Errorf("the control: a spell on the real wolf: %v %q", ids, why)
	}
	if !w.EngageAttack(sess, objectOf(wolf.ServerID), swing, now) {
		t.Error("the control: the real wolf is not engaged")
	}

	// out of view: another account, world or instance, or too far
	for _, c := range []struct {
		what string
		set  func()
		undo func()
	}{
		{"a player (no tester or GM)", func() { p.SubGM = false }, func() { p.SubGM = true }},
		{"its switch off", func() { w.SetGhostView(2, false) }, func() { w.SetGhostView(2, true) }},
		{"another world", func() { p.World = 5 }, func() { p.World = 0 }},
		{"an instance", func() { p.Instance = 9 }, func() { p.Instance = 0 }},
		{"far away", func() { p.X = 9000 }, func() { p.X = 1000 }},
	} {
		c.set()
		if objectOf(id) != 0 {
			t.Errorf("%s sees the ghost", c.what)
		}
		c.undo()
		if object = objectOf(id); object == 0 {
			t.Errorf("after %s: the ghost is not back", c.what)
		}
	}
	p.SubGM, p.GM = false, true // a GM's, no tester's
	if object = objectOf(id); object == 0 {
		t.Error("a GM does not see the ghost")
	}
	p.GM = false
	if _, _, _, ok := w.GhostTarget(sess, object); ok {
		t.Error("a player, no tester or GM, targets the ghost it was shown")
	}
	p.SubGM = true
	w.SetGhostView(2, false) // off, a tester's own ghost still shows
	if objectOf(id) != 0 {
		t.Error("another tester's ghost shows with the switch off")
	}
	own := testGhost(16, 1001)
	own.Owner = 2
	w.SetGhosts([]Ghost{own})
	if objectOf(id) == 0 {
		t.Error("its own ghost does not show to its tester")
	}
	w.SetGhosts(nil)
	if objectOf(id) != 0 {
		t.Error("a ghost taken away is in view")
	}
}

// A mark shows its name alone, holding still with nothing held. A ghost set
// again as it was keeps its body. At a keep restart its slot is let go of, so
// its client drops it.
func TestAGhostsMarkBodyAndRestart(t *testing.T) {
	w, sess := slotsFixture(t, 0)
	w.sessionPlayerLocked(sess).SubGM = true
	w.SetGhostView(0, true)
	g := testGhost(16, 1001)
	w.SetGhosts([]Ghost{g})
	body := w.ghosts[ghostIDBase+16].npc
	w.SetGhosts([]Ghost{g, testGhost(32, 1003)})
	if w.ghosts[ghostIDBase+16].npc != body {
		t.Error("a ghost set again has another body")
	}
	g.Mark = true
	w.SetGhosts([]Ghost{g})
	visible(w, sess)
	buf := w.serializeEntityForChannel(sess, ghostIDBase+16, 100001)
	if buf[26] != 1 || buf[154] != 1 || buf[58] != plateLoco || buf[67]|buf[68] != 0 {
		t.Errorf("a mark: selectable %d, hidden %d, locomotion %d, held %v", buf[26], buf[154], buf[58], buf[67:71])
	}
	k := w.KeepView(sess)
	if k.Slots[0].Kind != "ghost" {
		t.Fatalf("kept slot %+v", k.Slots[0])
	}
	if kept, gone := w.RestoreView(sess, k); kept != 0 || gone != 1 {
		t.Errorf("restored %d, let go of %d; want 0, 1", kept, gone)
	}
}
