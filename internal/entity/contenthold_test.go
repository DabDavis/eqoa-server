package entity

import (
	"net"
	"testing"
	"time"

	"github.com/eqoa/server/internal/content"
	"github.com/eqoa/server/internal/session"
)

// lock makes locks of one locked pack what is locked, for the test.
func lock(t *testing.T, locks ...content.Lock) {
	t.Helper()
	for i := range locks {
		locks[i].Pack = "test"
	}
	content.Use(content.Make([]content.Pack{{Name: "test", Title: "The Test Pack", Locked: true}}, locks))
	t.Cleanup(func() { content.Use(nil) })
}

// At a locked level cap experience makes no level and goes whole to the class
// masteries, as at 60: the same points from the same experience, to the shard's
// whole cap. Opened, the levels go on; bypassed, they never stopped. The
// control: with nothing locked a level 50 levels.
func TestALockedLevelCapSendsExperienceToMastery(t *testing.T) {
	w := NewWorld()
	mgr := session.NewManager()
	w.SessionManager = mgr
	sess := mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 9), Port: 7000}, 1, 1, 1, 2, true)
	at := func(id EntityID, level int) *Player {
		p := &Player{ServerID: id, CharServerID: uint32(id), Name: "Tester", Level: level, HP: 1000, MaxHP: 1000}
		w.Players[id] = p
		return p
	}
	award := func(p *Player, xp int) {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.awardXP(sess, p, xp)
	}
	const xp = 5_000_000
	free := at(1, 50)
	award(free, 200_000_000)
	if free.Level != 51 {
		t.Fatalf("the control: level %d, want 51", free.Level)
	}
	top := at(2, 60)
	award(top, xp)

	lock(t, content.Lock{Kind: content.Level, Ref: 50})
	p := at(3, 50)
	award(p, xp)
	if p.Level != 50 || p.Mastery.Points != top.Mastery.Points || p.Mastery.Points == 0 || p.XPInLevel != 0 {
		t.Fatalf("at the cap: level %d, xp %d, %d points; a 60 made %d", p.Level, p.XPInLevel, p.Mastery.Points, top.Mastery.Points)
	}
	// through the cap in one award: it stops there, the rest is mastery's
	q := at(4, 49)
	award(q, 400_000_000)
	if q.Level != 50 || q.XPInLevel != 0 {
		t.Errorf("past the cap in one award: level %d, %d in it", q.Level, q.XPInLevel)
	}
	if LevelCap(false) != 50 || CheckLevel(51) == nil || CheckLevel(50) != nil {
		t.Errorf("a level set: cap %d, 51 %v, 50 %v", LevelCap(false), CheckLevel(51), CheckLevel(50))
	}
	// one already past it keeps its level and earns mastery
	past := at(5, 55)
	award(past, xp)
	if past.Level != 55 || past.Mastery.Points != top.Mastery.Points {
		t.Errorf("past the cap: level %d, %d points", past.Level, past.Mastery.Points)
	}

	content.SetBypass(6, 1, true)
	defer content.SetBypass(6, 1, false)
	gm := at(6, 50)
	award(gm, 200_000_000)
	if gm.Level != 51 {
		t.Errorf("bypassed: level %d, want 51", gm.Level)
	}

	content.Use(nil)
	award(p, 200_000_000)
	if p.Level != 51 {
		t.Errorf("the pack opened: level %d, want 51", p.Level)
	}
}

// A locked NPC is in no view and attacks no one, comes back at the unlock, and
// one locked while fighting or dead goes only after it. Its neighbour, the
// control, is never touched.
func TestALockedNPCStandsOutOfTheWorld(t *testing.T) {
	f := newAggroFix(t, 10)
	a := f.npc(2001, "sand giant", 11, creationBody, 1010, 1000)
	b := f.npc(2002, "sand giant", 11, creationBody, 1000, 1010)
	lock(t, content.Lock{Kind: content.NPC, Ref: 2001})
	if held, changed, pending := f.w.ApplyContent(); held != 1 || changed != 1 || pending != 0 {
		t.Fatalf("locked: %d held, %d changed, %d pending", held, changed, pending)
	}
	if f.inView(a) || !f.inView(b) || !f.w.ContentHeld(2001) {
		t.Fatalf("in view: locked %v, the control %v", f.inView(a), f.inView(b))
	}
	f.look()
	if f.attacks(a) || !f.attacks(b) {
		t.Errorf("attacks: locked %v, the control %v", f.attacks(a), f.attacks(b))
	}
	content.Use(nil)
	if held, changed, _ := f.w.ApplyContent(); held != 0 || changed != 1 || !f.inView(a) {
		t.Fatalf("unlocked: %d held, %d changed, in view %v", held, changed, f.inView(a))
	}

	// b is fighting: it stays until it is not
	lock(t, content.Lock{Kind: content.NPC, Ref: 2002})
	if held, _, pending := f.w.ApplyContent(); held != 0 || pending != 1 || !f.inView(b) {
		t.Fatalf("fighting: %d held, %d pending, in view %v", held, pending, f.inView(b))
	}
	if n := f.w.SettleContent(time.Now()); n != 0 {
		t.Fatalf("settled %d out of a fight", n)
	}
	f.w.mu.Lock()
	b.Threats, b.CurrentEnemy = nil, 0
	f.w.mu.Unlock()
	if n := f.w.SettleContent(time.Now().Add(time.Hour)); n != 1 || f.inView(b) {
		t.Fatalf("after its fight: settled %d, in view %v", n, f.inView(b))
	}

	// a dead one keeps its corpse; its next life is held
	content.Use(nil)
	f.w.ApplyContent()
	f.w.mu.Lock()
	b.Dead, b.HP = true, 0
	f.w.mu.Unlock()
	lock(t, content.Lock{Kind: content.NPC, Ref: 2002})
	if held, _, pending := f.w.ApplyContent(); held != 0 || pending != 1 {
		t.Fatalf("dead: %d held, %d pending", held, pending)
	}
	f.w.mu.Lock()
	f.w.respawnNPCLocked(b)
	f.w.mu.Unlock()
	if !f.w.ContentHeld(2002) || f.inView(b) {
		t.Fatalf("its next life: held %v, in view %v", f.w.ContentHeld(2002), f.inView(b))
	}
}

// No move takes a character into a locked world; one inside is found for the
// sweep and may still move about it; a bypassed one goes.
func TestALockedWorldIsNotEntered(t *testing.T) {
	f := newAggroFix(t, 10)
	lock(t, content.Lock{Kind: content.World, Ref: 3})
	if _, _, _, ok := f.w.BeginWarp(f.p.ServerID, 3); ok {
		t.Error("warped into a locked world")
	}
	if _, _, _, ok := f.w.BeginWarp(f.p.ServerID, 1); !ok {
		t.Error("the control: an open world refused")
	}
	if got := f.w.PlayersInLockedWorlds(); len(got) != 0 {
		t.Errorf("in locked worlds: %v", got)
	}
	f.w.mu.Lock()
	f.p.World = 3
	f.w.mu.Unlock()
	if got := f.w.PlayersInLockedWorlds(); len(got) != 1 || got[0] != f.p.ServerID {
		t.Errorf("in locked worlds: %v", got)
	}
	content.SetBypass(f.p.CharServerID, 1, true)
	defer content.SetBypass(f.p.CharServerID, 1, false)
	if got := f.w.PlayersInLockedWorlds(); len(got) != 0 {
		t.Errorf("a bypassed one is swept: %v", got)
	}
}
