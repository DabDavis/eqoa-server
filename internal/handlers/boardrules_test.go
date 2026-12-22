package handlers

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// Vanilla's signs (2026-12-22: "boon signs should only give a 0% xp rez once
// an hour, SoW should be removed, invis should only be the same as a level
// regular low level invis"): a board gives no boon and no Spirit of the Wolf,
// offers the level 8 Invisibility by its name and time, and gives the way back
// once, then says how long is left.
func TestVanillasBoardRules(t *testing.T) {
	spell := entity.SpellOfRow(&database.SpellPatternRecord{SpellID: 509, SpellName: "Invisibility", AbilityLvl: 8, Scope: 1}, 0,
		"Target, Invis, 330sec", `{"v":1,"scope":"target","target_type":"Friendly","harmful":false,"duration_s":330,"min_level":1,"effects":[{"id":"0264","type":"Invisible","kind":"invis","dispel_on_cast":true,"dispel_on_contact":true}]}`, 0)
	if got := boardInvisWords(spell); got != "Invisibility, for 5 and a half minutes" {
		t.Errorf("the offer: %q", got)
	}
	tw := newTalkWorld(t, 25403, 15725)
	tw.p.HP, tw.p.MaxHP, tw.p.Level = 100, 100, 5
	tw.s.SetPlayerObjectID(4242)
	tw.w.SetBoon(entity.Boon{Percent: 100, Duration: 4 * time.Hour})
	tw.w.SetBoardWolf(false)
	tw.w.SetBoardReturnEvery(time.Hour)
	tw.h.SetBoardInvis(func() (entity.CastSpell, bool) { return spell, true })
	signRows(tw.h, database.SignText{NPCID: 462, Kind: database.SignKindBoard, Text: "Welcome to Freeport."},
		database.SignText{NPCID: 703, Kind: database.SignKindBuilding, Text: "The Seafarer's Roost"})
	board := tw.add(1, &entity.NPC{ServerID: 462, Name: "Freeport Announcements", ModelID: SignBody, SpawnX: 25403.5, SpawnY: 54.1, SpawnZ: 15725.5})
	house := tw.add(2, &entity.NPC{ServerID: 703, Name: "signpost", ModelID: SignBody, SpawnX: 25403.5, SpawnY: 54.1, SpawnZ: 15725.5})
	died := func() {
		tw.p.HP = 95
		tw.p.Rez = entity.RezChance{Debt: 500, Until: time.Now().Add(10 * time.Minute), Placed: true, X: 1000, Y: 60, Z: 2000}
		tw.p.X, tw.p.Y, tw.p.Z = 25403, 54, 15725
	}

	tw.talk(board)
	m := questMsgs(tw.s)
	if len(tw.p.Effects) != 0 || slices.ContainsFunc(m, func(s string) bool { return strings.HasPrefix(s, "chat:") }) {
		t.Errorf("a board gave %d effects: %q", len(tw.p.Effects), m)
	}
	tw.pick(boxID(m), 0)
	if !tw.p.Invisible() || len(tw.p.Effects) != 1 || tw.p.Effects[0].Name != "Invisibility" {
		t.Errorf("the offer taken: invisible %v, %d effects", tw.p.Invisible(), len(tw.p.Effects))
	}

	died()
	tw.talk(board)
	tw.pick(boxID(questMsgs(tw.s)), 1)
	if tw.p.X != 1000 {
		t.Fatal("the first way back was refused")
	}
	tw.p.Effects = nil
	died()
	tw.talk(house) // a building's sign: told the wait, asked nothing
	if m := questMsgs(tw.s); boxID(m) != 0 || !slices.Contains(m, "chat:The way back to where you died opens to you again in 60 minutes.") {
		t.Errorf("a sign within the hour: %q", m)
	}
	tw.talk(board) // the board: its invisibility alone, its second answer no
	tw.pick(boxID(questMsgs(tw.s)), 1)
	if tw.p.X == 1000 || tw.p.Invisible() {
		t.Errorf("a board within the hour: at %.0f, invisible %v", tw.p.X, tw.p.Invisible())
	}
}

// The boards' spell is Superior Invisibility until the server names another.
func TestTheBoardsSpell(t *testing.T) {
	defer SetBoardInvisSpell(0)
	if boardInvisSpell() != BoardInvisSpellID {
		t.Errorf("unset: %d", boardInvisSpell())
	}
	SetBoardInvisSpell(509)
	if boardInvisSpell() != 509 {
		t.Errorf("set: %d", boardInvisSpell())
	}
}
