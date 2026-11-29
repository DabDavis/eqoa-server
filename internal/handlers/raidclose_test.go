package handlers

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// A won Heroic Raid's loot (entity/raidclose.go): how far it has got, and its fighters' alone.

// What the World is told of a boss's loot: rolling from the kill until its last roll ends, then waiting while a won
// item is on the corpse for its winner, then done. Never a wait for the loot's lock.
func TestRaidLootStateFollowsTheRolls(t *testing.T) {
	r := newRaidLootRig(t, 2)
	r.item("Fine Steel Sword", 1, 12, 0, 5, 0, 1)
	r.item("Ring of Vox", 1, 7, 1, 0, 0, 1)
	boss := r.f.npc.ServerID
	want := func(state entity.RaidLoot, when string) {
		t.Helper()
		if got, ok := r.f.h.raidLootState(boss); !ok || got != state {
			t.Fatalf("%s: %d, %v; want %d", when, got, ok, state)
		}
	}
	want(entity.RaidLootDone, "no kill")
	k := entity.KillCredit{NPCID: boss, Died: r.f.npc.DeathTime}
	r.f.h.raids.kills.Store(boss, k)
	want(entity.RaidLootRolling, "a kill heard and not rolled")
	r.f.h.raids.kills.Delete(boss)

	full := sessionInvList(r.sess[1])
	for i := 0; i < invListCap; i++ {
		full.add(90000+i, 1, 1, 1)
	}
	r.kill(entity.LootNeedGreed)
	want(entity.RaidLootRolling, "two rolls on")
	sword, ring := r.rollOf("Fine Steel Sword"), r.rollOf("Ring of Vox")
	r.dice = []int{40, 50}
	r.f.h.RaidRollChoice(r.sess[0], sword.id, rollNeed)
	r.f.h.RaidRollChoice(r.sess[1], sword.id, rollPass)
	want(entity.RaidLootRolling, "one roll on")
	r.f.h.RaidRollChoice(r.sess[1], ring.id, rollGreed)
	r.f.h.RaidRollChoice(r.sess[0], ring.id, rollPass)
	want(entity.RaidLootWaits, "the ring waiting for a full pack")

	ls := r.f.h.loots()
	ls.mu.Lock()
	_, ok := r.f.h.raidLootState(boss)
	ls.mu.Unlock()
	if ok {
		t.Fatal("it answered with the loot's lock held")
	}

	r.now = r.now.Add(raidHoldFor)
	r.f.h.RaidTick(r.now)
	want(entity.RaidLootDone, "the claim over")
}

// A Heroic Raid's corpse opens for its fighters, in the killer's group or not, and for no one else: not a member of the
// group, not one the kill counted for, and not once any other corpse would be anyone's. Over a keep restart too.
func TestAHeroicRaidsCorpseIsItsFightersAlone(t *testing.T) {
	r := newRightsRig(t, 2)
	died := r.npc.DeathTime
	r.groups[r.player], r.groups[r.groupMate] = 7, 7
	r.h.heardKillRight(entity.KillCredit{NPCID: r.npc.ServerID, Died: died, Group: 7, OpenAt: died.Add(6 * time.Minute),
		Fought: map[uint32]bool{r.player.CharServerID: true, r.outsider.CharServerID: true},
		Players: []entity.KillPlayer{{ServerID: r.player.CharServerID, Name: r.player.Name},
			{ServerID: r.groupMate.CharServerID, Name: r.groupMate.Name}}})
	check := func(when string) {
		t.Helper()
		for _, at := range []time.Duration{0, 10 * time.Minute} {
			r.now = died.Add(at)
			if !r.h.mayLoot(r.player, r.npc.ServerID, died) || !r.h.mayLoot(r.outsider, r.npc.ServerID, died) {
				t.Fatalf("%s, after %v: a fighter may not open it", when, at)
			}
			if r.h.mayLoot(r.groupMate, r.npc.ServerID, died) {
				t.Fatalf("%s, after %v: one of the killer's group not in the fight may open it", when, at)
			}
			if got := r.h.corpseConLine(r.other, r.npc, time.Time{}); got != "This corpse is yours alone." {
				t.Fatalf("%s, after %v: a fighter is told %q", when, at, got)
			}
			if got := r.h.corpseConLine(r.mate, r.npc, time.Time{}); got != "This corpse belongs to another player or group." {
				t.Fatalf("%s, after %v: one not in the fight is told %q", when, at, got)
			}
		}
	}
	check("at the kill")
	if got := r.h.killCharsOf(r.npc.ServerID, &corpse{died: died}); len(got) != 1 || got[0] != r.player.CharServerID {
		t.Fatalf("the kill's characters %v, want the one fighter", got)
	}

	prev := keepWindows.Swap(r.h)
	t.Cleanup(func() { keepWindows.Store(prev) })
	b, err := json.Marshal(KeepCorpses())
	if err != nil {
		t.Fatal(err)
	}
	var kept []KeptCorpse
	if err := json.Unmarshal(b, &kept); err != nil {
		t.Fatal(err)
	}
	r.h.killRights.Delete(r.npc.ServerID)
	if n := RestoreCorpsesAs(kept, nil); n != 1 {
		t.Fatalf("%d corpses restored", n)
	}
	check("after a restart")
}

// A Heroic Raid's master looter gives to its fighters alone, over a keep restart too; any other raid's may give to one
// who joined since (the control).
func TestAHeroicRaidsMasterLooterGivesToItsFightersAlone(t *testing.T) {
	for _, heroic := range []bool{true, false} {
		r := newRaidLootRig(t, 3)
		r.item("Fine Steel Sword", 1, 12, 0, 5, 0, 1)
		seat := func(i int) entity.RaidSeat {
			return entity.RaidSeat{ServerID: r.p[i].CharServerID, Name: r.p[i].Name, Level: 50}
		}
		k := entity.KillCredit{NPCID: r.f.npc.ServerID, Died: r.f.npc.DeathTime, Raid: &entity.RaidKill{Group: 1,
			Rule: entity.LootMaster, Leader: seat(0), Seats: []entity.RaidSeat{seat(0), seat(1)}, Members: []entity.RaidSeat{seat(0), seat(1)}}}
		if heroic {
			k.Fought = map[uint32]bool{r.p[0].CharServerID: true, r.p[1].CharServerID: true}
		}
		r.f.h.heardRaidKill(k)
		r.f.h.takeRaidKills()
		want := 3
		if heroic {
			want = 2
		}
		names := func() int {
			ls := r.f.h.loots()
			ls.mu.Lock()
			defer ls.mu.Unlock()
			return len(r.f.h.masterCandidatesLocked(ls.corpses[r.f.npc.ServerID].raid))
		}
		if got := names(); got != want {
			t.Fatalf("heroic %v: %d to give to, want %d", heroic, got, want)
		}
		ls := r.f.h.loots()
		ls.mu.Lock()
		b, err := json.Marshal(keepRaid(ls, ls.corpses[r.f.npc.ServerID], r.now))
		var kept KeptRaidCorpse
		if err == nil {
			err = json.Unmarshal(b, &kept)
		}
		if err == nil {
			c := &corpse{died: r.f.npc.DeathTime, items: []database.CharInventoryEntry{}}
			ls.corpses[r.f.npc.ServerID] = c
			restoreRaid(ls, r.f.npc.ServerID, c, &kept, r.now)
		}
		ls.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		if got := names(); got != want {
			t.Fatalf("heroic %v, after a restart: %d to give to, want %d", heroic, got, want)
		}
	}
}
