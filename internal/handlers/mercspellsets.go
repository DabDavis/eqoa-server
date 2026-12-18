package handlers

import (
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// mercspellsets.go — a player's saved spell sets for its mercs (the owner,
// 2026-12-18: "for mercs save spellsets as options for players, for each
// class"), and unmemorizing from the chat ("for merc spells add a unmemorize
// all and unmemorize one at a time").
//
// A set is the ten spells of a merc's slots (mercloadout.go) saved under a
// name, kept for the merc's CLASS (database/mercspellsets.go, charmercsets):
// one saved on a wizard is offered on every wizard the character hires, on
// none of its other classes and to no other character. Up to
// database.MercSpellSetsMax a class; a name is 1 to
// database.MercSpellSetNameMax printable characters, unique within the class
// in any case, and saving under a name a set has saves over it.
//
// Loading a set puts its ten on the merc's slots as they stand in it, each
// spell the merc can cast (its window's book, mercWindowBook, at its level
// now); a spell it cannot (a higher level's, one no longer in its class's
// book) leaves its slot empty, and the player is told how many.
//
// Two roads, one set of rules: vanilla's spell window (OpcodeMercSpellsAsk's
// asks 5-8 and the state's sets after the ten: mercwin.go), and the chat's
// /merc [name] spellset list | save <name> | load <name> | delete <name> |
// rename <name> to <new name>, which a PS2 has. /merc [name] unmem all | <1-10>
// empties the ten or one slot as the window's Unmemorize All (ask 3) and
// Unmemorize (ask 2, spell 0) do.

// The spell window's asks of the sets (OpcodeMercSpellsAsk): each a name (u8
// byte count, its bytes); a rename the old name then the new.
const (
	mercSpellsSave   = 5
	mercSpellsLoad   = 6
	mercSpellsDelete = 7
	mercSpellsRename = 8
)

const (
	mercSetsUsage     = "/merc [name] spellset list, save <set>, load <set>, delete <set>, rename <set> to <new set>: a set is your mercenary's ten spells, kept for every mercenary of its class."
	mercSetNameRule   = "A spell set's name is 1 to %d letters, numbers, spaces or marks (no |)."
	mercSetsFullLine  = "You have %d %s spell sets, the most: delete one, or save over one by its name."
	mercSetNoneLine   = "You have no %s spell set %q.%s"
	mercSetTakenLine  = "You have a %s spell set %q already."
	mercUnmemUsage    = "/merc [name] unmem all, or unmem <1-10>: its slots, or one, emptied."
	mercSetsNoneSaved = "You have no %s spell sets. /merc spellset save <set> keeps %s's ten."
)

// cleanSpellSetName is the name as kept: its spaces trimmed and runs of them
// one; why, when the rules refuse it.
func cleanSpellSetName(s string) (name, why string) {
	name = strings.Join(strings.Fields(s), " ")
	if name == "" || len(name) > database.MercSpellSetNameMax {
		return "", fmt.Sprintf(mercSetNameRule, database.MercSpellSetNameMax)
	}
	for _, c := range []byte(name) {
		if c < 0x20 || c > 0x7E || c == '|' {
			return "", fmt.Sprintf(mercSetNameRule, database.MercSpellSetNameMax)
		}
	}
	return name, ""
}

// className is the class's name, lower case, for a line.
func mercClassWord(class int) string { return strings.ToLower(entity.ClassName(class)) }

// spellSetBook is the hire's book as its window lists it and the ten on its
// slots (its own, or its default while none is set), and whether it is out:
// out, the World's; else made from its row at its owner's level.
func (m *Mercs) spellSetBook(sess *session.Session, p *entity.Player, row database.MercRow) (book []entity.MercBookSpell, slots []int, out bool, err error) {
	if book, slots, _, ok := m.gw.MercLoadout(sess, row.Slot); ok {
		return book, slots, true, nil
	}
	kit, err := m.kit(row, p.Level)
	if err != nil {
		return nil, nil, false, err
	}
	book = entity.MercWindowBook(kit)
	if row.SpellSlots != nil {
		slots = make([]int, database.MercSpellSlotCount)
		copy(slots, row.SpellSlots)
	} else {
		slots = entity.MercDefaultLoadout(kit)
	}
	return book, slots, false, nil
}

// keepSpellSlots keeps the ten on the hire's slots (its row, and the merc out
// takes them) and sends an open window its state; false, the player told,
// when the row could not be written.
func (m *Mercs) keepSpellSlots(sess *session.Session, p *entity.Player, row database.MercRow, slots []int) bool {
	if err := m.db.SetMercSpellSlots(p.CharServerID, row.Slot, slots); err != nil {
		log.Printf("Merc: %s's %q's spell slots not kept: %v", p.Name, row.Name, err)
		SendErrorMessage(sess, mercKitFailed)
		return false
	}
	m.gw.SetMercLoadout(sess, row.Slot, slots)
	log.Printf("Merc: %s's %q's spell slots: %v", p.Name, row.Name, slots)
	return true
}

// spellSetNames is the class's sets' names, for a line.
func (m *Mercs) spellSetNames(p *entity.Player, class int) string {
	sets, _ := m.db.MercSpellSets(p.CharServerID, class)
	if len(sets) == 0 {
		return ""
	}
	names := make([]string, len(sets))
	for i, s := range sets {
		names[i] = s.Name
	}
	return " Yours: " + strings.Join(names, ", ") + "."
}

// saveSpellSet keeps the hire's ten as its class's set of the name.
func (m *Mercs) saveSpellSet(sess *session.Session, p *entity.Player, row database.MercRow, asked string) bool {
	name, why := cleanSpellSetName(asked)
	if why != "" {
		SendErrorMessage(sess, why)
		return false
	}
	_, slots, _, err := m.spellSetBook(sess, p, row)
	if err != nil {
		log.Printf("Merc: %s's %q's kit: %v", p.Name, row.Name, err)
		SendErrorMessage(sess, mercKitFailed)
		return false
	}
	replaced, err := m.db.SaveMercSpellSet(p.CharServerID, row.Class, name, slots, m.now())
	switch {
	case errors.Is(err, database.ErrMercSpellSetsFull):
		SendErrorMessage(sess, fmt.Sprintf(mercSetsFullLine, database.MercSpellSetsMax, mercClassWord(row.Class)))
		return false
	case err != nil:
		log.Printf("Merc: %s's spell set %q not kept: %v", p.Name, name, err)
		SendErrorMessage(sess, mercKitFailed)
		return false
	}
	n := 0
	for _, id := range slots {
		if id != 0 {
			n++
		}
	}
	if replaced {
		SendClientMessage(sess, fmt.Sprintf("You save %s's %d spells over your %s spell set %q.", row.Name, n, mercClassWord(row.Class), name))
	} else {
		SendClientMessage(sess, fmt.Sprintf("You save %s's %d spells as your %s spell set %q: every %s of yours may load it.", row.Name, n,
			mercClassWord(row.Class), name, mercClassWord(row.Class)))
	}
	return true
}

// loadSpellSet puts the class's set of the name on the hire's slots, each
// spell it can cast; the rest left empty and counted.
func (m *Mercs) loadSpellSet(sess *session.Session, p *entity.Player, row database.MercRow, asked string) bool {
	name, why := cleanSpellSetName(asked)
	if why != "" {
		SendErrorMessage(sess, why)
		return false
	}
	set, ok, err := m.db.MercSpellSet(p.CharServerID, row.Class, name)
	if err != nil {
		SendErrorMessage(sess, mercKitFailed)
		return false
	}
	if !ok {
		SendErrorMessage(sess, fmt.Sprintf(mercSetNoneLine, mercClassWord(row.Class), name, m.spellSetNames(p, row.Class)))
		return false
	}
	book, _, _, err := m.spellSetBook(sess, p, row)
	if err != nil {
		log.Printf("Merc: %s's %q's kit: %v", p.Name, row.Name, err)
		SendErrorMessage(sess, mercKitFailed)
		return false
	}
	slots := make([]int, database.MercSpellSlotCount)
	dropped := 0
	for i, id := range set.Slots {
		if i >= len(slots) || id == 0 {
			continue
		}
		knows := slices.ContainsFunc(book, func(b entity.MercBookSpell) bool { return b.Spell.SpellID == id })
		if !knows || slices.Contains(slots, id) {
			dropped++
			continue
		}
		slots[i] = id
	}
	if !m.keepSpellSlots(sess, p, row, slots) {
		return false
	}
	line := fmt.Sprintf("%s takes up your spell set %q.", row.Name, set.Name)
	switch dropped {
	case 0:
	case 1:
		line += fmt.Sprintf(" 1 of its spells is not in %s's book: its slot is left empty.", row.Name)
	default:
		line += fmt.Sprintf(" %d of its spells are not in %s's book: their slots are left empty.", dropped, row.Name)
	}
	SendClientMessage(sess, line)
	return true
}

// deleteSpellSet deletes the class's set of the name.
func (m *Mercs) deleteSpellSet(sess *session.Session, p *entity.Player, row database.MercRow, asked string) bool {
	name, _ := cleanSpellSetName(asked)
	if set, ok, _ := m.db.MercSpellSet(p.CharServerID, row.Class, name); ok {
		name = set.Name // as it was saved
	}
	err := m.db.DeleteMercSpellSet(p.CharServerID, row.Class, name)
	switch {
	case errors.Is(err, database.ErrMercSpellSetNone):
		SendErrorMessage(sess, fmt.Sprintf(mercSetNoneLine, mercClassWord(row.Class), strings.TrimSpace(asked), m.spellSetNames(p, row.Class)))
		return false
	case err != nil:
		SendErrorMessage(sess, mercKitFailed)
		return false
	}
	SendClientMessage(sess, fmt.Sprintf("You delete your %s spell set %q.", mercClassWord(row.Class), name))
	return true
}

// renameSpellSet names the class's set from anew.
func (m *Mercs) renameSpellSet(sess *session.Session, p *entity.Player, row database.MercRow, from, asked string) bool {
	from, _ = cleanSpellSetName(from)
	if set, ok, _ := m.db.MercSpellSet(p.CharServerID, row.Class, from); ok {
		from = set.Name // as it was saved
	}
	to, why := cleanSpellSetName(asked)
	if why != "" {
		SendErrorMessage(sess, why)
		return false
	}
	err := m.db.RenameMercSpellSet(p.CharServerID, row.Class, from, to)
	switch {
	case errors.Is(err, database.ErrMercSpellSetNone):
		SendErrorMessage(sess, fmt.Sprintf(mercSetNoneLine, mercClassWord(row.Class), from, m.spellSetNames(p, row.Class)))
		return false
	case errors.Is(err, database.ErrMercSpellSetTaken):
		SendErrorMessage(sess, fmt.Sprintf(mercSetTakenLine, mercClassWord(row.Class), to))
		return false
	case err != nil:
		SendErrorMessage(sess, mercKitFailed)
		return false
	}
	SendClientMessage(sess, fmt.Sprintf("Your %s spell set %q is now %q.", mercClassWord(row.Class), from, to))
	return true
}

// listSpellSets says the class's sets.
func (m *Mercs) listSpellSets(sess *session.Session, p *entity.Player, row database.MercRow) {
	sets, err := m.db.MercSpellSets(p.CharServerID, row.Class)
	if err != nil {
		SendErrorMessage(sess, mercKitFailed)
		return
	}
	if len(sets) == 0 {
		SendClientMessage(sess, fmt.Sprintf(mercSetsNoneSaved, mercClassWord(row.Class), row.Name))
		return
	}
	names := make([]string, len(sets))
	for i, s := range sets {
		names[i] = s.Name
	}
	SendClientMessage(sess, fmt.Sprintf("Your %s spell sets (%d of %d): %s.", mercClassWord(row.Class), len(sets), database.MercSpellSetsMax,
		strings.Join(names, ", ")))
}

// spellSetAsk is one of the window's asks of the sets (mercSpellsSave..
// mercSpellsRename): rest the name(s).
func (m *Mercs) spellSetAsk(sess *session.Session, p *entity.Player, row database.MercRow, op byte, rest []byte) bool {
	name, rest, ok := readName8(rest)
	if !ok {
		return false
	}
	switch op {
	case mercSpellsSave:
		return m.saveSpellSet(sess, p, row, name)
	case mercSpellsLoad:
		return m.loadSpellSet(sess, p, row, name)
	case mercSpellsDelete:
		return m.deleteSpellSet(sess, p, row, name)
	case mercSpellsRename:
		to, _, ok := readName8(rest)
		if !ok {
			return false
		}
		return m.renameSpellSet(sess, p, row, name, to)
	}
	return false
}

// readName8 reads writeName8's string; false when short.
func readName8(b []byte) (string, []byte, bool) {
	if len(b) < 1 || len(b) < 1+int(b[0]) {
		return "", b, false
	}
	n := int(b[0])
	return string(b[1 : 1+n]), b[1+n:], true
}

// mercSpellsetLine reads /merc [name or slot] spellset <verb> [set], the set's
// name as typed (not lowered).
func mercSpellsetLine(args string) (pick, verb, rest string, ok bool) {
	f := strings.Fields(args)
	at := -1
	for i, w := range f {
		if strings.EqualFold(w, "spellset") || strings.EqualFold(w, "spellsets") {
			at = i
			break
		}
	}
	if at < 0 || at > 1 {
		return "", "", "", false
	}
	if at == 1 {
		pick = f[0]
	}
	if len(f) > at+1 {
		verb = strings.ToLower(f[at+1])
	}
	if len(f) > at+2 {
		rest = strings.Join(f[at+2:], " ")
	}
	return pick, verb, rest, true
}

// spellsetCommand is /merc spellset (the file's doc).
func (m *Mercs) spellsetCommand(sess *session.Session, p *entity.Player, rows []database.MercRow, pick, verb, rest string) {
	if m.db == nil || len(rows) == 0 {
		SendErrorMessage(sess, mercNoneLine)
		return
	}
	slot := 0
	if pick != "" {
		s, ok := mercPicked(rows, pick)
		if !ok {
			SendErrorMessage(sess, fmt.Sprintf(mercRenameNoNamed, pick, mercRowNames(rows)))
			return
		}
		slot = s
	}
	if slot = m.oneSlot(sess, rows, slot, "spellset "+verb); slot == 0 {
		return
	}
	row, ok := m.mercRowOf(sess, p, slot)
	if !ok {
		return
	}
	done := false
	switch verb {
	case "", "list":
		m.listSpellSets(sess, p, row)
		return
	case "save":
		done = m.saveSpellSet(sess, p, row, rest)
	case "load":
		done = m.loadSpellSet(sess, p, row, rest)
	case "delete", "del", "remove":
		done = m.deleteSpellSet(sess, p, row, rest)
	case "rename":
		from, to, ok := m.splitSetRename(p, row.Class, rest)
		if !ok {
			SendErrorMessage(sess, "/merc spellset rename <set> to <new set>.")
			return
		}
		done = m.renameSpellSet(sess, p, row, from, to)
	default:
		SendClientMessage(sess, mercSetsUsage)
		return
	}
	if done {
		m.pushSpells(sess, p, row.Slot)
	}
}

// splitSetRename splits "<set> to <new set>" at a " to " whose left is a set
// of the class's (names may hold " to "), else at the first.
func (m *Mercs) splitSetRename(p *entity.Player, class int, rest string) (from, to string, ok bool) {
	low := strings.ToLower(rest)
	var first [2]string
	found := false
	for i := 0; ; {
		j := strings.Index(low[i:], " to ")
		if j < 0 {
			break
		}
		at := i + j
		l, r := strings.TrimSpace(rest[:at]), strings.TrimSpace(rest[at+4:])
		if !found {
			first, found = [2]string{l, r}, true
		}
		if _, have, _ := m.db.MercSpellSet(p.CharServerID, class, strings.Join(strings.Fields(l), " ")); have {
			return l, r, true
		}
		i = at + 1
	}
	return first[0], first[1], found
}

// mercUnmemLine reads /merc [name or merc's number] unmem <all or 1-10>: the
// words past the verb its own (a number there a spell slot, not a merc).
func mercUnmemLine(args string) (pick string, rest []string, ok bool) {
	f := strings.Fields(strings.ToLower(args))
	at := slices.IndexFunc(f, func(w string) bool { return w == "unmem" || w == "unmemorize" })
	if at < 0 || at > 1 {
		return "", nil, false
	}
	if at == 1 {
		pick = f[0]
	}
	return pick, f[at+1:], true
}

// unmemCommand is /merc [name] unmem all | <1-10>: the window's Unmemorize
// All and Unmemorize, for a PS2 too. words are past the verb.
func (m *Mercs) unmemCommand(sess *session.Session, p *entity.Player, rows []database.MercRow, pick string, words []string) {
	if m.db == nil || len(rows) == 0 {
		SendErrorMessage(sess, mercNoneLine)
		return
	}
	slot := 0
	if pick != "" {
		s, ok := mercPicked(rows, pick)
		if !ok {
			SendErrorMessage(sess, fmt.Sprintf(mercRenameNoNamed, pick, mercRowNames(rows)))
			return
		}
		slot = s
	}
	if len(words) != 1 {
		SendClientMessage(sess, mercUnmemUsage)
		return
	}
	at := -1
	if words[0] != "all" {
		n, err := strconv.Atoi(words[0])
		if err != nil || n < 1 || n > database.MercSpellSlotCount {
			SendClientMessage(sess, mercUnmemUsage)
			return
		}
		at = n - 1
	}
	if slot = m.oneSlot(sess, rows, slot, "unmem"); slot == 0 {
		return
	}
	row, ok := m.mercRowOf(sess, p, slot)
	if !ok {
		return
	}
	_, slots, _, err := m.spellSetBook(sess, p, row)
	if err != nil {
		SendErrorMessage(sess, mercKitFailed)
		return
	}
	if at < 0 {
		slots = make([]int, database.MercSpellSlotCount)
	} else {
		slots[at] = 0
	}
	if !m.keepSpellSlots(sess, p, row, slots) {
		return
	}
	if at < 0 {
		SendClientMessage(sess, fmt.Sprintf("%s's spell slots are empty: it casts nothing until you give it spells (/merc %s spells).", row.Name,
			strings.ToLower(row.Name)))
	} else {
		SendClientMessage(sess, fmt.Sprintf("%s's spell slot %d is empty.", row.Name, at+1))
	}
	m.pushSpells(sess, p, row.Slot)
}
