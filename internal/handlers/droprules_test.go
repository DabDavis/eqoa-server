package handlers

import (
	"fmt"
	"math"
	"math/rand"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// killFought is killFor with took characters in the fight.
func (f *questFixture) killFought(npc entity.EntityID, took, buffers int) {
	f.qe.killed(entity.KillCredit{NPCName: "Orc Pawn", NPCSpawn: npc, NPCID: npc, Died: time.Now(), Took: took, Buffers: buffers,
		Players: []entity.KillPlayer{{Session: f.tw.s, ServerID: f.sid, Name: "Talker"}}})
}

// A hunt and gather's drop by who fought: nothing while the rule is off, or the quest is no hunt and
// gather; on, a draw that misses the regular 50% lands for one and for two, not for four or a raid. An
// item's own rule goes before it. Each change holds with no restart.
func TestAHuntAndGathersDropByWhoFought(t *testing.T) {
	f := newQuestFixture(t)
	belt := f.pattern("slashed belt", 20)
	drops := lootQuest(f, belt) // 0.5
	f.qe.roll = func() float64 { return 0.7 }
	npc := entity.EntityID(800)
	check := func(what string, took, buffers int, want bool) {
		t.Helper()
		f.qe.dropRules.read = time.Time{} // the five seconds gone by
		npc++
		was := len(*drops)
		f.killFought(npc, took, buffers)
		if got := len(*drops) > was; got != want {
			t.Errorf("%s, %d fought: dropped %v, want %v", what, took, got, want)
		}
	}
	rule := func(set string) { f.exec(`UPDATE droprules SET ` + set) }
	rule(`solo = 1.8, duo = 1.5, trio = 1.2, quad = 0, most = 100`)
	f.exec(`UPDATE quests SET source = 'EQOA-Data HuntAndGather/malsis/belts' WHERE questid = 60`)
	f.qe.Reload()
	check("off", 1, 0, false)
	rule(`enabled = 1`)
	check("on", 1, 0, true)
	check("on", 2, 0, true)
	check("on", 3, 0, false) // 0.6
	check("on", 4, 0, false)
	check("on", 9, 0, false)
	check("on, no one known", 0, 0, false)
	check("buffers not counted", 1, 3, true)
	rule(`buffers = 1`)
	check("buffers counted", 1, 3, false)
	rule(`buffers = 0, most = 60`)
	check("capped at 60", 1, 0, false)
	rule(`most = 100, creature = 'a bat'`)
	check("another creature's", 1, 0, false)
	rule(`creature = ''`)
	f.exec(fmt.Sprintf(`INSERT INTO droprules (name, enabled, kind, refs) VALUES ('not belts', 1, 'item', '%d')`, belt))
	check("the item kept out", 1, 0, false)
	f.exec(`DELETE FROM droprules WHERE kind = 'item'`)
	f.exec(`UPDATE quests SET source = '' WHERE questid = 60`)
	f.qe.Reload()
	check("no hunt and gather", 1, 0, false)
	f.exec(`UPDATE droprules SET kind = 'quest', refs = '60'`)
	check("its own quest's rule", 1, 0, true)
}

// A creature's own loot with an item rule: over many kills the item drops at the rule's chance for one
// character, and at its regular one for four, as does everything else it drops.
func TestACreaturesOwnDropByWhoFought(t *testing.T) {
	db, h := ratesDB(t)
	h.dropRules = &dropRules{db: db}
	if _, err := db.Exec(`INSERT INTO droprules (name, enabled, kind, refs, unit, solo) VALUES ('swords', 1, 'item', ?, 'percent', 50)`, ratesSword); err != nil {
		t.Fatal(err)
	}
	r := rand.New(rand.NewSource(7))
	h.lootIntn, h.lootFloat = r.Intn, r.Float64
	npc := &entity.NPC{ServerID: ratesRow, NPCID: ratesNPCID, Name: "gnoll scout", Level: ratesLevel}
	rates := func(took int) map[int]float64 {
		const kills = 8000
		got := map[int]float64{}
		died := time.Now()
		h.heardKillRight(entity.KillCredit{NPCID: npc.ServerID, Died: died, Took: took, Players: []entity.KillPlayer{{ServerID: 1}}})
		for range kills {
			c := h.rollCorpse(npc, died, npc.LootLevel())
			seen := map[int]bool{}
			for _, it := range c.items {
				seen[it.Pattern.PatternID] = true
			}
			for id := range seen {
				got[id] += 1.0 / kills
			}
		}
		return got
	}
	solo, four := rates(1), rates(4)
	regular := h.ownChances(npc, npc.LootLevel())[ratesSword].chance
	if regular <= 0 || regular >= 0.5 {
		t.Fatalf("the sword's regular chance reads %v", regular)
	}
	if math.Abs(four[ratesSword]-regular) > 0.02 || math.Abs(solo[ratesSword]-0.5) > 0.02 {
		t.Errorf("the sword: four %.3f (want %.3f), one %.3f (want 0.5)", four[ratesSword], regular, solo[ratesSword])
	}
	if math.Abs(four[ratesFang]-solo[ratesFang]) > 0.03 || math.Abs(four[ratesAxe]-solo[ratesAxe]) > 0.02 {
		t.Errorf("the rest moved: %v and %v", four, solo)
	}
}

// As a server starts with the rules, none changes anything: every rule is off, a loot step's chance is its
// own for any number of fighters, and a corpse holds, roll for roll, what it holds with no rules at all.
func TestTheDropRulesComeChangingNothing(t *testing.T) {
	db, h := ratesDB(t)
	rules, err := db.DropRules()
	if err != nil || len(rules) == 0 {
		t.Fatalf("the rules a server starts with: %v (%v)", rules, err)
	}
	for _, r := range rules {
		if r.Enabled {
			t.Errorf("rule %q comes turned on", r.Name)
		}
	}
	d := &dropRules{db: db}
	qu := &database.Quest{ID: 1, Source: "EQOA-Data HuntAndGather/malsis/belts"}
	for took := 0; took <= 30; took++ {
		for _, ch := range []float64{0.001, 0.125, 0.18, 0.25, 0.33, 0.75, 1} {
			if got := d.questChance(entity.KillCredit{NPCName: "orc pawn", Took: took, Buffers: took}, qu, ratesSword, ch); got != ch {
				t.Errorf("%d fought: %v became %v", took, ch, got)
			}
		}
	}
	npc := &entity.NPC{ServerID: ratesRow, NPCID: ratesNPCID, Name: "gnoll scout", Level: ratesLevel}
	corpses := func(rules *dropRules) string {
		h.dropRules = rules
		r := rand.New(rand.NewSource(11))
		h.lootIntn, h.lootFloat, h.coinRoll = r.Intn, r.Float64, r.Intn
		died, out := time.Unix(1, 0), ""
		for i := range 2000 {
			h.heardKillRight(entity.KillCredit{NPCID: npc.ServerID, Died: died, Took: 1 + i%6, Players: []entity.KillPlayer{{ServerID: 1}}})
			c := h.rollCorpse(npc, died, npc.LootLevel())
			for _, it := range c.items {
				out += fmt.Sprint(it.Pattern.PatternID, "x", it.StackLeft, " ")
			}
			out += fmt.Sprintln(c.tunar)
		}
		return out
	}
	if corpses(nil) != corpses(d) {
		t.Error("the rules, all off, changed what corpses hold")
	}
}
