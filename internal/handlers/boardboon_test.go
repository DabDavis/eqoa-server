package handlers

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// boonBoard is a talk world with Freeport's board, which offers invisibility too.
func boonBoard(t *testing.T) (*talkWorld, uint32) {
	t.Helper()
	spell := entity.SpellOfRow(&database.SpellPatternRecord{SpellID: BoardInvisSpellID, SpellName: "Superior Invisibility", Scope: 1}, 0,
		"Target, Invis, 10min", `{"v":1,"scope":"target","target_type":"Friendly","harmful":false,"duration_s":600,"min_level":1,"effects":[{"id":"0264","type":"Invisible","kind":"invis"}]}`, 0)
	tw := newTalkWorld(t, 25403, 15725)
	tw.p.HP, tw.p.MaxHP, tw.p.Level = 100, 100, 5
	tw.s.SetPlayerObjectID(4242)
	tw.w.SetBoardWolf(false)
	tw.h.SetBoardInvis(func() (entity.CastSpell, bool) { return spell, true })
	signRows(tw.h, database.SignText{NPCID: 462, Kind: database.SignKindBoard, Text: "Welcome to Freeport."})
	board := tw.add(1, &entity.NPC{ServerID: 462, Name: "Freeport Announcements", ModelID: SignBody, SpawnX: 25403.5, SpawnY: 54.1, SpawnZ: 15725.5})
	return tw, board
}

func hasBoon(p *entity.Player) bool {
	return slices.ContainsFunc(p.Effects, func(e *entity.ActiveEffect) bool { return e.SpellID == entity.BoonEffectID })
}

// asksBoon and asksInvis are whether the last box sent is the boon's question,
// or the board's other offer's.
func asksBoon(msgs []string) bool  { return lastAskOffers(msgs, "|"+boonYes+"|"+boonNo) }
func asksInvis(msgs []string) bool { return lastAskOffers(msgs, "|"+boardInvisYes+"|"+boardInvisNo) }

func lastAskOffers(msgs []string, answers string) bool {
	return len(msgs) > 0 && strings.HasPrefix(msgs[len(msgs)-1], "ask#") && strings.HasSuffix(msgs[len(msgs)-1], answers)
}

// A board asks before a new boon: a no gives none, a yes gives it once, and
// either goes on to the board's other offer. A boon on is renewed unasked.
func TestABoardAsksBeforeItsBoon(t *testing.T) {
	tw, board := boonBoard(t)
	tw.talk(board)
	m := questMsgs(tw.s)
	id := boxID(m)
	if !asksBoon(m) || hasBoon(tw.p) {
		t.Fatalf("box %#x, boon on %v", id, hasBoon(tw.p))
	}
	tw.pick(id, 1)
	if m := questMsgs(tw.s); hasBoon(tw.p) || !asksInvis(m) {
		t.Errorf("the no: boon on %v, then %q", hasBoon(tw.p), m)
	}
	tw.pick(id, 0)
	if hasBoon(tw.p) {
		t.Error("an old box gave the boon")
	}

	tw.talk(board)
	id = boxID(questMsgs(tw.s))
	tw.pick(id, 0)
	if m := questMsgs(tw.s); !hasBoon(tw.p) || !asksInvis(m) || !slices.Contains(m, "chat:"+boonEndLine) {
		t.Errorf("the yes: boon on %v, then %q", hasBoon(tw.p), m)
	}
	tw.talk(board)
	if m := questMsgs(tw.s); !asksInvis(m) ||
		!slices.ContainsFunc(m, func(s string) bool { return strings.HasPrefix(s, "chat:The Boon of Freeport renews") }) {
		t.Errorf("a renewal: %q", m)
	}
}

// An [OG] character is asked nothing of the boon, given none and told so; the
// board's other offer is its own still, and a login does not send it to a board.
func TestABoardGivesAnOGCharacterNoBoon(t *testing.T) {
	tw, board := boonBoard(t)
	tw.s.SetOG(true)
	tw.w.SetPlayerOG(tw.s, true)
	tw.talk(board)
	if m := questMsgs(tw.s); hasBoon(tw.p) || !asksInvis(m) || !slices.Contains(m, "chat:"+boonOGLine) {
		t.Errorf("the board: boon on %v, %q", hasBoon(tw.p), m)
	}
	tw.h.tellBoon(tw.s)
	if m := questMsgs(tw.s); len(m) != 0 {
		t.Errorf("the login's line: %q", m)
	}
}

// With world.boon_og a board asks an [OG] character as it does any other, a yes
// gives the boon, and /boon says what is left of it.
func TestABoardGivesAnOGCharacterTheBoonWhereItIsForThem(t *testing.T) {
	tw, board := boonBoard(t)
	tw.w.SetBoonOG(true)
	tw.s.SetOG(true)
	tw.w.SetPlayerOG(tw.s, true)
	tw.talk(board)
	m := questMsgs(tw.s)
	if hasBoon(tw.p) || slices.Contains(m, "chat:"+boonOGLine) || boxID(m) == 0 {
		t.Fatalf("the board: boon on %v, %q", hasBoon(tw.p), m)
	}
	tw.pick(boxID(m), 0)
	questMsgs(tw.s)
	if !hasBoon(tw.p) {
		t.Fatal("the yes gave no boon")
	}
	(&ChatHandler{gameWorld: tw.w}).boonCommand(tw.s, false)
	if m := questMsgs(tw.s); len(m) == 0 || !strings.HasPrefix(m[0], "chat:The Boon of Freeport is on you: double experience") {
		t.Errorf("/boon: %q", m)
	}
}

// /boon says what is on the player, and /boon off ends it.
func TestBoonOffEndsTheBoon(t *testing.T) {
	tw, _ := boonBoard(t)
	c := &ChatHandler{gameWorld: tw.w}
	say := func(line, want string) {
		t.Helper()
		off, ok := boonLine(line)
		if !ok {
			t.Fatalf("%q is not /boon", line)
		}
		c.boonCommand(tw.s, off)
		if m := questMsgs(tw.s); len(m) == 0 || !strings.HasPrefix(m[0], "chat:"+want) {
			t.Errorf("%q told %q, want %q", line, m, want)
		}
	}
	say("/boon", "You have no Boon")
	say("/boon off", "You have no Boon")
	for _, line := range []string{"/boon off", "#BOON off", "/t boon off"} {
		tw.w.GiveBoon(tw.s, "Freeport", time.Now())
		questMsgs(tw.s)
		say("/t boon", "The Boon of Freeport is on you: double experience for 4 hours more")
		say(line, "You end the Boon of Freeport.")
		if hasBoon(tw.p) {
			t.Errorf("%q left it on", line)
		}
	}
	for _, line := range []string{"/boon later", "/t boon hello there", "/boons", "boon"} {
		if _, ok := boonLine(line); ok {
			t.Errorf("%q taken as /boon", line)
		}
	}
	if !strings.Contains(strings.Join(playerHelpLines, "\n"), "/boon off") {
		t.Error("/help does not list /boon off")
	}
}

// The boon's question fits its box at its longest: a long town, a percent.
func TestTheBoonsQuestionFits(t *testing.T) {
	tw, _ := boonBoard(t)
	tw.w.SetBoon(entity.Boon{Percent: 250, Duration: 4*time.Hour + 30*time.Minute})
	tw.h.boardBoon(tw.s, tw.p, "Surefall Glade")
	m := questMsgs(tw.s)
	q := "The Boon of Surefall Glade gives 250 percent experience for 4 hours 30 minutes of play, wherever you go. Will you take it?"
	if len(q) > questAskChars || len(m) != 1 || !strings.Contains(m[0], q) {
		t.Errorf("%d characters: %q", len(q), m)
	}
}
