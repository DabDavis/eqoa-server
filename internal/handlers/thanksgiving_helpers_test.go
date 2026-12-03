package handlers

import (
	"net"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// Everyone on the King's kill step who helped kill him gets it, whichever group made the most
// damage (Heirloom, 2026-12-01: two players fought him on step 5, another group got the kill,
// and both were put back to step 4 with his Stuffing in reach). Real hits, a real death, the
// quest engine's own queue, then the put-back's look:
//   - Champion makes the most damage: credited as ever;
//   - Fighter, alone against that, hits him: step 6;
//   - Mate, in Fighter's group beside him, never hits: step 6, as a credited group's member;
//   - Distant, in Fighter's group but out of reach and alive: not counted;
//   - Watcher stands beside him and does nothing: not counted (the control);
//   - Early hits him on step 4: stays on step 4 (the kill counts on its own step alone).
//
// The two not counted wait on step 5 while his corpse lies, whose Stuffing would do it
// (turkeyKill), and are put back once it is gone; the helpers are past it and stay. The corpse
// is the credited group's until it opens to anyone, as before.
func TestThanksgivingEveryHelperGetsTheKing(t *testing.T) {
	f, _ := holidayTestFixture(t)
	w := f.tw.w
	loot := NewNPCWindowHandler(f.tw.mgr, f.inv)
	loot.SetGameWorld(w)

	id, _, ok := w.SpawnEventNPCFacing("Turkey King", 0, 25163, 54.094, 15759, 25170, 15759, 0, true)
	king := w.NPCs[id]
	if !ok || king == nil || king.Row() != 197601 || king.NPCType&0x80 != 0 {
		t.Fatalf("no hostile King: %v %+v", ok, king)
	}

	type hero struct {
		p    *entity.Player
		s    *session.Session
		char uint32
	}
	store := database.NewSQLiteCharacterStore(f.db)
	slot := 0
	see := func(s *session.Session) uint32 {
		slot++
		vs := entity.GetOrCreateVisibility(s)
		obj := uint32(100000 + slot)
		vs.ChannelEntity[slot], vs.ChannelObjectID[slot] = king.ServerID, obj
		return obj
	}
	join := func(i int, name string, step int, away float32) hero {
		t.Helper()
		rec := &database.CharacterRecord{CharName: name, AccountID: 10 + i}
		if err := store.Create(rec); err != nil {
			t.Fatal(err)
		}
		f.exec("INSERT INTO charquests(serverid,questid,step) VALUES(?,?,?)", rec.ServerID, turkeyQuest, step)
		p := &entity.Player{ServerID: entity.EntityID(3000 + i), CharServerID: rec.ServerID, Name: name, Level: 60,
			HP: 20000, MaxHP: 20000, X: king.X + 1 + away, Y: king.Y, Z: king.Z}
		s := f.tw.mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 1, byte(i)), Port: 7100 + i}, uint32(50+i), 1, 1, 2, true)
		w.Players[p.ServerID] = p
		s.SetECSEntity(p)
		s.SetInGame(true)
		s.SetCharacterInWorld(true)
		f.qe.Journal(rec.ServerID)
		return hero{p, s, rec.ServerID}
	}
	champion := join(6, "Champion", 5, 0)
	fighter := join(1, "Fighter", 5, 0)
	mate := join(2, "Mate", 5, 2)
	distant := join(3, "Distant", 5, entity.KillShareRange+50)
	watcher := join(4, "Watcher", 5, 1)
	early := join(5, "Early", 4, 0)
	for _, m := range []hero{mate, distant} {
		w.GroupInvite(fighter.s, w.IDSeenBy(fighter.s, m.p))
		w.GroupAccept(m.s, w.IDSeenBy(m.s, fighter.p))
		if m.p.GroupID == 0 || m.p.GroupID != fighter.p.GroupID {
			t.Fatalf("%s is not in Fighter's group (%d, %d)", m.p.Name, m.p.GroupID, fighter.p.GroupID)
		}
	}

	// hit lands blows until one counts, and is the damage it made.
	hit := func(h hero, obj uint32) int {
		t.Helper()
		for i := 0; i < 200; i++ {
			before := king.HP
			w.ProcessAttack(h.s, obj, 0)
			if king.HP < before {
				return before - king.HP
			}
		}
		t.Fatalf("%s never hurt the King", h.p.Name)
		return 0
	}
	most := max(hit(fighter, see(fighter.s)), hit(early, see(early.s)))
	obj := see(champion.s)
	for made := 0; made <= 3*most; {
		made += hit(champion, obj)
	}
	king.HP = 1
	hit(champion, obj)
	if !king.Dead {
		t.Fatal("the King lives")
	}

	step := func(h hero) int {
		t.Helper()
		var n int
		if err := f.db.QueryRow("SELECT step FROM charquests WHERE serverid=? AND questid=?", h.char, turkeyQuest).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for end := time.Now().Add(10 * time.Second); step(champion) != 6; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the most damage's own player is at step %d", step(champion))
		}
	}
	f.qe.mu.Lock() // killed holds it for the whole kill
	f.qe.mu.Unlock()

	// the event over, as the put-back finds it: no run, and no King standing
	at := time.Now()
	look := func(when string, want map[string]int) {
		t.Helper()
		at = at.Add(time.Hour)
		f.qe.checkStranded(at)
		f.qe.checkStranded(at.Add(strandGrace + time.Second))
		for _, h := range []hero{champion, fighter, mate, distant, watcher, early} {
			if got := step(h); got != want[h.p.Name] {
				t.Errorf("%s: %s is at step %d, want %d", when, h.p.Name, got, want[h.p.Name])
			}
		}
	}
	look("his corpse lying", map[string]int{"Champion": 6, "Fighter": 6, "Mate": 6, "Distant": 5, "Watcher": 5, "Early": 4})

	// the corpse's rule is as it was: the credited group's, then anyone's
	if !loot.mayLoot(champion.p, king.ServerID, king.DeathTime) || loot.mayLoot(fighter.p, king.ServerID, king.DeathTime) {
		t.Error("the corpse is not the credited group's alone at first")
	}
	loot.lootNow = func() time.Time { return king.DeathTime.Add(8 * time.Minute) }
	if !loot.mayLoot(fighter.p, king.ServerID, king.DeathTime) {
		t.Error("the corpse did not open to a helper in time")
	}

	// gone unlooted: the two not counted are put back, the helpers are not
	king.CorpseGone = time.Now()
	look("his corpse gone", map[string]int{"Champion": 6, "Fighter": 6, "Mate": 6, "Distant": 4, "Watcher": 4, "Early": 4})
}
