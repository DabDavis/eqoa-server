package handlers

import (
	"fmt"
	"hash/fnv"
	"log"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// merc.go — mercenaries, the handlers' half (entity/merc.go is the World's;
// the owner, 2026-11-10: "lets add mercenary pets similar to EQ 1. any class
// same level as player with heirloom gear, casts same abilities as player on
// cooldown. if healer heal team members, if tank they taunt", then "mercs will
// occupy a group slot" and "mercs can be any race the player picks").
//
// world.mercs (SetMercs: off unless set; the Heirloom Test Server sets it)
// turns all of it on. Off, a Mercenary Liaison has nothing to say and /merc
// says mercenaries are off on this server; a hire kept in table charmerc waits.
//
// A Mercenary Liaison (any NPC so named; tools/place_merc_liaisons.py stands
// one beside each city's announcements board, Freeport's beside Dabrish) hires
// one for nothing, asking a box at a time under mark 0x5F000000 (beside the
// Teleporter's 0x5E): a calling by role (a healer, a tank, a melee fighter, a
// caster), a class of it (all fifteen: the healers the cleric, druid and
// shaman; the tanks the warrior, paladin and shadow knight; the melee the
// ranger, monk, bard and rogue; the casters the magician, necromancer,
// enchanter, wizard and alchemist), a race (its owner's own, any of the game's
// ten, and with world.open_races the froglok and every racedefs race creation
// offers: entity.CreationRaces), and a sex where the race has two bodies. Any
// race takes any class. A character hires up to three (the owner,
// 2026-11-12: "if a player wants to have 3 mercenaries in their group it is
// fine"), each in a slot of its own (1 to 3, the first free taken; with three
// the liaison hires no more until one is dismissed), kept in table charmerc
// (its name, class, race, sex, face and hair, stance, the end of its rest
// after a death) until dismissed. One with no place in its owner's group goes
// on standby and comes back when a place frees (entity/mercbench.go). The
// board keeps two teams of them as well, each called whole (mercteam.go).
//
// Its kit (mercKit) is what a player of its class, race and level would have
// of the Heirloom Outfitters: the class's heirloom of each slot (the seed's
// own, its lowest record: tools/seed_heirlooms.py; the robe for a priest or a
// caster alone), in the hands the balance simulator gives a player of the
// class (balancekit.go: a tank or a priest a weapon and a shield, a melee
// class two weapons from level 20, a monk its bare hands, a caster its
// two-hander), each with its figures for the merc's level and race
// (Heirlooms.ViewFor); what they add and their looks as a player's worn items'
// (wornGear, wornLook); a player's base stats at that level with its training
// points spent (entity.SimBaseStats, its race's bonuses with them); and the
// class's book up to its level (entity.SimBookFromDB: the spells its levels
// give, no mastery's). The kit is made again when its owner's level changes
// (entity.MercNoteLevel) and at every coming.
//
// Each comes back at its owner's login (OnPlayerEntered), unless it rests
// after a death (entity.MercRest, then /merc); through a keep restart it is
// carried as it was, on standby or out (keep.go's restoreMerc). /merc
// (chat.go: "/merc", "#merc", a PS2's "/t merc ...") is its commands: its
// state, stance, follow, stay, camp (entity/merccamp.go), attack, group, revive and dismiss, each for
// one merc named by its slot or its name (first or last: "/merc 2 stay",
// "/merc dismiss Ithiel"), else for every one out (stance, follow, stay,
// attack, charm, group, revive), else for the one hired (dismiss, path, pet).
// "/merc [name or 1-3] rename <new name>" (or "/merc rename <old> <new>")
// names one anew, the name held to a character's rules and the name filter,
// every rename logged (petrename.go, with /pet rename for a summoned pet).

// MercLiaisonName is the liaison's name: an NPC of it is one. Since
// 2026-11-11 it is a bulletin board (the owner: "change mercenary liason NPC
// to a Bulletin Board Model (like in highpass) and it is named Mercenary
// Recruitment"); mercLiaisonOldName, the name it stood under before, is one
// too, so a row not yet renamed keeps hiring.
const MercLiaisonName = "Mercenary Recruitment"

const mercLiaisonOldName = "Mercenary Liaison"

// isMercLiaison is whether an NPC's name makes it a liaison.
func isMercLiaison(name string) bool {
	n := strings.TrimSpace(name)
	return strings.EqualFold(n, MercLiaisonName) || strings.EqualFold(n, mercLiaisonOldName)
}

// mercBoxMark marks a liaison's question's id.
const mercBoxMark = 0x5F000000

// IsMercBox reports a box a liaison asked.
func IsMercBox(id uint32) bool { return id&0xFF000000 == mercBoxMark }

var mercsOn atomic.Bool

// SetMercs sets world.mercs.
func SetMercs(on bool) { mercsOn.Store(on) }

// MercsOn reports world.mercs.
func MercsOn() bool { return mercsOn.Load() }

// The liaison's words and the merc's lines (ours). A question is 127
// characters at most (questAskChars).
const (
	mercAskRole   = "Mercenary Recruitment: 'Which calling do you need? A mercenary fights at your level for nothing, up to three at a time.'"
	mercAskClass  = "Mercenary Recruitment: 'Which kind of %s?'"
	mercAskRace   = "Mercenary Recruitment: 'Of which race?'"
	mercAskSex    = "Mercenary Recruitment: 'A man or a woman?'"
	mercAskPath   = "Mercenary Recruitment: 'Which path does your %s walk? It keeps to it for good.'"
	mercHiredLine = "%s the %s %s is yours (mercenary %d of 3). Type /merc to see what it heeds."
	mercFullLine  = "You have three mercenaries already. /merc dismiss <name or 1-3> lets one go first."
	mercWhichLine = "Name which mercenary: /merc <name or 1-3> %s. Yours: %s."
	mercOffLine   = "Mercenaries are off on this server."
	mercNoneLine  = "You have no mercenary. The Mercenary Recruitment board, beside each city's announcements board, hires one for nothing."
	mercRestLine  = "Your mercenary %s rests for %d more seconds."
	mercBackLine  = "Your mercenary %s is back at your side."
	mercKitFailed = "The liaison's ledger is out of order. Try again."
	mercHelpLine  = "/merc [name or 1-3] menu, stance passive|assist|aggressive, defensive|offensive (a healer), follow, stay, camp (here until you go 125 off; again breaks it), attack (your target), path, pet, master [name|none] (55+), were [form|none] (a were form your book holds), charm [off], group, revive, dismiss [all], give [item], inv, equip|unequip|take <item>, use <food or drink> (it eats or drinks it now), aoe|single (a Cocktail alchemist), helm|look [on|off] (its helm, or all its armour's look, shown or hidden), stock, claim, rename <new name> (3 to 15 letters, as a character's name), surname <surname>|clear (one word, as a character's surname), spells, unmem all|<1-10> (its spell slots, or one, emptied), spellset list|save|load|delete <set>|rename <set> to <new> (its ten spells saved by name for every merc of its class), loot on|off, loot full stop|delete and loot take (your mercs loot your group's kills and carry the items; full, they stop or destroy their cheapest loot for better; take hands it to you): with no name, every merc out. /pet rename <new name> names your summoned pet. /familiar dismiss sends a familiar away."
)

// mercRoles are the liaison's first answers, each role's classes in their
// box's order.
var mercRoles = []struct {
	label, word string
	classes     []int
}{
	{"A healer", "healer", []int{9, 7, 8}},
	{"A tank", "tank", []int{0, 2, 3}},
	{"A melee fighter", "melee fighter", []int{1, 4, 5, 6}},
	{"A caster", "caster", []int{10, 11, 12, 13, 14}},
}

// The liaison's race boxes: its owner's own, the game's first five and last
// five, and the races creation offers past them, five a box.
var mercRaceGroups = [][]int{{0, 1, 2, 3, 4}, {5, 6, 7, 8, 9}}

const mercRacesABox = 5

// perBox is the races or spells a page of a's lists: five (mercRacesABox,
// mercMenuPage), or the room less one its client said it shows (dialogRoom),
// as it was when the list was first asked.
func (a mercAsk) perBox() int {
	if a.per > 0 {
		return a.per
	}
	return mercRacesABox
}

// The liaison's questions.
const (
	mercStageRole = iota
	mercStageClass
	mercStageRaceGroup
	mercStageRace
	mercStageSex
	mercStagePath
	mercStageMenu       // a merc's own menu (mercmenu.go)
	mercStageSpells     // its spells, a page
	mercStageStance     // its stance
	mercStageDismiss    // its dismissal, to be sure
	mercStagePet        // its pet's kind
	mercStageMore       // its menu's second box (mercmenu.go)
	mercStageItems      // its items (mercinv.go)
	mercStageInv        // what it holds, a page
	mercStageItem       // one record of it
	mercStageGive       // the pack's records it may take, a page
	mercStageStock      // the alchemists' stock, a page
	mercStageMaster     // its Master Class's kinds (mercmaster.go)
	mercStageMasterList // a kind's Master Classes, a page
	mercStageWere       // its were form (mercwere.go)
	mercStageTeams      // the saved teams (mercteam.go)
	mercStageTeamSave   // which team the mercs are saved as
	mercStageTeamOver   // the team it replaces, to be sure
	mercStageTeamNamed  // a name for the team just saved
	mercStageTeamName   // which team to name
	mercStageTeamSure   // a team called over mercs in none, to be sure
	mercStageLoot       // the looting's choices (mercloot.go)
)

// mercAsk is a liaison's open question: its box, its stage, what was chosen
// so far, the other races' page shown.
type mercAsk struct {
	box                uint32
	stage, role, class int
	race, page         int
	per                int // the races or spells a page lists (perBox), 0 five
	path               int // the path picked (mercStagePath), -1 its class's default
	slot               int // the merc a menu is of (mercmenu.go)
	others             bool
	// keys are a box's answers' meanings, ids its records (mercinv.go), item
	// the record a record's box is of
	keys []string
	ids  []int
	item int
	npc  entity.EntityID
	// kind is the Master Class kind a page lists (mercmaster.go)
	kind string
	// team is the saved team a box is of (mercteam.go)
	team int
}

// Mercs is the handlers' half of the mercenaries.
type Mercs struct {
	gw   *entity.World
	db   *database.SQLiteDB
	heir *Heirlooms
	now  func() time.Time
	// after runs f once d has passed (time.AfterFunc; a test's own): a dead merc's return at its rest's end
	after func(d time.Duration, f func())

	mu    sync.Mutex
	seq   uint32
	asked map[uint32]mercAsk
	// naming is the players whose next line names a saved team (mercteam.go)
	naming map[uint32]*mercTeamNaming

	// winMu guards winOpen: each character's merc inventory window open in
	// vanilla (mercwin.go), its merc's slot and when its stock was last sent
	winMu   sync.Mutex
	winOpen map[uint32]*mercWinOpen

	// lootH and sm are the corpses' handler and the sessions the looting's
	// round works through (mercloot.go), set before Start; lootSt its state
	lootH    *NPCWindowHandler
	sm       *session.Manager
	lootOnce sync.Once
	lootSt   *mercLooter
}

// NewMercs is the mercenaries' handler over the World and the database; heir
// gives the heirlooms' figures (nil: none, the merc in plain records).
func NewMercs(gw *entity.World, db *database.SQLiteDB, heir *Heirlooms) *Mercs {
	return &Mercs{gw: gw, db: db, heir: heir, now: time.Now, after: func(d time.Duration, f func()) { time.AfterFunc(d, f) },
		asked: map[uint32]mercAsk{}, naming: map[uint32]*mercTeamNaming{}, winOpen: map[uint32]*mercWinOpen{}}
}

// mercsH is the handler RegisterDefaultHandlers made (a keep restart's).
var mercsH atomic.Pointer[Mercs]

// Start hears the World: a login brings its merc back, the World's merc
// events keep their rows and kits.
func (m *Mercs) Start() {
	if m == nil || m.gw == nil {
		return
	}
	mercsH.Store(m)
	m.gw.OnPlayerEntered(func(sess *session.Session, p *entity.Player) { go m.comeBack(sess, p) })
	m.gw.OnMercNote(m.note)
	if m.lootH != nil && m.sm != nil { // mercs looting their owners' kills (mercloot.go)
		m.gw.OnPlayerEntered(func(sess *session.Session, p *entity.Player) {
			if MercsOn() {
				go m.lootPref(p.CharServerID)
			}
		})
		go m.loopLoot()
	}
}

// mercRace is a race the liaison offers: its id, its name, whether it has
// two bodies (asked a sex).
type mercRace struct {
	id    int
	name  string
	sexes bool
}

// mercOtherRaces is the races creation offers past the game's ten (the
// froglok and the racedefs rows, world.open_races: entity.CreationRaces).
func mercOtherRaces() []mercRace {
	var out []mercRace
	for _, c := range entity.OpenCreationRaces(0) {
		out = append(out, mercRace{id: c.ID, name: c.Name, sexes: c.Body[1] != 0 && c.Body[1] != c.Body[0]})
	}
	return out
}

// mercRaceOf is a race the liaison may hire as, false for none: the game's
// ten (two bodies each), its owner's own, or one of mercOtherRaces.
func mercRaceOf(id, own int) (mercRace, bool) {
	if id >= 0 && id <= 9 {
		return mercRace{id: id, name: entity.RaceName(id), sexes: true}, true
	}
	for _, r := range mercOtherRaces() {
		if r.id == id {
			return r, true
		}
	}
	if id == own {
		return mercRace{id: id, name: entity.RaceName(id)}, true
	}
	return mercRace{}, false
}

// askLocked sends p the liaison's question under a new box, kept. Called
// with m.mu held.
func (m *Mercs) askLocked(sess *session.Session, p *entity.Player, a mercAsk, question string, answers []string) {
	m.seq++
	a.box = mercBoxMark | (m.seq & 0xFFFFFF)
	m.asked[p.CharServerID] = a
	SendQuestPopupMulti(sess, a.box, question, answers)
}

// say is the liaison's line in a dialogue box.
func mercSay(sess *session.Session, line string) {
	for _, part := range splitSay(MercLiaisonName+": "+line, questBoxChars) {
		SendDialogueBox(sess, 0, part)
	}
}

// mercLiaisonCommands is what the liaison tells before its first question (a
// GM's ask, board entry 680: players had no way to find how to dismiss a merc;
// the words are ours), a line each.
var mercLiaisonCommands = []string{
	"A mercenary is yours for nothing, one at a time, at your level. Once hired, it heeds these words:",
	"/merc: how it fares (hit points, power, stance).",
	"/merc stance passive, assist or aggressive: how readily it fights.",
	"/merc follow, or /merc stay: walk with you, or hold its place.",
	"/merc camp: make camp where you stand; it holds there until you go 125 off. Again breaks camp.",
	"/merc attack: it attacks your target.",
	"/merc loot on: your mercenaries loot your group's kills and carry the items; /merc loot take hands them to you.",
	"/merc group: it joins your group.",
	"/merc revive: it comes back after its rest.",
	"/merc dismiss: send it away; a liaison will hire you another. /merc dismiss all lets every one go.",
	"On a PS2, type /t merc and the word (/t merc dismiss).",
}

// mercOwnCommands is the commands □ on the player's own merc lists under its
// name and level (mobinfo.go), a line each.
var mercOwnCommands = []string{
	"/merc", "/merc stance passive|assist|aggressive", "/merc follow", "/merc stay", "/merc camp", "/merc attack",
	"/merc group", "/merc revive", "/merc dismiss",
}

// mercCampWords is /merc camp's answer (ours): a camp made or broken, for one
// merc or several.
func mercCampWords(camped, several bool) string {
	off := int(entity.MercCampBreak)
	switch {
	case camped && several:
		return fmt.Sprintf("Your mercenaries make camp here. They hold it and fight as ever, and follow you again if you go %d from it. /merc camp again breaks camp.", off)
	case camped:
		return fmt.Sprintf("Your mercenary makes camp here. It holds it and fights as ever, and follows you again if you go %d from it. /merc camp again breaks camp.", off)
	case several:
		return "Your mercenaries break camp and follow you."
	}
	return "Your mercenary breaks camp and follows you."
}

// mercSayLines is the liaison's lines in as few dialogue boxes as hold them,
// a line never cut (each well under a box's questBoxChars), the liaison's
// name before the first.
func mercSayLines(sess *session.Session, lines []string) {
	box := MercLiaisonName + ": "
	for i, l := range lines {
		if i > 0 && len([]rune(box))+1+len([]rune(l)) > questBoxChars {
			SendDialogueBox(sess, 0, box)
			box = l
			continue
		}
		if i > 0 {
			box += "\n"
		}
		box += l
	}
	SendDialogueBox(sess, 0, box)
}

// ownTalk is a talk to npc when it is one of the player's own mercs: its menu
// (mercmenu.go), else false.
func (m *Mercs) ownTalk(sess *session.Session, p *entity.Player, npc *entity.NPC) bool {
	if m == nil || npc == nil || npc.Dead || !MercsOn() || m.gw == nil {
		return false
	}
	slot, ok := m.gw.MercOwnSlot(sess, npc.ServerID)
	if ok {
		m.menu(sess, p, slot)
	}
	return ok
}

// Talk is a talk to npc: the liaison's first question when npc is one and
// mercenaries are on, else false (a liaison then says nothing: no dialog).
func (m *Mercs) Talk(sess *session.Session, p *entity.Player, npc *entity.NPC) bool {
	if m.ownTalk(sess, p, npc) {
		return true
	}
	if m == nil || npc == nil || npc.Dead || !isMercLiaison(npc.Name) || !MercsOn() {
		return false
	}
	if p.HardcoreBound() { // hcrules.go
		mercSay(sess, hcMercLiaisonWords)
		return true
	}
	mercSayLines(sess, mercLiaisonCommands) // what a merc heeds, before the question (entry 680)
	answers := make([]string, len(mercRoles))
	for i, r := range mercRoles {
		answers[i] = r.label
	}
	answers = append(answers, mercTeamsAnswer) // mercteam.go
	m.mu.Lock()
	m.askLocked(sess, p, mercAsk{stage: mercStageRole, npc: npc.ServerID}, mercAskRole, answers)
	m.mu.Unlock()
	return true
}

// Answer is HandleDialogueOption's question for a liaison's box: each answer
// asks the next, the last hires. It reports whether the box was a liaison's
// (an old one, or a close, does nothing).
func (m *Mercs) Answer(sess *session.Session, p *entity.Player, box uint32, option byte) bool {
	if !IsMercBox(box) {
		return false
	}
	if m == nil || p == nil || option == 255 || !MercsOn() {
		return true
	}
	m.mu.Lock()
	a, ok := m.asked[p.CharServerID]
	if ok && a.box == box {
		delete(m.asked, p.CharServerID)
	}
	m.mu.Unlock()
	if !ok || a.box != box {
		return true
	}
	n := int(option)
	switch a.stage {
	case mercStageRole:
		if n == len(mercRoles) {
			m.askTeams(sess, p, a.npc) // mercteam.go
			return true
		}
		if n >= len(mercRoles) {
			return true
		}
		a.role = n
		var answers []string
		for _, c := range mercRoles[n].classes {
			answers = append(answers, entity.ClassName(c))
		}
		a.stage = mercStageClass
		m.mu.Lock()
		m.askLocked(sess, p, a, fmt.Sprintf(mercAskClass, mercRoles[n].word), answers)
		m.mu.Unlock()
	case mercStageClass:
		classes := mercRoles[a.role].classes
		if n >= len(classes) {
			return true
		}
		a.class = classes[n]
		a.path = -1
		if names := mercPathChoices(a.class); len(names) > 0 {
			// its path now, for good (the owner, 2026-11-12: "at the bulletin
			// board recruit have path option so no toggle once hired")
			a.stage = mercStagePath
			m.mu.Lock()
			m.askLocked(sess, p, a, fmt.Sprintf(mercAskPath, entity.ClassName(a.class)), names)
			m.mu.Unlock()
			return true
		}
		m.askRaceGroup(sess, p, a)
	case mercStageRaceGroup:
		switch {
		case n == 0: // its owner's own race and sex
			m.hireWith(sess, p, a.class, p.Race, p.Sex, a.path)
		case n-1 < len(mercRaceGroups):
			a.stage, a.others, a.page = mercStageRace, false, n-1
			m.askRaces(sess, p, a)
		case n-1 == len(mercRaceGroups) && len(mercOtherRaces()) > 0:
			a.stage, a.others, a.page, a.per = mercStageRace, true, 0, dialogRoom(sess)-1
			m.askRaces(sess, p, a)
		}
	case mercStageRace:
		races := m.racesOf(a)
		more := a.others && (a.page+1)*a.perBox() < len(mercOtherRaces())
		switch {
		case n < len(races):
			r := races[n]
			if !r.sexes {
				m.hireWith(sess, p, a.class, r.id, 0, a.path)
				return true
			}
			a.stage, a.race = mercStageSex, r.id
			m.mu.Lock()
			m.askLocked(sess, p, a, mercAskSex, []string{"A man", "A woman"})
			m.mu.Unlock()
		case n == len(races) && more:
			a.page++
			m.askRaces(sess, p, a)
		}
	case mercStageMenu, mercStageSpells, mercStageStance, mercStageDismiss, mercStagePet, mercStageMore,
		mercStageItems, mercStageInv, mercStageItem, mercStageGive, mercStageStock, mercStageMaster, mercStageMasterList,
		mercStageWere, mercStageLoot:
		m.menuAnswer(sess, p, a, n) // its own menu (mercmenu.go)
	case mercStageTeams, mercStageTeamSave, mercStageTeamOver, mercStageTeamNamed, mercStageTeamName, mercStageTeamSure:
		m.teamsAnswer(sess, p, a, n) // the saved teams (mercteam.go)
	case mercStagePath:
		if n >= len(archivistPathLines[a.class]) {
			return true
		}
		a.path = n
		m.askRaceGroup(sess, p, a)
	case mercStageSex:
		if n <= 1 {
			m.hireWith(sess, p, a.class, a.race, n, a.path)
		}
	}
	return true
}

// askRaceGroup is the race's first question: its owner's own, the game's
// first five, its last five, and (creation offering them) the others.
func (m *Mercs) askRaceGroup(sess *session.Session, p *entity.Player, a mercAsk) {
	own := entity.RaceName(p.Race)
	answers := []string{"Like me: " + own}
	for _, g := range mercRaceGroups {
		answers = append(answers, entity.RaceName(g[0])+" to "+entity.RaceName(g[len(g)-1]))
	}
	if len(mercOtherRaces()) > 0 {
		answers = append(answers, "Other races")
	}
	a.stage = mercStageRaceGroup
	m.mu.Lock()
	m.askLocked(sess, p, a, mercAskRace, answers)
	m.mu.Unlock()
}

// racesOf is the races a race question shows: a game group's five, or a page
// of the others.
func (m *Mercs) racesOf(a mercAsk) []mercRace {
	if !a.others {
		if a.page < 0 || a.page >= len(mercRaceGroups) {
			return nil
		}
		var out []mercRace
		for _, id := range mercRaceGroups[a.page] {
			out = append(out, mercRace{id: id, name: entity.RaceName(id), sexes: true})
		}
		return out
	}
	all := mercOtherRaces()
	from := a.page * a.perBox()
	if from >= len(all) {
		return nil
	}
	return all[from:min(from+a.perBox(), len(all))]
}

// askRaces asks which race of a group or page, "More races" last when the
// others go on.
func (m *Mercs) askRaces(sess *session.Session, p *entity.Player, a mercAsk) {
	var answers []string
	for _, r := range m.racesOf(a) {
		answers = append(answers, r.name)
	}
	if a.others && (a.page+1)*a.perBox() < len(mercOtherRaces()) {
		answers = append(answers, "More races")
	}
	if len(answers) == 0 {
		return
	}
	m.mu.Lock()
	m.askLocked(sess, p, a, mercAskRace, answers)
	m.mu.Unlock()
}

// mercName is a merc's name: one of the server's random names (character.go's
// parts), the same for the same owner, class, race and hour, but none of
// taken (any case: its owner's other hires' names and its own; the owner,
// 2026-11-12: a GM's three clerics hired within the hour were all
// "Jorador", so /merc Jorador named one of three).
func mercName(serverID uint32, class, race int, at time.Time, taken ...string) string {
	name := ""
	free := func(n string) bool {
		return !slices.ContainsFunc(taken, func(t string) bool { return strings.EqualFold(t, n) })
	}
	for salt := 0; salt < 64; salt++ {
		h := fnv.New32a()
		if salt == 0 {
			fmt.Fprintf(h, "%d/%d/%d/%d", serverID, class, race, at.Unix()/3600)
		} else {
			fmt.Fprintf(h, "%d/%d/%d/%d/%d", serverID, class, race, at.Unix()/3600, salt)
		}
		v := h.Sum32()
		name = namePrefixes[v%uint32(len(namePrefixes))] + nameSuffixes[(v/uint32(len(namePrefixes)))%uint32(len(nameSuffixes))]
		if free(name) {
			return name
		}
	}
	// the 540 two-part names run out across the server's hires (petition 2409:
	// names are the world's, not only their owner's): a third part
	for salt := 64; salt < 512; salt++ {
		h := fnv.New32a()
		fmt.Fprintf(h, "%d/%d/%d/%d/%d", serverID, class, race, at.Unix()/3600, salt)
		v := h.Sum32()
		n := uint32(len(namePrefixes))
		m := uint32(len(nameSuffixes))
		name = namePrefixes[v%n] + nameSuffixes[(v/n)%m] + mercNameEndings[(v/n/m)%uint32(len(mercNameEndings))]
		if free(name) {
			return name
		}
	}
	return name
}

// mercNameEndings is mercName's third part, once two parts are all taken.
var mercNameEndings = []string{"a", "an", "ar", "el", "en", "is", "on", "or", "us", "yn"}

// mercNamesTaken is the names a new hire of the player's may not take: its
// rows' and the player's own.
func mercNamesTaken(p *entity.Player, rows []database.MercRow) []string {
	out := []string{p.Name}
	for _, r := range rows {
		out = append(out, r.Name)
	}
	return out
}

// namesTaken is mercNamesTaken and every name held elsewhere: other
// characters' hires and the characters themselves (petition 2409: two
// players' "Arthas" in one world, and vanilla's merc list names its mercs by
// name, so one showed as the other's).
func (m *Mercs) namesTaken(p *entity.Player, rows []database.MercRow) []string {
	out := mercNamesTaken(p, rows)
	if m.db == nil {
		return out
	}
	elsewhere, err := m.db.MercNamesElsewhere(p.CharServerID)
	if err != nil {
		log.Printf("Merc: the names held besides %s's: %v", p.Name, err)
		return out
	}
	for n := range elsewhere {
		out = append(out, n)
	}
	return out
}

// A class may be hired more than once, up to the three slots (petition 1920,
// a player: "2 or 3 of the same class in our grp for merc requits, like 2
// monks"; it lifts the owner's 2026-11-12 "only 1 of each class"). Each hire's
// name is still its own (mercName passes over the names taken).

// hire makes the merc of class, race and sex the player's, in its first free
// slot: its row (its look chosen now), its kit at the player's level, beside
// it in the World (or on standby: entity/mercbench.go), a line. With three
// hired, the liaison says so; a refusal (the dead) is said.
func (m *Mercs) hire(sess *session.Session, p *entity.Player, class, race, sex int) {
	m.hireWith(sess, p, class, race, sex, -1)
}

// hireWith is hire with the path picked at the board (-1 its class's
// default), the hire's for good.
func (m *Mercs) hireWith(sess *session.Session, p *entity.Player, class, race, sex, path int) {
	if _, ok := mercRaceOf(race, p.Race); !ok || class < 0 || class > 14 {
		return
	}
	slot := 1
	if m.db != nil {
		rows, err := m.db.Mercs(p.CharServerID)
		if err != nil {
			log.Printf("Merc: %s's hires: %v", p.Name, err)
			mercSay(sess, mercKitFailed)
			return
		}
		if slot = mercFreeSlot(rows); slot == 0 {
			mercSay(sess, mercFullLine)
			return
		}
	}
	now := m.now()
	taken := []string{p.Name}
	if m.db != nil {
		rows, _ := m.db.Mercs(p.CharServerID)
		taken = m.namesTaken(p, rows)
	}
	row := database.MercRow{ServerID: p.CharServerID, Slot: slot, Name: mercName(p.CharServerID, class, race, now, taken...), Class: class, Race: race,
		Sex: min(max(sex, 0), 1), Stance: int(entity.MercAssist), Hired: now, Path: path}
	row.Face, row.HairColor, row.HairLength, row.HairStyle = m.look(race, row.Sex, row.Name)
	kit, err := m.kit(row, p.Level)
	if err != nil {
		log.Printf("Merc: %s's hire of a %s: %v", p.Name, entity.ClassName(class), err)
		mercSay(sess, mercKitFailed)
		return
	}
	m.stockFor(p) // its alchemists' stock, if the World has none of its (mercinv.go)
	name, why, _ := m.gw.HireMercAt(sess, slot, kit, entity.MercStance(row.Stance), now)
	if why != "" {
		mercSay(sess, why)
		return
	}
	if m.db != nil {
		// nothing of another's under its slot (a row ended by other means
		// than DeleteMerc): back to its owner (mercinv.go)
		if err := m.db.KeepMercItems(p.CharServerID, slot); err != nil {
			log.Printf("Merc: %s's slot %d's items: %v", p.Name, slot, err)
		}
		if err := m.db.SetMerc(row); err != nil {
			log.Printf("Merc: %s's hire of %q not kept: %v", p.Name, name, err)
		}
	}
	log.Printf("Merc: %s hires %q (slot %d: %s %s, sex %d)", p.Name, name, slot, entity.RaceName(race), entity.ClassName(class), row.Sex)
	mercSay(sess, fmt.Sprintf(mercHiredLine, name, entity.RaceName(race), entity.ClassName(class), slot))
	if k := mercPathOf(class, row.Path); k >= 0 {
		SendClientMessage(sess, fmt.Sprintf(mercPathIsLine, name, mercPathName(class, k)))
	}
	if entity.MercIsHealer(class) {
		SendClientMessage(sess, fmt.Sprintf(mercDefensiveLine, name, strings.ToLower(name)))
	}
	if mercCocktail(row) {
		SendClientMessage(sess, fmt.Sprintf(mercCocktailLine, name, strings.ToLower(name)))
	}
}

// mercCocktailLine tells a Cocktail alchemist's hirer its throws.
const mercCocktailLine = "%s throws single-target potions. /merc %s aoe has it throw its area cocktails at what fights you."

// mercDefensiveLine tells a healer's hirer its mode.
const mercDefensiveLine = "%s is defensive: it heals and buffs alone. /merc %s offensive has it cast its attacks as well."

// mercFreeSlot is the first slot no row of rows holds, 0 for none.
func mercFreeSlot(rows []database.MercRow) int {
	taken := map[int]bool{}
	for _, r := range rows {
		taken[r.Slot] = true
	}
	for s := 1; s <= database.MercSlots; s++ {
		if !taken[s] {
			return s
		}
	}
	return 0
}

// look is a merc's face and hair: one of the looks this server's NPCs of its
// body wear (each a look the game draws), chosen by its name; none known,
// the plainest.
func (m *Mercs) look(race, sex int, name string) (face, color, length, style int) {
	if m.db == nil || m.gw == nil {
		return 0, 0, 0, 0
	}
	model, ok := m.gw.RaceModel(race, sex)
	if !ok {
		return 0, 0, 0, 0
	}
	rows, err := m.db.Query(`SELECT DISTINCT face, hair_color, hair_length, hair_style FROM npcs WHERE modelid = ? OR modelid = ?
		ORDER BY face, hair_color, hair_length, hair_style`, int64(model), int64(int32(model)))
	if err != nil {
		return 0, 0, 0, 0
	}
	defer rows.Close()
	var looks [][4]int
	for rows.Next() {
		var l [4]int
		if rows.Scan(&l[0], &l[1], &l[2], &l[3]) == nil {
			looks = append(looks, l)
		}
	}
	if len(looks) == 0 {
		return 0, 0, 0, 0
	}
	h := fnv.New32a()
	h.Write([]byte(name))
	l := looks[h.Sum32()%uint32(len(looks))]
	return l[0], l[1], l[2], l[3]
}

// The equip slots a merc's heirlooms are worn in (the balance simulator's,
// balancekit.go's simWear; the hands' are a player's: 14 the main hand, 15
// the off hand, 16 both, 17 a shield).
var mercWear = []struct {
	role  string
	equip int
}{
	{"head", 0}, {"hands", 1}, {"ear", 2}, {"neck", 4}, {"chest", 5}, {"bracelet", 6}, {"bracers", 8},
	{"ring", 9}, {"waist", 11}, {"legs", 12}, {"feet", 13}, {"robe", 21},
}

// mercDualFrom is the level from which a melee class holds a weapon in each
// hand (CLIENT's EquipSlotFor: a warrior, ranger, monk, bard or rogue of 20).
const mercDualFrom = 20

// kit is the merc of the row at level as it fights (the file's doc).
func (m *Mercs) kit(row database.MercRow, level int) (entity.MercKit, error) {
	k := entity.MercKit{Class: row.Class, Race: row.Race, Sex: row.Sex, Level: max(level, 1), Name: row.Name, Offensive: row.Offensive,
		SpellsOff: row.SpellsOff, Loadout: row.SpellSlots, Cocktail: mercCocktail(row), AoE: row.AoE}
	k.Look = entity.MercLook{Face: row.Face, HairColor: row.HairColor, HairLength: row.HairLength, HairStyle: row.HairStyle, Robe: -1}
	k.Base = entity.MercBaseStats(row.Class, row.Race, k.Level) // its role's (entity/mercroles.go)
	if m.db == nil {
		return k, nil
	}
	items, err := m.heirlooms(row.ServerID, row.Class, row.Race, k.Level)
	if err != nil {
		return k, err
	}
	// what it wears of its own over them, what it carries to use (mercinv.go)
	own, carried, err := m.mercOwnItems(row, k.Level)
	if err != nil {
		return k, err
	}
	items = itemsOver(items, own)
	k.Carried = carried
	ownHand := false
	for _, it := range own {
		ownHand = ownHand || it.EquipLoc >= 14 && it.EquipLoc <= 20
	}
	k.Gear = wornGear(items)
	if entity.MercIsTank(row.Class) {
		// a tank's resists at the cap and its armour the best of its level's
		// (entity/mercroles.go)
		entity.MercTankResists(&k.Gear, k.Base[4]+k.Gear.Wis)
		k.Gear.AC = max(k.Gear.AC, entity.MercTankAC(k.Level))
	}
	var p entity.Player
	wornLook(&p, items)
	l := &k.Look
	l.Chest, l.Bracer, l.Gloves, l.Legs, l.Boots, l.Helm = p.Chest, p.Bracer, p.Gloves, p.Legs, p.Boots, p.Helm
	l.Tint = entity.ArmorTint(p.ArmorColors[database.DyeChest])
	if p.RobeWorn {
		l.Robe = int(p.Robe)
	}
	l.Primary, l.Secondary, l.Shield = p.Primary, p.Secondary, p.Shield
	l.PrimaryType, l.SecondaryType = p.PrimaryType, p.SecondaryType
	l.WornPieces, l.WornMask, l.WornItems = p.WornPieces, p.WornMask, p.WornItems // its pieces' auras (entity/pieceaura.go)
	if row.HideHelm {
		l.Hidden |= entity.HideHelm // /merc helm off (mercHide): worn, its look not shown
	}
	if row.HideLook {
		l.Hidden |= entity.MercArmorLook // /merc look off (mercHide): its armour worn, none of it shown
	}
	if row.Class == mercAlchemist && !ownHand { // its own in its hands shown as a player's
		if bottle := m.potionBottle(); bottle != 0 {
			// in its second hand, as a player's potion worn in the ranged slot
			// is shown (character.go's wornLook: slot 18 in the second hand),
			// the hand CLIENT's Range1 throws from (entity/mercthrow.go); its
			// staff's figures kept, its first hand empty
			l.Primary, l.PrimaryType = 0, 0
			l.Secondary, l.SecondaryType = bottle, thrownAttackType
		}
	}
	for _, it := range items {
		if it.EquipLoc >= 14 && it.EquipLoc <= 18 {
			k.Worn[it.EquipLoc] = true
		}
		if it.EquipLoc == 14 || it.EquipLoc == 16 {
			k.AttackType, k.Range = it.Pattern.AttackType, it.Pattern.Unk5
		}
	}
	if role := entity.MercRoleName(row.Class); role == "tank" || role == "melee fighter" {
		k.Bow = m.bow(row.ServerID, row.Class, row.Race, k.Level) // its bow at range (entity/mercshoot.go)
	}
	k.Spells, err = entity.SimBookFromDB(m.db, row.Class, k.Level, false)
	if err == nil {
		// a magician's masteries' elementals past its book's (mercpetkind.go)
		var more []entity.CastSpell
		more, err = m.mercMasteryPets(row.Class, k.Level, k.Spells)
		k.Spells = append(k.Spells, more...)
	}
	k.Spells = mercPathBook(row.Class, row.Path, k.Spells) // its path's, no other's (mercpath.go)
	k.PetPick = mercPetPick(row.Class, row.Pet)            // the pet kind its hirer picked (mercpetkind.go)
	k.PetUsual = row.Pet == "" && len(k.PetPick) > 0       // its class's usual kind, no pick of its hirer's
	if err == nil {
		m.mercMasterKit(row, &k)      // its race's pets, its Master Class (mercmaster.go)
		k.Were = m.mercWereSpell(row) // its were form, while its hirer's book holds it (mercwere.go)
	}
	return k, err
}

// An alchemist's merc holds a potion bottle (petition 1585: "alc
// option feels off with alc not holding a potion bottle, they got a staff
// instead"): the look of the thrown potions (attack type 10, thrown) the
// alchemists throw, in its main hand where the staff was, as the alchemists'
// NPCs hold it (Chemist L`Kron, R`Exyl and R`Vorr, Aemilia: npcs.primary_weapon,
// the same model); its heirloom staff's figures stay its gear, and its swing's
// animation is a throw's (the hand's attack type). The model is read off the potions' records
// (potionBottle), never chosen by hand; none found, the staff is shown.
const (
	mercAlchemist    = 14
	thrownAttackType = 10
)

// potionBottle is the thrown potions' look: the model most thrown potion
// records (attack type 10, "Potion" in the name) share, 0 none.
func (m *Mercs) potionBottle() uint32 {
	var model int64
	err := m.db.QueryRow(`SELECT model FROM itempattern WHERE attacktype = ? AND itemname LIKE '%Potion%' AND model NOT IN (0, -1)
		GROUP BY model ORDER BY count(*) DESC, model LIMIT 1`, thrownAttackType).Scan(&model)
	if err != nil {
		return 0
	}
	return uint32(model)
}

// bow is the bow a tank's or a melee fighter's merc shoots at range (the
// owner, 2026-11-11: "lets make melee/tank mercs have a bow also"): its
// class's heirloom bow (a ranger's: its lowest record, the seed's own, as its
// other heirlooms), else the plain heirloom bow of the ranger's (no epic's),
// at the level's figures for its owner's Heirloom Rank (Heirlooms.ViewForOwner). None in the
// database: none.
func (m *Mercs) bow(owner uint32, class, race, level int) entity.MercBow {
	var id int
	err := m.db.QueryRow(`SELECT patternid FROM heirlooms WHERE role = 'ranged' AND class = ? ORDER BY patternid LIMIT 1`, class).Scan(&id)
	if err != nil {
		err = m.db.QueryRow(`SELECT patternid FROM heirlooms WHERE role = 'ranged' AND epic = 0 ORDER BY patternid LIMIT 1`).Scan(&id)
	}
	if err != nil {
		return entity.MercBow{}
	}
	rec, err := database.NewItemPatternStore(m.db).GetItemPattern(id)
	if err != nil || rec == nil {
		return entity.MercBow{}
	}
	if m.heir != nil {
		m.heir.ViewForOwner(owner, race, level, rec)
	}
	return entity.MercBow{Model: uint32(rec.Model), Type: byte(rec.AttackType), Damage: rec.WeaponDamage, Range: rec.Unk5, Name: rec.ItemName}
}

// heirlooms is what a merc of class and race wears at level: the class's
// heirloom of each slot (its lowest record: the seed's own), a robe for a
// priest or a caster, and its hands (the file's doc), each with its figures
// for the level and its owner's Heirloom Rank (Heirlooms.ViewForOwner; heirloomrank.go: "a merc's
// heirlooms take its owner's rank"), as worn items. Until Heirloom petition 4193 (Waldorf, rank 6:
// "If I hire mercenaries, shouldn't there Heirloom gear be at the same level as mine?") these took
// rank 0, the figures of 49, and only what the owner handed it (mercinv.go) took the rank.
func (m *Mercs) heirlooms(owner uint32, class, race, level int) ([]database.CharInventoryEntry, error) {
	rows, err := m.db.Query(`SELECT patternid, role FROM heirlooms WHERE class = ? ORDER BY patternid`, class)
	if err != nil {
		return nil, err
	}
	byRole := map[string][]int{}
	for rows.Next() {
		var id int
		var role string
		if err := rows.Scan(&id, &role); err != nil {
			rows.Close()
			return nil, err
		}
		byRole[role] = append(byRole[role], id)
	}
	rows.Close()
	store := database.NewItemPatternStore(m.db)
	var out []database.CharInventoryEntry
	wear := func(id, equip int) *database.ItemPatternRecord {
		rec, err := store.GetItemPattern(id)
		if err != nil || rec == nil {
			return nil
		}
		if m.heir != nil {
			m.heir.ViewForOwner(owner, race, level, rec)
		}
		out = append(out, database.CharInventoryEntry{Pattern: *rec, EquipLoc: equip, Location: 0, RemainHP: rec.MaxHP, StackLeft: 1})
		return rec
	}
	arch := entity.MercRoleName(class)
	for _, w := range mercWear {
		if w.role == "bracelet" && len(byRole["bracers"]) > 0 {
			continue // one or the other, as a player wears them (wear 6 and 7; Heirloom petition 4697)
		}
		if w.role == "robe" && arch != "healer" && arch != "caster" {
			continue // a robe over a tank's or a melee fighter's armour would hide it
		}
		if ids := byRole[w.role]; len(ids) > 0 {
			wear(ids[0], w.equip)
		}
	}
	mains, two, shields := byRole["main"], byRole["twohand"], byRole["shield"]
	switch arch {
	case "caster":
		if len(two) > 0 {
			wear(two[0], 16)
		} else if len(mains) > 0 {
			wear(mains[0], 14)
		}
	case "melee fighter":
		if class == 4 {
			break // a monk's bare hands: its hand to hand and its punches (offence.go)
		}
		if len(mains) == 0 {
			break
		}
		main := wear(mains[0], 14)
		if level < mercDualFrom || main == nil {
			break
		}
		// its off hand a second weapon of the main hand's kind (a rogue's
		// piercer for its backstabs), else the next one
		off := 0
		for _, id := range mains[1:] {
			if rec, err := store.GetItemPattern(id); err == nil && rec != nil && rec.AttackType == main.AttackType {
				off = id
				break
			}
		}
		if off == 0 && len(mains) > 1 {
			off = mains[1]
		}
		if off != 0 {
			wear(off, 15)
		}
	default: // a tank or a priest: a weapon and a shield
		switch {
		case len(mains) > 0:
			wear(mains[0], 14)
		case len(two) > 0:
			wear(two[0], 16)
		}
		if len(mains) > 0 && len(shields) > 0 {
			wear(shields[0], 17)
		}
	}
	return out, nil
}

// comeBack brings a player's mercs back at its login (OnPlayerEntered), or
// out of the arena (slot 0: entity.MercNoteBack): each row's, at the
// player's level, by slot, unless it rests after its death (said), is out
// already, or mercenaries are off; one with no place in its owner's group
// goes on standby (entity/mercbench.go).
func (m *Mercs) comeBack(sess *session.Session, p *entity.Player) {
	if !MercsOn() || m.db == nil {
		return
	}
	if p.HardcoreBound() {
		return // a Hardcore character's hires never come back (hcrules.go); entity.HireMercAt refuses any
	}
	rows, err := m.db.Mercs(p.CharServerID)
	if err != nil {
		log.Printf("Merc: %s's hires: %v", p.Name, err)
		return
	}
	rows = m.distinctNames(p, rows)
	m.loadStock(p)                // its alchemists' stock (mercinv.go)
	m.claimKeeping(sess, p, true) // what came back from a hire that ended
	m.gw.HoldMercAsk(sess, true)  // one group box for all of them
	defer m.gw.HoldMercAsk(sess, false)
	for _, row := range rows {
		m.comeBackRow(sess, p, row)
	}
}

// distinctNames gives each of the player's hires a name of its own at its
// owner's login: a hire whose name an earlier slot's has (any case: hired
// before 2026-11-12, when three of one class, race and hour came out one
// name) is named again (mercName, its row kept; its "back at your side"
// line says the new name). Its face and hair stay as they were.
func (m *Mercs) distinctNames(p *entity.Player, rows []database.MercRow) []database.MercRow {
	var elsewhere map[string]time.Time
	if m.db != nil {
		var err error
		if elsewhere, err = m.db.MercNamesElsewhere(p.CharServerID); err != nil {
			log.Printf("Merc: the names held besides %s's: %v", p.Name, err)
		}
	}
	for i := range rows {
		dup := false
		for _, r := range rows[:i] {
			dup = dup || strings.EqualFold(r.Name, rows[i].Name)
		}
		// a name another's hire took first, or a character's (petition 2409):
		// the later hire gives way; the earlier keeps its name
		if t, ok := elsewhere[strings.ToLower(rows[i].Name)]; ok && (t.IsZero() || rows[i].Hired.IsZero() || t.Before(rows[i].Hired)) {
			dup = true
		}
		if !dup {
			continue
		}
		old := rows[i].Name
		taken := mercNamesTaken(p, rows)
		for n := range elsewhere {
			taken = append(taken, n)
		}
		rows[i].Name = mercName(p.CharServerID, rows[i].Class, rows[i].Race, rows[i].Hired, taken...)
		if err := m.db.SetMerc(rows[i]); err != nil {
			log.Printf("Merc: %s's %q (slot %d) not renamed: %v", p.Name, old, rows[i].Slot, err)
			rows[i].Name = old
			continue
		}
		log.Printf("Merc: %s's %q (slot %d) is named %q: its name was another hire's", p.Name, old, rows[i].Slot, rows[i].Name)
	}
	return rows
}

// comeBackSlot brings the player's merc of the slot back (entity.MercNoteBack:
// a place freed for it on standby, or its owner out of the arena), as at a
// login; its row gone, its standby is let go.
func (m *Mercs) comeBackSlot(sess *session.Session, p *entity.Player, slot int) {
	if !MercsOn() || m.db == nil {
		return
	}
	row, ok, err := m.db.Merc(p.CharServerID, slot)
	if err != nil {
		log.Printf("Merc: %s's hire of slot %d: %v", p.Name, slot, err)
		return
	}
	if !ok {
		m.gw.DropStandby(sess, slot)
		return
	}
	m.comeBackRow(sess, p, row)
}

// comeBackRow brings the row's merc back unless it is out already or rests.
func (m *Mercs) comeBackRow(sess *session.Session, p *entity.Player, row database.MercRow) {
	for _, info := range m.gw.MercInfosOf(sess) {
		if info.Slot == row.Slot {
			return
		}
	}
	now := m.now()
	if now.Before(row.DeadUntil) {
		SendClientMessage(sess, fmt.Sprintf(mercRestLine, row.Name, int(row.DeadUntil.Sub(now).Seconds()+0.5)))
		m.backWhenRested(sess, p, row.Slot, row.DeadUntil)
		return
	}
	m.bring(sess, p, row, now)
}

// mercRestSlack is how long after its rest's end a dead merc's return is tried: past the row's DeadUntil for sure.
const mercRestSlack = 250 * time.Millisecond

// backWhenRested brings a dead merc back by itself when its rest ends (the owner, 2026-11-12: "lets make mercs come
// back after they die when the cooldown expires"), as /merc would then: while its owner is still in the world on that
// session, its hire still there and it not out already (comeBackSlot's tests). A login while it rests asks it too.
func (m *Mercs) backWhenRested(sess *session.Session, owner *entity.Player, slot int, until time.Time) {
	if sess == nil || owner == nil || m.after == nil {
		return
	}
	char := owner.CharServerID
	var try func(wait time.Duration)
	try = func(wait time.Duration) {
		m.after(wait, func() {
			p := m.gw.SessionPlayer(sess)
			if p == nil || p.CharServerID != char {
				return // its owner logged out (its next login brings it)
			}
			if m.gw.MercOwnerDead(sess) {
				// its owner dead or on its way to its bind point (the owner,
				// 2026-11-18: "/merc will only add 2 mercs back and not the
				// third": a player's third's rest ended a second after his death,
				// HireMercAt refused it, and nothing asked again): asked again
				// until its owner stands
				try(mercDeadOwnerRetry)
				return
			}
			m.comeBackSlot(sess, p, slot)
		})
	}
	try(max(until.Sub(m.now()), 0) + mercRestSlack)
}

// mercDeadOwnerRetry is how often a rested merc's return is asked again while
// its owner is dead (backWhenRested).
const mercDeadOwnerRetry = 2 * time.Second

// bring puts the row's merc beside the player (or on standby: said by the
// World), made at its level, its rest ended in the row. It reports whether it
// came.
func (m *Mercs) bring(sess *session.Session, p *entity.Player, row database.MercRow, now time.Time) bool {
	kit, err := m.kit(row, p.Level)
	if err != nil {
		log.Printf("Merc: %s's %q: %v", p.Name, row.Name, err)
		SendErrorMessage(sess, mercKitFailed)
		return false
	}
	m.stockFor(p) // its alchemists' stock, if the World has none of its (mercinv.go)
	name, why, standby := m.gw.HireMercAt(sess, row.Slot, kit, entity.MercStance(row.Stance), now)
	if why != "" {
		SendErrorMessage(sess, why)
		return false
	}
	if !row.DeadUntil.IsZero() {
		if err := m.db.SetMercRest(row.ServerID, row.Slot, time.Time{}); err != nil {
			log.Printf("Merc: %s's %q's rest not ended: %v", p.Name, name, err)
		}
	}
	if standby {
		return false
	}
	SendClientMessage(sess, fmt.Sprintf(mercBackLine, name))
	return true
}

// note keeps a merc's event (entity.OnMercNote, off the World's lock): a
// death's rest, a dismissal by another's hand, its owner's new level's kit,
// its owner out of the arena it waited outside of, a place freed for it on
// standby.
func (m *Mercs) note(n entity.MercNote) {
	if m.db == nil || n.Owner == nil {
		return
	}
	switch n.Kind {
	case entity.MercNoteUsed, entity.MercNoteStockUsed, entity.MercNoteBrewed:
		m.noteSupply(n) // mercinv.go
	case entity.MercNoteDied:
		if err := m.db.SetMercRest(n.Owner.CharServerID, n.Slot, n.Until); err != nil {
			log.Printf("Merc: %s's %q's rest not kept: %v", n.Owner.Name, n.Name, err)
		}
		m.backWhenRested(n.Sess, n.Owner, n.Slot, n.Until)
	case entity.MercNoteDismissed:
		if err := m.db.DeleteMerc(n.Owner.CharServerID, n.Slot); err != nil {
			log.Printf("Merc: %s's %q's hire not ended: %v", n.Owner.Name, n.Name, err)
		}
		if n.Sess != nil {
			go m.claimKeeping(n.Sess, n.Owner, false) // what it held, back (mercinv.go)
		}
	case entity.MercNoteLevel:
		go m.rekit(n.Owner.CharServerID, n.Level)
	case entity.MercNoteBack:
		// its owner out of capture the flag's arena, where it waited
		// (entity/ctfaway.go), or a place freed for it on standby
		// (entity/mercbench.go): back from its row as at a login
		if n.Sess == nil {
			break
		}
		if n.Slot == 0 {
			go m.comeBack(n.Sess, n.Owner)
		} else {
			go m.comeBackSlot(n.Sess, n.Owner, n.Slot)
		}
	}
}

// rekit makes the character's mercs' kits at its owner's new level (or its
// rows' new path or pet) and gives them to the World, each one out taking it.
func (m *Mercs) rekit(serverID uint32, level int) {
	rows, err := m.db.Mercs(serverID)
	if err != nil {
		return
	}
	for _, row := range rows {
		kit, err := m.kit(row, level)
		if err != nil {
			log.Printf("Merc: %q's kit at level %d: %v", row.Name, level, err)
			continue
		}
		m.gw.SetMercKit(serverID, row.Slot, kit)
	}
}

// Command is /merc and its words (chat.go's routing): a merc named by its slot
// or its name, first or last (the file's doc), then the verb.
func (m *Mercs) Command(sess *session.Session, p *entity.Player, args string) {
	if m == nil || m.gw == nil || p == nil {
		return
	}
	if !MercsOn() {
		SendErrorMessage(sess, mercOffLine)
		return
	}
	var rows []database.MercRow
	if m.db != nil {
		rows, _ = m.db.Mercs(p.CharServerID)
	}
	if pick, asked, ok := mercRenameLine(args); ok { // petrename.go: its name as typed, not lowered
		m.rename(sess, p, rows, pick, asked)
		return
	}
	if pick, rest, ok := mercSurnameLine(args); ok { // mercsurname.go: its surname as typed, not lowered
		m.surname(sess, p, rows, pick, rest)
		return
	}
	if pick, verb, rest, ok := mercSpellsetLine(args); ok { // mercspellsets.go: a set's name as typed, not lowered
		m.spellsetCommand(sess, p, rows, pick, verb, rest)
		return
	}
	if pick, rest, ok := mercUnmemLine(args); ok { // mercspellsets.go: "unmem 1" names a slot of its, not a merc
		m.unmemCommand(sess, p, rows, pick, rest)
		return
	}
	words := strings.Fields(strings.ToLower(args))
	if len(words) == 2 && words[0] == "dismiss" && words[1] == "all" {
		m.dismissAll(sess, p) // petition 3204: every hire at once
		return
	}
	slot := 0
	if len(words) > 0 && !mercVerbs[words[0]] {
		if s, ok := mercPicked(rows, words[0]); ok {
			slot, words = s, words[1:]
		}
	}
	if slot == 0 && len(words) > 1 {
		if s, ok := mercPicked(rows, words[len(words)-1]); ok {
			slot, words = s, words[:len(words)-1]
		}
	}
	verb := ""
	if len(words) > 0 {
		verb = words[0]
	}
	out := func(n int) bool {
		if n == 0 {
			SendErrorMessage(sess, mercNoneOut(slot, rows))
			return false
		}
		return true
	}
	switch verb {
	case "menu":
		if slot = m.oneSlot(sess, rows, slot, "menu"); slot > 0 {
			m.menu(sess, p, slot)
		}
	case "spells": // its spells: vanilla's window (mercwin.go), else the Spells box
		if slot = m.oneSlot(sess, rows, slot, "spells"); slot > 0 && !m.openSpellsWindow(sess, p, slot) {
			m.menuSpells(sess, p, slot, 0)
		}
	case "", "status", "revive", "list":
		m.status(sess, p, rows, slot, verb == "revive")
	case "dismiss":
		if slot = m.oneSlot(sess, rows, slot, "dismiss"); slot > 0 {
			m.dismiss(sess, p, slot)
		}
	case "stance":
		if len(words) < 2 {
			SendErrorMessage(sess, "/merc stance passive, assist or aggressive.")
			return
		}
		s, ok := entity.MercStanceOf(words[1])
		if !ok {
			SendErrorMessage(sess, "/merc stance passive, assist or aggressive.")
			return
		}
		if !out(m.gw.SetMercStance(sess, slot, s)) {
			return
		}
		if m.db != nil {
			for _, r := range rows {
				if slot == 0 || r.Slot == slot {
					if err := m.db.SetMercStance(p.CharServerID, r.Slot, int(s)); err != nil {
						log.Printf("Merc: %s's stance not kept: %v", p.Name, err)
					}
				}
			}
		}
		SendClientMessage(sess, mercStanceWords[s])
	case "defensive", "offensive":
		on := verb == "offensive"
		slots, others := m.gw.SetMercOffensive(sess, slot, on)
		if len(slots) == 0 {
			if others > 0 {
				SendErrorMessage(sess, mercModeHealersLine)
			} else {
				out(0)
			}
			return
		}
		if m.db != nil {
			for _, sl := range slots {
				if err := m.db.SetMercOffensive(p.CharServerID, sl, on); err != nil {
					log.Printf("Merc: %s's healer mode not kept: %v", p.Name, err)
				}
			}
		}
		SendClientMessage(sess, mercModeWords[on])
	case "follow", "stay":
		if !out(m.gw.SetMercStay(sess, slot, verb == "stay")) {
			return
		}
		if verb == "stay" {
			SendClientMessage(sess, "Your mercenary holds its place.")
		} else {
			SendClientMessage(sess, "Your mercenary follows you.")
		}
	case "camp": // entity/merccamp.go: a toggle
		n, camped := m.gw.ToggleMercCamp(sess, slot)
		if !out(n) {
			return
		}
		SendClientMessage(sess, mercCampWords(camped, n > 1))
	case "attack":
		name, why := m.gw.MercAttack(sess, slot)
		if why != "" {
			SendErrorMessage(sess, why)
			return
		}
		SendClientMessage(sess, "Your mercenary attacks "+name+".")
	case "path":
		if slot = m.oneSlot(sess, rows, slot, "path"); slot > 0 {
			m.path(sess, p, slot, strings.Join(words[1:], " "))
		}
	case "master":
		if slot = m.oneSlot(sess, rows, slot, "master"); slot > 0 {
			m.master(sess, p, slot, strings.Join(words[1:], " ")) // mercmaster.go
		}
	case "were":
		m.were(sess, p, rows, slot, strings.Join(words[1:], " ")) // mercwere.go
	case "pet":
		if slot = m.oneSlot(sess, rows, slot, "pet"); slot > 0 {
			m.pet(sess, p, slot, strings.Join(words[1:], " ")) // mercpetkind.go
		}
	case "charm": // entity/mercharm.go
		var line, why string
		if len(words) > 1 && (words[1] == "off" || words[1] == "release") {
			line, why = m.gw.MercCharmOff(sess, slot)
		} else {
			line, why = m.gw.MercCharm(sess, slot, m.now())
		}
		if why != "" {
			SendErrorMessage(sess, why)
			return
		}
		SendClientMessage(sess, line)
	case "helm":
		m.mercHide(sess, p, rows, slot, words[1:], false)
	case "look":
		m.mercHide(sess, p, rows, slot, words[1:], true)
	case "loot": // mercloot.go: the character's, every merc's
		m.lootCommand(sess, p, words[1:])
	case "group":
		if line := m.gw.AskMercGroup(sess); line != "" {
			SendClientMessage(sess, line)
		}
	case "aoe", "single", "give", "inv", "inventory", "items", "equip", "unequip", "take", "use", "stock", "claim":
		m.invCommand(sess, p, rows, slot, verb, strings.Join(words[1:], " ")) // mercinv.go
	default:
		SendClientMessage(sess, mercHelpLine)
	}
}

// mercPicked is the slot a word names among the rows: its number (1 to 3),
// or a hire's name (any case).
func mercPicked(rows []database.MercRow, word string) (int, bool) {
	if len(word) == 1 && word[0] >= '1' && word[0] <= '0'+database.MercSlots {
		return int(word[0] - '0'), true
	}
	for _, r := range rows {
		if strings.EqualFold(r.Name, word) {
			return r.Slot, true
		}
	}
	return 0, false
}

// oneSlot is the slot an order for one merc takes: the one named, else the
// one hired (none hired: slot 1, whose refusal says so); several hired and
// none named, 0, the player told to name one.
func (m *Mercs) oneSlot(sess *session.Session, rows []database.MercRow, slot int, verb string) int {
	switch {
	case slot > 0:
		return slot
	case len(rows) <= 1:
		if len(rows) == 1 {
			return rows[0].Slot
		}
		return 1
	}
	SendErrorMessage(sess, fmt.Sprintf(mercWhichLine, verb, mercRowNames(rows)))
	return 0
}

// mercRowNames is the hires by slot and name, for a line.
func mercRowNames(rows []database.MercRow) string {
	var out []string
	for _, r := range rows {
		out = append(out, fmt.Sprintf("%d %s", r.Slot, r.Name))
	}
	return strings.Join(out, ", ")
}

// mercNoneOut is the line for an order no merc out took.
func mercNoneOut(slot int, rows []database.MercRow) string {
	if slot > 0 {
		for _, r := range rows {
			if r.Slot == slot {
				return fmt.Sprintf("Your mercenary %s is not out.", r.Name)
			}
		}
		return fmt.Sprintf("You have no mercenary %d.", slot)
	}
	return "You have no mercenary out."
}

// dismiss is /merc dismiss, and vanilla's Group > Dismiss Mercenary
// (mercui.go): the merc of the slot (out, on standby, or waiting outside the
// arena) sent away and its hire ended.
func (m *Mercs) dismiss(sess *session.Session, p *entity.Player, slot int) {
	name, ok := m.dismissOne(p, sess, slot)
	if !ok {
		SendErrorMessage(sess, "You have no mercenary out.")
		return
	}
	SendClientMessage(sess, fmt.Sprintf("You dismiss %s. The Mercenary Recruitment board will hire you another.", name))
	if m.db != nil {
		m.claimKeeping(sess, p, false) // what it held comes back (mercinv.go)
	}
}

// dismissOne ends the hire of the slot's merc (out, on standby, waiting
// outside the arena, or resting after its death: its row alone), saying
// nothing. It reports the merc's name, and whether there was one.
func (m *Mercs) dismissOne(p *entity.Player, sess *session.Session, slot int) (string, bool) {
	name, ok := m.gw.DismissMerc(sess, slot, m.now())
	if !ok && m.db != nil {
		if row, kept, err := m.db.Merc(p.CharServerID, slot); err == nil && kept {
			name, ok = row.Name, true
		}
	}
	if !ok {
		return "", false
	}
	if m.db != nil {
		if err := m.db.DeleteMerc(p.CharServerID, slot); err != nil {
			log.Printf("Merc: %s's dismissal of %q not kept: %v", p.Name, name, err)
		}
	}
	return name, true
}

// dismissAll is /merc dismiss all (petition 3204, Packmaster): every merc the
// player has hired sent away through dismissOne, one line for the count.
func (m *Mercs) dismissAll(sess *session.Session, p *entity.Player) {
	n := 0
	for slot := 1; slot <= database.MercSlots; slot++ {
		if _, ok := m.dismissOne(p, sess, slot); ok {
			n++
		}
	}
	if n == 0 {
		SendErrorMessage(sess, "You have no mercenaries.")
		return
	}
	word := "mercenaries"
	if n == 1 {
		word = "mercenary"
	}
	SendClientMessage(sess, fmt.Sprintf("You dismiss %d %s. The Mercenary Recruitment board will hire you more.", n, word))
	if m.db != nil {
		m.claimKeeping(sess, p, false) // what they held comes back (mercinv.go)
	}
}

// mercVerbs are /merc's words, which "/t merc <word>" takes as the command
// (chat.go: anything else to a "merc" is a tell).
var mercVerbs = map[string]bool{"status": true, "dismiss": true, "stance": true, "follow": true, "stay": true, "camp": true, "attack": true,
	"group": true, "revive": true, "help": true, "path": true, "pet": true, "charm": true, "list": true, "defensive": true,
	"offensive": true, "menu": true, "master": true, "aoe": true, "single": true, "give": true, "inv": true, "inventory": true, "items": true,
	"equip": true, "unequip": true, "take": true, "use": true, "stock": true, "claim": true, "spells": true, "helm": true, "look": true,
	"rename": true, "were": true, "surname": true, "spellset": true, "spellsets": true, "unmem": true, "unmemorize": true, "loot": true}

// mercWords reports a tell's body that is /merc's: none, or one of its words
// first, or second after a slot's number, or "rename" second after a merc's
// name ("/t merc Jormonis rename Rennis": petrename.go).
func mercWords(body string) bool {
	f := strings.Fields(strings.ToLower(body))
	return len(f) == 0 || mercVerbs[f[0]] || len(f) > 1 && mercVerbs[f[1]] && len(f[0]) == 1 && f[0][0] >= '1' && f[0][0] <= '3' ||
		len(f) > 2 && (f[1] == "rename" || f[1] == "surname" || f[1] == "spellset" || f[1] == "spellsets" || f[1] == "unmem" || f[1] == "unmemorize")
}

// A healer's modes' lines (the owner, 2026-11-12: "add defensive/offensive
// for healers: defensive = heals/buffs only; offensive = they can cast
// offensive spells"). Defensive is a new hire's.
var mercModeWords = map[bool]string{
	false: "Your healer is defensive: it heals and buffs, and casts nothing at your foes.",
	true:  "Your healer is offensive: it casts its attacks in a fight as well, healing first whenever one of you is hurt.",
}

const mercModeHealersLine = "Only a healer (a cleric, druid or shaman) is defensive or offensive."

// mercStanceWords are the stances' lines.
var mercStanceWords = map[entity.MercStance]string{
	entity.MercPassive:    "Your mercenary is passive: it fights only what /merc attack names. A healer still heals.",
	entity.MercAssist:     "Your mercenary assists you: it fights what you attack, and what fights anyone you heal, and it buffs your group (not a raid). It fights back what attacks it.",
	entity.MercAggressive: "Your mercenary is aggressive: it fights what you or your group attack, and what fights anyone you or they heal, and it heals and buffs your group too. It fights back what attacks it.",
}

// status is /merc alone: each hire by slot, out (said), on standby, resting
// (its time left); one rested and not out (or /merc revive) brought back; none,
// how to hire one. slot names one, 0 every one.
func (m *Mercs) status(sess *session.Session, p *entity.Player, rows []database.MercRow, slot int, revive bool) {
	out := map[int]entity.MercInfo{}
	for _, info := range m.gw.MercInfosOf(sess) {
		out[info.Slot] = info
	}
	standby := m.gw.MercStandby(sess)
	if m.db == nil && len(out) > 0 {
		for _, info := range out {
			rows = append(rows, database.MercRow{Slot: info.Slot, Name: info.Name, Class: info.Class, Race: info.Race})
		}
	}
	if len(rows) == 0 {
		SendClientMessage(sess, mercNoneLine)
		return
	}
	now := m.now()
	if len(rows) > 1 && slot == 0 {
		SendClientMessage(sess, fmt.Sprintf("Your mercenaries, %d of %d:", len(rows), database.MercSlots))
	}
	var bring []database.MercRow
	for _, row := range rows {
		if slot != 0 && row.Slot != slot {
			continue
		}
		head := ""
		if len(rows) > 1 {
			head = fmt.Sprintf("%d. ", row.Slot)
		}
		if info, ok := out[row.Slot]; ok {
			line := fmt.Sprintf("%sYour mercenary %s, a level %d %s %s (%s): %d/%d hit points, %d/%d power, %s", head,
				info.Name, info.Level, entity.RaceName(info.Race), entity.ClassName(info.Class), entity.MercRoleName(info.Class),
				info.HP, info.MaxHP, info.Power, info.MaxPower, entity.MercStanceNames[info.Stance])
			if info.Master != "" {
				line += ", Master Class " + info.Master
			}
			if info.Were != "" {
				line += ", in " + info.Were // mercwere.go
			}
			if mode := entity.MercModeName(info.Class, info.Offensive); mode != "" {
				line += ", " + mode
			}
			if info.Camp {
				line += ", holding your camp"
			} else if info.Stay {
				line += ", holding its place"
			}
			if info.Target != "" {
				line += ", fighting " + info.Target
			}
			SendClientMessage(sess, line+".")
			continue
		}
		if name, ok := standby[row.Slot]; ok {
			SendClientMessage(sess, fmt.Sprintf("%sYour mercenary %s, a %s %s, is on standby: it comes back when your group has a place for it.",
				head, name, entity.RaceName(row.Race), entity.ClassName(row.Class)))
			continue
		}
		if now.Before(row.DeadUntil) {
			SendClientMessage(sess, head+fmt.Sprintf(mercRestLine, row.Name, int(row.DeadUntil.Sub(now).Seconds()+0.5)))
			continue
		}
		bring = append(bring, row)
	}
	if len(bring) > 0 && p.IsDead() {
		SendErrorMessage(sess, "The dead call no one.")
		return
	}
	for _, row := range bring {
		if m.db != nil && row.ServerID != 0 {
			m.bring(sess, p, row, now)
		}
	}
	if len(out) > 0 && !revive {
		SendClientMessage(sess, mercHelpLine)
	}
}

// Restore gives a player carried through a keep restart its merc back where
// it stood, or on standby (entity/keepmerc.go), made from its row at its
// level.
func (m *Mercs) Restore(sess *session.Session, p *entity.Player, k entity.KeptMerc, now time.Time) {
	if m == nil || m.db == nil || !MercsOn() {
		return
	}
	row, ok, err := m.db.Merc(p.CharServerID, max(k.Slot, 1))
	if err != nil || !ok {
		return
	}
	kit, err := m.kit(row, p.Level)
	if err != nil {
		log.Printf("Keep: %s's mercenary %q: %v", p.Name, row.Name, err)
		return
	}
	m.loadStock(p) // its alchemists' stock (mercinv.go)
	m.gw.RestoreMerc(sess, kit, k, now)
}

// mercHide is /merc helm [on|off] (petition 2965, "hide helm from merc") and, look true, /merc look
// [on|off] (its follow-up: a tank's whole appearance): off hides the helm's look (look: every armour
// piece's, the robe and the helm, entity.MercArmorLook) of the merc of the slot (0 every hire), on
// shows it again, neither turns each over. The pieces stay worn, their stats theirs; only what every
// client is shown of them is bare (MercLook.Hidden), at once for a merc out (its kit made again) and
// kept in its row (charmerc.hide_helm, hide_look) over logouts and restarts. Look off hides the helm
// whatever /merc helm says; look on leaves a helm /merc helm hid hidden.
func (m *Mercs) mercHide(sess *session.Session, p *entity.Player, rows []database.MercRow, slot int, args []string, look bool) {
	if m.db == nil {
		return
	}
	want := -1 // -1 turn over, 0 shown, 1 hidden
	if len(args) > 0 {
		switch args[0] {
		case "on", "show", "shown":
			want = 0
		case "off", "hide", "hidden":
			want = 1
		default:
			SendErrorMessage(sess, map[bool]string{false: mercHelmUsage, true: mercLookUsage}[look])
			return
		}
	}
	n := 0
	for _, r := range rows {
		if slot != 0 && r.Slot != slot {
			continue
		}
		hide := !r.HideHelm
		set := m.db.SetMercHideHelm
		if look {
			hide, set = !r.HideLook, m.db.SetMercHideLook
		}
		if want >= 0 {
			hide = want == 1
		}
		if err := set(p.CharServerID, r.Slot, hide); err != nil {
			log.Printf("Merc: %s's %q's helm or look not kept: %v", p.Name, r.Name, err)
			SendErrorMessage(sess, mercKitFailed)
			return
		}
		m.rekitSlot(p, r.Slot)
		n++
		line := map[bool]string{true: mercHelmHidden, false: mercHelmShown}[hide]
		switch {
		case look && hide:
			line = mercLookHidden
		case look && r.HideHelm:
			line = mercLookShownHelmNot
		case look:
			line = mercLookShown
		case r.HideLook && !hide:
			line = mercHelmLookOff
		}
		SendClientMessage(sess, fmt.Sprintf(line, r.Name))
	}
	if n == 0 {
		SendErrorMessage(sess, mercHelmNone)
	}
}

// /merc helm's lines.
const (
	mercHelmUsage  = "/merc [name or 1-3] helm [on|off]: its helm shown or hidden."
	mercHelmHidden = "%s's helm is hidden. It still wears it."
	mercHelmShown  = "%s's helm is shown."
	mercHelmNone   = "You have no mercenary."

	mercLookUsage        = "/merc [name or 1-3] look [on|off]: its armour's look shown or hidden."
	mercLookHidden       = "%s's armour is hidden. It still wears it."
	mercLookShown        = "%s's armour is shown."
	mercLookShownHelmNot = "%s's armour is shown, its helm still hidden (/merc helm on shows it)."
	mercHelmLookOff      = "%s's helm will show once /merc look is on: its armour, the helm too, is hidden now."
)
