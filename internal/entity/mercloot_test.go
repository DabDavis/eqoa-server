package entity

import (
	"testing"
	"time"
)

// mercloot.go: the corpses a merc may be sent to, its walk to one, and its
// giving up.

// deadAt kills the creature at d, its corpse lying (the corpse set's).
func (r *mercRig) deadAt(n *NPC, d time.Duration) {
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	n.Dead, n.DeathTime, n.HP = true, r.at(d), 0
	r.w.sets.corpse.add(n)
}

func TestAMercWalksToACorpseItsOwnerMayLoot(t *testing.T) {
	r := newMercRig(t)
	// no merc out: no corpse is a merc's
	near := r.creature("beetle", 10, 20)
	r.deadAt(near, 0)
	if got := r.w.MercLootCandidates(r.sess, MercLootReach, 6, r.at(time.Second)); len(got) != 0 {
		t.Fatalf("no merc out, yet corpses %v", got)
	}
	ms := r.hire(r.kit(0, 0, 0), MercAssist)
	far := r.creature("far beetle", 10, 80) // past the reach
	r.deadAt(far, 0)
	pet := r.creature("someone's pet", 10, 10)
	pet.Owner = 99
	r.deadAt(pet, 0)
	alive := r.creature("live beetle", 10, 15)
	_ = alive
	got := r.w.MercLootCandidates(r.sess, MercLootReach, 6, r.at(time.Second))
	if len(got) != 1 || got[0].ID != near.ServerID || !got[0].Died.Equal(near.DeathTime) {
		t.Fatalf("candidates %v, want the near creature's corpse alone (not a pet's, not one past the reach, not a live one)", got)
	}

	name, ok := r.w.SendMercToLoot(r.sess, got[0], r.at(time.Second))
	if !ok || name != ms.npc.Name {
		t.Fatalf("sent %q %v", name, ok)
	}
	if _, ok := r.w.SendMercToLoot(r.sess, got[0], r.at(time.Second)); ok {
		t.Fatal("a second corpse sent while the first is walked to")
	}
	if !r.w.MercLooting(r.sess) {
		t.Fatal("not looting after being sent")
	}
	var arrived bool
	for d := time.Second; d <= 12*time.Second && !arrived; d += 100 * time.Millisecond {
		r.tick(d)
		_, _, _, arrived = r.w.MercLootArrived(r.sess)
	}
	if !arrived {
		t.Fatalf("the merc never reached the corpse: at (%.1f, %.1f), the corpse at (%.1f, %.1f)", ms.npc.X, ms.npc.Z, near.X, near.Z)
	}
	if d := distXZ(ms.npc.X, ms.npc.Z, near.X, near.Z); d > mercLootStand+0.01 {
		t.Fatalf("arrived %.1f off the corpse", d)
	}
	c, who, slot, _ := r.w.MercLootArrived(r.sess)
	if c.ID != near.ServerID || who != ms.npc.Name || slot != ms.slot {
		t.Fatalf("arrived at %v by %q (slot %d)", c, who, slot)
	}
	if out := r.w.MercsOut(r.sess); len(out) != 1 || out[0].Slot != ms.slot || out[0].Name != ms.npc.Name {
		t.Fatalf("mercs out %v", out)
	}
	r.w.MercLootDone(r.sess, c.ID)
	if r.w.MercLooting(r.sess) {
		t.Fatal("still looting once done")
	}
}

// A merc gives its corpse up when its owner walks off past the leash, and
// when it cannot reach it in time.
func TestAMercGivesUpACorpse(t *testing.T) {
	r := newMercRig(t)
	r.hire(r.kit(0, 0, 0), MercAssist)
	c := r.creature("beetle", 10, 30)
	r.deadAt(c, 0)
	if _, ok := r.w.SendMercToLoot(r.sess, MercLootCorpse{c.ServerID, c.DeathTime}, r.at(0)); !ok {
		t.Fatal("not sent")
	}
	r.tick(100 * time.Millisecond)
	r.w.mu.Lock()
	r.p.X -= 200 // the owner runs off
	r.w.mu.Unlock()
	r.tick(200 * time.Millisecond)
	if r.w.MercLooting(r.sess) {
		t.Fatal("still walking to a corpse its owner left 200 behind")
	}
	r.w.mu.Lock()
	r.p.X += 200
	r.w.mu.Unlock()
	if _, ok := r.w.SendMercToLoot(r.sess, MercLootCorpse{c.ServerID, c.DeathTime}, r.at(time.Second)); !ok {
		t.Fatal("not sent again")
	}
	r.tick(mercLootGiveUp + 2*time.Second)
	if r.w.MercLooting(r.sess) {
		t.Fatal("still on its way past its give-up time")
	}
	// another death of the same creature is not the corpse it was sent to
	if _, ok := r.w.SendMercToLoot(r.sess, MercLootCorpse{c.ServerID, c.DeathTime.Add(-time.Minute)}, r.at(30*time.Second)); ok {
		t.Fatal("sent to a death that is not the corpse's")
	}
}

// A camped merc fetches a corpse by its camp and walks back to its place; one
// past reach of the camp is not its to fetch, though by its owner.
func TestACampedMercLootsByItsCamp(t *testing.T) {
	r := newMercRig(t)
	ms := r.hire(r.kit(0, 0, 0), MercAssist)
	if n, camped := r.w.ToggleMercCamp(r.sess, 0); n != 1 || !camped {
		t.Fatalf("the camp: %d, %v", n, camped)
	}
	r.run(0, 3*time.Second)
	at := ms.camp.At
	r.moveOwner(60, 0)
	far := r.creature("far beetle", 10, 5)
	r.deadAt(far, 3*time.Second)
	if name, ok := r.w.SendMercToLoot(r.sess, MercLootCorpse{far.ServerID, far.DeathTime}, r.at(4*time.Second)); ok {
		t.Fatalf("%s sent to a corpse 65 from its camp", name)
	}
	r.moveOwner(-60, 0)
	near := r.creature("beetle", 10, 25)
	r.deadAt(near, 4*time.Second)
	if _, ok := r.w.SendMercToLoot(r.sess, MercLootCorpse{near.ServerID, near.DeathTime}, r.at(5*time.Second)); !ok {
		t.Fatal("a camped merc not sent to a corpse by its camp")
	}
	var arrived bool
	for d := 5 * time.Second; d <= 15*time.Second && !arrived; d += 100 * time.Millisecond {
		r.tick(d)
		_, _, _, arrived = r.w.MercLootArrived(r.sess)
	}
	if !arrived {
		t.Fatalf("never reached the corpse: at (%.1f, %.1f)", ms.npc.X, ms.npc.Z)
	}
	r.w.MercLootDone(r.sess, near.ServerID)
	r.run(15*time.Second, 25*time.Second)
	if ms.camp == nil || distXZ(ms.npc.X, ms.npc.Z, at[0], at[2]) > 1 {
		t.Fatalf("not back at its camp place: camp %+v, at (%.1f, %.1f)", ms.camp, ms.npc.X, ms.npc.Z)
	}
}
