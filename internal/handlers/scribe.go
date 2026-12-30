package handlers

import (
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// Scribing: the item menu's Use on a spell scroll (UseItem(i, 0), the 0x003E
// equip.go takes for everything else) puts the scroll's spell in the
// character's book, and the scroll is gone.
//
// What the reference server does, recorded with eqoa harvest on 2026-10-21 (a druid of
// level 23 buying at two of Freeport's spell vendors, then using each scroll):
//
//   - learned: 0x003C with the scroll's list index, sound 0 and one, then
//     0x00B3 with stamp 0 and flag 1 (word 721, "You have gained a new
//     ability.") and the ability at the next display index, off the bar
//     (valid 0, slot -1, lockout 0, VIAbility+0x14 -1);
//   - refused, the scroll kept: one line of 0x0A7B in (255, 63, 63), "This
//     item can't be used by your class." for a cleric's scroll, "You are not
//     high enough level to equip that item." for one of level 24, "You
//     already know this spell." for one in the book.
//
// The checks run in VIPlayer::CanUse's order (class, race, level), so what
// the server refuses is what the client already shows as unusable. Two
// lines are not the reference server's: the race one (the reference server's scroll masks name the
// races that can be the class, so no character of the class is refused by
// race), and the one for a scroll whose spell has no record here (the reference server
// has one for every scroll it sells). The level is the scroll's and its
// spell's both: a scroll of a lower level than its spell is refused in the
// level's words too (ours: the reference server's scrolls ask for their spells' levels).

// scrollIcon is the art every spell scroll carries (itempattern.itemicon):
// all 508 of the reference server's vendor scrolls show it, and Return Home's. A scroll
// names its spell only by its own name, so the icon is what keeps a potion
// of a spell's name ("Invisibility") from being scribed.
const scrollIcon = -607649328

// The refusals, in the reference server's colour.
const (
	scribeWrongClass = "This item can't be used by your class."
	scribeWrongRace  = "This item can't be used by your race."
	scribeTooLow     = "You are not high enough level to equip that item."
	scribeKnown      = "You already know this spell."
	scribeNoSpell    = "The spell on this scroll cannot be learned here yet."
)

var scribeRefusalRGB = [3]uint8{255, 63, 63}

// isScroll is whether an item is a spell scroll: the scroll's art on
// something not worn.
func isScroll(p *database.ItemPatternRecord) bool {
	return int32(p.ItemIcon) == scrollIcon && p.EquipSlot == -1
}

// classTag is a scroll name's trailing class tag: "Root (SHA/DRD)",
// "Invisibility (SHA, WIZ)".
var classTag = regexp.MustCompile(`\s*\((?:[A-Za-z]{2,3}(?:\s*[,/]\s*)?)+\)\s*$`)

// spellKey is the name a scroll and its spell share, compared as
// tools/import_sandstorm_harvest.py's spell_name compares them: no '$' mark,
// no class tag, no bard '+', a backtick read as an apostrophe, any case.
func spellKey(name string) string {
	n := strings.TrimSpace(name)
	n = strings.TrimSpace(strings.TrimSuffix(n, "$"))
	n = classTag.ReplaceAllString(n, "")
	n = strings.ReplaceAll(n, "+", "")
	n = strings.ReplaceAll(n, "`", "'")
	return strings.ToLower(strings.TrimSpace(n))
}

// exactKey is a spell's name as a scroll names it exactly: spellKey with
// its bard "+" kept, so "Anthem of Hope" is not "Anthem of Hope +" (the
// workbook import of 2026-11-01: a base spell and its mastery's "+" are two
// spells, and the base's scroll scribed the "+" record).
func exactKey(name string) string {
	n := strings.TrimSpace(name)
	n = strings.TrimSpace(strings.TrimSuffix(n, "$"))
	n = classTag.ReplaceAllString(n, "")
	n = strings.ReplaceAll(n, "`", "'")
	return strings.Join(strings.Fields(strings.ToLower(n)), " ")
}

// scrollSpell is the spell a scroll teaches, out of every pattern in id
// order, for no class in particular (scrollSpellFor).
func scrollSpell(spells []database.SpellName, scroll string, level int) (database.SpellName, bool) {
	return scrollSpellFor(spells, scroll, level, nil)
}

// scrollSpellFor is the spell a scroll teaches a character of a class whose
// spells (classspells) has reports: of the records of the scroll's exact name
// (exactKey), else of its name as spellKey reads it, the first its class has
// at the scroll's level, else the first its class has, else the first at the
// scroll's level, else the first. One name twice is mostly one spell numbered
// twice, Return Home's and the reference server's (Provoke is 674 and 1607, the same
// record); two classes' spells of one name are two records since the workbook
// import split them (Camouflage, the druid's and the ranger's), and the class
// tells them apart. has nil counts no class.
func scrollSpellFor(spells []database.SpellName, scroll string, level int, has func(spellID int) bool) (database.SpellName, bool) {
	return newSpellIndex(spells).scrollSpell(scroll, level, has)
}

// spellIndex is spell patterns by the two names a scroll may give its spell
// (exactKey, then spellKey), each name's in the patterns' order: a reader of
// many scrolls (the Spell Archivist's grant, archivist.go: 759 of them on the
// Heirloom server's data) reads every name once, not once a scroll.
type spellIndex struct {
	spells       []database.SpellName
	exact, loose map[string][]int // positions in spells
}

func newSpellIndex(spells []database.SpellName) *spellIndex {
	x := &spellIndex{spells: spells, exact: make(map[string][]int, len(spells)), loose: make(map[string][]int, len(spells))}
	for i, s := range spells {
		e, l := exactKey(s.Name), spellKey(s.Name)
		x.exact[e] = append(x.exact[e], i)
		x.loose[l] = append(x.loose[l], i)
	}
	return x
}

// scrollSpell is scrollSpellFor's answer out of the index.
func (x *spellIndex) scrollSpell(scroll string, level int, has func(spellID int) bool) (database.SpellName, bool) {
	for _, same := range [][]int{x.exact[exactKey(scroll)], x.loose[spellKey(scroll)]} {
		best, rank := -1, 0
		for _, i := range same {
			s := x.spells[i]
			r := 1
			if s.Level == level {
				r++
			}
			if has != nil && has(s.SpellID) {
				r += 2
			}
			if r > rank {
				best, rank = i, r
			}
		}
		if best >= 0 {
			return x.spells[best], true
		}
	}
	return database.SpellName{}, false
}

// scrollRefusal is why a character of the class, race and level may not use a
// scroll of these class and race masks and level, in VIPlayer::CanUse's order
// (class, race, level), or "" when it may: the scribe's checks, and the Spell
// Archivist's grant's (archivist.go).
func scrollRefusal(classUse, raceUse, levelReq, class, race, level int) string {
	switch {
	case classUse&(1<<uint(class)) == 0:
		return scribeWrongClass
	case !entity.Creation().AllClasses && raceUseForWire(raceUse)&(1<<uint(entity.WireRace(race))) == 0:
		// a scroll's races are the ones SOE let be its classes; with every class open to
		// every race (world.all_classes) they no longer decide (petition 1237: "new
		// race/classes need to be updated for spells": a gnome shadow knight was refused
		// every shadow knight's scroll)
		return scribeWrongRace
	case level < levelReq:
		return scribeTooLow
	}
	return ""
}

// nextDisplayIndex is where a new ability goes in the book: after the last
// one shown (display indices from 252 up are not).
func nextDisplayIndex(book []database.CharSpellEntry) int {
	next := 0
	for _, e := range book {
		if e.AddedOrder < 252 && e.AddedOrder >= next {
			next = e.AddedOrder + 1
		}
	}
	return next
}

// displayRun is where k new abilities go in the book, at display indices
// s to s+k-1: after the last one shown (nextDisplayIndex) when they fit below
// 252, as always; else the lowest run of k free indices below it, the gaps
// abilities taken out leave behind (Heirloom petition 4156: a shaman's book
// of 85 at indices up to 251, after mastery resets and path changes, read
// as full); 252 when there is no such run.
func displayRun(book []database.CharSpellEntry, k int) int {
	k = max(k, 1)
	if next := nextDisplayIndex(book); next+k <= 252 {
		return next
	}
	used := make([]bool, 252)
	for _, e := range book {
		if e.AddedOrder >= 0 && e.AddedOrder < 252 {
			used[e.AddedOrder] = true
		}
	}
	run := 0
	for i := range 252 {
		if used[i] {
			run = 0
			continue
		}
		if run++; run == k {
			return i - k + 1
		}
	}
	return 252
}

// freeDisplayIndices is up to k display indices for new abilities, in order:
// after the last one shown while they fit below 252, then the lowest free
// ones below it (displayRun's gaps); fewer when the book has no more room.
func freeDisplayIndices(book []database.CharSpellEntry, k int) []int {
	out := make([]int, 0, k)
	for i := nextDisplayIndex(book); i < 252 && len(out) < k; i++ {
		out = append(out, i)
	}
	if len(out) == k {
		return out
	}
	used := make([]bool, 252)
	for _, e := range book {
		if e.AddedOrder >= 0 && e.AddedOrder < 252 {
			used[e.AddedOrder] = true
		}
	}
	for _, i := range out {
		used[i] = true
	}
	for i := 0; i < 252 && len(out) < k; i++ {
		if !used[i] {
			out = append(out, i)
		}
	}
	return out
}

// scribe answers a Use of the scroll at list index idx (row): refused with a
// line and the scroll kept, or the spell added and the scroll taken.
func (h *EquipHandler) scribe(sess *session.Session, player *entity.Player, idx int, row *database.CharInventoryEntry) {
	p := &row.Pattern
	refuse := func(text string) {
		log.Printf("Scribe: %s, %q: %s", player.Name, p.ItemName, text)
		SendColoredChat(sess, text, scribeRefusalRGB[0], scribeRefusalRGB[1], scribeRefusalRGB[2])
	}
	if why := scrollRefusal(p.ClassUse, p.RaceUse, p.LevelReq, player.Class, player.Race, player.Level); why != "" {
		refuse(why)
		return
	}
	if h.spells == nil {
		log.Printf("Scribe: %s, %q: no spell store", player.Name, p.ItemName)
		refuse(scribeNoSpell)
		return
	}
	names, err := h.spells.SpellNames()
	if err != nil {
		log.Printf("Scribe: %s, %q: spell names: %v", player.Name, p.ItemName, err)
		return
	}
	var has func(int) bool
	if own, err := h.spells.ClassSpellIDs(player.Class); err != nil {
		log.Printf("Scribe: %s, %q: class spells: %v", player.Name, p.ItemName, err)
	} else {
		has = func(id int) bool { return own[id] }
	}
	spell, ok := scrollSpellFor(names, p.ItemName, p.LevelReq, has)
	if !ok {
		refuse(scribeNoSpell)
		return
	}
	// and the spell's own level: no scroll teaches a spell above its scriber
	// (2026-11-01: a scroll of level 4 taught a shadow knight of 4 Veil of
	// Death, a spell of level 12; tools/fix_scrolls.py brings a scroll's
	// level to its spell's)
	if player.Level < spell.Level {
		refuse(scribeTooLow)
		return
	}
	if title, locked := spellLockedFor(player.CharServerID, spell.SpellID); locked { // contentlock.go: the scroll kept
		refuse(fmt.Sprintf(lockedLine, spell.Name, title))
		return
	}
	pathChoices := Quests().pathBookChoices(player, spell.Level)
	// the book locked from its read to the spell's write (booklock.go), not
	// over the scroll's taking (the inventory's own locks)
	unlock := lockBook(player.CharServerID)
	book, err := h.spells.GetCharacterSpells(player.CharServerID)
	if err != nil {
		unlock()
		log.Printf("Scribe: %s, %q: the book: %v", player.Name, p.ItemName, err)
		return
	}
	// known: the record, or one of its exact name (a "+" record is another
	// spell: a bard who has Anthem of Hope + may learn Anthem of Hope)
	key := exactKey(spell.Name)
	for _, e := range book {
		if e.Pattern.SpellID == spell.SpellID || exactKey(e.Pattern.SpellName) == key {
			unlock()
			refuse(scribeKnown)
			return
		}
	}
	if why := pathChoices.scribeRefusal(spell, book); why != "" {
		unlock()
		refuse(why)
		return
	}
	// a spell a mastery rank it owns took out of its book (Live petition
	// 6285, Kraaven: Chardith's Boon 1 swaps Lifespike for Lifespike +, and a
	// Lifespike scroll then put Lifespike back beside it): known, as the
	// rank's improved one stands for it. A rank that does not take the base
	// out (a bard's Anthem of Hope beside Anthem of Hope +) refuses nothing.
	if taken, err := h.rankTaken(player.CharServerID); err != nil {
		log.Printf("Scribe: %s, %q: the masteries: %v (read as none)", player.Name, p.ItemName, err)
	} else if len(taken[spell.SpellID]) > 0 {
		unlock()
		refuse(scribeKnown)
		return
	}

	// An Ascended spell and its base (spellascended; board 1645): a base's
	// scroll is refused once its Ascended spell is known, and an Ascended
	// scroll takes the base's place in the book
	asc, err := h.spells.AscendedSpellBases()
	if err != nil {
		log.Printf("Scribe: %s, %q: the Ascended spells: %v (read as none)", player.Name, p.ItemName, err)
	}
	for a, base := range asc {
		if base != spell.SpellID {
			continue
		}
		for _, e := range book {
			if e.Pattern.SpellID == a {
				unlock()
				refuse(scribeKnown)
				return
			}
		}
	}
	if base, ok := asc[spell.SpellID]; ok {
		if baseRows := baseRowsOf(book, base, spellNameOf(names, base)); len(baseRows) > 0 {
			h.scribeAscended(sess, player, idx, row, spell, baseRows, unlock)
			return
		}
	}

	// The spell first: should taking the scroll then fail, the player keeps
	// a scroll of a spell known, rather than losing one for nothing.
	order := displayRun(book, 1)
	err = h.spells.AddSpell(player.CharServerID, spell.SpellID, order)
	unlock()
	if errors.Is(err, database.ErrSpellNeedsRank) {
		refuse("You need the class mastery rank that teaches this ability.")
		return
	}
	if err != nil {
		log.Printf("Scribe: %s, %q: adding spell %d: %v", player.Name, p.ItemName, spell.SpellID, err)
		return
	}
	if err := h.takeOne(sess, player, idx, row); err != nil {
		log.Printf("Scribe: %s, %q: taking the scroll: %v (the spell stays learned)", player.Name, p.ItemName, err)
	} else {
		queueReliable(sess, protocol.OpcodeRemoveInvItem, removeInvItemPayload(idx, 0, 1))
	}
	book, err = h.spells.GetCharacterSpells(player.CharServerID)
	if err != nil {
		log.Printf("Scribe: %s, %q: the book after: %v", player.Name, p.ItemName, err)
		return
	}
	for i := range book {
		if book[i].Pattern.SpellID == spell.SpellID {
			log.Printf("Scribe: %s learned %q (spell %d, display index %d) from %q",
				player.Name, spell.Name, spell.SpellID, order, p.ItemName)
			SendAbilityAdd(sess, 0, true, &book[i])
			return
		}
	}
	log.Printf("Scribe: %s, %q: spell %d was added and is not in the book", player.Name, p.ItemName, spell.SpellID)
}

// takeOne takes one of the record at list index idx, in the database and in
// the client's list (VIItemList::Took: the record leaves when none is left).
func (h *EquipHandler) takeOne(sess *session.Session, player *entity.Player, idx int, row *database.CharInventoryEntry) error {
	err := h.inventoryStore.TakeItems(player.CharServerID, row.ItemID, 1)
	if err != nil {
		return err
	}
	if l := sessionInvList(sess); l != nil {
		l.took(idx, 1)
	}
	return nil
}

// scribeAscendedLine is said when an Ascended scroll takes its base's place
// (board 1645; ours).
const scribeAscendedLine = "%s replaces %s in your spell book."

// spellNameOf is the record's name in names ("" none).
func spellNameOf(names []database.SpellName, id int) string {
	for _, s := range names {
		if s.SpellID == id {
			return s.Name
		}
	}
	return ""
}

// baseRowsOf are the book's rows of an Ascended spell's base: its record, or
// one of its exact name.
func baseRowsOf(book []database.CharSpellEntry, base int, name string) []database.CharSpellEntry {
	key := exactKey(name)
	var out []database.CharSpellEntry
	for _, e := range book {
		if e.Pattern.SpellID == base || name != "" && exactKey(e.Pattern.SpellName) == key {
			out = append(out, e)
		}
	}
	return out
}

// scribeAscended puts an Ascended scroll's spell in its base's place (board
// 1645): the base's rows out and the spell in at the first's display index,
// on the hot bar where it was, in one transaction; then the scroll taken, the
// client told as a path change tells it (0x00B8 a row gone, 0x00B3 the spell
// come), the World told (BookChanged) and the player told in one line. unlock
// is the book's lock, held until the write. Nothing is changed when the
// write fails.
func (h *EquipHandler) scribeAscended(sess *session.Session, player *entity.Player, idx int, row *database.CharInventoryEntry,
	spell database.SpellName, baseRows []database.CharSpellEntry, unlock func()) {
	first := baseRows[0]
	for _, e := range baseRows[1:] {
		if e.AddedOrder < first.AddedOrder {
			first = e
		}
	}
	var out []int
	seen := map[int]bool{}
	for _, e := range baseRows {
		if !seen[e.Pattern.SpellID] {
			seen[e.Pattern.SpellID] = true
			out = append(out, e.Pattern.SpellID)
		}
	}
	gone, err := h.spells.ReplaceSpell(player.CharServerID, out, spell.SpellID, first.AddedOrder, first.OnHotBar, first.WhereOnHotBar)
	unlock()
	if err != nil {
		log.Printf("Scribe: %s, %q: putting spell %d in for %v: %v (nothing changed)", player.Name, row.Pattern.ItemName, spell.SpellID, out, err)
		return
	}
	if err := h.takeOne(sess, player, idx, row); err != nil {
		log.Printf("Scribe: %s, %q: taking the scroll: %v (the spell stays learned)", player.Name, row.Pattern.ItemName, err)
	} else {
		queueReliable(sess, protocol.OpcodeRemoveInvItem, removeInvItemPayload(idx, 0, 1))
	}
	later := takeRows(sess, baseRows, nil)
	came := map[int]int{}
	if book, err := h.spells.GetCharacterSpells(player.CharServerID); err != nil {
		log.Printf("Scribe: %s, %q: the book after: %v", player.Name, row.Pattern.ItemName, err)
	} else {
		for i := range book {
			if book[i].Pattern.SpellID == spell.SpellID {
				SendAbilityAdd(sess, 0, true, &book[i])
				came[spell.SpellID] = book[i].AddedOrder
				break
			}
		}
	}
	if h.gameWorld != nil {
		h.gameWorld.BookChanged(sess, out, came, time.Now())
	}
	log.Printf("Scribe: %s learned %q (spell %d) in place of %q (%d rows, display index %d; %d past the book's end)",
		player.Name, spell.Name, spell.SpellID, first.Pattern.SpellName, gone, first.AddedOrder, len(later))
	SendColoredChat(sess, fmt.Sprintf(scribeAscendedLine, spell.Name, first.Pattern.SpellName), 255, 255, 0)
}

// rankTaken is the spells the mastery ranks a character owns took out of its
// book, each with those ranks (rankTakenSpells).
func (h *EquipHandler) rankTaken(serverID uint32) (map[int][]int, error) {
	return rankTakenSpells(h.spells, serverID)
}

// rankTakenSpells is the spells the mastery ranks a character owns take out of
// its book (entity.CMRank.BookChange's takes, each entry's alternatives too),
// each with the ranks that take it: the scribe's, and a quest's teaching's
// (teachLocked). A wizard's familiar is never one (isFamiliar: the Guardian and
// Gargoyle Familiar ranks put another pet beside it, as the Spell Archivist
// reads them, takenByOwned).
func rankTakenSpells(spells *database.SpellbookStore, serverID uint32) (map[int][]int, error) {
	owned, err := spells.OwnedRanks(serverID)
	if err != nil || len(owned) == 0 {
		return nil, err
	}
	rows, err := spells.MasteryRanks()
	if err != nil {
		return nil, err
	}
	out := map[int][]int{}
	for _, row := range rows {
		if !row.Enabled || !owned[row.ID] {
			continue
		}
		_, takes := entity.ParseCMRank(row).BookChange()
		for _, a := range takes {
			for _, id := range append([]int{a.SpellID}, a.Alts...) {
				if id > 0 && !isFamiliar(a.Name) {
					out[id] = append(out[id], row.ID)
				}
			}
		}
	}
	return out, nil
}
