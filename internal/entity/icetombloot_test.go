package entity

import "testing"

func TestIcetombVictoryCreditsOneCorpse(t *testing.T) {
	r, in, b := icetombRaidRig(t, 3)
	w, p := r.w, r.ps[0]
	var credits []KillCredit
	w.OnKill(func(c KillCredit) { credits = append(credits, c) })
	g := w.groups[p.GroupID]
	g.flagged, g.rules.loot = true, LootNeedGreed
	for _, player := range r.ps {
		player.X, player.Z = b.X, b.Z
	}
	// A member standing at the same point in another copy misses the pull.
	r.ps[2].Instance = in.id + 1
	b.CurrentEnemy = p.ServerID
	w.stepIcetombLocked(in, r.now)
	r.ps[2].Instance = in.id
	if len(in.raidPull) != 2 {
		t.Fatalf("unexpected raid roster: %v", in.raidPull)
	}
	in.icetomb.raid.stage = icetombFinal
	if b.IcetombVictory() || !b.CorpseOfNothing() {
		t.Fatal("loot enabled while the King is alive")
	}
	b.HP = 0
	w.killNPC(b)
	w.awardNPCKillLocked(r.ss[0], p, b)
	w.awardNPCKillLocked(r.ss[0], p, b)
	if len(credits) != 1 || !b.IcetombVictory() || b.CorpseOfNothing() || credits[0].NPCID != b.ServerID ||
		!credits[0].Fought[p.CharServerID] || !credits[0].Fought[r.ps[1].CharServerID] ||
		credits[0].Fought[r.ps[2].CharServerID] || credits[0].Raid == nil || len(credits[0].Raid.Seats) != 2 {
		t.Fatalf("wrong loot rights or corpse: credits=%+v, NoLoot=%v", credits, b.NoLoot)
	}
	w.stepIcetombLocked(in, r.now)
	if !in.encounterDone() || w.NPCs[b.ServerID] != b || !b.IcetombVictory() {
		t.Fatal("the win removed the corpse before loot")
	}
}

func TestIcetombNonVictoryHasNoLoot(t *testing.T) {
	r, in, b := icetombRaidRig(t, 1)
	w := r.w
	w.OnKill(func(KillCredit) { t.Fatal("credited a non-victory") })
	b.CurrentEnemy = r.ps[0].ServerID
	w.stepIcetombLocked(in, r.now)
	w.icetombResetRaidLocked(in, b)
	if in.raidPull != nil {
		t.Fatal("a wiped pull kept its loot roster")
	}
	for _, n := range []*NPC{w.NPCs[in.icetomb.raid.queen], b} {
		n.HP = 0
		w.killNPC(n)
		w.awardNPCKillLocked(r.ss[0], r.ps[0], n)
		if !n.CorpseOfNothing() || n.IcetombVictory() {
			t.Fatal("loot enabled on the Queen or a premature death")
		}
	}
}
