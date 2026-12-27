package database

// spellkept.go — what every cast reads of the database, kept in memory until a
// row of it changes (kept.go): the caster's spellbook, and the cast spell's own
// rows (its effect, its area, its recast group, its older forms). A cast asked
// five times, each behind whatever else waited for the game's one connection.

type spellReads struct {
	effects kept[int, spellEffectRead]
	areas   kept[int, spellAreaRead]
	groups  kept[int, recastGroupRead]
	forms   kept[int, []LegacyForm]
	byName  kept[string, itemByNameRead]
}

type spellEffectRead struct {
	row SpellEffectRow
	ok  bool
}

type spellAreaRead struct {
	row SpellAreaRow
	ok  bool
}

type recastGroupRead struct {
	grp string
	ids []int
}

type itemByNameRead struct {
	rec ItemPatternRecord
	ok  bool
}

var (
	bookTables        = []*tableVersion{spellPatternRows, spellOwnerRows}
	spellEffectTables = []*tableVersion{spellEffectRows}
	spellAreaTables   = []*tableVersion{spellAreaRows}
	recastGroupTables = []*tableVersion{spellRecastRows}
	legacyFormTables  = []*tableVersion{spellLegacyRows}
	itemNameTables    = []*tableVersion{itemPatternRows, itemEffectRows}
)

// Book is GetCharacterSpells for one who only reads it: the same slice for
// everyone, never to be changed.
func (s *SpellbookStore) Book(serverID uint32) ([]CharSpellEntry, error) {
	return s.db.books.get(s.db, &bookVersions, bookTables, serverID, func() ([]CharSpellEntry, error) {
		return s.GetCharacterSpells(serverID)
	})
}

// SpellEffectRow is a spell's spelleffect row; ok is false for a spell with
// none.
func (s *SpellbookStore) SpellEffectRow(spellID int) (SpellEffectRow, bool, error) {
	r, err := s.db.spells.effects.get(s.db, spellEffectTables, spellID, func() (r spellEffectRead, err error) {
		r.row, r.ok, err = s.readSpellEffect(spellID)
		return r, err
	})
	return r.row, r.ok, err
}

// SpellArea is a spell's spellarea row; ok is false for a spell with none.
func (s *SpellbookStore) SpellArea(spellID int) (SpellAreaRow, bool, error) {
	r, err := s.db.spells.areas.get(s.db, spellAreaTables, spellID, func() (r spellAreaRead, err error) {
		r.row, r.ok, err = s.readSpellArea(spellID)
		return r, err
	})
	return r.row, r.ok, err
}

// RecastGroup is a spell's recast group and every spell of it (the spell
// included, by id: only to be read), "" and none for a spell in no group.
func (s *SpellbookStore) RecastGroup(spellID int) (string, []int, error) {
	r, err := s.db.spells.groups.get(s.db, recastGroupTables, spellID, func() (r recastGroupRead, err error) {
		r.grp, r.ids, err = s.readRecastGroup(spellID)
		return r, err
	})
	return r.grp, r.ids, err
}

// LegacyFormsOf is the enabled older forms of the ability spellID, by mastery
// rank order (a character owning two such ranks casts the first's); only to be
// read.
func (s *SpellbookStore) LegacyFormsOf(spellID int) ([]LegacyForm, error) {
	return s.db.spells.forms.get(s.db, legacyFormTables, spellID, func() ([]LegacyForm, error) {
		return s.readLegacyForms(spellID)
	})
}
