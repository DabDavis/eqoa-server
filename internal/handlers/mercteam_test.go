package handlers

import (
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// mercteam.go: the board's saved teams. Saved, named in chat and called whole;
// what the mercs hold stays with their places, never doubled and never lost;
// refused where it must be, with nothing changed.

// teamRig is the merc fixture with its clock, its items, a board beside Anna
// and the hooks a typed name goes by.
func teamRig(t *testing.T) (*portalRig, *Mercs, *database.SQLiteDB, *entity.NPC) {
	t.Helper()
	r, m, db := newMercFixture(t)
	m.now = func() time.Time { return r.now }
	m.after = func(time.Duration, func()) {}
	r.gh.mercs = m
	invItems(t, db)
	return r, m, db, r.liaison()
}

// board talks to the board and opens its Saved teams: what was sent.
func (r *portalRig) board(lia *entity.NPC) []string {
	r.t.Helper()
	r.drain()
	r.talk(r.anna, lia)
	return r.answer(r.msgs(r.anna), mercTeamsAnswer)
}

// answerOf is the open box's answer that begins so.
func answerOf(t *testing.T, got []string, begins string) string {
	t.Helper()
	for _, g := range got {
		if strings.HasPrefix(g, "ask#") {
			for _, o := range strings.Split(g[strings.Index(g, "|")+1:], "|") {
				if strings.HasPrefix(o, begins) {
					return o
				}
			}
		}
	}
	t.Fatalf("no answer that begins %q in %q", begins, got)
	return ""
}

// settings is a hire's row less what is its place's or its hire's own time.
func settings(r database.MercRow) database.MercRow {
	r.Slot, r.Hired, r.DeadUntil = 0, time.Time{}, time.Time{}
	return r
}

// The whole of it at the board: three mercs, each set its own way, saved and
// named by a typed line no one hears; let go, three others hired in their
// place, also saved; the first team called by one answer, every setting of
// each back on its row and the mercs out; then the second.
func TestMercTeamSavedNamedAndCalled(t *testing.T) {
	r, m, db, lia := teamRig(t)
	char := r.pa.CharServerID

	// nothing hired and nothing saved
	if got := r.board(lia); !hasMsg(got, "box:Mercenary Recruitment: "+mercTeamsNone) {
		t.Fatalf("with no merc and no team: %q", got)
	}

	m.hireWith(r.anna, r.pa, 0, 2, 1, 1)  // a dark elf woman warrior, Pillar
	m.hireWith(r.anna, r.pa, 13, 0, 0, 1) // a wizard, Mental
	m.hireWith(r.anna, r.pa, 14, 0, 0, 1) // a Cocktail alchemist
	rows, _ := db.Mercs(char)
	for i := range rows {
		rows[i].Surname = []string{"Ironhand", "", "Vialis"}[i]
		rows[i].Master = []string{"Defender", "", "Alchemist Lord"}[i]
		rows[i].Pet = []string{"", "", "best"}[i]
		rows[i].Stance = i + 1
		rows[i].SpellsOff = [][]int{nil, {950, 951}, nil}[i]
		rows[i].SpellSlots = [][]int{{2295, 0, 0, 0, 0, 0, 0, 0, 0, 0}, {0, 950, 0, 0, 0, 0, 0, 0, 0, 7}, nil}[i]
		rows[i].Offensive, rows[i].AoE = i == 1, i == 2
		rows[i].HideHelm, rows[i].HideLook = i == 0, i == 1
		rows[i].Face, rows[i].HairColor, rows[i].HairLength, rows[i].HairStyle = i+1, i+2, i+3, i+4
		if err := db.SetMerc(rows[i]); err != nil {
			t.Fatal(err)
		}
	}
	first, _ := db.Mercs(char)

	got := r.board(lia)
	if !hasMsg(got, "box:Mercenary Recruitment: I can keep two teams*") || !strings.HasSuffix(got[len(got)-1], "|"+mercTeamSave) {
		t.Fatalf("the first time: %q", got)
	}
	got = r.answer(got, mercTeamSave)
	if !strings.HasSuffix(got[0], "|Team 1: empty|Team 2: empty") {
		t.Fatalf("which team: %q", got)
	}
	got = r.answer(got, "Team 1: empty")
	if !strings.HasSuffix(got[len(got)-1], "Saved as Team 1. Will you name it?|I will type a name|Keep the name Team 1") {
		t.Fatalf("saved: %q", got)
	}
	got = r.answer(got, mercTeamNameYes)
	if !hasMsg(got, "chat:Type a name for Team 1 in chat, up to 6 letters or numbers*") {
		t.Fatalf("listening: %q", got)
	}
	r.drain()
	r.say(r.anna, "Raid 1")
	r.want("Cora, beside her", r.msgs(r.cora))
	r.want("Anna", r.msgs(r.anna), "chat:Your team is now named Raid 1.")
	r.say(r.anna, "hello") // the board listens no more
	r.want("Cora", r.msgs(r.cora), "chat:Anna: hello")

	// the second team
	m.Command(r.anna, r.pa, "dismiss all")
	m.hireWith(r.anna, r.pa, 9, 0, 0, 1)
	m.hireWith(r.anna, r.pa, 1, 0, 0, 0)
	second, _ := db.Mercs(char)
	got = r.answer(r.board(lia), mercTeamSave)
	if !strings.HasSuffix(got[0], "|Raid 1: Warrior, Wizard, Alchemist|Team 2: empty") {
		t.Fatalf("which team, one saved: %q", got)
	}
	got = r.answer(got, "Team 2: empty")
	if got = r.answer(got, "Keep the name Team 2"); len(got) != 0 {
		t.Errorf("a name kept says %q", got)
	}
	r.say(r.anna, "Other")
	r.want("Cora", r.msgs(r.cora), "chat:Anna: Other") // none listened for

	// the first called: one answer, no question (both teams are saved)
	got = r.board(lia)
	if !strings.HasSuffix(got[0], "|Raid 1: Warrior, Wizard, Alchemist|Team 2: Cleric, Ranger|"+mercTeamSave+"|"+mercTeamRename) {
		t.Fatalf("two saved: %q", got)
	}
	got = r.answer(got, "Raid 1: Warrior, Wizard, Alchemist")
	if !hasMsg(got, "box:Mercenary Recruitment: Raid 1 is your team now: *") {
		t.Fatalf("called: %q", got)
	}
	check := func(want []database.MercRow) {
		t.Helper()
		now, _ := db.Mercs(char)
		out := r.gw.MercInfosOf(r.anna)
		if len(now) != len(want) || len(out) != len(want) {
			t.Fatalf("%d hired and %d out, want %d", len(now), len(out), len(want))
		}
		for _, w := range want {
			i := slices.IndexFunc(now, func(x database.MercRow) bool { return x.Name == w.Name })
			if i < 0 {
				t.Fatalf("%s is not hired: %+v", w.Name, now)
			}
			if !reflect.DeepEqual(settings(now[i]), settings(w)) {
				t.Errorf("%s came as\n%+v, saved as\n%+v", w.Name, settings(now[i]), settings(w))
			}
			j := slices.IndexFunc(out, func(x entity.MercInfo) bool { return x.Slot == now[i].Slot })
			if j < 0 || out[j].Name != w.Name || out[j].Class != w.Class || out[j].Race != w.Race || out[j].Sex != w.Sex ||
				int(out[j].Stance) != w.Stance || out[j].HP != out[j].MaxHP {
				t.Errorf("%s out: %+v", w.Name, out)
			}
		}
	}
	check(first)
	if _, slots, set, ok := r.gw.MercLoadout(r.anna, 1); !ok || !set || !slices.Contains(slots, 2295) {
		t.Errorf("the warrior's slots in the world: %v %v %v", slots, set, ok)
	}
	r.answer(r.board(lia), "Team 2: Cleric, Ranger")
	check(second)
	r.answer(r.board(lia), "Raid 1: Warrior, Wizard, Alchemist")
	check(first)
}

// What a merc holds stays in its place. A warrior's breastplate and greatsword
// stay on no wizard that may not wear them, and come back on the warrior; what
// the wizard may wear it goes on wearing, unless it was taken off it before:
// each class finds its things as it left them, though the team was saved
// before it had any.
func TestMercTeamItemsStayWithTheirPlaces(t *testing.T) {
	r, m, db, lia := teamRig(t)
	char := r.pa.CharServerID
	const itWarPlate, itCharm = 910020, 910021
	putItem(t, db, database.ItemPatternRecord{PatternID: itWarPlate, ItemName: "Warplate", EquipSlot: 5, LevelReq: 1, ClassUse: 1})
	putItem(t, db, database.ItemPatternRecord{PatternID: itCharm, ItemName: "Charm of All", EquipSlot: 4, LevelReq: 1})

	save := func(team int) {
		t.Helper()
		m.saveTeam(r.anna, r.pa, lia.ServerID, team, true)
	}
	call := func(team int) []string {
		t.Helper()
		r.drain()
		m.useTeam(r.anna, r.pa, lia.ServerID, team, true)
		return r.msgs(r.anna)
	}
	at := func(pattern, want int) {
		t.Helper()
		if n, e := mercHas(t, db, char, 1, pattern); n != 1 || e != want {
			t.Errorf("item %d: the place holds %d, worn %d, want 1 and %d", pattern, n, e, want)
		}
	}
	m.hireWith(r.anna, r.pa, 13, 0, 0, -1)
	save(2) // the wizards' team
	m.Command(r.anna, r.pa, "dismiss")
	m.hireWith(r.anna, r.pa, 0, 0, 0, -1)
	save(1) // the warrior's, before it is given anything
	r.pack(db, [2]int{itWarPlate, 1}, [2]int{itGreatsword, 1}, [2]int{itCharm, 1}, [2]int{itPotion, 7})
	for _, w := range []string{"warplate", "greatsword", "charm of all", "volatile"} {
		m.Command(r.anna, r.pa, "give "+w)
	}
	for _, w := range []string{"warplate", "greatsword", "charm of all"} {
		m.Command(r.anna, r.pa, "equip "+w)
	}
	var ids []int
	items, _ := db.MercItems(char, 1)
	for _, it := range items {
		ids = append(ids, it.ID)
	}

	got := call(2) // the wizard
	at(itWarPlate, -1)
	at(itGreatsword, 16) // every class's here
	at(itCharm, 4)
	if n, _ := mercHas(t, db, char, 1, itPotion); n != 7 {
		t.Errorf("its potions: %d, want 7", n)
	}
	if !hasMsg(got, "chat:"+r.mercInfo(1).Name+" carries 1 of the items worn in its place before.*") {
		t.Errorf("the plate it cannot wear is not said: %q", got)
	}
	if info := r.mercInfo(1); info.Class != 13 || !info.Worn[16] {
		t.Errorf("the wizard out: %+v", info)
	}
	m.Command(r.anna, r.pa, "unequip charm of all") // not for the wizard
	call(1)
	at(itWarPlate, 5)
	at(itGreatsword, 16)
	at(itCharm, 4) // the warrior's, as it left it
	call(2)
	at(itWarPlate, -1)
	at(itGreatsword, 16)
	at(itCharm, -1) // and not the wizard's
	// a change made to the wizard's is the wizard's the next time too
	m.Command(r.anna, r.pa, "unequip greatsword")
	m.Command(r.anna, r.pa, "equip charm of all")
	call(1)
	at(itGreatsword, 16)
	call(2)
	at(itGreatsword, -1)
	at(itCharm, 4)

	// the same records all along, none made and none gone
	items, _ = db.MercItems(char, 1)
	var now []int
	for _, it := range items {
		now = append(now, it.ID)
	}
	slices.Sort(ids)
	slices.Sort(now)
	if !slices.Equal(ids, now) {
		t.Errorf("records %v, were %v", now, ids)
	}
	// a team called again leaves all as it is
	call(2)
	at(itGreatsword, -1)
	at(itCharm, 4)
	// and the item goes back to its owner's pack as ever
	m.Command(r.anna, r.pa, "take warplate")
	if packHas(t, db, char, itWarPlate) != 1 {
		t.Error("the plate did not come back")
	}
}

// A team smaller than the one it stands in for: the place left with no merc
// gives what it held back, to the pack, else (the pack full) to the keeping
// until /merc claim; the other places keep theirs.
func TestMercTeamSmallerGivesBack(t *testing.T) {
	for _, full := range []bool{false, true} {
		t.Run(fmt.Sprintf("pack full %v", full), func(t *testing.T) {
			r, m, db, lia := teamRig(t)
			char := r.pa.CharServerID
			m.hireWith(r.anna, r.pa, 0, 0, 0, -1)
			m.saveTeam(r.anna, r.pa, lia.ServerID, 1, true) // a warrior alone
			m.hireWith(r.anna, r.pa, 13, 0, 0, -1)
			r.pack(db, [2]int{itBreastplate, 1}, [2]int{itBuckler, 1})
			m.Command(r.anna, r.pa, "1 give mithril")
			m.Command(r.anna, r.pa, "2 give buckler")
			m.Command(r.anna, r.pa, "2 equip buckler")
			if full {
				r.pack(db, [2]int{itStone, 1})
				sessionInvList(r.anna).cap = 1
			}
			r.drain()
			m.useTeam(r.anna, r.pa, lia.ServerID, 1, true)
			if rows, _ := db.Mercs(char); len(rows) != 1 || rows[0].Class != 0 {
				t.Fatalf("hired: %+v", rows)
			}
			if out := r.gw.MercInfosOf(r.anna); len(out) != 1 || out[0].Class != 0 {
				t.Fatalf("out: %+v", out)
			}
			if n, _ := mercHas(t, db, char, 1, itBreastplate); n != 1 {
				t.Error("the warrior's breastplate left its place")
			}
			kept, _ := mercHas(t, db, char, database.MercKeeping, itBuckler)
			if pack := packHas(t, db, char, itBuckler); full && (kept != 1 || pack != 0) || !full && (kept != 0 || pack != 1) {
				t.Fatalf("the buckler: %d in the keeping, %d in the pack", kept, pack)
			}
			if full {
				if got := r.msgs(r.anna); !hasMsg(got, "red:"+fmt.Sprintf(mercKeptLine, 1)) {
					t.Errorf("the item that waits is not said: %q", got)
				}
				sessionInvList(r.anna).cap = 40
				m.Command(r.anna, r.pa, "claim")
				if packHas(t, db, char, itBuckler) != 1 {
					t.Error("/merc claim did not bring it")
				}
			}
		})
	}
}

// Hires in no saved team are named and asked about first: a no, or the box
// closed, changes nothing; a yes calls the team.
func TestMercTeamAsksOverUnsaved(t *testing.T) {
	r, m, db, lia := teamRig(t)
	char := r.pa.CharServerID
	m.hireWith(r.anna, r.pa, 13, 0, 0, -1)
	m.saveTeam(r.anna, r.pa, lia.ServerID, 1, true)
	m.Command(r.anna, r.pa, "dismiss")
	m.hireWith(r.anna, r.pa, 0, 0, 0, -1)
	was, _ := db.Mercs(char)
	for _, no := range []bool{true, false} {
		got := r.answer(r.board(lia), "Team 1: Wizard")
		if len(got) != 1 || !strings.HasSuffix(got[0], "In no saved team: "+was[0].Name+". Let them go and call Team 1?|Yes, call Team 1|No") {
			t.Fatalf("asked: %q", got)
		}
		if no {
			r.answer(got, "No")
		} else {
			r.pick(r.anna, boxID(got), 255)
		}
		if rows, _ := db.Mercs(char); !reflect.DeepEqual(rows, was) || r.mercInfo(1).Class != 0 {
			t.Fatalf("changed by a no: %+v", rows)
		}
	}
	r.answer(r.answer(r.board(lia), "Team 1: Wizard"), "Yes, call Team 1")
	if r.mercInfo(1).Class != 13 {
		t.Error("a yes did not call it")
	}
	// a team saved over another asks first, and keeps its name
	if err := db.SetMercTeamName(char, 1, "Solo"); err != nil {
		t.Fatal(err)
	}
	m.Command(r.anna, r.pa, "dismiss")
	m.hireWith(r.anna, r.pa, 0, 0, 0, -1)
	got := r.answer(r.answer(r.board(lia), mercTeamSave), "Solo: Wizard")
	if !strings.HasSuffix(got[0], "Replace Solo: Wizard with the mercenaries you have now?|"+mercTeamOverYes+"|No") {
		t.Fatalf("over a team: %q", got)
	}
	r.answer(got, "No")
	if teams, _ := db.MercTeams(char); teams[1].Mercs[0].Class != 13 {
		t.Error("replaced by a no")
	}
	got = r.answer(r.answer(r.board(lia), mercTeamSave), "Solo: Wizard")
	if got = r.answer(got, mercTeamOverYes); !strings.Contains(got[len(got)-1], "Saved as Solo.") {
		t.Errorf("replaced: %q", got)
	}
	if teams, _ := db.MercTeams(char); teams[1].Mercs[0].Class != 0 || teams[1].Name != "Solo" {
		t.Errorf("the team now: %+v", teams[1])
	}
}

// Refused with nothing changed: a creature fights the player or a merc, the
// player swings or is dead, Hardcore, or away from the board. The control: the
// same call after each is put right.
func TestMercTeamRefusals(t *testing.T) {
	r, m, db, lia := teamRig(t)
	char := r.pa.CharServerID
	m.hireWith(r.anna, r.pa, 13, 0, 0, -1)
	m.saveTeam(r.anna, r.pa, lia.ServerID, 1, true)
	m.Command(r.anna, r.pa, "dismiss")
	m.hireWith(r.anna, r.pa, 0, 0, 0, -1)
	r.pack(db, [2]int{itGreatsword, 1})
	m.Command(r.anna, r.pa, "give greatsword")
	m.Command(r.anna, r.pa, "equip greatsword")
	was, _ := db.Mercs(char)
	merc := r.gw.MercOf(r.anna)
	foe := &entity.NPC{ServerID: 7791, Name: "a rat", X: 5002, Y: 50, Z: 5000, Level: 5, HP: 50, MaxHP: 50}
	r.gw.NPCs[foe.ServerID] = foe
	for _, c := range []struct {
		name    string
		on, off func()
	}{
		{"a creature on the player", func() { foe.CurrentEnemy = r.pa.ServerID }, func() { foe.CurrentEnemy = 0 }},
		{"a creature on the merc", func() { foe.CurrentEnemy = merc }, func() { foe.CurrentEnemy = 0 }},
		{"the merc on its hate list", func() { foe.Threats = map[entity.EntityID]int64{merc: 5} }, func() { foe.Threats = nil }},
		{"the player swings", func() { r.pa.AttackTarget, r.pa.AutoAttack = foe.ServerID, true }, func() { r.pa.AttackTarget, r.pa.AutoAttack = 0, false }},
		{"dead", func() { r.pa.HP = 0 }, func() { r.pa.HP = 100 }},
		{"away from the board", func() { r.pa.X += float32(mercTeamReach) + 2 }, func() { r.pa.X -= float32(mercTeamReach) + 2 }},
		{"in another world", func() { lia.World = 2 }, func() { lia.World = 0 }},
	} {
		c.on()
		r.drain()
		m.useTeam(r.anna, r.pa, lia.ServerID, 1, true)
		got := r.msgs(r.anna)
		rows, _ := db.Mercs(char)
		_, worn := mercHas(t, db, char, 1, itGreatsword)
		if !reflect.DeepEqual(rows, was) || r.gw.MercOf(r.anna) != merc || worn != 16 {
			t.Errorf("%s: changed (%+v, sent %q)", c.name, rows, got)
		}
		if len(got) != 1 {
			t.Errorf("%s: said %q", c.name, got)
		}
		c.off()
	}
	m.useTeam(r.anna, r.pa, lia.ServerID, 1, true)
	if r.mercInfo(1).Class != 13 {
		t.Error("the control: not called")
	}
	m.useTeam(r.anna, r.pa, lia.ServerID, 2, true) // no such team
	if r.mercInfo(1).Class != 13 {
		t.Error("an empty team changed the mercs")
	}
}

// A place's rest after a death is the merc's that comes to it: it is not out
// until the rest ends, then comes by itself; the others come at once.
func TestMercTeamKeepsAPlacesRest(t *testing.T) {
	r, m, db, lia := teamRig(t)
	char := r.pa.CharServerID
	var later []func()
	m.after = func(_ time.Duration, f func()) { later = append(later, f) }
	m.hireWith(r.anna, r.pa, 13, 0, 0, -1)
	m.hireWith(r.anna, r.pa, 14, 0, 0, 1)
	m.saveTeam(r.anna, r.pa, lia.ServerID, 1, true)
	m.Command(r.anna, r.pa, "dismiss all")
	m.hireWith(r.anna, r.pa, 0, 0, 0, -1)
	m.hireWith(r.anna, r.pa, 9, 0, 0, -1)
	// the first dies
	until := r.now.Add(entity.MercRest)
	r.gw.DismissMerc(r.anna, 1, r.now)
	if err := db.SetMercRest(char, 1, until); err != nil {
		t.Fatal(err)
	}
	r.now = r.now.Add(10 * time.Second)
	r.drain()
	m.useTeam(r.anna, r.pa, lia.ServerID, 1, true)
	out := r.gw.MercInfosOf(r.anna)
	if len(out) != 1 || out[0].Slot != 2 {
		t.Fatalf("out: %+v", out)
	}
	row, ok, _ := db.Merc(char, 1)
	if !ok || !row.DeadUntil.Equal(until) || row.Class != 13 {
		t.Fatalf("the resting place's row: %+v %v", row, ok)
	}
	if got := r.msgs(r.anna); !hasMsg(got, "chat:"+fmt.Sprintf(mercRestLine, row.Name, 50)) {
		t.Errorf("the rest is not said: %q", got)
	}
	r.now = until.Add(time.Second)
	for _, f := range later {
		f()
	}
	if info := r.mercInfo(1); info.Class != 13 {
		t.Errorf("after its rest: %+v", info)
	}
}

// A saved name another's merc or a character took meanwhile gives way to a new
// one, said and kept by the team; its own others' names are no bar.
func TestMercTeamNameTakenMeanwhile(t *testing.T) {
	r, m, db, lia := teamRig(t)
	char := r.pa.CharServerID
	m.hireWith(r.anna, r.pa, 0, 0, 0, -1)
	m.hireWith(r.anna, r.pa, 13, 0, 0, -1)
	m.saveTeam(r.anna, r.pa, lia.ServerID, 1, true)
	saved, _ := db.MercTeams(char)
	taken, kept := saved[1].Mercs[0].Name, saved[1].Mercs[1].Name
	m.Command(r.anna, r.pa, "dismiss all")
	if err := db.SetMerc(database.MercRow{ServerID: 999, Slot: 1, Name: strings.ToUpper(taken), Class: 3, Path: -1}); err != nil {
		t.Fatal(err)
	}
	r.drain()
	m.useTeam(r.anna, r.pa, lia.ServerID, 1, true)
	one, two := r.mercInfo(1), r.mercInfo(2)
	if strings.EqualFold(one.Name, taken) || one.Class != 0 || two.Name != kept {
		t.Fatalf("out: %q and %q (%q was taken)", one.Name, two.Name, taken)
	}
	if got := r.msgs(r.anna); !hasMsg(got, "chat:"+fmt.Sprintf(mercTeamNewName, taken, "Warrior", one.Name)) {
		t.Errorf("the new name is not said: %q", got)
	}
	// the team has the new name from now on: called again, no one is unsaved
	r.now = r.now.Add(3 * time.Hour)
	m.useTeam(r.anna, r.pa, lia.ServerID, 1, false)
	if got := r.mercInfo(1).Name; got != one.Name {
		t.Errorf("called again, it is %q, was %q", got, one.Name)
	}
}

// A name typed: too long, a mark in it or a filtered word is refused and the
// board listens on; a command and a line after a 0x000E are no names; a minute
// later, or away from the board, the line is the room's. Shout and guild mode
// are heard by the board alone too.
func TestMercTeamNameTyped(t *testing.T) {
	r, m, db, lia := teamRig(t)
	char := r.pa.CharServerID
	name := func() string {
		t.Helper()
		teams, err := db.MercTeams(char)
		if err != nil {
			t.Fatal(err)
		}
		return teams[1].Label()
	}
	m.hireWith(r.anna, r.pa, 0, 0, 0, -1)
	m.saveTeam(r.anna, r.pa, lia.ServerID, 1, true)
	listen := func() {
		t.Helper()
		// one team saved: naming it listens at once
		if got := r.answer(r.board(lia), mercTeamRename); !hasMsg(got, "chat:Type a name for "+name()+" in chat*") {
			t.Fatalf("listening: %q", got)
		}
		r.drain()
	}
	listen()
	for _, c := range []struct{ typed, says string }{
		{"Raiders", fmt.Sprintf(mercTeamNameLong, "Raiders", 7, 6)},
		{"a b c d", fmt.Sprintf(mercTeamNameLong, "a b c d", 7, 6)},
		{"a|b", mercTeamNameBad},
		{"Räid", mercTeamNameBad},
		{"fuck", mercTeamNameNot},
		{"f u ck", mercTeamNameNot},
		{"fu1ck", mercTeamNameNot},  // a digit in it
		{"5h1t", mercTeamNameNot},   // digits for its letters
		{"an ass", mercTeamNameNot}, // its second word alone
	} {
		r.say(r.anna, c.typed)
		r.want("Cora, at "+c.typed, r.msgs(r.cora))
		r.want("Anna, at "+c.typed, r.msgs(r.anna), "red:"+c.says)
	}
	if name() != "Team 1" {
		t.Fatalf("a refused name is kept: %q", name())
	}
	r.say(r.anna, "/merc") // a command passes
	if got := r.msgs(r.anna); !hasMsg(got, "chat:Your mercenary *") {
		t.Errorf("/merc while the board listens: %q", got)
	}
	r.mode(r.anna, ChatModeSay) // a /say's own line
	r.say(r.anna, "Said")
	r.want("Cora", r.msgs(r.cora), "chat:Anna: Said")
	r.now = r.now.Add(2 * time.Second)
	r.drain()
	r.say(r.anna, "  My   2 ")
	r.want("Cora", r.msgs(r.cora))
	if name() != "My 2" {
		t.Errorf("named %q", name())
	}

	listen()
	r.h.shoutLine(r.anna, r.pa, plainText("Shout"))
	r.want("Cora", r.msgs(r.cora))
	if name() != "Shout" {
		t.Errorf("named in shout mode: %q", name())
	}
	listen()
	r.gh.chatLine(r.anna, r.pa, plainText("Guild"))
	r.want("Cora", r.msgs(r.cora))
	if name() != "Guild" {
		t.Errorf("named in guild mode: %q", name())
	}

	listen()
	r.now = r.now.Add(mercTeamNameWait + time.Second)
	r.say(r.anna, "Late")
	r.want("Cora", r.msgs(r.cora), "chat:Anna: Late")
	listen()
	r.pa.X += float32(mercTeamReach) + 2
	r.say(r.anna, "Away")
	r.want("Cora", r.msgs(r.cora), "chat:Anna: Away")
	r.pa.X -= float32(mercTeamReach) + 2
	r.say(r.anna, "Back") // the wait ended with it
	r.want("Cora", r.msgs(r.cora), "chat:Anna: Back")
	if name() != "Guild" {
		t.Errorf("named by a line of the room's: %q", name())
	}
	// each is in the GMs' Pet renames, the filter's catches as such
	logged := renameLog(t, db, char)
	for _, want := range []string{"filtered merc team 5h1t: a word the name filter refuses", "refused merc team Raiders: ",
		"renamed merc team My   2: "} {
		if !slices.ContainsFunc(logged, func(l string) bool { return strings.HasPrefix(l, want) }) {
			t.Errorf("not logged: %q in %q", want, logged)
		}
	}
	// another's line is never the name
	listen()
	r.say(r.cora, "Coras")
	if name() != "Guild" {
		t.Errorf("another player named it %q", name())
	}
}

// Who takes which place: the merc still there its own, then one of the class,
// then the saved place where a merc stands, then any such; only then an empty
// place.
func TestMercTeamPlaces(t *testing.T) {
	row := func(slot, class int, name string) database.MercRow {
		return database.MercRow{Slot: slot, Class: class, Name: name}
	}
	for _, c := range []struct {
		name        string
		team, hires []database.MercRow
		want        []int
	}{
		{name: "none hired: as saved", team: []database.MercRow{row(1, 0, "A"), row(3, 9, "B")}, want: []int{1, 3}},
		{name: "its class's place", team: []database.MercRow{row(1, 9, "A"), row(2, 0, "B"), row(3, 1, "C")},
			hires: []database.MercRow{row(1, 0, "X"), row(2, 9, "Y"), row(3, 13, "Z")}, want: []int{2, 1, 3}},
		{name: "itself before its class", team: []database.MercRow{row(1, 4, "A"), row(2, 4, "B")},
			hires: []database.MercRow{row(1, 4, "B"), row(2, 4, "A")}, want: []int{2, 1}},
		{name: "a place with a merc before an empty one", team: []database.MercRow{row(2, 9, "A"), row(3, 13, "B")},
			hires: []database.MercRow{row(1, 0, "X")}, want: []int{1, 3}},
		{name: "smaller: its class's place", team: []database.MercRow{row(1, 13, "A")},
			hires: []database.MercRow{row(1, 0, "X"), row(2, 9, "Y"), row(3, 13, "Z")}, want: []int{3}},
	} {
		if got := mercTeamPlaces(c.team, c.hires); !slices.Equal(got, c.want) {
			t.Errorf("%s: places %v, want %v", c.name, got, c.want)
		}
	}
}

// How a place's things are refitted: a thrown weapon beside a sword stays with
// it; a two-hander its class wore last goes on before the shield the class
// before wore; a knight holds no second weapon; a cape and an item of another
// class or race, or above the level, are carried. Nothing shares a slot.
func TestMercRefit(t *testing.T) {
	item := func(id, wear, loc int, wore map[int]int, change ...func(*database.ItemPatternRecord)) database.MercItem {
		it := database.MercItem{ID: id, Slot: 1, EquipLoc: loc, Wore: wore,
			Pattern: database.ItemPatternRecord{PatternID: 5000 + id, EquipSlot: wear, ClassUse: 32767, RaceUse: 32767, LevelReq: 1}}
		for _, f := range change {
			f(&it.Pattern)
		}
		return it
	}
	for _, c := range []struct {
		name     string
		was, now int
		items    []database.MercItem
		want     map[int]int
		off      int
	}{
		{name: "a sword and a thrown weapon", was: 0, now: 1, items: []database.MercItem{item(1, 12, 14, nil), item(2, 17, 18, nil)},
			want: map[int]int{1: 14, 2: 18}},
		{name: "its own two-hander, not the shield before it", was: 0, now: 9,
			items: []database.MercItem{item(1, 13, 17, nil), item(2, 15, -1, map[int]int{9: 16})}, want: map[int]int{1: -1, 2: 16}, off: 1},
		{name: "a knight's second weapon", was: 0, now: 2, items: []database.MercItem{item(1, 14, 14, nil), item(2, 14, 15, nil)},
			want: map[int]int{1: 14, 2: -1}, off: 1},
		{name: "carried by its class before", was: 0, now: 9, items: []database.MercItem{item(1, 4, 4, map[int]int{9: -1})},
			want: map[int]int{1: -1}, off: 1},
		{name: "another class's, race's, a level above", was: 0, now: 13, items: []database.MercItem{
			item(1, 5, 5, nil, func(p *database.ItemPatternRecord) { p.ClassUse = 1 }),
			item(2, 4, 4, nil, func(p *database.ItemPatternRecord) { p.RaceUse = 1 << 5 }),
			item(3, 9, 11, nil, func(p *database.ItemPatternRecord) { p.LevelReq = 60 }),
			item(4, 8, 10, nil)}, want: map[int]int{1: -1, 2: -1, 3: -1, 4: 10}, off: 3},
		{name: "two in one slot", was: 0, now: 13, items: []database.MercItem{item(1, 4, 4, nil), item(2, 4, -1, map[int]int{13: 4})},
			want: map[int]int{1: -1, 2: 4}, off: 1},
		{name: "a slot its wear has not", was: 0, now: 13, items: []database.MercItem{item(1, 4, -1, map[int]int{13: 9})},
			want: map[int]int{1: -1}},
		{name: "the same class: as it was", was: 0, now: 0, items: []database.MercItem{item(1, 5, 5, map[int]int{0: -1}), item(2, 15, -1, map[int]int{0: 16})},
			want: map[int]int{1: 5, 2: -1}},
	} {
		fits, off := mercRefit(c.items, c.was, database.MercRow{Class: c.now}, 30)
		if len(fits) != len(c.items) || off != c.off {
			t.Errorf("%s: %d fits and %d off, want %d and %d", c.name, len(fits), off, len(c.items), c.off)
			continue
		}
		for i, f := range fits {
			if f.EquipLoc != c.want[f.ID] {
				t.Errorf("%s: item %d in %d, want %d", c.name, f.ID, f.EquipLoc, c.want[f.ID])
			}
			if f.Wore[c.was] != c.items[i].EquipLoc {
				t.Errorf("%s: item %d's wore is %v after class %d had it in %d", c.name, f.ID, f.Wore, c.was, c.items[i].EquipLoc)
			}
		}
	}
}

// Called for a player grouped with its three mercs, the new ones take the
// group's places and the group is the same one, no box asked; alone with one
// merc and called for three, the same.
func TestMercTeamKeepsTheGroup(t *testing.T) {
	for _, mercs := range []int{3, 1} {
		t.Run(fmt.Sprintf("%d mercs", mercs), func(t *testing.T) {
			r, m, db, lia := teamRig(t)
			for _, class := range []int{13, 14, 1} {
				m.hire(r.anna, r.pa, class, 0, 0)
			}
			m.saveTeam(r.anna, r.pa, lia.ServerID, 1, true)
			m.Command(r.anna, r.pa, "dismiss all")
			for _, class := range []int{0, 9, 4}[:mercs] {
				m.hire(r.anna, r.pa, class, 0, 0)
			}
			r.gw.AskMercGroup(r.anna)
			r.gw.GroupAccept(r.anna, r.gw.IDSeenBy(r.anna, r.pa))
			group := r.pa.GroupID
			for _, info := range r.gw.MercInfosOf(r.anna) {
				if group == 0 || !info.Grouped {
					t.Fatalf("no group with its mercs: %d, %+v", group, info)
				}
			}
			m.useTeam(r.anna, r.pa, lia.ServerID, 1, true)
			out := r.gw.MercInfosOf(r.anna)
			if len(out) != 3 || r.pa.GroupID != group {
				t.Fatalf("%d out, group %d (was %d)", len(out), r.pa.GroupID, group)
			}
			for _, info := range out {
				if !info.Grouped {
					t.Errorf("%s is not in the group", info.Name)
				}
			}
			if rows, _ := db.Mercs(r.pa.CharServerID); len(rows) != 3 {
				t.Errorf("%d hired", len(rows))
			}
		})
	}
}

// No item is ever made or lost, whatever is done in whatever order: hires,
// dismissals, gives, wears, takes, saves, teams called and claims, the pack
// full at times. After each, every item counts what it did, the client's list
// is the pack, and each worn record is on a hired merc that may wear it, alone
// in its slot.
func TestMercTeamNeverMakesOrLosesAnItem(t *testing.T) {
	steps := 400
	if testing.Short() {
		steps = 80
	}
	for seed := int64(1); seed <= 6; seed++ {
		t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) {
			r, m, db, lia := teamRig(t)
			char := r.pa.CharServerID
			rnd := rand.New(rand.NewSource(seed))
			const extra = 910030
			for i, wear := range []int{3, 3, 6, 7, 8, 8, 12, 14, 14, 17, 18, 16} {
				rec := database.ItemPatternRecord{PatternID: extra + i, ItemName: fmt.Sprintf("Thing %c", 'A'+i), EquipSlot: wear, LevelReq: 1}
				if i%3 == 1 {
					rec.ClassUse = 1<<0 | 1<<9 | 1<<2 // a warrior's, a paladin's and a cleric's
				}
				putItem(t, db, rec)
			}
			all := map[int]int{itBreastplate: 2, itTooHigh: 1, itWizardsOnly: 1, itGreatsword: 2, itBuckler: 2, itStone: 1, itPotion: 60}
			names := []string{"mithril", "crown", "robe of the magi", "greatsword", "buckler", "lucky", "volatile"}
			for i := range 12 {
				all[extra+i] = 1
				names = append(names, fmt.Sprintf("thing %c", 'a'+i))
			}
			for id, n := range all {
				if id == itPotion {
					r.pack(db, [2]int{id, 30}, [2]int{id, 30})
					continue
				}
				for range n {
					r.pack(db, [2]int{id, 1})
				}
			}
			full := sessionInvList(r.anna).cap
			check := func(did string) {
				t.Helper()
				l := sessionInvList(r.anna)
				for id, n := range all {
					var held int
					if err := db.QueryRow(`SELECT COALESCE(SUM(stack), 0) FROM charmercitem WHERE serverid = ? AND patternid = ?`, char, id).Scan(&held); err != nil {
						t.Fatal(err)
					}
					pack := packHas(t, db, char, id)
					if held+pack != n {
						t.Fatalf("after %s: item %d counts %d held and %d in the pack, was %d", did, id, held, pack, n)
					}
					if l.held(id) != pack {
						t.Fatalf("after %s: item %d is %d on the client's list, %d in the pack", did, id, l.held(id), pack)
					}
				}
				rows, err := db.Mercs(char)
				if err != nil {
					t.Fatal(err)
				}
				for slot := 0; slot <= database.MercSlots; slot++ {
					i := slices.IndexFunc(rows, func(x database.MercRow) bool { return x.Slot == slot })
					items, err := db.MercItems(char, slot)
					if err != nil {
						t.Fatal(err)
					}
					if slot > 0 && i < 0 && len(items) > 0 {
						t.Fatalf("after %s: %d records in place %d, which has no merc", did, len(items), slot)
					}
					worn := map[int]int{}
					for _, it := range items {
						if it.EquipLoc < 0 {
							continue
						}
						if slot == 0 {
							t.Fatalf("after %s: %q is worn in the keeping", did, it.Pattern.ItemName)
						}
						if was, two := worn[it.EquipLoc]; two {
							t.Fatalf("after %s: records %d and %d share slot %d of place %d", did, was, it.ID, it.EquipLoc, slot)
						}
						worn[it.EquipLoc] = it.ID
						if why := cannotWear(mercWearer(rows[i], r.pa.Level), &it.Pattern); why != "" ||
							!slices.Contains(equipSlotsFor(it.Pattern.EquipSlot, rows[i].Class), it.EquipLoc) {
							t.Fatalf("after %s: a %s wears %q in %d (%s)", did, entity.ClassName(rows[i].Class), it.Pattern.ItemName, it.EquipLoc, why)
						}
					}
				}
				if out := r.gw.MercInfosOf(r.anna); len(out) != len(rows) {
					t.Fatalf("after %s: %d out, %d hired", did, len(out), len(rows))
				}
			}
			check("the start")
			called := 0
			for i := 0; i < steps; i++ {
				did := ""
				switch k := rnd.Intn(20); {
				case k < 3:
					class := []int{0, 1, 2, 4, 9, 13, 14}[rnd.Intn(7)]
					did = fmt.Sprintf("a hire of class %d", class)
					m.hireWith(r.anna, r.pa, class, rnd.Intn(3)*2, 0, -1)
				case k < 4:
					did = fmt.Sprintf("%d dismiss", 1+rnd.Intn(3))
					m.Command(r.anna, r.pa, did)
				case k < 13:
					did = fmt.Sprintf("%d %s %s", 1+rnd.Intn(3), []string{"give", "give", "equip", "equip", "unequip", "take"}[rnd.Intn(6)], names[rnd.Intn(len(names))])
					m.Command(r.anna, r.pa, did)
				case k < 14:
					did = "claim"
					m.Command(r.anna, r.pa, did)
				case k < 16:
					team := 1 + rnd.Intn(2)
					did = fmt.Sprintf("team %d saved", team)
					m.saveTeam(r.anna, r.pa, lia.ServerID, team, true)
				case k < 17:
					if sessionInvList(r.anna).cap == full {
						did, sessionInvList(r.anna).cap = "the pack made full", 1
					} else {
						did, sessionInvList(r.anna).cap = "the pack's room back", full
					}
				default:
					team := 1 + rnd.Intn(2)
					did = fmt.Sprintf("team %d called", team)
					m.useTeam(r.anna, r.pa, lia.ServerID, team, true)
					called++
				}
				r.now = r.now.Add(time.Second)
				r.drain()
				check(fmt.Sprintf("step %d, %s", i, did))
			}
			if called < steps/20 {
				t.Errorf("only %d teams called", called)
			}
			// everything comes back to its owner in the end
			sessionInvList(r.anna).cap = 1000
			m.Command(r.anna, r.pa, "dismiss all")
			m.Command(r.anna, r.pa, "claim")
			check("the end")
			for id, n := range all {
				if got := packHas(t, db, char, id); got != n {
					t.Errorf("item %d: %d back in the pack, want %d", id, got, n)
				}
			}
		})
	}
}

// A saved merc's name or surname the filter refuses now does not come back
// with its team: a name gives way to a new one; a surname, alone or read with
// its name, is taken off; each said, and kept by the team. The others keep
// theirs.
func TestMercTeamNeverBringsBackAFilteredName(t *testing.T) {
	r, m, db, lia := teamRig(t)
	char := r.pa.CharServerID
	for _, class := range []int{0, 13, 14} {
		m.hire(r.anna, r.pa, class, 0, 0)
	}
	rows, _ := db.Mercs(char)
	// as set before the filter refused them
	rows[0].Name, rows[0].Surname = "Dickhead", "Vale"
	rows[1].Name, rows[1].Surname = "Dic", "Kley"
	rows[2].Surname = "Stoneheart"
	for _, row := range rows {
		if err := db.SetMerc(row); err != nil {
			t.Fatal(err)
		}
	}
	m.saveTeam(r.anna, r.pa, lia.ServerID, 1, true)
	r.drain()
	m.useTeam(r.anna, r.pa, lia.ServerID, 1, true)
	now, _ := db.Mercs(char)
	if len(now) != 3 || now[0].Name == "Dickhead" || refusedName(now[0].Name) || now[0].Surname != "Vale" ||
		now[1].Name != "Dic" || now[1].Surname != "" || now[2].Name != rows[2].Name || now[2].Surname != "Stoneheart" {
		t.Fatalf("hired: %+v", now)
	}
	if r.mercInfo(1).Name != now[0].Name {
		t.Errorf("out as %q", r.mercInfo(1).Name)
	}
	got := r.msgs(r.anna)
	for _, want := range []string{fmt.Sprintf(mercTeamNewName, "Dickhead", "Warrior", now[0].Name), fmt.Sprintf(mercTeamNoSurname, "Dic")} {
		if !hasMsg(got, "chat:"+want) {
			t.Errorf("not said: %q in %q", want, got)
		}
	}
	teams, _ := db.MercTeams(char)
	for i, saved := range teams[1].Mercs {
		if saved.Name != now[i].Name || saved.Surname != now[i].Surname {
			t.Errorf("the team keeps %q %q, hired as %q %q", saved.Name, saved.Surname, now[i].Name, now[i].Surname)
		}
	}
}
