package handlers

import (
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// signRows gives the handler these rows of signtext.
func signRows(h *InteractHandler, rows ...database.SignText) {
	m := make(map[int]database.SignText, len(rows))
	for _, r := range rows {
		m[r.NPCID] = r
	}
	h.SetSignTexts(func() (map[int]database.SignText, error) { return m, nil })
}

// A sign says its row of signtext, its lines in one dialogue box; the
// controls: a town's person beside it still says its town line, and an NPC
// a GM gave a row says it as a sign (never its town line), and without the
// row says its town line again.
func TestASignSaysItsWords(t *testing.T) {
	tw := newTalkWorld(t, 25403, 15725)
	const human = 0x70D898C6
	tw.w.SetPlayerModels(map[uint32]bool{human: true})
	tw.w.SetNPCFactions([]database.NPCFactionRow{{Name: "vahji shandun", World: -1, Faction: "Citizens of Freeport"},
		{Name: "dhea crier", World: -1, Faction: "Citizens of Freeport"},
		{Name: "signpost", World: -1, Faction: "Citizens of Freeport"}})
	tw.h.SetDialogLines(func() ([]database.NPCDialogLine, error) {
		return []database.NPCDialogLine{{ID: 1, Town: "Freeport", Line: "Gold talks in %t, %p.", Race: -1, Weight: 1}}, nil
	})
	road := database.SignText{NPCID: 702, Kind: database.SignKindRoad, Text: "North: Highpass Hold\nSouth: Freeport"}
	crier := database.SignText{NPCID: 703, Kind: database.SignKindGM, Text: "Hear ye: the Militia is hiring."}
	signRows(tw.h, road, crier)
	sign := tw.add(1, &entity.NPC{ServerID: 702, Name: "signpost", ModelID: SignBody, SpawnX: 25404, SpawnY: 54.1, SpawnZ: 15726})
	vahji := tw.add(2, &entity.NPC{ServerID: 691, Name: "Vahji Shandun", ModelID: human, SpawnX: 25403.2, SpawnY: 54.1, SpawnZ: 15725.3})
	dhea := tw.add(3, &entity.NPC{ServerID: 703, Name: "Dhea Crier", ModelID: human, SpawnX: 25402, SpawnY: 54.1, SpawnZ: 15724})

	tw.talk(sign)
	if m := questMsgs(tw.s); len(m) != 1 || m[0] != "box:North: Highpass Hold\nSouth: Freeport" {
		t.Errorf("the sign said %q", m)
	}
	tw.talk(vahji)
	if m := questMsgs(tw.s); len(m) != 1 || m[0] != "box:Vahji Shandun: Gold talks in Freeport, Talker." {
		t.Errorf("the control, the town's person beside it: %q", m)
	}
	tw.talk(dhea)
	if m := questMsgs(tw.s); len(m) != 1 || m[0] != "box:Hear ye: the Militia is hiring." {
		t.Errorf("a townsperson with a row is a sign: %q", m)
	}
	signRows(tw.h, road)
	tw.talk(dhea)
	if m := questMsgs(tw.s); len(m) != 1 || m[0] != "box:Dhea Crier: Gold talks in Freeport, Talker." {
		t.Errorf("the control, its row taken away: %q", m)
	}
}

// A sign never gives a quest nor has a step done at it: a sign named as a
// quest's giver offers nothing, and one named as a step's NPC does not do
// the step. The controls: the giver and the step's NPC on a body of their
// own offer the quest and do the step.
func TestASignGivesNoQuest(t *testing.T) {
	f := newQuestFixture(t)
	f.tw.h.SetSignTexts(f.db.SignTexts)
	f.exec(`INSERT INTO signtext (npcid, kind, text, source) VALUES (801, 'road', 'East: Freeport', 'ours')`)
	database.InvalidateSignText()
	defer database.InvalidateSignText()
	signMalsis := f.tw.add(1, &entity.NPC{ServerID: 801, Name: "Malsis", ModelID: SignBody, SpawnX: 25403.5, SpawnY: 54.1, SpawnZ: 15725.5})
	signKellina := f.tw.add(2, &entity.NPC{ServerID: 802, Name: "Kellina", ModelID: SignBody, SpawnX: 25404, SpawnY: 54.1, SpawnZ: 15726})
	malsis := f.tw.add(3, &entity.NPC{ServerID: 701, Name: "Malsis", SpawnX: 25403, SpawnY: 54.1, SpawnZ: 15725})
	kellina := f.tw.add(4, &entity.NPC{ServerID: 702, Name: "Kellina", SpawnX: 25404.5, SpawnY: 54.1, SpawnZ: 15726.5})

	f.tw.talk(signMalsis)
	m := f.msgs()
	if len(m) != 1 || m[0] != "box:East: Freeport" {
		t.Errorf("the sign named Malsis: %q, want its words alone", m)
	}
	f.tw.talk(malsis)
	m = f.msgs()
	f.want(m, "ask#*")
	f.tw.pick(boxID(m), 0)
	f.msgs()
	if s, _ := f.progress(10010); s != 1 {
		t.Fatalf("taken: step %d, want 1", s)
	}
	f.tw.talk(signKellina)
	if m := f.msgs(); len(m) != 0 {
		t.Errorf("the sign named Kellina, with no row and no npc_text: %q, want nothing", m)
	}
	if s, _ := f.progress(10010); s != 1 {
		t.Errorf("the step was done at a sign: step %d", s)
	}
	f.tw.talk(kellina)
	f.want(f.msgs(), "add:Bring Kellina two cracked ant pincers.")
}

// A sign with no row says world.npc_text's words for its name, else
// nothing at all; a board says its words and then the news row's, the news
// alone with no row of its own, and no other sign says the news.
func TestABoardSaysTheNews(t *testing.T) {
	tw := newTalkWorld(t, 25403, 15725)
	welcome := database.SignText{NPCID: 462, Kind: database.SignKindBoard, Text: "Welcome to Freeport."}
	road := database.SignText{NPCID: 702, Kind: database.SignKindRoad, Text: "East: Freeport"}
	news := database.SignText{NPCID: database.SignNewsID, Kind: database.SignKindNews, Text: "The bank opens at dawn."}
	board := tw.add(1, &entity.NPC{ServerID: 462, Name: "Freeport Announcements", ModelID: SignBody, SpawnX: 25404, SpawnY: 54.1, SpawnZ: 15726})
	sign := tw.add(2, &entity.NPC{ServerID: 702, Name: "signpost", ModelID: SignBody, SpawnX: 25402, SpawnY: 54.1, SpawnZ: 15724})
	bare := tw.add(3, &entity.NPC{ServerID: 2060, Name: "Neriak Announcements", ModelID: SignBody, SpawnX: 25403, SpawnY: 54.1, SpawnZ: 15726})
	unlisted := tw.add(4, &entity.NPC{ServerID: 705, Name: "signpost", ModelID: SignBody, SpawnX: 25404, SpawnY: 54.1, SpawnZ: 15724})

	say := func(id uint32) []string { tw.talk(id); return questMsgs(tw.s) }
	signRows(tw.h, welcome, road)
	if m := say(board); len(m) != 1 || m[0] != "box:Welcome to Freeport." {
		t.Errorf("the board with no news: %q", m)
	}
	signRows(tw.h, welcome, road, news)
	if m := say(board); len(m) != 1 || m[0] != "box:Welcome to Freeport.\n\nThe bank opens at dawn." {
		t.Errorf("the board with news: %q", m)
	}
	if m := say(sign); len(m) != 1 || m[0] != "box:East: Freeport" {
		t.Errorf("a road sign said %q, want no news", m)
	}
	if m := say(bare); len(m) != 1 || m[0] != "box:The bank opens at dawn." {
		t.Errorf("a board with no row: %q, want the news", m)
	}
	if m := say(unlisted); len(m) != 0 {
		t.Errorf("a sign with no row and no npc_text: %q, want nothing", m)
	}
	SetNPCText(map[string]string{"signpost": "Turn back."})
	defer SetNPCText(nil)
	if m := say(unlisted); len(m) != 1 || m[0] != "box:Turn back." {
		t.Errorf("a sign with no row, by world.npc_text: %q", m)
	}
	if m := say(sign); len(m) != 1 || m[0] != "box:East: Freeport" {
		t.Errorf("a sign's row comes before world.npc_text: %q", m)
	}
	// a GM's temporary copy is never a row's sign, whatever id the world gave it
	copied := tw.add(5, &entity.NPC{ServerID: 702, Name: "Guard Kelsy", Temporary: true, SpawnX: 25403, SpawnY: 54.1, SpawnZ: 15724})
	if m := say(copied); len(m) != 0 {
		t.Errorf("a temporary NPC with a sign's id: %q, want nothing", m)
	}
}

// What a sign says goes as CLIENT shows it: a '%' doubled (its text expander
// reads %x as a code and %% as a '%'), and a text past a box in boxes of at
// most 217 characters.
func TestASignsWordsOnTheWire(t *testing.T) {
	tw := newTalkWorld(t, 25403, 15725)
	long := strings.Repeat("The road east is long and the bandits are many. ", 8)
	signRows(tw.h, database.SignText{NPCID: 702, Kind: database.SignKindGM, Text: "Taxes: 10%p of all goods"},
		database.SignText{NPCID: 703, Kind: database.SignKindGM, Text: long})
	odd := tw.add(1, &entity.NPC{ServerID: 702, Name: "signpost", ModelID: SignBody, SpawnX: 25404, SpawnY: 54.1, SpawnZ: 15726})
	wordy := tw.add(2, &entity.NPC{ServerID: 703, Name: "signpost", ModelID: SignBody, SpawnX: 25402, SpawnY: 54.1, SpawnZ: 15724})
	tw.talk(odd)
	if m := questMsgs(tw.s); len(m) != 1 || m[0] != "box:Taxes: 10%%p of all goods" {
		t.Errorf("the box: %q", m)
	}
	tw.talk(wordy)
	m := questMsgs(tw.s)
	if len(m) < 2 {
		t.Fatalf("%d characters in %d boxes", len(long), len(m))
	}
	var said []string
	for _, b := range m {
		text := strings.TrimPrefix(b, "box:")
		if len([]rune(text)) > questBoxChars {
			t.Errorf("a box of %d characters", len([]rune(text)))
		}
		said = append(said, text)
	}
	if strings.Join(said, " ") != strings.TrimSpace(long) {
		t.Errorf("the boxes lost words: %q", said)
	}
}

// tools/seed_signs.py finds the signs by the body handlers stand them on.
func TestSeedSignsKeepsTheSignBody(t *testing.T) {
	src, err := os.ReadFile("../../tools/seed_signs.py")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^SIGN_BODY = 0x([0-9A-Fa-f]+)$`).FindSubmatch(src)
	if m == nil {
		t.Fatal("tools/seed_signs.py has no SIGN_BODY")
	}
	if v, _ := strconv.ParseUint(string(m[1]), 16, 32); v != SignBody {
		t.Errorf("the tool's SIGN_BODY is 0x%X, the server's 0x%X", v, SignBody)
	}
}

// A town's board gives its boon to whoever says yes to it, after its words
// (entity/boon.go: the Boon of its town, its buff visual played and a line in
// chat), and a second talk renews it (its line alone); a board by its name
// alone with nothing to say (Qeynos's) gives its own in its place. The
// control: a road sign beside them gives none.
func TestABoardGivesItsTownsBoon(t *testing.T) {
	tw := newTalkWorld(t, 25403, 15725)
	tw.p.HP, tw.p.MaxHP = 100, 100 // alive: the dead are given none
	tw.s.SetPlayerObjectID(4242)
	signRows(tw.h, database.SignText{NPCID: 462, Kind: database.SignKindBoard, Text: "Welcome to Freeport."},
		database.SignText{NPCID: 702, Kind: database.SignKindRoad, Text: "North: Highpass Hold"})
	board := tw.add(1, &entity.NPC{ServerID: 462, Name: "Freeport Announcements", ModelID: SignBody, SpawnX: 25404, SpawnY: 54.1, SpawnZ: 15726})
	road := tw.add(2, &entity.NPC{ServerID: 702, Name: "signpost", ModelID: SignBody, SpawnX: 25403.5, SpawnY: 54.1, SpawnZ: 15725.5})
	qeynos := tw.add(3, &entity.NPC{ServerID: 9001, Name: "Qeynos Announcements", ModelID: SignBody, SpawnX: 25402.5, SpawnY: 54.1, SpawnZ: 15724.5})
	boons := func() []string {
		var on []string
		for _, e := range tw.p.Effects {
			if e.SpellID == entity.BoonEffectID {
				on = append(on, e.Name)
			}
		}
		return on
	}

	tw.talk(road)
	if m := questMsgs(tw.s); !slices.Equal(m, []string{"box:North: Highpass Hold"}) || len(tw.p.Effects) != 0 {
		t.Fatalf("the control, a road sign: %q, %d effects", m, len(tw.p.Effects))
	}
	tw.talk(board)
	m := questMsgs(tw.s)
	if len(boons()) != 0 || !slices.Contains(m, "box:Welcome to Freeport.") || !hasAskOf(m, boonYes) {
		t.Fatalf("the board, before an answer: %q, boons %q", m, boons())
	}
	tw.pick(boxID(m), 0)
	if m := questMsgs(tw.s); !slices.Equal(m, []string{"op:00B1",
		"chat:You have been blessed by the Boon of Freeport: double experience for 4 hours of play.",
		"chat:" + boonEndLine}) {
		t.Errorf("the yes: %q", m)
	}
	if on := boons(); !slices.Equal(on, []string{"Boon of Freeport"}) {
		t.Fatalf("boons on: %q", on)
	}
	tw.talk(board)
	if m := questMsgs(tw.s); !slices.Equal(m, []string{"box:Welcome to Freeport.",
		"chat:The Boon of Freeport renews your blessing: double experience for 4 hours of play.",
		"chat:The board renews your Spirit of the Wolf for an hour of play. A hostile act ends it."}) {
		t.Errorf("the second talk: %q", m)
	}
	tw.talk(qeynos)
	if m := questMsgs(tw.s); !slices.Equal(m, []string{
		"chat:The Boon of Qeynos renews your blessing: double experience for 4 hours of play.",
		"chat:The board renews your Spirit of the Wolf for an hour of play. A hostile act ends it."}) {
		t.Errorf("Qeynos's board: %q", m)
	}
	if on := boons(); !slices.Equal(on, []string{"Boon of Qeynos"}) {
		t.Errorf("boons on: %q", on)
	}
}

// A board's town is its name without "Announcements" (Surefall's board spells
// it with one n); a name without the word is its own town.
func TestBoardTown(t *testing.T) {
	for name, want := range map[string]string{"Freeport Announcements": "Freeport", "Surefall Anouncements": "Surefall",
		"Halas announcement": "Halas", "Town Crier": "Town Crier", "Announcements": ""} {
		if got := BoardTown(name); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}

// A player entering the world with no boon on is told where it is, once a
// session; one with a boon on is told nothing, and nobody is when the boards
// give none (100%).
func TestALoginIsToldWhereTheBoonIs(t *testing.T) {
	tw := newTalkWorld(t, 25403, 15725)
	tw.p.HP, tw.p.MaxHP = 100, 100
	tw.h.tellBoon(tw.s)
	if m := questMsgs(tw.s); !slices.Equal(m, []string{"chat:The Boon is available at all City Announcements: double experience for 4 hours of play."}) {
		t.Fatalf("the login's line: %q", m)
	}
	tw.h.tellBoon(tw.s)
	if m := questMsgs(tw.s); len(m) != 0 {
		t.Errorf("told twice in a session: %q", m)
	}

	with := newTalkWorld(t, 25403, 15725)
	with.p.HP, with.p.MaxHP = 100, 100
	with.w.GiveBoon(with.s, "Halas", time.Now())
	questMsgs(with.s)
	with.h.tellBoon(with.s)
	if m := questMsgs(with.s); len(m) != 0 {
		t.Errorf("a player with a boon on was told: %q", m)
	}

	off := newTalkWorld(t, 25403, 15725)
	off.p.HP, off.p.MaxHP = 100, 100
	off.w.SetBoon(entity.Boon{Percent: 100})
	off.h.tellBoon(off.s)
	if m := questMsgs(off.s); len(m) != 0 {
		t.Errorf("with no boon given, a login was told: %q", m)
	}
}

// Petition 1140: "For alll announcement boards that currently give boon and sow, when players
// talk to them also give it a dialogue option so they can optionally get a 10 minute superior
// invisibility cast on them". A board asks after its boon and Spirit of the Wolf; a yes makes the player
// invisible, once for one asking; a no, or a road sign, gives nothing.
func TestABoardOffersInvisibility(t *testing.T) {
	spell := entity.SpellOfRow(&database.SpellPatternRecord{SpellID: BoardInvisSpellID, SpellName: "Superior Invisibility", AbilityLvl: 51, Scope: 1, CastTime: 3, Power: 434}, 0,
		"Target, Invis, 10min", `{"v":1,"scope":"target","target_type":"Friendly","harmful":false,"duration_s":600,"min_level":30,"effects":[{"id":"0264","type":"Invisible","kind":"invis","dispel_on_cast":true,"dispel_on_contact":true}]}`, 0)
	setup := func() (*talkWorld, uint32, uint32) {
		tw := newTalkWorld(t, 25403, 15725)
		tw.p.HP, tw.p.MaxHP, tw.p.Level = 100, 100, 5
		tw.s.SetPlayerObjectID(4242)
		tw.w.SetBoon(entity.Boon{Percent: 100}) // its question is TestABoardAsksBeforeItsBoon's
		tw.h.SetBoardInvis(func() (entity.CastSpell, bool) { return spell, true })
		signRows(tw.h, database.SignText{NPCID: 462, Kind: database.SignKindBoard, Text: "Welcome to Freeport."},
			database.SignText{NPCID: 702, Kind: database.SignKindRoad, Text: "North: Highpass Hold"})
		board := tw.add(1, &entity.NPC{ServerID: 462, Name: "Freeport Announcements", ModelID: SignBody, SpawnX: 25403.5, SpawnY: 54.1, SpawnZ: 15725.5})
		road := tw.add(2, &entity.NPC{ServerID: 702, Name: "signpost", ModelID: SignBody, SpawnX: 25403.5, SpawnY: 54.1, SpawnZ: 15725.5})
		return tw, board, road
	}
	tw, board, road := setup()
	tw.talk(road)
	if m := questMsgs(tw.s); !slices.Equal(m, []string{"box:North: Highpass Hold"}) {
		t.Errorf("a road sign asked: %q", m)
	}
	tw.talk(board)
	m := questMsgs(tw.s)
	id := boxID(m)
	if id&0xFF000000 != boardBoxMark {
		t.Fatalf("the board asked nothing: %q", m)
	}
	if tw.p.Invisible() {
		t.Fatal("invisible before the answer")
	}
	tw.pick(id, 0)
	if !tw.p.Invisible() {
		t.Fatalf("the yes did not land: %d effects", len(tw.p.Effects))
	}
	var n int
	for _, e := range tw.p.Effects {
		if e.Invis {
			n++
		}
	}
	if n != 1 || tw.p.Power != 0 {
		t.Errorf("%d invisibilities, %d power", n, tw.p.Power)
	}
	// the same box again gives nothing more
	tw.p.Effects = nil
	tw.pick(id, 0)
	if tw.p.Invisible() {
		t.Error("one asking gave twice")
	}

	tw2, board2, _ := setup()
	tw2.talk(board2)
	tw2.pick(boxID(questMsgs(tw2.s)), 1)
	if tw2.p.Invisible() {
		t.Error("the no made the player invisible")
	}
}

// Petition 1218: a board, and a town's other signs, offer one who has a
// place to go back to the way there, once; no experience comes back and the debt stands
// for a cleric's rez. A road's sign and one with no place offer nothing of it.
func TestBoardsAndTownSignsOfferTheWayBack(t *testing.T) {
	spell := entity.SpellOfRow(&database.SpellPatternRecord{SpellID: BoardInvisSpellID, SpellName: "Superior Invisibility", Power: 0},
		0, "Target, Invis, 10min", `{"v":1,"scope":"target","target_type":"Friendly","harmful":false,"duration_s":600,"min_level":1,"effects":[{"id":"01D7","type":"Invisibility","kind":"invis"}]}`, 0)
	tw := newTalkWorld(t, 25403, 15725)
	tw.p.HP, tw.p.MaxHP, tw.p.Level = 100, 100, 5
	tw.s.SetPlayerObjectID(4242)
	tw.w.SetBoon(entity.Boon{Percent: 100}) // its question is TestABoardAsksBeforeItsBoon's
	tw.h.SetBoardInvis(func() (entity.CastSpell, bool) { return spell, true })
	signRows(tw.h, database.SignText{NPCID: 462, Kind: database.SignKindBoard, Text: "Welcome to Freeport."},
		database.SignText{NPCID: 702, Kind: database.SignKindRoad, Text: "North: Highpass Hold"},
		database.SignText{NPCID: 703, Kind: database.SignKindBuilding, Text: "The Seafarer's Roost"})
	board := tw.add(1, &entity.NPC{ServerID: 462, Name: "Freeport Announcements", ModelID: SignBody, SpawnX: 25403.5, SpawnY: 54.1, SpawnZ: 15725.5, X: 25403.5, Y: 54.1, Z: 15725.5})
	road := tw.add(2, &entity.NPC{ServerID: 702, Name: "signpost", ModelID: SignBody, SpawnX: 25403.5, SpawnY: 54.1, SpawnZ: 15725.5, X: 25403.5, Y: 54.1, Z: 15725.5})
	house := tw.add(3, &entity.NPC{ServerID: 703, Name: "signpost", ModelID: SignBody, SpawnX: 25403.5, SpawnY: 54.1, SpawnZ: 15725.5, X: 25403.5, Y: 54.1, Z: 15725.5})
	died := func() {
		tw.p.Debt = 700
		tw.p.HP, tw.p.Power, tw.p.MaxPower = 95, 220, 300
		tw.p.Rez = entity.RezChance{Debt: 500, Until: time.Now().Add(10 * time.Minute), Placed: true, X: 1000, Y: 60, Z: 2000}
		tw.p.X, tw.p.Y, tw.p.Z = 25403, 54, 15725
	}
	gone := func() bool { return tw.p.X == 1000 && tw.p.Y == 60 && tw.p.Z == 2000 }

	// no place: a building's sign asks nothing, a board as it always did, its second answer no
	tw.talk(house)
	if m := questMsgs(tw.s); boxID(m) != 0 {
		t.Errorf("a sign with no place asked: %q", m)
	}
	tw.talk(board)
	id := boxID(questMsgs(tw.s))
	tw.pick(id, 1)
	if gone() || tw.p.Invisible() {
		t.Errorf("no place, a no: at %.0f, invisible %v", tw.p.X, tw.p.Invisible())
	}

	// a place: a road's sign still asks nothing
	died()
	tw.talk(road)
	if m := questMsgs(tw.s); boxID(m) != 0 {
		t.Errorf("a road sign asked: %q", m)
	}
	// the board: the way back is its second answer; the debt stands, the place is spent
	tw.talk(board)
	id = boxID(questMsgs(tw.s))
	tw.pick(id, 1)
	if !gone() || tw.p.Invisible() {
		t.Errorf("the board's way back: at (%.0f, %.0f, %.0f), invisible %v", tw.p.X, tw.p.Y, tw.p.Z, tw.p.Invisible())
	}
	if tw.p.Debt != 700 || tw.p.Rez.Debt != 500 || tw.p.Rez.Placed {
		t.Errorf("after it: debt %d, a rez's chance %+v", tw.p.Debt, tw.p.Rez)
	}
	if tw.p.HP != 20 || tw.p.Power != 0 {
		t.Errorf("board return gave %d HP and %d power", tw.p.HP, tw.p.Power)
	}
	// one trip: the same box does nothing, and a new talk offers no way back
	tw.p.X, tw.p.Y, tw.p.Z = 25403, 54, 15725
	tw.pick(id, 1)
	if gone() {
		t.Error("one asking took it twice")
	}
	tw.talk(house)
	if m := questMsgs(tw.s); boxID(m) != 0 {
		t.Errorf("a spent place asked: %q", m)
	}
	// the board's invisibility is still its first answer beside the way back
	died()
	tw.talk(board)
	id = boxID(questMsgs(tw.s))
	tw.pick(id, 0)
	if gone() || !tw.p.Invisible() {
		t.Errorf("the first answer: at %.0f, invisible %v", tw.p.X, tw.p.Invisible())
	}
	// a building's sign: its first answer no, so that clicking through moves no one, its second
	// the way back (Live petition 8215)
	tw.p.Effects = nil
	died()
	tw.talk(house)
	m := questMsgs(tw.s)
	if !lastAskOffers(m, "|"+boardInvisNo+"|"+signBackYes) {
		t.Errorf("the sign's answers: %q", m)
	}
	id = boxID(m)
	tw.pick(id, 0)
	if gone() || tw.p.Invisible() {
		t.Errorf("the sign's no: at %.0f, invisible %v", tw.p.X, tw.p.Invisible())
	}
	if tw.p.HP != 95 || tw.p.Power != 220 {
		t.Error("declining the sign changed HP or power")
	}
	tw.talk(house)
	id = boxID(questMsgs(tw.s))
	tw.pick(id, 1)
	if !gone() || tw.p.Invisible() {
		t.Errorf("the sign's yes: at %.0f, invisible %v", tw.p.X, tw.p.Invisible())
	}
	if tw.p.HP != 20 || tw.p.Power != 0 {
		t.Errorf("signpost return gave %d HP and %d power", tw.p.HP, tw.p.Power)
	}
}

// A sign whose name has an npctalk tree plays it in place of its words (the
// Isle of Dread's sign post, petitions 3109/3110/3122): node 1's question with
// its answers and Exit, an answer playing its node with the sign's name before
// its lines. The controls: a sign of another name says its words, and a board
// given a tree keeps its words.
func TestASignWithATalkTreePlaysIt(t *testing.T) {
	tw := newTalkWorld(t, 24646, 3311)
	signRows(tw.h, database.SignText{NPCID: 702, Kind: database.SignKindRoad, Text: "North: Halas"},
		database.SignText{NPCID: 703, Kind: database.SignKindBoard, Text: "Welcome to Graumord."})
	tree := map[int]database.TalkNode{
		1: {Says: []string{"Which of the isle's terrors would you hear of?"}, Choices: []database.TalkChoice{{Text: "Festering Jack", Next: 2}}},
		2: {Says: []string{"When the swarm stills, look away."}},
	}
	tw.h.SetTalkTrees(func() (map[string]map[int]database.TalkNode, error) {
		return map[string]map[int]database.TalkNode{"graumord signpost": tree, "graumord announcements": tree}, nil
	})
	iod := tw.add(1, &entity.NPC{ServerID: 701, Name: "Graumord signpost", ModelID: SignBody, SpawnX: 24646, SpawnY: 54.1, SpawnZ: 3312})
	road := tw.add(2, &entity.NPC{ServerID: 702, Name: "signpost", ModelID: SignBody, SpawnX: 24647, SpawnY: 54.1, SpawnZ: 3312})
	board := tw.add(3, &entity.NPC{ServerID: 703, Name: "Graumord Announcements", ModelID: SignBody, SpawnX: 24645, SpawnY: 54.1, SpawnZ: 3312})

	tw.talk(iod)
	h := heardTalk(tw.s)
	if len(h.boxes) != 0 || h.question != "Which of the isle's terrors would you hear of?" ||
		!slices.Equal(h.answers, []string{"Festering Jack", "Exit"}) || h.box&0xFF000000 != talkBoxMark {
		t.Fatalf("the sign's tree: %+v", h)
	}
	tw.pick(h.box, 0)
	if h = heardTalk(tw.s); !slices.Equal(h.boxes, []string{"Graumord signpost: When the swarm stills, look away."}) || h.box != 0 {
		t.Fatalf("the answer: %+v", h)
	}
	tw.talk(road)
	if m := questMsgs(tw.s); len(m) != 1 || m[0] != "box:North: Halas" {
		t.Errorf("the control, a sign of no tree: %q", m)
	}
	tw.talk(board)
	if m := questMsgs(tw.s); len(m) < 1 || m[0] != "box:Welcome to Graumord." {
		t.Errorf("the control, a board keeps its words: %q", m)
	}
}

// hasAskOf is whether a box with the answer was sent.
func hasAskOf(msgs []string, answer string) bool {
	return slices.ContainsFunc(msgs, func(m string) bool { return strings.HasPrefix(m, "ask#") && strings.Contains(m, "|"+answer) })
}
