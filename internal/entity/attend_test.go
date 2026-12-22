package entity

import (
	"net"
	"testing"
	"time"

	"github.com/eqoa/server/internal/session"
)

func attendRig(t *testing.T, minutes int, block bool) (*World, func(EntityID, string) *Player) {
	t.Helper()
	w := NewWorld()
	if err := w.SetAFKRule(AFKRule{Minutes: minutes, BlockLoot: block}); err != nil {
		t.Fatal(err)
	}
	return w, func(id EntityID, name string) *Player {
		p := &Player{ServerID: id, Name: name, Level: 50, HP: 100, MaxHP: 100, CharServerID: uint32(id), AccountID: int(id)}
		w.Players[id] = p
		return p
	}
}

// What is a sign of a player there: its own walk past attendMove. A shuffle on
// the spot, however long, and the server's own move are none.
func TestAWalkAttendsAShuffleDoesNot(t *testing.T) {
	w, mk := attendRig(t, 10, true)
	p := mk(1, "Petter")
	start := time.Now()
	report := func(x float32, at time.Duration) {
		before := [3]float32{p.X, p.Y, p.Z}
		p.X = x
		w.attendMovedLocked(p, before, start.Add(at))
	}
	away := func(at time.Duration) bool { return w.unattendedLocked(p, start.Add(at)) }
	report(0, 0)
	for m := range 12 { // a macro's stick: 4 out, 4 back
		report(4, time.Duration(m)*time.Minute)
		report(-4, time.Duration(m)*time.Minute+time.Second)
	}
	if !away(12 * time.Minute) {
		t.Fatal("a shuffle on the spot counted as there")
	}
	p.X = 500 // a GM's summon
	report(501, 13*time.Minute)
	if !away(13 * time.Minute) {
		t.Fatal("the server's move counted as there")
	}
	for i := range 12 { // a walk, a unit a report
		report(501+float32(i), 14*time.Minute)
	}
	if away(14*time.Minute) || away(23*time.Minute) {
		t.Fatal("a walk did not count as there")
	}
	if !away(24 * time.Minute) {
		t.Fatal("ten minutes after the walk: still there")
	}
	w.SetAFKExempt(map[int]bool{1: true})
	if away(24 * time.Minute) {
		t.Fatal("an exempt account is unattended")
	}
	w.SetAFKExempt(nil)
	w.SetAFKRule(AFKRule{})
	if away(99 * time.Hour) {
		t.Fatal("unattended with the rule off")
	}
	for _, bad := range []int{-1, AFKMinutesMost + 1} {
		if w.SetAFKRule(AFKRule{Minutes: bad}) == nil {
			t.Errorf("%d minutes taken", bad)
		}
	}
}

// The client's own report reaches the rule.
func TestAReportStartsTheClock(t *testing.T) {
	w, mk := attendRig(t, 10, false)
	p := mk(1, "Petter")
	w.SpatialIndex.Insert(p.ServerID, p.X, p.Z)
	at := time.Now()
	w.ApplyClientUpdate(p.ServerID, ClientUpdate{At: at})
	if !p.attend.since.Equal(at) {
		t.Fatalf("since %v, not %v", p.attend.since, at)
	}
}

// Kills that pay a player away are counted, pets' apart from its own; one there
// is not listed, though the kill counts it in the group.
func TestUnattendedPetExperienceIsCounted(t *testing.T) {
	w, mk := attendRig(t, 10, false)
	a, b, c := mk(1, "Mage"), mk(2, "Necro"), mk(3, "Puller")
	now := time.Now()
	a.attend.since, b.attend.since, c.attend.since = now.Add(-30*time.Minute), now.Add(-20*time.Minute), now
	w.mu.Lock()
	pets := &NPC{ServerID: 9001}
	w.tallyPetDamageLocked(pets, a, 60)
	w.tallyDamageLocked(pets, a, 40)
	hand := &NPC{ServerID: 9002}
	w.tallyPetDamageLocked(hand, a, 10)
	w.tallyDamageLocked(hand, a, 90)
	w.countAFKKillLocked(pets, map[*Player]int{a: 100, b: 200, c: 300}, now)
	w.countAFKKillLocked(hand, map[*Player]int{a: 7}, now)
	pets.resetKillCreditLocked()
	if pets.petsKill() {
		t.Error("the pets' damage outlived the fight")
	}
	w.mu.Unlock()
	got := map[string]AFKStretch{}
	for _, s := range w.TakeAFKStretches(time.Time{}) {
		got[s.Name] = s
	}
	if m := got["Mage"]; len(got) != 2 || m.Kills != 2 || m.PetKills != 1 || m.XP != 107 || m.PetXP != 100 || m.Group != 3 || m.GroupAway != 2 {
		t.Fatalf("counted %+v", got)
	}
	if n := len(w.TakeAFKStretches(now.Add(time.Second))); n != 0 {
		t.Fatalf("%d given again with nothing new", n)
	}
	if l := w.AFKNow(now); len(l) != 2 || l[0].Name != "Mage" {
		t.Fatalf("away now: %+v", l)
	}
	// it comes back, and one leaves the world: each given a last time and let go
	a.attend.since = now
	delete(w.Players, b.ServerID)
	if n := len(w.TakeAFKStretches(now.Add(time.Hour))); n != 2 || len(w.afkStretches) != 0 {
		t.Fatalf("%d ended, %d kept", n, len(w.afkStretches))
	}
}

// A real kill's experience comes to the count (awardKillXPLocked).
func TestAKillsExperienceReachesTheCount(t *testing.T) {
	w, mk := attendRig(t, 10, false)
	p := mk(1, "Mage")
	w.SessionManager = session.NewManager()
	sess := w.SessionManager.CreateSession(&net.UDPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 7000}, 1, 1, 1, 2, true)
	sess.SetECSEntity(p)
	p.attend.since = time.Now().Add(-time.Hour)
	npc := &NPC{ServerID: 9001, Name: "orc", Level: 50, Dead: true}
	w.mu.Lock()
	w.tallyPetDamageLocked(npc, p, 50)
	w.awardKillXPLocked(sess, p, npc)
	w.mu.Unlock()
	s := w.TakeAFKStretches(time.Time{})
	if len(s) != 1 || s[0].PetXP != int64(groupExp(50, 50, []int{50})) || s[0].PetKills != 1 {
		t.Fatalf("counted %+v", s)
	}
}

// Held corpses: only with the block on; each counted once, the player told once
// in a while.
func TestUnattendedLootIsHeld(t *testing.T) {
	w, mk := attendRig(t, 10, false)
	p := mk(1, "Mage")
	now := time.Now()
	p.attend.since = now.Add(-11 * time.Minute)
	if _, no := w.AFKLootRefused(p, 5, now, now); no || w.AFKLootHeld(p, now) {
		t.Fatal("held with the block off")
	}
	w.SetAFKRule(AFKRule{Minutes: 10, BlockLoot: true})
	line, no := w.AFKLootRefused(p, 5, now, now)
	if !no || line == "" || !w.AFKLootHeld(p, now) {
		t.Fatal("not held, or not told why")
	}
	for i := range 20 {
		if line, no := w.AFKLootRefused(p, 5, now, now.Add(time.Duration(i)*time.Second)); !no || line != "" {
			t.Fatalf("again: held %v, told %q", no, line)
		}
	}
	w.AFKLootRefused(p, 6, now, now)
	if s := w.TakeAFKStretches(time.Time{}); len(s) != 1 || s[0].Refused != 2 {
		t.Fatalf("counted %+v", s)
	}
	p.attended(now)
	if _, no := w.AFKLootRefused(p, 5, now, now); no {
		t.Fatal("held once it was back")
	}
}
