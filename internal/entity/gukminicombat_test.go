package entity

import (
	"testing"
	"time"
)

func TestGukMiniSeparateParties(t *testing.T) {
	r := newMiniDungeon(t, "heirloom", 4)
	r.group(r.ps[:2]...)
	r.group(r.ps[2:]...)
	a := enterGukWard(t, r, 0)
	enterGukWard(t, r, 1)
	b := enterGukWard(t, r, 2)
	enterGukWard(t, r, 3)
	left := miniByRow(t, r.w, a, wardenRow)
	right := miniByRow(t, r.w, b, wardenRow)
	for i, p := range r.ps {
		r.w.putAtLocked(p, 14, 1000, 50, 1001+float32(i%2)*3)
	}
	r.w.addThreatLocked(left, r.ps[0].ServerID, 100)
	r.w.addThreatLocked(right, r.ps[2].ServerID, 100)
	r.now = right.gukMini.Next
	r.w.encounterSystem(r.now)
	if left.gukMini.Target != r.ps[1].ServerID || right.gukMini.Target != r.ps[3].ServerID {
		t.Fatal("party crossed instances")
	}
	lock := r.w.NPCs[left.gukMini.Marks["lock"].id]
	if r.w.hitGukLockLocked(r.ps[2], lock, r.now) {
		t.Fatal("other party broke the lock")
	}
	r.w.dungeonCloseLocked(a, "end test", r.now)
	if r.ps[1].SpeedNow() != RunSpeed || r.ps[3].SpeedNow() != 0 || r.w.NPCs[lock.ServerID] != nil {
		t.Fatal("closing one instance affected another")
	}
	r.w.killNPC(right)
	if r.ps[3].SpeedNow() != RunSpeed {
		t.Fatal("warden death kept root")
	}
	for _, n := range r.w.NPCs {
		if n.gukProp != nil {
			t.Fatal("orphan cue", n.Name)
		}
	}
}

func TestGukMiniDefeatAndRunBack(t *testing.T) {
	r := fightMini(t, wardenRow, 1)
	other := miniByRow(t, r.w, r.in, invokerRow)
	r.w.killNPC(other)
	oldWard := r.in.gukWard
	r.next()
	p := r.ps[0]
	r.b.HP = 5000
	if p.SpeedNow() != 0 {
		t.Fatal("expected solo root")
	}
	r.w.playerDiedLocked(r.ss[0], p, r.now)
	r.step(time.Millisecond)
	if r.b.CurrentEnemy != 0 || r.f.gukPull != nil || r.b.HP != r.b.MaxHP || p.SpeedNow() != RunSpeed {
		t.Fatal("wipe left a job or stale boss HP")
	}
	r.noMarks(t)
	r.now = r.now.Add(PlayerRespawnDelay)
	if due := r.w.playerRespawnSystem(r.now); len(due) != 1 {
		t.Fatal("no respawn")
	}
	if _, _, ok := r.w.PlaceRespawn(p.ServerID, 5000, 50, 5004, 0); !ok {
		t.Fatal("no return")
	}
	if again := enterGukWard(t, r.dungeonsRig, 0); again != r.in || !other.Dead || again.gukWard != oldWard {
		t.Fatal("lost dungeon progress or ward")
	}
	r.put(0, 0, 2)
	r.pull()
	r.step(17 * time.Second)
	if r.f.Phase != idleGuk || p.SpeedNow() != RunSpeed {
		t.Fatal("stale timer on fresh pull")
	}
	r.step(time.Second)
	if r.f.Phase != shackles {
		t.Fatal("boss did not restart")
	}
}

func TestGukMiniCopyCannotInheritPull(t *testing.T) {
	r := fightMini(t, ambassadorRow, 2)
	r.offer(t, 7500)
	clone := r.w.spawnCopyLocked(r.b, r.b.X, r.b.Y, r.b.Z, 0, 14)
	clone.Instance = r.in.id
	if clone.gukMini != nil || clone.gukPaused(r.now) || r.w.npcTakesLocked(clone, 100, r.now) != 100 {
		t.Fatal("a copy inherited the offer")
	}
	r.w.killNPC(clone)
	if r.f.Phase != terms {
		t.Fatal("killing the copy reset the original")
	}
}

func TestGukMiniInBetweenSteps(t *testing.T) {
	r := fightMini(t, gnawtoothRow, 2)
	r.put(1, 0, -3)
	r.next()
	r.due()
	r.put(1, 0, -5)
	r.w.noteGukStepLocked(r.ps[1], r.now.Add(500*time.Millisecond))
	r.put(1, 0, -3)
	r.step(time.Second)
	if r.f.Phase != deathRoll {
		t.Fatal("an interrupted rescue counted")
	}
	r.step(time.Second)
	if r.f.Phase != idleGuk {
		t.Fatal("new continuous second did not count")
	}

	r = fightMini(t, devoutRow, 1)
	r.next()
	r.due()
	r.put(0, 1, 2)
	r.w.noteGukStepLocked(r.ps[0], r.now.Add(500*time.Millisecond))
	r.put(0, 0, 2)
	r.due()
	if r.ps[0].HP != 8000 {
		t.Fatal("out and back evaded the spores")
	}
}

func TestGukMiniTargetFloorAndSight(t *testing.T) {
	r := fightMini(t, invokerRow, 4)
	r.put(1, 4, 0)
	r.at(2, gukSpot{1000, 55, 1000})
	r.put(3, 0, 25)
	r.w.SetGround(sightGround{wallAt(1002)})
	r.next()
	if r.f.Origin != playerSpot(r.ps[0]) {
		t.Fatal("target was beyond the wall, on another floor or too far")
	}
	r.due()
	if r.ps[0].HP != 8000 || r.ps[1].HP != 10000 || r.ps[2].HP != 10000 || r.ps[3].HP != 10000 {
		t.Fatal("area hit crossed a floor or wall")
	}
}

func TestGukMiniFollowersFightWithoutSolving(t *testing.T) {
	r := fightMini(t, templarRow, 1)
	r.next()
	p, b, w := r.ps[0], r.b, r.w
	m := &NPC{ServerID: w.allocFreeIDLocked(), Owner: p.ServerID, World: 14, Instance: b.Instance, Level: 60, HP: 1000, MaxHP: 1000, X: p.X, Y: p.Y, Z: p.Z}
	m.merc = &mercState{npc: m, owner: p, body: &Player{Level: 60, HP: 1000, MaxHP: 1000}}
	w.putNPCLocked(m)
	w.SpatialIndex.Insert(m.ServerID, m.X, m.Z)
	w.mercDamageLocked(m.merc, b, 100, numberMelee, r.now)
	if b.HP != 9975 {
		t.Fatalf("shield ignored a mercenary's frontal swing: %d", b.HP)
	}
	r.move(m, npcSpot(b).ahead(b.Facing, -2))
	w.mercDamageLocked(m.merc, b, 100, numberMelee, r.now)
	if b.HP != 9875 || r.f.Phase != shieldTurn {
		t.Fatal("helper broke the shield")
	}
	c := miniByRow(t, w, r.in, captainRow)
	w.addThreatLocked(c, p.ServerID, 100)
	w.encounterSystem(c.gukMini.Next)
	w.mercDamageLocked(m.merc, c, 700, numberMelee, c.gukMini.Started)
	if c.HP != 9300 || c.gukMini.Phase != threeBeats || c.gukMini.Check != 400 {
		t.Fatal("mercenary passed the player check")
	}
}
