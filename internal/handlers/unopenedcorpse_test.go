package handlers

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
)

// A group's kill is rolled at the death (need before greed, raidloot.go), so its corpse is known
// before anyone has opened it. The quests' kill worked with nothing for it, it lies on all the
// same, empty or not, and its first opener gets its coins (Live petitions 7940 and 7942,
// 2026-12-28: a body with no items went the second it fell, its coins with it). The control: one
// opened and closed while the kill waited goes when it is worked.
func TestARolledCorpseNoOneOpenedLiesOn(t *testing.T) {
	for _, opened := range []bool{false, true} {
		r := newRaidLootRig(t, 2)
		f := r.f
		f.h.lootNow = func() time.Time { return f.npc.DeathTime.Add(time.Second) }
		f.h.QuestDropsPending(f.npc.ServerID, f.npc.DeathTime) // heard: the quests' queue not yet worked
		r.kill(entity.LootNeedGreed)
		c := r.corpse()
		if c == nil || len(c.items) != 0 {
			t.Fatalf("the kill was not rolled at its death: %+v", c)
		}
		c.tunar = 7
		had := f.player.Tunar
		if opened {
			f.h.OpenCorpse(f.sess, f.npc)
			f.send(protocol.OpcodeClientCloseLoot, nil)
			f.sent()
			if len(f.cleared) != 0 {
				t.Fatal("the control went with its kill still waiting")
			}
		}
		f.h.QuestDropsPlaced(f.npc.ServerID, f.npc.DeathTime)
		if opened {
			if len(f.cleared) != 1 || f.player.Tunar != had+7 {
				t.Fatalf("the control, opened and empty: cleared %v, %d coins paid; want it gone and 7", f.cleared, f.player.Tunar-had)
			}
			continue
		}
		if len(f.cleared) != 0 || r.corpse() != c {
			t.Fatal("a corpse no one had opened went as its kill was worked")
		}
		f.h.OpenCorpse(f.sess, f.npc)
		if f.player.Tunar != had+7 {
			t.Errorf("its first opener got %d coins, want 7", f.player.Tunar-had)
		}
		if len(f.cleared) != 0 {
			t.Error("it went under the open window")
		}
		f.send(protocol.OpcodeClientCloseLoot, nil)
		if len(f.cleared) != 1 {
			t.Errorf("opened and closed with nothing on it, it did not go: cleared %v", f.cleared)
		}
	}
}

// A plain group's corpse goes with its last item won (wonEmptyLocked); one no one has opened then
// pays its coins first, to the winner and the group about, as an opening does: whether the item
// went to the winner's pack at the roll's end or at the winner's opening. The control: a corpse
// whose opener took the coins pays none.
func TestTheLastItemWonPaysACorpsesCoins(t *testing.T) {
	for _, tc := range []struct {
		name          string
		looked, waits bool
		ann, rb       int
	}{{"won", false, false, 6, 5}, {"won, taken at the opening", false, true, 6, 5}, {"looked into before", true, false, 0, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRaidLootRig(t, 2)
			c := newChatWorld(t)
			for i, p := range r.p {
				s, in := c.join(int(p.CharServerID), p.Name, 100+float32(i), 100, 0)
				s.SetInventoryList(newInvList(nil))
				s.SetBankList(newInvList(nil))
				in.Level = 50
				r.sess[i], r.p[i] = s, in
			}
			c.group(t, r.sess[0], r.p[0], r.sess[1], r.p[1])
			r.f.h.gameWorld = c.gw
			r.f.npc.X, r.f.npc.Y, r.f.npc.Z = 100, 50, 100
			cleared := 0
			r.f.h.clearCorpse = func(entity.EntityID, time.Time) bool { cleared++; return true }
			r.item("Fine Steel Sword", 1, 12, 0, 5, 0, 1)
			r.kill(entity.LootNeedGreed)
			body := r.corpse()
			body.raid.plain, body.items, body.tunar = true, nil, 11
			if tc.looked {
				body.opened, body.tunar = true, 0
			}
			hi := r.rollOf("Fine Steel Sword").item
			ann, rb := r.p[0].Tunar, r.p[1].Tunar
			r.dice = []int{77}
			if tc.waits { // no room in the winner's pack: the item waits on the corpse
				r.sess[0].SetInventoryList(nil)
			}
			id := r.rollOf("Fine Steel Sword").id
			r.f.h.RaidRollChoice(r.sess[0], id, rollNeed)
			r.f.h.RaidRollChoice(r.sess[1], id, rollPass)
			if tc.waits {
				if cleared != 0 || hi.winner != r.p[0].CharServerID || body.tunar != 11 {
					t.Fatalf("a won item that waits: cleared %d, its winner %d, %d coins on it", cleared, hi.winner, body.tunar)
				}
				r.sess[0].SetInventoryList(newInvList(nil))
				r.f.h.OpenCorpse(r.sess[0], r.f.npc)
			}
			if r.owns(0, "Fine Steel Sword") != 1 || cleared != 1 {
				t.Fatalf("won %d, the corpse cleared %d times, want 1 and 1", r.owns(0, "Fine Steel Sword"), cleared)
			}
			if a, b := r.p[0].Tunar-ann, r.p[1].Tunar-rb; a != tc.ann || b != tc.rb || body.tunar != 0 {
				t.Errorf("the winner got %d coins and the member %d, %d left on it; want %d, %d and none", a, b, body.tunar, tc.ann, tc.rb)
			}
		})
	}
}

// A restart keeps a rolled corpse no one has opened as it was: its coins on it and still unseen,
// so it lies on until someone opens it. The control: one looked into before the restart has paid
// its coins and pays none after.
func TestARestartKeepsAnUnopenedCorpsesCoins(t *testing.T) {
	for _, opened := range []bool{false, true} {
		r := newRaidLootRig(t, 1)
		f := r.f
		r.kill(entity.LootNeedGreed)
		r.corpse().tunar = 7
		if opened {
			f.h.OpenCorpse(f.sess, f.npc)
			f.sent()
		}
		g, n := nextCorpses(t, f, true)
		if n != 1 {
			t.Fatalf("%d corpses kept, want 1", n)
		}
		g.h.lootNow = func() time.Time { return g.npc.DeathTime.Add(time.Second) }
		g.h.QuestDropsPending(g.npc.ServerID, g.npc.DeathTime)
		g.h.QuestDropsPlaced(g.npc.ServerID, g.npc.DeathTime)
		had := g.player.Tunar
		if opened {
			if len(g.cleared) != 1 {
				t.Errorf("the control, looked into and empty, did not go: cleared %v", g.cleared)
			}
			continue
		}
		if len(g.cleared) != 0 {
			t.Fatal("kept over a restart, a corpse no one had opened went as its kill was worked")
		}
		g.h.OpenCorpse(g.sess, g.npc)
		if g.player.Tunar != had+7 {
			t.Errorf("its first opener after the restart got %d coins, want 7", g.player.Tunar-had)
		}
	}
}
