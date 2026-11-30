package entity

import (
	"testing"
	"time"
)

// Harass in a duel (the owner, 2026-11-30: "harass is super unfair in duels",
// then "make it 5 seconds for players and return the power after duration is
// up to pre harass level"): the rogue's 901290 as the database holds it ("Set
// Maximum Power to 1", 10 s) caps its opponent's power at 1 for 5 s, and as it
// comes off gives back the power it found (1200), not leave the caster at 1.
// Before, the cap held 10 s and the 1200 were gone.
func TestHarassOnAPlayerLastsFiveSecondsAndGivesThePowerBack(t *testing.T) {
	line := "Target, Set Maximum Power to 1, 10sec"
	js := `{"v":1,"scope":"target","target_type":"Enemy","harmful":true,"duration_s":10,"stack":0,"level":51,"min_level":1,"req_equipment":"Any","sheet_type":"Statistic Absolute","effects":[{"id":"0653","type":"Statistic Absolute","kind":"stat_set","stat":"maxpower","amount":1,"resist":"pierce"}]}`
	harass := CastSpell{SpellID: 901290, DisplayIndex: 9, Scope: 1, Name: "Harass", Level: 51, Range: 30,
		Recast: 300 * time.Second, Def: SpellDefFrom("Harass", line, "", js)}
	if !harass.Def.Harmful {
		t.Fatalf("Harass reads as not harmful: %+v", harass.Def)
	}
	d := newDuelists(t)
	d.start(t)
	full := d.b.Power // 1200
	at := d.at(2 * time.Second)
	if !d.w.StartCast(d.sa, harass, d.aSeesB, at) {
		t.Fatalf("Harass at the opponent was refused: %q", duelLines(duelDrain(d.sa)))
	}
	landed := at.Add(harass.CastTime + castLand)
	d.w.mu.Lock()
	d.w.castSystem(landed)
	d.w.mu.Unlock()
	if d.b.MaxPowerNow() != 1 || d.b.Power > 1 {
		t.Fatalf("Harass landed: Beta's power %d of %d, want held at 1", d.b.Power, d.b.MaxPowerNow())
	}
	var cap *ActiveEffect
	for _, e := range d.b.Effects {
		if e.SpellID == harass.SpellID {
			cap = e
		}
	}
	if cap == nil || cap.Until.Sub(landed) > 5*time.Second {
		t.Fatalf("Harass on a player: %+v, want at most %v", cap, 5*time.Second)
	}
	d.w.mu.Lock()
	d.w.effectSystem(landed.Add(5*time.Second))
	d.w.mu.Unlock()
	if d.b.Power != full {
		t.Errorf("Harass over: Beta's power %d, want the %d it found", d.b.Power, full)
	}
}
