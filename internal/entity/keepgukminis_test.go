package entity

import (
	"fmt"
	"testing"
	"time"
)

func (r *miniRig) restart(t *testing.T) *miniRig {
	t.Helper()
	dst := newMiniDungeon(t, "heirloom", len(r.ps))
	k := roundTripKeptDungeons(t, r.w, r.now)
	ids, _ := dst.w.RestoreDungeons(k)
	for i, p := range dst.ps {
		rejoinKeptDungeon(t, dst.w, p, r.ps[i])
		p.HP, p.Facing = r.ps[i].HP, r.ps[i].Facing
	}
	dst.now = r.now.Add(30 * time.Second)
	dst.w.DungeonsResumed(dst.now)
	b := dst.w.NPCs[ids[r.b.ServerID]]
	if b == nil || b.gukMini == nil || b.gukMini.gukPull == nil {
		t.Fatalf("lost pull on restart for %d", r.b.CopyOf)
	}
	return &miniRig{dst, dst.w.dungeons.insts[b.Instance], b, b.gukMini}
}

func TestGukMiniRestartWarnings(t *testing.T) {
	for row := range gukTimers {
		t.Run(fmt.Sprint(row), func(t *testing.T) {
			r := fightMini(t, row, 2)
			if row == channelerRow {
				r.put(1, 7, 7)
			}
			switch row {
			case ambassadorRow:
				r.offer(t, 7500)
			case executionerRow:
				r.ps[0].HP = 3500
				r.step(time.Second)
			default:
				r.next()
			}
			r.step(250 * time.Millisecond)
			dst := r.restart(t)
			if dst.b.HP != r.b.HP || dst.f.Phase != r.f.Phase || !dst.f.At.Equal(r.f.At.Add(30*time.Second)) ||
				!dst.f.Next.Equal(r.f.Next.Add(30*time.Second)) || len(dst.f.Marks) != len(r.f.Marks) || len(dst.f.Marks) == 0 {
				t.Fatalf("lost state or time on restart: %+v -> %+v", r.f.gukPull, dst.f.gukPull)
			}
			for i, p := range r.ps {
				if p.ServerID == r.f.Target && dst.f.Target != dst.ps[i].ServerID {
					t.Fatal("wrong target after session IDs changed")
				}
				if p.SpeedNow() != dst.ps[i].SpeedNow() {
					t.Fatal("lost root")
				}
			}
			for key, m := range dst.f.Marks {
				n := dst.w.NPCs[m.id]
				old := r.f.Marks[key]
				if n == nil || n.gukProp != dst.f || old == nil || m.Spot != old.Spot ||
					m.Body != old.Body || n.ModelID == 0 || n.ModelID != gukDiscBodies[old.Body] {
					t.Fatal("lost or stale cue", key)
				}
				// The chest is used both for a talkable seal and an attackable
				// lock. The skull stone is only selectable during a vote.
				talk, attack := row == ambassadorRow, row == wardenRow
				if n.NoSelect != (!talk && !attack) || (n.NPCType&0x80 == 0) != attack {
					t.Fatalf("%s has the wrong interaction after restart", key)
				}
			}
			dst.step(dst.f.At.Sub(dst.now) - time.Millisecond)
			if dst.f.Phase != r.f.Phase {
				t.Fatal("cast resolved early")
			}
			dst.step(time.Millisecond)
			dst.w.giveUpLocked(dst.b)
			dst.noMarks(t)
		})
	}
}

func TestGukMiniRestartGripAndGrave(t *testing.T) {
	r := fightMini(t, gnawtoothRow, 2)
	r.put(1, 0, -3)
	r.next()
	r.due()
	r.step(500 * time.Millisecond)
	dst := r.restart(t)
	if dst.ps[0].SpeedNow() != 0 || dst.f.Rescuers[dst.ps[1].ServerID].IsZero() {
		t.Fatal("rescue not bound to new identities")
	}
	dst.step(499 * time.Millisecond)
	if dst.ps[0].SpeedNow() != 0 {
		t.Fatal("pause counted toward rescue")
	}
	dst.step(time.Millisecond)
	if dst.ps[0].SpeedNow() != RunSpeed || !dst.f.Exposed.After(dst.now) {
		t.Fatal("rescue did not finish")
	}
	dst.noMarks(t)

	r = fightMini(t, vahkRow, 2)
	pet := miniByRow(t, r.w, r.in, mummyRow)
	r.move(pet, gukSpot{1003, 50, 1002})
	pet.HP = 50
	r.next()
	dst = r.restart(t)
	if p := miniByRow(t, dst.w, dst.in, mummyRow); p.HP != 50 || npcSpot(p) != npcSpot(pet) {
		t.Fatal("living mummy moved or healed")
	}
	r.w.killNPC(pet)
	r.w.removeNPCLocked(pet)
	dst = r.restart(t)
	dst.w.sweepCreaturePets(dst.now)
	dst.nextAfterMask(t, npcSpot(pet))
}

func (r *miniRig) nextAfterMask(t *testing.T, grave gukSpot) {
	t.Helper()
	r.due()
	r.next()
	if len(r.w.creaturePetsOfLocked(r.b.ServerID)) != 0 || r.f.Origin != grave {
		t.Fatal("mummy resurrected or lost the grave")
	}
}

func TestGukMiniRestartAcceptedOffer(t *testing.T) {
	r := fightMini(t, ambassadorRow, 2)
	a, _ := r.offer(t, 7500)
	if !r.w.TalkGukSeal(r.ps[0], a) {
		t.Fatal("first offer")
	}
	dst := r.restart(t)
	if dst.f.Accepted != blood || dst.f.Offers != 1 {
		t.Fatal("accepted term was reset")
	}
	a, _ = dst.offer(t, 3500)
	if !dst.w.TalkGukSeal(dst.ps[0], a) || dst.ps[0].HP != 5200 {
		t.Fatal("repeated price reset by restart")
	}
}

func TestGukMiniRestartUnknownBody(t *testing.T) {
	r := fightMini(t, wardenRow, 2)
	r.next()
	if r.ps[1].SpeedNow() != 0 {
		t.Fatal("missing ankle lock")
	}
	// A legacy save has a numeric model and no body name.
	r.f.Marks["lock"].Body = ""
	dst := r.restart(t)
	if dst.f.Phase != idleGuk || dst.ps[1].SpeedNow() != RunSpeed {
		t.Fatal("kept the root without a usable lock")
	}
	dst.noMarks(t)
	dst.next()
	if m := dst.f.Marks["lock"]; m == nil || m.Body != gukChest {
		t.Fatal("the next cast did not recover")
	}
}
