package entity

import (
	"math"
	"testing"
	"time"
)

func TestGukMiniHoldTheLine(t *testing.T) {
	r := fightMini(t, trubRow, 2)
	b, f := r.b, r.f
	first, last := r.w.NPCs[f.knights[0]], r.w.NPCs[f.knights[1]]
	if first.CurrentEnemy != b.CurrentEnemy || last.CurrentEnemy != b.CurrentEnemy {
		t.Fatal("knights did not join Trub")
	}
	r.next()
	if !first.rooted(r.now) || !last.rooted(r.now) || r.w.npcTakesLocked(b, 100, r.now) != 30 || len(f.Marks) != 6 {
		t.Fatal("missing formation")
	}
	r.w.killNPC(first)
	if r.w.npcTakesLocked(b, 100, r.now) != 65 || r.w.gukMeleeLocked(b, 100, r.now) != 115 {
		t.Fatal("first death did not remove one link and add one bonus")
	}
	r.step(100 * time.Millisecond)
	if len(f.Marks) != 3 || f.Marks[knightLinks[0][1]] != nil || f.Marks[knightLinks[1][1]] == nil {
		t.Fatal("knight death did not clear exactly its own wisps")
	}
	r.move(b, npcSpot(b).ahead(0, 6))
	r.step(time.Second)
	until := f.Stagger
	if r.w.npcTakesLocked(b, 100, r.now) != 100 || until.Sub(r.now) != 3*time.Second || len(f.Marks) != 0 {
		t.Fatal("no stagger after a pull")
	}
	r.step(time.Second)
	if f.Stagger != until {
		t.Fatal("stagger repeated")
	}
	r.due()
	if last.rooted(r.now) {
		t.Fatal("knight never released")
	}
	r.w.giveUpLocked(b)
	r.w.killNPC(last)
	r.pull()
	r.next()
	if f.Phase != idleGuk || r.w.gukMeleeLocked(b, 100, r.now) != 130 {
		t.Fatal("precleared knights were replaced or counted twice")
	}
	r.noMarks(t)
}

func TestGukMiniWatchYourBack(t *testing.T) {
	r := fightMini(t, gukAgraRow, 2)
	f, b := r.f, r.b
	p := r.ps[1]
	r.put(1, 0, 4)
	r.next()
	if f.Target != p.ServerID || f.Marks["hand"].Body != gukMending {
		t.Fatal("ally did not cover the mark")
	}
	p.Facing = math.Pi / 2
	r.step(time.Second)
	if f.Marks["hand"].Body != gukMist {
		t.Fatal("mist did not turn with player")
	}
	r.due()
	if p.HP != 6500 || p.SpeedNow() != RunSpeed/2 {
		t.Fatal("no damage or slow")
	}
	r.step(3 * time.Second)
	if p.SpeedNow() != RunSpeed {
		t.Fatal("stale slow")
	}
	r.next()
	p.Facing = 0
	r.due()
	if f.Stagger.Sub(r.now) != 3*time.Second || p.HP != 6500 {
		t.Fatal("cover was not checked at impact")
	}
	p.Facing = math.Pi / 2
	r.w.SetGround(sightGround{{998.6, 49, 1003, 999, 50.9, 1005}})
	if r.w.backCoveredLocked(p, gukParty{p}) {
		t.Fatal("a slope counted as cover")
	}
	r.w.SetGround(sightGround{wallAt(998.6)})
	if !r.w.backCoveredLocked(p, gukParty{p}) {
		t.Fatal("torso wall did not count")
	}
	r.w.SetGround(nil)
	r.next()
	b.HP = 4762
	ch := miniByRow(t, r.w, r.in, chareekRow)
	r.w.addThreatLocked(ch, p.ServerID, 200)
	before := time.Now()
	r.w.callAgraLocked(ch, b)
	if f.Phase != idleGuk || b.HP != 4762 || f.Next.Before(before.Add(5*time.Second)) || f.Next.After(time.Now().Add(5*time.Second)) {
		t.Fatal("recall duplicated a mark, healed or gave insufficient time")
	}
	r.noMarks(t)
	r.w.killNPC(ch)
	r.now = f.Next.Add(-time.Nanosecond)
	r.step(0)
	if f.Phase != idleGuk {
		t.Fatal("early mark after recall")
	}
	r.step(time.Nanosecond)
	if f.Phase != backMark || f.Next.Sub(r.now) != 14*time.Second {
		t.Fatal("Agra did not continue without Chareek")
	}
}

func TestGukMiniDeathRollRescue(t *testing.T) {
	r := fightMini(t, gnawtoothRow, 3)
	f, b, p := r.f, r.b, r.ps[0]
	r.put(1, 0, -3)
	r.put(2, 0, 3.5)
	r.next()
	if !b.gukPaused(r.now) || f.At.Sub(r.now) != 2*time.Second {
		t.Fatal("no bite windup")
	}
	r.step(1900 * time.Millisecond)
	if p.SpeedNow() == 0 {
		t.Fatal("pinned before bite")
	}
	r.due()
	if f.Target != p.ServerID || p.SpeedNow() != 0 || !b.gukPaused(r.now) || f.Rescuers[r.ps[1].ServerID] != r.now {
		t.Fatal("wrong capture")
	}
	if r.w.npcTakesLocked(b, 100, r.now) != 100 {
		t.Fatal("held boss invulnerable")
	}
	r.step(950 * time.Millisecond)
	if p.SpeedNow() != 0 {
		t.Fatal("rescue counted time before the bite")
	}
	r.put(1, 0, -6)
	r.step(100 * time.Millisecond)
	r.put(1, 0, -3)
	r.step(time.Millisecond)
	r.step(999 * time.Millisecond)
	if p.SpeedNow() != 0 {
		t.Fatal("rescue did not require continuous presence")
	}
	r.step(time.Millisecond)
	if p.SpeedNow() != RunSpeed || f.Phase != idleGuk || b.gukPaused(r.now) || r.w.npcTakesLocked(b, 100, r.now) != 130 || f.Exposed.Sub(r.now) != 5*time.Second {
		t.Fatal("bad release or vulnerability")
	}
	r.noMarks(t)
}

func TestGukMiniBiteDodgeRollAndSolo(t *testing.T) {
	r := fightMini(t, gnawtoothRow, 2)
	r.next()
	r.put(0, 3, 1)
	r.put(1, 0, 4.2)
	r.due()
	if r.f.Phase != idleGuk || r.f.Stagger.Sub(r.now) != time.Second {
		t.Fatal("tracked a sidestep beyond the wedge")
	}
	r.put(0, 0, 2)
	r.put(1, 2, 2)
	r.next()
	r.due()
	r.due()
	if r.ps[0].HP != 6000 || r.ps[1].HP != 8000 || r.ps[0].SpeedNow() != RunSpeed {
		t.Fatal("wrong roll damage")
	}
	r.next()
	r.due()
	r.ps[1].HP = 0
	r.step(time.Millisecond)
	r.noMarks(t)
	if r.ps[0].SpeedNow() != RunSpeed || r.ps[0].HP != 6000 {
		t.Fatal("last ally died during grip")
	}
	r.next()
	r.due()
	if r.ps[0].HP != 3500 || r.ps[0].SpeedNow() != RunSpeed {
		t.Fatal("solo bite trapped a player")
	}
	r.ps[1].HP = 10000
	r.w.SetGround(sightGround{}) // no standable floor behind tail
	r.next()
	r.due()
	if r.ps[0].HP != 1000 || r.f.Phase != idleGuk {
		t.Fatal("unreachable rescue point did not fall back")
	}
}

func TestGukMiniOverlappingRescues(t *testing.T) {
	r := fightMini(t, gnawtoothRow, 3)
	r.put(1, 0, -3)
	r.put(2, 0, 5)
	r.next()
	r.due()
	r.put(2, 0, -3)
	r.step(250 * time.Millisecond)
	r.put(1, 0, -6)
	r.step(750 * time.Millisecond)
	if r.f.Phase != deathRoll {
		t.Fatal("borrowed the first rescuer's time")
	}
	r.step(250 * time.Millisecond)
	if r.f.Phase != idleGuk || !r.f.Exposed.After(r.now) {
		t.Fatal("lost the second rescuer's time")
	}
}
