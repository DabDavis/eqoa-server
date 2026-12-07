package handlers

import (
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// questpathoptions.go — a path reward quest offers the character's own path (jibrish, 2026-12-07:
// the level 30, 40 and 49 path reward quests asked every player both paths' options, whichever
// path they had taken, a cleric's 49 the heal path's abilities and the resist path's, each with
// either weapon; "It should offer own path or a broken version of the other path if applicable.").
//
// An option of a step's choice may name the path it is for (database.StepOption's Paths, the
// choices column's "path"; tools/path_reward_tags_20261207.py names them on the class quests,
// a path by its line's first spell as archivistPathLines has it). At a step whose options name
// paths the character is asked its own path's options and those naming none; another path's are
// not asked, and a pick of one (a box asked before the path was known) asks again. The path is:
//
//   - the one the Spell Archivist wrote into the book (a spell of one of the class's lines no
//     quest of the character gave, as questpathpick.go reads it): no other path's option could
//     be picked past it (pathPickRefusedLocked);
//   - else the path of the option the character picked last (charquests.picks; the row saved
//     last, then the quest of the higher level) of those naming one path: the level 20 class
//     quest's pick, a level 30 or 40 reward's, or the rehabilitator's change of one.
//
// An option the tool could not place (a spell of no line) names none and is asked of every path.
// When that leaves the character no option to pick but a stay (its path named by none, as a
// paladin's level 20 third path at a reward of the other two), every option is asked. When the
// path is not known (an old character whose picks were not kept, one moved from another server
// without them, one whose city's level 20 quest asked no pick and that has picked no reward
// since), every option is asked, as before; so is every option of a step none of whose options
// names a path (the data as it was). "A broken version of the other path" would be an option of
// a weaker record naming the paths of those it is for; none exists yet (the tool lists any it
// finds), so a step is asked its own path's options only.

// shownOptionsLocked is which of a step's options p is asked, by index; nil when every one is
// (no option names a path, p's path is not known, or none but a stay is for it). Must be called
// with q.mu held: it may read p's book.
func (q *QuestEngine) shownOptionsLocked(p *entity.Player, c *questChar, st *database.QuestStep) []bool {
	if st == nil {
		return nil
	}
	opts := st.Choices.Options
	named := false
	for i := range opts {
		named = named || len(opts[i].Paths) > 0
	}
	if !named {
		return nil
	}
	path, ok := q.charPathLocked(p, c)
	if !ok {
		return nil
	}
	shown := make([]bool, len(opts))
	pickable := false
	for i := range opts {
		shown[i] = opts[i].ForPath(path)
		pickable = pickable || shown[i] && !opts[i].Stay
	}
	if !pickable {
		return nil
	}
	return shown
}

// charPathLocked is the character's path (the file's doc): the archivist's, else its last pick
// of an option naming one path; false when neither is known. Must be called with q.mu held.
func (q *QuestEngine) charPathLocked(p *entity.Player, c *questChar) (string, bool) {
	if name, ok := q.archivistPathLocked(p); ok {
		return name, true
	}
	if c == nil {
		return "", false
	}
	type pick struct {
		path    string
		updated string
		level   int
		quest   int
		step    int
	}
	var last *pick
	later := func(a, b *pick) bool {
		switch {
		case a.updated != b.updated:
			return a.updated > b.updated
		case a.level != b.level:
			return a.level > b.level
		case a.quest != b.quest:
			return a.quest > b.quest
		}
		return a.step > b.step
	}
	for id, cq := range c.quests {
		qu := q.cat.byID[id]
		if qu == nil || cq == nil || cq.Picks == "" {
			continue
		}
		for step, k := range database.ParsePicks(cq.Picks) {
			st := qu.Step(step)
			if st == nil || k < 0 || k >= len(st.Choices.Options) || !passed(*cq, step) {
				continue
			}
			o := &st.Choices.Options[k]
			if len(o.Paths) != 1 { // none, or an option for more than one path: says no path
				continue
			}
			pk := &pick{path: o.Paths[0], updated: cq.Updated, level: qu.MinLevel, quest: qu.ID, step: step}
			if last == nil || later(pk, last) {
				last = pk
			}
		}
	}
	if last == nil {
		return "", false
	}
	return last.path, true
}

// archivistPathLocked is the path the Spell Archivist wrote into p's book, named by its line's
// first spell (archivistPathLines): the line of the book's spells of the class's lines that no
// quest of the character gave (spellsKeptButLocked, as pathPickRefusedLocked reads them); false
// for none, or for spells of two lines. Must be called with q.mu held.
func (q *QuestEngine) archivistPathLocked(p *entity.Player) (string, bool) {
	if p == nil || q.spells == nil || len(archivistPathLines[p.Class]) == 0 {
		return "", false
	}
	book, err := q.spells.GetCharacterSpells(p.CharServerID)
	if err != nil {
		return "", false
	}
	var kept map[int]bool
	line := -1
	for _, e := range book {
		k, is := pathLineOf(p.Class, e.Pattern.SpellName)
		if !is {
			continue
		}
		if kept == nil {
			kept = q.spellsKeptButLocked(p.CharServerID, p.Class, 0, 0)
		}
		if kept[e.Pattern.SpellID] {
			continue
		}
		if line >= 0 && line != k {
			return "", false
		}
		line = k
	}
	if line < 0 {
		return "", false
	}
	return archivistPathLines[p.Class][line][0], true
}
