package entity

import (
	"testing"
	"time"
)

func TestGukMiniShieldTurn(t *testing.T) {
	r := fightMini(t, templarRow, 2)
	r.next()
	if !r.b.rooted(r.now) {
		t.Fatal("shield did not plant")
	}
	r.w.spellHitLocked(r.ps[0], r.ss[0], r.b, 100, numberSpell)
	if r.b.HP != 9975 {
		t.Fatalf("frontal spell landed for %d", 10000-r.b.HP)
	}
	r.put(1, 0, -2)
	r.w.spellHitLocked(r.ps[1], r.ss[1], r.b, 100, numberDoT)
	if r.f.Phase != shieldTurn {
		t.Fatal("a tick broke the stance")
	}
	r.w.spellHitLocked(r.ps[1], r.ss[1], r.b, 100, numberSpell)
	if r.b.HP != 9775 || r.f.Phase != idleGuk || r.b.rooted(r.now) {
		t.Fatal("rear hit did not break stance")
	}
	r.noMarks(t)
}

func TestGukMiniLockedAnkles(t *testing.T) {
	r := fightMini(t, wardenRow, 3)
	p, q := r.ps[0], r.ps[1]
	r.ps[2].raidVisit = r.in.id
	r.next()
	lock := r.w.NPCs[r.f.Marks["lock"].id]
	if lock.NoSelect || lock.NPCType&0x80 != 0 || q.SpeedNow() != 0 || r.f.At.Sub(r.now) != 5*time.Second {
		t.Fatal("wrong lock target or duration")
	}
	if petMayFight(&NPC{World: 14}, lock) || mercMayFight(&NPC{World: 14}, lock) {
		t.Fatal("helper switched to the lock")
	}
	if n := r.w.npcTakesLocked(lock, 100, r.now); n != 0 {
		t.Fatal("generic damage kills lock")
	}
	before := playerSpot(q)
	r.w.ApplyClientUpdate(q.ServerID, ClientUpdate{At: r.now, X: q.X + 1, Y: q.Y, Z: q.Z, HasFacing: true, Facing: 1})
	if playerSpot(q) != before || q.Facing != 1 {
		t.Fatal("root must stop movement but allow turning")
	}
	r.w.spellHitLocked(q, r.ss[1], lock, 100, numberSpell)
	r.w.spellHitLocked(p, r.ss[0], lock, 100, numberProc)
	r.w.spellHitLocked(r.ps[2], r.ss[2], lock, 100, numberSpell)
	if q.SpeedNow() != 0 || lock.Dead || lock.CurrentEnemy != 0 {
		t.Fatal("self hit, proc or visitor affected lock")
	}
	r.w.spellHitLocked(p, r.ss[0], lock, 100, numberSpell)
	if q.SpeedNow() != RunSpeed || lock.Dead || r.w.NPCs[lock.ServerID] != nil {
		t.Fatal("teammate did not release cleanly")
	}
	r.next()
	lock = r.w.NPCs[r.f.Marks["lock"].id]
	r.at(0, playerSpot(q))
	p.Swing = Swing{Reach: 4}
	if !r.w.playerHitLocked(r.ss[0], p, lock, 0) || q.SpeedNow() != RunSpeed {
		t.Fatal("direct melee did not release")
	}
	q.HP = 0
	r.next()
	if r.f.At.Sub(r.now) != 2*time.Second || p.SpeedNow() != 0 {
		t.Fatal("solo duration")
	}
	r.due()
	r.noMarks(t)
}

func TestGukMiniThreeBeats(t *testing.T) {
	r := fightMini(t, captainRow, 1)
	w, b := r.w, r.b
	ally := miniByRow(t, w, r.in, 165973)
	other := miniByRow(t, w, r.in, 165976)
	w.addThreatLocked(ally, r.ps[0].ServerID, 10)
	r.next()
	w.spellHitLocked(r.ps[0], r.ss[0], b, 399, numberSpell)
	r.step(time.Second)
	r.step(time.Second)
	if w.gukMeleeLocked(b, 100, r.now) != 100 || r.f.Check != 1 {
		t.Fatal("early buff or wrong check")
	}
	w.spellHitLocked(r.ps[0], r.ss[0], b, 1, numberSpell)
	if r.f.Phase != idleGuk || b.gukPaused(r.now) {
		t.Fatal("4% failed to interrupt")
	}
	r.next()
	for i := 0; i < 3; i++ {
		r.due()
	}
	if w.gukMeleeLocked(b, 100, r.now) != 130 || w.gukMeleeLocked(ally, 100, r.now) != 130 || w.gukMeleeLocked(other, 100, r.now) != 100 {
		t.Fatal("wrong rally recipients")
	}
	if w.gukMeleeLocked(ally, 100, r.now.Add(6*time.Second)) != 100 {
		t.Fatal("stale rally")
	}
	w.giveUpLocked(b)
	if ally.gukRally != nil {
		t.Fatal("rally leaked on reset")
	}
}

func TestGukMiniJadeEcho(t *testing.T) {
	r := fightMini(t, invokerRow, 2)
	r.next()
	spot := r.f.Origin
	r.put(1, 0, 10)
	r.due()
	if r.ps[0].HP != 8000 || r.ps[1].HP != 10000 || r.f.At.Sub(r.now) != 2*time.Second {
		t.Fatal("first circle tracked the target")
	}
	r.put(0, 0, 10)
	r.at(1, spot)
	r.due()
	if r.ps[0].HP != 8000 || r.ps[1].HP != 8000 {
		t.Fatal("second circle did not repeat in place")
	}
	r.noMarks(t)
}

func TestGukMiniRetribution(t *testing.T) {
	r := fightMini(t, cabalisRow, 2)
	p := r.ps[0]
	r.next()
	r.due()
	if len(r.f.Marks) != 3 || r.f.At.Sub(r.now) != 4*time.Second {
		t.Fatal("skulls not shown")
	}
	for _, kind := range []numberKind{numberProc, numberDoT, numberShield, numberSpell | numberByMerc, numberMelee | numberByPet} {
		r.w.gukPlayerHitLocked(p, r.b, 50, kind, r.now)
	}
	p.RoundStart = r.now.Add(-time.Millisecond)
	r.w.gukPlayerHitLocked(p, r.b, 50, numberMelee, r.now)
	if r.f.Count != 3 {
		t.Fatal("a helper, proc, tick or queued swing broke a skull")
	}
	p.RoundStart = r.now
	r.w.gukPlayerHitLocked(p, r.b, 50, numberMelee, r.now)
	r.w.spellHitLocked(p, r.ss[0], r.b, 50, numberSpell)
	if len(r.f.Marks) != 1 || p.HP != 10000 {
		t.Fatal("wrong skull count")
	}
	r.w.spellHitLocked(p, r.ss[0], r.b, 50, numberSpell)
	if p.HP != 7500 || r.ps[1].HP != 7500 || r.f.Phase != idleGuk {
		t.Fatal("third hit failed")
	}
	r.next()
	r.due()
	r.due()
	if p.HP != 7500 {
		t.Fatal("unbroken skulls exploded")
	}
	r.noMarks(t)
}

func TestGukMiniStolenBreath(t *testing.T) {
	r := fightMini(t, channelerRow, 2)
	r.put(0, 3, 3)
	r.put(1, 0, 10)
	r.next()
	r.due()
	if r.ps[1].HP != 9500 {
		t.Fatal("farthest not drained")
	}
	r.put(0, 0, 11)
	r.step(time.Millisecond)
	if r.f.Phase != stolenBreath {
		t.Fatal("beam broke beyond target")
	}
	r.put(0, 0, 6)
	r.step(time.Millisecond)
	if r.f.Phase != idleGuk {
		t.Fatal("crossing did not break the beam")
	}
	r.put(0, 3, 3)
	r.next()
	r.put(1, 0, 1)
	r.step(time.Millisecond)
	if r.f.Phase != idleGuk || r.ps[1].HP != 9500 {
		t.Fatal("melee did not break")
	}
	r.put(1, 0, 10)
	r.next()
	for i := 0; i < 4; i++ {
		r.due()
	}
	if r.ps[1].HP != 7500 || r.f.Phase != idleGuk {
		t.Fatal("wrong pulse count")
	}
}

func TestGukMiniQuickHarvest(t *testing.T) {
	r := fightMini(t, gathererRow, 1)
	r.put(0, 6, 0)
	r.next()
	r.at(0, r.f.Marks["left"].Spot)
	r.step(time.Second)
	if len(r.f.Marks) != 1 {
		t.Fatal("trample failed")
	}
	r.due()
	if r.f.Shield != 600 || r.w.npcTakesLocked(r.b, 200, r.now) != 0 || r.w.npcTakesLocked(r.b, 500, r.now) != 100 {
		t.Fatal("wrong shield absorption")
	}
	r.put(0, 6, 0)
	r.next()
	r.due()
	if r.f.Shield != 1200 {
		t.Fatal("two mushrooms")
	}
	r.w.giveUpLocked(r.b)
	r.pull()
	if r.f.Shield != 0 {
		t.Fatal("shield persisted across pulls")
	}
}

func TestGukMiniSleepingSpores(t *testing.T) {
	r := fightMini(t, devoutRow, 2)
	r.next()
	r.put(0, 1, 1)
	r.due()
	r.ps[0].Facing = 1
	r.w.spellHitLocked(r.ps[0], r.ss[0], r.b, 50, numberSpell)
	r.put(1, 3, 2)
	r.step(time.Millisecond)
	r.put(1, 2, 2)
	r.due()
	if r.ps[0].HP != 10000 || r.ps[1].HP != 8000 || r.ps[1].SpeedNow() != RunSpeed/2 {
		t.Fatal("movement was not latched in the last second")
	}
	r.step(3 * time.Second)
	r.noMarks(t)
}

func TestGukMiniStayOfSentence(t *testing.T) {
	r := fightMini(t, executionerRow, 2)
	p := r.ps[1]
	p.HP = 4000
	r.step(0)
	if r.f.Phase != idleGuk {
		t.Fatal("triggered at exactly 40%")
	}
	p.HP--
	r.step(time.Second)
	if r.f.Phase != verdict || r.f.Target != p.ServerID || r.f.At.Sub(r.now) != 4*time.Second {
		t.Fatal("no verdict")
	}
	p.HP = 5000
	r.step(time.Second)
	if r.f.Phase != verdict {
		t.Fatal("healed to exactly half")
	}
	p.HP++
	r.step(time.Millisecond)
	if r.f.Phase != idleGuk {
		t.Fatal("healing did not cancel")
	}
	p.HP = 3500
	r.step(18 * time.Second)
	if r.f.Phase != idleGuk {
		t.Fatal("early verdict")
	}
	r.next()
	r.w.spellHitLocked(r.ps[0], r.ss[0], r.b, 400, numberSpell)
	if r.f.Phase != idleGuk {
		t.Fatal("damage did not cancel")
	}
	r.next()
	r.due()
	if p.HP != 500 {
		t.Fatal("incorrect 30% hit")
	}
}
