package entity

import (
	"testing"
	"time"
)

// petRoundHits is how many ticks of 18 s a pet's foes lose hit points in, order given before each
// tick once the pet is at its foe.
func petRoundHits(t *testing.T, order func(r *petRig, ps *petState, other *NPC, now time.Time, i int)) int {
	t.Helper()
	r := newPetRig(t)
	pet, _ := r.summon(t, fireElemental(), 0)
	r.enemy.HP, r.enemy.MaxHP = 10000000, 10000000
	other := *r.enemy
	other.ServerID = 3201
	r.w.NPCs[other.ServerID] = &other
	r.w.SpatialIndex.Insert(other.ServerID, other.X, other.Z)
	ps := r.w.pets[r.p.ServerID]
	pet.X, pet.Y, pet.Z = r.enemy.X-1, r.enemy.Y, r.enemy.Z
	r.w.PetCommand(r.sess, petCmdAttack, 0x0133E8A0, r.at(10*time.Second))
	hits, hp := 0, r.enemy.HP+other.HP
	for i := 0; i < 180; i++ {
		d := 10*time.Second + time.Duration(i)*100*time.Millisecond
		if i > 0 && order != nil {
			order(r, ps, &other, r.at(d), i)
		}
		r.p.HP = r.p.MaxHP
		r.tick(d)
		if n := r.enemy.HP + other.HP; n < hp {
			hits, hp = hits+1, n
		}
	}
	return hits
}

// No order gives a pet more swings than its rounds do (jibrish, 2026-12-25, of pets after their
// abilities kept their cooldowns: "they can still attack indefinitely"): called back and sent in
// again, or turned from one foe to another, every 0.3 s, it lands no more than left alone.
func TestNoOrderGivesAPetASwingBeforeItsTime(t *testing.T) {
	alone := petRoundHits(t, nil)
	if alone < 3 {
		t.Fatalf("left alone it landed %d hits in 18 s", alone)
	}
	for name, order := range map[string]func(*petRig, *petState, *NPC, time.Time, int){
		"back off and attack": func(r *petRig, ps *petState, other *NPC, now time.Time, i int) {
			if i%3 == 0 {
				r.w.PetCommand(r.sess, petCmdBackOff, 0, now)
				r.w.PetCommand(r.sess, petCmdAttack, 0x0133E8A0, now)
			}
		},
		"passive and attack": func(r *petRig, ps *petState, other *NPC, now time.Time, i int) {
			if i%3 == 0 {
				r.w.PetCommand(r.sess, byte(petPassive), 0, now)
				r.w.PetCommand(r.sess, petCmdAttack, 0x0133E8A0, now)
			}
		},
		"one foe and another": func(r *petRig, ps *petState, other *NPC, now time.Time, i int) {
			if i%3 == 0 {
				ps.target = r.enemy.ServerID + other.ServerID - ps.target
			}
		},
	} {
		n := petRoundHits(t, order)
		t.Logf("%s: %d hits, %d alone", name, n, alone)
		if n > alone || n < alone-1 {
			t.Errorf("%s: %d hits in 18 s, want the %d of one left alone", name, n, alone)
		}
	}
}
