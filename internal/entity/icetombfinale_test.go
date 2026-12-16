package entity

import (
	"encoding/binary"
	"testing"
	"time"

	"github.com/eqoa/server/internal/protocol"
)

func TestIcetombFinaleVictory(t *testing.T) {
	r, in, b := icetombRaidRig(t, 4)
	w, p := r.w, r.ps[0]
	var credits []KillCredit
	w.OnKill(func(k KillCredit) { credits = append(credits, k) })
	g := w.groups[p.GroupID]
	g.flagged, g.rules.loot = true, LootNeedGreed
	for i, s := range r.ss {
		s.AcceptCutscenes()
		if i != 1 {
			s.AcceptIcetombFinale()
		}
		r.ps[i].X, r.ps[i].Y, r.ps[i].Z = b.X, b.Y, b.Z
		drain(s)
	}
	r.ps[2].Instance++
	b.CurrentEnemy = p.ServerID
	w.stepIcetombLocked(in, r.now)
	in.icetomb.raid.stage = icetombFinal
	r.ps[3].HP = 0 // still in this copy and on the original pull
	b.HP = 0
	w.killNPC(b)
	died := b.DeathTime
	w.awardNPCKillLocked(r.ss[0], p, b)
	w.awardNPCKillLocked(r.ss[0], p, b)
	w.stepIcetombLocked(in, died)
	until := died.Add(44 * time.Second)
	if len(credits) != 1 || !credits[0].Died.Equal(died) || !credits[0].LootAfter.Equal(until) || !credits[0].Fought[r.ps[3].CharServerID] {
		t.Fatalf("credit: %+v", credits)
	}
	if !b.corpseEnds(w.corpseDecay).Equal(until.Add(b.decayOf(w.corpseDecay))) || !credits[0].OpenAt.Equal(w.corpseOpenLocked(b).Add(44*time.Second)) {
		t.Fatal("decay or loot rights shortened")
	}
	for i, s := range r.ss {
		n := 0
		for _, m := range drain(s) {
			if opOfMsg(m) == protocol.OpcodeCutscene && m[2] == protocol.IcetombFinale {
				if len(m) != 12 || binary.LittleEndian.Uint32(m[3:]) != in.id || m[7] != 20 || binary.LittleEndian.Uint32(m[8:]) != 44000 {
					t.Fatalf("bad signal: %x", m)
				}
				n++
			}
		}
		if ((i == 0 || i == 3) && n != 1) || ((i == 1 || i == 2) && n != 0) {
			t.Fatalf("player %d: %d films", i, n)
		}
	}
	state := RaidLootDone
	w.raidLoot = func(id EntityID) (RaidLoot, bool) { return state, true }
	if w.raidCloseStepLocked(in, until.Add(-time.Millisecond)) || !in.closeAt.IsZero() {
		t.Fatal("close during movie")
	}
	for _, st := range []RaidLoot{RaidLootRolling, RaidLootWaits} {
		state = st
		if w.raidCloseStepLocked(in, until.Add(RaidCloseAfter)) || !in.closeAt.IsZero() {
			t.Fatal("close during rolls/claims")
		}
	}
	state = RaidLootDone
	now := until.Add(RaidCloseAfter + time.Second)
	if w.raidCloseStepLocked(in, now) || !in.closeAt.Equal(now.Add(RaidCloseAfter)) || !w.raidCloseStepLocked(in, now.Add(RaidCloseAfter)) {
		t.Fatal("normal close after loot not restored")
	}
}
