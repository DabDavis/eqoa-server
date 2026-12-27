package entity

import (
	"testing"
	"time"
)

const velocityJSON = `{"v":1,"scope":"pet","target_type":"Friendly","harmful":false,"duration_s":300,"stack":0,"effects":[
	{"id":"0327","type":"Statistic Change","kind":"speed","amount":130,"dispel_on_cast":true,"dispel_on_contact":true}]}`

var petSowRun = RunSpeed * speedBuff

func nearRun(a, b float32) bool { return a-b < 0.05 && b-a < 0.05 }

func speedRig(t *testing.T, rec string) (*petRig, *NPC) {
	r := newPetRig(t)
	pet, _ := r.summon(t, fireElemental(), 0)
	if rec != "" {
		sp := wbSpell(700229, 20, 3, "Velocity", rec)
		r.castAt(t, sp, 0xFFFFFFFF, 20*time.Second)
		if e := effectNamed(pet.Effects, 700229); e == nil || !e.Speed {
			t.Fatal("the buff is not on the pet")
		}
	}
	return r, pet
}

func npcRun(n *NPC) float32 { return distXZ(n.VelX, n.VelZ, 0, 0) }

// Coming back to a standing owner, and sent at a creature.
func TestVelocitySpeedsThePet(t *testing.T) {
	for _, c := range []struct {
		name, rec string
		want      float32
	}{{"none", "", RunSpeed}, {"velocity", velocityJSON, petSowRun}} {
		r, pet := speedRig(t, c.rec)
		r.tick(30 * time.Second)
		pet.X, pet.Z = r.p.X+14, r.p.Z
		r.tick(30100 * time.Millisecond)
		r.tick(30200 * time.Millisecond)
		if v := npcRun(pet); !nearRun(v, c.want) || pet.Loco != LocoRun {
			t.Errorf("%s: back at %.2f loco %d, want %.2f", c.name, v, pet.Loco, c.want)
		}
		r, pet = speedRig(t, c.rec)
		r.enemy.X, r.enemy.Z = pet.X+25, pet.Z
		r.w.PetCommand(r.sess, petCmdAttack, 0x0133E8A0, r.at(30*time.Second))
		r.tick(30100 * time.Millisecond)
		r.tick(30200 * time.Millisecond)
		if v := npcRun(pet); !nearRun(v, c.want) {
			t.Errorf("%s: sent at %.2f, want %.2f", c.name, v, c.want)
		}
	}
}

// The owner's own speed stays the floor; the two do not add; an ended buff is none.
func TestPetPaceKeepsTheOwnersFloor(t *testing.T) {
	p, now := &Player{Speed: RunSpeed}, time.Now()
	n := &NPC{}
	if v := n.petPace(p, now); v != p.SpeedNow() {
		t.Errorf("no buff: %v", v)
	}
	n.Effects = []*ActiveEffect{{Speed: true, Until: now.Add(time.Minute)}}
	if v := n.petPace(p, now); !nearRun(v, petSowRun) {
		t.Errorf("buffed: %v", v)
	}
	p.Effects = []*ActiveEffect{{Speed: true, Until: now.Add(time.Minute)}}
	if v := n.petPace(p, now); !nearRun(v, petSowRun) {
		t.Errorf("both: %v", v)
	}
	if v := n.petPace(p, now.Add(2*time.Minute)); v != p.SpeedNow() {
		t.Errorf("ended: %v", v)
	}
}

// It lasts its time: no hit of the pet's own, nor one it takes, ends it, though its record
// marks it dispel_on_contact (a player's ends at the player's own hit).
func TestAPetsSpeedOutlastsItsHits(t *testing.T) {
	r, pet := speedRig(t, velocityJSON)
	on := func(when string) {
		t.Helper()
		if e := effectNamed(pet.Effects, 700229); e == nil || !e.Speed {
			t.Fatalf("%s ended its speed", when)
		}
	}
	for i := 0; i < 3; i++ {
		now := r.at(time.Duration(30+i) * time.Second)
		r.w.mu.Lock()
		r.w.petDamageLocked(r.w.pets[r.p.ServerID], r.enemy, 5, now, numberMelee)
		r.w.mu.Unlock()
	}
	on("its own hit")
	hurt := false
	for d := 33 * time.Second; d < 60*time.Second; d += 100 * time.Millisecond {
		hp := pet.HP
		r.tick(d)
		hurt = hurt || pet.HP < hp
	}
	t.Logf("hurt by the enemy: %v", hurt)
	on("the fight")
}
