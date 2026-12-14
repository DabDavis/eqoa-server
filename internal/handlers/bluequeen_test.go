package handlers

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

func TestBlueQueenPreviewFitsClient(t *testing.T) {
	raw, err := os.ReadFile("../../tools/icetomb_loot.json")
	if err != nil {
		t.Fatal(err)
	}
	var recipe struct {
		Items []struct {
			Name    string
			Classes int
		}
		Costs []int
	}
	if err := json.Unmarshal(raw, &recipe); err != nil {
		t.Fatal(err)
	}
	if len(recipe.Items) != 6 || len(recipe.Costs) != 2 {
		t.Fatal("expected six pieces with two upgrades each")
	}
	tiers := []string{"Rusty ", "Uncharged ", "Ascended "}
	for _, item := range recipe.Items {
		for i, cost := range recipe.Costs {
			o := database.IcetombOffer{Name: tiers[i] + item.Name, Result: tiers[i+1] + item.Name, Cost: cost, ResultClassUse: item.Classes}
			for class := range 15 {
				choice := icetombChoice(o, class)
				q, prompt, labels := icetombPreview(o, class)
				warn := item.Classes&(1<<class) == 0
				if strings.HasPrefix(choice, "! ") != warn || strings.Contains(prompt, "can't equip") != warn ||
					(q.confirm == 1) != warn || !strings.Contains(prompt, o.Name+" -> "+o.Result) ||
					!strings.Contains(labels[q.confirm], fmt.Sprintf("%d Icetomb Orbs for %s", cost, o.Result)) {
					t.Fatalf("class %d: %q, %q, %q", class, choice, prompt, labels)
				}
				if utf8.RuneCountInString(prompt) > questAskChars {
					t.Fatalf("prompt would clip: %q", prompt)
				}
				for _, label := range append(labels, choice) {
					if utf8.RuneCountInString(label) > questAnswerChars {
						t.Fatalf("choice would clip: %q", label)
					}
				}
			}
		}
	}
}

func TestBlueQueenConfirmationAndReplay(t *testing.T) {
	r, npc, _ := mythicPortalRig(t)
	r.pa.Class = 6 // Rogue
	rig := newRaidLootRig(t, 2)
	claws := rig.item("Rusty Rimetalons", 1, 14, 1, 0, 16, 60)
	monk := rig.item("Uncharged Rimetalons", 1, 14, 1, 0, 16, 60)
	source := rig.item("Rusty Oath in Ice", 1, 14, 1, 0, 99, 60)
	next := rig.item("Uncharged Oath in Ice", 1, 14, 1, 0, 99, 60)
	final := rig.item("Ascended Oath in Ice", 1, 14, 1, 0, 99, 60)
	orb := rig.item(database.IcetombOrbName, 999, -1, 1, 0, 0, 0)
	inv := rig.f.inv
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := rig.f.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE TABLE icetomb_infusion(input INTEGER PRIMARY KEY,output INTEGER,orb INTEGER,cost INTEGER)")
	exec("INSERT INTO icetomb_infusion VALUES (?,?,?,2)", claws, monk, orb)
	exec("INSERT INTO icetomb_infusion VALUES (?,?,?,2),(?,?,?,6)", source, next, orb, next, final, orb)
	char := r.pa.CharServerID
	exec(`INSERT INTO charinventory(serverid,patternid,stackleft,remainHP,remaincharge,equiploc,location,listnumber)
        VALUES(?,?,1,90,0,-1,0,0),(?,?,8,0,0,-1,0,1),(?,?,1,90,0,-1,0,2)`, char, claws, char, orb, char, source)
	r.ih.heroicMarkInventory = inv
	items, err := inv.GetCharacterItems(char)
	if err != nil {
		t.Fatal(err)
	}
	list := newInvList(items)
	r.anna.SetInventoryList(list)
	npc.Name = "The Red Queen"
	if r.ih.blueQueenTalk(r.anna, r.pa, npc) {
		t.Fatal("the red queen offered an infusion")
	}
	npc.Name = entity.BlueQueenName
	npc.ModelID = int64(entity.BlueQueenModel)
	box := func() uint32 {
		t.Helper()
		heroicRaids.mu.Lock()
		defer heroicRaids.mu.Unlock()
		q := heroicRaids.asked[char]
		if q.infusion == nil {
			t.Fatal("missing infusion question")
		}
		return q.box
	}
	choose := func(cost string) uint32 {
		t.Helper()
		r.drain()
		r.talk(r.anna, npc)
		if got := askOf(t, r.msgs(r.anna)); !strings.Contains(got, "Oath in Ice (sword) - WAR/RAN/BRD/RGE - "+cost+" orbs") {
			t.Fatal(got)
		}
		r.ih.answerHeroicRaids(r.anna, r.pa, box(), 1)
		if got := askOf(t, r.msgs(r.anna)); !strings.Contains(got, "(Warrior, Ranger, Bard, Rogue)|Spend "+cost+" Icetomb Orbs") {
			t.Fatal(got)
		}
		return box()
	}
	check := func(piece, count int) {
		t.Helper()
		if list.held(piece) != 1 || list.held(orb) != count {
			t.Fatalf("client piece=%d count=%d", list.held(piece), list.held(orb))
		}
		rows, err := inv.GetCharacterItems(char)
		if err != nil {
			t.Fatal(err)
		}
		fresh := newInvList(rows)
		if fresh.held(piece) != 1 || fresh.held(orb) != count {
			t.Fatalf("database piece=%d count=%d", fresh.held(piece), fresh.held(orb))
		}
	}
	r.drain()
	r.talk(r.anna, npc)
	if got := askOf(t, r.msgs(r.anna)); !strings.Contains(got, "|! Rusty Rimetalons (claws) - Monk only - 2 orbs|Rusty Oath in Ice") {
		t.Fatal(got)
	}
	r.ih.answerHeroicRaids(r.anna, r.pa, box(), 0)
	if got := askOf(t, r.msgs(r.anna)); !strings.Contains(got, "Your class can't equip this. Rusty Rimetalons -> Uncharged Rimetalons (Monk only)|Go back|Spend 2 Icetomb Orbs for Uncharged Rimetalons|Leave") {
		t.Fatal(got)
	}
	back := box()
	r.ih.answerHeroicRaids(r.anna, r.pa, back, 0)
	r.ih.answerHeroicRaids(r.anna, r.pa, back, 1) // stale spend after going back
	check(claws, 8)
	check(source, 8)
	cancel := choose("2")
	r.ih.answerHeroicRaids(r.anna, r.pa, cancel, 2)
	check(source, 8)
	far := choose("2")
	npc.X += 500
	r.ih.answerHeroicRaids(r.anna, r.pa, far, 0)
	npc.X -= 500
	check(source, 8)
	stale := choose("2")
	exec("UPDATE itempattern SET classuse=16 WHERE patternid=?", next)
	r.ih.answerHeroicRaids(r.anna, r.pa, stale, 0)
	check(source, 8)
	exec("UPDATE itempattern SET classuse=99 WHERE patternid=?", next)
	first := choose("2")
	r.ih.answerHeroicRaids(r.anna, r.pa, first, 0)
	r.ih.answerHeroicRaids(r.anna, r.pa, first, 0)
	check(next, 6)
	last := choose("6")
	r.ih.answerHeroicRaids(r.anna, r.pa, last, 0)
	check(final, 0)
	check(claws, 0)
}

func TestIcetombOrbsRollSingly(t *testing.T) {
	token := database.ItemPatternRecord{ItemName: database.IcetombOrbName, MaxStack: 999, Trade: 1}
	var loot []database.CharInventoryEntry
	for range 4 {
		loot = append(loot, database.CharInventoryEntry{Pattern: token, StackLeft: 1})
	}
	items, shares := splitShares(loot, nil)
	if len(items) != 4 || len(shares) != 0 || !raidCovers(&token, false) {
		t.Fatal("orbs must be four separate raid awards")
	}
	token.ItemName = "ordinary stack"
	if raidCovers(&token, true) {
		t.Fatal("ordinary stacks should not enter raid rolls")
	}
}
