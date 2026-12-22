package entity

import (
	"testing"

	"github.com/eqoa/server/internal/database"
)

// What each spell is to the automation limits, from Vanilla's own rows
// (2026-12-22): all 2,557 were read by hand beside this rule.
func TestAutoKindOf(t *testing.T) {
	const self = `{"v":1,"scope":"self","target_type":"Self","harmful":false,`
	for _, c := range []struct {
		name  string
		scope int
		line  string
		json  string
		want  AutoKind
	}{
		{"Fervor", 0, "", self + `"duration_s":300,"effects":[{"kind":"def_proc","procs":[{"kind":"hp_tick","amount":1,"scale":"cha","scale_pct":15,"on":"defense","scope":"self","target_type":"Self","duration_s":18}]}]}`, AutoSelf},
		// a paladin's own heals, one of them also called "Fervor"
		{"Zarakiel's Blessing", 0, "", self + `"effects":[{"kind":"hp","amount":470,"scale":"cha","scale_pct":75}]}`, AutoHeal},
		{"Lay Hands", 1, "", `{"v":1,"scope":"target","target_type":"Friendly","harmful":false,"effects":[{"kind":"hp","amount":1,"scale":"cha","scale_pct":50,"level_pct":6000}]}`, AutoHeal},
		{"Divine Favor", 1, "Target, Increase Hitpoints by 250 ; Increase 30% based on CHA", "", AutoHeal},
		// its words say only "increases your hit points"; two minutes of maximum health
		{"Roar", 0, "", self + `"effects":[{"kind":"hp","amount":400},{"kind":"stat","stat":"maxhp","amount":400,"duration_s":120}]}`, AutoHeal},
		// its heal is all its caster's level, its figure 0
		{"Zoomies", 0, "", self + `"duration_s":30,"effects":[{"kind":"speed","amount":130},{"kind":"stat","stat":"hot","amount":0,"level_pct":100}]}`, AutoHeal},
		{"Forest's Relief", 1, "", `{"v":1,"scope":"target","target_type":"Friendly","harmful":false,"duration_s":300,"effects":[{"kind":"stat","stat":"hot","amount":55}]}`, AutoSelf},
		{"Ursus Guise", 0, "", self + `"duration_s":1800,"effects":[{"kind":"illusion","sprite":"0xA6A9D487"},{"kind":"hp","amount":150},{"kind":"stat","stat":"str","amount":65}]}`, AutoSelf},
		{"Mana Flow", 2, "", `{"v":1,"scope":"group","target_type":"Friendly","harmful":false,"duration_s":24,"radius":30,"effects":[{"kind":"stat","stat":"pot","amount":300}]}`, AutoGroup},
		{"Unstable Mixture", 0, "", self + `"effects":[{"kind":"create_item","item":{"count":3,"name":"Unstable Potion"}}]}`, AutoPotion},
		{"Forage Berries", 0, "", self + `"effects":[{"kind":"create_item","item":{"count":3,"name":"foraged berries"}}]}`, AutoOther},
		{"Burst", 1, "Target, Decrease Hitpoints by 26 ; Increase 8% based on DEX", "", AutoAttack},
		{"Frantic Defense", 0, "Self, Decrease STR by 30, Increase AGI by 120 ; Increase 5% based on WIS, 30sec", "", AutoSelf},
		{"A pet's strength", 3, "Pet, Increase STR by 50, 10min", "", AutoPet},
		{"A pet's mending", 3, "Pet, Increase Hitpoints by 300", "", AutoHeal},
		{"Summon Skeleton", 0, "Summons a pet", "", AutoSummon},
	} {
		s := SpellOfRow(&database.SpellPatternRecord{SpellID: 1, SpellName: c.name, Scope: c.scope}, 0, c.line, c.json, 0)
		if got := AutoKindOf(&s); got != c.want {
			t.Errorf("%s: kind %d, not %d", c.name, got, c.want)
		}
	}
	// a GM's area row makes a friend's buff its neighbours' too
	s := SpellOf(&database.SpellPatternRecord{SpellID: 1, SpellName: "Empathy", Scope: 1}, 0, "Target, Increase Power per tic by 23, 30min", 0)
	if AutoKindOf(&s) != AutoSelf {
		t.Error("one friend's buff is not allowed")
	}
	s.Area = s.Area.With(AreaRule{Centre: AreaRuleCaster, Radius: 10})
	if AutoKindOf(&s) != AutoGroup {
		t.Error("an area's buff is no group's")
	}
}
