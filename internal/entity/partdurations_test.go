package entity

import (
	"testing"
	"time"
)

// umbralCurse is Umbral Curse as its workbook row has it: the spell 18 s,
// its first part (disease resist down) of the spell's time, its STR, DEX and
// INT debuffs 120 s each.
const umbralCurse = `{"v":1,"scope":"target","target_type":"Enemy","harmful":true,"duration_s":18,"stack":0,"level":60,"min_level":1,` +
	`"effects":[{"id":"071B","kind":"stat","stat":"dr","amount":-85},` +
	`{"id":"071C","kind":"stat","stat":"str","amount":-125,"resist":"dr","duration_s":120},` +
	`{"id":"071C","kind":"stat","stat":"dex","amount":-125,"resist":"dr","duration_s":120},` +
	`{"id":"071C","kind":"stat","stat":"int","amount":-125,"resist":"dr","duration_s":120}]}`

// A part's own duration_s is read beside the spell's: the spell lasts its
// longest part, a part with no time of its own keeps the spell's. A spell
// whose parts agree with its time, or whose only time is a part's, is read as
// before: every part's Duration 0.
func TestEachPartKeepsItsOwnDuration(t *testing.T) {
	d := SpellDefFrom("Umbral Curse", "", "", umbralCurse)
	if d.Duration != 120*time.Second || len(d.Effects) != 4 {
		t.Fatalf("Umbral Curse: %v, %d parts", d.Duration, len(d.Effects))
	}
	for i, want := range []time.Duration{18 * time.Second, 120 * time.Second, 120 * time.Second, 120 * time.Second} {
		if d.Effects[i].Duration != want {
			t.Errorf("part %d: %v, want %v", i, d.Effects[i].Duration, want)
		}
	}
	for _, js := range []string{
		// one time for all
		`{"v":1,"scope":"target","target_type":"Enemy","harmful":true,"duration_s":120,"effects":[{"kind":"stat","stat":"str","amount":-10,"duration_s":120},{"kind":"stat","stat":"dex","amount":-10}]}`,
		// no spell time: its one timed part's, as before
		`{"v":1,"scope":"target","target_type":"Enemy","harmful":true,"effects":[{"kind":"hp","amount":-10},{"kind":"stat","stat":"str","amount":-10,"duration_s":45}]}`,
	} {
		d := SpellDefFrom("Plain", "", "", js)
		for i, e := range d.Effects {
			if e.Duration != 0 {
				t.Errorf("%s: part %d has its own time %v", js, i, e.Duration)
			}
		}
		if d.Duration <= 0 {
			t.Errorf("%s: no time", js)
		}
	}
}

// Umbral Curse on a creature: its disease resist debuff ends at 18 s, its
// STR, DEX and INT debuffs stay to 120 s (until 2026-12-16 all of it ended at
// 18 s), then the whole effect ends.
func TestUmbralCurseDebuffsEndApart(t *testing.T) {
	noResist(t)
	c := newCaster(t)
	c.npc.Level, c.npc.HP, c.npc.MaxHP = 30, 5000, 5000
	s := wbSpell(701248, 60, 1, "Umbral Curse", umbralCurse)
	c.landSeen(t, s, c.npcO)
	var ae *ActiveEffect
	for _, e := range c.npc.Effects {
		if e.SpellID == 701248 {
			ae = e
		}
	}
	if ae == nil {
		t.Fatalf("not on the creature: %d effects", len(c.npc.Effects))
	}
	if ae.Mods.get(StatDR) >= 0 || ae.Mods.get(StatStr) >= 0 || len(ae.parts) != 4 {
		t.Fatalf("landed: DR %d STR %d, %d parts", ae.Mods.get(StatDR), ae.Mods.get(StatStr), len(ae.parts))
	}
	landed := ae.Until.Add(-120 * time.Second)
	at := func(d time.Duration) time.Duration { return landed.Add(d).Sub(c.t0) }
	c.tick(at(17 * time.Second))
	if ae.Mods.get(StatDR) >= 0 {
		t.Errorf("at 17 s the disease resist debuff is gone already")
	}
	c.tick(at(19 * time.Second))
	if ae.Mods.get(StatDR) != 0 || ae.Mods.get(StatStr) >= 0 || ae.Mods.get(StatDex) >= 0 || ae.Mods.get(StatInt) >= 0 {
		t.Errorf("at 19 s: DR %d (want 0), STR %d DEX %d INT %d (want each still down)",
			ae.Mods.get(StatDR), ae.Mods.get(StatStr), ae.Mods.get(StatDex), ae.Mods.get(StatInt))
	}
	if len(c.npc.Effects) != 1 {
		t.Errorf("at 19 s: %d effects", len(c.npc.Effects))
	}
	c.tick(at(121 * time.Second))
	if len(c.npc.Effects) != 0 {
		t.Errorf("at 121 s: %d effects", len(c.npc.Effects))
	}
}

// On a player: a buff's shorter part ends apart, the stats summed again,
// and a saved effect keeps its parts' ends, counted from its own end, over
// a logout.
func TestAShorterPartEndsOnAPlayerAndOverALogout(t *testing.T) {
	js := `{"v":1,"scope":"self","target_type":"Self","harmful":false,"duration_s":20,` +
		`"effects":[{"id":"01","kind":"stat","stat":"str","amount":10},{"id":"02","kind":"stat","stat":"dex","amount":20,"duration_s":60}]}`
	c := newCaster(t)
	str, dex := c.p.StatNow(StatStr), c.p.StatNow(StatDex)
	s := wbSpell(990001, 10, 0, "Test Ward", js)
	c.landSeen(t, s, c.me)
	if c.p.StatNow(StatStr) != str+10 || c.p.StatNow(StatDex) != dex+20 || len(c.p.Effects) != 1 {
		t.Fatalf("landed: STR %d DEX %d, %d effects", c.p.StatNow(StatStr), c.p.StatNow(StatDex), len(c.p.Effects))
	}
	ae := c.p.Effects[0]
	landed := ae.Until.Add(-60 * time.Second)
	at := func(d time.Duration) time.Duration { return landed.Add(d).Sub(c.t0) }

	// saved at 5 s and put back: the STR still ends at 20 s of its time
	rows := savedEffects(c.p, landed.Add(5*time.Second))
	r := newCaster(t)
	back := landed.Add(5 * time.Second)
	r.w.mu.Lock()
	for _, row := range rows {
		if e := effectFromRow(row, back); e != nil {
			r.p.Effects = append(r.p.Effects, e)
		}
	}
	r.w.mu.Unlock()
	if len(r.p.Effects) != 1 || len(r.p.Effects[0].parts) != 2 {
		t.Fatalf("put back: %d effects", len(r.p.Effects))
	}

	c.tick(at(21 * time.Second))
	if c.p.StatNow(StatStr) != str || c.p.StatNow(StatDex) != dex+20 || len(c.p.Effects) != 1 {
		t.Errorf("at 21 s: STR %d (want %d), DEX %d (want %d), %d effects", c.p.StatNow(StatStr), str, c.p.StatNow(StatDex), dex+20, len(c.p.Effects))
	}
	c.tick(at(61 * time.Second))
	if c.p.StatNow(StatDex) != dex || len(c.p.Effects) != 0 {
		t.Errorf("at 61 s: DEX %d, %d effects", c.p.StatNow(StatDex), len(c.p.Effects))
	}

	// the restored one, on its own clock from its restore
	rb := r.p.Effects[0]
	r.t0 = back
	r.tick(rb.Until.Add(-40*time.Second + time.Second).Sub(back)) // 21 s of its time
	if rb.Mods.get(StatStr) != 0 || rb.Mods.get(StatDex) != 20 || len(r.p.Effects) != 1 {
		t.Errorf("restored, at 21 s: STR %d DEX %d, %d effects", rb.Mods.get(StatStr), rb.Mods.get(StatDex), len(r.p.Effects))
	}
}
