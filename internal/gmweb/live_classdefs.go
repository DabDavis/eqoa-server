package gmweb

import (
	"math"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// live_classdefs.go — the GM panel's custom classes (table classdefs,
// entity/class.go): a row held to one the game can use, read again after an
// edit, and the clients that show class labels told.

// checkClassDefRow holds a classdefs row to one the game can use
// (entity.CheckClassDef). It runs on a change's whole row, and on an update of
// some columns on those: what is absent was already checked.
func checkClassDefRow(row map[string]any) error {
	r := database.ClassDefRow{ID: entity.FirstCustomClass, Name: "x"}
	ints := map[string]*int{"id": &r.ID, "wire_class": &r.WireClass, "like_class": &r.LikeClass,
		"stat_mask": &r.StatMask, "hp_factor": &r.HPFactor}
	for col, dst := range ints {
		if v, ok := row[col]; ok {
			f, fok := asFloat(v)
			if !fok || f != math.Trunc(f) {
				return badRequest("%s is a whole number", col)
			}
			*dst = int(f)
		}
	}
	if v, ok := row["races"]; ok {
		f, fok := asFloat(v)
		if !fok || f != math.Trunc(f) {
			return badRequest("races is a whole number, a mask of races")
		}
		r.Races = int64(f)
	}
	if v, ok := row["name"]; ok {
		r.Name, _ = v.(string)
	}
	if why := entity.CheckClassDef(r); why != "" {
		return badRequest("%s", why)
	}
	return nil
}

// liveClassDefs reads the custom classes again (the change is committed) and
// tells the clients that show them.
func (s *Server) liveClassDefs() string {
	if s.d.DB == nil {
		return "no world is running: at the next start"
	}
	if err := entity.LoadClassDefs(s.d.DB); err != nil {
		return "not applied to the world: " + err.Error()
	}
	if s.d.World != nil {
		s.d.World.RefreshClassLabels(s.d.DB)
	}
	return "at once: " + entity.ClassDefSummary() + "; a character's stats from its next login"
}

// refreshClassLabels tells the clients that show custom classes after a change
// to a character of one, or one made one.
func (s *Server) refreshClassLabels(before, after map[string]any) {
	custom := func(row map[string]any) bool {
		f, ok := asFloat(row["tclass"])
		return ok && entity.IsCustomClass(int(f))
	}
	if s.d.World != nil && s.d.DB != nil && (custom(before) || custom(after)) {
		s.d.World.RefreshClassLabels(s.d.DB)
	}
}

// checkTotemRow holds a totems row to one the game can use
// (database.CheckTotemRow), on the columns the change has, the rest the
// defaults.
func checkTotemRow(row map[string]any) error {
	r := database.TotemRow{SpellID: 1, Name: "x", Model: 1, Size: 1, HP: 5000, Drain: 100, PulseEvery: 6000, Radius: 20}
	ints := map[string]*int{"spellid": &r.SpellID, "hp": &r.HP, "drain": &r.Drain, "pulse_spell": &r.PulseSpell,
		"pulse_every_ms": &r.PulseEvery, "targets": &r.Targets}
	for col, dst := range ints {
		if v, ok := row[col]; ok {
			f, fok := asFloat(v)
			if !fok || f != math.Trunc(f) {
				return badRequest("%s is a whole number", col)
			}
			*dst = int(f)
		}
	}
	for col, dst := range map[string]*float64{"size": &r.Size, "radius": &r.Radius} {
		if v, ok := row[col]; ok {
			f, fok := asFloat(v)
			if !fok {
				return badRequest("%s is a number", col)
			}
			*dst = f
		}
	}
	if v, ok := row["model"]; ok {
		f, _ := asFloat(v)
		r.Model = int64(f)
	}
	if v, ok := row["name"]; ok {
		r.Name, _ = v.(string)
	}
	if why := database.CheckTotemRow(r); why != "" {
		return badRequest("%s", why)
	}
	return nil
}
