package entity

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// A won Heroic Raid's close and its lock to those in the fight (raidclose.go).

// wonRig is a mythic rig whose instance's boss is dead: the first in players of its group fought him, the others never
// went in. loot and known are what its loot answers.
type wonRig struct {
	*mythicRig
	t     *testing.T
	inst  uint32
	boss  EntityID
	loot  RaidLoot
	known bool
}

func newWonRig(t *testing.T, players, in int) *wonRig {
	t.Helper()
	r := &wonRig{mythicRig: newMythic(t, players), t: t, loot: RaidLootDone, known: true}
	r.group(r.ps...)
	for i := 0; i < in; i++ {
		r.inst = r.enter(t, i)
	}
	boss := r.mythicRig.boss(t, r.inst)
	r.boss = boss.ServerID
	r.w.SetRaidLoot(func(id EntityID) (RaidLoot, bool) {
		if id != r.boss {
			t.Errorf("asked of the loot of %d, not the boss %d", id, r.boss)
		}
		return r.loot, r.known
	})
	r.pull(boss, r.ps[0])
	r.w.mu.Lock()
	boss.HP = 0
	r.w.killNPC(boss)
	r.w.mu.Unlock()
	r.step(100 * time.Millisecond)
	if st := r.state(t, r.inst); !st.Completed {
		t.Fatalf("not won: %+v", st)
	}
	return r
}

// look runs the dungeons' look once a second over d.
func (r *wonRig) look(d time.Duration) {
	for end := r.now.Add(d); r.now.Before(end); {
		r.now = r.now.Add(time.Second)
		r.w.mu.Lock()
		r.w.dungeonsSystem(r.now)
		r.w.mu.Unlock()
	}
}

func (r *wonRig) leave(is ...int) {
	r.t.Helper()
	for _, i := range is {
		if why, ok := r.w.DungeonLeave(r.ss[i]); !ok {
			r.t.Fatalf("%s could not leave: %s", r.ps[i].Name, why)
		}
		r.land()
	}
}

func (r *wonRig) open() bool { return r.w.InstanceOpen(r.inst) }

func (r *wonRig) want(open bool, when string) {
	r.t.Helper()
	if r.open() != open {
		r.t.Fatalf("%s: the instance open %v, want %v", when, r.open(), open)
	}
}

func (r *wonRig) told(i int, part string) int {
	n := 0
	for _, l := range redLines(r.ss[i]) {
		if strings.Contains(l, part) {
			n++
		}
	}
	return n
}

// logOut takes player i out of the world; the func it returns puts it back as it was.
func (r *wonRig) logOut(i int) func() {
	p := r.ps[i]
	r.w.mu.Lock()
	delete(r.w.Players, p.ServerID)
	r.w.mu.Unlock()
	return func() {
		r.w.mu.Lock()
		r.w.Players[p.ServerID] = p
		r.w.mu.Unlock()
	}
}

// Everyone leaving closes it at the next look, and the next entry opens a new one with its boss up; not before the last
// has left, while a roll is on, or while a won item waits for its winner.
func TestWonRaidClosesOnceEveryoneHasLeft(t *testing.T) {
	r := newWonRig(t, 3, 3)
	r.loot = RaidLootRolling
	r.leave(0, 1)
	r.look(5 * time.Second)
	r.want(true, "one still in it")
	r.leave(2)
	r.look(5 * time.Second)
	r.want(true, "a roll on")
	r.loot = RaidLootWaits
	r.look(5 * time.Second)
	r.want(true, "a won item waiting")
	r.loot = RaidLootDone
	r.look(time.Second)
	r.want(false, "everyone out, the loot done")
	if n := r.told(1, "has reset"); n != 1 {
		t.Fatalf("told it reset %d times", n)
	}
	r.w.mu.Lock()
	gone := r.w.takeRaidCorpsesLocked()
	again := r.w.takeRaidCorpsesLocked()
	r.w.mu.Unlock()
	if len(gone) != 1 || gone[0] != r.boss || len(again) != 0 {
		t.Fatalf("corpses told gone: %v, then %v; want the boss %d once", gone, again, r.boss)
	}
	inst := r.enter(t, 0)
	if b := r.mythicRig.boss(t, inst); inst == r.inst || b.Dead || b.HP != b.MaxHP {
		t.Fatalf("the next entry: instance %d (was %d), boss dead %v at %d", inst, r.inst, b.Dead, b.HP)
	}
}

// Without everyone leaving it closes five minutes after its last roll, sending out whoever is in it; each line told
// once. Loot that cannot answer puts nothing off for good.
func TestWonRaidClosesAfterItsRolls(t *testing.T) {
	r := newWonRig(t, 2, 2)
	r.loot = RaidLootRolling
	r.look(10 * time.Minute)
	r.want(true, "a roll on")
	if n := r.told(0, "resets in"); n != 0 {
		t.Fatalf("told of the close %d times with a roll on", n)
	}
	r.loot = RaidLootWaits
	r.look(time.Second)
	if n := r.told(0, "Mythic Lord Nagafen resets in 5 minutes"); n != 1 {
		t.Fatalf("told of the five minutes %d times", n)
	}
	r.look(RaidCloseAfter - raidCloseWarn - time.Second)
	if n := r.told(0, "resets in 1 minute."); n != 0 {
		t.Fatal("the last warning came early")
	}
	r.look(time.Second)
	if n := r.told(0, "resets in 1 minute."); n != 1 {
		t.Fatalf("the last warning told %d times", n)
	}
	r.look(raidCloseWarn - time.Second)
	r.want(true, "a second short")
	r.known = false
	r.look(3 * time.Second)
	r.want(true, "the loot not answering")
	r.known = true
	r.look(time.Second)
	r.want(false, "five minutes after the rolls")
	for _, part := range []string{"resets in 5 minutes", "resets in 1 minute.", "has reset"} {
		if n := r.told(1, part); n != 1 {
			t.Fatalf("%q told %d times", part, n)
		}
	}
	r.look(dungeonsGrace + 2*time.Second)
	r.land()
	for _, p := range r.ps {
		if p.World != 0 {
			t.Fatalf("%s is still in world %d", p.Name, p.World)
		}
	}
}

// Only the way out closes it early: not a move out (a respawn at a bind point), and not while a fighter logged out in
// it. A player on the way back in, or back in and then logged out, holds it open too.
func TestWonRaidEarlyCloseNeedsTheWayOut(t *testing.T) {
	t.Run("moved out", func(t *testing.T) {
		r := newWonRig(t, 2, 2)
		for _, p := range r.ps {
			r.w.PlaceRespawn(p.ServerID, 5520, 132, 4016, 0)
		}
		r.look(RaidCloseAfter - time.Second)
		r.want(true, "no one used the way out")
		if got := r.enter(t, 1); got != r.inst {
			t.Fatalf("a fighter went back to instance %d, not %d", got, r.inst)
		}
		r.leave(1)
		r.look(time.Second)
		r.want(false, "the last one used it")
	})
	t.Run("logged out in it", func(t *testing.T) {
		r := newWonRig(t, 2, 2)
		back := r.logOut(1)
		r.leave(0)
		r.look(time.Minute)
		r.want(true, "a fighter logged out in it")
		back()
		r.leave(1)
		r.look(time.Second)
		r.want(false, "it came back and left")
	})
	t.Run("logged out in it for good", func(t *testing.T) {
		r := newWonRig(t, 2, 2)
		r.logOut(1)
		r.leave(0)
		r.look(RaidCloseAfter + time.Second)
		r.want(false, "its time up")
	})
	t.Run("logged out after leaving", func(t *testing.T) {
		r := newWonRig(t, 2, 2)
		r.leave(1)
		r.logOut(1)
		r.leave(0)
		r.look(time.Second)
		r.want(false, "everyone left")
	})
	t.Run("on the way back in", func(t *testing.T) {
		r := newWonRig(t, 2, 2)
		r.leave(0, 1)
		if why, ok := r.w.DungeonEnterVia(r.ss[0], EncounterMythicNagafen, HeroicRaidBoardName, r.now); !ok {
			t.Fatal(why)
		}
		r.look(2 * time.Second)
		r.want(true, "one on the way in")
		r.land()
		r.look(dungeonsGrace + 2*time.Second)
		r.logOut(0)
		r.look(2 * time.Second)
		r.want(true, "back in it, then logged out")
	})
}

// Once he is dead only those in the fight go in, by the board, a GM's summon or an add; the roster takes no changes. A
// fighter out of the party stays, and may go back in.
func TestWonRaidIsItsFightersAlone(t *testing.T) {
	r := newWonRig(t, 4, 3)
	r.loot = RaidLootRolling
	const late = 3
	if why, ok := r.w.DungeonEnterVia(r.ss[late], EncounterMythicNagafen, HeroicRaidBoardName, r.now); ok || !strings.Contains(why, "Only the players who were in the fight") {
		t.Fatalf("one not in the fight at the board: %q, %v", why, ok)
	}
	if why, ok := r.w.JoinInstanceOf(r.ps[late].ServerID, r.ps[0].ServerID, true); ok || !strings.Contains(why, "Only the players who were in the fight") {
		t.Fatalf("one not in the fight summoned: %q, %v", why, ok)
	}
	if why := r.w.DungeonAddMember(r.ss[0], r.ps[late].Name, 0); why != instLineRaidWon {
		t.Fatalf("one not in the fight added: %q", why)
	}
	if why := r.w.DungeonRemoveMember(r.ss[0], r.ps[1].Name, 0, r.now); why != instLineRaidWon {
		t.Fatalf("a fighter taken out: %q", why)
	}
	r.w.mu.Lock()
	r.w.leaveGroupLocked(r.ps[2])
	r.w.mu.Unlock()
	r.look(3 * dungeonsGrace)
	r.land()
	if r.ps[2].World != 18 || r.ps[2].Instance != r.inst {
		t.Fatalf("a fighter out of the party was sent out: world %d instance %d", r.ps[2].World, r.ps[2].Instance)
	}
	r.leave(2)
	if got := r.enter(t, 2); got != r.inst {
		t.Fatalf("a fighter out of the party went back to %d, not %d", got, r.inst)
	}
	r.loot = RaidLootDone
	r.look(RaidCloseAfter + time.Second)
	r.want(false, "its time up")
	r.look(dungeonsGrace + 2*time.Second)
	r.land() // those still in it, sent out
	fresh := r.enter(t, 0)
	if got := r.enter(t, late); got != fresh || got == r.inst {
		t.Fatalf("the one refused went into %d, not the new %d", got, fresh)
	}
}

// A kill's loot is told its fighters, and only they have seats; a party's member standing on the same spot of another
// copy has none. A master looter not in the fight leaves the loot to need before greed.
func TestRaidKillLootIsItsFightersAlone(t *testing.T) {
	for _, c := range []struct {
		name       string
		rule, want LootRule
		leaderIn   bool
	}{
		{"need before greed", LootNeedGreed, LootNeedGreed, true},
		{"its master looter in the fight", LootMaster, LootMaster, true},
		{"its master looter not in the fight", LootMaster, LootNeedGreed, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newMythic(t, 3)
			r.group(r.ps...)
			inst := r.enter(t, 0)
			r.enter(t, 1)
			boss := r.boss(t, inst)
			r.pull(boss, r.ps[0])
			var heard []KillCredit
			r.w.OnKill(func(k KillCredit) { heard = append(heard, k) })
			r.w.mu.Lock()
			g := r.w.groups[r.ps[0].GroupID]
			g.flagged, g.rules.loot = true, c.rule
			if !c.leaderIn {
				g.Members[0], g.Members[2] = g.Members[2], g.Members[0]
			}
			other := r.ps[2]
			other.World, other.Instance, other.X, other.Z = boss.World, inst+1, boss.X, boss.Z
			boss.HP = 0
			r.w.killNPC(boss)
			r.w.creditKillLocked(r.ss[0], r.ps[0], boss)
			r.w.mu.Unlock()
			if len(heard) != 1 || heard[0].Raid == nil {
				t.Fatalf("heard %+v", heard)
			}
			k := heard[0]
			in := func(m map[uint32]bool) bool {
				return len(m) == 2 && m[r.ps[0].CharServerID] && m[r.ps[1].CharServerID]
			}
			chars := func(seats []RaidSeat) map[uint32]bool {
				m := map[uint32]bool{}
				for _, s := range seats {
					m[s.ServerID] = true
				}
				return m
			}
			if !in(k.Fought) || !in(chars(k.Raid.Seats)) || !in(chars(k.Raid.Members)) {
				t.Fatalf("fought %v, seats %+v, members %+v: want the first two", k.Fought, k.Raid.Seats, k.Raid.Members)
			}
			if k.Raid.Rule != c.want {
				t.Fatalf("its rule is %s, want %s", k.Raid.Rule, c.want)
			}
		})
	}
}

// A restart that keeps the sessions keeps a won raid's fighters and its time; a file from before them locks no one out.
func TestWonRaidKeepRestart(t *testing.T) {
	r := newWonRig(t, 3, 2)
	r.look(2 * time.Minute)
	b, err := json.Marshal(r.w.KeepDungeons(r.now))
	if err != nil {
		t.Fatal(err)
	}
	var k KeptDungeons
	if err := json.Unmarshal(b, &k); err != nil {
		t.Fatal(err)
	}
	left := k.Insts[0].CloseAt.Sub(r.now)
	if left <= 2*time.Minute || left >= RaidCloseAfter || len(k.Insts[0].Fought) != 2 {
		t.Fatalf("kept: %v left, fighters %v", left, k.Insts[0].Fought)
	}
	start := func(k KeptDungeons) *wonRig {
		r2 := &wonRig{mythicRig: newMythic(t, 3), t: t, inst: r.inst}
		r2.now = r.now
		r2.group(r2.ps...)
		r2.w.mu.Lock()
		k.Insts[0].Group = r2.ps[0].GroupID
		r2.w.mu.Unlock()
		r2.w.RestoreDungeons(&k)
		return r2
	}
	old := k
	old.Insts = append([]KeptDungeonInst(nil), k.Insts...)
	old.Insts[0].Fought = nil

	r2 := start(k)
	if why, ok := r2.w.DungeonEnterVia(r2.ss[2], EncounterMythicNagafen, HeroicRaidBoardName, r2.now); ok {
		t.Fatalf("one not in the fight went in after the restart: %q", why)
	}
	if got := r2.enter(t, 1); got != r.inst {
		t.Fatalf("a fighter went to %d after the restart, not %d", got, r.inst)
	}
	r2.look(left - time.Second)
	r2.want(true, "a second short, over the restart")
	r2.look(time.Second)
	r2.want(false, "its time up, over the restart")
	if n := r2.told(1, "resets in 5 minutes"); n != 0 {
		t.Fatal("the five minutes were told again")
	}

	if got := start(old).enter(t, 2); got != r.inst {
		t.Fatalf("with no fighters kept, a party's member went to %d, not %d", got, r.inst)
	}
}

// Before he is dead nothing here closes it: an empty instance waits for CloseAfter.
func TestUnwonRaidIsNotClosedEarly(t *testing.T) {
	r := newMythic(t, 1)
	inst := r.enter(t, 0)
	w := &wonRig{mythicRig: r, t: t, inst: inst}
	w.leave(0)
	w.look(RaidCloseAfter + time.Minute)
	w.want(true, "empty, its boss up")
	if got := r.enter(t, 0); got != inst {
		t.Fatalf("back to instance %d, not %d", got, inst)
	}
}
