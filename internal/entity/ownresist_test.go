package entity

import "testing"

// gatorForm is Primordial Gator Form (901819) as the effects JSON has it:
// a self form whose INT loss names the arcane resist (work #3434).
const gatorForm = `{"v":1,"scope":"self","target_type":"Self","harmful":false,"stack":0,"level":50,"min_level":1,"req_equipment":"Any","sheet_type":"Alter Appearance","duration_s":3600,"effects":[
{"id":"0944","type":"Alter Appearance","kind":"illusion","sprite":"0xE2201291"},
{"id":"0945","type":"Statistic Change","kind":"stat","stat":"str","amount":120},
{"id":"0945","type":"Statistic Change","kind":"stat","stat":"ac","amount":150},
{"id":"0945","type":"Statistic Change","kind":"stat","stat":"maxhp","amount":350},
{"id":"0946","type":"Statistic Change","kind":"stat","stat":"int","amount":-50,"resist":"ar"}]}`

// gatorFormUntagged is the same form with its INT loss naming no resist.
const gatorFormUntagged = `{"v":1,"scope":"self","target_type":"Self","harmful":false,"stack":0,"level":50,"min_level":1,"req_equipment":"Any","sheet_type":"Alter Appearance","duration_s":3600,"effects":[
{"id":"0944","type":"Alter Appearance","kind":"illusion","sprite":"0xE2201291"},
{"id":"0945","type":"Statistic Change","kind":"stat","stat":"str","amount":120},
{"id":"0946","type":"Statistic Change","kind":"stat","stat":"int","amount":-50}]}`

// Work #3434: a self form's resist-tagged INT loss is cut by its caster's
// arcane resist (none at AR 0, 90% at the cap); its gains land whole; a loss
// naming no resist lands whole; the figure rolled at the landing is the one
// its parts keep, and a recast rolls again.
func TestASelfFormsResistTaggedLossIsCutByItsCastersResist(t *testing.T) {
	r := newTagRig(t)
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.p.Level = 60

	rolls := 0
	was := ownResistRoll
	defer func() { ownResistRoll = was }()
	ownResistRoll = func(ar int) (float64, ResistOutcome) {
		rolls++
		if ar >= ResistCap {
			return ResistCapShare, ResistHeld
		}
		return 0, ResistHeld
	}
	land := func(effects string) *ActiveEffect {
		for i := len(r.p.Effects) - 1; i >= 0; i-- {
			if r.p.Effects[i].SpellID == 901819 {
				r.p.Effects = append(r.p.Effects[:i], r.p.Effects[i+1:]...)
			}
		}
		ae := glamourOn(t, r, 901819, "Primordial Gator Form", effects, 60, r.p)
		if ae == nil {
			t.Fatal("the form did not land")
		}
		return ae
	}

	// AR 0: the whole loss
	ae := land(gatorForm)
	if got := ae.Mods.get(StatInt); got != -50 {
		t.Errorf("AR 0: INT %d, want -50", got)
	}
	if got := ae.Mods.get(StatStr); got != 120 {
		t.Errorf("AR 0: STR %d, want 120 (a gain is never cut)", got)
	}

	// AR at the cap: 90% of it taken off
	r.p.Mods.add(StatAR, ResistCap) // the bearer's own arcane resist at the cap
	if got := r.p.StatNow(StatAR); got < ResistCap {
		t.Fatalf("AR %d, want at least %d", got, ResistCap)
	}
	rolls = 0
	ae = land(gatorForm)
	if got := ae.Mods.get(StatInt); got != -5 {
		t.Errorf("AR at the cap: INT %d, want -5", got)
	}
	if got := ae.Mods.get(StatStr); got != 120 || ae.Mods.get(StatAC) != 150 || ae.Mods.get(StatMaxHP) != 350 {
		t.Errorf("AR at the cap: gains STR %d AC %d HP %d, want 120, 150, 350",
			ae.Mods.get(StatStr), ae.Mods.get(StatAC), ae.Mods.get(StatMaxHP))
	}
	if rolls != 1 {
		t.Errorf("one landing rolled %d times, want once", rolls)
	}
	for _, p := range ae.parts {
		if n := p.Mods.get(StatInt); n != 0 && n != -5 {
			t.Errorf("a part keeps INT %d, want the landing's -5", n)
		}
	}

	// a recast rolls again: a failed resist this time lands it whole
	ownResistRoll = func(int) (float64, ResistOutcome) { rolls++; return 0, ResistFailed }
	ae = land(gatorForm)
	if got := ae.Mods.get(StatInt); got != -50 {
		t.Errorf("recast, resist failed: INT %d, want -50", got)
	}
	if rolls != 2 {
		t.Errorf("a recast rolled %d times in all, want 2", rolls)
	}

	// a loss naming no resist is not cut, at the cap
	ownResistRoll = func(int) (float64, ResistOutcome) { rolls++; return ResistCapShare, ResistHeld }
	rolls = 0
	ae = land(gatorFormUntagged)
	if got := ae.Mods.get(StatInt); got != -50 {
		t.Errorf("untagged loss at the cap: INT %d, want -50", got)
	}
	if rolls != 0 {
		t.Errorf("an untagged loss rolled %d times, want none", rolls)
	}
}
