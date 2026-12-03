package entity

import (
	"fmt"
	"testing"
	"time"
)

// A level 60 bard merc of the power path sings its path's power songs
// (a player's petition 1993: "Bard merc doesn't seem to be using power path
// spells (at 60)"), each time they come ready, and keeps the line's mana song
// up between them (the owner, 2026-11-29: "it should keep mana songs up and
// use the power path off cooldown also"). Its book holds Power Jig and Power
// Vibe (the path's 40 and 49, 24 s on a 48 s recast) and Harmony (55, of the
// Concerto line, 150 s), all three the workbook's stack 3 +PoT line here (the
// database gives the Concerto line a stack of its own, 171). Power Vibe, the
// strongest, cannot hold the line up alone, so the others stay to fill its
// gaps, and Power Vibe is sung each time it is ready, over a weaker one on.
// Its owner is short of power throughout: a power song is sung only to a need
// (2026-12-02: mercsongneed_test.go).
func TestMercBardSingsPowerPath(t *testing.T) {
	song := func(id int, name string, level int, recast time.Duration, power int, line, json string) CastSpell {
		def := SpellDefFrom(name, line, "", json) // as the book's loader reads it
		return CastSpell{SpellID: id, DisplayIndex: id, Level: level, Scope: 2, Name: name, Range: 30, Def: def,
			Recast: recast, PowerCost: power, Area: ReadSpellArea(name, line, def)}
	}
	jig := song(192, "Power Jig", 40, 48*time.Second, 440, "Group, Increase Power per tic by 101 ; Increase 20% based on CHA, Radius 30, 24sec",
		`{"v":1,"scope":"group","target_type":"Friendly","harmful":false,"duration_s":24,"stack":3,"level":40,"min_level":24,"radius":30,"effects":[{"id":"00D1","type":"Statistic Change","kind":"stat","stat":"pot","amount":101,"scale":"cha","scale_pct":20}]}`)
	vibe := song(700631, "Power Vibe", 49, 48*time.Second, 540, "Group, Increase Power per tic by 134 ; Increase 20% based on CHA, Radius 30, 24sec",
		`{"v":1,"scope":"group","target_type":"Friendly","harmful":false,"duration_s":24,"stack":3,"level":49,"min_level":29,"radius":30,"effects":[{"id":"00E0","type":"Statistic Change","kind":"stat","stat":"pot","amount":134,"scale":"cha","scale_pct":20}]}`)
	harmony := song(700714, "Harmony", 55, 5*time.Second, 40, "Group, Increase Power per tic by 30 ; Increase 5% based on CHA, Radius 30, 150sec",
		`{"v":1,"scope":"group","target_type":"Friendly","harmful":false,"duration_s":150,"stack":3,"level":55,"min_level":33,"radius":30,"effects":[{"id":"00E9","type":"Statistic Change","kind":"stat","stat":"pot","amount":30,"scale":"cha","scale_pct":5}]}`)
	r := newMercRig(t)
	r.p.Level = 60
	ms := r.hire(r.kit(classBard, 0, 0, jig, harmony, vibe), MercAssist)
	ownerShortOfPower(t, r)
	var kept []string
	for _, sp := range ms.mercBook() {
		if sp.use == useBuff {
			kept = append(kept, sp.s.Name)
		}
	}
	if len(kept) != 3 {
		t.Fatalf("the bard's songs kept: %q, want Harmony, Power Vibe and Power Jig", kept)
	}
	// Power Vibe sung within its first turns, then on its recast: on its owner
	// and the bard as it lands, each time; and a mana song of the line on the
	// owner throughout, once the first is sung
	var onOwner, onBard, mana, after int
	for d := time.Duration(0); d <= 2*time.Minute; d += 100 * time.Millisecond {
		r.tick(d)
		some := false
		for _, e := range r.p.Effects {
			if e.SpellID == vibe.SpellID {
				onOwner++
			}
			if e.SpellID == vibe.SpellID || e.SpellID == jig.SpellID || e.SpellID == harmony.SpellID {
				some = true
			}
		}
		if buffOn(ms.npc.Effects, &vibe) {
			onBard++
		}
		if d >= 5*time.Second {
			after++
			if some {
				mana++
			}
		}
	}
	if mana*100 < after*95 {
		t.Errorf("a mana song on the owner %d of %d ticks after the first 5 s, want 95%% or more", mana, after)
	}
	if _, sung := ms.ready[vibe.SpellID]; !sung {
		t.Fatal("Power Vibe was never sung")
	}
	// 24 s of every 48 s recast: about half of two minutes' ticks
	if onOwner < 400 || onBard < 400 {
		t.Errorf("Power Vibe on the owner %d, the bard %d of 1200 ticks", onOwner, onBard)
	}
}

// A bard keeps its heal song up as it does its other songs while one of its
// team is hurt, at any share of health (Heirloom petition 3664). Hymn of Vigor
// (a group heal over time, 2 min, as the database holds it) was read as a heal
// of the hurt (useGroupHeal), and a bard is no healer, so it sang it only for a
// team mate under mercEmergencyPct: a team scratched never had it. Since
// 2026-12-02 it is sung only while one of them lacks health (Heirloom petition
// 3880: mercsongneed_test.go), no longer to a team at full health too.
func TestMercBardKeepsItsHealSongUp(t *testing.T) {
	line := "Group, Increase HP per tic by 6 ; Increase 43% based on CHA, Radius 20, 2min"
	def := SpellDefFrom("Hymn of Vigor", line, "",
		`{"v":1,"scope":"group","target_type":"Friendly","harmful":false,"duration_s":120,"stack":3,"level":4,"min_level":1,"radius":20,"req_equipment":"Any","sheet_type":"Statistic Change","arch_type":"Buff HoT","effects":[{"id":"009A","type":"Statistic Change","kind":"hp_tick","amount":6,"scale":"cha","scale_pct":43}]}`)
	hymn := CastSpell{SpellID: 700034, DisplayIndex: 700034, Level: 4, Scope: 2, Name: "Hymn of Vigor", Range: 30, Def: def,
		Recast: time.Second, PowerCost: 30, Area: ReadSpellArea("Hymn of Vigor", line, def)}
	if u := mercUseOf(&hymn); u != useGroupHeal {
		t.Fatalf("Hymn of Vigor read as %q, want a group heal (the case this test is of)", u.name())
	}
	r := newMercRig(t)
	r.p.Level = 20
	ms := r.hire(r.kit(classBard, 0, 0, hymn), MercAssist)
	var use mercUse
	for _, sp := range ms.mercBook() {
		if sp.s.SpellID == hymn.SpellID {
			use = sp.use
		}
	}
	if use != useBuff {
		t.Fatalf("the bard's book holds Hymn of Vigor as %q, want a song kept up", use.name())
	}
	var on, n int
	for d := time.Duration(0); d <= 5*time.Minute; d += 100 * time.Millisecond {
		if d%time.Second == 0 {
			ownerScratched(t, r) // hurt throughout, as in a fight: its heals never fill it
		}
		r.tick(d)
		if d < 5*time.Second {
			continue
		}
		n++
		if buffOn(r.p.Effects, &hymn) {
			on++
		}
	}
	if on*100 < n*95 {
		t.Errorf("Hymn of Vigor on the scratched owner %d of %d ticks, want 95%% or more", on, n)
	}
}

// A level 60 bard sings the power path's songs in turn (the owner, 2026-11-29:
// "also cause the bard merc to cast power jig, and the level 40, 50, 60
// versions. The Power over time should quickly offset the cost"): Power Jig
// (40), Power Groove (49) and Celedonicus' Inspiring Performance (60), as the
// database holds them (stack 3, PoT for 24 s on a 48 s recast). All three stay
// in its book, staggered (the owner: "only cast lower once the higher is over
// and not off cooldown"): the strongest goes each time it is ready, a lower one
// only once the higher is over and still on its recast, so a power song of the
// path is on its owner throughout once the first is sung; its songs' power
// over time on the bard pays for them (the bard keeps most of its power). Its
// owner is short of power throughout (a power song only to a need, 2026-12-02).
func TestMercBardSingsThePowerPathInTurn(t *testing.T) {
	song := func(id int, name string, level int, power int, line, json string) CastSpell {
		def := SpellDefFrom(name, line, "", json)
		return CastSpell{SpellID: id, DisplayIndex: id, Level: level, Scope: 2, Name: name, Range: 30, Def: def,
			Recast: 48 * time.Second, PowerCost: power, Area: ReadSpellArea(name, line, def)}
	}
	pot := func(level, min, amount int, id string) string {
		return fmt.Sprintf(`{"v":1,"scope":"group","target_type":"Friendly","harmful":false,"duration_s":24,"stack":3,"level":%d,"min_level":%d,"radius":30,"effects":[{"id":"%s","type":"Statistic Change","kind":"stat","stat":"pot","amount":%d,"scale":"cha","scale_pct":20}]}`, level, min, id, amount)
	}
	jig := song(192, "Power Jig", 40, 440, "Group, Increase Power per tic by 101 ; Increase 20% based on CHA, Radius 30, 24sec", pot(40, 24, 101, "00D1"))
	groove := song(701201, "Power Groove", 49, 700, "Group, Increase Power per tic by 175 ; Increase 20% based on CHA, Radius 30, 24sec", pot(49, 29, 175, "0300"))
	celed := song(701119, "Celedonicus' Inspiring Performance", 60, 860, "Group, Increase Power per tic by 353 ; Increase 20% based on CHA, Radius 30, 24sec", pot(60, 36, 353, "0301"))
	r := newMercRig(t)
	r.p.Level = 60
	ms := r.hire(r.kit(classBard, 0, 0, jig, groove, celed), MercAssist)
	ownerShortOfPower(t, r)
	kept := 0
	for _, sp := range ms.mercBook() {
		if sp.use == useBuff {
			kept++
		}
	}
	if kept != 3 {
		t.Fatalf("the bard keeps %d of the path's three songs", kept)
	}
	sung := map[int]int{}
	var on, n int
	was := map[int]bool{}
	for d := time.Duration(0); d <= 2*time.Minute; d += 100 * time.Millisecond {
		r.tick(d)
		// the regen tick the rig does not run (npcregen.go: a merc's PoT, its
		// songs' with it, every effectTick): the power its songs give back
		if d > 0 && d%effectTick == 0 {
			r.w.mu.Lock()
			ms.npc.mercRegen()
			r.w.mu.Unlock()
		}
		some := false
		for _, s := range []*CastSpell{&jig, &groove, &celed} {
			up := false
			for _, e := range r.p.Effects {
				up = up || e.SpellID == s.SpellID
			}
			if up && !was[s.SpellID] {
				sung[s.SpellID]++
			}
			was[s.SpellID] = up
			some = some || up
		}
		if d >= 5*time.Second {
			n++
			if some {
				on++
			}
		}
	}
	if on*100 < n*95 {
		t.Errorf("a power path song on the owner %d of %d ticks after the first 5 s, want 95%% or more", on, n)
	}
	if ms.npc.Power*2 < ms.npc.MaxPower {
		t.Errorf("the bard's power %d of %d after two minutes: its songs did not pay for themselves", ms.npc.Power, ms.npc.MaxPower)
	}
	if sung[celed.SpellID] < 2 || sung[groove.SpellID] < 2 {
		t.Errorf("in two minutes Celedonicus' landed %d times, Power Groove %d, Power Jig %d: want the two strongest each time ready",
			sung[celed.SpellID], sung[groove.SpellID], sung[jig.SpellID])
	}
}

// The ranks of one heal song are one line (Heirloom petition 3673: "He isn't
// following me. He's standing in one spot ... and spam casting some AE heal"):
// a level 40 bard holding Celebration of Vigor, Health and Life (heals over
// time, which have no buff line, their stacking their heal slot's) kept all
// three, none counted up while another was on, and it sang Vigor and Health
// every two seconds, each held off by Life on and never on, standing still.
// Now Life alone is kept and sung, once in its two minutes (its owner hurt: a
// heal song only to a need, 2026-12-02).
func TestMercBardSingsOneRankOfAHealSong(t *testing.T) {
	song := func(id int, name string, level, power, amount int, hex string) CastSpell {
		line := fmt.Sprintf("Group, Increase HP per tic by %d ; Increase 86%% based on CHA, Radius 20, 2min", amount)
		js := fmt.Sprintf(`{"v":1,"scope":"group","target_type":"Friendly","harmful":false,"duration_s":120,"stack":3,"level":%d,"min_level":1,"radius":20,"req_equipment":"Any","sheet_type":"Statistic Change","arch_type":"Buff HoT","effects":[{"id":"%s","type":"Statistic Change","kind":"hp_tick","amount":%d,"scale":"cha","scale_pct":86}]}`, level, hex, amount)
		def := SpellDefFrom(name, line, "", js)
		return CastSpell{SpellID: id, DisplayIndex: id, Level: level, Scope: 2, Name: name, Range: 30, Def: def, CastTime: 2 * time.Second,
			Recast: time.Second, PowerCost: power, Area: ReadSpellArea(name, line, def)}
	}
	vigor := song(144, "Celebration of Vigor", 4, 46, 11, "0098")
	health := song(166, "Celebration of Health", 23, 69, 34, "00B1")
	life := song(181, "Celebration of Life", 34, 391, 58, "00C3")
	r := newMercRig(t)
	r.p.Level = 40
	ms := r.hire(r.kit(classBard, 0, 0, vigor, health, life), MercAssist)
	ownerScratched(t, r)
	var kept []string
	for _, sp := range ms.mercBook() {
		kept = append(kept, sp.s.Name)
	}
	if len(kept) != 1 || kept[0] != life.Name {
		t.Fatalf("the bard's book: %q, want Celebration of Life alone", kept)
	}
	casts := 0
	seen := map[*mercCast]bool{}
	for d := time.Duration(0); d <= time.Minute; d += 100 * time.Millisecond {
		r.tick(d)
		for _, c := range r.w.mercCasts {
			if c.ms == ms && !seen[c] {
				seen[c] = true
				casts++
			}
		}
	}
	if casts != 1 || !buffOn(r.p.Effects, &life) {
		t.Errorf("in a minute the bard began %d casts, Celebration of Life on its owner %v: want one cast, on", casts, buffOn(r.p.Effects, &life))
	}
}
