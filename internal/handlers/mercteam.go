package handlers

import (
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// mercteam.go — saved teams of mercenaries at the board (the owner,
// 2026-11-28: "At the mercenary board, give the player 2 save slots. When
// used, this saves their currently mercenary loadout - including which classes
// they picked, which paths, which mastery's, their saved spellbar, and which
// race they selected. Allow them to name it up to 6 characters long. When the
// player goes to the sign they can pick one of their templates and it will
// summon all of them configured as such", and "be sure to not delete the items
// in the mercs inventory, maybe make those just persist ... Just so long as
// they cant duplicate items and its not deleting their stuff").
//
// The board's first question has "Saved teams" last, which asks:
//
//   - a saved team, by its name and classes: it comes at once, in place of
//     the mercs hired (useTeam). Mercs in no saved team are named first and
//     asked about: calling a team ends their hires.
//   - "Save my mercenaries": which of the two (database.MercTeamSlots), one
//     that holds a team asked again before it is replaced. Every hire's row is
//     kept whole (out, on standby or resting): its class, path, race, sex and
//     look, its name and surname, its Master Class, its ten spell slots and
//     the spells turned off, its pet, were form, stance, a healer's or a
//     Cocktail alchemist's mode, its helm and look shown or not
//     (database/mercteams.go).
//   - "Name a team": CLIENT has no text field a server can open, so, as for a
//     Summoning Portal's name (summonportal.go), the player's next plain chat
//     line by the board within mercTeamNameWait is the name (TakeTeamName), no
//     one hearing it: up to database.MercTeamNameMax letters, numbers or
//     spaces that the name filter lets by (refusedTeamName: its digits read as
//     letters too); anything else is refused and the board listens on. Each is
//     logged as a rename is (petnamelog, kind "merc team"). Asked after a save
//     too. A team with no name is "Team 1" or "Team 2".
//
// A team called is the hires' change, and only theirs:
//
//   - Who stands where (mercTeamPlaces): a merc still hired keeps its place,
//     then one takes the place of a merc of its class, then its saved place
//     where a merc stands, then any such place: what each place holds goes on
//     to the merc it suits best, and as few places as can be lose theirs.
//   - What a place's merc held stays there, for the merc that comes to it: no
//     record leaves its place, so none can be doubled or lost
//     (database.SwapMercs, one transaction with the hires). Each record keeps
//     how each class of its place last had it (charmercitem.wore, written as a
//     class leaves), and the merc coming wears what its class wore there last;
//     a record its class never had there it goes on wearing when it may
//     (cannotWear, its slots, what else it wears), else it carries it
//     (mercRefit). So two teams share their gear, and each class finds its
//     own on as it left it.
//   - A place left with no merc (a team smaller than the one it stands in
//     for) gives what it held back as a dismissal does: to the pack as it has
//     room, else to the keeping, until /merc claim (mercinv.go).
//   - A rest after a death is its place's: the merc that comes to it waits it
//     out, so a team is no way past it.
//   - Their names are the world's (petition 2409): one another's hire or a
//     character took meanwhile, or the name filter refuses now, gives way to
//     a new one, and a surname the filter refuses now, alone or with its name,
//     is taken off: said, and the team keeps the change from then on.
//
// Refused, with nothing changed: away from the board, dead, in a fight of the
// player's or of a merc's (the mercs come whole and rested), in the arena, or
// Hardcore (entity.MercTeamRefusal).

// mercTeamReach is how near the board a team is called and a name listened
// for (a few steps from a talk's reach, as the dye picker's).
const mercTeamReach = entity.InteractRange * 3

// mercTeamNameWait is how long the board listens for a team's name.
const mercTeamNameWait = time.Minute

// The saved teams' lines (ours). A question is 127 characters at most, an
// answer 63.
const (
	mercTeamsAnswer = "Saved teams"
	mercTeamSave    = "Save my mercenaries"
	mercTeamRename  = "Name a team"
	mercTeamsAsk    = "Mercenary Recruitment: 'Which team? It takes the place of the mercenaries you have.'"
	mercTeamsFirst  = "Mercenary Recruitment: 'No team is saved yet.'"
	mercTeamsAbout  = "I can keep two teams of mercenaries for you: each one's class, path, race, Master Class and spells. " +
		"What you give a mercenary stays with its place, for whoever stands there next."
	mercTeamsNone     = "You have no mercenaries to save and no saved team. Hire some first, then save them here as a team."
	mercTeamSaveAsk   = "Mercenary Recruitment: 'Save them as which team?'"
	mercTeamEmpty     = "%s: empty"
	mercTeamOverAsk   = "Replace %s with the mercenaries you have now?"
	mercTeamOverYes   = "Yes, replace it"
	mercTeamSaved     = "I will remember your team: %s."
	mercTeamNameAsk   = "Saved as %s. Will you name it?"
	mercTeamNameYes   = "I will type a name"
	mercTeamNameKeep  = "Keep the name %s"
	mercTeamRenameAsk = "Mercenary Recruitment: 'Name which team?'"
	mercTeamListens   = "Type a name for %s in chat, up to %d letters or numbers, and press Enter. Only the board will hear it."
	mercTeamNameLong  = "%q has %d characters: a team's name has up to %d. Type another."
	mercTeamNameBad   = "A team's name is letters, numbers and spaces only. Type another."
	mercTeamNameNot   = renameFiltered + " Type another."
	mercTeamNamed     = "Your team is now named %s."
	mercTeamGone      = "I keep no such team for you now."
	mercTeamMoved     = "Your mercenaries have changed since I asked. Nothing was done: ask me again."
	mercTeamSureAsk   = "In no saved team: %s. Let them go and call %s?"
	mercTeamSureYes   = "Yes, call %s"
	mercTeamHere      = "%s is your team now: %s."
	mercTeamNewName   = "The name %s cannot be used now: your %s is named %s."
	mercTeamNoSurname = "%s cannot have its saved surname now: it has none."
	mercTeamTookOff   = "%s carries %d of the items worn in its place before. /merc %s inv shows them."
)

// mercTeamClasses is the mercs' classes, for a line.
func mercTeamClasses(mercs []database.MercRow) string {
	var names []string
	for _, r := range mercs {
		names = append(names, entity.ClassName(r.Class))
	}
	return strings.Join(names, ", ")
}

// mercTeamLabel is a team as an answer names it: "Raid: Warrior, Cleric".
func mercTeamLabel(t database.MercTeam) string {
	return mercLabel(t.Label() + ": " + mercTeamClasses(t.Mercs))
}

// teamsOf is the player's hires and saved teams, what has become of its mercs
// so far kept first; false (said) when they cannot be read.
func (m *Mercs) teamsOf(sess *session.Session, p *entity.Player) ([]database.MercRow, map[int]database.MercTeam, bool) {
	if m.db == nil {
		mercSay(sess, mercKitFailed)
		return nil, nil, false
	}
	m.gw.RunMercNotes()
	rows, err := m.db.Mercs(p.CharServerID)
	if err == nil {
		var teams map[int]database.MercTeam
		if teams, err = m.db.MercTeams(p.CharServerID); err == nil {
			return rows, teams, true
		}
	}
	log.Printf("Merc: %s's teams: %v", p.Name, err)
	mercSay(sess, mercKitFailed)
	return nil, nil, false
}

// askTeams is the board's Saved teams (the file's doc).
func (m *Mercs) askTeams(sess *session.Session, p *entity.Player, npc entity.EntityID) {
	rows, teams, ok := m.teamsOf(sess, p)
	if !ok {
		return
	}
	a := mercAsk{stage: mercStageTeams, npc: npc}
	var answers []string
	add := func(key, answer string, team int) {
		a.keys, a.ids, answers = append(a.keys, key), append(a.ids, team), append(answers, answer)
	}
	for team := 1; team <= database.MercTeamSlots; team++ {
		if t, has := teams[team]; has {
			add("use", mercTeamLabel(t), team)
		}
	}
	if len(rows) > 0 {
		add("save", mercTeamSave, 0)
	}
	if len(teams) > 0 {
		add("name", mercTeamRename, 0)
	}
	if len(answers) == 0 {
		mercSay(sess, mercTeamsNone)
		return
	}
	question := mercTeamsAsk
	if len(teams) == 0 {
		mercSay(sess, mercTeamsAbout)
		question = mercTeamsFirst
	}
	m.mu.Lock()
	m.askLocked(sess, p, a, question, answers)
	m.mu.Unlock()
}

// teamsAnswer is a choice in the saved teams' boxes (Answer's).
func (m *Mercs) teamsAnswer(sess *session.Session, p *entity.Player, a mercAsk, n int) {
	switch a.stage {
	case mercStageTeams:
		if n >= len(a.keys) {
			return
		}
		switch a.keys[n] {
		case "use":
			m.useTeam(sess, p, a.npc, a.ids[n], false)
		case "save":
			m.askTeamSave(sess, p, a.npc)
		case "name":
			m.askTeamName(sess, p, a.npc)
		}
	case mercStageTeamSave:
		if n < len(a.ids) {
			m.saveTeam(sess, p, a.npc, a.ids[n], false)
		}
	case mercStageTeamOver:
		if n == 0 {
			m.saveTeam(sess, p, a.npc, a.team, true)
		}
	case mercStageTeamNamed:
		if n == 0 {
			m.listenTeamName(sess, p, a.npc, a.team)
		}
	case mercStageTeamName:
		if n < len(a.ids) {
			m.listenTeamName(sess, p, a.npc, a.ids[n])
		}
	case mercStageTeamSure:
		if n == 0 {
			m.useTeam(sess, p, a.npc, a.team, true)
		}
	}
}

// --- saving ---

// askTeamSave asks which team the mercs hired are saved as.
func (m *Mercs) askTeamSave(sess *session.Session, p *entity.Player, npc entity.EntityID) {
	rows, teams, ok := m.teamsOf(sess, p)
	if !ok {
		return
	}
	if len(rows) == 0 {
		mercSay(sess, mercTeamsNone)
		return
	}
	a := mercAsk{stage: mercStageTeamSave, npc: npc}
	var answers []string
	for team := 1; team <= database.MercTeamSlots; team++ {
		label := fmt.Sprintf(mercTeamEmpty, database.MercTeamDefaultName(team))
		if t, has := teams[team]; has {
			label = mercTeamLabel(t)
		}
		a.ids, answers = append(a.ids, team), append(answers, label)
	}
	m.mu.Lock()
	m.askLocked(sess, p, a, mercTeamSaveAsk, answers)
	m.mu.Unlock()
}

// saveTeam keeps the player's hires as the team, asked first when the team
// holds another (sure: it was), then asks whether to name it.
func (m *Mercs) saveTeam(sess *session.Session, p *entity.Player, npc entity.EntityID, team int, sure bool) {
	rows, teams, ok := m.teamsOf(sess, p)
	if !ok {
		return
	}
	if len(rows) == 0 {
		mercSay(sess, mercTeamsNone)
		return
	}
	t, has := teams[team]
	if has && !sure {
		m.mu.Lock()
		m.askLocked(sess, p, mercAsk{stage: mercStageTeamOver, npc: npc, team: team}, fmt.Sprintf(mercTeamOverAsk, mercTeamLabel(t)),
			[]string{mercTeamOverYes, "No"})
		m.mu.Unlock()
		return
	}
	if err := m.db.SaveMercTeam(p.CharServerID, team, rows, m.now()); err != nil {
		log.Printf("Merc: %s's team %d not saved: %v", p.Name, team, err)
		mercSay(sess, mercKitFailed)
		return
	}
	t.Team = team
	log.Printf("Merc: %s saves team %d (%q): %s", p.Name, team, t.Label(), mercRowsSaid(rows))
	mercSay(sess, fmt.Sprintf(mercTeamSaved, mercRowsSaid(rows)))
	m.mu.Lock()
	m.askLocked(sess, p, mercAsk{stage: mercStageTeamNamed, npc: npc, team: team}, fmt.Sprintf(mercTeamNameAsk, t.Label()),
		[]string{mercTeamNameYes, fmt.Sprintf(mercTeamNameKeep, t.Label())})
	m.mu.Unlock()
}

// mercRowsSaid is the mercs by name, race and class, for a line.
func mercRowsSaid(rows []database.MercRow) string {
	var said []string
	for _, r := range rows {
		said = append(said, fmt.Sprintf("%s the %s %s", r.Name, entity.RaceName(r.Race), entity.ClassName(r.Class)))
	}
	return strings.Join(said, ", ")
}

// --- naming ---

// mercTeamNaming is a player whose next line is awaited as a team's name.
type mercTeamNaming struct {
	team   int
	npc    entity.EntityID // the board
	until  time.Time
	modeAt time.Time // the last 0x000E during the wait (summonportal.go)
}

// askTeamName asks which saved team to name; with one, its name is listened
// for at once.
func (m *Mercs) askTeamName(sess *session.Session, p *entity.Player, npc entity.EntityID) {
	_, teams, ok := m.teamsOf(sess, p)
	if !ok {
		return
	}
	a := mercAsk{stage: mercStageTeamName, npc: npc}
	var answers []string
	for team := 1; team <= database.MercTeamSlots; team++ {
		if t, has := teams[team]; has {
			a.ids, answers = append(a.ids, team), append(answers, mercTeamLabel(t))
		}
	}
	switch len(a.ids) {
	case 0:
		mercSay(sess, mercTeamGone)
	case 1:
		m.listenTeamName(sess, p, npc, a.ids[0])
	default:
		m.mu.Lock()
		m.askLocked(sess, p, a, mercTeamRenameAsk, answers)
		m.mu.Unlock()
	}
}

// listenTeamName takes the player's next line as the team's name.
func (m *Mercs) listenTeamName(sess *session.Session, p *entity.Player, npc entity.EntityID, team int) {
	_, teams, ok := m.teamsOf(sess, p)
	if !ok {
		return
	}
	t, has := teams[team]
	if !has {
		mercSay(sess, mercTeamGone)
		return
	}
	m.mu.Lock()
	m.naming[p.CharServerID] = &mercTeamNaming{team: team, npc: npc, until: m.now().Add(mercTeamNameWait)}
	m.mu.Unlock()
	SendClientMessage(sess, fmt.Sprintf(mercTeamListens, t.Label(), database.MercTeamNameMax))
}

// ModeChanged is a 0x000E: within portalOneLine the next line is a /command's,
// no name (summonportal.go).
func (m *Mercs) ModeChanged(p *entity.Player) {
	if m == nil || p == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if w := m.naming[p.CharServerID]; w != nil {
		w.modeAt = m.now()
	}
}

// TakeTeamName is asked of every typed line, after the portal's TakeName: a
// line awaited as a team's name is taken, and it reports true: the caller
// shows it to no one. One refused leaves the board listening. Any other line,
// a command's among them, is the chat's.
func (m *Mercs) TakeTeamName(sess *session.Session, p *entity.Player, line string) bool {
	if m == nil || m.db == nil || p == nil {
		return false
	}
	line = strings.TrimSpace(line)
	if line == "" || line[0] == '/' || line[0] == '#' {
		return false
	}
	now := m.now()
	m.mu.Lock()
	w := m.naming[p.CharServerID]
	if w == nil || !w.modeAt.IsZero() && now.Sub(w.modeAt) < portalOneLine {
		m.mu.Unlock()
		return false
	}
	team, npc, until := w.team, w.npc, w.until
	m.mu.Unlock()
	stop := func() {
		m.mu.Lock()
		delete(m.naming, p.CharServerID)
		m.mu.Unlock()
	}
	if now.After(until) || !heroicRaidsNear(m.gw, p, npc, mercTeamReach) {
		stop()
		return false // too late, or walked away: it talks to the room
	}
	old := database.MercTeamDefaultName(team)
	if teams, err := m.db.MercTeams(p.CharServerID); err == nil && len(teams[team].Mercs) > 0 {
		old = teams[team].Label()
	}
	name, why := mercTeamNameOf(line)
	v := petVerdict{name: name, refusal: why, reason: "not letters, numbers and spaces, or too long"}
	switch {
	case why == mercTeamNameNot:
		v.reason, v.filtered = "a word the name filter refuses", true
	case why == "":
		stop()
		v.reason = ""
		if err := m.db.SetMercTeamName(p.CharServerID, team, name); err != nil {
			log.Printf("Merc: %s's team %d not named %q: %v", p.Name, team, name, err)
			v.refusal, v.reason = mercKitFailed, "its row could not be written"
		}
	}
	m.logRename(sess, p, "merc team", old, line, v) // petrename.go: the GMs' Pet renames
	if v.refusal != "" {
		SendErrorMessage(sess, v.refusal)
		return true
	}
	SendClientMessage(sess, fmt.Sprintf(mercTeamNamed, name))
	return true
}

// mercTeamNameOf is the line as a team's name, its spaces made single, or why
// it is none.
func mercTeamNameOf(line string) (name, why string) {
	name = strings.Join(strings.Fields(line), " ")
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == ' ') {
			return "", mercTeamNameBad
		}
	}
	if n := utf8.RuneCountInString(name); n > database.MercTeamNameMax {
		return "", fmt.Sprintf(mercTeamNameLong, name, n, database.MercTeamNameMax)
	}
	if name == "" {
		return "", mercTeamNameBad
	}
	if refusedTeamName(name) {
		return "", mercTeamNameNot
	}
	return name, ""
}

// --- calling one ---

// unsavedMercs is the hires' names that none of the teams holds (by name and
// class): a team called now ends them for good.
func unsavedMercs(rows []database.MercRow, teams map[int]database.MercTeam) []string {
	var out []string
	for _, r := range rows {
		saved := false
		for _, t := range teams {
			saved = saved || slices.ContainsFunc(t.Mercs, func(s database.MercRow) bool { return sameMerc(r, s) })
		}
		if !saved {
			out = append(out, r.Name)
		}
	}
	return out
}

// sameMerc reports two rows one merc, hired or saved.
func sameMerc(a, b database.MercRow) bool {
	return a.Class == b.Class && a.Race == b.Race && strings.EqualFold(a.Name, b.Name)
}

// mercTeamPlaces is the place each merc of the team takes, by the hires now
// (the file's doc). A team is never more mercs than there are places.
func mercTeamPlaces(team, hires []database.MercRow) []int {
	hired := map[int]database.MercRow{}
	for _, r := range hires {
		hired[r.Slot] = r
	}
	places, used := make([]int, len(team)), map[int]bool{}
	for _, suits := range []func(t, h database.MercRow, stands bool, place int) bool{
		func(t, h database.MercRow, stands bool, place int) bool { return stands && sameMerc(t, h) },
		func(t, h database.MercRow, stands bool, place int) bool { return stands && t.Class == h.Class },
		func(t, h database.MercRow, stands bool, place int) bool { return stands && t.Slot == place },
		func(t, h database.MercRow, stands bool, place int) bool { return stands },
		func(t, h database.MercRow, stands bool, place int) bool { return t.Slot == place },
		func(t, h database.MercRow, stands bool, place int) bool { return true },
	} {
		for i, t := range team {
			for place := 1; place <= database.MercSlots && places[i] == 0; place++ {
				h, stands := hired[place]
				if !used[place] && suits(t, h, stands, place) {
					places[i], used[place] = place, true
				}
			}
		}
	}
	return places
}

// mercRefit is a place's records as the merc next has them, its class was the
// place's until now (the file's doc), and how many worn until now it carries.
func mercRefit(items []database.MercItem, was int, next database.MercRow, level int) (fits []database.MercItemFit, off int) {
	type want struct {
		i, loc int
		known  bool // its class's own last wear, not the class before's
	}
	var wants []want
	fits = make([]database.MercItemFit, len(items))
	for i, it := range items {
		wore := maps.Clone(it.Wore)
		if wore == nil {
			wore = map[int]int{}
		}
		wore[was] = it.EquipLoc
		fits[i] = database.MercItemFit{ID: it.ID, Slot: it.Slot, EquipLoc: -1, Wore: wore}
		loc, known := wore[next.Class]
		if !known {
			loc = it.EquipLoc
		}
		if loc >= 0 {
			wants = append(wants, want{i, loc, known})
		}
	}
	slices.SortStableFunc(wants, func(a, b want) int {
		if a.known != b.known {
			if a.known {
				return -1
			}
			return 1
		}
		return a.loc - b.loc
	})
	wearer := mercWearer(next, level)
	var worn []want
	for _, w := range wants {
		pat := &items[w.i].Pattern
		if pat.EquipSlot == wearCape || cannotWear(wearer, pat) != "" || !slices.Contains(equipSlotsFor(pat.EquipSlot, next.Class), w.loc) {
			continue
		}
		// two go on together unless they share a slot or each takes the other
		// off (the one that does not is put on last: a thrown weapon after the
		// sword)
		if slices.ContainsFunc(worn, func(o want) bool {
			return o.loc == w.loc || slices.Contains(equipDisplaces(pat.EquipSlot, w.loc), o.loc) &&
				slices.Contains(equipDisplaces(items[o.i].Pattern.EquipSlot, o.loc), w.loc)
		}) {
			continue
		}
		worn = append(worn, w)
		fits[w.i].EquipLoc = w.loc
	}
	for i, it := range items {
		if it.EquipLoc >= 0 && fits[i].EquipLoc < 0 {
			off++
		}
	}
	return fits, off
}

// teamRows is the hires the team makes in place of rows, each in its place
// (mercTeamPlaces) with the rest the place is in (out is the places whose merc
// is out: none of those rests), its name and surname ones it may have. One
// changed is changed in t's mercs too, and said is the line for each.
func (m *Mercs) teamRows(p *entity.Player, rows []database.MercRow, t database.MercTeam, out map[int]bool, now time.Time) (next []database.MercRow, said []string, err error) {
	elsewhere, err := m.db.MercNamesElsewhere(p.CharServerID)
	if err != nil {
		return nil, nil, err
	}
	mine := map[string]bool{strings.ToLower(p.Name): true}
	var anew []int
	for i, r := range t.Mercs {
		low := strings.ToLower(r.Name)
		if _, held := elsewhere[low]; held || mine[low] || low == "" || refusedName(r.Name) {
			anew = append(anew, i)
			continue
		}
		mine[low] = true
	}
	if len(anew) > 0 {
		var taken []string
		for n := range elsewhere {
			taken = append(taken, n)
		}
		for n := range mine {
			taken = append(taken, n)
		}
		for _, i := range anew {
			r := &t.Mercs[i]
			old := r.Name
			r.Name = mercName(p.CharServerID, r.Class, r.Race, now, taken...)
			taken = append(taken, r.Name)
			said = append(said, fmt.Sprintf(mercTeamNewName, old, entity.ClassName(r.Class), r.Name))
		}
	}
	for i := range t.Mercs {
		if r := &t.Mercs[i]; refusedFullName(r.Name, r.Surname) { // its name passed above: the surname
			log.Printf("PetRename: FILTERED %s's saved merc %q's surname %q taken off", p.Name, r.Name, r.Surname)
			r.Surname = ""
			said = append(said, fmt.Sprintf(mercTeamNoSurname, r.Name))
		}
	}
	hired := map[int]database.MercRow{}
	for _, r := range rows {
		hired[r.Slot] = r
	}
	for i, place := range mercTeamPlaces(t.Mercs, rows) {
		r := t.Mercs[i]
		r.ServerID, r.Slot, r.Hired, r.DeadUntil = p.CharServerID, place, now, time.Time{}
		if h, ok := hired[place]; ok {
			if !out[place] && now.Before(h.DeadUntil) {
				r.DeadUntil = h.DeadUntil
			}
			if sameMerc(r, h) {
				r.Hired = h.Hired
			}
		}
		next = append(next, r)
	}
	return next, said, nil
}

// useTeam calls the player's saved team (the file's doc): sure, its mercs in
// no saved team were asked about.
func (m *Mercs) useTeam(sess *session.Session, p *entity.Player, npc entity.EntityID, team int, sure bool) {
	if why := m.gw.MercTeamRefusal(sess); why != "" {
		SendErrorMessage(sess, why)
		return
	}
	if !heroicRaidsNear(m.gw, p, npc, mercTeamReach) {
		SendColoredChat(sess, talkOutOfReachLine, 255, 63, 63)
		return
	}
	rows, teams, ok := m.teamsOf(sess, p)
	if !ok {
		return
	}
	t, has := teams[team]
	if !has || slices.ContainsFunc(t.Mercs, func(r database.MercRow) bool { return r.Class < 0 || r.Class > 14 }) {
		mercSay(sess, mercTeamGone)
		return
	}
	if lost := unsavedMercs(rows, teams); len(lost) > 0 && !sure {
		m.mu.Lock()
		m.askLocked(sess, p, mercAsk{stage: mercStageTeamSure, npc: npc, team: team},
			fmt.Sprintf(mercTeamSureAsk, strings.Join(lost, ", "), t.Label()), []string{fmt.Sprintf(mercTeamSureYes, t.Label()), "No"})
		m.mu.Unlock()
		return
	}

	now := m.now()
	out := map[int]bool{}
	for _, info := range m.gw.MercInfosOf(sess) {
		out[info.Slot] = true
	}
	next, said, err := m.teamRows(p, rows, t, out, now)
	off := map[int]int{}
	var fits []database.MercItemFit
	for _, r := range next {
		for _, h := range rows {
			if err != nil || h.Slot != r.Slot {
				continue
			}
			var items []database.MercItem
			if items, err = m.db.MercItems(p.CharServerID, r.Slot); err == nil {
				f, n := mercRefit(items, h.Class, r, p.Level)
				fits, off[r.Slot] = append(fits, f...), n
			}
		}
	}
	if err == nil {
		err = m.db.SwapMercs(p.CharServerID, rows, next, fits)
	}
	if errors.Is(err, database.ErrMercsChanged) {
		mercSay(sess, mercTeamMoved)
		return
	}
	if err != nil {
		log.Printf("Merc: %s's team %d not called: %v", p.Name, team, err)
		mercSay(sess, mercKitFailed)
		return
	}
	log.Printf("Merc: %s calls team %d (%q): %s, in place of %s; %d records stay in their places", p.Name, team, t.Label(),
		mercRowsSaid(next), mercRowsSaid(rows), len(fits))
	if len(said) > 0 { // the names it has from now on
		if err := m.db.SaveMercTeam(p.CharServerID, team, t.Mercs, t.Saved); err != nil {
			log.Printf("Merc: %s's team %d's new names not kept: %v", p.Name, team, err)
		}
	}
	m.teamCome(sess, p, rows, next, out, now)

	mercSay(sess, fmt.Sprintf(mercTeamHere, t.Label(), mercRowsSaid(next)))
	for _, line := range said {
		SendClientMessage(sess, line)
	}
	for _, r := range next {
		if n := off[r.Slot]; n > 0 {
			SendClientMessage(sess, fmt.Sprintf(mercTeamTookOff, r.Name, n, strings.ToLower(r.Name)))
		}
	}
	m.claimKeeping(sess, p, false) // what a place left with no merc held
}

// teamCome is the World's half of a team called, its rows kept: each merc of
// next in its place, a place with none out first (so a group of the player and
// its mercs alone is never left with no merc, which would end it), one whose
// place rests when its rest ends; the mercs of rows in no place of next's gone;
// one group box for all of them; their surnames told and their windows sent
// again.
func (m *Mercs) teamCome(sess *session.Session, p *entity.Player, rows, next []database.MercRow, out map[int]bool, now time.Time) {
	m.stockFor(p) // its alchemists' stock, if the World has none of its (mercinv.go)
	m.gw.HoldMercAsk(sess, true)
	defer m.gw.HoldMercAsk(sess, false)
	order := slices.Clone(next)
	slices.SortStableFunc(order, func(a, b database.MercRow) int {
		switch {
		case out[a.Slot] == out[b.Slot]:
			return 0
		case out[b.Slot]:
			return -1
		}
		return 1
	})
	taken := map[int]bool{}
	for _, r := range order {
		taken[r.Slot] = true
		if now.Before(r.DeadUntil) {
			m.gw.DropStandby(sess, r.Slot)
			SendClientMessage(sess, fmt.Sprintf(mercRestLine, r.Name, int(r.DeadUntil.Sub(now).Seconds()+0.5)))
			m.backWhenRested(sess, p, r.Slot, r.DeadUntil)
			continue
		}
		why := mercKitFailed
		kit, err := m.kit(r, p.Level)
		if err == nil {
			_, why, _ = m.gw.HireMercAt(sess, r.Slot, kit, entity.MercStance(r.Stance), now)
		}
		if why != "" {
			// hired all the same (its row), but not here: the one before it,
			// whose hire ended, does not stay. /merc or the next login brings it
			log.Printf("Merc: %s's %q of slot %d did not come: %s (%v)", p.Name, r.Name, r.Slot, why, err)
			m.gw.DismissMerc(sess, r.Slot, now)
			SendErrorMessage(sess, why)
		}
	}
	for _, r := range rows {
		if !taken[r.Slot] {
			m.gw.DismissMerc(sess, r.Slot, now)
		}
	}
	if s := surnamesH.Load(); s != nil {
		var pairs []surnamePair
		for _, r := range rows {
			if r.Surname != "" {
				pairs = append(pairs, surnamePair{r.Name, ""})
			}
		}
		for _, r := range next {
			if r.Surname != "" {
				pairs = append(pairs, surnamePair{r.Name, r.Surname})
			}
		}
		s.tell(pairs...)
	}
	m.winMu.Lock()
	if w := m.winOpen[p.CharServerID]; w != nil && !taken[w.slot] {
		delete(m.winOpen, p.CharServerID)
	}
	m.winMu.Unlock()
	for _, r := range next {
		m.pushWindow(sess, p, r.Slot)
	}
}
