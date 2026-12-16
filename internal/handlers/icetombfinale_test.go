package handlers

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
)

func TestIcetombFinaleLoot(t *testing.T) {
	for _, first := range []string{"worker", "click"} {
		t.Run(first, func(t *testing.T) {
			r := newRaidLootRig(t, 2)
			h, b := r.f.h, r.f.npc
			h.raids.once.Do(func() {}) // drive the tick and first click deterministically
			r.item("Ring of Ice", 1, 7, 1, 0, 0, 1)
			seats := []entity.RaidSeat{}
			for _, p := range r.p {
				seats = append(seats, entity.RaidSeat{ServerID: p.CharServerID, Name: p.Name, Class: p.Class, Race: p.Race, Level: p.Level})
			}
			end := r.now.Add(entity.IcetombFinaleDuration)
			h.heardRaidKill(entity.KillCredit{NPCName: b.Name, NPCID: b.ServerID, Died: b.DeathTime, LootAfter: end,
				Raid: &entity.RaidKill{Group: 1, Rule: entity.LootNeedGreed, Leader: seats[0], Members: seats, Seats: seats}})
			r.now = end.Add(-time.Millisecond)
			h.takeRaidKills()
			h.OpenCorpse(r.sess[0], b)
			if state, ok := h.raidLootState(b.ServerID); !ok || state != entity.RaidLootRolling || h.loots().corpses[b.ServerID] != nil {
				t.Fatal("early roll or free opening")
			}
			r.now = end
			if first == "click" {
				h.OpenCorpse(r.sess[0], b)
			} else {
				h.takeRaidKills()
			}
			roll := r.rollOf("Ring of Ice")
			if roll == nil || !roll.ends.Equal(end.Add(raidRollFor)) {
				t.Fatal("lost or shortened roll")
			}
			h.takeRaidKills()
			h.OpenCorpse(r.sess[1], b)
			if r.rollOf("Ring of Ice") != roll {
				t.Fatal("duplicate roll")
			}
		})
	}
}

func TestIcetombFinaleOfferWithoutEntranceCamera(t *testing.T) {
	r := newPortalRig(t)
	r.gw.SetDungeons(true, 20, []entity.DungeonDef{{Key: "icetomb", World: 20}}, entity.DungeonSettings{})
	t.Cleanup(func() { r.gw.SetDungeons(false, 20, nil, entity.DungeonSettings{}) })
	reg := NewRegistry()
	registerCutscenes(reg, r.gw)
	receive := func(b []byte) {
		m := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeCutscene)
		m.SetData(b)
		if err := reg.Handle(r.anna, m); err != nil {
			t.Fatal(err)
		}
	}
	receive([]byte{12, 1})
	if r.anna.IcetombFinaleReady() {
		t.Fatal("capability without initial handshake")
	}
	sendCutsceneOffer(r.gw, r.anna)
	receive([]byte{0, 1})
	offers := 0
	for _, m := range r.anna.Queue().GetPending() {
		d := m.Data()
		if len(d) == 4 && opOf(d) == protocol.OpcodeCutscene && d[2] == 12 && d[3] == 1 {
			offers++
		}
	}
	if offers != 1 {
		t.Fatalf("got %d finale offers", offers)
	}
	receive([]byte{12, 2})
	if r.anna.IcetombFinaleReady() {
		t.Fatal("wrong asset revision accepted")
	}
	receive([]byte{12, 1})
	if !r.anna.IcetombFinaleReady() {
		t.Fatal("ready reply lost")
	}
}

func TestIcetombFinaleMasterClaim(t *testing.T) {
	r := newRaidLootRig(t, 2)
	r.item("Ring of Ice", 1, 7, 1, 0, 0, 1)
	h, b := r.f.h, r.f.npc
	h.raids.once.Do(func() {})
	r.kill(entity.LootMaster)
	rc := h.loots().corpses[b.ServerID].raid
	if state, ok := h.raidLootState(b.ServerID); !ok || state != entity.RaidLootDone {
		t.Fatal("unrelated boss close changed")
	}
	rc.icetomb = true
	if state, ok := h.raidLootState(b.ServerID); !ok || state != entity.RaidLootWaits {
		t.Fatal("assignment did not hold Icetomb open")
	}
	r.now = rc.until
	if state, ok := h.raidLootState(b.ServerID); !ok || state != entity.RaidLootDone {
		t.Fatal("expired master hold kept instance open")
	}
}
