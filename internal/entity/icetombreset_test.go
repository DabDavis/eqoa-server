package entity

import (
	"testing"
	"time"
)

func TestIcetombRepullAfterRecovery(t *testing.T) {
	for _, path := range []string{"evade", "regen"} {
		t.Run(path, func(t *testing.T) {
			r, in, b := icetombRaidRig(t, 2)
			w, f := r.w, in.icetomb
			now := r.now
			hit := func(n int) {
				b.HP -= w.npcTakesAsLocked(b, n, now, hitMelee)
			}
			step := func() {
				now = now.Add(time.Second)
				w.stepIcetombLocked(in, now)
			}
			hit(b.MaxHP)
			step()
			w.icetombShieldBreakLocked(in, b, now)
			hit(220_000)
			if f.raid.stage != icetombBetween || f.raid.waves != 1 || in.raidPull == nil {
				t.Fatal("first pull did not reach the guard wave")
			}
			// The King loses aggro with a living player still in the instance.
			// The ordinary all-dead wipe check never runs.
			if path == "evade" {
				f.raid.stacks = 2
				w.giveUpLocked(b)
			} else {
				w.npcRegenSystem(now)
				for i := 0; b.HP < b.MaxHP && i < 10; i++ {
					now = now.Add(npcCalmFirst)
					w.npcRegenSystem(now)
				}
			}
			if b.HP != b.MaxHP {
				t.Fatalf("King never recovered: %d HP", b.HP)
			}
			if f.started || in.raidPull != nil || f.raid.stacks != 0 || f.raid.waves != 0 ||
				len(f.raid.adds) != 0 || f.blockers[icetombWest] == 0 || f.blockers[icetombEast] == 0 {
				t.Errorf("full HP with stale pull: stage %d, stacks %d, waves %d", f.raid.stage, f.raid.stacks, f.raid.waves)
			}
			hit(599_821)
			hit(1_449)
			if b.HP != 1_400_000 || f.raid.stage != icetombReturnWest {
				t.Fatalf("repull skipped 70%%: HP %d, stage %d", b.HP, f.raid.stage)
			}
			step()
			if f.iceBlock == 0 || f.raid.stage != icetombShieldWest || f.blockers[icetombWest] != 0 || len(f.raid.marches) == 0 {
				t.Fatal("west shield, door or sacrifices missing")
			}
			w.icetombShieldBreakLocked(in, b, now)
			hit(b.MaxHP)
			step()
			if b.HP != 600_000 || f.iceBlock == 0 || f.raid.stage != icetombShieldEast || f.blockers[icetombEast] != 0 {
				t.Fatal("east shield missing on repull")
			}
		})
	}
}

func TestIcetombRecoveryDuringShield(t *testing.T) {
	r, in, b := icetombRaidRig(t, 2)
	w, f := r.w, in.icetomb
	b.HP -= w.npcTakesLocked(b, b.MaxHP, r.now)
	w.stepIcetombLocked(in, r.now)
	block := f.iceBlock
	w.npcRegenSystem(r.now)
	w.npcRegenSystem(r.now.Add(npcCalmFirst))
	if b.HP != 1_400_000 {
		t.Fatalf("calm healing raised shielded HP to %d", b.HP)
	}
	w.giveUpLocked(b)
	if b.HP != 1_400_000 || block == 0 || block != f.iceBlock || f.raid.stage != icetombShieldWest {
		t.Fatalf("lost the active ice gate: HP %d, stage %d, block %d", b.HP, f.raid.stage, f.iceBlock)
	}
}

func TestIcetombRepullFromStaleCheckpoint(t *testing.T) {
	r, in, b := icetombRaidRig(t, 2)
	w, f := r.w, in.icetomb
	b.HP -= w.npcTakesLocked(b, b.MaxHP, r.now)
	w.stepIcetombLocked(in, r.now)
	w.icetombShieldBreakLocked(in, b, r.now)
	b.HP = b.MaxHP // full recovery saved by an older server
	kept := w.KeepDungeons(r.now)
	resume := newDungeons(t, 0).w
	resume.SetDungeons(true, 20, []DungeonDef{fullNamedKingRecipe(t)}, DungeonSettings{})
	resume.RestoreDungeons(kept)
	resume.DungeonsResumed(r.now.Add(time.Second))
	f = resume.dungeons.insts[in.id].icetomb
	if f.started || f.raid.stage != icetombOpening || f.blockers[icetombWest] == 0 {
		t.Fatal("kept the spent west shield on a full-health King")
	}
	b = resume.NPCs[f.boss]
	if hit := resume.npcTakesLocked(b, b.MaxHP, r.now.Add(2*time.Second)); hit != 600_000 {
		t.Fatalf("first hit after resume dealt %d", hit)
	}
}
