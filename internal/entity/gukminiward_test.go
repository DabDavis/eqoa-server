package entity

import (
	"testing"
	"time"
)

func TestGukMiniBorrowedThunder(t *testing.T) {
	r := fightMini(t, mugwerpRow, 3)
	f := r.f
	r.next()
	if f.Target != r.ps[1].ServerID || f.At.Sub(r.now) != 4*time.Second {
		t.Fatal("runner or first warning")
	}
	r.at(1, f.Marks["west"].Spot)
	r.due()
	if f.Target != r.ps[1].ServerID || f.At.Sub(r.now) != 3*time.Second || f.Marks["west"] != nil || f.Grounded != 1 {
		t.Fatal("first wisp not consumed")
	}
	r.at(1, f.Marks["east"].Spot)
	r.due()
	if f.Phase != idleGuk || !f.Exposed.Equal(r.now.Add(5*time.Second)) {
		t.Fatal("no exposure")
	}
	if got := r.w.npcTakesLocked(r.b, 100, r.now); got != 125 {
		t.Fatalf("exposed %d", got)
	}
	if got := r.w.npcTakesLocked(r.b, 100, f.Exposed); got != 100 {
		t.Fatalf("expired %d", got)
	}
	r.noMarks(t)
	r.b.HP = 5000
	r.next()
	r.put(0, 1, 0)
	r.put(1, 0, 0)
	r.put(2, 6, 0)
	r.due()
	r.due()
	if r.b.HP != 5800 || r.ps[0].HP != 5000 || r.ps[1].HP != 5000 || r.ps[2].HP != 10000 {
		t.Fatalf("healing/splash %d %d %d %d", r.b.HP, r.ps[0].HP, r.ps[1].HP, r.ps[2].HP)
	}
	r.next()
	r.at(1, f.Marks["east"].Spot)
	r.due()
	r.due()
	if r.b.HP != 6200 || r.ps[1].HP != 2500 {
		t.Fatal("spent wisp counted twice")
	}
	r.next()
	r.put(1, 0, 0)
	r.due()
	if !r.ps[1].IsDead() || f.Phase != idleGuk || r.b.HP != 6200 || r.now.Before(f.Exposed) {
		t.Fatal("fatal miss paid out the storm")
	}
	r.noMarks(t)
}

func TestGukMiniRunnerLeft(t *testing.T) {
	r := fightMini(t, mugwerpRow, 2)
	r.b.HP = 4000
	r.next()
	r.ps[1].Instance++
	r.step(time.Millisecond)
	r.noMarks(t)
	if r.f.Phase != idleGuk || r.b.HP != 4000 {
		t.Fatal("left a storm running")
	}
}

func TestGukMiniDeathMask(t *testing.T) {
	r := fightMini(t, vahkRow, 3)
	f := r.f
	pet := miniByRow(t, r.w, r.in, mummyRow)
	r.move(pet, gukSpot{1000, 50, 1005})
	r.put(0, 0, 2)
	r.put(1, 0, 2)
	r.put(2, 0, 2)
	r.ps[1].Facing = 3.1415927
	r.ps[2].raidVisit = r.in.id
	r.b.HP = 3999
	r.next()
	origin := npcSpot(pet)
	if f.Origin != origin || f.At.Sub(r.now) != 3*time.Second {
		t.Fatal("wrong mask tell")
	}
	r.move(pet, gukSpot{1000, 50, 999})
	r.w.killNPC(pet)
	r.w.removeNPCLocked(pet)
	if f.Origin != origin {
		t.Fatal("current mask moved with the corpse")
	}
	r.due()
	if r.ps[0].HP != 7000 || r.ps[1].HP != 10000 || r.ps[2].HP != 10000 {
		t.Fatal("wrong facing or spectator hit")
	}
	if f.Phase != maskBoss || f.Origin != npcSpot(r.b) || f.At.Sub(r.now) != 3*time.Second {
		t.Fatal("unwarned double gaze")
	}
	for _, kind := range []numberKind{numberSpell, numberMelee, numberProc, numberDoT} {
		if n := r.w.gukPlayerHitLocked(r.ps[0], r.b, 100, kind, r.now); n != 50 {
			t.Errorf("mask kind %d did %d", kind, n)
		}
	}
	r.due()
	if r.ps[0].HP != 7000 || r.ps[1].HP != 7000 {
		t.Fatal("wrong second gaze")
	}
	r.step(time.Second)
	if len(r.ps[0].gukEffects) != 0 || len(r.ps[1].gukEffects) != 1 {
		t.Fatal("four second penalty not independent")
	}
	r.next()
	if f.Origin != npcSpot(pet) {
		t.Fatal("mask lost the grave")
	}
	r.w.giveUpLocked(r.b)
	r.noMarks(t)
}

func TestGukMiniWardCasterMercenaryKill(t *testing.T) {
	for _, row := range []EntityID{mugwerpRow, vahkRow} {
		r := fightMini(t, row, 2)
		w, b, p := r.w, r.b, r.ps[0]
		ward := r.in.gukWard
		ward.caster, ward.row = b.ServerID, row
		r.next()
		w.killNPC(miniByRow(t, w, r.in, mummyRow))
		if r.in.gukWard != ward {
			t.Fatal("pet death lifted the ward")
		}
		m := &NPC{ServerID: w.allocFreeIDLocked(), Owner: p.ServerID, World: 14, Instance: b.Instance, Level: 60, HP: 1000, MaxHP: 1000, X: p.X, Y: p.Y, Z: p.Z}
		m.merc = &mercState{npc: m, owner: p, body: &Player{Level: 60, HP: 1000, MaxHP: 1000}}
		w.putNPCLocked(m)
		w.SpatialIndex.Insert(m.ServerID, m.X, m.Z)
		if !w.mercDamageLocked(m.merc, b, 20000, numberMelee, r.now) || !b.Dead || r.in.gukWard != nil {
			t.Fatalf("mercenary did not lower ward for %d", row)
		}
		r.noMarks(t)
	}
}
