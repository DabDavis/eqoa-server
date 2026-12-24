package entity

import (
	"encoding/json"
	"strings"
)

// exclusive.go — a named set of spells of which one at a time is on a bearer.
//
// jibrish 2026-12-23 (petition 6659): "Alarming Visage, Soothing Visage and
// Chaotic Flux must not stack". Their lines cannot say it: Alarming Visage's
// proc casts a spell of its own (a hate), which gives its buff no line;
// Soothing Visage's record holds no effect; Chaotic Flux's line is the
// offensive proc's, which other proc buffs share and these three must not
// join. So a spell's record may name a set ("exclusive" in its effects JSON,
// beside the effects or alone): of the spells of one set one is on at a time,
// on a player or a pet. A higher level takes the other off; a lower one is
// refused, and never waits under it (buffwait.go). Lines are as they were.

// exclusiveOf is the set a spell's effects record names, "" for none.
func exclusiveOf(effects string) string {
	var r struct {
		Exclusive string `json:"exclusive"`
	}
	if strings.TrimSpace(effects) == "" || json.Unmarshal([]byte(effects), &r) != nil {
		return ""
	}
	return strings.TrimSpace(r.Exclusive)
}

// exclusiveRivals reports two effects of two spells of one set.
func exclusiveRivals(a, b *ActiveEffect) bool {
	return a.Exclusive != "" && a.Exclusive == b.Exclusive && !oneSpell(a.SpellID, b.SpellID)
}
