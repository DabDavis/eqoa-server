package entity

import (
	"testing"
	"time"
)

// A level 60 bard merc of the power path sings its path's power songs
// (a player's petition 1993: "Bard merc doesn't seem to be using power path
// spells (at 60)"), each time they come ready, and keeps the line's mana song
// up between them (the owner, 2026-11-29: "it should keep mana songs up and
// use the power path off cooldown also"). Its book holds Power Jig and Power
// Vibe (the path's 40 and 49, 24 s on a 48 s recast) and Harmony (55, of the
// Concerto line, 150 s), all three the workbook's stack 3 +PoT line. Power
// Vibe, the strongest, cannot hold the line up alone, so Harmony, which can,
// stays to fill its gaps; Power Jig, gaps of its own, goes (its power is
// Power Vibe's). Power Vibe is sung each time it is ready, over Harmony.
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
	var kept []string
	for _, sp := range ms.mercBook() {
		if sp.use == useBuff {
			kept = append(kept, sp.s.Name)
		}
	}
	if len(kept) != 2 || kept[0] != "Harmony" || kept[1] != "Power Vibe" {
		t.Fatalf("the bard's songs kept: %q, want Harmony and Power Vibe", kept)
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

// A bard keeps its heal song up as it does its other songs, the team at full
// health or not (the owner, 2026-11-29: "Bard songs aren't meant to be
// reactive, just continous"; Heirloom petition 3664). Hymn of Vigor (a group
// heal over time, 2 min, as the database holds it) was read as a heal of the
// hurt (useGroupHeal), and a bard is no healer, so it sang it only for a team
// mate under mercEmergencyPct: a team at full health never had it.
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
		r.tick(d)
		if d < 5*time.Second {
			continue
		}
		n++
		if r.p.HP < r.p.MaxHPNow() {
			t.Fatalf("the owner hurt at %v: the rig is of a team at full health", d)
		}
		if buffOn(r.p.Effects, &hymn) {
			on++
		}
	}
	if on*100 < n*95 {
		t.Errorf("Hymn of Vigor on the owner at full health %d of %d ticks, want 95%% or more", on, n)
	}
}
