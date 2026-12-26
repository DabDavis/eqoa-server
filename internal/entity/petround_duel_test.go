package entity

import (
	"log"
	"strings"
	"testing"
	"time"
)

// pvpPetRoundHits is what A's pet, its round four hits, does to B's in 18 s,
// order given before each tick: the hits landed, and the most in one tick.
func pvpPetRoundHits(t *testing.T, order func(d *duelists, ps *petState, i int, now time.Time)) (total, most int) {
	t.Helper()
	d := newPvP(t)
	d.b.X, d.b.Z = 101, 100 // B beside its pet: no walk between them
	d.pvpPetOf(t, d.b)
	d.flag(t, d.sa, 0)
	d.flag(t, d.sb, 0)
	kind := 0
	for len(npcSwingHits(kind)) != 4 {
		kind++
	}
	petA := &NPC{ServerID: 4006, Name: "Alpha's Pet", Level: 30, HP: 400, MaxHP: 400, Owner: d.a.ServerID, World: d.a.World,
		X: 101, Y: 10, Z: 101, SwingFixed: true, SwingKind: kind}
	d.w.NPCs[petA.ServerID] = petA
	ps := &petState{owner: d.a, npc: petA, stance: petNeutral, last: d.at(0)}
	d.w.pets[d.a.ServerID] = ps
	var said strings.Builder
	out := log.Writer()
	log.SetOutput(&said)
	defer log.SetOutput(out)
	d.w.PetCommand(d.sa, petCmdAttack, aSeesPet, d.at(time.Second))
	for i := 0; i < 180; i++ {
		now := d.at(time.Second + time.Duration(i)*100*time.Millisecond)
		if i > 0 && order != nil {
			order(d, ps, i, now)
		}
		said.Reset()
		hp := d.b.HP
		d.w.mu.Lock()
		d.w.pvpPetLocked(ps, 0.1, now)
		d.w.mu.Unlock()
		n := strings.Count(said.String(), "PvP: Alpha hits ") // a line a hit on B's pet
		if d.b.HP < hp {
			n++ // on B itself, no line
		}
		total, most = total+n, max(most, n)
	}
	return total, most
}

// No order gives a PvP (or duelist's) pet a swing before its time either, nor
// banks its hits to land at once: the round goes on as against a creature
// (petFightLocked's rule in duelPetRoundLocked).
func TestNoOrderGivesAPvPPetASwingBeforeItsTime(t *testing.T) {
	alone, most := pvpPetRoundHits(t, nil)
	if alone < 8 || most != 1 {
		t.Fatalf("left alone it landed %d hits, %d at once", alone, most)
	}
	for name, order := range map[string]func(*duelists, *petState, int, time.Time){
		"back off, then attack": func(d *duelists, ps *petState, i int, now time.Time) {
			switch i % 60 {
			case 1:
				d.w.PetCommand(d.sa, petCmdBackOff, 0, now)
			case 55:
				d.w.PetCommand(d.sa, petCmdAttack, aSeesPet, now)
			}
		},
		"back off and attack at once": func(d *duelists, ps *petState, i int, now time.Time) {
			if i%3 == 0 {
				d.w.PetCommand(d.sa, petCmdBackOff, 0, now)
				d.w.PetCommand(d.sa, petCmdAttack, aSeesPet, now)
			}
		},
		"one foe and another": func(d *duelists, ps *petState, i int, now time.Time) {
			if i%3 == 0 {
				d.w.PetCommand(d.sa, petCmdAttack, []uint32{d.aSeesB, aSeesPet}[i/3%2], now)
			}
		},
		"passive and attack": func(d *duelists, ps *petState, i int, now time.Time) {
			if i%3 == 0 {
				d.w.PetCommand(d.sa, byte(petPassive), 0, now)
				d.w.PetCommand(d.sa, petCmdAttack, aSeesPet, now)
			}
		},
	} {
		n, most := pvpPetRoundHits(t, order)
		t.Logf("%s: %d hits (%d at once), %d alone", name, n, most, alone)
		if n > alone || most > 1 {
			t.Errorf("%s: %d hits in 18 s, %d at once; %d alone, one at a time", name, n, most, alone)
		}
	}
}
