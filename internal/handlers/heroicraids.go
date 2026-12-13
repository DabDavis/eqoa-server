package handlers

import (
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// heroicraids.go — the Heroic Raids NPC (work board 2429, a GM's request approved as submitted: "publish Mythic
// Nagafen's Island through the northwest Heroic Raids NPC"): one board by Tunaria's north-west mountains, north of
// Permafrost, that sends a party into the hidden dungeons it names (entity.DungeonDef.Via "Heroic Raids").
// A second board, "Test Heroic Raids", stands out of players' reach and has the raids still in testing: each board
// opens its own raids and spends its own bosses' marks, and neither has the other's.
// Ordinary players use it; the party's leader (or a player
// alone) opens its instance and members near come along, others enter theirs later from the same board, as the
// Dungeon Warden's door does (dungeons.go: the same DungeonEnterVia, the same takeGroup, the way out by the warden
// standing in the instance, a login back into an open instance).
//
// Nothing else names it: the wardens', the Heroic Dungeons board's and /dungeon's menus and help leave hidden
// dungeons out, /dungeon enter and reset by its key answer as though there were none, a summon into its instance
// and a Scroll of Returning kept in it are refused, and the public map has no mark of it (a GM's mapmarks row would
// be the only way: none is written). A talk is answered only within reach of the board (InteractRange), and an
// answer only within heroicRaidsReach of it still (a dialogue left open and answered from afar does nothing).
// Questions under box mark 0x6C000000.
//
// The warden standing in a raid is its sign as well ("Hints / exit" over it: npctitle): beside the way out it offers
// the raid's hints (heroicRaidHintsOf; a GM's request, 2026-11-28: the basics of each mechanic, "don't say explicit
// percentages, but give them a general guide").

// heroicRaidsBoxMark marks the board's questions' ids (boxmarks_test.go keeps every feature's mark its own).
const heroicRaidsBoxMark = 0x6C000000

// HeroicRaidsName is the board's name (the data tool's row, a copy of the Heroic Dungeons board's body).
const HeroicRaidsName = entity.HeroicRaidBoardName

// heroicRaidsReach is how near the board an answer is taken.
const heroicRaidsReach float32 = entity.DungeonBoardReplyReach

// The board's words (ours).
const (
	heroicRaidsAsk    = "Raids of legend for level 60 heroes. Each party gets its own copy. Where to?"
	heroicRaidsClosed = "No raid stands open beyond these mountains now."
	heroicRaidsNoOpen = "No raid of %s is open for your party, and only your group's leader may open one."
	heroicRaidsTooFar = "Come back to the Heroic Raids board to answer."
	heroicRaidsAskIn  = "Would you like some hints, or are you ready to leave?"
)

// heroicRaidHintsOf is each raid's hints by its fight (entity.DungeonDef.Encounter), a box each: what to do about each
// of its mechanics, and never a number of it.
var heroicRaidHintsOf = map[string][]string{
	entity.EncounterMythicNagafen: {
		"Nagafen will periodically call for help so he can burn you all to ash. Deal with the adds, then release the pressure with the valves!",
		"It takes two heroes to work the valves, one at each, turning them close together. They burn the hands that turn them, so share the job.",
		"Nothing can hurt Nagafen while he is shielded. Stay out of the fire around him, and expect the island to burn hotter until his shield breaks.",
		"Fire gathering at Nagafen's mouth means his breath is coming for the hero he named. When he plants his feet and takes aim, get out of its path!",
		"Later in the fight, Nagafen starts branding heroes. If he brands you, get away from the others. The brand bursts into a pool of fire, so stay out of it.",
		"The island's heat burns everyone, and it keeps getting worse. Keep your healers ready, and don't let the fight drag on!",
		"Nagafen's claws hit hard and can burn, so keep your tank healed. Fire resistance helps against his breath and his burning claws.",
	},
}

// heroicRaidHints is the hints of the raid whose own world this is, nil for any other world.
func heroicRaidHints(gw *entity.World, world uint8) []string {
	if gw == nil {
		return nil
	}
	for _, d := range gw.DungeonDefs() {
		if d.World == world && d.Hidden() {
			return heroicRaidHintsOf[d.Encounter]
		}
	}
	return nil
}

type heroicRaidsAsked struct {
	box      uint32
	keys     []string
	npc      entity.EntityID
	board    string   // the raid board asked at
	bosses   []string // the boss whose marks to spend is asked
	boss     string
	rewards  []database.HeroicReward
	confirm  database.HeroicReward
	infusion *icetombQuestion
}

const heroicSpendMarks = "#spendmarks"
const heroicFreshGuk = "#freshguk"

// heroicRaids is the board's questions asked.
var heroicRaids = struct {
	mu    sync.Mutex
	seq   uint32
	asked map[uint32]heroicRaidsAsked
}{asked: map[uint32]heroicRaidsAsked{}}

// isHeroicRaids reports an NPC a raid board: the Heroic Raids board or the test one.
func isHeroicRaids(npc *entity.NPC) bool {
	return npc != nil && entity.HeroicRaidBoard(npc.Name) != ""
}

// heroicRaidsNear reports p within reach of the board npc in its world.
func heroicRaidsNear(gw *entity.World, p *entity.Player, npc entity.EntityID, reach float32) bool {
	w, x, _, z, here := gw.NPCSpot(npc)
	pw, px, _, pz, dead, ok := gw.PlayerSpot(p)
	return here && ok && !dead && w == pw && (x-px)*(x-px)+(z-pz)*(z-pz) <= reach*reach
}

// heroicRaidsTalk is a talk to a raid board: its question, else false for any other NPC.
func (h *InteractHandler) heroicRaidsTalk(sess *session.Session, p *entity.Player, npc *entity.NPC) bool {
	if npc == nil || npc.Dead {
		return false
	}
	testBoard := npc.Name == entity.GukTestBoardName && h.gameWorld != nil && h.gameWorld.IsGukTestBoard(npc.ServerID)
	if !isHeroicRaids(npc) && !testBoard {
		return false
	}
	forgetDialogs(p)
	gw := h.gameWorld
	board := entity.HeroicRaidBoard(npc.Name)
	prompt := heroicRaidsAsk
	if testBoard {
		board = entity.GukTestBoardName
		prompt = "Enter the Heroic Guk test instance?"
	}
	as := board + ": "
	if gw == nil || dungeonsH.Load() == nil {
		dungeonsSay(sess, as, heroicRaidsClosed)
		return true
	}
	if !heroicRaidsNear(gw, p, npc.ServerID, entity.InteractRange) {
		SendColoredChat(sess, talkOutOfReachLine, 255, 63, 63)
		return true
	}
	if p.Reliving() {
		dungeonsSay(sess, as, WardenReliveLine) // relive.go
		return true
	}
	choices := gw.DungeonViaChoices(sess, board)
	var labels, keys []string
	for _, c := range choices {
		if !c.Open && !c.MayOpen {
			continue
		}
		labels = append(labels, c.Name)
		keys = append(keys, c.Key)
	}
	if testBoard && len(choices) > 0 && h.isGM != nil && h.isGM(sess) {
		labels = append(labels, "Start a fresh test instance (GM)")
		keys = append(keys, heroicFreshGuk)
	}
	if !testBoard && h.heroicMarkInventory != nil && gw.HeroicMarksEnabled() && len(database.HeroicMarkSetsAt(board)) > 0 {
		labels = append(labels, "Spend marks")
		keys = append(keys, heroicSpendMarks)
	}
	switch {
	case len(keys) == 0 && len(choices) == 0:
		dungeonsSay(sess, as, heroicRaidsClosed)
		return true
	case len(keys) == 0:
		dungeonsSay(sess, as, fmt.Sprintf(heroicRaidsNoOpen, choices[0].Name))
		return true
	}
	askHeroicRaids(sess, p, heroicRaidsAsked{keys: keys, npc: npc.ServerID, board: board}, as+prompt, labels)
	log.Printf("%s: %s asks at the board (%s)", board, p.Name, strings.Join(keys, ", "))
	return true
}

func askHeroicRaids(sess *session.Session, p *entity.Player, asked heroicRaidsAsked, prompt string, labels []string) {
	heroicRaids.mu.Lock()
	heroicRaids.seq++
	asked.box = uint32(heroicRaidsBoxMark) | (heroicRaids.seq & 0xFFFFFF)
	heroicRaids.asked[p.CharServerID] = asked
	heroicRaids.mu.Unlock()
	for i := range labels {
		labels[i] = clipRunes(labels[i], questAnswerChars)
	}
	short := clipRunes(prompt, questAskChars)
	if short != prompt {
		dungeonsTell(sess, prompt) // the box cuts it: a relic's rules in full
	}
	SendQuestPopupMulti(sess, asked.box, short, labels)
}

// answerHeroicRaids is HandleDialogueOption's question for the board's box. It reports whether the box was its.
func (h *InteractHandler) answerHeroicRaids(sess *session.Session, p *entity.Player, box uint32, option byte) bool {
	if box&0xFF000000 != heroicRaidsBoxMark {
		return false
	}
	heroicRaids.mu.Lock()
	asked, ok := heroicRaids.asked[p.CharServerID]
	if ok && asked.box == box {
		delete(heroicRaids.asked, p.CharServerID)
	}
	heroicRaids.mu.Unlock()
	ds := dungeonsH.Load()
	gw := h.gameWorld
	if option == 255 || !ok || asked.box != box || gw == nil {
		return true
	}
	if asked.infusion != nil {
		h.answerBlueQueen(sess, p, asked, option)
		return true
	}
	if ds == nil {
		return true
	}
	if !heroicRaidsNear(gw, p, asked.npc, heroicRaidsReach) {
		if asked.board == entity.GukTestBoardName {
			dungeonsTell(sess, "Come back to the "+entity.GukTestBoardName+" to answer.")
		} else {
			dungeonsTell(sess, heroicRaidsTooFar)
		}
		log.Printf("Heroic Raids: %s answered from afar: refused", p.Name)
		return true
	}
	if asked.bosses != nil {
		if int(option) < len(asked.bosses) {
			h.heroicMarkShop(sess, p, asked.npc, asked.bosses[option])
		}
		return true
	}
	if asked.boss != "" {
		h.answerHeroicMarkShop(sess, p, asked, option)
		return true
	}
	if int(option) >= len(asked.keys) {
		return true
	}
	if asked.keys[option] == heroicSpendMarks {
		h.heroicMarkBosses(sess, p, asked.npc, database.HeroicMarkSetsAt(asked.board))
		return true
	}
	if asked.board == entity.GukTestBoardName && !gw.IsGukTestBoard(asked.npc) {
		return true
	}
	if asked.keys[option] == heroicFreshGuk {
		if asked.board != entity.GukTestBoardName || h.isGM == nil || !h.isGM(sess) {
			dungeonsTell(sess, "Only a GM can start a fresh test instance.")
			return true
		}
		if !dungeonsReaches(sess, entity.GukTestWorld) {
			dungeonsTell(sess, dungeonsNoWorld)
			return true
		}
		party := ds.nearbyParty(p, entity.GukTestWorld)
		if why := gw.StartGukTestRun(sess, asked.npc, party, ds.now()); why != "" {
			dungeonsTell(sess, why)
		}
		return true
	}
	ds.enter(sess, p, asked.keys[option], asked.board) // its world held, the party's instance (dungeons.go)
	return true
}

// mythicValveTalk is a talk to one of a fight's valves (entity/mythicnagafen.go): its turn. False for any other NPC.
func (h *InteractHandler) mythicValveTalk(sess *session.Session, p *entity.Player, npc *entity.NPC) bool {
	gw := h.gameWorld
	if gw == nil || npc == nil || npc.Instance == 0 ||
		!strings.EqualFold(npc.Name, entity.MythicEastValveName) && !strings.EqualFold(npc.Name, entity.MythicWestValveName) {
		return false
	}
	line, ok := gw.MythicTurnValve(p, npc.ServerID, time.Now())
	if !ok {
		return false
	}
	if line != "" {
		dungeonsTell(sess, line)
	}
	return true
}
