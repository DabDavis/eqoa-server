package entity

import (
	"strings"
	"testing"
	"time"
)

// Radiance's group power and a group's PoT buff (jibrish, 2026-11-29: "Yes, match live"; after Heirloom petitions 3666
// and 3667): both stay on and the larger PoT counts once, whichever came first; Radiance's heals tick all the same,
// its healer's own 150 adds to the song, and a PoT buff of another stack type adds as before.
func TestRadiancePowerAndASongCountOnce(t *testing.T) {
	pot := func(id int, name string, stack, amount, dur string) CastSpell {
		return wbSpell(id, 60, 2, name, `{"v":1,"scope":"group","target_type":"Friendly","harmful":false,"duration_s":`+dur+
			`,"stack":`+stack+`,"level":49,"radius":30,"effects":[{"id":"00E0","type":"Statistic Change","kind":"stat","stat":"pot","amount":`+amount+`}]}`)
	}
	radiance := wbSpell(900491, 60, 1, "Radiance", strings.Replace(radianceJSON, `"stack":3`, `"stack":900491`, 1))
	vibe := pot(700631, "Power Vibe", "3", "154", "24")
	empathic := pot(701134, "Empathic Tranquility", "3", "28", "1800")
	harmony := pot(700714, "Harmony", "171", "35", "150")
	single := pot(700758, "Power Flood", "5", "40", "24")

	for _, c := range []struct {
		name          string
		casts         []CastSpell
		member, healr int // PoT: the target's and a member's, and the healer's
	}{
		{"Radiance alone", []CastSpell{radiance}, 100, 150},
		{"the song, then Radiance", []CastSpell{vibe, radiance}, 154, 154 + 150},
		{"Radiance, then the song", []CastSpell{radiance, vibe}, 154, 154 + 150},
		{"a weaker group buff, then Radiance", []CastSpell{empathic, radiance}, 100, 28 + 150},
		{"Radiance, then a weaker group buff", []CastSpell{radiance, empathic}, 100, 28 + 150},
		{"Harmony's line adds", []CastSpell{harmony, radiance}, 135, 35 + 150},
		{"another stack type adds", []CastSpell{radiance, single}, 140, 40 + 150},
		{"the song and Harmony", []CastSpell{harmony, vibe, radiance}, 154 + 35, 154 + 35 + 150},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newAreaRig(t)
			r.p.Class = 9
			tank := r.player(1002, "Tank", 1010, 1000)
			near := r.player(1003, "Near", 1015, 1000)
			tank.MaxHP, near.MaxHP = 9000, 9000
			r.w.groups = map[uint32]*Group{7: {ID: 7, Members: []EntityID{r.p.ServerID, tank.ServerID, near.ServerID}}}
			r.p.GroupID, tank.GroupID, near.GroupID = 7, 7, 7
			for _, sp := range c.casts {
				id := EntityID(0)
				if sp.SpellID == 900491 {
					id = tank.ServerID
				}
				r.cast(t, sp, id)
				r.t0 = r.t0.Add(3 * time.Second)
			}
			for _, q := range []*Player{tank, near} {
				heal := map[string]int{"Tank": 730 + 25 + 350, "Near": 350}[q.Name]
				hp := 0
				for _, e := range q.Effects {
					hp += e.HPTick
				}
				if len(q.Effects) != len(c.casts) || hp != heal {
					t.Errorf("%s: %d effects healing %d a tick, want all %d on and %d", q.Name, len(q.Effects), hp, len(c.casts), heal)
				}
				if q.Mods.PoT != c.member {
					t.Errorf("%s: PoT %d, want %d", q.Name, q.Mods.PoT, c.member)
				}
				var memo effectModsMemo // a merc's sum
				if got := memo.sum(q.Effects); got != q.Mods {
					t.Errorf("%s: a merc of these effects has %+v, want %+v", q.Name, got, q.Mods)
				}
			}
			if r.p.Mods.PoT != c.healr {
				t.Errorf("the healer: PoT %d, want %d (%+v)", r.p.Mods.PoT, c.healr, r.p.Effects)
			}

			// each one's end leaves the rest counting
			r.w.mu.Lock()
			defer r.w.mu.Unlock()
			if c.name == "the song, then Radiance" {
				r.w.removeEffectLocked(near, 700631)
				r.w.removeEffectLocked(tank, 900491)
				if near.Mods.PoT != 100 || tank.Mods.PoT != 154 {
					t.Errorf("after the song ended: PoT %d, want 100; after Radiance ended: %d, want 154", near.Mods.PoT, tank.Mods.PoT)
				}
			}
		})
	}
}
