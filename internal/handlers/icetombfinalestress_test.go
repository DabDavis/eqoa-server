package handlers

import (
	"encoding/binary"
	"sync"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
)

// Let the actual handler create all windows and persist awards. Only the
// world, clock, drop inputs and dice are under the test's control.
func queueIcetombLoot(r *raidLootRig) entity.KillCredit {
	h, b := r.f.h, r.f.npc
	h.raids.once.Do(func() {})
	b.Name = "The Named King"
	var seats []entity.RaidSeat
	for i, p := range r.p {
		r.windows[r.sess[i]] = true
		seats = append(seats, entity.RaidSeat{ServerID: p.CharServerID, Name: p.Name, Class: p.Class, Race: p.Race, Level: p.Level})
	}
	k := entity.KillCredit{NPCName: b.Name, NPCID: b.ServerID, Died: b.DeathTime, LootAfter: r.now.Add(entity.IcetombFinaleDuration),
		Raid: &entity.RaidKill{Group: 1, Rule: entity.LootNeedGreed, Leader: seats[0], Seats: seats, Members: seats}}
	h.heardRaidKill(k)
	return k
}

func TestIcetombFinaleSimultaneousOpens(t *testing.T) {
	r := newRaidLootRig(t, 10)
	h, b := r.f.h, r.f.npc
	const orb = database.IcetombOrbName
	r.item("Frost I", 1, 7, 1, 0, 0, 1)
	r.item("Frost II", 1, 7, 1, 0, 0, 1)
	pat := r.item(orb, 999, -1, 1, 0, 0, 1)
	if _, err := r.f.db.Exec("UPDATE npcitem SET stackleft=1 WHERE patternid=?", pat); err != nil {
		t.Fatal(err)
	}
	for i := 3; i < 6; i++ {
		if _, err := r.f.db.Exec("INSERT INTO npcitem (npcid,stackleft,remainHP,patternid,listnumber) VALUES (?,1,100,?,?)", corpseNPCID, pat, i); err != nil {
			t.Fatal(err)
		}
	}
	k := queueIcetombLoot(r)
	ls := h.loots()
	race := func() {
		var wg sync.WaitGroup
		start := make(chan struct{})
		for _, s := range r.sess {
			wg.Add(1)
			go func() { defer wg.Done(); <-start; h.OpenCorpse(s, b) }()
		}
		for i := 0; i < 3; i++ {
			wg.Add(1)
			go func() { defer wg.Done(); <-start; h.takeRaidKills() }()
		}
		close(start)
		wg.Wait()
	}
	r.now = k.LootAfter.Add(-time.Nanosecond)
	race()
	if r.corpse() != nil || len(ls.rolls) != 0 {
		t.Fatal("early access to loot")
	}
	r.drain()
	r.now = k.LootAfter
	race()
	if len(ls.rolls) != 6 || len(r.freeNames()) != 0 {
		t.Fatalf("%d rolls, free %v", len(ls.rolls), r.freeNames())
	}
	for _, roll := range ls.rolls {
		if !roll.ends.Equal(r.now.Add(175*time.Second)) || len(roll.seats) != 10 {
			t.Fatalf("wrong roll window or seats for %d", roll.id)
		}
	}
	windows := func(i int, left uint16) {
		t.Helper()
		ids := map[int]bool{}
		for _, m := range r.msgs(i) {
			if opOf(m) != protocol.OpcodeRaidRoll {
				continue
			}
			id := int(binary.LittleEndian.Uint32(m[2:]))
			if ids[id] || ls.rolls[id] == nil || binary.LittleEndian.Uint16(m[6:]) != left {
				t.Fatalf("duplicate, unknown or shortened roll for player %d: %d", i, id)
			}
			ids[id] = true
		}
		if len(ids) != 6 {
			t.Fatalf("player %d got %d offers", i, len(ids))
		}
	}
	for i := range r.p {
		windows(i, 175)
	}
	r.now = r.now.Add(15 * time.Second)
	h.OfferOpenRolls(r.sess[9])
	windows(9, 160)
	h.heardRaidKill(k)
	race()
	if len(ls.rolls) != 6 {
		t.Fatal("kill replay changed rolls")
	}
	r.dice = []int{40, 41, 42, 43, 44, 45}
	var ids []int
	for id := range ls.rolls {
		ids = append(ids, id)
	}
	for i, id := range ids {
		winner := (9 - i)
		h.RaidRollChoice(r.sess[winner], id, rollGreed)
		h.RaidRollChoice(r.sess[winner], id, rollPass)
		for j, s := range r.sess {
			if j != winner {
				h.RaidRollChoice(s, id, rollPass)
			}
		}
		h.RaidRollChoice(r.sess[winner], id, rollGreed)
	}
	h.takeRaidKills()
	h.RaidTick(r.now.Add(10 * time.Minute))
	if state, ok := h.raidLootState(b.ServerID); !ok || state != entity.RaidLootDone || len(ls.rolls) != 0 {
		t.Fatal("settled rolls held instance open")
	}
	for name, want := range map[string]int{"Frost I": 1, "Frost II": 1, orb: 4} {
		total := 0
		for i := range r.p {
			total += r.owns(i, name)
		}
		if total != want {
			t.Fatalf("%s: saved %d instead of %d", name, total, want)
		}
	}
}

func TestIcetombFinaleFullPack(t *testing.T) {
	r := newRaidLootRig(t, 3)
	h, b := r.f.h, r.f.npc
	const item = "Ring of Ice"
	r.item(item, 1, 7, 1, 0, 0, 1)
	full := sessionInvList(r.sess[1])
	for k := 0; k < invListCap; k++ {
		full.add(90000+k, 1, 1, 1)
	}
	k := queueIcetombLoot(r)
	r.now = k.LootAfter
	h.takeRaidKills()
	roll := r.rollOf(item)
	if roll == nil {
		t.Fatal("missing roll")
	}
	r.dice = []int{40}
	h.RaidRollChoice(r.sess[1], roll.id, rollNeed)
	r.now = roll.ends
	h.RaidTick(r.now)
	if state, ok := h.raidLootState(b.ServerID); !ok || state != entity.RaidLootWaits {
		t.Fatal("did not protect winner")
	}
	h.OpenCorpse(r.sess[2], b)
	if r.owns(2, item) != 0 || r.owns(1, item) != 0 {
		t.Fatal("full pack award escaped")
	}
	full.recs = full.recs[:len(full.recs)-1]
	for i := 0; i < 3; i++ {
		h.OpenCorpse(r.sess[1], b)
	}
	if r.owns(1, item) != 1 {
		t.Fatal("winner did not collect exactly once")
	}
	if state, ok := h.raidLootState(b.ServerID); !ok || state != entity.RaidLootDone {
		t.Fatal("retained a settled claim")
	}
}

func TestIcetombFinaleCorpseGoneDuringOpen(t *testing.T) {
	r := newRaidLootRig(t, 2)
	h, b := r.f.h, r.f.npc
	r.item("Ring of Ice", 1, 7, 1, 0, 0, 1)
	k := queueIcetombLoot(r)
	r.now = k.LootAfter
	h.loots().pending.Store(b.ServerID, b.DeathTime)
	h.workKill = func(id entity.EntityID, _ time.Time) {
		// The opener saw the corpse, then waited on quest work. Another
		// player emptied the corpse before the first opener got the lock.
		r.f.lies = false
		h.CorpsesGone([]entity.EntityID{id})
	}
	h.OpenCorpse(r.sess[0], b)
	h.takeRaidKills()
	if r.corpse() != nil || len(h.loots().rolls) != 0 {
		t.Fatal("stale click or worker regenerated an expired corpse")
	}
}
