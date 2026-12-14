package handlers

import (
	"fmt"
	"testing"

	"github.com/eqoa/server/internal/entity"
)

// Showing the proof pays the character. The next step consumes the proof.
// Dropping the journal entry must not buy a second payment for the same run.
func TestPaidQuestResumesUntilTurnIn(t *testing.T) {
	for _, tc := range []struct {
		name      string
		xp, coins int
		mastery   bool
	}{
		{"experience", 430, 0, false},
		{"money", 0, 12, false},
		{"mastery", 500000, 12, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newQuestFixture(t)
			p := f.tw.p
			if tc.mastery {
				p.Level = 50
				p.TotalXP = entity.TotalXP(p.Level, 0)
				p.Mastery.Percent = 100
			}
			giver := f.tw.add(1, &entity.NPC{ServerID: 701, Name: "Collector", SpawnX: 25403, SpawnY: 54.1, SpawnZ: 15726})
			end := f.tw.add(2, &entity.NPC{ServerID: 702, Name: "Keeper", SpawnX: 25404, SpawnY: 54.1, SpawnZ: 15726})
			f.exec(`INSERT INTO quests (questid,name,enabled,giver,repeatable,offer,accept,decline) VALUES (83,'A find',1,'Collector',1,'May I see it?','Yes','No')`)
			f.exec(`INSERT INTO queststeps (questid,step,kind,target,items,xp,rewardtunar,events,journal)
    VALUES (83,1,'show','Collector',?,?,?,'[{"on":"start","do":"dostep"}]','Show it.'),
           (83,2,'give','Keeper',?,0,0,'','Pass it on.')`, fmt.Sprint(f.aura), tc.xp, tc.coins, fmt.Sprint(f.aura))
			if err := f.qe.Reload(); err != nil {
				t.Fatal(err)
			}
			for run := 0; run < 2; run++ {
				f.own(f.aura, 1)
				xp, coins, cm := p.TotalXP, p.Tunar, p.Mastery.Points
				f.take(giver)
				if step, done := f.progress(83); step != 2 || done != run {
					t.Fatalf("step %d done %d", step, done)
				}
				if p.Tunar-coins != tc.coins || (!tc.mastery && p.TotalXP-xp != tc.xp) || (tc.mastery && p.Mastery.Points <= cm) {
					t.Fatal("missing initial reward")
				}
				paidXP, paidCoins, paidCM := p.TotalXP, p.Tunar, p.Mastery
				for drop := 0; drop < 2; drop++ {
					f.giveUp(83)
					if drop == 1 {
						f.relog()
					}
					f.take(giver)
					if step, done := f.progress(83); step != 2 || done != run || f.held(f.aura) != 1 || p.TotalXP != paidXP || p.Tunar != paidCoins || p.Mastery != paidCM {
						t.Fatalf("replayed payment or lost progress on run %d after drop %d", run, drop)
					}
				}
				f.tw.talk(end)
				f.msgs()
				if step, done := f.progress(83); step != 0 || done != run+1 || f.held(f.aura) != 0 {
					t.Fatalf("turn-in: step %d done %d", step, done)
				}
			}
		})
	}
}

// The unpaid part is still restartable. The checkpoint applies to a one-time
// quest too, including when it paid at a conversation rather than a hand-in.
func TestPaidQuestStartsOverOnlyBeforePay(t *testing.T) {
	f := newQuestFixture(t)
	giver := f.tw.add(1, &entity.NPC{ServerID: 701, Name: "Guide", SpawnX: 25403, SpawnY: 54.1, SpawnZ: 15726})
	first := f.tw.add(2, &entity.NPC{ServerID: 702, Name: "Scout", SpawnX: 25404, SpawnY: 54.1, SpawnZ: 15726})
	f.exec(`INSERT INTO quests (questid,name,enabled,giver) VALUES(84,'A report',1,'Guide')`)
	f.exec(`INSERT INTO queststeps (questid,step,kind,target,xp,rewardtunar,journal)
 VALUES(84,1,'talk','Scout',0,0,'Find the scout.'),(84,2,'talk','Guide',430,10,'See the guide.'),(84,3,'talk','Scout',0,0,'Report back.')`)
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	f.take(giver)
	f.tw.talk(first)
	f.giveUp(84)
	f.take(giver)
	if step, _ := f.progress(84); step != 1 {
		t.Fatalf("before payment restarted at %d", step)
	}
	f.tw.talk(first)
	f.tw.talk(giver)
	if step, _ := f.progress(84); step != 3 {
		t.Fatalf("after payment at %d", step)
	}
	f.giveUp(84)
	f.relog()
	f.take(giver)
	if step, _ := f.progress(84); step != 3 {
		t.Fatalf("resumed at %d, want 3", step)
	}
	f.tw.talk(first)
	if step, done := f.progress(84); step != 0 || done != 1 {
		t.Fatalf("finish: step %d done %d", step, done)
	}
}
