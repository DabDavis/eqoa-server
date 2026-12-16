package handlers

import (
	"fmt"
	"testing"

	"github.com/eqoa/server/internal/entity"
)

// A step that pays an item, a faction or a give at its done keeps its place as
// an XP step does (questpayment_test.go): the quest dropped and taken again
// goes on from the step after it, and nothing it gave is given again.
func TestAQuestGivenUpPastAnyRewardGoesOnFromThere(t *testing.T) {
	for _, tc := range []struct {
		name string
		cols string // the first step's reward columns: rewarditems, factions, events
	}{
		{"an item", "item"},
		{"a faction", "faction"},
		{"a give at its done", "give"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newQuestFixture(t)
			p := f.tw.p
			badge := f.pattern("Scout Badge", 1)
			giver := f.tw.add(1, &entity.NPC{ServerID: 701, Name: "Guide", SpawnX: 25403, SpawnY: 54.1, SpawnZ: 15726})
			scout := f.tw.add(2, &entity.NPC{ServerID: 702, Name: "Scout", SpawnX: 25404, SpawnY: 54.1, SpawnZ: 15726})
			items, factions, events := "", "", ""
			switch tc.cols {
			case "item":
				items = fmt.Sprint(badge)
			case "faction":
				factions = "Test Scouts:5"
			case "give":
				events = fmt.Sprintf(`[{"on":"done","do":"give","items":"%d*1"}]`, badge)
			}
			f.exec(`INSERT INTO quests (questid,name,enabled,giver) VALUES(85,'A patrol',1,'Guide')`)
			f.exec(`INSERT INTO queststeps (questid,step,kind,target,rewarditems,factions,events,journal)
 VALUES(85,1,'talk','Scout',?,?,?,'Find the scout.'),(85,2,'talk','Guide','','','','See the guide.'),(85,3,'talk','Scout','','','','Report back.')`,
				items, factions, events)
			if err := f.qe.Reload(); err != nil {
				t.Fatal(err)
			}
			kept := func() (int, int) { return f.held(badge), p.Factions["Test Scouts"] }

			before, standing := kept()
			f.take(giver)
			f.tw.talk(scout)
			f.msgs()
			if step, _ := f.progress(85); step != 2 {
				t.Fatalf("after the scout at step %d", step)
			}
			paidItems, paidStanding := kept()
			if paidItems == before && paidStanding == standing {
				t.Fatal("the first step gave nothing")
			}
			for drop := 0; drop < 2; drop++ {
				f.giveUp(85)
				if drop == 1 {
					f.relog()
				}
				f.take(giver)
				f.msgs()
				if step, _ := f.progress(85); step != 2 {
					t.Fatalf("drop %d: taken again at step %d, want 2", drop, step)
				}
				if i, s := kept(); i != paidItems || s != paidStanding {
					t.Fatalf("drop %d: holds %d badges at %d standing; want %d at %d", drop, i, s, paidItems, paidStanding)
				}
			}
			f.tw.talk(giver)
			f.tw.talk(scout)
			if step, done := f.progress(85); step != 0 || done != 1 {
				t.Fatalf("finish: step %d done %d", step, done)
			}
		})
	}
}
