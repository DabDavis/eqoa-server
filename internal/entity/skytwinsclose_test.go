package entity

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// A visiting GM is no raider: on no pull's roster, and once the raiders are
// dead it doesn't keep the twins from resetting.
func TestSkyTwinsVisitingGMHoldsNoReset(t *testing.T) {
	r := newSkyTwins(t, 2)
	in := enterSkyTwins(t, r, 0)
	w, f, raider, gm := r.w, in.skyTwins, r.ps[0], r.ps[1]
	gm.GM = true
	if line, ok := w.VisitInstanceOf(gm.ServerID, raider.ServerID); !ok || !strings.HasPrefix(line, "You are visiting") {
		t.Fatalf("the GM's visit: %q, %v", line, ok)
	}
	w.mu.Lock()
	w.SpatialIndex.Update(gm.ServerID, gm.X, gm.Z, raider.X, raider.Z)
	gm.World, gm.X, gm.Y, gm.Z = raider.World, raider.X, raider.Y, raider.Z
	w.updateAggro(w.skyTwinLocked(f, 0), raider.ServerID, 10)
	w.encounterSystem(r.now)
	if len(in.raidPull) != 1 || !in.raidPull[raider.CharServerID] || !f.active {
		t.Errorf("the pull (%v) has the roster %v", f.active, in.raidPull)
	}
	raider.HP, raider.DiedAt = 0, r.now
	w.encounterSystem(r.now.Add(100 * time.Millisecond))
	active := f.active
	w.mu.Unlock()
	if active || gm.Instance != in.id {
		t.Fatalf("the GM alone holds the pull (%v), in instance %d", active, gm.Instance)
	}
}

// skyTwinsWon is a raid of the first in players, won by both twins' deaths.
func skyTwinsWon(t *testing.T, players, in int) (*dungeonsRig, *dungeonInst) {
	t.Helper()
	r := newSkyTwins(t, players)
	r.group(r.ps...)
	var inst *dungeonInst
	for i := range in {
		inst = enterSkyTwins(t, r, i)
	}
	w := r.w
	w.mu.Lock()
	defer w.mu.Unlock()
	w.updateAggro(w.skyTwinLocked(inst.skyTwins, 0), r.ps[0].ServerID, 10)
	for i := range inst.skyTwins.bosses {
		if w.raidWonLocked(inst) {
			t.Fatal("won with a twin alive")
		}
		n := w.skyTwinLocked(inst.skyTwins, i)
		n.HP = 0
		w.killNPC(n)
		if k := w.raidFoughtLocked(n); len(k) != in {
			t.Fatalf("%s's loot is of %d fighters, want %d", n.Name, len(k), in)
		}
	}
	if !w.raidWonLocked(inst) {
		t.Fatal("not won with both twins dead")
	}
	return r, inst
}

// skyTwinsLook runs the dungeons' look once a second over d.
func skyTwinsLook(r *dungeonsRig, d time.Duration) {
	for end := r.now.Add(d); r.now.Before(end); {
		r.now = r.now.Add(time.Second)
		r.w.mu.Lock()
		r.w.dungeonsSystem(r.now)
		r.w.mu.Unlock()
	}
}

// The won raid closes five minutes after its last roll, whichever twin's
// corpse the rolls are on, and is its fighters' alone.
func TestSkyTwinsWonRaidWaitsForBothTwinsLoot(t *testing.T) {
	for on := range 2 {
		r, in := skyTwinsWon(t, 3, 2)
		w, state, known := r.w, RaidLootRolling, true
		bosses, asked := in.skyTwins.bosses, map[EntityID]bool{}
		w.SetRaidLoot(func(id EntityID) (RaidLoot, bool) {
			asked[id] = true
			if id != bosses[on] {
				return RaidLootDone, true
			}
			return state, known
		})
		skyTwinsLook(r, 10*time.Minute)
		if !w.InstanceOpen(in.id) || len(asked) != 2 || !asked[bosses[0]] || !asked[bosses[1]] {
			t.Fatalf("twin %d's roll on: open %v, asked of %v, the twins are %v", on, w.InstanceOpen(in.id), asked, bosses)
		}
		if why, ok := w.DungeonEnterVia(r.ss[2], EncounterMythicSkyTwins, HeroicRaidTestBoardName, r.now); ok || !strings.Contains(why, "Only the players who were in the fight") {
			t.Fatalf("one not in the fight at the board: %q, %v", why, ok)
		}
		state = RaidLootDone
		skyTwinsLook(r, RaidCloseAfter-time.Second)
		known = false
		skyTwinsLook(r, 5*time.Second)
		if !w.InstanceOpen(in.id) {
			t.Fatalf("twin %d's loot not answering: closed", on)
		}
		known = true
		skyTwinsLook(r, 2*time.Second)
		if w.InstanceOpen(in.id) {
			t.Fatalf("twin %d's rolls over: still open after its five minutes", on)
		}
	}
}

// Everyone leaving closes it, but not while a won item on either twin's corpse
// waits for its winner.
func TestSkyTwinsWonRaidClosesOnceEveryoneHasLeft(t *testing.T) {
	for on := range 2 {
		r, in := skyTwinsWon(t, 2, 2)
		w, state := r.w, RaidLootWaits
		w.SetRaidLoot(func(id EntityID) (RaidLoot, bool) {
			if id != in.skyTwins.bosses[on] {
				return RaidLootDone, true
			}
			return state, true
		})
		for i := range r.ps {
			if !w.InstanceOpen(in.id) {
				t.Fatalf("closed with %d left in it", len(r.ps)-i)
			}
			if why, ok := w.DungeonLeave(r.ss[i]); !ok {
				t.Fatalf("player %d could not leave: %s", i, why)
			}
			r.arrive()
			skyTwinsLook(r, 2*time.Second)
		}
		if !w.InstanceOpen(in.id) {
			t.Fatalf("closed with a won item on twin %d's corpse", on)
		}
		state = RaidLootDone
		skyTwinsLook(r, time.Second)
		if w.InstanceOpen(in.id) {
			t.Fatal("still open with everyone out and the loot done")
		}
	}
}

// A restart that keeps the sessions keeps the won raid's fighters and its
// time, even with the twins' corpses gone.
func TestSkyTwinsWonRaidKeepRestart(t *testing.T) {
	for _, gone := range []bool{false, true} {
		r, in := skyTwinsWon(t, 3, 2)
		skyTwinsLook(r, 2*time.Minute)
		if gone {
			r.w.mu.Lock()
			for i := range in.skyTwins.bosses {
				r.w.removeNPCLocked(r.w.skyTwinLocked(in.skyTwins, i))
			}
			r.w.mu.Unlock()
		}
		b, err := json.Marshal(r.w.KeepDungeons(r.now))
		if err != nil {
			t.Fatal(err)
		}
		var k KeptDungeons
		if err := json.Unmarshal(b, &k); err != nil {
			t.Fatal(err)
		}
		left := k.Insts[0].CloseAt.Sub(r.now)
		if left <= 2*time.Minute || left >= RaidCloseAfter || len(k.Insts[0].Fought) != 2 {
			t.Fatalf("kept %v and the fighters %v", left, k.Insts[0].Fought)
		}
		r2 := newSkyTwins(t, 3)
		r2.now = r.now
		r2.group(r2.ps...)
		k.Insts[0].Group = r2.ps[0].GroupID
		r2.w.RestoreDungeons(&k)
		if why, ok := r2.w.DungeonEnterVia(r2.ss[2], EncounterMythicSkyTwins, HeroicRaidTestBoardName, r2.now); ok {
			t.Fatalf("one not in the fight went in after the restart: %q", why)
		}
		if why, ok := r2.w.DungeonEnterVia(r2.ss[1], EncounterMythicSkyTwins, HeroicRaidTestBoardName, r2.now); !ok || r2.ps[1].Instance != in.id {
			t.Fatalf("a fighter after the restart: %q, instance %d", why, r2.ps[1].Instance)
		}
		r2.arrive()
		skyTwinsLook(r2, left-time.Second)
		if !r2.w.InstanceOpen(in.id) {
			t.Fatal("closed early after the restart")
		}
		skyTwinsLook(r2, 2*time.Second)
		if r2.w.InstanceOpen(in.id) {
			t.Fatal("still open after its time")
		}
	}
}

// Once its owner, the last raider, has died, a mercenary's pet fights no more,
// though the owner's press from range had sent it. The twins reset once, and
// neither the pet nor the mercenary pulls them again.
func TestSkyTwinsWipeWithAMercsPet(t *testing.T) {
	r := newSkyTwinsFall(t, 1, skyTwinsIsle{})
	w, owner, talon := r.w, r.ps[0], r.twin(0)
	r.stand(0, talon.X, talon.Z-25)
	w.mu.Lock()
	kit := MercKit{Class: 0, Level: 60, Name: "Merc", Base: [7]int{300, 100, 100, 300}, Gear: Gear{WeaponCond: 1, WeaponDamage: 60}}
	ms := w.spawnMercLocked(owner, 1, kit, MercAssist, r.now)
	g := w.formGroupLocked(owner)
	g.Members = append(g.Members, ms.npc.ServerID)
	pet := &NPC{ServerID: 940201, Name: "Merc's Pet", Level: 60, Owner: owner.ServerID, mercPet: ms, World: 19,
		X: owner.X, Y: isleY, Z: owner.Z - 2}
	w.putNPCLocked(pet)
	w.SpatialIndex.Insert(pet.ServerID, pet.X, pet.Z)
	ms.pet = &petState{owner: owner, npc: pet, stance: petDefensive}
	for _, n := range []*NPC{ms.npc, pet} {
		n.Instance, n.HP, n.MaxHP = r.in.id, skyTwinsTestHP, skyTwinsTestHP
	}
	owner.AutoAttack, owner.AttackTarget = true, talon.ServerID
	w.mu.Unlock()
	r.run(200*time.Millisecond, nil)
	owner.AutoAttack = false // a tap
	for start := r.now; talon.Threats[pet.ServerID] == 0 || ms.target != talon.ServerID; {
		if r.now.Sub(start) > 15*time.Second {
			t.Fatalf("the pet (sent to %d, on %d) has %d threat, and its mercenary is on %d", ms.petCall, ms.pet.target,
				talon.Threats[pet.ServerID], ms.target)
		}
		r.run(100*time.Millisecond, nil)
	}
	if !r.f.active {
		t.Fatal("the pet pulled no one")
	}
	r.kill(0)
	r.run(200*time.Millisecond, nil)
	r.run(15*time.Second, func() {
		if r.f.active || r.in.raidPull != nil || talon.HP != talon.MaxHP || len(talon.Threats)+len(r.twin(1).Threats) != 0 {
			t.Fatalf("after the wipe: a pull %v, %d of %d health, threats %v and %v", r.f.active, talon.HP, talon.MaxHP, talon.Threats, r.twin(1).Threats)
		}
	})
	resets := 0
	for _, line := range r.divers[0].lines {
		if strings.HasPrefix(line, "The twins retreat") {
			resets++
		}
	}
	if resets != 1 || ms.petCall != 0 {
		t.Errorf("%d resets in one wipe, and the pet is still sent to %d", resets, ms.petCall)
	}
}
